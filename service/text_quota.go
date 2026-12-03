package service

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

var lastOpenRouterMissingFXWarning atomic.Int64

type textQuotaSummary struct {
	PromptTokens             int
	CompletionTokens         int
	TotalTokens              int
	CacheTokens              int
	CacheCreationTokens      int
	CacheCreationTokens5m    int
	CacheCreationTokens1h    int
	ImageTokens              int
	AudioTokens              int
	ModelName                string
	TokenName                string
	UseTimeSeconds           int64
	CompletionRatio          float64
	CacheRatio               float64
	ImageRatio               float64
	ModelRatio               float64
	GroupRatio               float64
	ModelPrice               float64
	CacheCreationRatio       float64
	CacheCreationRatio5m     float64
	CacheCreationRatio1h     float64
	Quota                    int
	IsClaudeUsageSemantic    bool
	UsageSemantic            string
	WebSearchPrice           float64
	WebSearchCallCount       int
	ClaudeWebSearchPrice     float64
	ClaudeWebSearchCallCount int
	FileSearchPrice          float64
	FileSearchCallCount      int
	AudioInputPrice          float64
	ImageGenerationCallPrice float64
	ImageGenerationTool      string
	ToolCallSurchargeQuota   decimal.Decimal
	ArkToolUsage             map[string]int
	ArkToolPrices            map[string]float64
	ArkDoubaoAppTokenWaived  bool
}

func cacheWriteTokensTotal(summary textQuotaSummary) int {
	if summary.CacheCreationTokens5m > 0 || summary.CacheCreationTokens1h > 0 {
		splitCacheWriteTokens := summary.CacheCreationTokens5m + summary.CacheCreationTokens1h
		if summary.CacheCreationTokens > splitCacheWriteTokens {
			return summary.CacheCreationTokens
		}
		return splitCacheWriteTokens
	}
	return summary.CacheCreationTokens
}

func isLegacyClaudeDerivedOpenAIUsage(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) bool {
	if relayInfo == nil || usage == nil {
		return false
	}
	if relayInfo.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		return false
	}
	if usage.UsageSource != "" || usage.UsageSemantic != "" {
		return false
	}
	return usage.ClaudeCacheCreation5mTokens > 0 || usage.ClaudeCacheCreation1hTokens > 0
}

func calculateTextToolCallSurcharge(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, summary *textQuotaSummary) decimal.Decimal {
	dGroupRatio := decimal.NewFromFloat(summary.GroupRatio)
	// 工具价是「¥/千次」/「¥/次」，人民币金额 × QuotaPerYuan 就是 quota。
	dQuotaPerYuan := decimal.NewFromInt(common.QuotaPerYuan)

	var surcharge decimal.Decimal
	toolPrice := func(tool, legacyModel string) float64 {
		if relayInfo.PriceData.ToolPrices != nil {
			return relayInfo.PriceData.ToolPrices[tool]
		}
		return operation_setting.GetToolPriceForModel(tool, legacyModel)
	}

	if relayInfo.ResponsesUsageInfo != nil {
		if webSearchTool, exists := relayInfo.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolWebSearchPreview]; exists && webSearchTool.CallCount > 0 {
			summary.WebSearchCallCount = webSearchTool.CallCount
			summary.WebSearchPrice = toolPrice("web_search_preview", summary.ModelName)
			surcharge = surcharge.Add(decimal.NewFromFloat(summary.WebSearchPrice).
				Mul(decimal.NewFromInt(int64(webSearchTool.CallCount))).
				Div(decimal.NewFromInt(1000)).
				Mul(dGroupRatio).
				Mul(dQuotaPerYuan))
		}
	} else if strings.HasSuffix(summary.ModelName, "search-preview") {
		summary.WebSearchCallCount = 1
		summary.WebSearchPrice = toolPrice("web_search_preview", summary.ModelName)
		surcharge = surcharge.Add(decimal.NewFromFloat(summary.WebSearchPrice).
			Div(decimal.NewFromInt(1000)).
			Mul(dGroupRatio).
			Mul(dQuotaPerYuan))
	}

	summary.ClaudeWebSearchCallCount = ctx.GetInt("claude_web_search_requests")
	if summary.ClaudeWebSearchCallCount > 0 {
		summary.ClaudeWebSearchPrice = toolPrice("web_search", "")
		surcharge = surcharge.Add(decimal.NewFromFloat(summary.ClaudeWebSearchPrice).
			Div(decimal.NewFromInt(1000)).
			Mul(dGroupRatio).
			Mul(dQuotaPerYuan).
			Mul(decimal.NewFromInt(int64(summary.ClaudeWebSearchCallCount))))
	}

	if relayInfo.ResponsesUsageInfo != nil {
		if fileSearchTool, exists := relayInfo.ResponsesUsageInfo.BuiltInTools[dto.BuildInToolFileSearch]; exists && fileSearchTool.CallCount > 0 {
			summary.FileSearchCallCount = fileSearchTool.CallCount
			summary.FileSearchPrice = toolPrice("file_search", "")
			surcharge = surcharge.Add(decimal.NewFromFloat(summary.FileSearchPrice).
				Mul(decimal.NewFromInt(int64(fileSearchTool.CallCount))).
				Div(decimal.NewFromInt(1000)).
				Mul(dGroupRatio).
				Mul(dQuotaPerYuan))
		}
	}

	if ctx.GetBool("image_generation_call") {
		name := operation_setting.ImageGenerationToolName(ctx.GetString("image_generation_call_quality"), ctx.GetString("image_generation_call_size"))
		summary.ImageGenerationTool = name
		summary.ImageGenerationCallPrice = toolPrice(name, summary.ModelName)
		surcharge = surcharge.Add(decimal.NewFromFloat(summary.ImageGenerationCallPrice).
			Mul(dGroupRatio).
			Mul(dQuotaPerYuan))
	}

	return surcharge
}

