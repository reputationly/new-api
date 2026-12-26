// Package gpustackplus(普通 Adaptor)实现 GPUStackPlus 的**同步**链路。
//
// 两条:图片(本文件)与语音合成(speech.go)。共同点是把门面的异步任务包成同步调用——
// 提交 → 服务端阻塞轮询 → 取成品,对下游呈现标准 OpenAI 形状,自部署引擎的异步性不外泄。
//
// 图片链路:
// /v1/images/generations(t2i)与 /v1/images/edits(i2i,qwen-image-edit)→
// 提交 GPUStack 异步门面 POST /v1/videos → 服务端阻塞轮询 GET /v1/videos/{id} →
// done 后拿 nfs_path(成品在共享 SFS 上的绝对路径)→ 落 OBS → 返回 OpenAI 图片
// 响应(OBS 签名 URL)。
//
// 与同名的 relay/channel/task/gpustackplus(任务 Adaptor,负责视频)区分:
// 同一渠道类型 ChannelTypeGPUStackPlus 的两条链路——视频走任务子系统(异步、
// 客户端轮询),图片走这里的同步 relay(服务端阻塞轮询,一次返回 URL)。
//
// 门面契约(2026-07-07 起,NFS 输入方案 + 反压加固,见 gpustack 仓
// docs/lightx2v-nfs-input-design.md 与 new-api 仓 docs/gpustackplus-sync-image-backpressure.md):
// 提交 body {model(必填), task_type: t2i|i2i, prompt, user_id, input_refs(相对 NFS 路径)};
// **不再发 base64/URL 的 image 字段**——输入由 new-api 统一物化落 NFS,只发相对 ref,门面校验后转
// image_path 交引擎直读。save_result_path / image_path 等引擎原生路径字段由门面 dictates;
// 状态 queued/assigned/running/done/failed/canceled。门面入口做 admission control:队列过深
// 返回 429 skip-retry(new-api 侧映射为 skip-retry,不重试放大反压)。
package gpustackplus

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/imagebilling"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/gpustackplus/nfsinput"
	taskgpustackplus "github.com/QuantumNous/new-api/relay/channel/task/gpustackplus"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/mediastore"
	"github.com/QuantumNous/new-api/service/moderation"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

// 轮询参数:生图(z-image ~8s / qwen-edit 热态 ~22-38s、冷启含加载可达分钟级)
// 远快于视频,3s 起轮、每 3s 一次、上限 ~5 分钟。
const (
	pollInitialDelay = 3 * time.Second
	pollInterval     = 3 * time.Second
	pollMaxSteps     = 100
)

// 反压加固常量(见 docs/gpustackplus-sync-image-backpressure.md §A2/D)。
const (
	// maxQueuedWait 任务仍停留在 QUEUED(尚未 ASSIGNED/RUNNING)的容忍上限;超过即
	// skip-retry「系统繁忙」,不死等到 5 分钟上限。进入 RUNNING 后此阈值不再生效。
	maxQueuedWait = 25 * time.Second
	// imageBlockingConcurrency 图片阻塞路径(pollUntilDone)的并发上限;超额快速 429,
	// 不排队占 goroutine。按集群产能保守取值,洪峰下保护 new-api 自身。
	imageBlockingConcurrency = 32
)

// imageBlockingSem 图片阻塞路径信号量(§D)。缓冲满 → 直接快速 429 skip-retry。
var imageBlockingSem = make(chan struct{}, imageBlockingConcurrency)

// 慢图片模型的按模型轮询预算。
//
// 上面那组常量的前提是「图片快、视频慢」:z-image ~8s、qwen-image-edit ~40s,所以 25s
// 的 QUEUED 容忍是个有用的快速失败信号,5 分钟上限也绰绰有余。HunyuanImage-3.0 打破了
// 这个前提——4×A100 上端到端约 110s(AR think/recaption ~90s + 8 步 DiT ~12s,见
// vllm-omni docs/实验报告/vLLM-Omni-HunyuanImage3-A100-NF4-实验与优化复盘.md §11.2),
// 而且它的真实并发是 1(两 stage 各 max_num_seqs=1,再加跨引擎互斥)。用默认预算的后果:
//   - 第 2 个并发请求排队 ~110s ≫ 25s,必被 skip-retry「系统繁忙」;
//   - 排到第 3 个约 330s,撞穿 3+100×3=303s 的轮询上限。
//
// 冷启更极端:两引擎 init+sleep 合计约 260s,期间任何请求都会先撞 QUEUED 超时。
//
// 不直接把上面的常量调大,因为那会让 z-image / qwen-image-edit 也容忍数分钟排队,
// 反压就废了。这里按模型名子串命中一组更宽的预算,语义与 gpustack 侧
// lightx2v_model_queue_wait_seconds 的匹配方式一致(大小写不敏感子串)。
//
// 三个值都可用环境变量热调,不必重新出包。注意 gpustack 门面侧的准入
// (lightx2v_model_queue_wait_seconds)是独立的第二道卡口,两边都要放开才生效。
var (
	// slowImageModels 逗号分隔的模型名子串;命中任一即用 slow 预算。
	slowImageModels = common.GetEnvOrDefaultString(
		"GPUSTACKPLUS_SLOW_IMAGE_MODELS", "hunyuan-image-3,hunyuanimage-3")
	// slowImageQueuedWaitSeconds 慢模型的 QUEUED 滞留容忍:要能覆盖前面一个在跑的
	// 请求(~110s)加余量,又不至于让客户端无限期挂着。
	slowImageQueuedWaitSeconds = common.GetEnvOrDefault(
		"GPUSTACKPLUS_SLOW_IMAGE_QUEUED_WAIT_SECONDS", 240)
	// slowImagePollMaxSteps 慢模型的总轮询步数:3s 起轮 + 每 3s 一次,200 步约 10 分钟,
	// 覆盖「排队一个 + 自己跑」的 ~220s 并给冷启留余量。
	slowImagePollMaxSteps = common.GetEnvOrDefault(
		"GPUSTACKPLUS_SLOW_IMAGE_POLL_MAX_STEPS", 200)
)

// imagePollBudget 一次阻塞轮询的时间预算。
type imagePollBudget struct {
	queuedWait time.Duration
	maxSteps   int
}

// pollBudgetFor 按模型名挑轮询预算:命中慢模型清单用宽预算,否则用默认(快)预算。
// 空模型名走默认,保持既有行为。
func pollBudgetFor(modelName string) imagePollBudget {
	budget := imagePollBudget{queuedWait: maxQueuedWait, maxSteps: pollMaxSteps}
	name := strings.ToLower(strings.TrimSpace(modelName))
	if name == "" {
		return budget
	}
	for _, key := range strings.Split(slowImageModels, ",") {
		key = strings.ToLower(strings.TrimSpace(key))
		if key == "" || !strings.Contains(name, key) {
			continue
		}
		if slowImageQueuedWaitSeconds > 0 {
			budget.queuedWait = time.Duration(slowImageQueuedWaitSeconds) * time.Second
		}
		if slowImagePollMaxSteps > 0 {
			budget.maxSteps = slowImagePollMaxSteps
		}
		return budget
	}
	return budget
}

// busyRetryErr 反压/繁忙类快速失败:400/429 且 skip-retry,避免 new-api 渠道重试放大反压。
// 计费为纯后置(image_handler.PostTextConsumeQuota 在 DoResponse 成功之后),这些失败路径
// 走不到计费,一分不扣(见设计文档 §A0)。
func busyRetryErr(msg string, status int) *types.NewAPIError {
	return types.NewErrorWithStatusCode(errors.New(msg), types.ErrorCodeInvalidRequest, status, types.ErrOptionWithSkipRetry())
}

// submitResponse 门面提交接口返回(_public 形态)。
type submitResponse struct {
	TaskID string `json:"task_id"`
	Status string `json:"status"`
}

// statusResponse 门面状态接口返回;done 时 nfs_path 为成品绝对路径。
type statusResponse struct {
	TaskID    string `json:"task_id"`
	Status    string `json:"status"`
	NFSPath   string `json:"nfs_path"`
	Error     string `json:"error"`
	ErrorType string `json:"error_type"`
	// Billable usage reported by the engine and forwarded verbatim by the facade
	// (vllm-omni usage contract). Kept raw: the shape is the vendor's
	// {input_tokens_details{text,image}, output_tokens_details{image}, ...} object, and
	// parsing it here would tie the gateway to one model's field layout.
	Usage json.RawMessage `json:"usage"`
}

