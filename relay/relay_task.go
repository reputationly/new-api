package relay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/minimaxv2"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/moderation"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
)

type TaskSubmitResult struct {
	UpstreamTaskID string
	TaskData       []byte
	Platform       constant.TaskPlatform
	Quota          int
	//PerCallPrice   types.PriceData
}

// ResolveOriginTask 处理基于已有任务的提交（remix / continuation）：
// 查找原始任务、从中提取模型名称、将渠道锁定到原始任务的渠道
// （通过 info.LockedChannel，重试时复用同一渠道并轮换 key），
// 以及提取 OtherRatios（时长、分辨率）。
// 该函数在控制器的重试循环之前调用一次，其结果通过 info 字段和上下文持久化。
func ResolveOriginTask(c *gin.Context, info *relaycommon.RelayInfo) *dto.TaskError {
	// 检测 remix action
	path := c.Request.URL.Path
	if strings.Contains(path, "/v1/videos/") && strings.HasSuffix(path, "/remix") {
		info.Action = constant.TaskActionRemix
	}

	// 提取 remix 任务的 video_id
	if info.Action == constant.TaskActionRemix {
		videoID := c.Param("video_id")
		if strings.TrimSpace(videoID) == "" {
			return service.TaskErrorWrapperLocal(fmt.Errorf("video_id is required"), "invalid_request", http.StatusBadRequest)
		}
		info.OriginTaskID = videoID
	}

	if info.OriginTaskID == "" {
		return nil
	}

	// 查找原始任务
	originTask, exist, err := model.GetByTaskId(info.UserId, info.OriginTaskID)
	if err != nil {
		return service.TaskErrorWrapper(err, "get_origin_task_failed", http.StatusInternalServerError)
	}
	if !exist {
		return service.TaskErrorWrapperLocal(errors.New("task_origin_not_exist"), "task_not_exist", http.StatusBadRequest)
	}

	// 从原始任务推导模型名称
	if info.OriginModelName == "" {
		if originTask.Properties.OriginModelName != "" {
			info.OriginModelName = originTask.Properties.OriginModelName
		} else if originTask.Properties.UpstreamModelName != "" {
			info.OriginModelName = originTask.Properties.UpstreamModelName
		} else {
			var taskData map[string]interface{}
			_ = common.Unmarshal(originTask.Data, &taskData)
			if m, ok := taskData["model"].(string); ok && m != "" {
				info.OriginModelName = m
			}
		}
	}

	// 锁定到原始任务的渠道（重试时复用同一渠道，轮换 key）
	ch, err := model.GetChannelById(originTask.ChannelId, true)
	if err != nil {
		return service.TaskErrorWrapperLocal(err, "channel_not_found", http.StatusBadRequest)
	}
	if ch.Status != common.ChannelStatusEnabled {
		return service.TaskErrorWrapperLocal(errors.New("the channel of the origin task is disabled"), "task_channel_disable", http.StatusBadRequest)
	}
	info.LockedChannel = ch

	if originTask.ChannelId != info.ChannelId {
		key, _, newAPIError := ch.GetNextEnabledKey()
		if newAPIError != nil {
			return service.TaskErrorWrapper(newAPIError, "channel_no_available_key", newAPIError.StatusCode)
		}
		common.SetContextKey(c, constant.ContextKeyChannelKey, key)
		common.SetContextKey(c, constant.ContextKeyChannelType, ch.Type)
		common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, ch.GetBaseURL())
		common.SetContextKey(c, constant.ContextKeyChannelId, originTask.ChannelId)

		info.ChannelBaseUrl = ch.GetBaseURL()
		info.ChannelId = originTask.ChannelId
		info.ChannelType = ch.Type
		info.ApiKey = key
	}

	// 提取 remix 参数（时长、分辨率 → OtherRatios）
	if info.Action == constant.TaskActionRemix {
		if originTask.PrivateData.BillingContext != nil {
			// 新的 remix 逻辑：直接从原始任务的 BillingContext 中提取 OtherRatios（如果存在）
			for s, f := range originTask.PrivateData.BillingContext.OtherRatios {
				info.PriceData.AddOtherRatio(s, f)
			}
		} else {
			// 旧的 remix 逻辑：直接从 task data 解析 seconds 和 size（如果存在）
			var taskData map[string]interface{}
			_ = common.Unmarshal(originTask.Data, &taskData)
			secondsStr, _ := taskData["seconds"].(string)
			seconds, _ := strconv.Atoi(secondsStr)
			if seconds <= 0 {
				seconds = 4
			}
			sizeStr, _ := taskData["size"].(string)
			if info.PriceData.OtherRatios == nil {
				info.PriceData.OtherRatios = map[string]float64{}
			}
			info.PriceData.OtherRatios["seconds"] = float64(seconds)
			info.PriceData.OtherRatios["size"] = 1
			if sizeStr == "1792x1024" || sizeStr == "1024x1792" {
				info.PriceData.OtherRatios["size"] = 1.666667
			}
		}
	}

	return nil
}