func appendTextToolLogPrice(other map[string]interface{}, prices types.PriceData, field, tool string, amount float64) {
	other[field] = amount
	if !prices.USDToolPrices[tool] {
		return
	}
	fields, _ := other["usd_tool_price_fields"].([]string)
	other["usd_tool_price_fields"] = append(fields, field)
}

func composeTieredTextQuota(relayInfo *relaycommon.RelayInfo, summary textQuotaSummary, tieredQuota int, tieredResult *billingexpr.TieredResult) int {
	if summary.ArkDoubaoAppTokenWaived {
		return int(summary.ToolCallSurchargeQuota.Round(0).IntPart())
	}
	if summary.ToolCallSurchargeQuota.IsZero() {
		return tieredQuota
	}

	if tieredResult != nil {
		if snap := relayInfo.TieredBillingSnapshot; snap != nil {
			return int(decimal.NewFromFloat(tieredResult.ActualQuotaBeforeGroup).
				Mul(decimal.NewFromFloat(snap.GroupRatio)).
				Add(summary.ToolCallSurchargeQuota).
				Round(0).
				IntPart())
		}
	}

	return tieredQuota + int(summary.ToolCallSurchargeQuota.Round(0).IntPart())
}

func arkDoubaoAppRequested(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) bool {
	if relayInfo == nil || relayInfo.ChannelMeta == nil || relayInfo.ChannelType != constant.ChannelTypeVolcEngine {
		return false
	}
	if usage != nil && usage.ToolUsage["doubao_app"] > 0 {
		return true
	}
	if relayInfo.ResponsesUsageInfo != nil {
		if tool, ok := relayInfo.ResponsesUsageInfo.BuiltInTools["doubao_app"]; ok && tool != nil {
			return true
		}
	}
	return false
}

func arkWebSearchSubSource(relayInfo *relaycommon.RelayInfo) string {
	if relayInfo == nil {
		return "search_engine"
	}
	if _, ok := relayInfo.Request.(*dto.GeneralOpenAIRequest); ok {
		return "doubao"
	}
	req, ok := relayInfo.Request.(*dto.OpenAIResponsesRequest)
	if !ok {
		return "search_engine"
	}
	for _, tool := range req.GetToolsMap() {
		if common.Interface2String(tool["type"]) != "web_search" {
			continue
		}
		sources, _ := tool["sources"].([]any)
		if len(sources) == 1 && common.Interface2String(sources[0]) == "doubao" {
			return "doubao"
		}
		return "search_engine"
	}
	return "search_engine"
}

