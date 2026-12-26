package moderation

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"github.com/QuantumNous/new-api/service/mediastore"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"
)

// 产物审核（挂载点 D-1）。见 docs/content-moderation-design.md §12.4。
//
// 只审图片与视频，不审文本输出——文本是流式的，已经发出去的字收不回，
// 那条路的取舍写在 §12.4.1，本期不做。
//
// **只审写入我方 OBS 的产物**：上游直链与 data: 没有进我方存储，直接交付，
// 不消耗审核预算，也不会因为它们不在 OBS 就被判失败。
//
// 挂在异步任务这一侧是因为它**零延迟代价**：任务完成到用户来取之间天然有时间差，
// 审核塞在这个空档里用户完全无感。同步图片那条路要多等一次视觉推理（实测约 160ms），
// 留到 P2 等这边的数据出来再定。

// OutputModerationResult 产物审核的结论。Blocked 与 Unavailable 的语义边界见 types 包；
// 这里用别名，service 层可以注入同一种返回值而不必反向 import moderation。
type OutputModerationResult = types.OutputModerationResult

// ModerateTaskOutput 审一个已完成任务的产物。
//
// Blocked = 判定违规 / OBS 准入拒绝；Unavailable = 我方无法完成审核（签名失败、
// 审核节点异常）；没开审核或对象不是 OBS 才返回空结果（pass）。
func ModerateTaskOutput(ctx context.Context, task *model.Task, resultURL, upstreamURL string) OutputModerationResult {
	pass := OutputModerationResult{}
	if task == nil {
		return pass
	}
	// 产物审核只保护「写入我方 OBS」的产物。上游直链、data:、代理地址都不在我们
	// 的存储里，不审也能直接交付；旧的 upstreamURL 回落必须去掉，否则一个 base64
	// 产物会被送进视觉模型、还可能被当成 OBS 产物拦下来。
	if !mediastore.IsOBSRef(resultURL) {
		return pass
	}
	group := task.Group
	modelName := task.Properties.OriginModelName
	if !OutputMediaActive(group, modelName, task.ChannelId) {
		return pass
	}

	url := outputMediaURL(ctx, task, resultURL)
	if url == "" {
		// 已经确认是 OBS 对象；OBS 未启用 / 签名失败意味着无法完成 OBS 准入。
		// 不能按 pass 放行——那会把一个未经审核的对象交付出去。删掉主对象并
		// 按“未通过本次交付”处理，让调用方走失败/重试而不是直接交付。
		common.SysLog("moderation: 任务 " + task.TaskID + " 的 OBS 产物无法送审（拿不到可访问地址），拒绝交付")
		DeleteOBSOutputRefs(ctx, []string{resultURL})
		return OutputModerationResult{
			Unavailable: true,
			Reason:      "生成结果未能完成安全审核，请稍后重试",
		}
	}

	mediaType, ok := outputMediaType(task)
	if !ok {
		// Suno 音乐/歌词等音频产物：本期不审（§2.3），拿视觉模型判只会误判。
		return pass
	}
	if isAudioProduct(task, url) {
		// 语音合成与音乐生成跟视频共用同一条任务门面（/pg/videos + task_type=tts/t2m），
		// gpustackplus 把它们的 action 也写成 generate，于是走到这里时已经是「视频」了。
		// 纯音频文件一个视频帧都抽不出来（ffmpeg: Output file does not contain any
		// stream），首/中/尾三帧全失败，最后以「审核异常」的形态落进记录页——那是在
		// 把「音频不审」这条既定取舍伪装成一次故障。
		//
		// 音频本期不审（§2.3），输入侧的提示词照常由 L0/L1 审（relay/task_moderation.go）。
		// 但「不审」不是「审过了」：计数 + 首次出声，与 ffmpeg 缺失那条同一套口径。
		n := audioProductSkipped.Add(1)
		if shouldLogSkip(n-1, n) {
			common.SysLog(fmt.Sprintf(
				"moderation: 任务 %s 的产物是音频（模型 %s），音频本期不审，跳过（累计 %d）",
				task.TaskID, modelName, n))
		}
		return pass
	}
	item := MediaItem{
		URL:   url,
		Type:  mediaType,
		Field: "result",
	}
	res := ModerateMedia(ctx, &Request{
		UserId:    task.UserId,
		ChannelId: task.ChannelId,
		// 用户名要显式查。task.Username 是 `gorm:"-"`，只在带 join 的查询里被填，
		// 轮询拿到的这份恒为空——不查的话记录里「用户」列只剩一个裸的数字 ID，
		// 而同一个人的文本侧记录显示的是用户名，两边对不上号。
		// fromDB=false 走 Redis 缓存，轮询循环里不会每条都打库。
		Username:  taskUsername(task.UserId),
		TokenId:   task.PrivateData.TokenId,
		Group:     group,
		ModelName: modelName,
		// 异步链路没有「请求 ID」——任务在几百秒前的那次请求里提交，
		// 那个 RequestId 早已不在上下文里。TaskID 才是这条记录可用来定位的标识，
		// 前端在请求 ID 为空时回落显示它。
		TaskId: task.TaskID,
		// Stage 决定读哪个开关、以及记录落在哪一档统计里。
		Stage: StageOutput,
	}, []MediaItem{item})

	if res.Action == ActionError {
		// 审核节点异常是“审核能力不可用”，不是内容违规。blocking 下不能让未审
		// OBS 产物通过；由调用方按 Unavailable 失败退款，不能走内容拦截的扣费。
		if system_setting.GetModerationSettings().ResolveOutputMode(group, task.ChannelId) ==
			system_setting.ModerationModeBlocking {
			DeleteOBSOutputRefs(ctx, []string{resultURL})
			return OutputModerationResult{
				Unavailable: true,
				Reason:      "生成结果未能完成安全审核，请稍后重试",
			}
		}
		common.SysLog("moderation: 任务 " + task.TaskID + " 的产物审核异常（" + res.Reason + "），observe 模式按不拦放行")
		return pass
	}
	if !res.Blocked {
		return pass
	}
	// 命中后对象必须从主媒体桶删掉：只清 DB 引用等于把违规图留在 OBS 里。
	// 取证对象由 moderation 自己在独立取证桶里保留，不在这里删。
	DeleteOBSOutputRefs(ctx, []string{resultURL})
	return OutputModerationResult{
		Blocked: true,
		// 措辞刻意不说「你的内容违规」：产物是**我们的模型**生成的，用户的 prompt
		// 可能完全无辜（文生图偶尔会产出意外内容）。把模型的问题说成用户的问题，
		// 既不准确，也会让申诉无从谈起。
		Reason: "生成结果未通过内容安全检查，请调整描述后重试",
	}
}