// RelayTaskSubmit 完成 task 提交的全部流程（每次尝试调用一次）：
// 刷新渠道元数据 → 确定 platform/adaptor → 验证请求 →
// 估算计费(EstimateBilling) → 计算价格 → 预扣费（仅首次）→
// 构建/发送/解析上游请求 → 提交后计费调整(AdjustBillingOnSubmit)。
// 控制器负责 defer Refund 和成功后 Settle。
func RelayTaskSubmit(c *gin.Context, info *relaycommon.RelayInfo) (*TaskSubmitResult, *dto.TaskError) {
	info.InitChannelMeta(c)

	// 1. 确定 platform → 创建适配器 → 验证请求
	platform := constant.TaskPlatform(c.GetString("platform"))
	if platform == "" {
		platform = GetTaskPlatform(c)
	}
	adaptor := GetTaskAdaptor(platform)
	if adaptor == nil {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("invalid api platform: %s", platform), "invalid_api_platform", http.StatusBadRequest)
	}
	// 异步图片:渠道能力判定。放在这里是因为 Distribute 之后才知道 channel_type,
	// 而又必须早于预扣费——拒绝不该产生扣费/退款往返。见 image_async.go。
	if taskErr := checkAsyncImageSupported(c, info); taskErr != nil {
		return nil, taskErr
	}
	adaptor.Init(info)
	// 复位成客户端原始 body 再重建 task_request:上一次尝试可能已把媒体字段改写过
	// (ReplaceRequestBody 是持久替换),不复位则重试换渠道时会拿到上一轮的改写结果。
	// 必须在 ValidateRequestAndSetAction 之前——task_request 正是从 body 重建的。
	RestoreOriginalTaskBody(c)
	if taskErr := adaptor.ValidateRequestAndSetAction(c, info); taskErr != nil {
		return nil, taskErr
	}

	// 1.5 按渠道改写请求里的媒体字段:task:<task_id> 产物引用展开、客户端上传的
	// data-url 卸载到 OBS 换签名 URL(见 docs/inbound-media-offload-design.md)。
	// 放在预扣费之前:失败快速 400,不产生扣费/退款往返。
	if taskErr := rewriteTaskMedia(c, info); taskErr != nil {
		return nil, taskErr
	}

	// 2. 确定模型名称
	modelName := info.OriginModelName
	if modelName == "" {
		modelName = service.CoverTaskActionToModelName(platform, info.Action)
	}

	// 2.5 应用渠道的模型映射（与同步任务对齐）
	info.OriginModelName = modelName
	info.UpstreamModelName = modelName
	if err := helper.ModelMappedHelper(c, info, nil); err != nil {
		return nil, service.TaskErrorWrapperLocal(err, "model_mapping_failed", http.StatusBadRequest)
	}

	// 3. 预生成公开 task ID（仅首次）
	if info.PublicTaskID == "" {
		info.PublicTaskID = model.GenerateTaskID()
	}

	// 3.5 内容审核(挂载点 A)。
	//
	// 位置的三个约束：
	//   - 在 rewriteTaskMedia(1.5) 之后——那一步把 task:<id> 引用展开成实际值，
	//     审核要看的是展开后的内容；
	//   - 在第 2/3 步之后——OriginModelName 对「模型由 action 推导」的端点要到第 2 步
	//     才有值，PublicTaskID 要到第 3 步才生成。放在它们前面会让审核记录的 task_id
	//     恒为空，且 ModelFilter 拿空模型名去匹配，可能套用错误的 mode；
	//   - 在 ModelPriceHelperPerCall(4) 与预扣费之前——拒绝不该产生扣费/退款往返。
	if taskErr := moderateTaskRequest(c, info); taskErr != nil {
		return nil, taskErr
	}

	// 3.6 上传媒体审核（挂载点 C-1）。位置约束与 3.5 完全相同。
	//
	// 排在文本之后：文本审核是进程内的 L0 + 一次文本模型调用，图片是逐张的视觉推理。
	// 一个 prompt 就违规的请求不该先花几百毫秒把图审完再拒。
	if taskErr := moderateTaskMedia(c, info); taskErr != nil {
		return nil, taskErr
	}

	// 4. 价格计算：基础模型价格
	info.OriginModelName = modelName
	firstPrice := info.TaskBasePriceData == nil
	priceData, err := helper.ModelPriceHelperPerCall(c, info)
	if err != nil {
		// 「按次」视频矩阵可以完全脱离 legacy 价格：它在提交时就知道终价，
		// 不该逼运营为它补一个假的 ModelPrice。token 模式仍需 ModelRatio 当预扣
		// 锚点（否则预扣为 0 = 不查余额），缺它照旧报错。见设计文档 §2.6。
		if errors.Is(err, billing_setting.ErrModelSourceRateUnavailable) || !videoPerCallPriceable(c, info) {
			return nil, service.TaskErrorWrapper(err, "model_price_error", http.StatusBadRequest)
		}
	}
	if firstPrice {
		frozen := priceData
		info.TaskBasePriceData = &frozen
		info.TaskBasePriceError = err
		info.TaskBasePriceGroup = info.UsingGroup
	}
	info.PriceData = priceData

	// 4.5 视频计费矩阵（运营可配，见 docs/video-billing-matrix-design.md）。
	//     命中则由矩阵接管定价，跳过下面第 5、6 步——矩阵单价已是终价，
	//     再乘一遍适配器里硬编码的 video_input 折扣就是二次计费。
	info.VideoBilling = nil
	videoMatrixHit := applyVideoPricing(c, info)

	if !videoMatrixHit {
		// 5. 计费估算：让适配器根据用户请求提供 OtherRatios（时长、分辨率等）
		//    必须在 ModelPriceHelperPerCall 之后调用（它会重建 PriceData）。
		//    ResolveOriginTask 可能已在 remix 路径中预设了 OtherRatios，此处合并。
		if estimatedRatios := adaptor.EstimateBilling(c, info); len(estimatedRatios) > 0 {
			for k, v := range estimatedRatios {
				info.PriceData.AddOtherRatio(k, v)
			}
		}

		// 6. 将 OtherRatios 应用到基础额度
		if !common.StringsContains(constant.TaskPricePatches, modelName) {
			for _, ra := range info.PriceData.OtherRatios {
				if ra != 1.0 {
					info.PriceData.Quota = int(float64(info.PriceData.Quota) * ra)
				}
			}
		}
	}

	// 7. 预扣费（仅首次 — 重试时 info.Billing 已存在，跳过；换渠道的资金重定由
	//    控制器在重试前通过 ReconcileBillingForChannelRetry 完成）
	if info.Billing == nil && !info.PriceData.FreeModel {
		info.ForcePreConsume = true
		if apiErr := service.PreConsumeBilling(c, info.PriceData.Quota, info); apiErr != nil {
			return nil, service.TaskErrorFromAPIError(apiErr)
		}
	}

	// 8. 构建请求体
	requestBody, err := adaptor.BuildRequestBody(c, info)
	if err != nil {
		return nil, taskErrorFromAdaptorError(err, "build_request_failed", http.StatusInternalServerError)
	}

	// 9. 发送请求
	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return nil, taskErrorFromAdaptorError(err, "do_request_failed", http.StatusInternalServerError)
	}
	if resp != nil && resp.StatusCode != http.StatusOK {
		responseBody, _ := io.ReadAll(resp.Body)
		// GPUStackPlus 门面 429 = 准入反压("队列满,别再打了"):标 LocalError,
		// 不跨渠道重试放大反压(其它渠道保持原逻辑:429 走正常重试/失败切换)。
		if info.ChannelType == constant.ChannelTypeGPUStackPlus && resp.StatusCode == http.StatusTooManyRequests {
			return nil, service.TaskErrorWrapperLocal(fmt.Errorf("%s", string(responseBody)), "backpressure", resp.StatusCode)
		}
		return nil, service.TaskErrorWrapper(fmt.Errorf("%s", string(responseBody)), "fail_to_fetch_task", resp.StatusCode)
	}

	// 10. 返回 OtherRatios 给下游（header 必须在 DoResponse 写 body 之前设置）
	otherRatios := info.PriceData.OtherRatios
	if otherRatios == nil {
		otherRatios = map[string]float64{}
	}
	ratiosJSON, _ := common.Marshal(otherRatios)
	c.Header("X-New-Api-Other-Ratios", string(ratiosJSON))

	// 11. 解析响应
	upstreamTaskID, taskData, taskErr := adaptor.DoResponse(c, resp, info)
	if taskErr != nil {
		return nil, taskErr
	}

	// 11. 提交后计费调整：让适配器根据上游实际返回调整 OtherRatios
	finalQuota := info.PriceData.Quota
	if adjustedRatios := adaptor.AdjustBillingOnSubmit(info, taskData); len(adjustedRatios) > 0 {
		// 基于调整后的 ratios 重新计算 quota
		finalQuota = recalcQuotaFromRatios(info, adjustedRatios)
		info.PriceData.OtherRatios = adjustedRatios
		info.PriceData.Quota = finalQuota
	}

	return &TaskSubmitResult{
		UpstreamTaskID: upstreamTaskID,
		TaskData:       taskData,
		Platform:       platform,
		Quota:          finalQuota,
	}, nil
}

