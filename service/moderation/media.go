package moderation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bytedance/gopkg/util/gopool"
	"golang.org/x/sync/errgroup"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/mediastore"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"
)

// 媒体审核入口。见 docs/content-moderation-design.md §7 C、§11、§12。
//
// 与文本入口分开而不是塞进 Moderate：两条链的装配条件不同（TextEndpoints vs
// ImageEndpoints）、失败语义不同、日志按项而不是按请求记一条。合成一个入口只会让
// 每个字段都要先问一句「这次是文本还是图片」。

// MediaItem 一个待审的媒体对象。
type MediaItem struct {
	// URL 可以是 data-url，也可以是 http(s) URL。两种都直接透传给判定模型，
	// 由 vLLM 自己拉取（实测通过），这是 §7 C-1「零额外下载」的落地方式。
	URL  string
	Type types.FileType
	// Hash 内容指纹，缓存的 key。
	//
	// **目前所有调用方都留空**，由 mediaHash 对 URL 现算。§11 设想的是复用
	// `rewriteTaskMedia` 已经算好的那份（它的 pending map 正是以 SHA256(值) 为 key），
	// 但那份 hash 只覆盖被 mediaResolver 认领的值——GPUStackPlus 和全部非白名单渠道
	// 的媒体压根不进那个 map，拿不到。真要复用得先把它从 resolver 里拆出来。
	//
	// 保留这个字段是因为它对 http URL 有实际价值：现算的是「链接的指纹」，
	// 同一张图换个签名参数就会重新审一次。调用方哪天能拿到字节的 hash，填进来即可。
	Hash string
	// Field 这个媒体在请求里的位置，如 "image" / "images[2]"。只进日志，用于定位是哪一张。
	Field string
}

// MediaResult 一次媒体审核的结果。
type MediaResult struct {
	Result
	// BlockedItem 被拦下的那一项在请求里的位置，供拒绝文案定位到具体某张图。
	BlockedItem string
}

// MediaActive 报告当前配置下**输入侧**媒体审核是否会真正执行。
//
// 与 Active 分开：文本链有 L0 兜底，「没有模型节点」时仍然要跑；媒体链没有任何
// 进程内层，没有 image 节点就是完全不审，调用方据此跳过提取媒体的开销。
func MediaActive(group, modelName string, channelID ...int) bool {
	return mediaActiveFor(group, modelName, StageInputMedia, channelID...)
}

// OutputMediaActive 报告当前配置下**产物**审核是否会真正执行（§12.4）。
//
// 单独一个函数而不是给 MediaActive 加参数：三个既有调用点的语义是「用户上传的图
// 要不要审」，改签名会让它们看起来像是也管产物。两条路的开关本来就是分开的。
func OutputMediaActive(group, modelName string, channelID ...int) bool {
	return mediaActiveFor(group, modelName, StageOutput, channelID...)
}

func mediaActiveFor(group, modelName, stage string, channelID ...int) bool {
	s := system_setting.GetModerationSettings()
	if !s.ModelFilter.Match(modelName) {
		return false
	}
	if mediaModeFor(s, group, stage, channelID...) == system_setting.ModerationModeOff {
		return false
	}
	return len(s.ImageEndpoints()) > 0
}

// mediaModeFor 按阶段取生效模式。
//
// 产物侧读 OutputMode，输入侧读 Mode——两者必须分开，因为产物违规是**我们的模型
// 生成的**、用户的 prompt 可能完全无辜，容忍度和处置口径都不同（§12.4.5）。
// 共用一个开关就做不到「输入拦、产物只观察」这类灰度期几乎必然要用的组合。
func mediaModeFor(s *system_setting.ModerationSettings, group, stage string, channelID ...int) system_setting.ModerationMode {
	if stage == StageOutput {
		return s.ResolveOutputMode(group, channelID...)
	}
	return s.ResolveInputMediaMode(group, channelID...)
}

