package service

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/arkruntime"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// TieredResultWrapper wraps billingexpr.TieredResult for use at the service layer.
type TieredResultWrapper = billingexpr.TieredResult

// BuildTieredTokenParams constructs billingexpr.TokenParams from a dto.Usage,
// normalizing P and C so they mean "tokens not separately priced by the
// expression". Sub-categories (cache, image, audio) are only subtracted
// when the expression references them via their own variable.
//
// GPT-format APIs report prompt_tokens / completion_tokens as totals that
// include all sub-categories (cache, image, audio). Claude-format APIs
// report them as text-only. This function normalizes to text-only when
// sub-categories are separately priced.
func BuildTieredTokenParams(usage *dto.Usage, isClaudeUsageSemantic bool, usedVars map[string]bool) billingexpr.TokenParams {
	p := float64(usage.PromptTokens)
	c := float64(usage.CompletionTokens)
	cr := float64(usage.PromptTokensDetails.CachedTokens)
	cc5m := float64(0)
	cc1h := float64(0)

	if usage.UsageSemantic == "anthropic" {
		cc5m = float64(usage.ClaudeCacheCreation5mTokens)
		cc1h = float64(usage.ClaudeCacheCreation1hTokens)
	} else if shortTTL, longTTL := usage.PromptTokensDetails.CacheWriteSplit(); shortTTL > 0 || longTTL > 0 {
		// 非 Claude 语义但网关给了 TTL 拆分（eca_cache_creation_details）：
		// cc = 短 TTL、cc1h = 长 TTL，两档分别计价。
		//
		// 汇总比明细多出来的部分没有 TTL 信息，归到短档——与 service/convert.go 的
		// NormalizeCacheCreationSplit 同一口径。否则这部分 token 会留在 p 里按输入价
		// 计，而协议转换那边按缓存写入价报，同一个请求两处金额对不上。
		remainder := usage.PromptTokensDetails.CacheWriteTokensTotal() - shortTTL - longTTL
		if remainder < 0 {
			remainder = 0
		}
		cc5m = float64(shortTTL + remainder)
		cc1h = float64(longTTL)
	} else {
		// 没有 TTL 拆分时退回总量。总量必须把 cache_write_tokens /
		// creation_tokens 这些同义字段算进来，否则缓存写入会退回输入价计费
		//（网宿 edgecloudapp 就是这么上报的）。
		cc5m = float64(usage.PromptTokensDetails.CacheWriteTokensTotal())
	}

	img := float64(usage.PromptTokensDetails.ImageTokens)
	ai := float64(usage.PromptTokensDetails.AudioTokens)
	imgO := float64(usage.CompletionTokenDetails.ImageTokens)
	ao := float64(usage.CompletionTokenDetails.AudioTokens)

	// len = total input context length for tier condition evaluation.
	// Non-Claude: prompt_tokens already includes everything.
	// Claude: input_tokens is text-only, so add cache read + cache creation.
	inputLen := p
	if isClaudeUsageSemantic {
		inputLen = p + cr + cc5m + cc1h
	}

	if !isClaudeUsageSemantic {
		if usedVars["cr"] {
			p -= cr
		}
		if usedVars["cc"] {
			p -= cc5m
		}
		if usedVars["cc1h"] {
			p -= cc1h
		}
		if usedVars["img"] {
			p -= img
		}
		if usedVars["ai"] {
			p -= ai
		}
		if usedVars["img_o"] {
			c -= imgO
		}
		if usedVars["ao"] {
			c -= ao
		}
	}

	if p < 0 {
		p = 0
	}
	if c < 0 {
		c = 0
	}

	return billingexpr.TokenParams{
		P:    p,
		C:    c,
		Len:  inputLen,
		CR:   cr,
		CC:   cc5m,
		CC1h: cc1h,
		Img:  img,
		ImgO: imgO,
		AI:   ai,
		AO:   ao,
	}
}

