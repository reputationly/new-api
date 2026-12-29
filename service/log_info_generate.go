package service

import (
	"encoding/base64"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func appendPricingCurrency(other map[string]interface{}, data types.PriceData) {
	if data.PricingCurrency != "" {
		other["pricing_currency"] = data.PricingCurrency
	}
	if data.ModelSourceRate > 0 {
		other["model_source_rate"] = data.ModelSourceRate
	}
	if data.ToolSourceRate > 0 {
		other["tool_source_rate"] = data.ToolSourceRate
	}
}

func appendRequestPath(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if other == nil {
		return
	}
	if ctx != nil && ctx.Request != nil && ctx.Request.URL != nil {
		if path := ctx.Request.URL.Path; path != "" {
			other["request_path"] = path
			return
		}
	}
	if relayInfo != nil && relayInfo.RequestURLPath != "" {
		path := relayInfo.RequestURLPath
		if idx := strings.Index(path, "?"); idx != -1 {
			path = path[:idx]
		}
		other["request_path"] = path
	}
}

// appendGroupModelRule 把分组内模型级折扣的解析痕迹写进日志。
//
// other["group_ratio"] 恒为**最终值**，不受此函数影响——运营按日志上那个数反算
// 金额必须永远自洽，这条不能破。这里补的是「最终值是怎么算出来的」：
// group_base_ratio 是套模型规则之前的基准，group_model_rule 是命中的那条规则。
// 未命中模型规则时两个字段都不写，存量日志的形状不变。
func appendGroupModelRule(other map[string]interface{}, info types.GroupRatioInfo) {
	if other == nil {
		return
	}
	if info.ModelRuleMatch != "" {
		other["group_base_ratio"] = info.BaseRatio
		other["group_model_rule"] = info.ModelRuleLog()
	}
	// Layer 3 用户档折扣独立判断：它与 Layer 2 是两个正交维度，只配了用户档折扣
	// 的请求同样要能反算（原设计文档 §4，已丢失；解析链见 docs/group-concepts.md §2）。
	if info.UserRuleMatch != "" {
		other["user_group_model_rule"] = info.UserRuleLog()
	}
}

// appendTimeRule 把时段折扣（Layer 4）写进日志。
//
// 单独成函数而不是并进 appendGroupModelRule：任务路径（service/task_billing.go）
// 从来不写 Layer 2/3 的痕迹，把它们顺带补上是另一回事；而时段折扣必须覆盖任务，
// 视频正是空闲时段折扣的主场景。
//
// 与上面那些「只落库供对账」的字段不同，这一条会渲染到使用日志详情：用户要能
// 自己验证夜里下单确实便宜了，看不见的优惠等于没有优惠。
// other["group_ratio"] 仍是含时段系数的最终值，反算自洽不受影响。
func appendTimeRule(other map[string]interface{}, info types.GroupRatioInfo) {
	if other == nil || info.TimeWindow == "" {
		return
	}
	other["time_rule"] = info.TimeRuleLog()
	// 分量系数表随日志下发：前端要把「基础价 × 0.25」改写成
	// 「该时段目录价 × 常规倍率」才讲得通——group_ratio 本身已含 input
	// 系数，只发 time_rule 字符串的话前端拿不到 output/cache 各自的系数。
	other["time_factors"] = info.TimeFactors
}

func GenerateTextOtherInfo(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, modelRatio, groupRatio, completionRatio float64,
	cacheTokens int, cacheRatio float64, modelPrice float64, userGroupRatio float64) map[string]interface{} {
	other := make(map[string]interface{})
	// 定价字段是人民币口径；历史日志没有这个标记，前端按美元口径换算。
	other["price_unit"] = common.PriceUnitCNY
	appendPricingCurrency(other, relayInfo.PriceData)
	other["model_ratio"] = modelRatio
	other["group_ratio"] = groupRatio
	other["completion_ratio"] = completionRatio
	other["cache_tokens"] = cacheTokens
	other["cache_ratio"] = cacheRatio
	other["model_price"] = modelPrice
	other["user_group_ratio"] = userGroupRatio
	appendGroupModelRule(other, relayInfo.PriceData.GroupRatioInfo)
	appendTimeRule(other, relayInfo.PriceData.GroupRatioInfo)
	other["frt"] = float64(relayInfo.FirstResponseTime.UnixMilli() - relayInfo.StartTime.UnixMilli())
	if relayInfo.ReasoningEffort != "" {
		other["reasoning_effort"] = relayInfo.ReasoningEffort
	}
	if relayInfo.IsModelMapped {
		other["is_model_mapped"] = true
		other["upstream_model_name"] = relayInfo.UpstreamModelName
	}

	isSystemPromptOverwritten := common.GetContextKeyBool(ctx, constant.ContextKeySystemPromptOverride)
	if isSystemPromptOverwritten {
		other["is_system_prompt_overwritten"] = true
	}

	adminInfo := make(map[string]interface{})
	adminInfo["use_channel"] = ctx.GetStringSlice("use_channel")
	isMultiKey := common.GetContextKeyBool(ctx, constant.ContextKeyChannelIsMultiKey)
	if isMultiKey {
		adminInfo["is_multi_key"] = true
		adminInfo["multi_key_index"] = common.GetContextKeyInt(ctx, constant.ContextKeyChannelMultiKeyIndex)
	}

	isLocalCountTokens := common.GetContextKeyBool(ctx, constant.ContextKeyLocalCountTokens)
	if isLocalCountTokens {
		adminInfo["local_count_tokens"] = isLocalCountTokens
	}

	// 客户端用的是内部名（模型别名的右侧）时记一笔，**只进管理员可见的 admin_info**。
	// 用途就是运营在过渡期统计"还有多少调用在用老名"，据此决定何时关掉
	// "内部名仍可调用"的兼容开关。用户视角的日志会被 formatUserLogs 剥掉整块
	// admin_info，所以这里不需要额外考虑泄露。
	if aliasSource := common.GetContextKeyString(ctx, constant.ContextKeyAliasSourceModel); aliasSource != "" {
		adminInfo["alias_source_model"] = aliasSource
	}
	if requestParams := AdminRequestParams(ctx, relayInfo); len(requestParams) > 0 {
		adminInfo["request_params"] = requestParams
	}

	AppendChannelAffinityAdminInfo(ctx, adminInfo)

	other["admin_info"] = adminInfo
	appendRequestPath(ctx, relayInfo, other)
	appendRequestConversionChain(relayInfo, other)
	appendFinalRequestFormat(relayInfo, other)
	appendBillingInfo(relayInfo, other)
	appendParamOverrideInfo(relayInfo, other)
	appendStreamStatus(relayInfo, other)
	return other
}

func appendParamOverrideInfo(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil || len(relayInfo.ParamOverrideAudit) == 0 {
		return
	}
	other["po"] = relayInfo.ParamOverrideAudit
}

func appendStreamStatus(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil || !relayInfo.IsStream || relayInfo.StreamStatus == nil {
		return
	}
	ss := relayInfo.StreamStatus
	status := "ok"
	if !ss.IsNormalEnd() || ss.HasErrors() {
		status = "error"
	}
	streamInfo := map[string]interface{}{
		"status":     status,
		"end_reason": string(ss.EndReason),
	}
	if ss.EndError != nil {
		streamInfo["end_error"] = ss.EndError.Error()
	}
	if ss.ErrorCount > 0 {
		streamInfo["error_count"] = ss.ErrorCount
		messages := make([]string, 0, len(ss.Errors))
		for _, e := range ss.Errors {
			messages = append(messages, e.Message)
		}
		streamInfo["errors"] = messages
	}
	other["stream_status"] = streamInfo
}

func appendBillingInfo(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil {
		return
	}
	// billing_source: "wallet" or "subscription"
	if relayInfo.BillingSource != "" {
		other["billing_source"] = relayInfo.BillingSource
	}
	if relayInfo.UserSetting.BillingPreference != "" {
		other["billing_preference"] = relayInfo.UserSetting.BillingPreference
	}
	if relayInfo.BillingSource == "subscription" {
		if relayInfo.SubscriptionId != 0 {
			other["subscription_id"] = relayInfo.SubscriptionId
		}
		if relayInfo.SubscriptionPreConsumed > 0 {
			other["subscription_pre_consumed"] = relayInfo.SubscriptionPreConsumed
		}
		// post_delta: settlement delta applied after actual usage is known (can be negative for refund)
		if relayInfo.SubscriptionPostDelta != 0 {
			other["subscription_post_delta"] = relayInfo.SubscriptionPostDelta
		}
		if relayInfo.SubscriptionPlanId != 0 {
			other["subscription_plan_id"] = relayInfo.SubscriptionPlanId
		}
		if relayInfo.SubscriptionPlanTitle != "" {
			other["subscription_plan_title"] = relayInfo.SubscriptionPlanTitle
		}
		// Compute "this request" subscription consumed + remaining
		consumed := relayInfo.SubscriptionPreConsumed + relayInfo.SubscriptionPostDelta
		usedFinal := relayInfo.SubscriptionAmountUsedAfterPreConsume + relayInfo.SubscriptionPostDelta
		if consumed < 0 {
			consumed = 0
		}
		if usedFinal < 0 {
			usedFinal = 0
		}
		if relayInfo.SubscriptionAmountTotal > 0 {
			remain := relayInfo.SubscriptionAmountTotal - usedFinal
			if remain < 0 {
				remain = 0
			}
			other["subscription_total"] = relayInfo.SubscriptionAmountTotal
			other["subscription_used"] = usedFinal
			other["subscription_remain"] = remain
		}
		if consumed > 0 {
			other["subscription_consumed"] = consumed
		}
		// Wallet quota is not deducted when billed from subscription.
		other["wallet_quota_deducted"] = 0
	}
	appendEntitlementInfo(relayInfo, other)
}

// appendEntitlementInfo 写套餐权益的归因与降级记录（设计文档 §8.4）。
// 同步请求走 appendBillingInfo，异步任务的提交日志自建 other，两处共用这一份。
//
// 点数按当时的换算率落展示值（compute_points），同时存 quota 作为权威值
// （compute_points_quota）：换算率可调，展示时现算会让历史日志的数字整体变化、
// 对账崩掉——这一点与积分不同，积分面值上线后从未调整过。
func appendEntitlementInfo(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil {
		return
	}
	if relayInfo.BillingSource == BillingSourceEntitlement {
		other["entitlement_id"] = relayInfo.EntitlementId
		other["entitlement_plan_id"] = relayInfo.EntitlementPlanId
		if relayInfo.EntitlementPlanTitle != "" {
			other["entitlement_plan_title"] = relayInfo.EntitlementPlanTitle
		}
		if relayInfo.SubscriptionId != 0 {
			other["subscription_id"] = relayInfo.SubscriptionId
		}
		// 消费侧向上取整：不足 1 点按 1 点计，与批次里真正扣掉的量同方向
		other["compute_points"] = common.QuotaToComputePointsCeil(int(relayInfo.EntitlementPointsSpent))
		other["compute_points_quota"] = relayInfo.EntitlementPointsSpent
		if relayInfo.EntitlementLimitCount > 0 {
			other["entitlement_limit_count"] = relayInfo.EntitlementLimitCount
			other["entitlement_used_count"] = relayInfo.EntitlementUsedCount
		}
		return
	}
	// 「超额」= 套餐覆盖不了、并且真的花了钱。降级后落到老式订阅额度的那笔用户一分没花，
	// 就是一条普通的订阅抵扣，标超额会让它出现在「超额」筛选里、详情写「按余额计费」。
	// 白名单而非黑名单：再加资金来源时，漏改这里的默认结果是「不标」而不是「标错」。
	if relayInfo.EntitlementFallback == nil {
		return
	}
	switch relayInfo.BillingSource {
	case BillingSourceWallet, BillingSourceHybrid:
		other["entitlement_fallback"] = relayInfo.EntitlementFallback
	}
}

func appendRequestConversionChain(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil {
		return
	}
	if len(relayInfo.RequestConversionChain) == 0 {
		return
	}
	chain := make([]string, 0, len(relayInfo.RequestConversionChain))
	for _, f := range relayInfo.RequestConversionChain {
		switch f {
		case types.RelayFormatOpenAI:
			chain = append(chain, "OpenAI Compatible")
		case types.RelayFormatClaude:
			chain = append(chain, "Claude Messages")
		case types.RelayFormatGemini:
			chain = append(chain, "Google Gemini")
		case types.RelayFormatOpenAIResponses:
			chain = append(chain, "OpenAI Responses")
		default:
			chain = append(chain, string(f))
		}
	}
	if len(chain) == 0 {
		return
	}
	other["request_conversion"] = chain
}

func appendFinalRequestFormat(relayInfo *relaycommon.RelayInfo, other map[string]interface{}) {
	if relayInfo == nil || other == nil {
		return
	}
	if relayInfo.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		// claude indicates the final upstream request format is Claude Messages.
		// Frontend log rendering uses this to keep the original Claude input display.
		other["claude"] = true
	}
}