// ModerateMedia 审一组媒体。返回值永不为 nil。
//
// 调用位置同样必须在预扣费之前（§9.1）。
func ModerateMedia(ctx context.Context, req *Request, items []MediaItem) *MediaResult {
	pass := &MediaResult{Result: Result{Action: ActionPass}}
	if req == nil || len(items) == 0 {
		return pass
	}

	s := system_setting.GetModerationSettings()
	// 产物命中后调用方会立刻删除主媒体 OBS 对象。取证副本必须先下再删，
	// 否则后台上传会去下载一个已经被删掉的对象，留下一个空 object_key。
	if req.Stage == StageOutput {
		req.SyncEvidence = true
	}
	// 阶段决定读哪个开关：产物侧是 OutputMode，输入侧是 Mode。
	mode := mediaModeFor(s, req.Group, req.Stage, req.ChannelId)
	if !s.ModelFilter.Match(req.ModelName) {
		return pass
	}
	if mode == system_setting.ModerationModeOff {
		return pass
	}
	if len(s.ImageEndpoints()) == 0 {
		// 没有可用节点时**不做任何事**，而不是判 ActionError 触发 fail-close。
		//
		// 图片节点是可选部署：一个只开了文本审核的站点把 mode 调成 blocking 之后，
		// 若这里判错误，所有带图请求会立刻全部被拒——升级审核能力反而先造成事故。
		// 代价是「配了却配错」和「根本没配」在这里长得一样，由配置页的校验去区分。
		return pass
	}

	// ffmpeg 缺失时摘掉视频项，而不是让它们判 ActionError 触发 fail-close。
	//
	// 与上面「没有图片节点就整体跳过」同一条理由：这是部署形态问题（自定义镜像、
	// 裸机运行、本地开发），不是运行时故障。判错误会让每一次视频提交都被拒，
	// 「升级审核能力反而先造成事故」。
	//
	// 摘掉是漏审，所以必须是**显式**的漏审：计数进运行态，图片照审不受影响。
	items = dropVideosIfNoFFmpeg(items)
	if len(items) == 0 {
		return pass
	}

	var policy *system_setting.ModerationPolicy
	if req.Stage == StageOutput {
		policy = s.ResolveOutputPolicy(req.Group, req.ChannelId)
	} else {
		policy = s.ResolveInputMediaPolicy(req.Group, req.ChannelId)
	}
	strictness := system_setting.StrictnessStandard
	if policy != nil && policy.Strictness != "" {
		strictness = policy.Strictness
	}
	m := shieldGemmaModerator{
		strictness: strictness,
		policy:     policy,
		// 图片侧暂时只有 ShieldGemma 一种协议（dialect 分派是第二步），
		// 但记录里的归因不能因此留空——见 shieldGemmaModerator.dialect。
		dialect: s.ImageDialect(),
	}

	// 整批媒体共享一个总预算。
	//
	// 没有它的话，单张图的预算（imageBudget）乘上项数就是这次请求的最坏时延——
	// 一个十轮带图的对话能把用户晾在那里几十秒。撞顶按 fail-close 处置：
	// 「审到一半超时了」不等于「没问题」。
	ctx, cancel := context.WithTimeout(ctx, mediaBatchBudget)
	defer cancel()

	// 多个媒体项并发。一次任务提交带三五张参考图是常态，串行会让时延线性叠加，
	// 而这条路在同步路径上（§12.2）。
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(mediaItemConcurrency)

	var mu sync.Mutex
	type judged struct {
		item MediaItem
		v    *Verdict
	}
	results := make([]judged, 0, len(items))
	for _, it := range items {
		g.Go(func() error {
			v, err := moderateOne(gctx, m, &it)
			if err != nil {
				// 与文本链一致：审核未能完成不是「通过」，判 ActionError 交给下面的
				// fail-close 收口，而不是在这里直接拒——observe 期不该因审核故障拒请求。
				v = &Verdict{
					Action:   ActionError,
					Provider: "L2",
					Dialect:  m.dialect,
					Detail:   err.Error(),
				}
			}
			mu.Lock()
			results = append(results, judged{item: it, v: v})
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait() // 每个 g.Go 都吞掉了错误，Wait 不会有非 nil 返回

	enforcing := mode != system_setting.ModerationModeObserve
	out := &MediaResult{Result: Result{Action: ActionPass}}
	var worst *Verdict
	for _, r := range results {
		if worst == nil || severity(r.v.Action) > severity(worst.Action) {
			worst = r.v
			out.BlockedItem = r.item.Field
		}
	}
	if worst == nil {
		return pass
	}

	out.Action = worst.Action
	out.Categories = worst.Categories
	out.Provider = worst.Provider
	out.Blocked = worst.Action == ActionBlock && enforcing
	if out.Blocked {
		out.Reason = ReasonText(worst.Categories)
	}
	// fail-close 的提升必须算在落库**之前**。
	//
	// 它决定的是 enforced 那一列，而那一列的存在理由就是「本周拦了多少要按它数，
	// 不能按 action 数」（model/moderation_log.go:44）。先记日志再提升，会让
	// blocking 下因审核故障被拒的请求留下一条 action=error, enforced=false 的记录：
	// 请求实实在在被拒了，统计里却查无此事，而文本链对同一件事记的是 enforced=true。
	// 两条链对同一个事件给出不同答案，比两条都记错更难查。
	if worst.Action == ActionError && mode == system_setting.ModerationModeBlocking {
		// 产物阶段不走 fail-open：OBS 产物不允许未审交付（审核不可用时由调用方
		// 删产物、降级非 OBS 交付或失败退款），所以这里始终按 fail-close 记录。
		failOpen := s.FailOpen && req.Stage != StageOutput
		if failOpen {
			// 放行。**这条路比文本侧危险得多**：文本还有 L0 关键词层兜底，
			// 图片没有任何兜底——L0 是 AC 自动机，扫不了图。所以 L2 一放开
			// 就是完全不设防，这段时间上传什么都进得去。
			//
			// 计数与落库照旧：记录里的 action 仍是 error 而不是 pass，
			// 「审核没做」和「审核通过了」必须分得开。
			RecordFailOpen()
		} else {
			out.Blocked = true
			out.Reason = "内容审核服务暂时不可用，请稍后重试"
			RecordFailClose()
		}
	}

	for _, r := range results {
		// 每一项各记一条：判定必须能归因到具体某张图，否则日志与申诉都说不清
		// 是哪个被拦（§12.1）。
		//
		// enforced 只对**导致这次拒绝**的那一项为真。同一次请求里三张图、一张判错
		// 两张通过时，被拒的原因是那一张，另外两张照实记 enforced=false——
		// 否则「这张图被拦了」会凭空多出两条。
		//
		// 同步调用即可：recordMediaLog 内部只做纯计算 + 入队（落库本来就是异步的），
		// 真正慢的取证上传由它自己丢到后台。整段异步反而会把**记录本身**也置于
		// 进程重启时被丢弃的窗口里，而记录是这套系统存在的首要理由（§1.0）。
		recordMediaLog(req, &r.item, r.v, mode, policy,
			itemEnforced(r.v, out.Blocked, enforcing))
	}

	if !out.Blocked {
		out.BlockedItem = ""
	}
	return out
}

// itemEnforced 这一项的判定是否真的被执行了。
func itemEnforced(v *Verdict, requestBlocked bool, enforcing bool) bool {
	switch v.Action {
	case ActionBlock:
		return enforcing
	case ActionError:
		// 审核未完成本身不拦请求，是 fail-close 才拦的——所以要看整体决策，
		// 而不是这一项自己的动作。observe 下 requestBlocked 恒为 false，自动为假。
		return requestBlocked
	default:
		return false
	}
}

// videoSkippedCount 因缺少 ffmpeg 而未送审的视频数。
//
// 有这个计数才谈得上「显式降级」（§6.5 四）：不然「视频都审过了」和
// 「视频一个都没审」在管理端长得一模一样，而后者是这套系统最不能出的错。
var videoSkippedCount atomic.Int64

// VideoSkippedCount 读累计值，供运行态展示。
func VideoSkippedCount() int64 { return videoSkippedCount.Load() }

// dropVideosIfNoFFmpeg 在 ffmpeg 不可用时摘掉视频项。
func dropVideosIfNoFFmpeg(items []MediaItem) []MediaItem {
	hasVideo := false
	for i := range items {
		if items[i].Type == types.FileTypeVideo {
			hasVideo = true
			break
		}
	}
	if !hasVideo {
		return items
	}
	ok, missing := FFmpegAvailable()
	if ok {
		return items
	}

	out := make([]MediaItem, 0, len(items))
	skipped := 0
	for _, it := range items {
		if it.Type == types.FileTypeVideo {
			skipped++
			continue
		}
		out = append(out, it)
	}
	n := videoSkippedCount.Add(int64(skipped))
	if shouldLogSkip(n-int64(skipped), n) {
		common.SysError(fmt.Sprintf(
			"moderation: 缺少 %s，视频未经审核（图片不受影响），累计跳过 %d 个", missing, n))
	}
	return out
}

// shouldLogSkip 累计数从 prev 涨到 now 时要不要打一条日志。
//
// 首次必报，之后每跨过一个 100 的边界报一次——与 model.RecordModerationLog 里
// 丢弃日志的处置一致（那里的注释是「每丢 100 条报一次，避免队列持续满时把日志刷爆」）。
//
// 为什么要限流：ffmpeg 缺不缺是**进程生命周期内的静态事实**（FFmpegAvailable 是
// sync.Once），启动时已经报过、运行态页面上也一直挂着。每个请求再报一条就不是信号
// 而是噪音，真出别的问题时反而被它淹掉。累计数由 video_skipped_count 承载，
// 不需要靠数日志行数得到。
func shouldLogSkip(prev, now int64) bool {
	return prev == 0 || prev/100 != now/100
}

// mediaStage 落库用的阶段。零值按输入侧——媒体审核在第二期只有输入这一条路，
// 那时调用方不传 Stage，存量记录也没有这一列的区分。
func mediaStage(stage string) string {
	if stage == StageOutput {
		return StageOutput
	}
	return StageInputMedia
}

// moderateOne 按媒体类型分派。
//
// 视频与图片在判定层是同一个模型，区别只在「先抽帧」这一步——所以类型分派只在这里
// 出现一次，不往下渗透到判定、缓存、落库任何一层。
func moderateOne(ctx context.Context, m shieldGemmaModerator, it *MediaItem) (*Verdict, error) {
	hash := mediaHash(it)
	if it.Type == types.FileTypeVideo {
		return m.ModerateVideo(ctx, it.URL, hash)
	}
	return m.ModerateImage(ctx, it.URL, hash)
}

// mediaItemConcurrency 单个请求内并发审核的媒体项上限。
//
// 与 segmentConcurrency 同理：不封上界的话，一次带二十张图的提交会一口气打满
// imageSlots，后面的正常请求全被拒——单个请求占用的审核资源必须有界。
const mediaItemConcurrency = 4

// mediaBatchBudget 一次请求内全部媒体共享的总预算（§12.2）。
//
// 30s 与 imageBudget 的上界对齐：单张图最坏 30s，整批也是 30s——多带几张图不该
// 让这个上界跟着涨。取值参照 relay 侧 mediaResolveBudget（20s）的量级，
// 略宽是因为视觉推理比「下载并上传一张图」慢。
//
// 不按项数放大是有意的：那等于告诉攻击者「多传几张图就能拿到更长的时间窗口」。
const mediaBatchBudget = 30 * time.Second

// mediaHash 取媒体的内容指纹。
//
// 调用方给了就用调用方的（那是对**字节**算的，见 MediaItem.Hash）。没给时退回对 URL
// 字符串算——对 data-url 这与对字节算等价，对 http URL 则只是「同一个链接」的指纹：
// 同一张图换个签名参数就会重新审一次。这是有意的保守取舍，宁可多审也不能因为
// URL 相同就跳过（签名 URL 指向的对象是可以被替换的）。
func mediaHash(it *MediaItem) string {
	if it.Hash != "" {
		return it.Hash
	}
	sum := sha256.Sum256([]byte(it.URL))
	return hex.EncodeToString(sum[:])
}

// MediaItemsFromFiles 把 TokenCountMeta.Files 转成待审媒体列表（挂载点 C-3）。
//
// 设计文档把 `TokenCountMeta.Files` 记成「没接上的脚手架」，要求 C-3 顺手把它填上——
// **这条已经过时**：dto/openai_request.go:211 与 dto/claude.go:375 早就在填了，
// service/token_counter.go 也在读它算图片 token。所以这里不需要再写三个格式提取器，
// 直接复用现成的那一份，避免 service/mediastore/dataurl.go:13 警告的「第七处剥头」。
//
// 审的是**全部**图片而不是只审最新一轮——与 L1 的文本策略相反。理由是图片这条路
// 没有 L0 兜底（AC 自动机扫不了图），把历史里的图排除掉就等于给「把违规图塞进伪造
// 历史」留一条没有任何拦截的路。多轮对话重复送审同一张图的成本由 hash 缓存吸收：
// 第二轮起同样的图直接命中，不产生模型调用。
func MediaItemsFromFiles(files []*types.FileMeta) []MediaItem {
	items := make([]MediaItem, 0, len(files))
	seen := make(map[string]bool, len(files))
	for i, f := range files {
		if f == nil || f.Source == nil {
			continue
		}
		// 只有图片和视频送审。音频与通用文件本期不审（§2.3），送进去只会解码失败，
		// 在 blocking 下变成 fail-close——一个正常的语音请求被拒。
		if f.FileType != types.FileTypeImage && f.FileType != types.FileTypeVideo {
			continue
		}
		url := fileSourceURL(f)
		if url == "" || seen[url] {
			continue
		}
		seen[url] = true
		items = append(items, MediaItem{
			URL:   url,
			Type:  f.FileType,
			Field: fmt.Sprintf("file[%d]", i),
		})
	}
	return items
}

// fileSourceURL 把 FileSource 还原成判定模型能吃的形态。
//
// **Base64Source 里装的不一定是裸 base64。** types.NewFileSourceFromData 只特判
// http(s)://，其余一律原样塞进 Base64Data，于是同一个类型承载了两种形态：
//
//   - 裸 base64 + 单独的 MimeType —— Claude 走这条（dto/claude.go:112 传
//     source.data + media_type），Gemini 原生同理；
//   - **完整 data-url**，MimeType 为空 —— OpenAI 格式走这条
//     （dto/openai_request.go:401 把 image_url.url 整串传进去，而 MimeType 读的是
//     OpenAI 根本不存在的 mime_type 键，恒为空）。
//
// 不区分就会拼出 data:image/jpeg;base64,data:image/png;base64,... —— payload 不是
// 合法 base64，节点解不开，blocking 下每个带图请求都 503，observe 下每张图静默不审。
// 这个坑仓库里早有先例：service/file_service.go:324 的 loadFromBase64 正是为它
// 显式剥的头。
func fileSourceURL(f *types.FileMeta) string {
	switch s := f.Source.(type) {
	case *types.URLSource:
		return s.URL
	case *types.Base64Source:
		if s.Base64Data == "" {
			return ""
		}
		if strings.HasPrefix(s.Base64Data, "data:") {
			return s.Base64Data
		}
		// 到这里才是真正的裸 base64。MIME 缺失时按类型给个默认值：
		// vLLM 侧实际按内容嗅探解码，MIME 只用于走通格式校验。
		mime := s.MimeType
		if mime == "" {
			mime = "image/jpeg"
			if f.FileType == types.FileTypeVideo {
				mime = "video/mp4"
			}
		}
		return "data:" + mime + ";base64," + s.Base64Data
	}
	// 未登记的 FileSource 实现。GetRawData 对 URL 形态返回 URL、对 base64 形态返回
	// 裸 base64——后者拼不出 data-url，只能放弃。返回空让调用方跳过，而不是拼一个
	// 必然解码失败的串去触发 fail-close。
	raw := f.Source.GetRawData()
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") || strings.HasPrefix(raw, "data:") {
		return raw
	}
	return ""
}

// ── 媒体类型识别 ──────────────────────────────────────────────────────────

var (
	imageExts = map[string]bool{
		"jpg": true, "jpeg": true, "png": true, "gif": true, "webp": true,
		"bmp": true, "tif": true, "tiff": true, "heic": true, "heif": true, "avif": true,
	}
	videoExts = map[string]bool{
		"mp4": true, "mov": true, "webm": true, "mkv": true, "avi": true,
		"m4v": true, "flv": true, "wmv": true, "ts": true, "mpeg": true, "mpg": true,
	}
)

// ClassifyMedia 判断一个媒体值该不该送审、按什么模态送。
//
// 第二个返回值为 false 的三种情况都必须**跳过而不是当图片试**：
//
//   - 音频（TTS 参考音、音乐参考音频）：本期明确不审（§2.3）。当成图片送进 ShieldGemma
//     会解码失败，在 blocking 下变成 fail-close——一个正常的语音克隆请求被拒，
//     而拒绝理由会显示成「审核服务不可用」，无人能从这条信息想到是音频被当成了图片。
//   - `task:<id>` 引用：不是 URL 也不是字节，模型拿不到（本期已知缺口，§13）。
//   - 认不出扩展名的 http URL：宁可漏审也不误拒，理由同上。
//
// 代价是「用户传了张没有扩展名的图」会绕过审核。这是有意的取舍：这套系统在同步路径上，
// 把不确定的东西一律送审会把不确定性变成用户可见的拒绝。
func ClassifyMedia(value string) (types.FileType, bool) {
	if value == "" {
		return "", false
	}
	if strings.HasPrefix(value, "data:") {
		return classifyByMIME(dataURLMIME(value))
	}
	if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") {
		return classifyByExt(urlExt(value))
	}
	return "", false
}

// dataURLMIME 只取 data-url 头部的 MIME，不解码负载。
//
// 刻意不用 mediastore.ParseDataURL：那个函数会把整个负载解码成字节（它服务的是
// 「落 OBS」那条路，需要字节）。这里只要判个类型，为此把一段 50 MB 的视频解出来
// 纯属浪费。这不构成 dataurl.go:13 所说的「第七处剥头」——没有剥数据，只读了头。
func dataURLMIME(value string) string {
	end := strings.IndexAny(value, ";,")
	if end < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(value[len("data:"):end]))
}

