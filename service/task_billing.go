package service

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/gin-gonic/gin"
)

// IsTaskPerCallBilling 判定任务是否「按次/按个」计费。
//
// **这是唯一的判定入口**：轮询期是否跳过差额结算（TaskBillingContext.PerCallBilling）、
// 消费日志是否标 count_billing（对账据此按「个」计数），都必须走它。
//
// 此前这套逻辑在 controller 与 service 各写了一份、靠注释约束「保持一致」，
// 结果给视频矩阵改了 controller 那一份、漏了这一份，对账把一单 20 万 token 的
// 视频任务算成了 1 个计件。收成一个函数就消掉了这个约束本身。
//
// token 模式的视频矩阵必须走轮询期差额结算，故两个来源都要屏蔽：
//   - PriceData.UsePrice —— 已由 applyVideoPricing 在提交侧清零，这里是纵深
//   - TaskPricePatches   —— 环境变量 TASK_PRICE_PATCH 里的模型名单
func IsTaskPerCallBilling(info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	if info.TaskRelayInfo != nil && info.VideoBilling != nil &&
		info.VideoBilling.Mode == ratio_setting.VideoPriceModeToken {
		return false
	}
	return common.StringsContains(constant.TaskPricePatches, info.OriginModelName) ||
		info.PriceData.UsePrice
}

// IsDeferredUsageBilling 判定该任务是否走「上游返回用量计费」——提交时不记账，
// 完成拿到真实用量后记一次终值。
//
// 只对命中 token 计费的任务启用：那类任务的实收由上游返回的 token 数决定，提交时
// 只能按锚点预扣一个偏保守的数（实测预扣 ¥12.75 / 实收 ¥2.33）。若照常在提交时记账，
// 使用日志会出现「一条 ¥12.75 消费 + 一条 ¥10.42 退款」这种要做减法才看得懂的组合，
// 而供应商侧同一单只有一条 ¥2.33。
//
// 覆盖两类：
//   - token 模式的视频矩阵；
//   - 按量计费的异步图片（引擎按画幅报 token：2K 4096、4K 16384，差 4 倍，而预扣
//     锚点是写死的 25 万 tokens，4K 一单预扣 ¥1.5 而实收 ¥0.16）。按次计费的图片
//     （dall-e 那类）不受影响：它们的价在提交时就定死了。
//
// **预扣本身照做**——它是唯一的余额闸门，拆掉的话余额为 0 的用户能无限提交，
// 几百秒后才发现收不到钱。这里改的只是记账时机，不是资金动作。
//
// 不覆盖 midjourney / suno / sora 等既有 task：它们的预扣与实收本就接近，
// 且改动会波及既有对账口径。
func IsDeferredUsageBilling(info *relaycommon.RelayInfo) bool {
	if info == nil || info.TaskRelayInfo == nil {
		return false
	}
	if info.VideoBilling != nil && info.VideoBilling.Mode == ratio_setting.VideoPriceModeToken {
		return true
	}
	return info.RelayMode == relayconstant.RelayModeImageSubmit &&
		!info.PriceData.UsePrice &&
		info.PriceData.ModelRatio > 0
}

// isDeferredTaskUsageBilling 是 IsDeferredUsageBilling 的结算侧版本。
// 判据必须与它严格一致——提交时按哪个口径跳过记账，完成时就得按哪个口径补记，
// 两边不一致会造成「记两次」或「一次都不记」。
//
// 优先读提交时冻结的标记：存量任务（本次改动前提交）没有这个字段，必须继续沿用
// 原来的视频矩阵判据，否则它们会在结算侧被当成「提交时已记账」而只补差额——
// 而那些任务提交时压根没记过账，用户账上会凭空少一单。
func isDeferredTaskUsageBilling(task *model.Task) bool {
	bc := task.PrivateData.BillingContext
	if bc == nil {
		return false
	}
	if bc.DeferredUsage {
		return true
	}
	return bc.VideoBilling != nil &&
		bc.VideoBilling.Mode == ratio_setting.VideoPriceModeToken
}

// fillVideoBillingOther 把视频计费矩阵命中的那一格写进日志 other。
//
// 提交侧的消费日志（LogTaskConsumption）与结算/退款日志（taskBillingOther）都要填：
// 差额为 0 时不写结算日志、per_call 模式压根不走结算，那些情况下主消费记录是
// 唯一的记录。缺了这组字段，前端 usage-log 的矩阵分支不会触发，会退回去显示一个
// 没参与计算的 model_ratio。
func fillVideoBillingOther(other map[string]interface{}, mode, resolution string, unitPrice float64, hasVideoInput bool, seconds int, deliveredSeconds float64) {
	if mode == "" {
		return
	}
	other["video_price_mode"] = mode
	other["video_unit_price"] = unitPrice
	other["video_resolution"] = resolution
	other["video_has_input"] = hasVideoInput
	// 写**计费乘数**而不是请求秒数：H3 的帧栅格(2 s → 2.333 s)与超分的探测时长
	// (5.167 s)都与请求值不同，日志按请求值展示时，前端的「单价 × 秒数 × 倍率」
	// 反算出来永远差一截——实测就是这么差了一成六。
	billable := float64(seconds)
	if deliveredSeconds > 0 {
		billable = deliveredSeconds
	}
	billable = math.Round(billable*1000) / 1000
	if billable > 0 {
		other["video_seconds"] = billable
	}
}