func GenerateWssOtherInfo(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.RealtimeUsage, modelRatio, groupRatio, completionRatio, audioRatio, audioCompletionRatio, modelPrice, userGroupRatio float64) map[string]interface{} {
	if p := relayInfo.PriceData; p.PricingCurrency == "USD" {
		completionRatio, audioRatio, audioCompletionRatio = p.CompletionRatio, p.AudioRatio, p.AudioCompletionRatio
	}
	info := GenerateTextOtherInfo(ctx, relayInfo, modelRatio, groupRatio, completionRatio, 0, 0.0, modelPrice, userGroupRatio)
	info["ws"] = true
	info["audio_input"] = usage.InputTokenDetails.AudioTokens
	info["audio_output"] = usage.OutputTokenDetails.AudioTokens
	info["text_input"] = usage.InputTokenDetails.TextTokens
	info["text_output"] = usage.OutputTokenDetails.TextTokens
	info["audio_ratio"] = audioRatio
	info["audio_completion_ratio"] = audioCompletionRatio
	return info
}

func GenerateAudioOtherInfo(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, modelRatio, groupRatio, completionRatio, audioRatio, audioCompletionRatio, modelPrice, userGroupRatio float64) map[string]interface{} {
	if p := relayInfo.PriceData; p.PricingCurrency == "USD" {
		completionRatio, audioRatio, audioCompletionRatio = p.CompletionRatio, p.AudioRatio, p.AudioCompletionRatio
	}
	info := GenerateTextOtherInfo(ctx, relayInfo, modelRatio, groupRatio, completionRatio, 0, 0.0, modelPrice, userGroupRatio)
	info["audio"] = true
	info["audio_input"] = usage.PromptTokensDetails.AudioTokens
	info["audio_output"] = usage.CompletionTokenDetails.AudioTokens
	info["text_input"] = usage.PromptTokensDetails.TextTokens
	info["text_output"] = usage.CompletionTokenDetails.TextTokens
	info["audio_ratio"] = audioRatio
	info["audio_completion_ratio"] = audioCompletionRatio
	return info
}