func classifyByMIME(mime string) (types.FileType, bool) {
	switch {
	case strings.HasPrefix(mime, "image/"):
		return types.FileTypeImage, true
	case strings.HasPrefix(mime, "video/"):
		return types.FileTypeVideo, true
	}
	return "", false
}

// urlExt 取 URL 路径部分的扩展名（小写，不含点）。
// 必须先去掉 query——签名 URL 一定带 ?AccessKeyId=...&Signature=...，
// 直接对整串取扩展名会得到签名串的尾巴。
func urlExt(rawURL string) string {
	path := rawURL
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	dot := strings.LastIndex(path, ".")
	if dot < 0 || dot < strings.LastIndex(path, "/") {
		return ""
	}
	return strings.ToLower(path[dot+1:])
}

func classifyByExt(ext string) (types.FileType, bool) {
	switch {
	case imageExts[ext]:
		return types.FileTypeImage, true
	case videoExts[ext]:
		return types.FileTypeVideo, true
	}
	return "", false
}

// ── 图片分数缓存（§11） ────────────────────────────────────────────────────

// imageScoreCacheTTL 图片判定分数的缓存期。
//
// 7 天来自 §11：图生图 / 视频续写场景同一张参考图会被反复提交，命中率高——
// 这是图片审核能塞进同步路径的主要原因。
const imageScoreCacheTTL = 7 * 24 * time.Hour