// taskErrorFromAdaptorError 保留 adaptor 显式返回的 *types.NewAPIError：
// 状态码、错误码和 skip-retry 语义不能在统一兜底里丢掉，否则会被当成可重试的上游 500。
func taskErrorFromAdaptorError(err error, fallbackCode string, fallbackStatus int) *dto.TaskError {
	if apiErr, ok := err.(*types.NewAPIError); ok {
		taskErr := service.TaskErrorFromAPIError(apiErr)
		taskErr.LocalError = types.IsSkipRetryError(apiErr)
		return taskErr
	}
	return service.TaskErrorWrapper(err, fallbackCode, fallbackStatus)
}

// recalcQuotaFromRatios 根据 adjustedRatios 重新计算 quota。
// 公式: baseQuota × ∏(ratio) — 其中 baseQuota 是不含 OtherRatios 的基础额度。
func recalcQuotaFromRatios(info *relaycommon.RelayInfo, ratios map[string]float64) int {
	// 从 PriceData 获取不含 OtherRatios 的基础价格
	baseQuota := info.PriceData.Quota
	// 先除掉原有的 OtherRatios 恢复基础额度
	for _, ra := range info.PriceData.OtherRatios {
		if ra != 1.0 && ra > 0 {
			baseQuota = int(math.Round(float64(baseQuota) / ra))
		}
	}
	// 应用新的 ratios
	result := float64(baseQuota)
	for _, ra := range ratios {
		if ra != 1.0 {
			result *= ra
		}
	}
	return int(math.Round(result))
}