// engineImageUsage parses the engine's usage record into the official MiniMax image
// shape for the client-facing response. The engine payload already IS that shape, so
// this is a straight decode rather than a field-by-field translation.
//
// Kept separate from engineUsageToDTO on purpose: billing needs the gateway's dto.Usage
// (prompt/completion + detail splits the quota formula understands), while the response
// must look like the vendor's contract. Deriving both from the same raw bytes means the
// number a customer sees and the number we charge can never diverge.
func engineImageUsage(raw json.RawMessage) (*dto.ImageUsage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var usage dto.ImageUsage
	if err := common.Unmarshal(raw, &usage); err != nil {
		return nil, false
	}
	if usage.InputTokens == 0 && usage.OutputTokens == 0 {
		return nil, false
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.InputTokens + usage.OutputTokens
	}
	return &usage, true
}

// engineUsageToDTO maps the engine's usage record onto the gateway's dto.Usage.
//
// The engine is the single source of truth for token counts: it tokenizes the prompt
// and owns the diffusion canvas, so re-deriving counts from request parameters here
// would disagree with it exactly where billing matters (canvas floors, reference image
// downsampling). Unknown/absent fields are left zero; UsageSource marks the record as
// measured so the image settle path does not substitute its 1-token placeholder.
func engineUsageToDTO(raw json.RawMessage) (*dto.Usage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var payload struct {
		GeneratedImages int `json:"generated_images"`
		TotalTokens     int `json:"total_tokens"`
		InputTokens     int `json:"input_tokens"`
		OutputTokens    int `json:"output_tokens"`
		InputDetails    struct {
			TextTokens  int `json:"text_tokens"`
			ImageTokens int `json:"image_tokens"`
		} `json:"input_tokens_details"`
		OutputDetails struct {
			ImageTokens int `json:"image_tokens"`
		} `json:"output_tokens_details"`
		UsageSource  string `json:"usage_source"`
		UsageVersion string `json:"usage_version"`
	}
	if err := common.Unmarshal(raw, &payload); err != nil {
		return nil, false
	}
	if payload.InputTokens == 0 && payload.OutputTokens == 0 {
		// A zeroed record is indistinguishable from "engine reported nothing"; treating
		// it as measured would under-bill to zero instead of falling back loudly.
		return nil, false
	}
	source := payload.UsageSource
	if source == "" {
		source = "engine"
	}
	usage := &dto.Usage{
		PromptTokens:     payload.InputTokens,
		CompletionTokens: payload.OutputTokens,
		TotalTokens:      payload.TotalTokens,
		InputTokens:      payload.InputTokens,
		OutputTokens:     payload.OutputTokens,
		UsageSemantic:    "openai",
		UsageSource:      source,
	}
	usage.PromptTokensDetails.TextTokens = payload.InputDetails.TextTokens
	usage.PromptTokensDetails.ImageTokens = payload.InputDetails.ImageTokens
	usage.CompletionTokenDetails.ImageTokens = payload.OutputDetails.ImageTokens
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}
	return usage, true
}

type Adaptor struct {
	baseURL string
	apiKey  string
}

func (a *Adaptor) Init(info *relaycommon.RelayInfo) {
	a.baseURL = strings.TrimRight(info.ChannelBaseUrl, "/")
	a.apiKey = info.ApiKey
}

func (a *Adaptor) GetRequestURL(info *relaycommon.RelayInfo) (string, error) {
	// 分层图像走引擎的 chat/completions：只有它返回 N+1 张真 RGBA 分层
	// （合成图 + N 层，层带透明通道）；任务 API 按 facade 契约只落第一张。
	// 标记由 ConvertImageRequest 置位，转换先于拼 URL。
	if info != nil && info.LayeredImage {
		return fmt.Sprintf("%s/v1/chat/completions", strings.TrimRight(info.ChannelBaseUrl, "/")), nil
	}
	return fmt.Sprintf("%s/v1/videos", strings.TrimRight(info.ChannelBaseUrl, "/")), nil
}

func (a *Adaptor) SetupRequestHeader(c *gin.Context, req *http.Header, info *relaycommon.RelayInfo) error {
	channel.SetupApiRequestHeader(info, c, req)
	req.Set("Content-Type", "application/json")
	if info.ApiKey != "" {
		req.Set("Authorization", "Bearer "+info.ApiKey)
	}
	// Carry the gateway request id so the engine can echo it back and both sides can be
	// reconciled later; without it a bill line cannot be traced to an engine log line.
	if info.RequestId != "" {
		req.Set(common.RequestIdKey, info.RequestId)
	}
	return nil
}

// ConvertImageRequest 构造门面生图提交体:generations → t2i;edits → i2i。
// i2i 的底图(base64 / data-uri / multipart 文件 / URL)统一物化落 NFS,发 input_refs
// 相对路径(不再发 base64/URL 给门面)。物化顺序:先写全部输入 → 再返回 body 供提交。
func obsAuditDisabledError() *types.NewAPIError {
	return types.NewErrorWithStatusCode(
		errors.New("该渠道未启用 OBS 产物审核（或模型范围 / 图片审核节点不可用），无法交付自建模型产物"),
		"output_obs_audit_disabled",
		http.StatusServiceUnavailable,
		types.ErrOptionWithSkipRetry(),
	)
}