// imageScoreCacheVersion 缓存版本。
//
// 换模型、改策略文本、增删策略条目都必须把它 +1：缓存里存的是**那一版模型对那一组
// 策略文本**的输出，换了之后旧值依然能反序列化成功，只是含义已经不同了——
// 这种失效不会报错，只会让判定悄悄沿用旧模型的结论，最长七天。
const imageScoreCacheVersion = "v1"

func imageScoreCacheKey(hash string) string {
	return "moderation:img:" + imageScoreCacheVersion + ":" + hash
}

// cacheAvailable 缓存是否可用。
//
// 光看 RedisEnabled 不够：它的**包级初值就是 true**（common/redis.go:17），只有
// InitRedisClient 跑过之后才可能被改成 false，而 RedisGet 不做 nil 检查
// （common/redis.go:77 直接 RDB.Get）。所以在 InitRedisClient 之前调用就是空指针崩溃。
//
// 生产路径不会踩到（main.go:385 初始化失败即退出），但审核不该依赖一个隐式的
// 初始化顺序——多一个 nil 判断的成本是零，而漏掉它的表现是进程崩溃。
func cacheAvailable() bool {
	return common.RedisEnabled && common.RDB != nil
}

// cachedImageScores 带缓存的分数获取。
//
// 缓存的是分数而不是判定结论，理由见 imageScores 的说明。
func cachedImageScores(ctx context.Context, imageURL string, hash string) (imageScores, error) {
	if !cacheAvailable() || hash == "" {
		return scoreImage(ctx, imageURL)
	}

	key := imageScoreCacheKey(hash)
	if raw, err := common.RedisGet(key); err == nil && raw != "" {
		var cached imageScores
		if err := common.UnmarshalJsonStr(raw, &cached); err == nil && len(cached) == len(shieldGemmaPolicies) {
			// 条数对不上说明缓存是另一组策略下写的（多半是版本号忘了加），
			// 当成未命中重算，而不是拿一份残缺的分数去判。
			return cached, nil
		}
	}

	scores, err := scoreImage(ctx, imageURL)
	if err != nil {
		// 只缓存成功的判定。把失败也缓存下来，会让一次节点抖动变成七天的持续误判。
		return nil, err
	}
	if b, err := common.Marshal(scores); err == nil {
		if err := common.RedisSet(key, string(b), imageScoreCacheTTL); err != nil {
			// 缓存写失败不影响判定结果，记一条就够——审核本身已经完成了。
			common.SysLog("moderation: 图片判定缓存写入失败: " + err.Error())
		}
	}
	return scores, nil
}

func videoScoreCacheKey(hash string) string {
	return "moderation:vid:" + imageScoreCacheVersion + ":" + hash
}

// cachedVideoScores 带缓存的视频分数获取。
//
// 缓存整段视频的三帧分数，而不是让三帧各走一次图片缓存：后者虽然也能省下模型调用，
// 但**省不掉抽帧**——要算出帧的 hash 就得先把帧抽出来，而抽帧才是这条路上更贵的
// 那一半（实测 286 MB 视频抽三帧约 210 ms、传输 18 MB）。按视频 hash 缓存能让
// 重复提交的同一段视频完全零成本。
func cachedVideoScores(ctx context.Context, videoURL string, hash string) ([]imageScores, error) {
	if !cacheAvailable() || hash == "" {
		return scoreVideo(ctx, videoURL)
	}

	key := videoScoreCacheKey(hash)
	if raw, err := common.RedisGet(key); err == nil && raw != "" {
		var cached []imageScores
		if err := common.UnmarshalJsonStr(raw, &cached); err == nil && len(cached) > 0 {
			return cached, nil
		}
	}

	frames, err := scoreVideo(ctx, videoURL)
	if err != nil {
		return nil, err
	}
	if b, err := common.Marshal(frames); err == nil {
		if err := common.RedisSet(key, string(b), imageScoreCacheTTL); err != nil {
			common.SysLog("moderation: 视频判定缓存写入失败: " + err.Error())
		}
	}
	return frames, nil
}

// ── 落库 ──────────────────────────────────────────────────────────────────

