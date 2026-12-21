package doubao

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/pkg/errors"
	"github.com/samber/lo"
)

// ============================
// Request / Response structures
// ============================

type ContentItem struct {
	Type     string    `json:"type,omitempty"`
	Text     string    `json:"text,omitempty"`
	ImageURL *MediaURL `json:"image_url,omitempty"`
	VideoURL *MediaURL `json:"video_url,omitempty"`
	AudioURL *MediaURL `json:"audio_url,omitempty"`
	Role     string    `json:"role,omitempty"`
}

type MediaURL struct {
	URL string `json:"url,omitempty"`
}

// defaultTaskAPIPath 火山方舟的视频任务端点。豆包直连这类兼容网关复用本适配器时，
// 通过 TaskAdaptor.APIPath 改成自己的路径（见 relay/channel/task/magi）。
const defaultTaskAPIPath = "/api/v3/contents/generations/tasks"

type requestPayload struct {
	Model                 string         `json:"model"`
	Content               []ContentItem  `json:"content,omitempty"`
	CallbackURL           string         `json:"callback_url,omitempty"`
	ReturnLastFrame       *dto.BoolValue `json:"return_last_frame,omitempty"`
	ServiceTier           string         `json:"service_tier,omitempty"`
	ExecutionExpiresAfter *dto.IntValue  `json:"execution_expires_after,omitempty"`
	GenerateAudio         *dto.BoolValue `json:"generate_audio,omitempty"`
	Draft                 *dto.BoolValue `json:"draft,omitempty"`
	Tools                 []struct {
		Type string `json:"type,omitempty"`
	} `json:"tools,omitempty"`
	Resolution  string         `json:"resolution,omitempty"`
	Ratio       string         `json:"ratio,omitempty"`
	Duration    *dto.IntValue  `json:"duration,omitempty"`
	Frames      *dto.IntValue  `json:"frames,omitempty"`
	Seed        *dto.IntValue  `json:"seed,omitempty"`
	CameraFixed *dto.BoolValue `json:"camera_fixed,omitempty"`
	Watermark   *dto.BoolValue `json:"watermark,omitempty"`
	// Priority 执行优先级 [0,9],仅 Seedance 2.0;SafetyIdentifier 终端用户标识(≤64 字符)。
	// 两者与上面的字段一样从 metadata 透传——结构体没有对应字段的话 UnmarshalMetadata 会直接丢弃。
	Priority         *dto.IntValue `json:"priority,omitempty"`
	SafetyIdentifier string        `json:"safety_identifier,omitempty"`
	// 仅 Seedance 2.5:全模态参考的子任务类型(auto/reference/edit/extend)与输出格式(mp4/mov)。
	OmniReferenceTaskType string `json:"omni_reference_task_type,omitempty"`
	OutputFormat          string `json:"output_format,omitempty"`
	// 仅豆包直连（magi-2）：是否启用提示词增强。火山方舟没有该字段，未配置时不会下发。
	EnhancePrompt *dto.BoolValue `json:"enhance_prompt,omitempty"`
}

type responsePayload struct {
	ID string `json:"id"` // task_id
}