func calculateArkToolSurcharge(relayInfo *relaycommon.RelayInfo, usage *dto.Usage, groupRatio float64) (decimal.Decimal, map[string]int, map[string]float64, bool) {
	usageOut := map[string]int{}
	priceOut := map[string]float64{}
	if relayInfo == nil || usage == nil || relayInfo.ChannelMeta == nil || relayInfo.ChannelType != constant.ChannelTypeVolcEngine {
		return decimal.Zero, usageOut, priceOut, false
	}
	waived := arkDoubaoAppRequested(relayInfo, usage)
	toolPrice := func(key string) (float64, bool) {
		if relayInfo.PriceData.ToolPrices != nil {
			if v, ok := relayInfo.PriceData.ToolPrices[key]; ok {
				return v, true
			}
		}
		rate, hasRate := billing_setting.GetModelSourceRate()
		amount, _, found, err := operation_setting.ResolveToolPriceCNYLookup(key, relayInfo.OriginModelName, rate, hasRate)
		if err != nil || !found {
			return 0, false
		}
		return amount, true
	}
	add := decimal.Zero
	dGroup := decimal.NewFromFloat(groupRatio)
	dQY := decimal.NewFromInt(common.QuotaPerYuan)
	charge := func(key string, n int) {
		if n <= 0 {
			return
		}
		price, found := toolPrice(key)
		if !found {
			common.SysError("Ark tool price missing: model=" + relayInfo.OriginModelName + ", key=" + key)
			price = 0
		}
		usageOut[key] += n
		priceOut[key] = price
		add = add.Add(decimal.NewFromFloat(price).Mul(decimal.NewFromInt(int64(n))).Div(decimal.NewFromInt(1000)).Mul(dGroup).Mul(dQY))
	}
	chargeWithFallback := func(tool, sub string, n int) {
		key := "ark_" + tool + "." + sub
		if _, found := toolPrice(key); found {
			charge(key, n)
			return
		}
		charge("ark_"+tool, n)
	}
	for tool, count := range usage.ToolUsage {
		if count <= 0 {
			continue
		}
		if details := usage.ToolUsageDetails[tool]; len(details) > 0 {
			for sub, n := range details {
				chargeWithFallback(tool, sub, n)
			}
			continue
		}
		if tool == "web_search" {
			chargeWithFallback(tool, arkWebSearchSubSource(relayInfo), count)
		} else {
			charge("ark_"+tool, count)
		}
	}
	return add, usageOut, priceOut, waived
}