// LogTaskConsumption 记录任务消费日志和统计信息（仅记录，不涉及实际扣费）。
// 实际扣费已由 BillingSession（PreConsumeBilling + SettleBilling）完成。
func LogTaskConsumption(c *gin.Context, info *relaycommon.RelayInfo) {
	tokenName := c.GetString("token_name")
	logContent := fmt.Sprintf("操作 %s", info.Action)
	// 支持任务仅按次计费
	if common.StringsContains(constant.TaskPricePatches, info.OriginModelName) {
		logContent = fmt.Sprintf("%s，按次计费", logContent)
	} else {
		if len(info.PriceData.OtherRatios) > 0 {
			var contents []string
			for key, ra := range info.PriceData.OtherRatios {
				if 1.0 != ra {
					contents = append(contents, fmt.Sprintf("%s: %.2f", key, ra))
				}
			}
			if len(contents) > 0 {
				logContent = fmt.Sprintf("%s, 计算参数：%s", logContent, strings.Join(contents, ", "))
			}
		}
	}
	other := make(map[string]interface{})
	other["is_task"] = true
	// 任务 ID:提交日志在任务落库之前写,但对外的公开 ID 在提交前已经生成(PublicTaskID),
	// 直接用它。结算与退款日志一直带着 task_id,这里补齐,两条就能对回同一个任务。
	ownTaskID := ""
	if info.TaskRelayInfo != nil {
		ownTaskID = info.TaskRelayInfo.PublicTaskID
	}
	if ownTaskID != "" {
		other["task_id"] = ownTaskID
	}
	// 聚合流水线两段的归类标签(只展示,不参与金额)。
	for k, v := range PipelineLogLabels(c, ownTaskID) {
		other[k] = v
	}
	// 计费来源。这条是**提交时**的消费日志，走 RecordConsumeLog 自建 other，
	// 不经过 taskBillingOther，所以要单独补。订阅计费扣的是 UserSubscription.AmountUsed、
	// 不动 users.quota，资金对账靠这一项把它从现金消耗里剔除；漏了的话每个成功的
	// 订阅异步任务都会让自洽校验报一次假的「现金账不平」。
	// 调用方先 SettleBilling 后记日志，此时 BillingSource 已由 syncRelayInfo 就绪。
	if info.BillingSource != "" {
		other["billing_source"] = info.BillingSource
	}
	// 套餐权益的归因与降级记录，与同步请求同一份（appendEntitlementInfo）
	appendEntitlementInfo(info, other)
	// 仅「按次/按个」任务才按「个」计费，需打 count_billing 供对账归类
	// （reconcile_helpers.go 据此把整单算作 TokensCount=1）。token 计费任务必须保留
	// token 用量，不能标计件——判定与 TaskBillingContext.PerCallBilling 同源。
	if IsTaskPerCallBilling(info) {
		other["count_billing"] = true
	}
	if info.TaskRelayInfo != nil && info.VideoBilling != nil {
		vb := info.VideoBilling
		fillVideoBillingOther(other, vb.Mode, vb.Resolution, vb.UnitPrice, vb.HasVideoInput, vb.Seconds, vb.DeliveredSeconds)
		if vb.PreconsumeTokensEst > 0 {
			other["video_preconsume_tokens_est"] = vb.PreconsumeTokensEst
			logContent += fmt.Sprintf("，预估视频 tokens %d", vb.PreconsumeTokensEst)
		}
		if info.PriceData.PricingCurrency == "USD" && vb.DeliveredSeconds > 0 {
			other["video_billed_seconds"] = vb.DeliveredSeconds
		}
	}
	other["request_path"] = c.Request.URL.Path
	other["price_unit"] = common.PriceUnitCNY
	appendPricingCurrency(other, info.PriceData)
	if requestParams := TaskAdminRequestParams(c); len(requestParams) > 0 {
		other["admin_info"] = map[string]interface{}{
			"request_params": requestParams,
		}
	}
	other["model_price"] = info.PriceData.ModelPrice
	if info.PriceData.ModelRatio > 0 {
		other["model_ratio"] = info.PriceData.ModelRatio
	}
	other["group_ratio"] = info.PriceData.GroupRatioInfo.GroupRatio
	if info.PriceData.GroupRatioInfo.HasSpecialRatio {
		other["user_group_ratio"] = info.PriceData.GroupRatioInfo.GroupSpecialRatio
	}
	appendTimeRule(other, info.PriceData.GroupRatioInfo)
	if info.IsModelMapped {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = info.UpstreamModelName
	}
	model.RecordConsumeLog(c, info.UserId, model.RecordConsumeLogParams{
		ChannelId: info.ChannelId,
		ModelName: info.OriginModelName,
		TokenName: tokenName,
		Quota:     info.PriceData.Quota,
		// 调用方（controller/relay.go）先 SettleBilling 后记日志，混扣积分量已就绪
		PointsConsumed: info.PointsConsumed,
		CreditConsumed: info.CreditConsumed,
		Content:        logContent,
		TokenId:        info.TokenId,
		Group:          info.UsingGroup,
		Other:          other,
	})
	model.UpdateUserUsedQuotaAndRequestCount(info.UserId, info.PriceData.Quota)
	model.UpdateChannelUsedQuota(info.ChannelId, info.PriceData.Quota)
}

// ---------------------------------------------------------------------------
// 异步任务计费辅助函数
// ---------------------------------------------------------------------------

// resolveTokenKey 通过 TokenId 运行时获取令牌 Key（用于 Redis 缓存操作）。
// 如果令牌已被删除或查询失败，返回空字符串。
func resolveTokenKey(ctx context.Context, tokenId int, taskID string) string {
	token, err := model.GetTokenById(tokenId)
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("获取令牌 key 失败 (tokenId=%d, task=%s): %s", tokenId, taskID, err.Error()))
		return ""
	}
	return token.Key
}

// taskTouchesWallet 该任务的资金来源是否真的会扣减 User.Quota。
// 只有这类来源才谈得上「透支结转为信用欠款」。
func taskTouchesWallet(task *model.Task) bool {
	switch task.PrivateData.BillingSource {
	case BillingSourceSubscription, BillingSourceEntitlement:
		return false
	}
	return true
}

// taskIsSubscription 判断任务是否通过订阅计费。
func taskIsSubscription(task *model.Task) bool {
	return task.PrivateData.BillingSource == BillingSourceSubscription && task.PrivateData.SubscriptionId > 0
}

// taskAdjustFunding 调整任务的资金来源（钱包/订阅/混扣），delta > 0 表示扣费，delta < 0 表示退还。
func taskAdjustFunding(task *model.Task, delta int) error {
	if taskIsSubscription(task) {
		return model.PostConsumeUserSubscriptionDelta(task.PrivateData.SubscriptionId, int64(delta))
	}
	// 混扣任务：按提交时持久化的积分拆分原路调整（codex review 第九轮）。
	// 否则积分实付的任务失败后全额退进钱包——营销积分被洗成真实余额（套利通道）；
	// 重算补扣也会漏掉积分优先。调用方随后的 task.Update() 会持久化拆分变更。
	if task.PrivateData.BillingSource == BillingSourceHybrid {
		return taskAdjustHybridFunding(task, delta)
	}
	// 权益任务：扣的是次数与算力点批次，一分钱没从钱包出。落到下面的钱包分支会
	// 退还一笔从未扣过的钱（凭空送真钱），而消耗掉的算力点纹丝不动——与积分、
	// 授信那两条是完全同构的套利通道。
	if task.PrivateData.BillingSource == BillingSourceEntitlement {
		return taskAdjustEntitlementFunding(task, delta)
	}
	if delta > 0 {
		return model.DecreaseUserQuota(task.UserId, delta, false)
	}
	return taskRefundWallet(task, -delta)
}

// taskRefundWallet 退还「钱包份额」：先冲销授信欠款，余下才进现金。
//
// 授信在本设计里是钱包的一种形态（余额扣成负数、结算时结转为欠款），所以凡是要退回
// 钱包的钱都必须先经过这里。混扣任务的 wRefund 同样要走——只在纯钱包分支冲销的话，
// 混扣任务的信用部分会被退进钱包而 credit_used 一分不减，与积分被洗成真实余额
// 是同一条套利通道。
//
// 调用点必须是「已经算出钱包份额之后」：若在 funding 分流**之前**先冲信用，
// HybridFunding 仍会按原始 task.Quota 计算钱包份额（wc := task.Quota − pc），
// 把已冲销的那部分重复算进钱包，退款拆分就会偏向现金。
//
// 以持久化的 CreditConsumed 封顶，全额退款自然还原为精确拆分。
func taskRefundWallet(task *model.Task, refund int) error {
	reduced, err := RefundWalletQuotaWithCredit(task.UserId, refund, task.PrivateData.CreditConsumed)
	task.PrivateData.CreditConsumed -= reduced
	return err
}

func RefundWalletQuotaWithCredit(userID, refund, creditConsumed int) (int, error) {
	if refund <= 0 {
		return 0, nil
	}
	creditRefund := min(refund, max(0, creditConsumed))
	if creditRefund > 0 {
		reduced, err := model.ReduceUserCreditUsed(userID, int64(creditRefund))
		if err != nil {
			return 0, err
		}
		creditRefund = int(reduced)
	}
	if cash := refund - creditRefund; cash > 0 {
		return creditRefund, model.IncreaseUserQuota(userID, cash, false)
	}
	return creditRefund, nil
}