func (a *Adaptor) ConvertImageRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest) (any, error) {
	// 成品只落 SFS,必须经 OBS 才能对外提供 URL——存储关闭时提前拒绝,不占用 GPU。
	if !mediastore.Enabled() {
		return nil, errors.New("媒体存储未启用，暂无法对外提供成品 URL，请联系管理员")
	}
	if strings.TrimSpace(request.Prompt) == "" {
		return nil, errors.New("prompt is required")
	}
	modelName := firstNonEmpty(info.UpstreamModelName, request.Model, info.OriginModelName)
	if modelName == "" {
		return nil, errors.New("model is required(渠道模型映射与请求 model 均为空)")
	}

	// 不校验 size:图片模型尺寸配置的 sizes 只供前端体验区做候选值(见
	// common/media_model_config.go 文件头),运营填的档位词/宽高比与客户端发的精确像素
	// 无法字符串比较,拦截会误伤合法请求。尺寸合法性交由引擎判定。

	body := map[string]any{
		"model":   modelName,
		"prompt":  request.Prompt,
		"user_id": userIDStr(info),
	}

	// 用户选的绝对尺寸 → 引擎的 target_shape:[height,width](引擎按 2 元素精确像素出图,
	// 优先于 aspect_ratio;不传则引擎回落到 aspect_ratio 离散分辨率表 / 输入图尺寸)。
	// z-image / qwen-image(t2i)与 qwen-image-edit(i2i)共用同一引擎 shape 逻辑,统一透传。
	var targetShape []int
	if w, h, ok := common.DimsFromSize(request.Size); ok {
		targetShape = []int{h, w}
	}

	// 随机种子:仅本渠道使用,故不加进共享 dto.ImageRequest(否则会被其它渠道的
	// ConvertImageRequest 原样转发给不认 seed 的上游而报错)。JSON 请求的未知字段落在
	// dto.Extra(其 MarshalJSON 不外泄 Extra),multipart(edits)从表单取。非空即透传
	// 给引擎(BaseTaskRequest.seed);留空则引擎自动随机。t2i/i2i 均适用。
	if seed, ok := imageSeedFrom(c, request); ok {
		body["seed"] = seed
	}

	// 负向提示词:同样仅本渠道使用(从 Extra / 表单读),非空才透传给引擎(BaseTaskRequest.negative_prompt)。
	if np := imageNegativePromptFrom(c, request); np != "" {
		body["negative_prompt"] = np
	}

	// 分层图像的拆层数。与 seed / negative_prompt 同一处境:只有本渠道消费,不进共享 dto,
	// 从 Extra(JSON)或表单(multipart edits)取。
	//
	// 不透传的后果是**静默无效果**:引擎按默认层数出图,而且它对非法层数
	// (合法区间 2~10)的 400 也永远不会发生——调用方传 layers=0/1/50 会拿到 200。
	if layers, ok := imageLayersFrom(c, request); ok {
		body["layers"] = layers
	}

	// HunyuanImage-3.0 提示词模式(bot_task / sys_type / system_prompt)。门面对这些键
	// 是通用透传(既不在 _CONTROL_KEYS 也不在 _ENGINE_OWNED_FIELDS),引擎的
	// ImageTaskRequest 已声明它们,所以这里放进 body 就能一路到底。不传即快档:
	// 引擎侧 bot_task 缺省为 None,requires_ar_generation(None) 为 False,AR 不唤醒。
	for _, key := range hunyuanPromptKeys {
		if v := imageStringExtraFrom(c, request, key); v != "" {
			body[key] = v
		}
	}

	// 画幅:纯比例(如 "16:9")直接透传 aspect_ratio(引擎按离散分辨率表出图);否则从
	// 精确像素约分兜底 aspect_ratio。有 target_shape 时引擎会优先用后者。
	//
	// t2i 与 i2i 共用同一套:引擎的 ImageTaskRequest 两条路径读的是同一个
	// aspect_ratio 字段,而它的默认值写死为 "16:9",不传就等于强制横屏 ——
	// qwen_image_runner.get_custom_shape 拿默认值查表命中 [1664,928] 就返回,
	// 那张表里"按原图尺寸算"的分支排在它后面,永远走不到。所以 i2i 曾出现 4:3
	// 底图出 16:9 成品、构图被重排。i2i 尤其不能只接 target_shape:多图融合
	// (hunyuan-image-3)时几张底图比例各异,输出画幅只能由调用方显式指定,而
	// 运营惯用的填法正是比例词。
	setImageShape := func() {
		if common.IsAspectRatio(request.Size) {
			body["aspect_ratio"] = common.NormalizeAspectRatio(request.Size)
		} else if ar := common.AspectRatioFromSize(request.Size); ar != "" {
			body["aspect_ratio"] = ar
		}
		if targetShape != nil {
			body["target_shape"] = targetShape
		}
	}

	// 分层图像（Design-Layer 一类）：引擎的 task API 只落一张，拿不到分层。
	// 走 chat/completions —— 它是唯一返回 N+1 张真 RGBA 分层的入口。
	// 判据与下面写 body 用的是**同一个**来源 imageLayersFrom（Extra 或 multipart 表单）：
	// 只读 Extra 的话，multipart 的 /v1/images/edits 会带着 layers 打进任务 API，
	// 校验能触发、但拿到的不是真分层——这种分叉比不传更难查。
	if n, ok := imageLayersFrom(c, request); ok && n >= 2 {
		// 层数范围必须在网关侧拦：chat 链路的 extra_body.num_layers 引擎不校验，
		// 传 50 会真的去生成 50 层，把卡打 OOM（线上实测 500 CUDA out of memory）。
		// 任务链路有 validate_layered_layers 兜底，chat 链路没有。
		if n > 10 {
			// 必须用 layeredBadRequest 包：裸 error 会被 ImageHelper 按
			// ConvertRequestFailed 的默认状态码变成 500，而这是客户端填错。
			return nil, layeredBadRequest(fmt.Errorf(
				"layers 超出范围：%d（允许 2~10）。这个上限必须在网关侧拦：chat 链路的引擎不做范围校验，会真的去生成那么多层并耗尽显存", n))
		}
		layeredBody, lErr := buildLayeredChatBody(c, info, request, modelName, n)
		if lErr != nil {
			return nil, lErr
		}
		info.LayeredImage = true
		return layeredBody, nil
	}

	// 非分层单图只能经 OBS 给 URL，没有非 OBS 回退。必须在发请求前确认准入，
	// 不能等 GPU 已出图、用户已等完才在 DoResponse 里返回 503。
	if !moderation.OutputMediaActive(info.UsingGroup, info.OriginModelName, info.GetChannelId()) {
		return nil, obsAuditDisabledError()
	}

	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations:
		body["task_type"] = "t2i"
		setImageShape()
	case relayconstant.RelayModeImagesEdits:
		taskType := "i2i"
		body["task_type"] = taskType
		refs, err := materializeEditInputs(c, info, taskType, modelName, request)
		if err != nil {
			return nil, err
		}
		body["input_refs"] = refs
		setImageShape()
	default:
		return nil, errors.New("图片生成仅支持 /v1/images/generations 与 /v1/images/edits")
	}
	return body, nil
}

// materializeEditInputs 把 i2i 的底图 / 可选蒙版统一物化落 NFS,返回 input_refs
// (field → 相对路径数组)。底图来源:JSON image/images(字符串/数组;URL 或 base64/data-uri)
// 或 multipart 的 image 文件。蒙版走 JSON mask 字段(单值);有蒙版时底图只允许 1 张(引擎约束)。
func materializeEditInputs(c *gin.Context, info *relaycommon.RelayInfo, taskType, modelName string, request dto.ImageRequest) (map[string][]string, error) {
	m := nfsinput.NewMaterializer(taskType, modelName, userIDStr(info), inputGroupID(info))

	imgs, imgFiles, err := collectEditImages(c, request)
	if err != nil {
		return nil, err
	}
	total := len(imgs) + len(imgFiles)
	if total == 0 {
		return nil, errors.New("图片编辑(i2i)必须提供底图:JSON 的 image/images 字段或 multipart 的 image 文件")
	}
	if total > nfsinput.MaxEditImageRefs {
		return nil, fmt.Errorf("图片编辑最多支持 %d 张底图,当前 %d 张", nfsinput.MaxEditImageRefs, total)
	}

	// 蒙版(可选,单值):有蒙版时底图必须恰好 1 张(引擎约束,new-api 侧防呆)。
	// 两种到达形态都认:JSON 的 mask 字段,以及 OpenAI 官方 SDK 走的 multipart mask 文件
	// (后者不在 dto.ImageRequest 里——GetAndValidOpenAIImageRequest 的 multipart 分支只解
	// prompt/model/n/quality/size/image,不认 mask,所以必须在这里直接从表单取,否则蒙版会被
	// 静默丢弃、出图看起来"成功"却没生效)。
	maskRaw := extractMask(request)
	maskFile := extractMaskFile(c)
	if (maskRaw != "" || maskFile != nil) && total != 1 {
		return nil, errors.New("带蒙版(mask)的图片编辑只允许 1 张底图")
	}

	multi := total > 1
	ctx := c.Request.Context()
	idx := 0
	// 多输入中途失败时回滚已写文件,避免孤儿(§N2 复审)。
	for _, s := range imgs {
		if err := m.AddString(ctx, nfsinput.FieldImage, idx, multi, s); err != nil {
			m.Cleanup()
			return nil, materializeErr(err)
		}
		idx++
	}
	for _, fh := range imgFiles {
		if err := m.AddMultipartFile(nfsinput.FieldImage, idx, multi, fh); err != nil {
			m.Cleanup()
			return nil, materializeErr(err)
		}
		idx++
	}
	switch {
	case maskRaw != "":
		if err := m.AddString(ctx, nfsinput.FieldImageMask, 0, false, maskRaw); err != nil {
			m.Cleanup()
			return nil, materializeErr(err)
		}
	case maskFile != nil:
		if err := m.AddMultipartFile(nfsinput.FieldImageMask, 0, false, maskFile); err != nil {
			m.Cleanup()
			return nil, materializeErr(err)
		}
	}
	return m.Refs(), nil
}

// extractMaskFile 取 multipart 表单里的蒙版文件(OpenAI /v1/images/edits 的官方形态)。
// 没有则返回 nil。字段名同时认 mask 与 mask[](部分客户端会加方括号)。
func extractMaskFile(c *gin.Context) *multipart.FileHeader {
	mf := c.Request.MultipartForm
	if mf == nil {
		if _, err := c.MultipartForm(); err != nil {
			return nil
		}
		mf = c.Request.MultipartForm
	}
	if mf == nil || mf.File == nil {
		return nil
	}
	for _, key := range []string{"mask", "mask[]"} {
		if files := mf.File[key]; len(files) > 0 {
			return files[0]
		}
	}
	return nil
}

// materializeErr 把物化错误(含 URL 下不到)统一归为 400 skip-retry,不提交任务、不重试。
func materializeErr(err error) *types.NewAPIError {
	return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}