func calculateTextQuotaSummary(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage) textQuotaSummary {
	summary := textQuotaSummary{
		ModelName:            relayInfo.OriginModelName,
		TokenName:            ctx.GetString("token_name"),
		UseTimeSeconds:       time.Now().Unix() - relayInfo.StartTime.Unix(),
		CompletionRatio:      relayInfo.PriceData.CompletionRatio,
		CacheRatio:           relayInfo.PriceData.CacheRatio,
		ImageRatio:           relayInfo.PriceData.ImageRatio,
		ModelRatio:           relayInfo.PriceData.ModelRatio,
		GroupRatio:           relayInfo.PriceData.GroupRatioInfo.GroupRatio,
		ModelPrice:           relayInfo.PriceData.ModelPrice,
		CacheCreationRatio:   relayInfo.PriceData.CacheCreationRatio,
		CacheCreationRatio5m: relayInfo.PriceData.CacheCreation5mRatio,
		CacheCreationRatio1h: relayInfo.PriceData.CacheCreation1hRatio,
		UsageSemantic:        usageSemanticFromUsage(relayInfo, usage),
	}
	summary.IsClaudeUsageSemantic = summary.UsageSemantic == "anthropic"

	if usage == nil {
		usage = &dto.Usage{
			PromptTokens:     relayInfo.GetEstimatePromptTokens(),
			CompletionTokens: 0,
			TotalTokens:      relayInfo.GetEstimatePromptTokens(),
		}
	}

	summary.PromptTokens = usage.PromptTokens
	summary.CompletionTokens = usage.CompletionTokens
	summary.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	summary.CacheTokens = usage.PromptTokensDetails.CachedTokens
	summary.CacheCreationTokens = usage.PromptTokensDetails.CacheWriteTokensTotal()
	summary.CacheCreationTokens5m = usage.ClaudeCacheCreation5mTokens
	summary.CacheCreationTokens1h = usage.ClaudeCacheCreation1hTokens
	// 网关自带的 TTL 明细（如网宿的 30m/12h，键名沿用 ephemeral_5m/1h）优先于
	// Claude 语义的 5m/1h 字段：两条路径互斥，谁有值用谁。
	if shortTTL, longTTL := usage.PromptTokensDetails.CacheWriteSplit(); shortTTL > 0 || longTTL > 0 {
		summary.CacheCreationTokens5m = shortTTL
		summary.CacheCreationTokens1h = longTTL
		// 汇总缺失/偏小时以明细之和为准的规则已在 CacheWriteTokensTotal 里，
		// 这里不再重复判断（避免两处口径各写一遍）。
	}
	summary.ImageTokens = usage.PromptTokensDetails.ImageTokens
	summary.AudioTokens = usage.PromptTokensDetails.AudioTokens
	legacyClaudeDerived := isLegacyClaudeDerivedOpenAIUsage(relayInfo, usage)
	isOpenRouterClaudeBilling := relayInfo.ChannelMeta != nil &&
		relayInfo.ChannelType == constant.ChannelTypeOpenRouter &&
		summary.IsClaudeUsageSemantic

	if isOpenRouterClaudeBilling {
		summary.PromptTokens -= summary.CacheTokens
		isUsingCustomSettings := relayInfo.PriceData.UsePrice || hasCustomModelRatio(summary.ModelName, relayInfo.PriceData.ModelRatio)
		if summary.CacheCreationTokens == 0 && relayInfo.PriceData.CacheCreationRatio != 1 && usage.Cost != 0 && !isUsingCustomSettings {
			if cost, ok := usage.Cost.(float64); ok && cost > 0 && relayInfo.PriceData.ModelRatio > 0 && relayInfo.PriceData.UpstreamCostFX <= 0 {
				now := time.Now().Unix()
				last := lastOpenRouterMissingFXWarning.Load()
				if now-last >= 60 && lastOpenRouterMissingFXWarning.CompareAndSwap(last, now) {
					logger.LogWarn(ctx, "OpenRouter cache-write token inference skipped: missing ModelSourceRate")
				}
			}
			maybeCacheCreationTokens := CalcOpenRouterCacheCreateTokens(*usage, relayInfo.PriceData)
			if maybeCacheCreationTokens >= 0 && summary.PromptTokens >= maybeCacheCreationTokens {
				summary.CacheCreationTokens = maybeCacheCreationTokens
			}
		}
		summary.PromptTokens -= summary.CacheCreationTokens
	}

	dPromptTokens := decimal.NewFromInt(int64(summary.PromptTokens))
	dCacheTokens := decimal.NewFromInt(int64(summary.CacheTokens))
	dImageTokens := decimal.NewFromInt(int64(summary.ImageTokens))
	dAudioTokens := decimal.NewFromInt(int64(summary.AudioTokens))
	dCompletionTokens := decimal.NewFromInt(int64(summary.CompletionTokens))
	dCachedCreationTokens := decimal.NewFromInt(int64(summary.CacheCreationTokens))
	dCompletionRatio := decimal.NewFromFloat(summary.CompletionRatio)
	dCacheRatio := decimal.NewFromFloat(summary.CacheRatio)
	dImageRatio := decimal.NewFromFloat(summary.ImageRatio)
	dModelRatio := decimal.NewFromFloat(summary.ModelRatio)
	dGroupRatio := decimal.NewFromFloat(summary.GroupRatio)
	dModelPrice := decimal.NewFromFloat(summary.ModelPrice)
	dCacheCreationRatio := decimal.NewFromFloat(summary.CacheCreationRatio)
	dCacheCreationRatio5m := decimal.NewFromFloat(summary.CacheCreationRatio5m)
	dCacheCreationRatio1h := decimal.NewFromFloat(summary.CacheCreationRatio1h)
	// 价格路径（按次价 / 工具价 / Gemini 音频）用 QuotaPerYuan；
	// 倍率路径用 QuotaPerMillionTokens：倍率是「¥/百万 tokens」，quota/token = 倍率 × 1000。
	dQuotaPerYuan := decimal.NewFromInt(common.QuotaPerYuan)
	dQuotaPerMillionTokens := decimal.NewFromInt(common.QuotaPerMillionTokens)

	// 倍率路径：倍率本身就是人民币价，这里乘的是 QuotaPerMillionTokens（=1000）。
	// 工具附加费 / Gemini 音频等价格路径已经乘过 QuotaPerYuan，在本行之后相加，不得再乘。
	ratio := dModelRatio.Mul(dGroupRatio).Mul(dQuotaPerMillionTokens)
	summary.ToolCallSurchargeQuota = calculateTextToolCallSurcharge(ctx, relayInfo, &summary)
	arkSurcharge, arkUsage, arkPrices, arkWaived := calculateArkToolSurcharge(relayInfo, usage, summary.GroupRatio)
	summary.ToolCallSurchargeQuota = summary.ToolCallSurchargeQuota.Add(arkSurcharge)
	summary.ArkToolUsage, summary.ArkToolPrices, summary.ArkDoubaoAppTokenWaived = arkUsage, arkPrices, arkWaived

	var audioInputQuota decimal.Decimal
	if !relayInfo.PriceData.UsePrice {
		baseTokens := dPromptTokens

		var cachedTokensWithRatio decimal.Decimal
		if !dCacheTokens.IsZero() {
			if !summary.IsClaudeUsageSemantic && !legacyClaudeDerived {
				baseTokens = baseTokens.Sub(dCacheTokens)
			}
			cachedTokensWithRatio = dCacheTokens.Mul(dCacheRatio)
		}

		var cachedCreationTokensWithRatio decimal.Decimal
		hasSplitCacheCreationTokens := summary.CacheCreationTokens5m > 0 || summary.CacheCreationTokens1h > 0
		if !dCachedCreationTokens.IsZero() || hasSplitCacheCreationTokens {
			// 拆分计价只在「没有任何 TTL 拆分」时才退回单一「缓存创建价格」。
			// OpenAI 语义下 prompt_tokens 含缓存 token，进拆分分支前同样要扣掉，
			// 否则缓存写入会被「基础输入价 + 分量价」重复计一遍。
			if !summary.IsClaudeUsageSemantic && !legacyClaudeDerived && !hasSplitCacheCreationTokens {
				baseTokens = baseTokens.Sub(dCachedCreationTokens)
				cachedCreationTokensWithRatio = dCachedCreationTokens.Mul(dCacheCreationRatio)
			} else {
				if !summary.IsClaudeUsageSemantic && !legacyClaudeDerived {
					baseTokens = baseTokens.Sub(dCachedCreationTokens)
				}
				remaining := summary.CacheCreationTokens - summary.CacheCreationTokens5m - summary.CacheCreationTokens1h
				if remaining < 0 {
					remaining = 0
				}
				cachedCreationTokensWithRatio = decimal.NewFromInt(int64(remaining)).Mul(dCacheCreationRatio)
				cachedCreationTokensWithRatio = cachedCreationTokensWithRatio.Add(decimal.NewFromInt(int64(summary.CacheCreationTokens5m)).Mul(dCacheCreationRatio5m))
				cachedCreationTokensWithRatio = cachedCreationTokensWithRatio.Add(decimal.NewFromInt(int64(summary.CacheCreationTokens1h)).Mul(dCacheCreationRatio1h))
			}
		}

		var imageTokensWithRatio decimal.Decimal
		if !dImageTokens.IsZero() {
			baseTokens = baseTokens.Sub(dImageTokens)
			imageTokensWithRatio = dImageTokens.Mul(dImageRatio)
		}

		if !dAudioTokens.IsZero() {
			if relayInfo.PriceData.ToolPrices != nil {
				summary.AudioInputPrice = relayInfo.PriceData.ToolPrices["gemini_audio_input"]
			} else {
				summary.AudioInputPrice = operation_setting.GetGeminiInputAudioPricePerMillionTokens(summary.ModelName)
			}
			if summary.AudioInputPrice > 0 {
				baseTokens = baseTokens.Sub(dAudioTokens)
				audioInputQuota = decimal.NewFromFloat(summary.AudioInputPrice).
					Div(decimal.NewFromInt(1000000)).Mul(dAudioTokens).Mul(dGroupRatio).Mul(dQuotaPerYuan)
			}
		}

		promptQuota := baseTokens.Add(cachedTokensWithRatio).Add(imageTokensWithRatio).Add(cachedCreationTokensWithRatio)
		completionQuota := dCompletionTokens.Mul(dCompletionRatio)
		quotaCalculateDecimal := promptQuota.Add(completionQuota).Mul(ratio)
		quotaCalculateDecimal = quotaCalculateDecimal.Add(summary.ToolCallSurchargeQuota)
		quotaCalculateDecimal = quotaCalculateDecimal.Add(audioInputQuota)

		if len(relayInfo.PriceData.OtherRatios) > 0 {
			for _, otherRatio := range relayInfo.PriceData.OtherRatios {
				quotaCalculateDecimal = quotaCalculateDecimal.Mul(decimal.NewFromFloat(otherRatio))
			}
		}

		if !ratio.IsZero() && quotaCalculateDecimal.LessThanOrEqual(decimal.Zero) {
			quotaCalculateDecimal = decimal.NewFromInt(1)
		}
		summary.Quota = int(quotaCalculateDecimal.Round(0).IntPart())
	} else {
		// 按次价分支：per_call 分量系数折进单价（ScaleComponent = f_percall / f_input，
		// 与预扣侧 ModelPriceHelper* 同一约定，否则预扣与结算会差一个时段系数）。
		quotaCalculateDecimal := dModelPrice.Mul(dQuotaPerYuan).Mul(dGroupRatio).
			Mul(decimal.NewFromFloat(types.ScaleComponent("per_call", relayInfo.PriceData.GroupRatioInfo.TimeFactors)))
		quotaCalculateDecimal = quotaCalculateDecimal.Add(summary.ToolCallSurchargeQuota)
		quotaCalculateDecimal = quotaCalculateDecimal.Add(audioInputQuota)
		if len(relayInfo.PriceData.OtherRatios) > 0 {
			for _, otherRatio := range relayInfo.PriceData.OtherRatios {
				quotaCalculateDecimal = quotaCalculateDecimal.Mul(decimal.NewFromFloat(otherRatio))
			}
		}
		summary.Quota = int(quotaCalculateDecimal.Round(0).IntPart())
	}

	if summary.ArkDoubaoAppTokenWaived && summary.TotalTokens > 0 {
		// 豆包助手的底层模型 token 不单独计费；只保留按次工具费。
		summary.Quota = int(summary.ToolCallSurchargeQuota.Round(0).IntPart())
	}

	if summary.TotalTokens == 0 && relayInfo.ImagePerImageBilling == nil {
		summary.Quota = 0
	} else if !ratio.IsZero() && summary.Quota == 0 {
		summary.Quota = 1
	}

	return summary
}