// taskAdjustHybridFunding 混扣任务的轮询期资金调整，语义与同步路径 HybridFunding 对齐：
//   - 退款（delta<0）：钱包优先退（真钱保护，与 Settle 负分支同策略），积分部分以提交时
//     实付 PointsConsumed 封顶原路退（db=true 直写）——全额退款自然还原为精确拆分；
//   - 补扣（delta>0）：复用 HybridFunding.Settle（积分优先重试、钱包无条件兜底——
//     服务已交付语义），并同步 PointsUsed 与持久化拆分。
func taskAdjustHybridFunding(task *model.Task, delta int) error {
	pc := task.PrivateData.PointsConsumed
	if delta < 0 {
		refund := -delta
		// 调用时 task.Quota 仍是已计费额（重算在资金调整成功后才改写 task.Quota）
		wc := max(task.Quota-pc, 0)
		pRefund := min(max(refund-wc, 0), pc) // 钱包份额之外的部分退积分，以实付封顶
		wRefund := refund - pRefund
		if wRefund > 0 {
			// 钱包份额先冲授信欠款再退现金（见 taskRefundWallet）
			if err := taskRefundWallet(task, wRefund); err != nil {
				return err
			}
		}
		if pRefund > 0 {
			if err := model.IncreaseUserPoints(task.UserId, pRefund, true); err != nil {
				return err
			}
			task.PrivateData.PointsConsumed = pc - pRefund
		}
		return nil
	}
	h := &HybridFunding{userId: task.UserId}
	if err := h.Settle(delta); err != nil {
		return err
	}
	if p := h.PointsConsumed(); p > 0 {
		task.PrivateData.PointsConsumed = pc + p
		if err := model.AddUserPointsUsed(task.UserId, p); err != nil {
			common.SysLog("failed to add user points used for task recalc: " + err.Error())
		}
	}
	return nil
}

// taskAdjustTokenQuota 调整任务的令牌额度，delta > 0 表示扣费，delta < 0 表示退还。
// 需要通过 resolveTokenKey 运行时获取 key（不从 PrivateData 中读取）。
func taskAdjustTokenQuota(ctx context.Context, task *model.Task, delta int) {
	if task.PrivateData.TokenId <= 0 || delta == 0 {
		return
	}
	tokenKey := resolveTokenKey(ctx, task.PrivateData.TokenId, task.TaskID)
	if tokenKey == "" {
		return
	}
	var err error
	if delta > 0 {
		err = model.DecreaseTokenQuota(task.PrivateData.TokenId, tokenKey, delta)
	} else {
		err = model.IncreaseTokenQuota(task.PrivateData.TokenId, tokenKey, -delta)
	}
	if err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("调整令牌额度失败 (delta=%d, task=%s): %s", delta, task.TaskID, err.Error()))
	}
}

// taskBillingOther 从 task 的 BillingContext 构建日志 Other 字段。
func taskBillingOther(task *model.Task) map[string]interface{} {
	other := make(map[string]interface{})
	// 聚合流水线两段的归类标签,提交时冻结在私有数据里,结算/退款日志照样带上。
	for k, v := range task.PrivateData.PipelineLabels {
		other[k] = v
	}
	// 计费来源。同步路径由 appendBillingInfo 写入，异步任务此前漏了这一项，
	// 造成两个后果：前端的「订阅抵扣」标签只在同步请求上出现；资金对账无法把订阅
	// 消费从现金消耗里剔除——订阅扣的是 UserSubscription.AmountUsed、不动 users.quota，
	// 漏剔就等于减掉一笔从未发生的现金支出，每个成功的订阅异步任务都会让自洽校验
	// 报一次假的「现金账不平」。值在提交时就冻结在 PrivateData 里（controller/relay.go）。
	if bs := task.PrivateData.BillingSource; bs != "" {
		other["billing_source"] = bs
	}
	// 套餐任务（权益或老式订阅额度）的退款 / 差额日志要能归到套餐上（履约率报表按套餐
	// 净额化）。提交日志带套餐 id，这两条只有提交时冻结的订阅 id，报表按它反查套餐。
	if bs := task.PrivateData.BillingSource; (bs == BillingSourceEntitlement || bs == BillingSourceSubscription) &&
		task.PrivateData.SubscriptionId > 0 {
		other["subscription_id"] = task.PrivateData.SubscriptionId
	}
	if bc := task.PrivateData.BillingContext; bc != nil {
		// 标记随任务一起冻结：迁移会把历史任务补齐为 "cny"
		if bc.PricingCurrency != "" {
			other["pricing_currency"] = bc.PricingCurrency
		}
		if bc.ModelSourceRate > 0 {
			other["model_source_rate"] = bc.ModelSourceRate
		}
		if bc.PriceUnit != "" {
			other["price_unit"] = bc.PriceUnit
		}
		other["model_price"] = bc.ModelPrice
		if bc.ModelRatio > 0 {
			other["model_ratio"] = bc.ModelRatio
		}
		other["group_ratio"] = bc.GroupRatio
		// 按量计费的图片任务：把结算真正用到的分量倍率与图片用量一并写进日志。
		//
		// 只在结算确实走了「图片实测用量」那条路（BilledUsage 非空）时才写：前端
		// 按 completion_ratio 是否存在渲染「输出价格」，而视频 token 重算并不按
		// completion_ratio 折算用量，无条件写会让日志的算式与实收对不上。
		if bu := task.PrivateData.BilledUsage; bu != nil {
			if bc.CompletionRatio > 0 {
				other["completion_ratio"] = bc.CompletionRatio
			}
			if bc.ImageRatio > 0 {
				other["image_ratio"] = bc.ImageRatio
			}
			if bu.ImageTokens > 0 {
				other["image"] = true
				other["image_output"] = bu.ImageTokens
			}
		}
		// 时段折扣用提交时冻结的串，不重新解析：group_ratio 冻的是提交时刻的终值，
		// 标签要与它同源，否则 07:59 提交、08:01 出片的任务会标成没打折而钱按打折扣。
		if bc.TimeRule != "" {
			other["time_rule"] = bc.TimeRule
		}
		if count := task.PrivateData.ArkVideoWebSearchCount; count > 0 {
			other["ark_video_web_search_count"] = count
			if bc.ArkVideoWebSearchPrice != nil {
				other["ark_video_web_search_price"] = *bc.ArkVideoWebSearchPrice
			}
		}
		if len(bc.OtherRatios) > 0 {
			for k, v := range bc.OtherRatios {
				other[k] = v
			}
		}
		// 视频计费矩阵命中时把查到哪一格也记进日志——否则运营对着一条金额
		// 无从判断是取了 720p 还是 1080p、含不含视频输入，对账就没法追。
		//
		// 单价为 0 = 提交时定不出档位、上游回执也没能补上（见 applyVideoPricing 的
		// 未命中分支），这一单的金额其实是 token 重算或兜底算出来的，没走矩阵。
		// 此时**不能**写这组字段：前端只按 video_price_mode 是否存在就切到矩阵展示，
		// 会渲染出一条算得 0 的算式，还把真正参与计算的 model_ratio 那行屏蔽掉。
		if vb := bc.VideoBilling; vb != nil && vb.UnitPrice > 0 {
			fillVideoBillingOther(other, vb.Mode, vb.Resolution, vb.UnitPrice, vb.HasVideoInput, vb.Seconds, vb.DeliveredSeconds)
			if vb.PreconsumeTokensEst > 0 {
				other["video_preconsume_tokens_est"] = vb.PreconsumeTokensEst
			}
			if bc.PricingCurrency == "USD" && vb.DeliveredSeconds > 0 {
				other["video_billed_seconds"] = vb.DeliveredSeconds
			}
		}
	}
	props := task.Properties
	if props.RequestPath != "" {
		other["request_path"] = props.RequestPath
	}
	if props.UpstreamModelName != "" && props.UpstreamModelName != props.OriginModelName {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = props.UpstreamModelName
	}
	if len(task.PrivateData.RequestParams) > 0 {
		other["admin_info"] = map[string]interface{}{
			"request_params": task.PrivateData.RequestParams,
		}
	}
	// 只有按次/按个任务才标计件。token 计费任务（PerCallBilling=false，差额结算走
	// RecalculateTaskQuotaByTokens）保留 token 用量，避免对账把它误当 1 个计件。
	// BillingContext 缺失时无从判定，保守沿用旧行为（视为按次）。
	if bc := task.PrivateData.BillingContext; bc == nil || bc.PerCallBilling {
		other["count_billing"] = true
	}
	return other
}