// collectEditImages 从 edits 请求收集底图:JSON 的 image/images(字符串或字符串数组:URL 或
// base64/data-uri 字符串),以及 multipart 的 image/image[] 文件。字符串与文件分开返回,
// 由调用方按到达形态分别物化。
func collectEditImages(c *gin.Context, request dto.ImageRequest) ([]string, []*multipart.FileHeader, error) {
	var strs []string
	appendStr := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			strs = append(strs, s)
		}
	}
	parseRaw := func(raw []byte) {
		if len(raw) == 0 {
			return
		}
		var s string
		if err := common.Unmarshal(raw, &s); err == nil {
			appendStr(s)
			return
		}
		var arr []string
		if err := common.Unmarshal(raw, &arr); err == nil {
			for _, v := range arr {
				appendStr(v)
			}
		}
	}
	parseRaw(request.Image)
	parseRaw(request.Images)

	var files []*multipart.FileHeader
	if len(strs) == 0 {
		mf := c.Request.MultipartForm
		if mf == nil {
			if _, err := c.MultipartForm(); err == nil {
				mf = c.Request.MultipartForm
			}
		}
		if mf != nil && mf.File != nil {
			files = append(files, mf.File["image"]...)
			files = append(files, mf.File["image[]"]...)
		}
	}
	return strs, files, nil
}

// extractMask 取可选蒙版(JSON mask 字段:URL 或 base64/data-uri 字符串)。空则返回 ""。
func extractMask(request dto.ImageRequest) string {
	if len(request.Mask) == 0 {
		return ""
	}
	var s string
	if err := common.Unmarshal(request.Mask, &s); err == nil {
		return strings.TrimSpace(s)
	}
	return ""
}

// imageSeedFrom 取随机种子(仅本渠道消费,不放共享 dto):
// JSON 请求 → dto.Extra["seed"](未知字段);multipart(edits)→ 表单 seed 字段。
// 返回 (seed, true) 表示显式提供了合法整数种子;否则 (0, false)。
func imageSeedFrom(c *gin.Context, request dto.ImageRequest) (int64, bool) {
	if raw, ok := request.Extra["seed"]; ok && len(raw) > 0 {
		// 解到 *int64:JSON 的 null 会得到 nil(视为未提供,交引擎随机),
		// 只有真正的整数才算显式指定;避免把 "seed": null 误判成 seed=0。
		var v *int64
		if err := common.Unmarshal(raw, &v); err == nil && v != nil {
			return *v, true
		}
	}
	if s := strings.TrimSpace(c.PostForm("seed")); s != "" {
		if v, err := strconv.ParseInt(s, 10, 64); err == nil {
			return v, true
		}
	}
	return 0, false
}

// imageLayersFrom 取分层图像的拆层数。
// JSON 请求 → dto.Extra["layers"];multipart(edits)→ 表单字段 layers。
// 数字与数字字符串两种到达形态都认(客户端/skill 两种写法都出现过)。
func imageLayersFrom(c *gin.Context, request dto.ImageRequest) (int, bool) {
	// JSON：解析规则与计费侧同源，避免「路由认、计费不认」这种分叉
	if n, ok := imagebilling.LayersWithPresence(&request); ok {
		return n, true
	}
	if s := strings.TrimSpace(c.PostForm("layers")); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			return n, true
		}
	}
	return 0, false
}

// imageNegativePromptFrom 取负向提示词(仅本渠道消费,不放共享 dto):
// JSON 请求 → dto.Extra["negative_prompt"];multipart(edits)→ 表单字段。空则返回 ""。
func imageNegativePromptFrom(c *gin.Context, request dto.ImageRequest) string {
	if raw, ok := request.Extra["negative_prompt"]; ok && len(raw) > 0 {
		var s string
		if err := common.Unmarshal(raw, &s); err == nil {
			return strings.TrimSpace(s)
		}
	}
	return strings.TrimSpace(c.PostForm("negative_prompt"))
}

// hunyuanPromptKeys HunyuanImage-3.0 的提示词模式开关(仅本渠道消费,不放共享 dto)。
//
// bot_task 决定引擎的自回归阶段跑不跑:image/vanilla 直接去噪,
// recaption/think/think_recaption 先让 AR 改写提示词、预测输出比例。
// sys_type / system_prompt 是配套的系统提示词覆盖。
//
// 但 2026-09-07 起现网 hunyuan-image-3 已切 DiT 单引擎常驻(GPUStack 后端参数
// --deploy-config /deploy-configs/hunyuan_image3_dit_a100_40g_resident.yaml),
// 部署里根本没有 AR 引擎,这三个键传上去会被【静默忽略】——不报错、也不生效。
// 提示词增强改由外部完成。要重新启用需先把后端参数切回
// --residency-config /deploy-configs/hunyuan_image3_a100_40g_residency.yaml。
//
// 透传逻辑仍然保留而不是删掉:代码本身是对的(白名单+默认不传,不传即快档),
// 留着的成本是零,删了反而让切回 residency 档时要重写。
//
// 白名单而非全量透传 Extra:Extra 装的是客户端发来的任意字段,而引擎侧的
// ImageTaskRequest 是 extra="allow" 的,会照单全收——全量透传等于把引擎的参数面
// 完全暴露给外部调用方。加字段只是往这个数组里补一行。
var hunyuanPromptKeys = []string{"bot_task", "sys_type", "system_prompt"}

// imageStringExtraFrom 取一个仅本渠道消费的字符串参数:
// JSON 请求 → dto.Extra[key];multipart(edits)→ 表单字段。空则返回 ""。
// 与 imageSeedFrom / imageNegativePromptFrom 同构:未知字段落在 dto.Extra 且其
// MarshalJSON 不外泄 Extra,所以这里挑出来塞进本渠道 body 不会污染其它渠道。
func imageStringExtraFrom(c *gin.Context, request dto.ImageRequest, key string) string {
	if raw, ok := request.Extra[key]; ok && len(raw) > 0 {
		var s string
		if err := common.Unmarshal(raw, &s); err == nil {
			return strings.TrimSpace(s)
		}
	}
	return strings.TrimSpace(c.PostForm(key))
}

// userIDStr new-api 终端用户 id(字符串);与门面 user_id / NFS 路径 <user_id> 段一致。
func userIDStr(info *relaycommon.RelayInfo) string {
	return fmt.Sprintf("%d", info.UserId)
}

// inputGroupID 唯一 input-group id:优先 PublicTaskID,空则新 uuid。
// ⚠️ PublicTaskID 是内嵌 *TaskRelayInfo 上的字段,只有 task(视频)链路才初始化它;
// 图片同步链路 info.TaskRelayInfo 为 nil,直接读 info.PublicTaskID 会空指针 panic。
// 故先判 TaskRelayInfo 是否存在,图片链路一律用新 uuid。
func inputGroupID(info *relaycommon.RelayInfo) string {
	if info.TaskRelayInfo != nil && strings.TrimSpace(info.PublicTaskID) != "" {
		return info.PublicTaskID
	}
	return common.GetUUID()
}