// DeleteOBSOutputRefs 删除主媒体 OBS 里被拒绝交付的产物。只接受 obs:// 引用，
// 不接受上游 URL / data:；删除失败要出声，但调用方仍然按已被拦截处理。
func DeleteOBSOutputRefs(ctx context.Context, refs []string) {
	keys := make([]string, 0, len(refs))
	for _, ref := range refs {
		if key := mediastore.KeyFromRef(strings.TrimSpace(ref)); key != "" {
			keys = append(keys, key)
		}
	}
	DeleteOBSOutputKeys(ctx, keys)
}

// obsOutputDeleteTimeout 删除被拒产物的时长上限。
const obsOutputDeleteTimeout = 15 * time.Second

// DeleteOBSOutputKeys 删除主媒体 OBS 里的对象 key。调用方拿的是持久化旁路返回的
// key（而不是已经变成签名 URL 的字串）时用这个入口。
func DeleteOBSOutputKeys(ctx context.Context, keys []string) {
	all := obsOutputDeletionKeys(keys)
	if len(all) == 0 {
		return
	}
	// 不跟随请求取消：客户端断开时 ctx 已取消，照用会让删除直接失败，
	// 被拒的产物就留在主桶里了。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), obsOutputDeleteTimeout)
	defer cancel()
	if err := mediastore.DeleteObjects(ctx, all); err != nil {
		common.SysError("moderation: 删除被拒的 OBS 产物失败: " + err.Error())
	}
}

// obsOutputDeletionKeys 生成删除集合：产物主对象 + 水印留档的 OriginalKey。
// 水印原文由 persistMedia 写到 *.orig.*，只删主对象会把原始违规图留在桶里。
func obsOutputDeletionKeys(keys []string) []string {
	all := make([]string, 0, len(keys)*2)
	seen := make(map[string]bool, len(keys)*2)
	for _, key := range keys {
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		all = append(all, key)
		// 打水印时任务同时在 OBS 留了原图（*.orig.*，只供 task: 引用）。
		// 被拒的产物如果只删成品，原始违规图仍留在桶里，隔离目标并没有达成。
		if orig := mediastore.OriginalKey(key); !seen[orig] {
			seen[orig] = true
			all = append(all, orig)
		}
	}
	return all
}

// taskUsername 取用户名，查不到就返回空（记录里回落显示 ID，不因此影响判定）。
func taskUsername(userID int) string {
	if userID <= 0 {
		return ""
	}
	name, err := model.GetUsernameById(userID, false)
	if err != nil {
		return ""
	}
	return name
}