// taskModelName 从 BillingContext 或 Properties 中获取模型名称。
func taskModelName(task *model.Task) string {
	if bc := task.PrivateData.BillingContext; bc != nil && bc.OriginModelName != "" {
		return bc.OriginModelName
	}
	return task.Properties.OriginModelName
}

// RefundTaskQuota 统一的任务失败退款逻辑。
// 当异步任务失败时，将预扣的 quota 退还给用户（支持钱包和订阅），并退还令牌额度。
func RefundTaskQuota(ctx context.Context, task *model.Task, reason string) {
	quota := task.Quota
	if quota == 0 {
		return
	}

	// 退款前先取实付积分：taskAdjustHybridFunding 会在退款时把
	// task.PrivateData.PointsConsumed 减掉已退部分，之后就拿不到原值了。
	// 全额退款下退还的积分恰好等于这个数（pRefund 以实付封顶，refund=task.Quota 时全退）。
	// 不记的话退款日志的 points_consumed 恒为 0，资金对账在积分侧减不掉这笔退还，
	// 每次混扣任务失败都会报一次假的「赠送积分账不平」。
	pointsRefunded := task.PrivateData.PointsConsumed
	creditBefore := task.PrivateData.CreditConsumed

	// 1. 退还资金来源（钱包或订阅）
	if err := taskAdjustFunding(task, -quota); err != nil {
		logger.LogWarn(ctx, fmt.Sprintf("退还资金来源失败 task %s: %s", task.TaskID, err.Error()))
		return
	}
	creditRefunded := creditBefore - task.PrivateData.CreditConsumed

	// 2. 退还令牌额度
	taskAdjustTokenQuota(ctx, task, -quota)

	// 3. 「上游返回用量计费」的任务提交时没记过账，全额退款后净消费为 0——
	//    既不用回冲统计，也不该写日志。写了就是一条没有对应消费行的孤儿退款，
	//    比这次要消除的「两行」还难懂。任务本身的失败状态在 tasks 表里有记录。
	if isDeferredTaskUsageBilling(task) {
		if creditRefunded >= min(creditBefore, quota-pointsRefunded) {
			logger.LogInfo(ctx, fmt.Sprintf("任务 %s 失败退款 %s（延迟记账，未产生消费记录）：%s",
				task.TaskID, logger.LogQuota(quota), reason))
			return
		}
		// 已收回的授信退到了钱包，净消费为零也不能省略这次账户变动。
		recordTaskPrecharge(task, quota, pointsRefunded, creditBefore, taskSettledUsage{})
	} else {
		// 4. 回冲已用额度统计。提交时 LogTaskConsumption 按预扣额记过一次，任务失败全额
		//    退款后这笔消费实际为 0，不冲的话用户看到的「已用额度」会把失败的单也算进去。
		//    次数不回冲——请求确实发生过。
		model.UpdateUserUsedQuotaOnly(task.UserId, -quota)
		model.UpdateChannelUsedQuota(task.ChannelId, -quota)
	}

	// 5. 记录日志
	other := taskBillingOther(task)
	other["task_id"] = task.TaskID
	if task.PrivateData.UpstreamTaskID != "" {
		other["upstream_task_id"] = task.PrivateData.UpstreamTaskID
	}
	other["reason"] = reason
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    task.UserId,
		LogType:   model.LogTypeRefund,
		Content:   "",
		ChannelId: task.ChannelId,
		ModelName: taskModelName(task),
		Quota:     quota,
		TokenId:   task.PrivateData.TokenId,
		TokenName: task.PrivateData.TokenName,
		Group:     task.Group,
		Other:     other,
		// 退还的积分与冲销的授信。与 Quota 同为正数，由对账侧按负消费净额化。
		PointsConsumed: pointsRefunded,
		CreditConsumed: creditRefunded,
		Ip:             task.PrivateData.ClientIp,
		UserAgent:      task.PrivateData.ClientUserAgent,
	})
}

func recordTaskPrecharge(task *model.Task, quota, points, credit int, usage taskSettledUsage) {
	other := taskBillingOther(task)
	other["task_id"] = task.TaskID
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:           task.UserId,
		LogType:          model.LogTypeConsume,
		Content:          "预扣费用",
		ChannelId:        task.ChannelId,
		ModelName:        taskModelName(task),
		Quota:            quota,
		TokenId:          task.PrivateData.TokenId,
		TokenName:        task.PrivateData.TokenName,
		Group:            task.Group,
		Other:            other,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		PointsConsumed:   points,
		CreditConsumed:   credit,
		Ip:               task.PrivateData.ClientIp,
		UserAgent:        task.PrivateData.ClientUserAgent,

		RequiredForReconciliation: true,
	})
}

// RecalculateTaskQuota 通用的异步差额结算。
// actualQuota 是任务完成后的实际应扣额度，与预扣额度 (task.Quota) 做差额结算。
// reason 用于日志记录（例如 "token重算" 或 "adaptor调整"）。
func RecalculateTaskQuota(ctx context.Context, task *model.Task, actualQuota int, reason string) {
	recalculateTaskQuota(ctx, task, actualQuota, taskSettledUsage{}, reason)
}

// taskSettledUsage 结算时要一并写进日志的用量。零值表示不适用（按次计费）。
//
// 按 token 计费的任务必须传：不传的话日志里只有一个孤零零的金额，前端拼不出
// 「tokens × 单价 × 倍率 = 金额」这条算式，对账时无法与供应商明细逐项核对。
type taskSettledUsage struct {
	PromptTokens     int
	CompletionTokens int
}