var fetchRespBuilders = map[int]func(c *gin.Context) (respBody []byte, taskResp *dto.TaskError){
	relayconstant.RelayModeSunoFetchByID:  sunoFetchByIDRespBodyBuilder,
	relayconstant.RelayModeSunoFetch:      sunoFetchRespBodyBuilder,
	relayconstant.RelayModeVideoFetchByID: videoFetchByIDRespBodyBuilder,
	relayconstant.RelayModeImageFetchByID: imageFetchByIDRespBodyBuilder,
}

func RelayTaskFetch(c *gin.Context, relayMode int) (taskResp *dto.TaskError) {
	respBuilder, ok := fetchRespBuilders[relayMode]
	if !ok {
		taskResp = service.TaskErrorWrapperLocal(errors.New("invalid_relay_mode"), "invalid_relay_mode", http.StatusBadRequest)
	}

	respBody, taskErr := respBuilder(c)
	if taskErr != nil {
		return taskErr
	}
	if len(respBody) == 0 {
		respBody = []byte("{\"code\":\"success\",\"data\":null}")
	}

	c.Writer.Header().Set("Content-Type", "application/json")
	_, err := io.Copy(c.Writer, bytes.NewBuffer(respBody))
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "copy_response_body_failed", http.StatusInternalServerError)
		return
	}
	return
}

func sunoFetchRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	userId := c.GetInt("id")
	var condition = struct {
		IDs    []any  `json:"ids"`
		Action string `json:"action"`
	}{}
	err := c.BindJSON(&condition)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "invalid_request", http.StatusBadRequest)
		return
	}
	var tasks []any
	if len(condition.IDs) > 0 {
		taskModels, err := model.GetByTaskIds(userId, condition.IDs)
		if err != nil {
			taskResp = service.TaskErrorWrapper(err, "get_tasks_failed", http.StatusInternalServerError)
			return
		}
		for _, task := range taskModels {
			tasks = append(tasks, TaskModel2Dto(task))
		}
	} else {
		tasks = make([]any, 0)
	}
	respBody, err = common.Marshal(dto.TaskResponse[[]any]{
		Code: "success",
		Data: tasks,
	})
	return
}

func sunoFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskId := c.Param("id")
	userId := c.GetInt("id")

	originTask, exist, err := model.GetByTaskId(userId, taskId)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
		return
	}
	if !exist {
		taskResp = service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusBadRequest)
		return
	}

	respBody, err = common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: TaskModel2Dto(originTask),
	})
	return
}

func videoFetchByIDRespBodyBuilder(c *gin.Context) (respBody []byte, taskResp *dto.TaskError) {
	taskId := c.Param("task_id")
	if taskId == "" {
		taskId = c.GetString("task_id")
	}
	userId := c.GetInt("id")

	originTask, exist, err := model.GetByTaskId(userId, taskId)
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "get_task_failed", http.StatusInternalServerError)
		return
	}
	if !exist {
		taskResp = service.TaskErrorWrapperLocal(errors.New("task_not_exist"), "task_not_exist", http.StatusBadRequest)
		return
	}

	// MiniMax v2 官方协议:按原始 RequestURI 前缀分流(中间件改写的是 URL.Path,
	// RequestURI 保留客户端实际请求的路径)。放在实时拉取之前——v2 只服务自建 H3
	// (gpustackplus),那条 Gemini/Vertex 专用的实时分支对它恒不成立。
	if strings.HasPrefix(c.Request.RequestURI, "/v2/query/video_generation/") {
		// 非 v2 提交的任务在本协议下就是不存在。放行的话会给一个从没走过这条协议的任务
		// 编出 task_type=generation / modality=video / content.url —— 而 gpustackplus
		// 一个 platform 底下同时跑 TTS、音乐、超分,那条 url 后面很可能是段音频。
		// 「回显与实际产物不符」正是本兼容层反复要避免的东西。
		if !minimaxv2.IsV2Task(originTask) {
			taskResp = service.TaskErrorWrapperLocal(
				fmt.Errorf("invalid task_id: %s", taskId), "task_not_exist", http.StatusBadRequest)
			return
		}
		respBody, err = minimaxv2.BuildQueryBody(originTask)
		if err != nil {
			taskResp = service.TaskErrorWrapper(err, "marshal_response_failed", http.StatusInternalServerError)
		}
		return
	}

	isOpenAIVideoAPI := strings.HasPrefix(c.Request.RequestURI, "/v1/videos/") ||
		strings.HasPrefix(c.Request.RequestURI, "/pg/videos/")

	// Gemini/Vertex 支持实时查询：用户 fetch 时直接从上游拉取最新状态
	if realtimeResp := tryRealtimeFetch(originTask, isOpenAIVideoAPI); len(realtimeResp) > 0 {
		respBody = realtimeResp
		return
	}

	// OpenAI Video API 格式: 走各 adaptor 的 ConvertToOpenAIVideo
	if isOpenAIVideoAPI {
		adaptor := GetTaskAdaptor(originTask.Platform)
		if adaptor == nil {
			taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("invalid channel id: %d", originTask.ChannelId), "invalid_channel_id", http.StatusBadRequest)
			return
		}
		if converter, ok := adaptor.(channel.OpenAIVideoConverter); ok {
			openAIVideoData, err := converter.ConvertToOpenAIVideo(originTask)
			if err != nil {
				taskResp = service.TaskErrorWrapper(err, "convert_to_openai_video_failed", http.StatusInternalServerError)
				return
			}
			respBody = applyCancelledEcho(originTask, applyAggregateModelEcho(originTask, openAIVideoData))
			return
		}
		taskResp = service.TaskErrorWrapperLocal(fmt.Errorf("not_implemented:%s", originTask.Platform), "not_implemented", http.StatusNotImplemented)
		return
	}

	// 通用 TaskDto 格式
	respBody, err = common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: TaskModel2Dto(originTask),
	})
	if err != nil {
		taskResp = service.TaskErrorWrapper(err, "marshal_response_failed", http.StatusInternalServerError)
	}
	return
}