// recordMediaLog 落一条媒体审核记录。
//
// 与 recordLog 分开而不是加参数：媒体记录不走 SetModerationContent。那条路会把 raw
// 当文本加密留存，而媒体的「原文」是几 MB 的图片字节，塞进 ContentEnc 既撑爆列宽也
// 没有取证价值——要复核的是那张图，而它已经由 ObjectKey 指着了。
func recordMediaLog(
	req *Request,
	item *MediaItem,
	v *Verdict,
	mode system_setting.ModerationMode,
	policy *system_setting.ModerationPolicy,
	enforced bool,
) {
	if v.Action == ActionPass && !model.ShouldSampleModerationPass() {
		return
	}

	policyName := ""
	if policy != nil {
		policyName = policy.Name
	}
	modality := ModalityImage
	if item.Type == types.FileTypeVideo {
		modality = ModalityVideo
	}

	entry := &model.ModerationLog{
		UserId:      req.UserId,
		TokenId:     req.TokenId,
		ChannelId:   req.ChannelId,
		Username:    req.Username,
		Group:       req.Group,
		Policy:      policyName,
		TaskId:      req.TaskId,
		RequestId:   req.RequestId,
		ModelName:   req.ModelName,
		Source:      model.ModerationSourceSelf,
		Stage:       mediaStage(req.Stage),
		Modality:    modality,
		Action:      string(v.Action),
		Enforced:    enforced,
		Categories:  strings.Join(v.Categories, ","),
		Score:       v.Score,
		Provider:    v.Provider,
		Detail:      buildDetail(v, mode),
		ContentHash: mediaHash(item),
	}
	// block 与 review 都留一份可复核的凭据。
	//
	// block 沿用原口径：误杀复核 + 合规取证（observe 下 enforced=false 也留，
	// 见 prepareEvidence）。review 也必须留：文本侧的待复核有 ContentEnc 原文可看，
	// 媒体侧没有 preview 这种折中形态，不留证的话「待复核」就只剩一个标签，
	// 根本没法判断是误杀还是漏放。pass 不留。
	//
	// **key 先算、记录先落、上传后做。** 取证 key 是确定性的（BuildKey 只依赖
	// userID + 内容 hash + 扩展名 + 日期），不必等上传完成才知道它是什么。
	//
	// 顺序反过来的代价很实在：上传要下载原始媒体再传 OBS，最长 30 秒，把记录挂在
	// 它后面意味着——记录页要几十秒才看得到刚被拒的那条；CreatedAt 由入队时刻决定，
	// 时间戳跟着偏移，和用户报障的时间对不上；进程重启时后台任务被直接丢弃，
	// 连**记录本身**都跟着丢，而记录是这套系统存在的首要理由（§1.0）。
	var upload func()
	if mediaLogRetainsEvidence(v.Action) {
		entry.ObjectKey, upload = prepareEvidence(item, entry.ContentHash, req.UserId, req.Stage == StageOutput)
	}
	model.RecordModerationLog(entry)
	if upload != nil {
		if req.SyncEvidence && v.Action == ActionBlock {
			// 产物审核判 block 后会马上删除 OBS 原对象：先同步完成取证拷贝，
			// 不能走异步队列和删除竞速。只有 block 会走到这里——review 放行时会走
			// 异步上传（多图整批删除前，调用方会先等这段在途上传读完源对象）。
			upload()
			return
		}
		// 刻意**不**登记成 common.GoCritical，理由不是"它不是钱"，而是登了也白登：
		// 这个上传自己的超时是 persistMediaTimeout = 30s（见文件末尾），比收尾留给
		// "强关后结算 + 关键任务"的预算（shutdownSettleReserve，15s）还长——收尾会白等满
		// 15s 却仍然保证不了它跑完，代价确定、收益不确定。要真等它，那段预算得加到 30s 以上，
		// 那是从"等在途用户请求（SSE / streaming）"里抠出来的，不值得。
		//
		// 而且上面那段注释本来就写明：这条上传是尽力而为（key 先算、记录先落、上传后做），
		// 唯一被保证的是**记录本身**——记录走审核日志队列，收尾会排空它，这个保证不受影响。
		// 进程被 kill 时这张证据图丢失是既有且已知的取舍，不是这次要改的东西。
		//
		// 多图请求会在后面的图判 block 时删掉整批源对象，所以这里登记在途上传，
		// 删除前由调用方 WaitEvidenceUploads 等它读完源对象。
		done := beginEvidenceUpload(req.RequestId)
		if !enqueueEvidenceUpload(func() {
			defer done()
			upload()
		}, v.Action == ActionBlock, len(item.URL)) {
			done()
			common.SysLog("moderation: 取证待上传队列已满，跳过一份留存（" + entry.ObjectKey + "）")
		}
	}
}

// mediaLogRetainsEvidence 这条媒体判定要不要留一份可复核的取证对象。
//
// block 与 review 都留：
//   - block：既有口径，误杀复核 + 合规取证（observe 下 enforced=false 也留）；
//   - review：已放行但待人工复核。文本侧的 review 留了 ContentEnc 原文，媒体侧没有
//     preview 这种折中形态，不留证的话「待复核」只是一个标签，判断不了误杀。
//
// pass 不留；error 是审核没做完，不是判决，也不该拿一份证据冒充结论。
func mediaLogRetainsEvidence(action Action) bool {
	return action == ActionBlock || action == ActionReview
}

// 取证对象的存放位置标记。
//
// ObjectKey 一列要同时承载两个桶里的对象，必须能分辨——否则查看时不知道该用哪套
// 凭证去签名。用 scheme 前缀而不是新加一列：仓库里已经有 `obs://<key>` 这个约定
// （service/mediastore/resulturl.go），沿用它比引入第二种表达方式好。
//
// 独立桶启用前后写入的记录会长期共存（存量不迁移），所以这两个前缀都必须一直认。
const (
	evidenceSchemeDedicated = "modobs://" // 审核取证独立桶
	evidenceSchemeShared    = "obs://"    // 回落主媒体存储桶
)

// ErrNoEvidence 该记录没有可复核的取证对象。
var ErrNoEvidence = errors.New("moderation: 该记录未留存可复核的媒体")

// evidenceCleanupBatch 单轮清理处理的对象数上限。
// 分批是为了不让一次清理长时间占着 OBS 连接；剩下的下一轮继续。
const evidenceCleanupBatch = 500

// CleanupEvidence 删掉已过保留期的取证对象。
//
// **必须在 model.CleanupModerationLogs 之前调用**：记录一删，object_key 就没了，
// 那些对象会永远留在桶里，而且再也没有任何记录能指向它们——一堆无主的违规内容。
//
// 与记录清理共用 model.ModerationRetentionCutoffs 的界值，两边不会漂。
//
// **必须一次清完，不能只清一批。** 紧随其后的 CleanupModerationLogs 是无条件
// DELETE，一轮就把所有过期记录删光。所以「剩下的下一轮继续」根本不成立——
// 下一轮那些行已经不在了，它们的对象永久变成孤儿。
// CleanupEvidence 删掉已过保留期的取证对象。
//
// **返回是否清干净了。** 调用方必须据此决定要不要接着删记录——记录一删，
// object_key 就没了，那是指向对象的唯一线索，剩下的对象会永久变成桶里一堆
// 无人认领的违规内容。没清完就跳过这一轮，6 小时后再来。
//
// 与记录清理共用 model.ModerationRetentionCutoffs 的界值，两边不会漂。
func CleanupEvidence() bool {
	ctx, cancel := context.WithTimeout(context.Background(), evidenceCleanupTimeout)
	defer cancel()

	deleted, failed, shared := 0, 0, 0
	drained := false
	for {
		refs, err := model.ExpiredModerationEvidence(evidenceCleanupBatch)
		if err != nil {
			common.SysError("moderation: 取证对象清理查询失败: " + err.Error())
			break
		}
		if len(refs) == 0 {
			drained = true
			break
		}

		// 一批一次问「哪些 key 还被未到期的记录引用」，不是一行一问：
		// object_key 没有索引，逐行 COUNT 会让一批 500 行变成 500 次范围扫描。
		keys := make([]string, 0, len(refs))
		for _, ref := range refs {
			keys = append(keys, ref.ObjectKey)
		}
		live, err := model.LiveModerationEvidenceRefs(keys)
		if err != nil {
			common.SysError("moderation: 取证对象引用查询失败: " + err.Error())
			break
		}

		ids := make([]int, 0, len(refs))
		for _, ref := range refs {
			ids = append(ids, ref.Id)
			if live[ref.ObjectKey] {
				// 还有没到期的记录指着它，留着。
				shared++
				continue
			}
			if err := deleteEvidence(ctx, ref.ObjectKey); err != nil {
				// 对象可能已被桶级生命周期规则先删掉了，那正是「记录还在图没了」
				// 的场景，报错但继续。
				common.SysLog("moderation: 取证对象删除失败（" + ref.ObjectKey + "）: " + err.Error())
				failed++
				continue
			}
			deleted++
		}

		// **按 id 清，不能按 key 清**：key 是共享的，按 key 清会把未到期的
		// 兄弟记录的指针一起抹掉——而回落主桶那条路对象根本不删，
		// 结果就是证据还在桶里、记录页的按钮却永久消失。
		if err := model.ClearModerationObjectKeysByIDs(ids); err != nil {
			common.SysError("moderation: 清空 object_key 失败，中止本轮以免死循环: " + err.Error())
			break
		}
		if failed > evidenceCleanupMaxFailures {
			common.SysError("moderation: 取证对象连续删除失败过多，中止本轮清理")
			break
		}
		if ctx.Err() != nil {
			common.SysError("moderation: 取证对象清理超时，本轮未清完")
			break
		}
	}
	if deleted > 0 || failed > 0 || shared > 0 {
		common.SysLog(fmt.Sprintf(
			"moderation: 取证对象清理完成，删除 %d 个，失败 %d 个，因仍被未到期记录引用而保留 %d 个",
			deleted, failed, shared))
	}
	return drained
}