// recalculateTaskQuota 带用量的版本。
//
// 返回是否真的结算了。返回 false 时调用方须继续找别的结算路径或走兜底——
// 静默失败会让「上游返回用量计费」的任务既不退预扣也不记账。
func recalculateTaskQuota(ctx context.Context, task *model.Task, actualQuota int, usage taskSettledUsage, reason string) bool {
	deferred := isDeferredTaskUsageBilling(task)

	// actualQuota == 0 对延迟记账是**合法结果**：免费分组（groupRatio=0），
	// 或极小额被 int() 截断。此时仍要退还预扣、并记一条 0 元消费——
	// 早退的话免费任务永远不出现在日志里，被截断的那种还会白留一笔预扣。
	//
	// 非延迟记账保持既有语义（0 = 无调整），不动 sora / midjourney 那些渠道。
	if actualQuota < 0 || (actualQuota == 0 && !deferred) {
		return false
	}
	preConsumedQuota := task.Quota
	quotaDelta := actualQuota - preConsumedQuota

	// 延迟记账的任务提交时没写过日志，即便预扣恰好等于实收也必须在这里补记一条，
	// 否则这一单在使用日志里完全不存在。
	if quotaDelta == 0 && !deferred {
		logger.LogInfo(ctx, fmt.Sprintf("任务 %s 预扣费准确（%s，%s）",
			task.TaskID, logger.LogQuota(actualQuota), reason))
		return true
	}

	logger.LogInfo(ctx, fmt.Sprintf("任务 %s 差额结算：delta=%s（实际：%s，预扣：%s，%s）",
		task.TaskID,
		logger.LogQuota(quotaDelta),
		logger.LogQuota(actualQuota),
		logger.LogQuota(preConsumedQuota),
		reason,
	))

	// 资金调整前的实付积分。混扣任务多退少补会改写 PrivateData.PointsConsumed，
	// 前后差值就是**本次**动用的积分，差额日志要记的是它而不是整单值。
	pointsBefore := task.PrivateData.PointsConsumed
	creditBefore := task.PrivateData.CreditConsumed

	// 调整资金来源。预扣是真实发生过的，延迟记账也一样要多退少补。
	if quotaDelta != 0 {
		if err := taskAdjustFunding(task, quotaDelta); err != nil {
			logger.LogError(ctx, fmt.Sprintf("差额结算资金调整失败 task %s: %s", task.TaskID, err.Error()))
			return false
		}
	}

	// 补扣后结转透支。同步路径由 BillingSession.syncCreditConsumed 做，异步轮询期
	// 这条差额结算是另一条入口，不补的话：quota 被补扣打成负数后永久停在那里、
	// credit_used 不增、日志 CreditConsumed 记 0——负余额被算进现金口径，
	// 现金账与信用账**各自都能自洽**，每日校验抓不到，而应收被实实在在地低估。
	//
	// 只有真正扣 User.Quota 的来源才结转：订阅扣的是 UserSubscription.AmountUsed，
	// 权益扣的是次数与算力点批次，两者都没让 quota 少一分。对它们结转会把一笔与本
	// 任务无关的旧透支记到这个任务头上，而对账侧把这两种来源的日志整个排除在外，
	// 于是 credit_used 涨了、对账看不到，信用账报假不平。
	//
	// 与同步路径 BillingSession.syncCreditConsumed 用同一套白名单口径——那条是这条的
	// 镜像，上一轮只改了同步侧、漏了这里。用白名单而不是继续列黑名单：再加资金来源
	// 时漏改的默认结果是「不结转」，比「误结转别人的透支」安全得多。
	//
	// 退款方向（quotaDelta < 0）由 taskRefundWallet 走冲销路径，不在此处。
	pointsDelta := task.PrivateData.PointsConsumed - pointsBefore
	if quotaDelta > 0 && taskTouchesWallet(task) {
		if settled, serr := model.SettleOverdraftToCredit(task.UserId, int64(quotaDelta-pointsDelta)); serr != nil {
			common.SysLog(fmt.Sprintf("failed to settle overdraft for task %s: %s", task.TaskID, serr.Error()))
		} else if settled > 0 {
			task.PrivateData.CreditConsumed += int(settled)
		}
	}

	// 调整令牌额度
	taskAdjustTokenQuota(ctx, task, quotaDelta)

	task.Quota = actualQuota

	var logType int
	var logQuota int
	// 积分实付只跟着「整单终值」那条日志走。差额日志的 Quota 是增量，挂上整单的
	// 积分数对不上；而延迟记账下这一条就是整单，不填的话混扣的视频单在使用日志里
	// 一律显示成纯余额扣费（前端按 points_consumed>0 才显示「积分抵扣」标签）。
	//
	// 取值放在 taskAdjustFunding 之后：多退少补会改写 PointsConsumed（退款按实付
	// 封顶原路退、补扣走积分优先），这里要的是调整**之后**的实付额。
	var logPoints int
	var logCredit int
	creditDelta := task.PrivateData.CreditConsumed - creditBefore
	creditReturnedToWallet := quotaDelta < 0 && -creditDelta < min(creditBefore, -quotaDelta+pointsDelta)
	if deferred {
		// 「上游返回用量计费」：提交时既没记 used_quota 也没记次数，这里一次记终值。
		// 使用日志里这一单因此只有一条、金额就是实收，与供应商账单同形。
		model.UpdateUserUsedQuotaAndRequestCount(task.UserId, actualQuota)
		model.UpdateChannelUsedQuota(task.ChannelId, actualQuota)
		if creditReturnedToWallet {
			// 净消费行无法同时表达留在授信的消费和退入钱包的现金。
			recordTaskPrecharge(task, preConsumedQuota, pointsBefore, creditBefore, usage)
			usage = taskSettledUsage{}
		}
	} else {
		// 差额结算只调整**额度**，不碰请求次数——那一次请求在提交时（LogTaskConsumption）
		// 已经计过数了。用 UpdateUserUsedQuotaAndRequestCount 会把同一次请求计成两次。
		//
		// 回冲同样必须做：提交时按**预扣额**记的 used_quota，实收更低不冲的话，
		// 用户/渠道的「已用额度」永远停在预扣值上。余额本身由 taskAdjustFunding 调过了，
		// 这里修的是统计口径。
		model.UpdateUserUsedQuotaOnly(task.UserId, quotaDelta)
		model.UpdateChannelUsedQuota(task.ChannelId, quotaDelta)
	}
	if deferred && !creditReturnedToWallet {
		logType = model.LogTypeConsume
		logQuota = actualQuota
		logPoints = task.PrivateData.PointsConsumed
		logCredit = task.PrivateData.CreditConsumed
	} else {
		// 本次差额里的积分部分，取资金调整前后的实付差。恒取正值：消费日志记
		// 「这次又扣了多少积分」，退款日志记「这次退回多少积分」，由对账侧按
		// 日志类型决定正负（getFundConsumeStats 把退款整条取负）。
		//
		// 不记的话混扣任务的部分退款会让积分被多算、现金被少算
		// （CashConsumed = TotalQuota - PointsConsumed），两侧同时报假不平。
		if quotaDelta > 0 {
			logType = model.LogTypeConsume
			logQuota = quotaDelta
			logPoints = max(pointsDelta, 0)
			logCredit = max(creditDelta, 0)
		} else {
			logType = model.LogTypeRefund
			logQuota = -quotaDelta
			logPoints = max(-pointsDelta, 0)
			logCredit = max(-creditDelta, 0)
		}
	}
	other := taskBillingOther(task)
	other["task_id"] = task.TaskID
	if task.PrivateData.UpstreamTaskID != "" {
		other["upstream_task_id"] = task.PrivateData.UpstreamTaskID
	}
	other["pre_consumed_quota"] = preConsumedQuota
	other["actual_quota"] = actualQuota
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:           task.UserId,
		LogType:          logType,
		Content:          reason,
		ChannelId:        task.ChannelId,
		ModelName:        taskModelName(task),
		Quota:            logQuota,
		TokenId:          task.PrivateData.TokenId,
		TokenName:        task.PrivateData.TokenName,
		Group:            task.Group,
		CompletionTokens: usage.CompletionTokens,
		PromptTokens:     usage.PromptTokens,
		PointsConsumed:   logPoints,
		CreditConsumed:   logCredit,
		Other:            other,
		Ip:               task.PrivateData.ClientIp,
		UserAgent:        task.PrivateData.ClientUserAgent,
	})

	// 调用方在结算前已把终态落盘，这里不写回的话 tasks.quota 永远停在预扣值，
	// private_data 里的积分/授信实付也是调整前的。钱与日志此时都已落定，写回失败
	// 只记日志、不回滚——回滚反而造成账实不符。
	if err := task.UpdateBillingFields(); err != nil {
		logger.LogError(ctx, fmt.Sprintf("差额结算写回任务失败 task %s: %s", task.TaskID, err.Error()))
	}
	return true
}