type responseTask struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Status  string `json:"status"`
	Content struct {
		VideoURL string `json:"video_url"`
	} `json:"content"`
	Seed       int    `json:"seed"`
	Resolution string `json:"resolution"`
	// Duration / Output.Duration 都是"实际生成时长(秒)"的回执。两处都读:火山方舟文档把它
	// 放在顶层,四海文档自己前后不一致(提交/查询对照表写顶层 duration,响应字段表写
	// output.duration)。只读一处的话,换个上游就静默取到 0。
	Duration int `json:"duration"`
	Output   struct {
		Duration int `json:"duration"`
	} `json:"output"`
	Ratio           string `json:"ratio"`
	FramesPerSecond int    `json:"framespersecond"`
	ServiceTier     string `json:"service_tier"`
	Tools           []struct {
		Type string `json:"type"`
	} `json:"tools"`
	Usage struct {
		CompletionTokens int            `json:"completion_tokens"`
		TotalTokens      int            `json:"total_tokens"`
		ToolUsage        map[string]int `json:"tool_usage"`
	} `json:"usage"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	CreatedAt int64 `json:"created_at"`
	UpdatedAt int64 `json:"updated_at"`
}

// ============================
// Adaptor implementation
// ============================

type TaskAdaptor struct {
	taskcommon.BaseBilling
	ChannelType int
	apiKey      string
	baseURL     string
	arkPrivacy  *arkPrivacyRetry
	// APIPath 覆盖视频任务端点路径。留空表示火山方舟的 defaultTaskAPIPath；
	// 豆包直连（magi-2）在 Init 中设为 /contents/generations/tasks。
	APIPath string
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.ChannelType = info.ChannelType
	a.baseURL = info.ChannelBaseUrl
	a.apiKey = info.ApiKey
	if a.APIPath == "" {
		a.APIPath = defaultTaskAPIPath
	}
}

// ValidateRequestAndSetAction parses body, validates fields and sets default action.
//
// PromptOptionalWithMedia：方舟对「文本（可选）+ 图片 / 视频 / 音频」是官方支持的输入
// 组合（见「创建视频生成任务」的输入组合一节），只有纯文生视频才必须给提示词。不声明
// 的话共用校验会无差别地要求非空 prompt，图生视频被网关回 400 prompt is required ——
// 上游明明收，请求却到不了它。纯文生视频不受影响，判据里要求带媒体。
func (a *TaskAdaptor) ValidateRequestAndSetAction(c *gin.Context, info *relaycommon.RelayInfo) (taskErr *dto.TaskError) {
	// Accept only POST /v1/video/generations as "generate" action.
	return relaycommon.ValidateBasicTaskRequest(c, info, constant.TaskActionGenerate,
		relaycommon.PromptOptionalWithMedia())
}

// BuildRequestURL constructs the upstream URL.
func (a *TaskAdaptor) BuildRequestURL(_ *relaycommon.RelayInfo) (string, error) {
	return strings.TrimRight(a.baseURL, "/") + a.taskAPIPath(), nil
}

// taskAPIPath 返回端点路径。零值保护好让没走 Init 的调用（测试/异常路径）仍按方舟。
func (a *TaskAdaptor) taskAPIPath() string {
	if a.APIPath == "" {
		return defaultTaskAPIPath
	}
	return a.APIPath
}

// BuildRequestHeader sets required headers.
func (a *TaskAdaptor) BuildRequestHeader(_ *gin.Context, req *http.Request, _ *relaycommon.RelayInfo) error {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.apiKey)
	return nil
}

// EstimateBilling 检测请求 metadata 中是否包含视频输入，返回视频折扣 OtherRatio。
func (a *TaskAdaptor) EstimateBilling(c *gin.Context, info *relaycommon.RelayInfo) map[string]float64 {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil
	}
	if hasVideoInMetadata(req.Metadata) {
		if ratio, ok := GetVideoInputRatio(info.OriginModelName); ok {
			return map[string]float64{"video_input": ratio}
		}
	}
	return nil
}

// hasVideoInMetadata 见 relaycommon.VideoHasVideoInput——与计费矩阵共用同一份判定。
func hasVideoInMetadata(metadata map[string]interface{}) bool {
	return relaycommon.VideoHasVideoInput(metadata)
}

// BuildRequestBody converts request into Doubao specific format.
func (a *TaskAdaptor) BuildRequestBody(c *gin.Context, info *relaycommon.RelayInfo) (io.Reader, error) {
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return nil, err
	}

	body, err := a.convertToRequestPayload(&req)
	if err != nil {
		return nil, errors.Wrap(err, "convert request payload failed")
	}
	if info.ChannelOtherSettings.ArkAssetEnabled {
		if err := a.useArkAssets(c, info, body); err != nil {
			return nil, err
		}
	}
	if info.IsModelMapped {
		body.Model = info.UpstreamModelName
	} else {
		info.UpstreamModelName = body.Model
	}
	data, err := common.Marshal(body)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(data), nil
}

// DoRequest delegates to common helper. 命中上游人脸隐私拦截且本次有「无人脸直传」的
// 图片时，把这些图补入库后同渠道重发一次（规格：漏判兜底，只重试一次）。
func (a *TaskAdaptor) DoRequest(c *gin.Context, info *relaycommon.RelayInfo, requestBody io.Reader) (*http.Response, error) {
	resp, err := channel.DoTaskApiRequest(a, c, info, requestBody)
	if err != nil {
		return nil, err
	}
	if !a.privacyRetryWanted(info) {
		return resp, nil
	}
	bodyBytes, readErr := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, readErr
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		resp.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		return resp, nil
	}
	if !bytes.Contains(bodyBytes, []byte("PrivacyInformation")) {
		resp.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		return resp, nil
	}
	retryBody, n, retryErr := a.ingestPrivacyPassthrough(c)
	if retryErr != nil {
		return nil, retryErr
	}
	if n == 0 || retryBody == nil {
		resp.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		return resp, nil
	}
	logger.LogInfo(c, fmt.Sprintf("ark asset: 上游人脸拦截，补入库 %d 张后重发", n))
	second, err := channel.DoTaskApiRequest(a, c, info, bytes.NewReader(retryBody))
	if err != nil {
		// 重发失败（网络层）按第一次响应返回——第一次至少是一个明确的上游结论。
		resp.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		return resp, nil
	}
	return second, nil
}

// privacyRetryWanted 是否需要进入兜底判定：开关开、有直传候选、开关设置存在。
func (a *TaskAdaptor) privacyRetryWanted(info *relaycommon.RelayInfo) bool {
	if a.arkPrivacy == nil || len(a.arkPrivacy.passthrough) == 0 {
		return false
	}
	return system_setting.GetArkAssetLibrarySettings().PrivacyRetryEnabled
}

// ingestPrivacyPassthrough 把直传图片补入库并替换进 payload 重新序列化；识别缓存改写为有人脸。
func (a *TaskAdaptor) ingestPrivacyPassthrough(c *gin.Context) ([]byte, int, error) {
	st := a.arkPrivacy
	items := make([]arkasset.Item, 0, len(st.passthrough))
	for _, d := range st.passthrough {
		key := ""
		if d.ContentHex != "" {
			key = "sha256:" + d.ContentHex
		}
		itemType := d.Type
		if itemType == "" {
			itemType = arkasset.AssetTypeImage
		}
		items = append(items, arkasset.Item{URL: d.URL, Type: itemType, Key: key})
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), arkAssetWaitTimeout)
	defer cancel()
	ownerID, _ := strconv.Atoi(st.owner)
	allowed, evicted := prepareAutoIngestCapacity(
		ctx, st.api, arkassetlib.HashScope(st.scope), ownerID, len(items), currentAssetRefIDs(st.body),
	)
	if evicted > 0 {
		logger.LogInfo(c, fmt.Sprintf("ark asset: 隐私兜底补入库前淘汰 %d 个最久未用的自动入库素材腾位（不影响手动上传素材）", evicted))
	}
	if allowed < len(items) {
		logger.LogWarn(c, fmt.Sprintf("ark asset: 隐私兜底补入库配额不足，%d 个素材无法入库，返回配额错误", len(items)-allowed))
		return nil, 0, autoIngestQuotaExceededError()
	}
	ids, err := resolveArkAssets(ctx, st.api, st.scope, st.owner, st.groupName, st.recorder, items)
	if err != nil {
		logger.LogWarn(c, "ark asset: 漏判兜底补入库失败："+err.Error())
		return nil, 0, nil
	}
	applyAssetIDs(st.body.Content, ids)
	for _, d := range st.passthrough {
		if d.ContentHex != "" {
			if _, ok := ids[d.URL]; ok {
				arkassetlib.WriteFaceDetectCache(d.ContentHex, "1")
			}
		}
	}
	data, err := common.Marshal(st.body)
	if err != nil {
		return nil, 0, nil
	}
	return data, len(ids), nil
}

// DoResponse handles upstream response, returns taskID etc.
func (a *TaskAdaptor) DoResponse(c *gin.Context, resp *http.Response, info *relaycommon.RelayInfo) (taskID string, taskData []byte, taskErr *dto.TaskError) {
	responseBody, err := io.ReadAll(resp.Body)
	if err != nil {
		taskErr = service.TaskErrorWrapper(err, "read_response_body_failed", http.StatusInternalServerError)
		return
	}
	_ = resp.Body.Close()

	// Parse Doubao response
	var dResp responsePayload
	if err := common.Unmarshal(responseBody, &dResp); err != nil {
		taskErr = service.TaskErrorWrapper(errors.Wrapf(err, "body: %s", responseBody), "unmarshal_response_body_failed", http.StatusInternalServerError)
		return
	}

	if dResp.ID == "" {
		taskErr = service.TaskErrorWrapper(fmt.Errorf("task_id is empty"), "invalid_response", http.StatusInternalServerError)
		return
	}

	ov := dto.NewOpenAIVideo()
	ov.ID = info.PublicTaskID
	ov.TaskID = info.PublicTaskID
	ov.CreatedAt = time.Now().Unix()
	ov.Model = info.OriginModelName

	c.JSON(http.StatusOK, ov)
	return dResp.ID, responseBody, nil
}

// FetchTask fetch task status
func (a *TaskAdaptor) FetchTask(baseUrl, key string, body map[string]any, proxy string) (*http.Response, error) {
	taskID, ok := body["task_id"].(string)
	if !ok {
		return nil, fmt.Errorf("invalid task_id")
	}

	uri := fmt.Sprintf("%s%s/%s", strings.TrimRight(baseUrl, "/"), a.taskAPIPath(), taskID)

	req, err := http.NewRequest(http.MethodGet, uri, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return nil, fmt.Errorf("new proxy http client failed: %w", err)
	}
	return client.Do(req)
}

// CancelTask 实现 channel.TaskCanceller：向方舟请求取消排队中的任务。
//
// 方舟对 queued 任务的 DELETE 是「取消」，对已结束任务是「删记录」。我们只在任务
// 尚未开跑时调它（见 controller.cancelArkV3Task 与 arkv3.DeleteAction），所以这里
// 一定走的是取消语义。
//
// 404 当成成功：任务在上游已经不存在，取消的目的（让它别再消耗算力）已经达成，
// 报错只会让调用方以为取消失败。
func (a *TaskAdaptor) CancelTask(ctx context.Context, baseURL, key, upstreamTaskID, proxy string) error {
	uri := fmt.Sprintf("%s%s/%s", strings.TrimRight(baseURL, "/"), a.taskAPIPath(), upstreamTaskID)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, uri, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)

	client, err := service.GetHttpClientWithProxy(proxy)
	if err != nil {
		return fmt.Errorf("new proxy http client failed: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode == http.StatusNotFound {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
	return fmt.Errorf("cancel task failed with status %d: %s", resp.StatusCode, string(body))
}

func (a *TaskAdaptor) GetModelList() []string {
	return ModelList
}

func (a *TaskAdaptor) GetChannelName() string {
	return ChannelName
}

func (a *TaskAdaptor) convertToRequestPayload(req *relaycommon.TaskSubmitReq) (*requestPayload, error) {
	r := requestPayload{
		Model:   req.Model,
		Content: []ContentItem{},
	}

	metadata := req.Metadata
	if err := taskcommon.UnmarshalMetadata(metadata, &r); err != nil {
		return nil, errors.Wrap(err, "unmarshal metadata failed")
	}
	// enhance_prompt 只有豆包直连（magi-2）认。方舟没有这个字段，按渠道类型收口，
	// 避免调用方从 metadata 里误传时被方舟按未知参数拒绝。
	if a.ChannelType != constant.ChannelTypeMagiVideo {
		r.EnhancePrompt = nil
	}

	// metadata.content 是整包覆盖的逃生口:客户端自己排好了 Ark 的 content 数组(含 role),
	// 此时不再按统一契约拼装,只在最后补文本。没给才按 images / 参考媒体自动拼。
	if len(r.Content) == 0 {
		r.Content = buildArkContent(req, metadata)
	}

	if sec, _ := strconv.Atoi(req.Seconds); sec > 0 {
		r.Duration = lo.ToPtr(dto.IntValue(sec))
	}

	// 顶层 size / duration 是 new-api 统一视频契约(OpenAI /v1/videos 形状)的字段,
	// Ark 只认 resolution + ratio + duration。不映射的话,同一份请求发到自建渠道
	// (gpustackplus,读顶层 size)能出对分辨率,发到 Seedance 就整个丢掉——下游得按
	// 渠道写两套参数,这正是网关该屏蔽掉的差异。
	//
	// metadata 里显式给的 Ark 原生键优先,这里只在其缺省时兜底,老调用方行为不变。
	applyTopLevelSize(&r, req.Size)
	if r.Duration == nil && req.Duration > 0 {
		r.Duration = lo.ToPtr(dto.IntValue(req.Duration))
	}

	// 顶层 prompt 是唯一的文本来源,它压过 metadata.content 里自带的 text 条目。
	//
	// **prompt 为空时整段跳过**:原先无条件替换,于是"图生视频不写提示词"这种官方
	// 明确支持的组合(文本可选 + 图片)会发出一个 {"type":"text","text":""} 的空条目,
	// 上游按空提示词拒绝。既然没有文本要覆盖,就别动 content —— 调用方若在
	// metadata.content 里自己排了 text,那份也因此得以保留。
	if strings.TrimSpace(req.Prompt) != "" {
		r.Content = lo.Reject(r.Content, func(c ContentItem, _ int) bool { return c.Type == "text" })
		r.Content = append(r.Content, ContentItem{
			Type: "text",
			Text: req.Prompt,
		})
	}

	return &r, nil
}

// failureReason 组失败原因:优先上游描述,并带上机器可读的 error.code
// (video_task_failed / video_task_expired / video_task_billing_failed 等),
// 便于事后区分"生成失败"与"超时/计费收口失败"。
func failureReason(resTask *responseTask, fallback string) string {
	message := strings.TrimSpace(resTask.Error.Message)
	if message == "" {
		message = fallback
	}
	if code := strings.TrimSpace(resTask.Error.Code); code != "" {
		return fmt.Sprintf("%s (%s)", message, code)
	}
	return message
}

// actualDuration 取上游回执的实际生成时长(秒),顶层与 output 下取先命中的非零值。
func (r *responseTask) actualDuration() int {
	if r.Duration > 0 {
		return r.Duration
	}
	return r.Output.Duration
}

// buildArkContent 把统一契约的输入拼成 Ark 的 content[] 数组。
//
// Ark 靠每个 content 项的 role 区分语义(首帧 / 尾帧 / 多模态参考),不带 role 的多图上游
// 无法解释——这也是首尾帧、2.0 多模态参考此前发不出去的原因。参考视频 / 音频没有对应的
// 顶层字段,走 metadata.reference_videos / reference_audios(单串或数组均可)。
func buildArkContent(req *relaycommon.TaskSubmitReq, metadata map[string]any) []ContentItem {
	items := make([]ContentItem, 0, len(req.Images)+2)
	for i, imgURL := range req.Images {
		items = append(items, ContentItem{
			Type:     "image_url",
			ImageURL: &MediaURL{URL: imgURL},
			Role:     imageRole(len(req.Images), i, metadata),
		})
	}
	// 体验区「图生视频」把参考图放在 metadata.src_ref_images(自建门面的字段名),不走顶层
	// images。不认它的话图会被整个丢掉、请求静默降级成纯文生视频——用户传了图却看不出没生效。
	// 这批的语义就是多模态参考图,role 固定 reference_image:image_role 是给顶层 images 的
	// 张数推断兜底用的(1 张=首帧),套到参考图上只会把它误判成首帧。
	// 这里不设张数上限,让 API 调用方能用满 2.0 的 1~9 张,超了由上游报错;体验区自己另有
	// 3 张的 UI 上限(MAX_R2V_REF_IMAGES),两者互不影响。
	for _, imgURL := range metadataStringList(metadata, "src_ref_images") {
		items = append(items, ContentItem{
			Type: "image_url", ImageURL: &MediaURL{URL: imgURL}, Role: "reference_image",
		})
	}
	for _, videoURL := range metadataStringList(metadata, "reference_videos", "reference_video") {
		items = append(items, ContentItem{
			Type: "video_url", VideoURL: &MediaURL{URL: videoURL}, Role: "reference_video",
		})
	}
	for _, audioURL := range metadataStringList(metadata, "reference_audios", "reference_audio") {
		items = append(items, ContentItem{
			Type: "audio_url", AudioURL: &MediaURL{URL: audioURL}, Role: "reference_audio",
		})
	}
	return items
}

// imageRole 决定第 index 张图的 role。优先级:
//
//	metadata.image_role(显式)  >  metadata.task_type(统一契约)  >  张数推断
//
// **张数推断有个致命盲区**:1 张图既可能是首帧也可能是尾帧,推断只会给出 first_frame。
// 体验区「关键帧」tab 的「只给尾帧」玩法(门面 task_type=l2va)正是 1 张图,落到张数
// 推断上会被静默当成首帧渲染 —— 用户要的是"从尾帧反推开头",拿到的是从错误一端生成
// 的、看起来完全正常的视频,全链路无任何报错。
//
// 所以这里认 task_type:它是 new-api 的跨渠道统一玩法词表,前端对所有视频模型都会下发
// (见 useVideoGeneration 的关键帧三态派生)。让 doubao 读它,前端就不必按渠道分支发
// 不同字段 —— 那才是"传了却不生效"的温床。自建链路的等价物是门面回填
// extra_params.frame_indices(gpustack routes/videos.py 的 _H3_TASK_MAP)。
func imageRole(total, index int, metadata map[string]any) string {
	if explicit := metadataString(metadata, "image_role"); explicit != "" {
		return explicit
	}
	switch metadataString(metadata, "task_type") {
	case "l2va": // 只给尾帧,反推开头
		return "last_frame"
	case "i2v": // 只给首帧
		return "first_frame"
	case "flf2v": // 首帧 + 尾帧
		if index == 0 {
			return "first_frame"
		}
		return "last_frame"
	case "r2va": // 多模态参考(顶层 images 走这条时按参考图处理,不是帧约束)
		return "reference_image"
	}
	switch {
	case total == 1:
		return "first_frame"
	case total == 2:
		if index == 0 {
			return "first_frame"
		}
		return "last_frame"
	default:
		return "reference_image"
	}
}

// metadataString 取 metadata 里的字符串值(非字符串或缺失返回 "")。
func metadataString(metadata map[string]any, key string) string {
	if metadata == nil {
		return ""
	}
	s, _ := metadata[key].(string)
	return strings.TrimSpace(s)
}

// metadataStringList 按 keys 顺序取第一个命中的值,支持单串与数组两种写法。
func metadataStringList(metadata map[string]any, keys ...string) []string {
	if metadata == nil {
		return nil
	}
	for _, key := range keys {
		switch v := metadata[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return []string{s}
			}
		case []any:
			var out []string
			for _, item := range v {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, strings.TrimSpace(s))
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	return nil
}

// applyTopLevelSize 把统一契约的顶层 size 翻译成 Ark 的 ratio / resolution。
// size 有三种合法形态(见 API 文档「创建视频生成任务」):档位("720P")、纯比例("16:9")
// 与精确像素("1280x720")。Ark 不吃像素,所以像素形态要拆成比例 + 分辨率档位。
// 已由 metadata 显式指定的字段不覆盖。
//
// 分辨率归档委托给 relaycommon.VideoResolutionTier——计费矩阵查的是同一个函数,
// 两边一旦分叉就会出现「按 720p 收费、实际生成 1080p」这类静默错账。
func applyTopLevelSize(r *requestPayload, size string) {
	size = strings.TrimSpace(size)
	if size == "" {
		return
	}
	if common.IsAspectRatio(size) {
		if r.Ratio == "" {
			r.Ratio = common.NormalizeAspectRatio(size)
		}
		return
	}
	if _, _, ok := common.DimsFromSize(size); ok && r.Ratio == "" {
		if ar := common.AspectRatioFromSize(size); ar != "" {
			r.Ratio = ar
		}
	}
	if r.Resolution == "" {
		r.Resolution = relaycommon.VideoResolutionTier(size)
	}
}

func (a *TaskAdaptor) ParseTaskResult(respBody []byte) (*relaycommon.TaskInfo, error) {
	resTask := responseTask{}
	if err := common.Unmarshal(respBody, &resTask); err != nil {
		return nil, errors.Wrap(err, "unmarshal task result failed")
	}

	taskResult := relaycommon.TaskInfo{
		Code: 0,
	}

	// Map Doubao status to internal status
	switch resTask.Status {
	case "pending", "queued":
		taskResult.Status = model.TaskStatusQueued
		taskResult.Progress = "10%"
	case "processing", "running":
		taskResult.Status = model.TaskStatusInProgress
		taskResult.Progress = "50%"
	case "succeeded":
		taskResult.Status = model.TaskStatusSuccess
		taskResult.Progress = "100%"
		taskResult.Url = resTask.Content.VideoURL
		// 解析 usage 信息用于按倍率计费
		taskResult.CompletionTokens = resTask.Usage.CompletionTokens
		taskResult.TotalTokens = resTask.Usage.TotalTokens
		// 实际出片档位。提交时定不出分辨率的玩法(图生视频 / 参考生视频不下发 size)
		// 靠它查视频计费矩阵的单价——请求侧的 resolution 是可选参数,ratio=adaptive
		// 时画幅还跟随输入图,只有回执才是上游真正计价的那一档。
		taskResult.Resolution = resTask.Resolution
		if len(resTask.Usage.ToolUsage) > 0 {
			taskResult.VideoToolUsage = resTask.Usage.ToolUsage
		}
	case "failed":
		taskResult.Status = model.TaskStatusFailure
		taskResult.Progress = "100%"
		taskResult.Reason = failureReason(&resTask, "生成失败")
	case "expired", "cancelled", "canceled":
		// 超时结束 / 被取消同样是终态。漏掉的话 default 会把它当"生成中",任务永远轮询
		// 不到终点:既不落 FAILURE、也不触发退款(见 controller/task_video.go 的失败分支)。
		taskResult.Status = model.TaskStatusFailure
		taskResult.Progress = "100%"
		taskResult.Reason = failureReason(&resTask, "任务已"+resTask.Status)
	default:
		// Unknown status, treat as processing
		taskResult.Status = model.TaskStatusInProgress
		taskResult.Progress = "30%"
	}

	return &taskResult, nil
}

func (a *TaskAdaptor) ConvertToOpenAIVideo(originTask *model.Task) ([]byte, error) {
	var dResp responseTask
	if err := common.Unmarshal(originTask.Data, &dResp); err != nil {
		return nil, errors.Wrap(err, "unmarshal doubao task data failed")
	}

	openAIVideo := dto.NewOpenAIVideo()
	openAIVideo.ID = originTask.TaskID
	openAIVideo.TaskID = originTask.TaskID
	openAIVideo.Status = originTask.Status.ToVideoStatus()
	openAIVideo.SetProgressStr(originTask.Progress)
	openAIVideo.SetMetadata("url", dResp.Content.VideoURL)
	openAIVideo.CreatedAt = originTask.CreatedAt
	openAIVideo.CompletedAt = originTask.UpdatedAt
	openAIVideo.Model = originTask.Properties.OriginModelName

	// 回传实际时长:duration 传 -1(模型自选)或用 frames 精确控帧时,调用方无从得知最终几秒,
	// 上游回执是唯一来源。seconds 是统一视频契约(OpenAI /v1/videos 形状)里既有的字段。
	if seconds := dResp.actualDuration(); seconds > 0 {
		openAIVideo.Seconds = strconv.Itoa(seconds)
	}

	// 终态非成功都要把错误透出去:除 failed 外还有 expired / cancelled(见 ParseTaskResult),
	// 只判 failed 的话客户端只能看到一个没有原因的 failed 状态。
	if openAIVideo.Status == dto.VideoStatusFailed {
		message := strings.TrimSpace(dResp.Error.Message)
		if message == "" {
			message = strings.TrimSpace(originTask.FailReason)
		}
		openAIVideo.Error = &dto.OpenAIVideoError{Message: message, Code: dResp.Error.Code}
	}

	return common.Marshal(openAIVideo)
}