func usageSemanticFromUsage(relayInfo *relaycommon.RelayInfo, usage *dto.Usage) string {
	if usage != nil && usage.UsageSemantic != "" {
		return usage.UsageSemantic
	}
	if relayInfo != nil && relayInfo.GetFinalRequestRelayFormat() == types.RelayFormatClaude {
		return "anthropic"
	}
	return "openai"
}

func PostTextConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, extraContent []string) {
	originUsage := usage
	if usage == nil {
		extraContent = append(extraContent, "上游无计费信息")
	}
	if originUsage != nil {
		ObserveChannelAffinityUsageCacheByRelayFormat(ctx, usage, relayInfo.GetFinalRequestRelayFormat())
	}

	adminRejectReason := common.GetContextKeyString(ctx, constant.ContextKeyAdminRejectReason)
	// 注意：上游拒绝的 moderation_log 收口不在这里，在 controller.Relay 的 defer 里。
	// 挂在这个函数上会漏掉三类路径：判违规后直接返回错误的（Gemini prompt blocked）、
	// 走 PostAudioConsumeQuota 的音频计费分支、以及 rerank/embedding 等其它 handler。
	summary := calculateTextQuotaSummary(ctx, relayInfo, usage)

	var tieredResult *billingexpr.TieredResult
	var tieredParams billingexpr.TokenParams
	tieredBillingApplied := false
	if originUsage != nil {
		var tieredUsedVars map[string]bool
		if snap := relayInfo.TieredBillingSnapshot; snap != nil {
			tieredUsedVars = billingexpr.UsedVars(snap.ExprString)
		}
		tieredParams = BuildTieredTokenParams(usage, summary.IsClaudeUsageSemantic, tieredUsedVars)
		tieredParams = FillTieredRuntimeParams(relayInfo, usage, tieredParams)
		tieredOk, tieredQuota, tieredRes := TryTieredSettle(relayInfo, tieredParams)
		if tieredOk {
			tieredBillingApplied = true
			tieredResult = tieredRes
			summary.Quota = composeTieredTextQuota(relayInfo, summary, tieredQuota, tieredRes)
		}
	}

	if summary.WebSearchCallCount > 0 {
		extraContent = append(extraContent, fmt.Sprintf("Web Search 调用 %d 次，调用花费 %s", summary.WebSearchCallCount, decimal.NewFromFloat(summary.WebSearchPrice).Mul(decimal.NewFromInt(int64(summary.WebSearchCallCount))).Div(decimal.NewFromInt(1000)).Mul(decimal.NewFromFloat(summary.GroupRatio)).StringFixed(9)))
	}
	if summary.ClaudeWebSearchCallCount > 0 {
		extraContent = append(extraContent, fmt.Sprintf("Claude Web Search 调用 %d 次，调用花费 %s", summary.ClaudeWebSearchCallCount, decimal.NewFromFloat(summary.ClaudeWebSearchPrice).Div(decimal.NewFromInt(1000)).Mul(decimal.NewFromFloat(summary.GroupRatio)).Mul(decimal.NewFromInt(int64(summary.ClaudeWebSearchCallCount))).StringFixed(9)))
	}
	if summary.FileSearchCallCount > 0 {
		extraContent = append(extraContent, fmt.Sprintf("File Search 调用 %d 次，调用花费 %s", summary.FileSearchCallCount, decimal.NewFromFloat(summary.FileSearchPrice).Mul(decimal.NewFromInt(int64(summary.FileSearchCallCount))).Div(decimal.NewFromInt(1000)).Mul(decimal.NewFromFloat(summary.GroupRatio)).StringFixed(9)))
	}
	if summary.AudioInputPrice > 0 && summary.AudioTokens > 0 {
		extraContent = append(extraContent, fmt.Sprintf("Audio Input 花费 %s", decimal.NewFromFloat(summary.AudioInputPrice).Div(decimal.NewFromInt(1000000)).Mul(decimal.NewFromInt(int64(summary.AudioTokens))).Mul(decimal.NewFromFloat(summary.GroupRatio)).StringFixed(9)))
	}
	if summary.ImageGenerationCallPrice > 0 {
		extraContent = append(extraContent, fmt.Sprintf("Image Generation Call 花费 %s", decimal.NewFromFloat(summary.ImageGenerationCallPrice).Mul(decimal.NewFromFloat(summary.GroupRatio)).StringFixed(9)))
	}

	if summary.TotalTokens == 0 && relayInfo.ImagePerImageBilling == nil {
		extraContent = append(extraContent, "上游没有返回计费信息，无法扣费（可能是上游超时）")
		logger.LogError(ctx, fmt.Sprintf("total tokens is 0, cannot consume quota, userId %d, channelId %d, tokenId %d, model %s， pre-consumed quota %d", relayInfo.UserId, relayInfo.ChannelId, relayInfo.TokenId, summary.ModelName, relayInfo.FinalPreConsumedQuota))
	} else {
		model.UpdateUserUsedQuotaAndRequestCount(relayInfo.UserId, summary.Quota)
		model.UpdateChannelUsedQuota(relayInfo.ChannelId, summary.Quota)
	}

	if err := SettleBilling(ctx, relayInfo, summary.Quota); err != nil {
		logger.LogError(ctx, "error settling billing: "+err.Error())
	}
	// 同步生图的任务记录要在结算之后才知道扣了多少，而本函数不返回值。
	common.SetContextKey(ctx, constant.ContextKeySyncConsumedQuota, summary.Quota)

	logModel := summary.ModelName
	if strings.HasPrefix(logModel, "gpt-4-gizmo") {
		logModel = "gpt-4-gizmo-*"
		extraContent = append(extraContent, fmt.Sprintf("模型 %s", summary.ModelName))
	}
	if strings.HasPrefix(logModel, "gpt-4o-gizmo") {
		logModel = "gpt-4o-gizmo-*"
		extraContent = append(extraContent, fmt.Sprintf("模型 %s", summary.ModelName))
	}

	logContent := strings.Join(extraContent, ", ")
	var other map[string]interface{}
	if summary.IsClaudeUsageSemantic {
		other = GenerateClaudeOtherInfo(ctx, relayInfo,
			summary.ModelRatio, summary.GroupRatio, summary.CompletionRatio,
			summary.CacheTokens, summary.CacheRatio,
			summary.CacheCreationTokens, summary.CacheCreationRatio,
			summary.CacheCreationTokens5m, summary.CacheCreationRatio5m,
			summary.CacheCreationTokens1h, summary.CacheCreationRatio1h,
			summary.ModelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
		other["usage_semantic"] = "anthropic"
	} else {
		other = GenerateTextOtherInfo(ctx, relayInfo, summary.ModelRatio, summary.GroupRatio, summary.CompletionRatio, summary.CacheTokens, summary.CacheRatio, summary.ModelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	}
	if relayInfo.UpstreamRequestID != "" {
		other["upstream_request_id"] = relayInfo.UpstreamRequestID
	}
	if adminRejectReason != "" {
		other["reject_reason"] = adminRejectReason
	}
	if summary.ImageTokens != 0 {
		other["image"] = true
		other["image_ratio"] = summary.ImageRatio
		other["image_output"] = summary.ImageTokens
	}
	if pi := relayInfo.ImagePerImageBilling; pi != nil {
		other["image_price_mode"] = "per_image"
		other["image_tier_counts"] = pi.TierCounts
		other["image_input_count"] = pi.InputCount
		other["image_input_price"] = pi.InputPrice
	}
	if summary.WebSearchCallCount > 0 {
		other["web_search"] = true
		other["web_search_call_count"] = summary.WebSearchCallCount
		appendTextToolLogPrice(other, relayInfo.PriceData, "web_search_price", "web_search_preview", summary.WebSearchPrice)
	} else if summary.ClaudeWebSearchCallCount > 0 {
		other["web_search"] = true
		other["web_search_call_count"] = summary.ClaudeWebSearchCallCount
		appendTextToolLogPrice(other, relayInfo.PriceData, "web_search_price", "web_search", summary.ClaudeWebSearchPrice)
	}
	if summary.FileSearchCallCount > 0 {
		other["file_search"] = true
		other["file_search_call_count"] = summary.FileSearchCallCount
		appendTextToolLogPrice(other, relayInfo.PriceData, "file_search_price", "file_search", summary.FileSearchPrice)
	}
	if summary.AudioInputPrice > 0 && summary.AudioTokens > 0 {
		other["audio_input_seperate_price"] = true
		other["audio_input_token_count"] = summary.AudioTokens
		appendTextToolLogPrice(other, relayInfo.PriceData, "audio_input_price", "gemini_audio_input", summary.AudioInputPrice)
	}
	if summary.ImageGenerationCallPrice > 0 {
		other["image_generation_call"] = true
		appendTextToolLogPrice(other, relayInfo.PriceData, "image_generation_call_price", summary.ImageGenerationTool, summary.ImageGenerationCallPrice)
	}
	if summary.CacheCreationTokens > 0 {
		other["cache_creation_tokens"] = summary.CacheCreationTokens
		other["cache_creation_ratio"] = summary.CacheCreationRatio
	}
	if summary.CacheCreationTokens5m > 0 {
		other["cache_creation_tokens_5m"] = summary.CacheCreationTokens5m
		other["cache_creation_ratio_5m"] = summary.CacheCreationRatio5m
	}
	if summary.CacheCreationTokens1h > 0 {
		other["cache_creation_tokens_1h"] = summary.CacheCreationTokens1h
		other["cache_creation_ratio_1h"] = summary.CacheCreationRatio1h
	}
	cacheWriteTokens := cacheWriteTokensTotal(summary)
	if cacheWriteTokens > 0 {
		// cache_write_tokens: normalized cache creation total for UI display.
		// If split 5m/1h values are present, this is their sum; otherwise it falls back
		// to cache_creation_tokens.
		other["cache_write_tokens"] = cacheWriteTokens
	}
	if relayInfo.GetFinalRequestRelayFormat() != types.RelayFormatClaude && usage != nil && usage.UsageSource != "" && usage.InputTokens > 0 {
		// input_tokens_total: explicit normalized total input used by the usage log UI.
		// Only write this field when upstream/current conversion has already provided a
		// reliable total input value and tagged the usage source. Do not infer it from
		// prompt/cache fields here, otherwise old upstream payloads may be double-counted.
		other["input_tokens_total"] = usage.InputTokens
	}
	if len(summary.ArkToolUsage) > 0 {
		other["ark_tool_usage"] = summary.ArkToolUsage
		other["ark_tool_prices"] = summary.ArkToolPrices
	}
	if summary.ArkDoubaoAppTokenWaived {
		other["ark_doubao_app_token_waived"] = true
	}
	if tieredBillingApplied {
		InjectTieredBillingInfo(other, relayInfo, tieredResult)
	}

	model.RecordConsumeLog(ctx, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     summary.PromptTokens,
		CompletionTokens: summary.CompletionTokens,
		ModelName:        logModel,
		TokenName:        summary.TokenName,
		Quota:            summary.Quota,
		// SettleBilling 已在前面完成，混扣的积分抵扣量已由 syncPointsConsumed 写入
		PointsConsumed: relayInfo.PointsConsumed,
		CreditConsumed: relayInfo.CreditConsumed,
		Content:        logContent,
		TokenId:        relayInfo.TokenId,
		UseTimeSeconds: int(summary.UseTimeSeconds),
		IsStream:       relayInfo.IsStream,
		Group:          relayInfo.UsingGroup,
		Other:          other,
	})
	gopool.Go(func() {
		perfmetrics.RecordRelaySample(relayInfo, true, int64(summary.CompletionTokens))
	})
}