// RecalculateTaskQuotaByTokens 根据实际 token 消耗重新计费（异步差额结算）。
// 当任务成功且返回了 totalTokens 时，根据模型倍率和分组倍率重新计算实际扣费额度，
// 与预扣费的差额进行补扣或退还。支持钱包和订阅计费来源。
// 返回是否真的记了账。调用方据此决定要不要走延迟记账的兜底——静默 return 会让
// 「上游返回用量计费」的任务在使用日志里完全不存在，而预扣的钱已经扣了。
func RecalculateTaskQuotaByTokens(ctx context.Context, task *model.Task, totalTokens int, extraQuota int) bool {
	if totalTokens <= 0 {
		return false
	}

	modelName := taskModelName(task)

	// 获取模型价格和倍率
	modelRatio, hasRatioSetting, _ := ratio_setting.GetModelRatio(modelName)
	if bc := task.PrivateData.BillingContext; bc != nil && bc.PricingCurrency != "" {
		modelRatio, hasRatioSetting = bc.ModelRatio, true
	}
	// 只有配置了倍率(非固定价格)时才按 token 重新计费
	if !hasRatioSetting || modelRatio <= 0 {
		return false
	}

	finalGroupRatio, ok := taskGroupRatio(task)
	if !ok {
		return false
	}

	// 计算 OtherRatios 乘积（视频折扣、时长等）
	otherMultiplier := 1.0
	if bc := task.PrivateData.BillingContext; bc != nil {
		for _, r := range bc.OtherRatios {
			if r != 1.0 && r > 0 {
				otherMultiplier *= r
			}
		}
	}

	// 计算实际应扣费额度: totalTokens * modelRatio * groupRatio * otherMultiplier * scale
	// 倍率路径必须乘 QuotaPerMillionTokens（倍率是 ¥/百万 tokens），理由见 service/text_quota.go。
	actualQuota := int(math.Round(float64(totalTokens)*modelRatio*finalGroupRatio*otherMultiplier*common.QuotaPerMillionTokens)) + extraQuota

	reason := fmt.Sprintf("token重算：tokens=%d, modelRatio=%.2f, groupRatio=%.2f, otherMultiplier=%.4f", totalTokens, modelRatio, finalGroupRatio, otherMultiplier)
	if extraQuota > 0 {
		if searchReason := arkVideoWebSearchReasonForTask(task); searchReason != "" {
			reason += ", " + searchReason
		}
	}
	return recalculateTaskQuota(ctx, task, actualQuota, taskSettledUsage{CompletionTokens: totalTokens}, reason)
}

// recalculateImageTaskQuotaByUsage 用引擎实测的分量用量给「按量计费的异步图片任务」记账。
//
// 分量口径与同步链路（service.calculateTextQuotaSummary）逐项对齐：
//
//	(输入文本 + 输入图片×image_ratio + 输出×completion_ratio) × model_ratio × group_ratio
//
// 少了这一步，minimax-h3-image 这类按 token 计价的图片模型只能按提交时的 25 万 token
// 锚点收费：4K 一单 ¥1.5（实收应是 0.16），2K 更是贵 36 倍，且 1K/2K/4K 同价——
// 引擎报的 token 数（4096 / 16384）与画幅直接相关，锚点却与画幅无关。
//
// 只认异步图片任务（task.APIProtocol）：视频任务也冻结了 completion_ratio，但它们的
// 用量没有输入/图片分量之分，分别走 RecalculateTaskQuotaByTokens 与视频计费矩阵。
func recalculateImageTaskQuotaByUsage(ctx context.Context, task *model.Task, info *relaycommon.TaskInfo) bool {
	if info == nil || task.APIProtocol != model.TaskAPIProtocolImage {
		return false
	}
	bc := task.PrivateData.BillingContext
	if bc == nil || bc.PerCallBilling || bc.ModelRatio <= 0 {
		return false
	}
	if info.PromptTokens <= 0 && info.CompletionTokens <= 0 {
		return false
	}
	groupRatio, ok := taskGroupRatio(task)
	if !ok {
		return false
	}

	// 分量倍率即同步链路会用的那两个值，0 是合法配置（该项免费），不能当缺省补成 1——
	// 补了会把「运营把输出配成 0」的模型按原价收一遍。
	//
	// 存量任务（本次改动前提交）压根没冻结这两项，只能退回配置解析：它们的 0
	// 表示「没数据」，与「显式配 0」不是一回事。
	completionRatio, imageRatio := bc.CompletionRatio, bc.ImageRatio
	if !bc.DeferredUsage {
		modelName := taskModelName(task)
		completionRatio = ratio_setting.GetCompletionRatio(modelName)
		imageRatio, _ = ratio_setting.GetImageRatio(modelName)
	}
	imageTokens := info.ImageTokens
	if imageTokens > info.PromptTokens {
		imageTokens = info.PromptTokens
	}

	weightedTokens := float64(info.PromptTokens-imageTokens) +
		float64(imageTokens)*imageRatio +
		float64(info.CompletionTokens)*completionRatio

	otherMultiplier := 1.0
	for _, r := range bc.OtherRatios {
		if r != 1.0 && r > 0 {
			otherMultiplier *= r
		}
	}

	actualQuota := int(math.Round(weightedTokens * bc.ModelRatio * groupRatio * otherMultiplier * common.QuotaPerMillionTokens))
	// 日志的「计费过程」由前端的算式渲染（输入/输出单价 × tokens × 分组倍率），
	// 这里是消费记录的「内容」列，只交代用量，不重复铺一遍倍率——同一行里两套数字
	// 反而看不清哪个是钱。
	reason := fmt.Sprintf("图片实测用量：输入 %d tokens、输出 %d tokens", info.PromptTokens, info.CompletionTokens)
	if imageTokens > 0 {
		reason = fmt.Sprintf("图片实测用量：输入 %d tokens（其中图片 %d）、输出 %d tokens",
			info.PromptTokens, imageTokens, info.CompletionTokens)
	}

	// 查询端点要回真实 usage，而结算之后回执已不在，随任务存一份快照。
	task.PrivateData.BilledUsage = &model.TaskBilledUsage{
		PromptTokens:     info.PromptTokens,
		CompletionTokens: info.CompletionTokens,
		ImageTokens:      imageTokens,
	}
	return recalculateTaskQuota(ctx, task, actualQuota, taskSettledUsage{
		PromptTokens:     info.PromptTokens,
		CompletionTokens: info.CompletionTokens,
	}, reason)
}

type arkVideoWebSearchCharge struct {
	count      int
	price      float64
	groupRatio float64
	quota      int
	missing    bool
}

func isArkSeedanceTask(task *model.Task) bool {
	if task == nil {
		return false
	}
	platform := string(task.Platform)
	return platform == strconv.Itoa(constant.ChannelTypeVolcEngine) || platform == strconv.Itoa(constant.ChannelTypeDoubaoVideo)
}