func (a *Adaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (any, error) {
	resp, err := channel.DoApiRequest(a, c, info, requestBody)
	if err != nil {
		return nil, err
	}
	// 门面 admission control:队列过深返回 429。image_handler 会在 DoResponse 之前对非 200
	// 短路(RelayErrorHandler),故在此拦截 429 → skip-retry,防止渠道重试放大反压。
	if resp != nil && resp.StatusCode == http.StatusTooManyRequests {
		b, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		msg := strings.TrimSpace(string(b))
		if msg == "" {
			msg = "系统繁忙,请稍后再试"
		}
		return nil, busyRetryErr(msg, http.StatusTooManyRequests)
	}
	return resp, nil
}

func (a *Adaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, err *types.NewAPIError) {
	// 语音合成走同源但独立的一条同步链路(见 speech.go):同样是提交→轮询→取成品,
	// 但成品是二进制音频、不经 OBS,且用独立信号量。
	if info.RelayMode == relayconstant.RelayModeAudioSpeech {
		return a.doSpeechResponse(c, resp, info)
	}
	// 分层图像：上游是 chat/completions 的同步响应，不走提交/轮询。
	// 必须在下面的 RelayMode 判定之前分支——分层请求虽然是 /v1/images/* 进来的，
	// 但它的上游形态和任务链路完全不同。
	if info.LayeredImage {
		return a.doLayeredImageResponse(c, resp, info)
	}
	if info.RelayMode != relayconstant.RelayModeImagesGenerations &&
		info.RelayMode != relayconstant.RelayModeImagesEdits {
		return nil, types.NewError(errors.New("图片生成仅支持 /v1/images/generations 与 /v1/images/edits"), types.ErrorCodeInvalidRequest)
	}

	// 1) 读提交响应,取 upstream task_id。
	taskID, apiErr := parseSubmitTaskID(resp)
	if apiErr != nil {
		return nil, apiErr
	}

	// 2) 并发上限(§D):图片阻塞路径信号量,满 → 快速 429 skip-retry,不排队占 goroutine。
	//    尽力取消已提交但排不上号的门面任务,不留孤儿。
	select {
	case imageBlockingSem <- struct{}{}:
		defer func() { <-imageBlockingSem }()
	default:
		a.cancelTask(c.Request.Context(), taskID)
		return nil, busyRetryErr("系统繁忙,请稍后再试", http.StatusTooManyRequests)
	}

	// 3) 阻塞轮询直到完成/失败(带 QUEUED 超时兜底 + 断开感知 + 超时/断开尽力 cancel)。
	//    预算按模型挑:慢模型(HunyuanImage-3.0 级 ~110s)不能用快模型的 25s/303s 卡口。
	st, pErr := a.pollUntilDone(c, taskID,
		pollBudgetFor(firstNonEmpty(info.UpstreamModelName, info.OriginModelName)))
	if pErr != nil {
		if be, ok := pErr.(*types.NewAPIError); ok {
			return nil, be
		}
		return nil, types.NewError(pErr, types.ErrorCodeBadResponse)
	}
	if st.NFSPath == "" {
		return nil, types.NewError(errors.New("生图完成但门面未返回 nfs_path"), types.ErrorCodeBadResponse)
	}
	// 自建渠道的同步成品只有 NFS 路径，只能落 OBS 才能给 URL。没有启用 OBS
	// 产物审核就不允许把它挂到我方 OBS 上；这条链路也没有上游 URL 可直接交付。
	if !moderation.OutputMediaActive(info.UsingGroup, info.OriginModelName, info.GetChannelId()) {
		return nil, obsAuditDisabledError()
	}

	// 4) 落 OBS,拿签名 URL。obsKey 留给同步任务记录当结果引用(签名 URL 有有效期、不能存库)。
	signed, obsKey, sErr := service.PersistImageNFSToOBS(c.Request.Context(), info.UserId, info.UsingGroup, st.NFSPath)
	if sErr != nil {
		return nil, types.NewError(sErr, types.ErrorCodeBadResponse)
	}
	relaycommon.AppendSyncImageOBSKeys(c, obsKey)

	// 4.5) 产物审核(挂载点 D-2,§12.4.3)。**必须在写响应之前**——第 5 步的
	//      IOCopyBytesGracefully 一旦执行,字节就在线上了,再判违规也收不回来。
	//
	//      放在落 OBS 之后是有意的:这里手上的 signed 是我方短时效签名 URL,
	//      判定节点拉得到;而落盘前只有一个 NFS 路径,判定节点访问不了。
	mr := moderation.ModerateOBSImageOutput(c.Request.Context(), &moderation.Request{
		UserId:    info.UserId,
		ChannelId: info.ChannelId,
		// 用户名与令牌跟文本侧同源(controller/relay.go)。少了它记录里「用户」列
		// 只剩裸 ID,同一个人的文本侧记录却显示用户名,两边对不上号。
		Username:  common.GetContextKeyString(c, constant.ContextKeyUserName),
		TokenId:   info.TokenId,
		Group:     info.UsingGroup,
		ModelName: info.OriginModelName,
		RequestId: info.RequestId,
	}, obsKey)
	if mr.Blocked || mr.Unavailable {
		errorCode := types.ErrorCode("output_content_filtered")
		statusCode := http.StatusBadRequest
		if mr.Unavailable {
			errorCode = types.ErrorCodeModerationUnavailable
			statusCode = http.StatusServiceUnavailable
		} else {
			// 照常计费,不退款: 内容拦截不是基础设施故障,标记留给 ImageHelper,
			// 不打标记标准错误路径会把预扣退掉。
			relaycommon.MarkOutputModerationBlocked(c)
		}
		// 照常计费:产物被拦,但算力已经花掉。用量仍以引擎实测为准,缺省才退回占位值。
		if usage, ok := engineUsageToDTO(st.Usage); ok {
			return usage, types.NewErrorWithStatusCode(
				errors.New(mr.Reason),
				errorCode,
				statusCode,
				types.ErrOptionWithSkipRetry(),
			)
		}
		return &dto.Usage{PromptTokens: 1, TotalTokens: 1}, types.NewErrorWithStatusCode(
			errors.New(mr.Reason),
			errorCode,
			statusCode,
			types.ErrOptionWithSkipRetry(),
		)
	}

	// 5) 组 OpenAI 图片响应写回客户端。
	// 引擎实测用量：先算出来，再连同图片一起写进响应 —— 官方 API 同样回 usage，
	// 客户端要能据此预估费用；拿不到（老引擎/无 usage）时省略字段。
	engineUsage, hasEngineUsage := engineUsageToDTO(st.Usage)
	imgResp := dto.ImageResponse{
		Created: info.StartTime.Unix(),
		Data:    []dto.ImageData{{Url: signed}},
	}
	if imageUsage, ok := engineImageUsage(st.Usage); ok {
		imgResp.Usage = imageUsage
	}
	jsonBytes, mErr := common.Marshal(imgResp)
	if mErr != nil {
		return nil, types.NewOpenAIError(mErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}
	service.IOCopyBytesGracefully(c, resp, jsonBytes)

	// Billing: prefer the engine's measured usage. The placeholder below only exists
	// for engines that report nothing (it keeps the ratio path from multiplying by 0).
	if hasEngineUsage {
		return engineUsage, nil
	}
	return &dto.Usage{PromptTokens: 1, TotalTokens: 1}, nil
}

// pollUntilDone 轮询门面 GET /v1/videos/{id} 直到 done/failed/canceled 或超时。
// 反压加固(§A2/B/C):
//   - QUEUED 滞留超 budget.queuedWait(仍未 ASSIGNED/RUNNING)→ skip-retry「系统繁忙」+ 尽力 cancel;
//   - 每轮等待用 select 监听 ctx.Done():客户端断开 → 停轮 + 尽力 cancel;
//   - 撞 budget.maxSteps 上限 → 尽力 cancel。
//
// budget 由 pollBudgetFor(模型名) 决定:快模型用默认常量,慢模型(如 HunyuanImage-3.0)
// 用更宽的预算,避免 110s 级模型被 25s 的 QUEUED 卡口误判为繁忙。
//
// 返回 *types.NewAPIError 时上层直接透传(保留 skip-retry / 状态码)。
func (a *Adaptor) pollUntilDone(c *gin.Context, taskID string, budget imagePollBudget) (*statusResponse, error) {
	ctx := c.Request.Context()
	client := service.GetHttpClient()
	uri := fmt.Sprintf("%s/v1/videos/%s", a.baseURL, taskID)

	queuedSince := time.Now() // 首次观测到 QUEUED 的起点;进入 RUNNING 后清零
	enteredRunning := false

	if !sleepOrDone(ctx, pollInitialDelay) {
		a.cancelTask(context.Background(), taskID)
		return nil, errClientGone()
	}
	for step := 0; step < budget.maxSteps; step++ {
		st, err := a.fetchStatus(ctx, client, uri)
		if err != nil {
			if !sleepOrDone(ctx, pollInterval) {
				a.cancelTask(context.Background(), taskID)
				return nil, errClientGone()
			}
			continue
		}
		switch strings.ToLower(strings.TrimSpace(st.Status)) {
		case "done", "completed", "succeed", "success":
			return st, nil
		case "failed", "cancelled", "canceled", "error":
			// 本函数同时服务图片与语音/音乐任务,用中性措辞;写成"生图失败"会让
			// TTS 客户端看到一条莫名其妙的报错(实测:语音请求回"生图失败: Breeze ...")。
			return nil, fmt.Errorf("任务失败: %s", firstNonEmpty(st.Error, st.ErrorType, "task failed"))
		case "assigned", "running", "processing", "in_progress":
			// 已派发实例(assigned)或已在算(running):越过队列,QUEUED 超时不再约束。
			enteredRunning = true
		default:
			// queued/pending/submitted/未知:仍在排队,受 QUEUED 超时兜底约束(§A2)。
			if !enteredRunning && time.Since(queuedSince) > budget.queuedWait {
				a.cancelTask(context.Background(), taskID)
				return nil, busyRetryErr("系统繁忙,请稍后再试", http.StatusTooManyRequests)
			}
		}
		if !sleepOrDone(ctx, pollInterval) {
			a.cancelTask(context.Background(), taskID)
			return nil, errClientGone()
		}
	}
	// 撞轮询上限:尽力 cancel,不留孤儿输出、不空烧 GPU。返回 skip-retry(§C)——
	// 否则 DoResponse 会把它包成可重试 500,relay 立刻再提交一个 GPU 任务,放大反压。
	a.cancelTask(context.Background(), taskID)
	return nil, busyRetryErr("生图超时,请稍后再试", http.StatusGatewayTimeout)
}

// errClientGone 客户端断开:skip-retry(客户端已走,重试无意义),不计费。
func errClientGone() *types.NewAPIError {
	return types.NewErrorWithStatusCode(errors.New("客户端已断开连接"), types.ErrorCodeInvalidRequest, http.StatusRequestTimeout, types.ErrOptionWithSkipRetry())
}

// sleepOrDone 等待 d,或在 ctx 取消(客户端断开)时提前返回 false(§B)。
func sleepOrDone(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// cancelTask best-effort 调门面 POST /v1/videos/{id}/cancel;失败仅记日志(§B/C)。
// 用独立 context(不复用可能已取消的请求 ctx),带短超时。
func (a *Adaptor) cancelTask(_ context.Context, taskID string) {
	if strings.TrimSpace(taskID) == "" {
		return
	}
	cctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	uri := fmt.Sprintf("%s/v1/videos/%s/cancel", a.baseURL, taskID)
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, uri, nil)
	if err != nil {
		common.SysLog(fmt.Sprintf("[gpustackplus] build cancel request failed for task %s: %v", taskID, err))
		return
	}
	if a.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+a.apiKey)
	}
	resp, err := service.GetHttpClient().Do(req)
	if err != nil {
		common.SysLog(fmt.Sprintf("[gpustackplus] cancel task %s failed: %v", taskID, err))
		return
	}
	_ = resp.Body.Close()
}