// outputMediaURL 把任务产物换成判定模型能访问的地址。
func outputMediaURL(ctx context.Context, task *model.Task, resultURL string) string {
	resultURL = strings.TrimSpace(resultURL)
	switch {
	case resultURL == "":
		return ""
	case isOwnProxyURL(task, resultURL):
		// 我们自己的取件端点。**必须排在 http(s) 分支前面**：BuildProxyURL 返回的是
		// 绝对地址（ServerAddress + /v1/videos/<id>/content），不是相对路径，
		// 所以它会被下面的「上游直链」分支照单全收。
		//
		// 那一步错的代价不是慢，是**静默漏审**：这个路由挂在 TokenOrUserAuth 后面，
		// 判定节点必然拉失败 → ActionError（blocking 下走 Unavailable，observe 下放行），而 upstreamURL 那条回落
		// 永远走不到。data: 产物（Vertex 的 base64 视频）恰恰全部经由这里，
		// 于是「加了 upstreamURL 参数来堵漏」这件事本身被彻底架空，
		// 还白烧掉一次判定调用和一部分每轮预算。
		return ""
	case mediastore.IsOBSRef(resultURL):
		// obs://<key> → 实时签名。签不出来（存储没开/凭证坏了）时返回空，
		// 由调用方按 Unavailable（不是内容违规）处理，而不是把 obs:// 原样送给模型。
		signed := mediastore.ResolveResultURL(ctx, resultURL)
		if mediastore.IsOBSRef(signed) {
			return ""
		}
		return signed
	case strings.HasPrefix(resultURL, "http://"), strings.HasPrefix(resultURL, "https://"):
		// 上游直链（Kling / Ali / 豆包等透传渠道）。判定模型自己去拉，
		// SSRF 校验在 moderation 包里做。
		return resultURL
	case strings.HasPrefix(resultURL, "data:"):
		return resultURL
	}
	// 其它形态（相对路径等）：判定节点拿不到内容。
	return ""
}

// isOwnProxyURL 判断这个地址是不是本站给这个任务签发的取件端点。
//
// 直接跟 taskcommon.BuildProxyURL 精确比对，而不是猜 URL 长什么样：
// 这个函数就是生成方，它改了这里自动跟着改。ServerAddress 为空时 BuildProxyURL
// 退化成相对路径，同样能对上。
func isOwnProxyURL(task *model.Task, url string) bool {
	if task == nil || task.TaskID == "" {
		return false
	}
	return url == taskcommon.BuildProxyURL(task.TaskID)
}

// outputMediaType 判断产物是图片、视频，还是不该送审的其它形态。
//
// 按 action 白名单而不是子串匹配：早先这里写的是
// `strings.Contains(action, "video"/"i2v"/"t2v")`，而**这些取值在本仓库里根本不存在**
// —— 视频任务的 action 恒为 constant.TaskActionGenerate 等五个值之一
// （relay/channel/task/gpustackplus/adaptor.go 明确写着「视频恒为 generate」）。
// 后果是每个视频都被判成图片：ModerateVideo 的抽帧永远不跑，原始 .mp4 被直接
// 丢给图片判定路径，缺 ffmpeg 时 dropVideosIfNoFFmpeg 也摘不掉它，
// 记录里的 modality 还会把视频记成 image——正是 §12.1 要求必须分清的那条界线。
//
// 第二个返回值为 false 表示不送审：tasks 表里混装着 Suno 音乐/歌词
// （action = MUSIC / LYRICS），音频本期明确不审（§2.3），不能拿视觉模型去判。
//
// ⚠️ 它挡不住「action 也叫 generate 的音频」：gpustackplus 对 TTS/音乐一律写
// generate（adaptor.go:taskActionOf），所以这一类必须靠 isAudioProduct 再筛一道。
func outputMediaType(task *model.Task) (types.FileType, bool) {
	if constant.IsImageTaskAction(task.Action) {
		return types.FileTypeImage, true
	}
	// 判据与 model 层同源（constant.VideoTaskActions）。这里原先是一份手抄副本，
	// 靠注释要求两边手工同步 —— 而漏同步的后果是静默的：新玩法的视频产物会被
	// outputMediaType 判成"不是视频"，直接跳过产物审核，没有任何报错。
	if constant.IsVideoTaskAction(task.Action) {
		return types.FileTypeVideo, true
	}
	return "", false
}

