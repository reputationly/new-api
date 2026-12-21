package service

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
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service/mediastore"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// 聚合模型的视频流水线:生成段完成后自动接一段超分,客户全程只看到一个任务。
//
// ── 挂钩点 ──────────────────────────────────────────────────────────
//
// 在轮询发现生成段 completed 的那一刻拦截,**早于产物落 OBS、早于结算**:
// 此时任务还没进终态,把它改回 InProgress 并换上超分段的上游 id,轮询下一轮就自然
// 跟进第二段。客户侧从头到尾只有一个 task id,状态一直是 in_progress。
//
// 为什么必须早于落盘:落了 OBS 就等于对外交付了中间产物(未超分的那一版),
// 而客户要的是最终的 2K。中间产物只该作为超分段的输入,不该出现在结果里。
//
// ── 为什么是 self-call ─────────────────────────────────────────────
//
// 与增强段同一个理由:走一遍 /v1/videos 就自动拿到渠道路由、预扣费、日志、退款,
// 而手工构造上游提交请求意味着把这些各抄一份 —— 抄出来的那份会与主链路漂移,
// 且不报错。轮询是后台任务、没有客户的请求上下文,所以客户令牌在提交生成段时
// 就存进了任务的 PrivateData(见 model.TaskAggregateInfo.CallerKey)。
//
// ── 失败语义 ───────────────────────────────────────────────────────
//
// 超分段提交失败 → 整单**按已有逻辑正常结束在生成段**:产物照常落盘交付,
// 客户拿到未超分的那一版。这是深思后的选择,不是偷懒:
//   - 生成段已经真实消耗了 GPU 并已计费,判整单失败要退这笔钱,我们白烧一次算力;
//   - 客户按分段计费付的是"生成 + 超分"两笔,超分没跑成就只扣生成那笔,他没吃亏;
//   - 最重要的是:交付一个分辨率低一些的成品,比交付一个错误强得多。
// 这与你定的"各段独立退款"一致 —— 没跑的段不收钱,跑了的段照收。

// persistTaskResult 把成品落 OBS。做成变量供测试构造"落盘成功/失败"两条路径 ——
// 它们的分歧(交付 vs 重试)正是这段收尾逻辑最要紧的地方,不能只覆盖其中一条。
var persistTaskResult = PersistTaskResultToOBS

// lookupTaskByPublicID 回查自调用产生的那条任务。做成变量供测试构造成功路径,
// 免去为一条状态机测试去建表。
var lookupTaskByPublicID = model.GetByOnlyTaskId

// upscaleSubmitTimeout 提交超分段的超时。后台轮询里的一次自调用,不能拖住整个轮询批次。
const upscaleSubmitTimeout = 30 * time.Second

// videosEndpoint 视频任务提交地址。做成变量供测试指向本地假服务端。
var videosEndpoint = func() string {
	base := strings.TrimRight(strings.TrimSpace(system_setting.ServerAddress), "/")
	if base == "" {
		return ""
	}
	return base + "/v1/videos"
}

// ── 超分段的对外呈现 ────────────────────────────────────────────────
//
// 客户侧全程只有**一个** task id,所以两段流水线要合成一条看起来连贯的进度。
// 这里有两件事必须做对,而它们此前都是错的:
//
// **一、进度不能倒退。** 生成段跑到 30%(ProgressInProgress)、完成时本该是
// 100%,但流水线一推进就被拨回 30% 并冻在那里,直到超分段结束才跳 100%。
// 客户端普遍把进度当单调递增用,倒退会被渲染成"重新开始了"。
//
// **二、队列长度只属于生成段。** QueueAhead 是"前面还有几个任务在等卡",
// 进超分段后生成段的队列已经不存在了,而父任务被 partitionTasksForPolling
// 挡在平台轮询之外,那个值再也不会被刷新 —— 于是界面上一直显示着一个**已经
// 消失的队列**。超分段自己的队列不显示:它快,显示一个转瞬即逝的排队数
// 反而让人以为卡住了。
const (
	// aggregateUpscaleStart 刚进超分段时的进度。
	//
	// 取 60% 而不是接着 30% 往上爬:生成段是整条流水线里耗时最长的一段,
	// 它做完时客户应该看到明显的推进。
	aggregateUpscaleStart = 60
	// aggregateUpscaleCeil 超分段能爬到的上限。留 5% 给收尾(落盘、审核、
	// 结算)—— 到了 100% 却还没拿到 url,比停在 95% 更让人困惑。
	aggregateUpscaleCeil = 95
)