func (a *Adaptor) fetchStatus(ctx context.Context, client *http.Client, uri string) (*statusResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}
	if a.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+a.apiKey)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("status endpoint %d: %s", resp.StatusCode, string(body))
	}
	var st statusResponse
	if err := common.Unmarshal(body, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func (a *Adaptor) GetModelList() []string { return ModelList }
func (a *Adaptor) GetChannelName() string { return ChannelName }

// ConvertAudioRequest 语音合成(TTS)同步兼容层的入口,实现见 speech.go。
// 转写 / 翻译(audio/transcriptions、audio/translations)门面没有对应能力,不支持。
func (a *Adaptor) ConvertAudioRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.AudioRequest) (io.Reader, error) {
	if info.RelayMode != relayconstant.RelayModeAudioSpeech {
		return nil, errors.New("音频生成仅支持 /v1/audio/speech")
	}
	reader, err := a.convertSpeechRequest(c, info, request)
	if err != nil {
		// 组包阶段的失败都是请求本身的问题(参数非法、参考音下不到、写盘失败),
		// 不是网关故障:包成 400 skip-retry,别让客户端看到 500。
		return nil, speechBadRequest(err)
	}
	return reader, nil
}

// ————— 以下模式不适用于本渠道 —————
//
// 本渠道只有图片/视频/音乐/语音生成能力,没有任何文本模型。客户端拿生成类模型去打
// /v1/chat/completions 之类的文本端点时,早前一律返回裸的 "not available",既没说
// 为什么不行,也没说该换哪个端点,且被包成 500 看着像网关故障。现在按模型在体验区
// 配置里声明的 task_type 反查出正确端点写进报错,状态码改 400(用错端点是客户端问题)。

// selfHostedDocsURL 自部署模型接口文档,报错里附给用户自查。
const selfHostedDocsURL = "https://maasdocs.ovaijisuan.com/zh/docs/api/ai-model/self-hosted-overview"

// taskTypeEndpoints 少数 task_type 有专属端点;其余(视频各式玩法与音乐)统一走任务提交口。
var taskTypeEndpoints = map[string]string{
	"t2i": "POST /v1/images/generations",
	"i2i": "POST /v1/images/edits",
	"tts": "POST /v1/audio/speech",
}

const videoTaskEndpoint = "POST /v1/video/generations"

// inferFallbackTaskType 是 task Adaptor InferTaskType 的兜底返回值。名字没命中任何
// 任务 token 时它也返回这个值,所以拿它当"推断成功"会把未知模型一律指向视频端点。
// 须与 relay/channel/task/gpustackplus 的 inferTaskType default 分支保持一致。
const inferFallbackTaskType = "t2v"

// inferredIsConclusive 判断名字推断出的 task_type 是不是"真认出来了"。
// 兜底值 t2v 有歧义:既可能是名字里真带 t2v(wan2.2-t2v 这类,推断可信),
// 也可能是什么都没匹配上(推断无效)。InferTaskType 不区分这两者 —— 它的 t2v 来自
// default 分支,没有显式 t2v case —— 所以这里补一道:名字里确实含 t2v 才采信。
func inferredIsConclusive(inferName, inferred string) bool {
	if inferred != inferFallbackTaskType {
		return true
	}
	return strings.Contains(strings.ToLower(inferName), inferFallbackTaskType)
}

func endpointForTaskType(taskType string) string {
	if ep, ok := taskTypeEndpoints[taskType]; ok {
		return ep
	}
	return videoTaskEndpoint
}

// endpointsForTaskTypes 一个模型可能挂多个玩法,去重后保序列出对应端点。
func endpointsForTaskTypes(taskTypes []string) []string {
	endpoints := make([]string, 0, len(taskTypes))
	seen := map[string]bool{}
	for _, tt := range taskTypes {
		if ep := endpointForTaskType(tt); !seen[ep] {
			seen[ep] = true
			endpoints = append(endpoints, ep)
		}
	}
	return endpoints
}