func prepareArkVideoWebSearchCharge(ctx context.Context, task *model.Task, taskResult *relaycommon.TaskInfo) arkVideoWebSearchCharge {
	if taskResult == nil || !isArkSeedanceTask(task) {
		return arkVideoWebSearchCharge{}
	}
	count := taskResult.VideoToolUsage["web_search"]
	if count <= 0 {
		return arkVideoWebSearchCharge{}
	}
	task.PrivateData.ArkVideoWebSearchCount = count
	bc := task.PrivateData.BillingContext
	if bc == nil || bc.ArkVideoWebSearchPrice == nil {
		common.SysError("Ark video web_search price missing at task settlement: model=" + taskModelName(task) + ", key=ark_video_web_search")
		return arkVideoWebSearchCharge{count: count, missing: true}
	}
	price := *bc.ArkVideoWebSearchPrice
	quota := int(math.Round(float64(count) / 1000 * price * common.QuotaPerYuan * bc.GroupRatio))
	return arkVideoWebSearchCharge{count: count, price: price, groupRatio: bc.GroupRatio, quota: quota}
}

func arkVideoWebSearchReason(charge arkVideoWebSearchCharge) string {
	if charge.count <= 0 {
		return ""
	}
	if charge.missing {
		return fmt.Sprintf("视频联网搜索 %d 次（缺少冻结单价，按 0 结算）", charge.count)
	}
	unitPrice := charge.price / 1000
	amount := float64(charge.count) * unitPrice * charge.groupRatio
	unitText := common.FormatCNYForLog(unitPrice)
	amountText := common.FormatCNYForLog(amount)
	if charge.groupRatio != 1 {
		return fmt.Sprintf("视频联网搜索 %d 次 × ¥%s × 分组倍率 %g = ¥%s", charge.count, unitText, charge.groupRatio, amountText)
	}
	return fmt.Sprintf("视频联网搜索 %d 次 × ¥%s = ¥%s", charge.count, unitText, amountText)
}

func arkVideoWebSearchReasonForTask(task *model.Task) string {
	if task == nil {
		return ""
	}
	bc := task.PrivateData.BillingContext
	if bc == nil || bc.ArkVideoWebSearchPrice == nil {
		return ""
	}
	return arkVideoWebSearchReason(arkVideoWebSearchCharge{
		count:      task.PrivateData.ArkVideoWebSearchCount,
		price:      *bc.ArkVideoWebSearchPrice,
		groupRatio: bc.GroupRatio,
	})
}

// DeferredBillingFallback 「上游返回用量计费」的兜底：结算没走到任何记账分支时，
// 按预扣额补记一条消费。
//
// 这条兜底是必需的。延迟记账把「记账」推到了完成时，而 settleTaskBillingOnComplete
// 有多个静默 return 的分支（见 docs/video-billing-matrix-design.md §2.4 的守卫清单）。
// 任何一个分支走掉，这一单在使用日志里就完全不存在——但预扣的钱已经扣了。
// 用户看到余额少了、日志里查无此单，是最糟的一种失败。
//
// 非延迟记账的任务无事发生：它们在提交时已经记过账。
func DeferredBillingFallback(ctx context.Context, task *model.Task, reason string) {
	if !isDeferredTaskUsageBilling(task) {
		return
	}
	RecalculateTaskQuota(ctx, task, task.Quota, "延迟记账兜底："+reason)
}

// taskGroupRatio 解析任务的最终分组倍率。
//
// **优先用提交时冻结的值**，理由与 RecalculateTaskQuotaByVideoMatrix 里那段注释
// 完全相同（跨分组信息会丢、期间改配置会前后两个价、日志反算要自洽），而这三条
// 对模型级折扣只会更成立：促销规则的改动频率天然高于分组基础倍率。
//
// 改前这里是**结算时重新解析**，与视频矩阵那条路径用冻结值不一致——同一个任务
// 走 token 重算还是走矩阵，管理员在执行期间改了倍率就会得到两个价。这次一并修掉。
//
// 回退分支只服务没有 BillingContext 的老任务：那时无从得知提交时的倍率，
// 重新解析是唯一选择。此时传入 taskModelName(task) 让模型级折扣至少能生效，
// 但它算的是**当前**配置，与预扣可能对不上——这是老数据的固有损失，不是本次引入。
func taskGroupRatio(task *model.Task) (float64, bool) {
	if bc := task.PrivateData.BillingContext; bc != nil && bc.GroupRatio > 0 {
		return bc.GroupRatio, true
	}

	group := task.Group
	if group == "" {
		user, err := model.GetUserById(task.UserId, false)
		if err == nil {
			group = user.Group
		}
	}
	if group == "" {
		return 0, false
	}
	// 这里把使用分组同时当用户分组传，是沿袭改造前的既有行为（查不到就退回基础倍率），
	// 不借重构改语义。
	return ratio_setting.ResolveGroupRatio(group, group, taskModelName(task)).Final, true
}

// RecalculateTaskQuotaByVideoMatrix 按提交时冻结的视频计费矩阵单价做差额结算。
// 设计见 docs/video-billing-matrix-design.md。
//
//	quota = tokens ÷ 1e6 × 单价(¥/百万 tokens) × QuotaPerYuan × groupRatio
//
// 与 RecalculateTaskQuotaByTokens 的三点区别，都是刻意的：
//   - **不读 GetModelRatio**：模型可能配的是固定价格（hasRatioSetting=false），
//     那条路径会直接 return，导致 480p 与 1080p 收一样的钱。
//   - **不乘 OtherRatios**：矩阵单价已是终价，再乘一遍适配器的 video_input 折扣是二次计费。
//   - **不重读汇率**：矩阵单价已经在提交时折算成人民币。
//
// upstreamResolution 是上游回执里的**实际**出片档位，只在提交时没查到单价时用到。
func RecalculateTaskQuotaByVideoMatrix(ctx context.Context, task *model.Task, totalTokens int, upstreamResolution string, extraQuota int) bool {
	if totalTokens <= 0 {
		return false
	}
	bc := task.PrivateData.BillingContext
	if bc == nil || bc.VideoBilling == nil {
		return false
	}
	vb := bc.VideoBilling
	if vb.Mode != ratio_setting.VideoPriceModeToken {
		return false
	}
	if vb.UnitPrice <= 0 && !resolveUnitPriceFromUpstream(ctx, task, vb, upstreamResolution) {
		return false
	}

	// 用**提交时冻结**的分组倍率，不重新解析。三个理由：
	//  1. 重新解析会丢信息：提交时用的是 GetGroupGroupRatio(用户分组, 使用分组)，
	//     而这里只有 task.Group（= 使用分组），拿它当两个参数传会漏掉
	//     「用户分组 × 使用分组」的特殊倍率，跨分组用户的结算金额与预扣对不上。
	//  2. 结算发生在几百秒后，其间管理员改了倍率配置就会让同一单前后两个价。
	//  3. 日志里 other["group_ratio"] 写的就是这个冻结值，用它才能自洽——
	//     否则运营按日志上的倍率反算金额永远对不上。
	//
	// 不做「为 0 就回退重查」的兜底：VideoBilling 只由本次新增的冻结逻辑写入，
	// 那条路径上 GroupRatio 必然同时落库（controller/relay.go），所以 0 一定是
	// 「免费分组」这个合法值（见 ModelPriceHelperPerCall 的 groupRatio==0 免费分支），
	// 不是「没冻结过」。当成缺失去重查会把 GroupGroupRatio 里的 0 折算回 1.0，
	// 对一单提交时免费的任务按原价补扣。
	finalGroupRatio := bc.GroupRatio
	if finalGroupRatio < 0 {
		return false
	}

	tokenQuota := float64(totalTokens) / 1e6 * vb.UnitPrice * common.QuotaPerYuan * finalGroupRatio
	actualQuota := int(math.Round(tokenQuota)) + extraQuota

	reason := fmt.Sprintf("视频矩阵重算：tokens=%d, %s/%s, unitPrice=%g, groupRatio=%.2f",
		totalTokens, vb.Resolution, videoInputLabel(vb.HasVideoInput), vb.UnitPrice, finalGroupRatio)
	if vb.PreconsumeTokensEst > 0 {
		reason += fmt.Sprintf(", 预扣估算tokens=%d", vb.PreconsumeTokensEst)
	}
	if extraQuota > 0 {
		if searchReason := arkVideoWebSearchReasonForTask(task); searchReason != "" {
			reason += ", " + searchReason
		}
	}
	// 透传是否真的结算了：算出 0 且非延迟记账时 recalculateTaskQuota 会拒绝，
	// 无条件 return true 会让调用方误以为结算完了，跳过兜底。
	return recalculateTaskQuota(ctx, task, actualQuota, taskSettledUsage{CompletionTokens: totalTokens}, reason)
}