// evidenceCleanupSkips 连续跳过记录清理的轮数。
//
// 取证清理失败时跳过记录清理是对的（否则对象变孤儿），但不能无限跳——
// OBS 长期不可用会让过期记录一直堆着，表无限增长。攒够 evidenceCleanupMaxSkips 轮
// 就强制清一次并显式告警：那时确实会产生孤儿对象，但「表撑爆」比「桶里多几个
// 找不回来的对象」更致命，而且后者有告警可查。
var evidenceCleanupSkips atomic.Int64

// evidenceCleanupMaxSkips 最多连续跳过几轮记录清理（一轮 6 小时，4 轮 = 一天）。
const evidenceCleanupMaxSkips = 4

// ShouldCleanupLogsAfterEvidence 取证清理之后要不要接着删记录。
//
// 拆成独立函数而不是让调用方自己判断：这里的取舍（宁可让表涨一天，也不要
// 静默制造孤儿对象；但涨过一天就必须强制收口）需要和上面的计数器放在一起，
// 分开写下次改的人只会看到一个光秃秃的布尔。
func ShouldCleanupLogsAfterEvidence(drained bool) bool {
	if drained {
		evidenceCleanupSkips.Store(0)
		return true
	}
	n := evidenceCleanupSkips.Add(1)
	if n <= evidenceCleanupMaxSkips {
		common.SysError(fmt.Sprintf(
			"moderation: 取证对象未清完，本轮跳过记录清理以免制造孤儿对象（已连续跳过 %d 轮）", n))
		return false
	}
	common.SysError(fmt.Sprintf(
		"moderation: 取证对象已连续 %d 轮未清完，强制执行记录清理——"+
			"这会让对应的取证对象失去引用，需要人工到取证桶里按前缀清理", n))
	evidenceCleanupSkips.Store(0)
	return true
}

// evidenceCleanupMaxFailures 连续失败多少个之后放弃本轮。
// 防的是「桶挂了」这种全量失败——那时每个 key 都要等一次超时，一轮能拖很久。
const evidenceCleanupMaxFailures = 50

const evidenceCleanupTimeout = 5 * time.Minute

func deleteEvidence(ctx context.Context, objectKey string) error {
	switch {
	case strings.HasPrefix(objectKey, evidenceSchemeDedicated):
		return mediastore.ModerationDelete(ctx, strings.TrimPrefix(objectKey, evidenceSchemeDedicated))
	case strings.HasPrefix(objectKey, evidenceSchemeShared):
		// 主桶里的那些不删：它们可能是**被引用**而非我们复制的那一份
		// （persistToSharedBucket 对已在 OBS 的图直接引用原 key），删了会把用户
		// 正常的参考图一起干掉。主桶本来就有整桶生命周期规则兜底。
		return nil
	}
	return nil
}

// SignEvidenceURL 为取证对象签发一个短期可访问链接。
//
// 按 ObjectKey 上的 scheme 分派到对应的桶——两个桶的凭证不同，签错了拿到的是 403。
// 独立桶启用前后写入的记录会长期共存（存量不迁移），所以两种 scheme 都得一直认。
//
// 链接是短期的（取证桶默认 1 小时）：它指向违规内容，只在管理员点开的那一刻有用。
func SignEvidenceURL(ctx context.Context, objectKey string) (string, error) {
	switch {
	case strings.HasPrefix(objectKey, evidenceSchemeDedicated):
		key := strings.TrimPrefix(objectKey, evidenceSchemeDedicated)
		if !mediastore.ModerationStorageEnabled() {
			// 对象存在独立桶里，但那个桶后来被关了。说清楚是配置问题，
			// 而不是让管理员对着一个签不出来的错误猜。
			return "", errors.New("moderation: 该记录的取证对象在审核取证桶中，但该桶当前未启用")
		}
		// 记录里的 key 是**上传前**就写好的（这样记录能立刻落库），所以它存在
		// 不代表对象一定传上去了——上传是后台做的，可能失败。签名是纯离线计算，
		// 对不存在的对象照样签得出 URL，只会得到一个 403/404 的死链接。
		// 这里确认一次，把「留存失败」说成留存失败。
		if ok, err := mediastore.ModerationExists(ctx, key); err == nil && !ok {
			return "", errors.New("moderation: 取证对象不存在，多半是留存时上传失败（判定结果不受影响，可在服务日志中搜索该 key）")
		}
		return mediastore.ModerationSign(ctx, key)
	case strings.HasPrefix(objectKey, evidenceSchemeShared):
		key := strings.TrimPrefix(objectKey, evidenceSchemeShared)
		if !mediastore.Enabled() {
			return "", errors.New("moderation: 媒体存储未启用，无法签发取证链接")
		}
		// 用取证的 TTL 而不是主桶的统一 TTL：后者默认 7 天，是给业务产物准备的。
		// 回落主桶不该让「短期有效」这个承诺失效——界面、接口注释和这里必须一致，
		// 否则点一次「查看媒体」就等于签发了一条一周有效的违规内容链接。
		return mediastore.SignWithTTL(ctx, key, mediastore.ModerationSignedURLTTL())
	case objectKey == "":
		return "", ErrNoEvidence
	}
	// 没有 scheme 的历史值：早期版本这里存的是完整 URL（且可能被 512 的列宽截断）。
	// 原样返回让管理员至少能试一下，而不是直接报错——但它多半已经过期。
	return objectKey, nil
}

// prepareEvidence 算出取证对象的 key，并返回一个执行实际上传的闭包。
//
// 拆成两步是为了让记录能先落库——key 是确定性的，上传是慢的。
// 第二个返回值为 nil 表示不需要上传（对象已经在桶里，或者根本没配存储）。
//
// 对 action=block 与 action=review 留存（见 recordMediaLog）。**不看 enforced** ——
// 这一点与文本侧相反，是有意的：observe 期判了 block 却没拦的，恰恰是最需要人去看
// 一眼的那批（「模型判错了没有」正是灰度期要回答的问题），而图片没有「160 字符预览」
// 这种折中形态可用，不存原图就等于复核不了。review 同理。
func prepareEvidence(item *MediaItem, hash string, userID int, forceCopyArgs ...bool) (string, func()) {
	forceCopy := len(forceCopyArgs) > 0 && forceCopyArgs[0]
	ext := evidenceExt(item)

	if mediastore.ModerationStorageEnabled() {
		// 独立桶：**不做**「已在我方 OBS 就直接引用」那个优化。那些对象在主媒体桶里，
		// 而主桶挂着整桶 7 天的生命周期规则，第 8 天就没了。取证材料要活到记录保留期，
		// 只能自己复制一份进这个桶——多花一次拷贝，换的是证据真的还在。
		key := mediastore.BuildKey("evidence", "", userID, hash, ext, time.Now())
		return evidenceSchemeDedicated + key, func() {
			uploadEvidence(item, key, mediastore.ModerationPersist)
		}
	}

	if !mediastore.Enabled() {
		return "", nil
	}
	// 回落主桶。已经在主桶里的直接引用，不重复搬一份——反正它和新存的那份
	// 受同一条生命周期规则约束。这条路不需要上传（除非产物命中后原对象会被删）。
	if key := mediastore.KeyFromOwnOBSURL(item.URL); key != "" && !forceCopy {
		return evidenceSchemeShared + key, nil
	}
	key := mediastore.BuildKey("moderation", "", userID, hash, ext, time.Now())
	return evidenceSchemeShared + key, func() {
		uploadEvidence(item, key, mediastore.Persist)
	}
}