// unsupportedEndpointError 组装"你走错端点了"的报错。
//
// 玩法是请求的属性而非模型的属性,一个模型可能挂多个 task_type(见
// common.PlaygroundTaskTypeCandidates 的注释),所以这里给的是候选端点集合,不强行收敛。
// 模型没配进体验区时查不到候选,退化成列出本渠道全部端点。
func unsupportedEndpointError(info *relaycommon.RelayInfo, attempted string) error {
	// 两个名字刻意分开,别合并成一个(task Adaptor 的 taskTypeOfRequest 注释警告过):
	//   configName 查体验区配置 —— 配置按**公开名**键控,映射不改 OriginModelName;
	//   inferName  喂名字推断   —— 该用当下最准的名字,即映射后的上游部署名,
	//                              任务 token(ref2va / swiftvr / tts …)只在它里面。
	// 渠道做了模型重定向时两者不同:公开名 my-video → 上游 minimax-h3-ref2va,
	// 拿公开名去推断只会落 t2v 兜底。
	var configName, inferName string
	if info != nil {
		configName = info.OriginModelName
		inferName = firstNonEmpty(info.UpstreamModelName, info.OriginModelName)
	}
	modelName := firstNonEmpty(configName, inferName)

	// 面向终端用户的措辞:只说「哪个模型、不能用哪个端点、该用哪个」。
	//   - 不出现渠道名(gpustackplus 是内部实现名,用户既不知道也不需要知道,
	//     而且它本身就属于打码机制要挡的内部信息);
	//   - 不出现「体验区」这类后台概念;
	//   - 用 task_type 的原词而非「玩法」—— 前者是 API 文档里的参数名,用户对得上。
	var b strings.Builder
	fmt.Fprintf(&b, "模型 %s 不是文本模型,不能用 %s。", firstNonEmpty(modelName, "(未指定)"), attempted)

	// 与任务 Adaptor 的 task_type 解析同序:体验区声明优先,查不到就退回名字推断。
	// 直连 API 的模型多半没配体验区(用户看到的正是这一类),名字推断是它们唯一的线索。
	taskTypes := common.PlaygroundTaskTypeCandidates(configName)
	inferred := taskgpustackplus.InferTaskType(inferName)
	switch {
	case len(taskTypes) > 0:
		fmt.Fprintf(&b, "它支持的任务类型是 %s,请改用 %s。",
			strings.Join(taskTypes, " / "), strings.Join(endpointsForTaskTypes(taskTypes), " 或 "))
	case inferName != "" && inferred != "" && inferredIsConclusive(inferName, inferred):
		// 名字里带任务 token(ref2va / swiftvr / tts / edit …)才算命中,措辞用"推断"
		// 而非"声明",提醒这不是权威答案。
		fmt.Fprintf(&b, "按模型名推断它是 %s 类任务,请改用 %s。", inferred, endpointForTaskType(inferred))
	default:
		// 判不出任务类型时不给端点建议:前半句已经点明了不能用哪个端点,
		// 再列一串候选让用户自己挑,既没帮上忙,又等于承认网关也不知道。剩下的交给文档。
		//
		// 两种情况都落这里:
		//   1. 模型没配进体验区,名字也推不出(t2v 既是真实任务又是 InferTaskType
		//      的兜底值,名字里没有 t2v token 时分不清是哪种);
		//   2. 模型**配了**体验区但查不到候选 —— 语音就是这样:AudioModelConfig 的
		//      tab key 是 emotion/synthesis/dialogue/design,而 constant 的
		//      taskTypeToPlaygroundTab 里没有它们(tts 四格共用一个 task_type,
		//      故意不做映射),于是 PlaygroundTaskTypeCandidates 恒为空。
	}
	fmt.Fprintf(&b, "接口文档:%s", selfHostedDocsURL)

	// 400 且 skip-retry:客户端用错端点,换个渠道重试同样不可能成功。
	// 用 ErrorCodeEndpointNotSupported 而非通用的 BadRequestBody,除了语义更贴切,
	// 还因为它在 skipsMasking 豁免集里 —— 否则 MaskSensitiveInfo 会把上面那条文档
	// 链接压成 https://***.com/***/***,整段指引就白写了。
	return types.NewErrorWithStatusCode(errors.New(b.String()), types.ErrorCodeEndpointNotSupported,
		http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}

func (a *Adaptor) ConvertOpenAIRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.GeneralOpenAIRequest) (any, error) {
	return nil, unsupportedEndpointError(info, "/v1/chat/completions")
}
func (a *Adaptor) ConvertRerankRequest(c *gin.Context, relayMode int, request dto.RerankRequest) (any, error) {
	return nil, unsupportedEndpointError(nil, "/v1/rerank")
}
func (a *Adaptor) ConvertEmbeddingRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.EmbeddingRequest) (any, error) {
	return nil, unsupportedEndpointError(info, "/v1/embeddings")
}
func (a *Adaptor) ConvertClaudeRequest(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ClaudeRequest) (any, error) {
	return nil, unsupportedEndpointError(info, "/v1/messages")
}
func (a *Adaptor) ConvertGeminiRequest(_ *gin.Context, info *relaycommon.RelayInfo, _ *dto.GeminiChatRequest) (any, error) {
	return nil, unsupportedEndpointError(info, "/v1beta/models/*:generateContent")
}
func (a *Adaptor) ConvertOpenAIResponsesRequest(c *gin.Context, info *relaycommon.RelayInfo, request dto.OpenAIResponsesRequest) (any, error) {
	return nil, unsupportedEndpointError(info, "/v1/responses")
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ---- 分层图像（Design-Layer）专用：chat/completions 链路 ----

// layeredBadRequest 把分层链路的**客户端**错误包装成 400 + skip-retry。
//
// 不包装的话它会经 ImageHelper 的 ConvertRequestFailed 走 types.NewError 的默认状态码
// 500：用户少传一张参考图、或给了外链，网关却回「服务端故障」——既误导用户，
// 也把用户填错算进 5xx 指标（默认自动重试状态码范围含 500–503）。
func layeredBadRequest(err error) error {
	return types.NewErrorWithStatusCode(err, types.ErrorCodeInvalidRequest,
		http.StatusBadRequest, types.ErrOptionWithSkipRetry())
}

// buildLayeredChatBody 把 OpenAI 图片请求改写成引擎的 chat/completions 请求。
//
// 引擎侧契约（真机实测）：messages 里放 text + image_url(data-uri)，
// modalities=["image"]，分层数量与采样参数都放在 extra_body。
// 返回体是 choices[0].message.content 的一个数组，每项形如
// {"type":"image_url","image_url":{"url":"data:image/png;base64,..."}}，
// 共 N+1 项（合成图在前，随后是 N 层）。
//
// 底图必须是 data-uri：引擎在离线集群里不取外链，也不认本机 NFS 路径
// （那是任务 API 的 input_refs 语义，chat 链路没有这个字段）。
func buildLayeredChatBody(c *gin.Context, info *relaycommon.RelayInfo, request dto.ImageRequest, modelName string, layers int) (map[string]any, error) {
	imgs, imgFiles, err := collectEditImages(c, request)
	if err != nil {
		return nil, layeredBadRequest(err)
	}
	if len(imgs)+len(imgFiles) == 0 {
		return nil, layeredBadRequest(errors.New("分层图像生成必须提供参考图:JSON 的 image/images 字段或 multipart 的 image 文件"))
	}

	content := []map[string]any{{"type": "text", "text": request.Prompt}}
	for _, s := range imgs {
		uri, uErr := toImageDataURI(s)
		if uErr != nil {
			return nil, layeredBadRequest(uErr)
		}
		content = append(content, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": uri},
		})
	}
	for _, fh := range imgFiles {
		uri, uErr := multipartImageToDataURI(fh)
		if uErr != nil {
			return nil, layeredBadRequest(uErr)
		}
		content = append(content, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": uri},
		})
	}

	extra := map[string]any{"num_layers": layers}
	if w, h, ok := common.DimsFromSize(request.Size); ok {
		extra["width"], extra["height"] = w, h
	}
	// 采样参数：沿用引擎侧分层模型的推荐档（12 步 / CFG 2.0）。
	// 允许调用方覆盖——这两个键在请求里也走 Extra。
	for _, k := range []string{"num_inference_steps", "guidance_scale", "seed"} {
		if raw, ok := request.Extra[k]; ok && len(raw) > 0 {
			var v any
			if common.Unmarshal(raw, &v) == nil {
				extra[k] = v
			}
		}
	}
	if _, ok := extra["num_inference_steps"]; !ok {
		extra["num_inference_steps"] = 12
	}
	if _, ok := extra["guidance_scale"]; !ok {
		// 分层模型的推荐 CFG 是 2.0（Design 是 1.0），别混用。
		extra["guidance_scale"] = 2.0
	}

	// model 必须带：门面（GPUStack）靠它选路由，缺了直接 400 Missing 'model' field。
	//
	// 而引擎的 chat/completions 只认自己启动时的模型名，门面又拒收给它改名的参数
	// （--served-model-name 会被 GPUStack 拒：The model name is automatically set from
	// your deployment configuration）。所以对齐只能靠**部署侧放宽引擎的校验**：
	//
	//   模型 env 加 VLLM_SKIP_MODEL_NAME_VALIDATION=1
	//
	// 不加时发公开名会得到 404 The model `design-layer-2` does not exist. Valid aliases:
	// <path>-Design-Layer；加上后同一个请求正常返回 N+1 张、第 2 张约 50% 全透明（真分层）。
	// 任务端点（/v1/videos）本来就不校验模型名，所以它一直不需要这个开关。
	return map[string]any{
		"model":      modelName,
		"messages":   []map[string]any{{"role": "user", "content": content}},
		"modalities": []string{"image"},
		"extra_body": extra,
	}, nil
}

// toImageDataURI 把底图的几种到达形态统一成 data-uri。
// 已经是 data-uri 的原样返回；纯 base64 按 png 包装；外链明确报错而不是悄悄透传——
// 引擎在离线集群里取不到外链，静默透传只会得到一个更难懂的失败。
func toImageDataURI(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("参考图为空")
	}
	if strings.HasPrefix(s, "data:") {
		return s, nil
	}
	if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
		return "", fmt.Errorf("分层图像只接受 data-uri 或 base64 参考图，收到外链 %s（引擎在离线集群里取不到外链）", s)
	}
	return "data:image/png;base64," + s, nil
}

// multipartImageToDataURI 把 multipart 上传的参考图转成 data-uri。
func multipartImageToDataURI(fh *multipart.FileHeader) (string, error) {
	f, err := fh.Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	ct := fh.Header.Get("Content-Type")
	if ct == "" {
		ct = "image/png"
	}
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(b), nil
}