// tryRealtimeFetch 尝试从上游实时拉取 Gemini/Vertex 任务状态。
// 仅当渠道类型为 Gemini 或 Vertex 时触发；其他渠道或出错时返回 nil。
// 当非 OpenAI Video API 时，还会构建自定义格式的响应体。
func tryRealtimeFetch(task *model.Task, isOpenAIVideoAPI bool) []byte {
	// 已取消的任务不再向上游拉状态 —— 否则这条路会把它**复活**。
	//
	// 取消是「抢本地终态 + 退款」（DELETE /v1/videos/{task_id}），而 Gemini/Vertex 没有
	// 实现 channel.TaskCanceller，上游其实还在跑。下面那段拉到 running/succeeded 后会
	// 无条件覆盖 task.Status 并落库（CAS 的 from 是进函数时的快照，FAILURE→IN_PROGRESS
	// 会成功），于是：已退款的任务重新变回未完成态、重新被轮询捞走结算，而
	// PrivateData.Cancelled 还留着 true —— 对外渲染出一个带着成品 URL 的 "cancelled"。
	//
	// 轮询那条路不受影响（GetAllUnFinishSyncTasks 排除 FAILURE/SUCCESS），只有这条同步
	// 拉取会绕过终态。守卫只拦已取消的任务：其余终态任务的实时拉取是既有行为，
	// 非 OpenAI 路径还依赖它构造响应格式，不在本次改动范围内动它。
	if task.PrivateData.Cancelled {
		return nil
	}
	channelModel, err := model.GetChannelById(task.ChannelId, true)
	if err != nil {
		return nil
	}
	if channelModel.Type != constant.ChannelTypeVertexAi && channelModel.Type != constant.ChannelTypeGemini {
		return nil
	}

	baseURL := constant.ChannelBaseURLs[channelModel.Type]
	if channelModel.GetBaseURL() != "" {
		baseURL = channelModel.GetBaseURL()
	}
	proxy := channelModel.GetSetting().Proxy
	adaptor := GetTaskAdaptor(constant.TaskPlatform(strconv.Itoa(channelModel.Type)))
	if adaptor == nil {
		return nil
	}

	resp, err := adaptor.FetchTask(baseURL, channelModel.Key, map[string]any{
		"task_id": task.GetUpstreamTaskID(),
		"action":  task.Action,
	}, proxy)
	if err != nil || resp == nil {
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil
	}

	ti, err := adaptor.ParseTaskResult(body)
	if err != nil || ti == nil {
		return nil
	}

	snap := task.Snapshot()

	// 将上游最新状态更新到 task
	if ti.Status != "" {
		task.Status = model.TaskStatus(ti.Status)
	}
	if ti.Progress != "" {
		task.Progress = ti.Progress
	}
	if strings.HasPrefix(ti.Url, "data:") {
		// data: URI — kept in Data, not ResultURL
	} else if ti.Url != "" {
		task.PrivateData.ResultURL = ti.Url
	} else if task.Status == model.TaskStatusSuccess {
		// No URL from adaptor — construct proxy URL using public task ID
		task.PrivateData.ResultURL = taskcommon.BuildProxyURL(task.TaskID)
	}

	// 产物审核的已知缺口（§12.4）。这条路是**同步**的：用户查任务时直接向上游拉，
	// 拿到就地落库并把 URL 一并返回，完全不经轮询循环上的挂载点。于是 Gemini/Vertex
	// 走实时拉取完成的任务从不送审，而那正是 data: 视频的主要来源。
	//
	// 这里只出声不拦：把审核塞进来意味着在用户的查询请求上多等最多 30s，
	// 那是要单独决策的取舍（§12.2），不该顺手做掉。但静默漏审比慢更糟——
	// 「审过了都没问题」和「一张都没审」在管理端长得一模一样。
	if task.Status == model.TaskStatusSuccess && snap.Status != model.TaskStatusSuccess &&
		moderation.OutputMediaActive(task.Group, task.Properties.OriginModelName, task.ChannelId) {
		common.SysLog("moderation: 任务 " + task.TaskID +
			" 经 Gemini/Vertex 实时拉取完成，未经过产物审核（同步路径尚未挂载，见 §12.4）")
	}

	if !snap.Equal(task.Snapshot()) {
		_, _ = task.UpdateWithStatus(snap.Status)
	}

	// OpenAI Video API 由调用者的 ConvertToOpenAIVideo 分支处理
	if isOpenAIVideoAPI {
		return nil
	}

	// 非 OpenAI Video API: 构建自定义格式响应
	format := detectVideoFormat(body)
	out := map[string]any{
		"error":    nil,
		"format":   format,
		"metadata": nil,
		"status":   mapTaskStatusToSimple(task.Status),
		"task_id":  task.TaskID,
		"url":      service.ResolveResultURL(context.Background(), task.GetResultURL()),
	}
	respBody, _ := common.Marshal(dto.TaskResponse[any]{
		Code: "success",
		Data: out,
	})
	return respBody
}