// resolveUnitPriceFromUpstream 用上游回执里的实际分辨率补查矩阵单价，命中则就地
// 回写冻结值并返回 true。
//
// 提交时查不到单价是**常态**而非异常：图生视频、参考生视频按设计不下发 size
// （画幅跟随输入图），而供应商的 resolution 本就是可选参数、ratio=adaptive 时画幅
// 跟随输入、draft 还会强制 480p。这些玩法在提交时根本不存在「期望档位」这个东西。
//
// 回写 vb 而不是只用局部变量：taskBillingOther 从 BillingContext 取分辨率与单价写进
// 日志，不回写的话日志里会是一个空分辨率 + 0 单价，前端算式拼不出来、对账也追不到
// 是哪一格。资金动作用的也是同一份值，两者因此自洽。
func resolveUnitPriceFromUpstream(ctx context.Context, task *model.Task, vb *model.TaskVideoBilling, upstreamResolution string) bool {
	entry := vb.TokenPrices
	if entry == nil {
		legacyEntry, ok := ratio_setting.GetVideoPricing(taskModelName(task))
		if !ok {
			return false
		}
		entry = &legacyEntry
	}
	// 回执没带分辨率时按配置的 "*" 兜底行取价。图生视频 / 参考生视频的画幅由输入图
	// 决定，供应商本来就不回这个字段；不兜的话这一单会退到预扣锚点——一个与矩阵单价
	// 毫无关系的数，正是「矩阵配了却没生效」最隐蔽的一种。没配 "*" 行的矩阵照旧
	// 未命中、照旧喊 WARN，行为不变。
	lookup := strings.TrimSpace(upstreamResolution)
	if lookup == "" {
		lookup = ratio_setting.VideoPriceRowFallback
	}
	price, hit := entry.LookupToken(lookup, vb.HasVideoInput)
	if !hit {
		// 最常见的成因是矩阵里 with_video 那一列没配：lookupCell 对 0 一律当「未配置」，
		// 于是同一个模型不传参考视频时正常结算、一传就掉队。喊出来，别静默按预扣收费。
		logger.LogWarn(ctx, fmt.Sprintf(
			"任务 %s 按上游回执分辨率 %s/%s 仍查不到矩阵单价，请检查该模型这一格是否配价。",
			task.TaskID, lookup, videoInputLabel(vb.HasVideoInput)))
		return false
	}
	vb.Resolution = lookup
	vb.UnitPrice = price
	return true
}

func videoInputLabel(hasVideo bool) string {
	if hasVideo {
		return ratio_setting.VideoPriceKeyWithVideo
	}
	return ratio_setting.VideoPriceKeyWithoutVideo
}

// taskAdjustEntitlementFunding 权益任务的轮询期资金调整。
//
// 用持久化的折扣系数重算，公式与同步路径 EntitlementFunding.pointsNeeded 完全一致。
//
// 曾经试过「按 totalSpent/billed 的比例缩放」以求省掉一个持久化字段，那是错的：
// totalSpent = ceil(billed × discount)，billed 小的时候这一次 ceil 会把比值整个抬高
// （billed=1、discount=0.5 时反推出 1.0 而非 0.5），再乘上 delta 就是成倍的多扣多退。
// 比例只在 billed × discount 远大于 1 时才近似成立，而那个前提既没有边界检查、
// 也没法在配置层保证。
//
// 调用时 task.Quota 仍是调整前的已计费额（重算在资金调整成功后才改写它）。
func taskAdjustEntitlementFunding(task *model.Task, delta int) error {
	pd := &task.PrivateData
	billed := task.Quota
	if billed <= 0 || len(pd.EntitlementSpent) == 0 {
		// 没有拆分可依据（不消耗算力点的权益，或计费额为 0）：次数该退还的仍要退，
		// 但不能凭空去动钱包。
		if delta < 0 && -delta >= billed {
			return model.RefundEntitlementCount(pd.EntitlementCounterId)
		}
		return nil
	}

	totalSpent := int64(0)
	for _, sp := range pd.EntitlementSpent {
		totalSpent += sp.Amount
	}

	discount := pd.EntitlementDiscount
	if discount <= 0 {
		discount = 1
	}

	if delta > 0 {
		need := entitlementPointsFor(delta, discount)
		if need <= 0 {
			return nil
		}
		// 服务已交付，不能失败；能扣多少扣多少。与同步路径 EntitlementFunding.Settle 同语义。
		spent, err := model.ConsumeComputePointsUpTo(task.UserId, need)
		if err != nil {
			return err
		}
		pd.EntitlementSpent = append(pd.EntitlementSpent, spent...)
		if got := sumSpent(spent); got < need {
			common.SysLog(fmt.Sprintf(
				"entitlement task settle shortfall: task=%s need=%d got=%d (算力点不足，差额由平台承担)",
				task.TaskID, need, got))
		}
		return nil
	}

	refund := -delta
	full := refund >= billed
	// 全额退款直接用实扣总额，不重算——重算会因为 ceil 而与实扣差出一个单位，
	// 把批次退成负数或者少退给用户。
	amount := totalSpent
	if !full {
		amount = entitlementPointsFor(refund, discount)
		if amount > totalSpent {
			amount = totalSpent
		}
	}
	if amount > 0 {
		// 逆序退：最后扣的那笔最可能来自后备批次，先还它，让快过期的批次保持已消耗，
		// 与「先烧快过期的」是同一条原则的另一面。
		remaining := amount
		refunds := make([]model.ComputePointSpend, 0, len(pd.EntitlementSpent))
		for i := len(pd.EntitlementSpent) - 1; i >= 0 && remaining > 0; i-- {
			part := pd.EntitlementSpent[i].Amount
			if part > remaining {
				part = remaining
			}
			if part <= 0 {
				continue
			}
			refunds = append(refunds, model.ComputePointSpend{
				LotId: pd.EntitlementSpent[i].LotId, Amount: part,
			})
			pd.EntitlementSpent[i].Amount -= part
			remaining -= part
		}
		if err := model.RefundComputePoints(refunds); err != nil {
			return err
		}
	}
	if full {
		// 任务整体失败：这次调用不该计入次数配额
		return model.RefundEntitlementCount(pd.EntitlementCounterId)
	}
	return nil
}

// entitlementPointsFor 把 quota 量按折扣换算成算力点，与同步路径
// EntitlementFunding.pointsNeeded 同一个公式——两处算不一样就会让同一笔用量
// 在同步与异步路径下扣出不同的点数。
func entitlementPointsFor(quota int, discount float64) int64 {
	if quota <= 0 {
		return 0
	}
	if discount <= 0 {
		discount = 1
	}
	return int64(math.Ceil(float64(quota) * discount))
}