// FillTieredRuntimeParams overlays non-token runtime variables (service tier and
// explicit-cache storage) onto params built from usage. It is deliberately a
// caller-side step: TokenParams construction only knows token counts, while st/cs
// depend on request/response metadata carried by RelayInfo.
func FillTieredRuntimeParams(relayInfo *relaycommon.RelayInfo, usage *dto.Usage, params billingexpr.TokenParams) billingexpr.TokenParams {
	inputTokens, cachedTokens, outputTokens := 0, 0, 0
	if usage != nil {
		inputTokens = usage.PromptTokens
		if inputTokens == 0 {
			inputTokens = usage.InputTokens
		}
		outputTokens = usage.CompletionTokens
		if outputTokens == 0 {
			outputTokens = usage.OutputTokens
		}
		cachedTokens = usage.PromptTokensDetails.CachedTokens
	}
	return FillTieredRuntimeTokenParams(relayInfo, inputTokens, cachedTokens, outputTokens, params)
}

// FillTieredRuntimeTokenParams is the realtime/usage-shape-independent form of
// FillTieredRuntimeParams: st/cs come from RelayInfo, while the token counts differ
// between chat usage and realtime usage DTOs.
func FillTieredRuntimeTokenParams(relayInfo *relaycommon.RelayInfo, inputTokens, cachedTokens, outputTokens int, params billingexpr.TokenParams) billingexpr.TokenParams {
	if relayInfo == nil {
		return params
	}
	tier := relayInfo.ServiceTier
	if tier == "" {
		tier = "default"
	}
	params.ST = arkruntime.NormalizeArkServiceTier(tier)
	cs := float64(0)
	if relayInfo.ArkCachingRequestEnabled && relayInfo.ArkCachingResponseEnabled {
		createdAt := relayInfo.ArkCachingResponseCreatedAt
		expireAt := relayInfo.ArkCachingResponseExpireAt
		if expireAt <= 0 {
			expireAt = relayInfo.ArkCachingRequestExpireAt
		}
		if expireAt <= 0 && createdAt > 0 {
			expireAt = createdAt + arkruntime.ArkDefaultCacheTTLSeconds
		}
		cs = arkruntime.ArkCacheStorageTokenHours(inputTokens, cachedTokens, outputTokens, createdAt, expireAt)
	}
	params.CS = cs
	relayInfo.ArkCacheStorageTokenHours = cs
	return params
}

// TryTieredSettle checks if the request uses tiered_expr billing and, if so,
// computes the actual quota using the frozen BillingSnapshot. Returns:
//   - ok=true, quota, result  when tiered billing applies
//   - ok=false, 0, nil        when it doesn't (caller should fall through to existing logic)
func TryTieredSettle(relayInfo *relaycommon.RelayInfo, params billingexpr.TokenParams) (ok bool, quota int, result *billingexpr.TieredResult) {
	snap := relayInfo.TieredBillingSnapshot
	if snap == nil || snap.BillingMode != "tiered_expr" {
		return false, 0, nil
	}

	requestInput := billingexpr.RequestInput{}
	if relayInfo.BillingRequestInput != nil {
		requestInput = *relayInfo.BillingRequestInput
	}

	tr, err := billingexpr.ComputeTieredQuotaWithRequest(snap, params, requestInput)
	if err != nil {
		// v1（美元口径）快照无法与当前余额同单位结算，按预扣额结账。
		//
		// 新请求在预扣阶段就被拒绝（relay/helper/price.go 的 ModelPriceHelper），所以走到
		// 这里的只可能是「升级前提交、升级后完成」的在途任务。这类任务已经产出，不能因为
		// 旧表达式让计费流水卡住，但**绝不能静默**：必须留下一条可检索的告警，运营才知道
		// 哪个模型需要把表达式重录为 v2。
		if errors.Is(err, billingexpr.ErrExprV1Unsupported) {
			common.SysError(fmt.Sprintf(
				"分段表达式 v1 快照按预扣额结账（model=%s, expr_hash=%s, 预扣=%d）：%v",
				snap.ModelName, snap.ExprHash, relayInfo.FinalPreConsumedQuota, err))
		} else {
			// 负金额/越界等非法结果：按预扣额结账（不能把负差额退成额度），
			// 但必须留一条可检索的告警，运营才知道哪个模型需要改表达式。
			common.SysError(fmt.Sprintf(
				"分段表达式结算失败，按预扣额结账（model=%s, expr_hash=%s, 预扣=%d）：%v",
				snap.ModelName, snap.ExprHash, relayInfo.FinalPreConsumedQuota, err))
		}
		quota = relayInfo.FinalPreConsumedQuota
		if quota <= 0 {
			quota = snap.EstimatedQuotaAfterGroup
		}
		return true, quota, nil
	}

	return true, tr.ActualQuotaAfterGroup, &tr
}