// persistFunc 上传字节到某个桶。两个桶的 Persist 签名相同，用它把选桶这件事
// 收在 prepareEvidence 里，uploadEvidence 不必再判断一次。
type persistFunc func(ctx context.Context, key string, src mediastore.PersistSource, meta map[string]string) error

// uploadEvidence 实际把取证对象传上去。跑在后台，失败只记日志。
//
// 失败的后果是记录指向一个不存在的对象——SignEvidenceURL 会在签名前确认存在性，
// 给出「留存失败」而不是一个打不开的链接。
func uploadEvidence(item *MediaItem, key string, persist persistFunc) {
	// 同步 block 与异步队列都等槽位，不再"拿不到就丢"。所有异步队列由同一个
	// worker 串行消费，同一时刻最多占 1 个槽，另一个槽留给马上要删原对象的 block；
	// 队列有界（条数 + 字节，见 enqueueEvidenceUpload）。
	if !acquireEvidenceSlotWait() {
		common.SysLog("moderation: 取证等待名额超时，跳过一份留存（" + key + "）")
		return
	}
	defer releaseEvidenceSlot()

	ctx, cancel := context.WithTimeout(context.Background(), persistMediaTimeout)
	defer cancel()

	src, err := evidenceSource(ctx, item)
	if err != nil {
		common.SysLog("moderation: 违规媒体留存跳过（" + item.Field + "）: " + err.Error())
		return
	}
	if err := persist(ctx, key, src, nil); err != nil {
		// 留存失败不影响判定结果——判定早就出来了，这里只是少了一份可复核的凭据。
		common.SysLog("moderation: 违规媒体留存失败（" + key + "）: " + err.Error())
	}
}

// evidenceExt 预先算出取证对象的扩展名。
//
// 必须是**纯字符串操作**：它跑在请求路径上（prepareEvidence 要在记录入队前给出 key），
// 不能为了拿个扩展名去解码一个 200 MB 的 data-url。
func evidenceExt(item *MediaItem) string {
	if strings.HasPrefix(item.URL, "data:") {
		if ext := extFromMIME(dataURLMIME(item.URL)); ext != "" {
			return ext
		}
	} else if ext := urlExt(item.URL); ext != "" {
		return ext
	}
	if item.Type == types.FileTypeVideo {
		return "mp4"
	}
	return "jpg"
}

func extFromMIME(mime string) string {
	switch mime {
	case "image/png":
		return "png"
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	case "image/bmp":
		return "bmp"
	case "video/mp4":
		return "mp4"
	case "video/quicktime":
		return "mov"
	case "video/webm":
		return "webm"
	}
	return ""
}

// ── 留存并发闸 ────────────────────────────────────────────────────────────

// evidenceConcurrency 同时进行的取证留存数上限。
//
// 这个数直接决定内存峰值：每个任务把整个对象读进内存（fetchBytes / ParseDataURL
// 都是一次性解码），上界是 MaxObjectSizeMB（默认 200 MB）。2 × 200 MB = 400 MB 峰值，
// 已经不小，但比无上界强得多——留存跑在 gopool 的默认池上，那个池没有容量限制，
// 一批并发被拦的大文件上传能直接把进程 OOM。
//
// 本包别处都是显式限并发（mediaItemConcurrency / videoFrameConcurrency /
// imageConcurrency），这里对齐。
const evidenceConcurrency = 2

var evidenceSlots = make(chan struct{}, evidenceConcurrency)

// evidenceAsyncQueueSize / evidenceBlockQueueSize 异步取证上传的排队上限。
//
// 以前每条异步取证各起一个 goroutine，拿不到槽位就丢。review 也开始留证后，
// 一次 3 张图的 review 会同时抢 2 个槽，第 3 份就静默丢失。现在异步上传走
// 固定 worker + 有界队列：
//   - 排队而不是抢不到就丢（同一次请求的多张图按序做完）；
//   - 输入侧 block 有自己的队列，条数与字节额度都独立（review 挤不满它），
//     worker 优先消费它；
//     同一时刻只跑一个异步上传，另一个槽始终留给产物 block 的同步取证；
//   - 每个队列同时限制条数和字节数（evidenceQueueMaxBytes）。data-url 可能带几十 MB
//     的 base64，只限条数挡不住内存放大；满了仍然显式丢弃并记日志。
const (
	evidenceAsyncQueueSize = 32
	evidenceBlockQueueSize = 16
	evidenceQueueMaxBytes  = 128 << 20 // 单个队列的额度，两个队列合计 256 MB
)

type evidenceUploadJob struct {
	upload func()
	size   int64
}

type evidenceQueue struct {
	jobs chan evidenceUploadJob
	// bytes 已入队、尚未执行完的任务大小之和（按入队时 item.URL 的字节数计）。
	bytes atomic.Int64
}

var (
	evidenceAsyncQueue = &evidenceQueue{jobs: make(chan evidenceUploadJob, evidenceAsyncQueueSize)}
	evidenceBlockQueue = &evidenceQueue{jobs: make(chan evidenceUploadJob, evidenceBlockQueueSize)}
	evidenceWorkerOnce sync.Once
)

// enqueueEvidenceUpload 把异步取证任务交给对应队列。
// block=true 的输入侧 block 用专属队列（容量独立，不会被 review 挤满）；
// 返回 false 表示队列已满、这份证据会被丢弃（调用方负责 done + 记日志）。
func enqueueEvidenceUpload(upload func(), block bool, size int) bool {
	evidenceWorkerOnce.Do(func() {
		gopool.Go(drainEvidenceQueues)
	})
	q := evidenceAsyncQueue
	if block {
		q = evidenceBlockQueue
	}
	n := int64(size)
	// 队列空着时不看字节额度：单个超额任务的内存本来就由请求体上限兜住，
	// 在这里拒掉等于让大文件永远留不下证据。
	if total := q.bytes.Add(n); total > evidenceQueueMaxBytes && total != n {
		q.bytes.Add(-n)
		return false
	}
	select {
	case q.jobs <- evidenceUploadJob{upload: upload, size: n}:
		return true
	default:
		q.bytes.Add(-n)
		return false
	}
}