func GenerateClaudeOtherInfo(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, modelRatio, groupRatio, completionRatio float64,
	cacheTokens int, cacheRatio float64,
	cacheCreationTokens int, cacheCreationRatio float64,
	cacheCreationTokens5m int, cacheCreationRatio5m float64,
	cacheCreationTokens1h int, cacheCreationRatio1h float64,
	modelPrice float64, userGroupRatio float64) map[string]interface{} {
	info := GenerateTextOtherInfo(ctx, relayInfo, modelRatio, groupRatio, completionRatio, cacheTokens, cacheRatio, modelPrice, userGroupRatio)
	info["claude"] = true
	info["cache_creation_tokens"] = cacheCreationTokens
	info["cache_creation_ratio"] = cacheCreationRatio
	if cacheCreationTokens5m != 0 {
		info["cache_creation_tokens_5m"] = cacheCreationTokens5m
		info["cache_creation_ratio_5m"] = cacheCreationRatio5m
	}
	if cacheCreationTokens1h != 0 {
		info["cache_creation_tokens_1h"] = cacheCreationTokens1h
		info["cache_creation_ratio_1h"] = cacheCreationRatio1h
	}
	return info
}

func GenerateMjOtherInfo(relayInfo *relaycommon.RelayInfo, priceData types.PriceData) map[string]interface{} {
	other := make(map[string]interface{})
	other["price_unit"] = common.PriceUnitCNY
	appendPricingCurrency(other, priceData)
	other["model_price"] = priceData.ModelPrice
	other["group_ratio"] = priceData.GroupRatioInfo.GroupRatio
	if priceData.GroupRatioInfo.HasSpecialRatio {
		other["user_group_ratio"] = priceData.GroupRatioInfo.GroupSpecialRatio
	}
	appendGroupModelRule(other, priceData.GroupRatioInfo)
	appendTimeRule(other, priceData.GroupRatioInfo)
	other["count_billing"] = true
	appendRequestPath(nil, relayInfo, other)
	return other
}