// detectVideoFormat 从 Gemini/Vertex 原始响应中探测视频格式
func detectVideoFormat(rawBody []byte) string {
	var raw map[string]any
	if err := common.Unmarshal(rawBody, &raw); err != nil {
		return "mp4"
	}
	respObj, ok := raw["response"].(map[string]any)
	if !ok {
		return "mp4"
	}
	vids, ok := respObj["videos"].([]any)
	if !ok || len(vids) == 0 {
		return "mp4"
	}
	v0, ok := vids[0].(map[string]any)
	if !ok {
		return "mp4"
	}
	mt, ok := v0["mimeType"].(string)
	if !ok || mt == "" || strings.Contains(mt, "mp4") {
		return "mp4"
	}
	return mt
}

// mapTaskStatusToSimple 将内部 TaskStatus 映射为简化状态字符串
func mapTaskStatusToSimple(status model.TaskStatus) string {
	switch status {
	case model.TaskStatusSuccess:
		return "succeeded"
	case model.TaskStatusFailure:
		return "failed"
	case model.TaskStatusQueued, model.TaskStatusSubmitted:
		return "queued"
	default:
		return "processing"
	}
}

// pipelineStageOf 这条任务当前在第几段（0 = 没有后置段）。
//
// 只对**体验区**下发的链（Source=playground，带 PostStages）有意义：聚合链路只用
// Upscale* 字段描述唯一一段超分，没有 PostStages，这里恒返回 0（它的对外契约没要求
// 这个字段；要给它也下发的话，判据补一个 agg.HasUpscale() 即可）。
//
// 只在**还在进行中**时下发：终态后 workflow 已结束，客户端拿 1 或 2 去画进度条只会
// 让人以为"卡在第二段"。
func pipelineStageOf(task *model.Task) int {
	agg := task.PrivateData.Aggregate
	if agg == nil || len(agg.PostStages) == 0 {
		return 0
	}
	if task.Status != model.TaskStatusInProgress && task.Status != model.TaskStatusQueued && task.Status != model.TaskStatusSubmitted {
		return 0
	}
	if agg.Stage <= 0 {
		return 1
	}
	return agg.Stage
}

func TaskModel2Dto(task *model.Task) *dto.TaskDto {
	return &dto.TaskDto{
		ID:            task.ID,
		CreatedAt:     task.CreatedAt,
		UpdatedAt:     task.UpdatedAt,
		TaskID:        task.TaskID,
		Platform:      string(task.Platform),
		UserId:        task.UserId,
		Group:         task.Group,
		ChannelId:     task.ChannelId,
		Quota:         task.Quota,
		Action:        task.Action,
		Status:        string(task.Status),
		FailReason:    task.FailReason,
		ResultURL:     service.ResolveResultURL(context.Background(), task.GetResultURL()),
		SubmitTime:    task.SubmitTime,
		StartTime:     task.StartTime,
		FinishTime:    task.FinishTime,
		Progress:      task.Progress,
		PipelineStage: pipelineStageOf(task),
		Properties:    task.Properties,
		Username:      task.Username,
		Data:          task.Data,
	}
}