// doLayeredImageResponse 解析 chat/completions 的多图响应并写回 OpenAI 图片响应。
//
// 引擎返回 choices[0].message.content = [ {type:image_url, image_url:{url:data:...}} ... ]，
// 共 N+1 项：第一项是合成图，其后是 N 层（层带真 alpha）。顺序不能打乱——
// 下游是按 index 认层的，错一位整条流水线就错位。
//
// 多图必须原样全给出去：这条链路存在的唯一理由就是绕过"任务 API 只落一张"的契约。
func (a *Adaptor) doLayeredImageResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (usage any, apiErr *types.NewAPIError) {
	body, rErr := io.ReadAll(resp.Body)
	if rErr != nil {
		return nil, types.NewError(rErr, types.ErrorCodeReadResponseBodyFailed)
	}
	defer func() { _ = resp.Body.Close() }()

	var chat struct {
		Choices []struct {
			Message struct {
				Content []struct {
					Type     string `json:"type"`
					ImageUrl struct {
						Url string `json:"url"`
					} `json:"image_url"`
				} `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := common.Unmarshal(body, &chat); err != nil {
		return nil, types.NewError(fmt.Errorf("分层图像响应无法解析: %w", err), types.ErrorCodeBadResponse)
	}
	if len(chat.Choices) == 0 {
		return nil, types.NewError(errors.New("分层图像响应缺少 choices"), types.ErrorCodeBadResponse)
	}

	var data []dto.ImageData
	for _, item := range chat.Choices[0].Message.Content {
		if item.Type != "image_url" || item.ImageUrl.Url == "" {
			continue
		}
		uri := item.ImageUrl.Url
		// 只收 data-uri：引擎是本地进程，给不出可公网访问的临时链接。
		idx := strings.Index(uri, "base64,")
		if !strings.HasPrefix(uri, "data:") || idx < 0 {
			return nil, types.NewError(errors.New("分层图像响应里出现了非 data-uri 的图片，无法落盘"), types.ErrorCodeBadResponse)
		}
		data = append(data, dto.ImageData{B64Json: uri[idx+len("base64,"):]})
	}
	if len(data) == 0 {
		return nil, types.NewError(errors.New("分层图像响应里没有任何图片"), types.ErrorCodeBadResponse)
	}

	// 结算口径：把实际交付的张数记下来，供按张计费反算。
	// 不置位的话 applyPerImagePricing 会判定为「拿不到张数」→「保留预扣」，
	// 那意味着交付 N+1 张只按 1 张收（预扣也是按 1 张算的）。
	// 放在审核之前：被拦的产物已经烧过算力，照常计费（与单图路径同口径）。
	captureLayeredImageData(info, data)

	imgResp := dto.ImageResponse{Created: info.StartTime.Unix(), Data: data}
	jsonBytes, mErr := common.Marshal(imgResp)
	if mErr != nil {
		return nil, types.NewOpenAIError(mErr, types.ErrorCodeBadResponseBody, http.StatusInternalServerError)
	}

	// 分层生成时手上有完整的 base64 数据；没启用 OBS 产物审核时直接返回 base64，
	// 不写入 OBS（客户端照样拿到所有图层，避免把正常生图一起挡掉）。
	if !moderation.OutputMediaActive(info.UsingGroup, info.OriginModelName, info.ChannelId) {
		service.IOCopyBytesGracefully(c, resp, jsonBytes)
		return layeredPlaceholderUsage(), nil
	}

	// 逐项搬 OBS 并换成签名 URL。
	// 这一步同时给了我们"多产物"能力：RewriteImageResponseToOBS 是按 data[] 逐项处理的。
	rewritten, keys := service.RewriteImageResponseToOBS(
		c.Request.Context(), info.UserId, info.ChannelId, info.UsingGroup,
		firstNonEmpty(info.UpstreamModelName, info.OriginModelName), "", jsonBytes)

	// 产物审核（挂载点 D-2，§12.4.3）**必须在写响应之前**：IOCopyBytesGracefully
	// 一旦执行，字节就在线上了，再判违规也收不回来。
	//
	// 分层一次交付 N+1 张，逐张审：合成图和每一层都是用户会看到、会落盘的产物。
	// 放在落 OBS 之后是有意的——判定节点只认签名 URL，落盘前手上只有 base64。
	// 任一被拦就整单不交付，与单图路径同口径：算力已经花掉，照常计费不退款。
	urls := layeredImageURLs(rewritten)
	if len(urls) < len(data) {
		// 落 OBS 失败的那几张会以 base64 直接交付，没有判定节点能拉的地址 ——
		// 这里只能留痕，不能假装审过。
		common.SysError(fmt.Sprintf("分层图像有 %d/%d 张未落 OBS，这些产物无法送审（模型 %s）",
			len(data)-len(urls), len(data), info.OriginModelName))
	}
	if len(urls) > 0 {
		modReq := &moderation.Request{
			UserId:    info.UserId,
			ChannelId: info.ChannelId,
			Username:  common.GetContextKeyString(c, constant.ContextKeyUserName),
			TokenId:   info.TokenId,
			Group:     info.UsingGroup,
			ModelName: info.OriginModelName,
			RequestId: info.RequestId,
		}
		for _, u := range urls {
			mr := moderation.ModerateImageOutput(c.Request.Context(), modReq, u)
			if mr.Unavailable {
				// 审核能力不可用：删掉 OBS 产物、降级回原始 base64 交付
				// （与未启用审核的分支同形态），不拒单也不按拦截计费。
				// 同批 review 图的异步取证还在跑，先等它读完源对象再删。
				moderation.WaitEvidenceUploads(info.RequestId)
				moderation.DeleteOBSOutputKeys(c.Request.Context(), keys)
				service.IOCopyBytesGracefully(c, resp, jsonBytes)
				return layeredPlaceholderUsage(), nil
			}
			if mr.Blocked {
				moderation.WaitEvidenceUploads(info.RequestId)
				moderation.DeleteOBSOutputKeys(c.Request.Context(), keys)
				relaycommon.MarkOutputModerationBlocked(c)
				return layeredPlaceholderUsage(), types.NewErrorWithStatusCode(
					errors.New(mr.Reason),
					"output_content_filtered",
					http.StatusBadRequest,
					types.ErrOptionWithSkipRetry(),
				)
			}
		}
	}

	// 审核全部通过（或未送审）才把 OBS key 登记为同步任务结果引用——
	// 被拦/降级交付的产物不该出现在任务记录里。
	if len(keys) > 0 {
		relaycommon.AppendSyncImageOBSKeys(c, keys...)
	}
	service.IOCopyBytesGracefully(c, resp, rewritten)
	// 引擎多图任务不报 usage，沿用与单图路径一致的占位值，避免计费按 0 相乘。
	return layeredPlaceholderUsage(), nil
}

// layeredPlaceholderUsage 是分层链路的占位用量：引擎的 chat 响应不带 usage，
// 而计费链路会把 0 相乘成 0，所以沿用与单图路径一致的占位值。
func layeredPlaceholderUsage() *dto.Usage {
	return &dto.Usage{PromptTokens: 1, TotalTokens: 1}
}

// captureLayeredImageData 记录本次实际交付的图片清单，供按张计费结算反算。
// imagebilling 的 applyPerImagePricing 以 ImageResponseDataCaptured 为判据，
// 全仓只有 openai 适配器会置位；这里补上，否则分层请求在结算侧被判为
// 「拿不到张数」，退化成保留预扣（= 按 1 张收）。
func captureLayeredImageData(info *relaycommon.RelayInfo, data []dto.ImageData) {
	if info == nil || len(data) == 0 {
		return
	}
	info.ImageResponseDataCaptured = true
	info.ImageResponseData = data
	info.ImageResponseGeneratedImagesSet = true
	info.ImageResponseGeneratedImages = len(data)
}

// layeredImageURLs 从已改写的图片响应里取出逐项的 url（产物送审用）。
// 只收 url 项：客户端显式要 b64_json 时响应里没有 URL，也就没有判定节点能拉的地址。
func layeredImageURLs(body []byte) []string {
	var envelope struct {
		Data []struct {
			Url string `json:"url"`
		} `json:"data"`
	}
	if err := common.Unmarshal(body, &envelope); err != nil {
		return nil
	}
	urls := make([]string, 0, len(envelope.Data))
	for _, item := range envelope.Data {
		if u := strings.TrimSpace(item.Url); u != "" {
			urls = append(urls, u)
		}
	}
	return urls
}