// audioProductSkipped 因产物是音频而整体跳过产物审核的任务数。
//
// 与 videoSkippedCount 并列：音频不审是本期既定取舍（§2.3），不是故障，
// 但「没审」和「审过了」在管理端必须分得开。
var audioProductSkipped atomic.Int64

// AudioProductSkippedCount 读累计值，供运行态展示。
func AudioProductSkippedCount() int64 { return audioProductSkipped.Load() }

// isAudioProduct 判断这次任务的产物是不是音频（语音合成 / 音乐生成）。
//
// 任一判据命中即视为音频，模型登记优先、产物扩展名兜底：
//   - 模型在体验区配置里登记的模态，是「这个模型被配来干什么」的事实来源。
//     端点类型给不出来（语音/音乐/视频全在同一条 /v1/videos 任务接口上），
//     见 common.MediaModelKinds 的注释；
//   - 模型没登记在体验区、或者名字换了写法时，产物地址的扩展名仍然说实话。
//
// 但**明确是视频的产物一律照常审**：真正的音频模型不会产出 .mp4，反过来把一段
// 视频当音频跳过就是静默漏审 —— 运营把视频模型误登记进音频配置时，这条是最后一道闸。
// 代价为零：音频模型永远不会命中这一步。
func isAudioProduct(task *model.Task, url string) bool {
	return common.IsAudioProduct(task.Properties.OriginModelName, url)
}

// ModerateImageOutput 审一张同步生成的图片（挂载点 D-2，§12.4.3）。
//
// 与 D-1 的区别是**这条在用户的请求上**：审核耗时直接加在响应时延里（单张实测约
// 160ms），拦截也不是把任务改成失败，而是整个请求返回错误、一个字节都不写出去。
// 所以调用方必须在写响应**之前**调它。
//
// 副作用：清理对象由持有 key 的调用方（或 ModerateOBSImageOutput）负责；本函数
// 只在结果里区分 Blocked 与 Unavailable。
func ModerateImageOutput(ctx context.Context, req *Request, imageURL string) OutputModerationResult {
	pass := OutputModerationResult{}
	if req == nil || strings.TrimSpace(imageURL) == "" {
		return pass
	}
	if !OutputMediaActive(req.Group, req.ModelName, req.ChannelId) {
		return pass
	}
	req.Stage = StageOutput

	res := ModerateMedia(ctx, req, []MediaItem{{
		URL:   imageURL,
		Type:  types.FileTypeImage,
		Field: "result",
	}})
	if res.Action == ActionError {
		// 与 ModerateTaskOutput 同口径：blocking 下不可用 = 失败退款，不是内容拦截。
		if system_setting.GetModerationSettings().ResolveOutputMode(req.Group, req.ChannelId) ==
			system_setting.ModerationModeBlocking {
			return OutputModerationResult{
				Unavailable: true,
				Reason:      "生成结果未能完成安全审核，请稍后重试",
			}
		}
		common.SysLog("moderation: 同步生图产物审核异常（" + res.Reason + "），observe 模式按不拦放行")
		return pass
	}
	if !res.Blocked {
		return pass
	}
	return OutputModerationResult{
		Blocked: true,
		Reason:  "生成结果未通过内容安全检查，请调整描述后重试",
	}
}

// ModerateOBSImageOutput 审一张已落入我方 OBS 的同步产物。与 ModerateImageOutput
// 的差别是 caller 只持有 obsKey：签名在内部完成，命中后直接删除对象，避免只
// 隐藏链接却把违规对象留在 OBS。
func ModerateOBSImageOutput(ctx context.Context, req *Request, obsKey string) OutputModerationResult {
	pass := OutputModerationResult{}
	if req == nil || strings.TrimSpace(obsKey) == "" {
		return pass
	}
	// 审核未启用/模型范围外时，调用方本不该走到这里；函数自己也要先确认，
	// 否则签名失败分支会误删一个本来不在 OBS 审核范围内的对象。
	if !OutputMediaActive(req.Group, req.ModelName, req.ChannelId) {
		return pass
	}
	signed := mediastore.ResolveResultURL(ctx, mediastore.WrapKey(obsKey))
	if mediastore.IsOBSRef(signed) {
		common.SysLog("moderation: 同步 OBS 产物签名失败，无法送审")
		DeleteOBSOutputKeys(ctx, []string{obsKey})
		return OutputModerationResult{
			Unavailable: true,
			Reason:      "生成结果未能完成安全审核，请稍后重试",
		}
	}
	res := ModerateImageOutput(ctx, req, signed)
	if res.Blocked || res.Unavailable {
		DeleteOBSOutputRefs(ctx, []string{mediastore.WrapKey(obsKey)})
	}
	return res
}