// InjectTieredBillingInfo overlays tiered billing fields onto an existing
// module-specific other map. Call this after GenerateTextOtherInfo /
// GenerateClaudeOtherInfo / etc. when the request used tiered_expr billing.
func InjectTieredBillingInfo(other map[string]interface{}, relayInfo *relaycommon.RelayInfo, result *billingexpr.TieredResult) {
	if relayInfo == nil || other == nil {
		return
	}
	snap := relayInfo.TieredBillingSnapshot
	if snap == nil {
		return
	}
	other["billing_mode"] = "tiered_expr"
	other["expr_b64"] = base64.StdEncoding.EncodeToString([]byte(snap.ExprString))
	// 表达式引用 fx 时，日志必须记下当时的汇率：否则同一条表达式在不同日期
	// 会算出不同价格，历史扣费无法复现（对账与客诉都要靠它）。
	if snap.ExprFX > 0 {
		other["expr_fx"] = snap.ExprFX
	}
	usesServiceTier := billingexpr.UsedVars(snap.ExprString)["st"]
	if st := relayInfo.ServiceTier; usesServiceTier && st != "" {
		other["service_tier"] = st
	}
	if relayInfo.ArkCacheStorageTokenHours > 0 {
		other["cache_storage_token_hours"] = relayInfo.ArkCacheStorageTokenHours
	}
	if result != nil {
		other["matched_tier"] = result.MatchedTier
		if relayInfo.PriceData.PricingCurrency == "USD" {
			other["expr_group_ratio"] = snap.GroupRatio
		}
	}
}