// parsePercent 解 "30%" 这类进度串。解不出来返回 0 与 false。
func parsePercent(p string) (int, bool) {
	v := strings.TrimSuffix(strings.TrimSpace(p), "%")
	if v == "" {
		return 0, false
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 100 {
		return 0, false
	}
	return n, true
}

// upscaleProgress 把子任务的进度映射进 [60, 95]。
//
// 子任务的 Progress 是 "30%" 这种字符串;解不出来就返回起点,**不返回 0** ——
// 那会让进度倒退回生成段之前。
func upscaleProgress(subProgress string) string {
	pct, _ := parsePercent(subProgress)
	mapped := aggregateUpscaleStart + (aggregateUpscaleCeil-aggregateUpscaleStart)*pct/100
	return strconv.Itoa(mapped) + "%"
}

// markUpscaleStage 把父任务置成"正在超分",并清掉生成段留下的队列回显。
//
// # 进度只增不减,由这里兜底
//
// 调用方给的值**不能直接写进去**。两个调用点都会给出偏低的值:
//
//   - 进超分段时给的是起点 60%。而生成段的上游(gpustackplus)报的是细粒度
//     进度,scaleProgress 把门面的 0-100 压进 [30,95],task_polling 每轮抄进
//     父任务 —— 生成段跑完那一刻父任务通常已经在 60-95% 之间。直接写 60%
//     就是一次倒退,正是这套改动要消灭的东西。
//   - 超分段进行中,子任务自己会回落:门面的 queued/assigned(含等重派)映射成
//     ProgressQueued 20%,落盘重试把 95% 打回 ProgressInProgress 30%
//     (task_polling.go 那两处)。跟着它走就会看到 93% → 70% 这种跌落。
//
// 所以在这里取高者。**唯一允许下调的是超过上限的值**:留 5% 给收尾,
// 而"进度 100% 却仍在进行中"比停在 95% 更让人困惑(task_polling 里那条
// pipelineAdvanced 守卫也是为了同一件事)。
func markUpscaleStage(task *model.Task, progress string) {
	task.Status = model.TaskStatusInProgress
	task.Progress = clampUpscaleProgress(task.Progress, progress)
	task.FinishTime = 0
	// **必须清空。** 见本段开头的说明:不清的话界面上会一直显示一个
	// 已经不存在的队列。
	task.Properties.QueueAhead = nil
	task.Properties.EstimatedStartSeconds = nil
}

// clampUpscaleProgress 取 current 与 want 的高者,并压到超分段上限之内。
func clampUpscaleProgress(current, want string) string {
	n, _ := parsePercent(want)
	if cur, ok := parsePercent(current); ok && cur > n {
		n = cur
	}
	if n > aggregateUpscaleCeil {
		n = aggregateUpscaleCeil
	}
	return strconv.Itoa(n) + "%"
}

// TryAdvanceAggregatePipeline 在生成段完成时尝试推进到超分段。
//
// 返回 true 表示已成功提交超分段、任务应保持 InProgress(调用方须跳过落盘与结算);
// 返回 false 表示这条任务没有后续段、或超分提交失败 —— 两种情况都按原有逻辑正常收尾。
//
// nfsPath 为生成段产物在共享 NFS 上的路径,作为超分段的输入。
func TryAdvanceAggregatePipeline(ctx context.Context, adaptor TaskPollingAdaptor, task *model.Task, taskResult *relaycommon.TaskInfo, nfsPath string) bool {
	agg := task.PrivateData.Aggregate
	if agg.IsPlaygroundPipeline() {
		// 体验区：后置段是**声明的链**（sr → v2a），由服务端用内部令牌提交。
		// 与聚合那套的区别只在"用谁的凭证提交"，状态机与收尾完全共用。
		return advancePlaygroundStage(ctx, adaptor, task, taskResult, nfsPath)
	}
	if !agg.HasUpscale() || agg.Stage != 1 {
		return false
	}
	// 没有产物路径就无从超分。这不该发生(生成段成功必有产物),但真发生时按
	// "没有后续段"处理 —— 交付生成段的成品,好过把一个已完成的任务判失败。
	if strings.TrimSpace(nfsPath) == "" {
		common.SysLog(fmt.Sprintf("aggregate pipeline: task %s 生成段无 nfs_path,跳过超分段", task.TaskID))
		return false
	}
	if strings.TrimSpace(agg.CallerKey) == "" {
		common.SysLog(fmt.Sprintf("aggregate pipeline: task %s 缺少调用者身份,跳过超分段", task.TaskID))
		return false
	}

	reqCtx, cancel := context.WithTimeout(ctx, upscaleSubmitTimeout)
	defer cancel()
	sub, err := submitUpscaleTask(reqCtx, agg, nfsPath, task.TaskID, task.PrivateData.ClientUserAgent)
	if err != nil {
		// 提交失败不改变任务状态:调用方继续走落盘与结算,客户拿到未超分的成品。
		common.SysError(fmt.Sprintf("aggregate pipeline: task %s 超分段提交失败,按生成段成品交付: %v",
			task.TaskID, err))
		return false
	}

	// 把生成段回执的计费依据留下来。父任务代表生成段,
	// 最终结算要按这些值算 —— 那时手上只剩超分段的回执,拿它算会把生成段按超分后的
	// 分辨率计费;而完全不算则会退回预扣锚点,丢掉视频计费矩阵的单价。
	if taskResult != nil {
		if adaptor != nil {
			agg.Stage1AdaptorQuota = adaptor.AdjustBillingOnComplete(task, taskResult)
		}
		agg.Stage1BillableTokens = videoBillableTokens(taskResult)
		agg.Stage1TotalTokens = taskResult.TotalTokens
		agg.Stage1Resolution = videoUpstreamResolution(taskResult)
		if len(taskResult.VideoToolUsage) > 0 {
			agg.Stage1VideoToolUsage = make(map[string]int, len(taskResult.VideoToolUsage))
			for name, count := range taskResult.VideoToolUsage {
				agg.Stage1VideoToolUsage[name] = count
			}
		}
	}

	agg.Stage = 2
	agg.Stage2TaskID = sub.TaskID
	agg.Stage1NFSPath = nfsPath
	// 令牌用完即擦:第二段已经提交,它不再需要客户凭证,没有理由继续留在库里。
	agg.CallerKey = ""

	// 生成段成品落盘并过审核,供日志里生成段那一行下载(见 persistStage1Product)。
	// 只在推进成功时做:提交失败时主路径会照常落盘这份成品,这里再落就是白传一份。
	agg.Stage1ResultURL = persistStage1Product(ctx, task, nfsPath)

	// **刻意不改** task 的 Platform / ChannelId / UpstreamTaskID / PrivateData.Key。
	//
	// 让父任务换上子任务的上游身份看似自然(它就能被轮询到第二段),实际走不通:
	// 轮询按上游 task id 建索引(taskM[upstreamID]),父子两条记录会落在同一个 key 上,
	// 而未完成任务按 id 升序遍历、后来者覆盖先前者 —— id 更大的子任务必然胜出,
	// 父任务永远拿不到更新,一直卡到 sweepTimedOutTasks 判超时失败并退款。
	// 同一个渠道下 taskChannelM 还会把这个上游 id 排两次,同一条任务一轮被结算两遍。
	//
	// 正确的做法是父任务保留自己的身份、改为**等待**子任务:
	// 轮询循环把 Stage==2 的父任务分流出去(不进上游轮询),
	// 由 syncAggregatePipelineParents 查子任务的终态再收尾。
	// **对外呈现在这里一起设,不交给调用方。**
	//
	// 这个函数是唯一知道"确实推进到第二段了"的地方;把进度与队列回显留给
	// 调用方去改,就等着哪天新增一个调用点、忘了改其中一项 —— 而漏掉的
	// 表现是静默的(进度倒退,或者界面上挂着一个已经消失的队列)。
	markUpscaleStage(task, upscaleProgress(""))

	common.SysLog(fmt.Sprintf("aggregate pipeline: task %s 进入超分段(upstream=%s, platform=%s, channel=%d)",
		task.TaskID, task.PrivateData.UpstreamTaskID, task.Platform, task.ChannelId))
	return true
}

// persistStage1Product 把生成段成品落盘到 OBS 并过一遍产物审核,返回供日志下载的占位符。
//
// 这是生成段成品第一次对外可见的地方,而且只经由日志里生成段那一行下载 —— 整体结果
// 仍然是超分后的成片。落盘失败或被审核拦截都返回空串:任务照常推进,那一行只是不提供下载。
// 审核口径与主路径一致:预算用完就不审,共用同一轮的额度。
func persistStage1Product(ctx context.Context, task *model.Task, nfsPath string) string {
	ref, ok := persistTaskResult(ctx, task, nfsPath, "")
	if !ok {
		common.SysLog(fmt.Sprintf("aggregate pipeline: task %s 生成段成品未能落盘,日志中的生成段不提供下载", task.TaskID))
		return ""
	}
	if ModerateTaskOutputFunc != nil && mediastore.IsOBSRef(ref) {
		if !outputModerationAllowed() {
			// 预算耗尽就不允许把这枚 OBS 对象作为“已审核”的生成段留下去。
			// 它只用于任务日志下载；流程已进入第二段，不会重新生成生成段，
			// 所以本轮直接丢弃这份日志产物（不提供下载）比未审暴露更安全。
			deleteOBSResultRefs(ctx, ref)
			common.SysLog(fmt.Sprintf(
				"aggregate pipeline: 本轮产物审核预算已用尽，丢弃任务 %s 的生成段 OBS 产物",
				task.TaskID))
			return ""
		}
		started := time.Now()
		modResult := ModerateTaskOutputFunc(ctx, task, ref, "")
		outputModerationSpent += time.Since(started)
		if modResult.Blocked {
			common.SysLog(fmt.Sprintf("aggregate pipeline: task %s 生成段成品被内容审核拦截(%s),不提供下载", task.TaskID, modResult.Reason))
			return ""
		}
		if modResult.Unavailable {
			common.SysLog(fmt.Sprintf("aggregate pipeline: task %s 生成段产物审核不可用(%s),不提供下载", task.TaskID, modResult.Reason))
			return ""
		}
	}
	return ref
}

// aggregateUpscaleSRRatio **未配置 `upscale.sr_ratio` 时**超分段下发的缺省倍率。
//
// **别把 sr 理解成「放大 N 倍」**:引擎算的是
// `min(源面积开方 × sr_ratio, config target 面积开方)`(seedvr_runner.py:151),
// 这个字段只是个够不着的上限。给一个足够大的定值,就是让 min 恒取目标那项。
//
// 不发的后果不是"少放大一点",而是**输出尺寸由引擎的缺省倍率决定** —— 一个我们既没
// 请求、也没记账的尺寸,账单档位与成片对不上,而且不报错。
//
// 固定倍率引擎(RelayVSR_X2 只接受 sr_ratio=2)必须显式配置
// `common.AggregateUpscale.SRRatio`,由任务里的 UpscaleSRRatio 顶掉这个缺省值。
//
// 与体验区那份 VIDEO_SR_RATIO_UNCAPPED(web/classic/src/constants/
// videoPlayground.constants.js)是同一个定值,两处要一起改。
const aggregateUpscaleSRRatio = 4.0

// upscaleSRRatioOf 本次超分段实际下发的倍率:配置优先,未配置沿用 4.0。
func upscaleSRRatioOf(agg *model.TaskAggregateInfo) float64 {
	if agg != nil && agg.UpscaleSRRatio != nil {
		return *agg.UpscaleSRRatio
	}
	return aggregateUpscaleSRRatio
}

// submitUpscaleTask 以客户身份提交一次超分任务,返回**那条子任务**本身。
//
// 返回整条任务而不是散装的 id:父任务要跟上第二段,需要同步的字段不止一个
// (Platform / Action / PrivateData.Key / ChannelId / UpstreamTaskID),
// 散着返回迟早漏掉其中一个,而漏掉的表现是"任务卡住直到超时",不会报错。
//
// 输入用 metadata.video 传生成段产物的 NFS 绝对路径:nfsinput 的物化层原生支持这种
// 形态(见 relay/channel/gpustackplus/nfsinput/taskref.go 的绝对路径分支),
// 因此**不需要把产物读出来再传一遍** —— 那对一个几十 MB 的视频是纯浪费。
//
// # 目标档位靠 metadata.target_short_edge,不是顶层 size
//
// 顶层 `size` 在超分这条路上**没有任何消费者**:sr 玩法的入参是倍率与目标短边
// (relay/common/video_dims.go 的注释就写着「超分请求根本不带 size」),
// materializeSRInputs 只物化源视频。它留在这里是给计费取归档行名的
// (videoResolution 的第二级 VideoResolutionTier),引擎不看。
//
// 只发 size 的话,输出尺寸就落到超分模型部署 config 的那一档上 —— 现网 seedvr2 的
// config 各档都是 1920×1080,而缺 resize_mode 时引擎走 adaptive、出 **1920×1104**。
// 于是「客户传 2k、配置 target_size=2k、成片却是 1104p」三件事同时成立且全程无报错。
// target_short_edge 才是真正生效的那个杠杆:引擎按**源的真实画幅**等比放大到该短边,
// 画幅零形变、短边精确命中;一个 SwiftVR 实例即可覆盖 1080P/2K/4K,不必每档一套部署。
//
// 对不读这个字段的引擎(SeedVR2 只认 sr_ratio + config 档位)它是惰性的,多发无害、
// 行为不变 —— 所以这里无条件发,不按模型名分叉。⚠️ 但反过来同样成立:**配 SeedVR2 时
// target_size 写什么都兑现不了**,那类部署一档一套 config;要 2K 必须换 SwiftVR。
//
// 不发 resize_mode:体验区那个 fixed_shape 服务的是「按 config 封顶」那条路
// (中心裁到 config 的精确 target,免得 1080 出成 1104),与按短边等比放大是两种模型,
// 同时发会把放大好的结果又裁掉。按短边那条路的既定口径是 2K 出 2520×1440 而非
// 2560×1440 —— 短边精确、画幅不失真,硬凑长边等于横向拉伸 1.6%。
// billedUpscaleSize 超分段计费与日志采用的档位:交付档位优先,留空回落到客户要的目标。
func billedUpscaleSize(agg *model.TaskAggregateInfo) string {
	if s := strings.TrimSpace(agg.UpscaleDelivered); s != "" {
		return s
	}
	return strings.TrimSpace(agg.UpscaleTarget)
}

func submitUpscaleTask(ctx context.Context, agg *model.TaskAggregateInfo, nfsPath, parentTaskID, clientUA string) (*model.Task, error) {
	endpoint := videosEndpoint()
	if endpoint == "" {
		return nil, fmt.Errorf("站点未配置服务器地址(ServerAddress)")
	}
	// 倍率来自配置(随任务落库),未配置时才是那个"够不着"的缺省 4.0 —— SeedVR2 靠它
	// 让 min 恒取部署 config 那项;RelayVSR_X2 只接受 2,配错会让整条超分失败。
	srRatio := upscaleSRRatioOf(agg)
	meta := map[string]any{
		"task_type": "sr",
		"video":     nfsPath,
		"sr_ratio":  srRatio,
	}
	// target_size 可能是档位词(1080P)、短边档(2k/4k)或精确像素串(2560x1440),
	// 三种写法都按短边下发。解析不出(空、乱填)就**不发**,退回引擎按部署 config 封顶
	// —— 与这条改动之前的行为逐位一致,不是新增的降级。
	if edge := common.SizeShortEdge(agg.UpscaleTarget); edge > 0 {
		meta["target_short_edge"] = edge
	}
	body := map[string]any{
		"model": agg.UpscaleModel,
		// 超分不需要提示词,但部分端点要求该字段存在。
		"prompt":   "",
		"metadata": meta,
	}
	// 顶层 size 决定超分段的计费行。这里放的是**交付**档位而不是客户要的目标:计费要跟着
	// 引擎实际出的画质走。引擎不读这个字段,改它不影响出片。
	if billed := billedUpscaleSize(agg); billed != "" {
		body["size"] = billed
	}
	payload, err := common.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("构造超分请求失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("构造超分请求失败: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+agg.CallerKey)
	// 归属头:超分段的提交日志与结算日志据此对回父任务。只影响展示归类。
	req.Header.Set(AggregateParentTaskHeader, parentTaskID)
	req.Header.Set(AggregatePublicModelHeader, agg.PublicModel)
	req.Header.Set(AggregateStageHeader, LogStageUpscale)
	setSelfCallUserAgent(req, clientUA)

	client := GetHttpClient()
	if client == nil {
		client = &http.Client{}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("超分调用失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// **必须带上响应体。** 只记状态码的话，日志里就一句
		// 「超分提交返回 400」——而 400 的原因全在体里（模型不可用、
		// size 档位不对、task_type 不支持……），排查时唯一需要的信息恰好
		// 没记下来。实际发生过：连着四个任务都是这一句，只能回来读代码猜。
		//
		// 同时带上请求参数：这是**自调用**，出问题往往是我们自己拼的
		// model/size 与站点配置对不上，而那两个值日志里同样看不到。
		// sr_ratio 也一并带上:固定倍率引擎(RelayVSR_X2 只接受 2)报错时,唯一能解释
		// 原因的就是我们实际发出去的倍率 —— 它来自聚合配置,不在请求日志里。
		return nil, fmt.Errorf("超分提交返回 %d（model=%s size=%s sr_ratio=%g）: %s",
			resp.StatusCode, agg.UpscaleModel, agg.UpscaleTarget, srRatio, readErrorBody(resp.Body))
	}

	var parsed struct {
		TaskID string `json:"task_id"`
		ID     string `json:"id"`
	}
	if err := common.DecodeJson(resp.Body, &parsed); err != nil {
		return nil, fmt.Errorf("解析超分响应失败: %w", err)
	}
	publicID := parsed.TaskID
	if publicID == "" {
		publicID = parsed.ID
	}
	if publicID == "" {
		return nil, fmt.Errorf("超分响应没有任务 id")
	}

	// 自调用拿到的是**我们自己**的任务 id,而轮询要按上游 id 去问渠道。
	// 回查那条新任务,取出它的上游 id 与承接渠道。
	sub, exists, err := lookupTaskByPublicID(publicID)
	if err != nil || !exists || sub == nil {
		return nil, fmt.Errorf("超分任务 %s 回查失败: %v", publicID, err)
	}
	if sub.PrivateData.UpstreamTaskID == "" {
		// 没有上游 id 就无从轮询,推进等于把任务挂死。
		return nil, fmt.Errorf("超分任务 %s 尚无上游任务 id", publicID)
	}
	return sub, nil
}

// IsAggregatePipelineParent 该任务是否为正在等待超分段的聚合父任务。
// 轮询循环据此把它从上游轮询里分流出去 —— 它的上游任务(生成段)早就完成了,
// 再去问渠道只会一遍遍拿到同一个 completed。
func IsAggregatePipelineParent(task *model.Task) bool {
	agg := task.PrivateData.Aggregate
	// **Stage >= 2** 而不是 == 2：体验区的链是 sr → v2a，配音那一段时 Stage=3，
	// 父任务同样"在等子任务"（不进上游轮询，由 Sync 收尾）。判死 ==2 会让父任务
	// 在第三段期间被当成普通任务去轮询自己的旧上游 id，永远查到"已完成"，
	// 于是反复结算 / 反复推进。
	return agg != nil && agg.Stage >= 2 && agg.Stage2TaskID != ""
}

// AggregateParentStillWaiting 该父任务是否仍在等一条**存在的**子任务。
//
// 给超时清理用:父任务的时钟不能从最初提交那一刻算起 —— 流水线要跑生成 + 超分两段,
// 总耗时天然翻倍,按单段的窗口判必然误杀。误杀的后果尤其难看:父任务被判失败并退款,
// 而超分子任务还在继续跑(白烧一次算力),客户最终拿到一个失败的任务。
//
// 父任务的超时**由子任务代管**:子任务有自己的 submit_time 与同一套超时保护,
// 它失败后 SyncAggregatePipelineParents 会接手降级交付生成段成品。
// 只有连子任务都查不到时(被清理/从未落库),父任务才该走正常的超时失败退款。
func AggregateParentStillWaiting(task *model.Task) bool {
	if !IsAggregatePipelineParent(task) {
		return false
	}
	sub, exists, err := lookupTaskByPublicID(task.PrivateData.Aggregate.Stage2TaskID)
	return err == nil && exists && sub != nil
}

// SyncAggregatePipelineParents 推进所有正在等待超分段的父任务。
//
// 父任务不冒充子任务的上游身份(见 TryAdvanceAggregatePipeline 里的说明),
// 而是每轮来查一次子任务的终态:
//
//   - 子任务成功 → 把它的产物挂到父任务上,按生成段的回执结算,置成功;
//   - 子任务失败 → **降级交付生成段的成品**。生成段已经真实烧掉 GPU 且已计费,
//     不能因为第二段失败就把成品也丢了;客户按分段计费只被扣了生成那笔,没吃亏。
//   - 子任务还在跑 → **把它的进度映射进 [60,95] 回显给父任务并写库**,
//     下一轮再看。这一支以前是空实现,于是整个超分段对外没有进度:
//     冻在进入第二段那一刻的值上,直到突然跳 100%。
//     映射只增不减(见 markUpscaleStage)。
func SyncAggregatePipelineParents(ctx context.Context, parents []*model.Task) {
	for _, task := range parents {
		agg := task.PrivateData.Aggregate
		sub, exists, err := lookupTaskByPublicID(agg.Stage2TaskID)
		if err != nil || !exists || sub == nil {
			// 查不到子任务:可能刚提交还没落库,也可能被清理了。不改状态,下轮再看;
			// 真的一直查不到,最终由超时清理兜底,不在这里替它做决定。
			continue
		}
		switch sub.Status {
		case model.TaskStatusSuccess:
			// 体验区：链上还有下一段（sr → v2a）时继续推进，不在这里收尾。
			// 上一段已经成功，`task:<它的 id>` 此时能解析到产物，正好做下一段的输入。
			if agg.IsPlaygroundPipeline() && agg.HasMorePostStages() {
				// **推进成功必须自己落库。**
				//
				// task_polling 的平台分支靠 switch 之后统一 UpdateWithStatus 收尾，
				// 而聚合父任务被 partitionTasksForPolling 挡在平台轮询之外，走的是本函数
				// —— 这里没有那个"尾巴"。只改内存态就 continue 的话，下一轮从库里读回来
				// 仍是 Stage=2/旧的 Stage2TaskID：于是再次推进、被 claim 的 CAS 拦住
				// （返回 false），接着按"提交失败"降级交付 —— 而刚提交的那一段照常在跑、
				// 照常计费，产物却被丢掉。
				oldStatus := task.Status
				if advancePlaygroundStage(ctx, nil, task, nil, "") {
					if _, werr := task.UpdateWithStatus(oldStatus); werr != nil {
						// 落库失败：claim 已经是下一段的号，下一轮不会再提交（不会重复计费），
						// 但父任务会停在旧状态直到超时兜底 —— 必须留一条 ERROR 方便定位。
						common.SysError(fmt.Sprintf(
							"playground pipeline: 推进后写回父任务 %s 失败: %v", task.TaskID, werr))
					}
					continue
				}
				// 推进失败：按现有成品交付（已生成的成品是用户付过费的，不能丢）。
				common.SysLog(fmt.Sprintf(
					"playground pipeline: task %s 的下一段提交失败,按已生成成品交付", task.TaskID))
			}
			finishAggregateParent(ctx, task, sub.PrivateData.ResultURL, "")
		case model.TaskStatusFailure:
			common.SysLog(fmt.Sprintf(
				"aggregate pipeline: task %s 的超分段失败(%s),降级交付生成段成品",
				task.TaskID, sub.FailReason))
			finishAggregateParent(ctx, task, "", agg.Stage1NFSPath)
		default:
			// 仍在排队/生成中:把子任务的进度映射进 [60,95] 回显给客户。
			// 不做的话进度会冻在进入超分段那一刻的值上,直到突然跳 100%。
			// 这里也 clamp 一次，**不是为了正确性**（markUpscaleStage 里
			// 已经取高者），而是为了少写库：子任务回落时未 clamp 的 want
			// 会一直不等于 task.Progress，于是每一轮都白写一次 —— 而这个
			// 循环每 15 秒跑一遍，对每条在超分段的任务都跑。
			want := clampUpscaleProgress(task.Progress, upscaleProgress(sub.Progress))
			if task.Progress == want {
				break
			}
			oldStatus := task.Status
			markUpscaleStage(task, want)
			if _, err := task.UpdateWithStatus(oldStatus); err != nil {
				common.SysError(fmt.Sprintf(
					"aggregate pipeline: 更新父任务 %s 进度失败: %v", task.TaskID, err))
			}
		}
	}
}

// finishAggregateParent 给父任务收尾:落产物、按生成段回执结算、置终态。
//
// resultURL 非空时直接沿用子任务已经落好的产物(超分成品);否则用 nfsPath 落一次盘
// (超分失败的降级路径,交付生成段的原始分辨率成品)。
//
// **拿不到任何产物引用时绝不置成功**。口径与主轮询路径完全一致(task_polling.go 的
// nfs-only 落盘失败分支):成品还在 SFS 上,瞬时的 OBS 抖动不该让它被丢弃 —— 先留在
// InProgress 等下一轮重试,超过上限才判失败并退款。
//
// 反过来做的后果很难收拾:状态一旦进终态,父任务就离开了未完成集合,
// SyncAggregatePipelineParents 再也看不到它,客户拿到一个"成功"但 url 为空、
// 且无法恢复的任务 —— 而生成段的钱照收。
func finishAggregateParent(ctx context.Context, task *model.Task, resultURL, nfsPath string) {
	ref := resultURL
	if ref == "" && nfsPath != "" {
		if persisted, ok := persistTaskResult(ctx, task, nfsPath, ""); ok {
			ref = persisted
		}
	}

	oldStatus := task.Status
	if ref == "" {
		if nfsPath != "" && !taskOutputOBSAdmissionActive(task, nfsPath) {
			// 不是落盘故障，而是策略上根本不允许这枚 OBS 产物交付——重试多少轮
			// 都不会变，直接判失败退款，与主轮询路径 nfs-only 未准入分支同口径。
			task.Status = model.TaskStatusFailure
			task.Progress = "100%"
			task.FailReason = outputOBSNotAdmittedReason
			if task.FinishTime == 0 {
				task.FinishTime = time.Now().Unix()
			}
			won, err := task.UpdateWithStatus(oldStatus)
			if err != nil || !won {
				return
			}
			if task.Quota != 0 {
				RefundTaskQuota(ctx, task, task.FailReason)
			}
			return
		}
		// 没有可交付的产物。与主轮询路径同口径:先重试,超限才判失败退款。
		task.PrivateData.PersistRetryCount++
		if task.PrivateData.PersistRetryCount <= maxPersistRetries {
			common.SysLog(fmt.Sprintf(
				"aggregate pipeline: task %s 暂无可交付产物,保持进行中等待重试(%d/%d)",
				task.TaskID, task.PrivateData.PersistRetryCount, maxPersistRetries))
			task.Status = model.TaskStatusInProgress
			if _, err := task.UpdateWithStatus(oldStatus); err != nil {
				common.SysError(fmt.Sprintf("aggregate pipeline: 更新父任务 %s 失败: %v", task.TaskID, err))
			}
			return
		}
		common.SysError(fmt.Sprintf(
			"aggregate pipeline: task %s 落盘持续失败,判失败并退款", task.TaskID))
		task.Status = model.TaskStatusFailure
		task.Progress = "100%"
		task.FailReason = "成品落盘 OBS 持续失败，无法对外提供访问 URL（请检查媒体存储配置/连通性）"
		if task.FinishTime == 0 {
			task.FinishTime = time.Now().Unix()
		}
		won, err := task.UpdateWithStatus(oldStatus)
		if err != nil || !won {
			return
		}
		if task.Quota != 0 {
			RefundTaskQuota(ctx, task, task.FailReason)
		}
		return
	}

	task.PrivateData.ResultURL = ref
	task.Status = model.TaskStatusSuccess
	task.Progress = "100%"
	refundUnavailable := false

	// 产物审核（§12.4）。父任务不走 updateVideoSingleTask —— partitionTasksForPolling
	// 刻意把它挡在平台轮询之外 —— 所以那边的挂载点覆盖不到这里，漏了这段的后果是
	// **超分/编排的最终成品从不送审**，而它恰恰是真正交付给用户的那一份。
	// 子任务被审过不能替代：父任务交付的是自己的 ResultURL，时机也不同。
	//
	// 与主路径同口径：内容拦截 = 转失败 + 清空产物地址 + 不退费；无法送审 =
	// 失败并退款；预算也共用同一轮的额度。
	needsOBSModeration := ModerateTaskOutputFunc != nil && mediastore.IsOBSRef(ref)
	if needsOBSModeration && !outputModerationAllowed() {
		// 不能跳过审核直接交付 OBS。与轮询主路径同口径：拉回 InProgress、
		// 清掉 Success/FinishTime，等下一轮预算重置后做 OBS 审核。
		// 任务查询/下载都不看状态，只 ResolveResultURL(ResultURL)。
		// 先清空引用，延期期间用户拿不到未审对象的签名 URL。
		if resultURL == "" {
			// 这次 ref 是本次自己新落盘的（不是从子任务继承的）；删掉，避免
			// 跨天重落盘时留下没有引用的未审对象。子任务的 ResultURL 不能删。
			deleteOBSResultRefs(ctx, ref)
		}
		task.PrivateData.ResultURL = ""
		task.Data = nil
		task.PrivateData.ModerationDeferCount++
		if task.PrivateData.ModerationDeferCount > maxOutputModerationDeferrals {
			task.Status = model.TaskStatusFailure
			task.Progress = "100%"
			task.FinishTime = time.Now().Unix()
			task.FailReason = "产物审核因本轮预算持续不足多次延期，未能交付，请稍后重试"
			won, err := task.UpdateWithStatus(oldStatus)
			if err != nil {
				common.SysError(fmt.Sprintf(
					"aggregate pipeline: 父任务 %s 审核延期超限后更新失败: %v", task.TaskID, err))
				return
			}
			if won && task.Quota != 0 {
				RefundTaskQuota(ctx, task, task.FailReason)
			}
			return
		}
		task.Status = model.TaskStatusInProgress
		task.Progress = taskcommon.ProgressInProgress
		task.FinishTime = 0
		if _, err := task.UpdateWithStatus(oldStatus); err != nil {
			common.SysError(fmt.Sprintf(
				"aggregate pipeline: 延期审核父任务 %s 更新失败: %v", task.TaskID, err))
		}
		return
	}
	if needsOBSModeration {
		started := time.Now()
		modResult := ModerateTaskOutputFunc(ctx, task, ref, "")
		outputModerationSpent += time.Since(started)
		if modResult.Unavailable {
			task.Status = model.TaskStatusFailure
			task.FailReason = modResult.Reason
			task.PrivateData.ResultURL = ""
			task.Data = nil
			refundUnavailable = true
			common.SysLog(fmt.Sprintf("aggregate pipeline: task %s 产物审核不可用: %s", task.TaskID, modResult.Reason))
		} else if modResult.Blocked {
			task.Status = model.TaskStatusFailure
			task.FailReason = modResult.Reason
			task.PrivateData.ResultURL = ""
			task.Data = nil
			common.SysLog(fmt.Sprintf("aggregate pipeline: task %s 产物被内容审核拦截", task.TaskID))
		}
	}
	if task.FinishTime == 0 {
		task.FinishTime = time.Now().Unix()
	}

	won, err := task.UpdateWithStatus(oldStatus)
	if err != nil {
		common.SysError(fmt.Sprintf("aggregate pipeline: 更新父任务 %s 失败: %v", task.TaskID, err))
		return
	}
	if !won {
		// 已被别的进程推进过,结算也归它做,这里不能重复记账。
		return
	}
	if refundUnavailable {
		if task.Quota != 0 {
			RefundTaskQuota(ctx, task, task.FailReason)
		}
		return
	}
	// 结算走与普通任务同一条函数:它内部会认出 Stage==2 并改用生成段的回执。
	settleTaskBillingOnComplete(ctx, nil, task, &relaycommon.TaskInfo{})
}

// readErrorBody 取错误响应体，截断到能看清问题又不至于淹没日志的长度。
//
// 上游的错误体通常是一小段 JSON；但**不能不设上限**——这里读的是任意
// 上游的响应，一个出错时回吐 HTML 页面的网关能把一行日志变成几十 KB。
func readErrorBody(r io.Reader) string {
	const limit = 2048
	buf, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return fmt.Sprintf("(读取响应体失败: %v)", err)
	}
	body := strings.TrimSpace(string(buf))
	if body == "" {
		return "(响应体为空)"
	}
	if len(body) > limit {
		return body[:limit] + "…(已截断)"
	}
	return body
}