// drainEvidenceQueues 是异步取证队列唯一的消费者。block 队列优先，避免堵在
// review 后面；消费完一个再取下个，保证同一时刻只有一个异步上传占槽。
// 每个任务单独 recover：一次上传 panic 只能丢那一份，不能让 worker 退出——
// worker 靠 sync.Once 启动，退出了就再也起不来，之后所有 WaitEvidenceUploads
// 会永远等下去。
func drainEvidenceQueues() {
	for {
		select {
		case job := <-evidenceBlockQueue.jobs:
			evidenceBlockQueue.run(job)
			continue
		default:
		}
		select {
		case job := <-evidenceBlockQueue.jobs:
			evidenceBlockQueue.run(job)
		case job := <-evidenceAsyncQueue.jobs:
			evidenceAsyncQueue.run(job)
		}
	}
}

func (q *evidenceQueue) run(job evidenceUploadJob) {
	defer func() {
		q.bytes.Add(-job.size)
		if r := recover(); r != nil {
			common.SysError(fmt.Sprintf("moderation: 取证上传 panic，已跳过该任务: %v", r))
		}
	}()
	job.upload()
}

// evidenceInflight 按请求登记尚未完成的异步取证上传。
//
// 一批多图里，前面判 review 的证据上传是异步的；后面任一张判 block / 审核不可用，
// 调用方会删掉整批源 OBS 对象。删之前必须 WaitEvidenceUploads，否则上传还没读完
// 源对象就被删掉，记录里只留下一个打不开的 object_key。正常放行不会调用等待。
var evidenceInflight = struct {
	sync.Mutex
	count map[string]int
	wake  map[string]chan struct{}
}{
	count: make(map[string]int),
	wake:  make(map[string]chan struct{}),
}

// beginEvidenceUpload 在异步取证入队前按请求登记；返回的 done 必须在任务结束后调用。
func beginEvidenceUpload(owner string) func() {
	if owner == "" {
		return func() {}
	}
	evidenceInflight.Lock()
	evidenceInflight.count[owner]++
	evidenceInflight.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			evidenceInflight.Lock()
			evidenceInflight.count[owner]--
			if evidenceInflight.count[owner] == 0 {
				delete(evidenceInflight.count, owner)
				if ch, ok := evidenceInflight.wake[owner]; ok {
					close(ch)
					delete(evidenceInflight.wake, owner)
				}
			}
			evidenceInflight.Unlock()
		})
	}
}

// evidenceWaitTimeout 删除源对象前等在途取证的总时长上限。
//
// 不能无限等：所有请求共用一个 review worker，前面排着别的请求时最坏要等十几分钟。
// 超时就记日志并继续删——宁可留一个打不开的 object_key，也不能让用户响应卡住。
const evidenceWaitTimeout = 30 * time.Second

// WaitEvidenceUploads 等这个请求已登记的异步取证都结束（成功或失败都算结束），
// 最多等 evidenceWaitTimeout。返回 true 表示已等到，false 表示超时。
// 只在即将删掉整批源 OBS 对象前调用；owner 是请求的 RequestId。
//
// 刻意不收请求的 ctx：客户端断开不该让等待提前结束——源对象随后照样会被删，
// 提前结束只会白白丢掉证据。
func WaitEvidenceUploads(owner string) bool {
	return waitEvidenceUploads(owner, evidenceWaitTimeout)
}

func waitEvidenceUploads(owner string, timeout time.Duration) bool {
	if owner == "" {
		return true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		evidenceInflight.Lock()
		if evidenceInflight.count[owner] == 0 {
			evidenceInflight.Unlock()
			return true
		}
		ch, ok := evidenceInflight.wake[owner]
		if !ok {
			ch = make(chan struct{})
			evidenceInflight.wake[owner] = ch
		}
		evidenceInflight.Unlock()
		select {
		case <-ch:
		case <-timer.C:
			common.SysLog("moderation: 等待在途取证超时（" + owner + "），继续删除源对象（可能留下打不开的 object_key）")
			return false
		}
	}
}

func releaseEvidenceSlot() {
	select {
	case <-evidenceSlots:
	default:
	}
}

// acquireEvidenceSlotWait 等一个取证槽位：同步 block 与异步队列都走这里，不再
// 因为普通异步取证占满槽位就静默丢掉唯一副本。最多等两个 persistMediaTimeout。
func acquireEvidenceSlotWait() bool {
	// 两个槽位的上传各自最多 persistMediaTimeout；等上两轮确保不会因为槽位满
	// 把「马上要删原件的产物取证」直接丢掉。
	timer := time.NewTimer(2 * persistMediaTimeout)
	defer timer.Stop()
	select {
	case evidenceSlots <- struct{}{}:
		return true
	case <-timer.C:
		return false
	}
}

// persistMediaTimeout 留存一份取证媒体的超时（block 与 review 都走）。
// 给足时间但不能无界。
const persistMediaTimeout = 30 * time.Second

// persistSourceFor 把待审媒体转成 mediastore 能吃的来源。
//
// 一律取回字节而不用 PersistSource.UpstreamURL：那条路依赖 obsConfig.AllowedURLHosts
// 白名单，而取证桶的配置里没有它（它只做字节直传）。字节路径对两个桶都成立，
// 少一个只在某个桶下才生效的分支。
func evidenceSource(ctx context.Context, item *MediaItem) (mediastore.PersistSource, error) {
	limit := evidenceSizeLimit()

	if strings.HasPrefix(item.URL, "data:") {
		parsed, err := mediastore.ParseDataURL(item.URL, limit)
		if err != nil {
			return mediastore.PersistSource{}, err
		}
		return mediastore.PersistSource{Data: parsed.Data, ContentType: parsed.MIME}, nil
	}

	if strings.HasPrefix(item.URL, "http://") || strings.HasPrefix(item.URL, "https://") {
		// 取回用户给的 URL 同样是网关自己发请求，SSRF 校验一道都不能少——
		// 与抽帧那条路用的是同一个闸（video_frames.go 的 validateFetchURL）。
		if err := validateFetchURL(item.URL); err != nil {
			return mediastore.PersistSource{}, fmt.Errorf("地址未通过安全校验: %w", err)
		}
		data, contentType, err := fetchBytes(ctx, item.URL, limit)
		if err != nil {
			return mediastore.PersistSource{}, err
		}
		return mediastore.PersistSource{Data: data, ContentType: contentType}, nil
	}

	return mediastore.PersistSource{}, errors.New("不支持的媒体来源形态")
}

// evidenceSizeLimit 取证对象的大小上限。启用独立桶时用它自己的配置。
func evidenceSizeLimit() int64 {
	if mediastore.ModerationStorageEnabled() {
		return int64(system_setting.GetModerationStorageSettings().MaxObjectSizeMB) * 1024 * 1024
	}
	return int64(system_setting.GetMediaStorageSettings().MaxObjectSizeMB) * 1024 * 1024
}

// fetchBytes 取回一个 URL 的内容，带硬上限。
//
// 上限用 LimitReader 而不是只信 Content-Length：后者是上游自报的，
// 一个恶意或错误的上游可以声明 1 KB 然后一直发。
func fetchBytes(ctx context.Context, rawURL string, limit int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := service.GetHttpClient().Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("取回失败：HTTP %d", resp.StatusCode)
	}
	if limit <= 0 {
		limit = 200 * 1024 * 1024
	}
	// 多读 1 字节用来判断是否超限——正好读满 limit 时无法区分「刚好」和「被截断」。
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > limit {
		return nil, "", mediastore.ErrObjectTooLarge
	}
	return data, resp.Header.Get("Content-Type"), nil
}
