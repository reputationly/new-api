package service

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	channelconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/require"
)

func arkRelayInfo(request dto.Request, toolPrices map[string]float64) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: channelconstant.ChannelTypeVolcEngine,
		},
		OriginModelName: "doubao-test",
		Request:         request,
		PriceData: types.PriceData{
			ModelRatio:      6,
			CompletionRatio: 5,
			GroupRatioInfo:  types.GroupRatioInfo{GroupRatio: 1},
			ToolPrices:      toolPrices,
		},
	}
}

func TestFillTieredRuntimeParamsEchoOverridesRequestAndCacheGate(t *testing.T) {
	usage := &dto.Usage{PromptTokens: 100, CompletionTokens: 20}
	usage.PromptTokensDetails.CachedTokens = 10
	info := &relaycommon.RelayInfo{
		ServiceTier:                 "flex",
		ArkCachingRequestEnabled:    true,
		ArkCachingResponseEnabled:   true,
		ArkCachingResponseCreatedAt: 3600,
		ArkCachingResponseExpireAt:  10800,
		ArkCachingRequestExpireAt:   14400,
	}
	params := FillTieredRuntimeParams(info, usage, billingexpr.TokenParams{})
	require.Equal(t, "flex", params.ST)
	// N=100-10+20=110; hour buckets 1..3 inclusive => 3 hours.
	require.Equal(t, float64(330), params.CS)
	require.Equal(t, float64(330), info.ArkCacheStorageTokenHours)

	info.ArkCachingRequestEnabled = false
	params = FillTieredRuntimeParams(info, usage, billingexpr.TokenParams{})
	require.Zero(t, params.CS)
}

func TestCalculateArkToolSurchargePaths(t *testing.T) {
	chatReq := &dto.GeneralOpenAIRequest{}
	responsesDoubao := &dto.OpenAIResponsesRequest{Tools: json.RawMessage(`[{"type":"web_search","sources":["doubao"]}]`)}
	responsesDefault := &dto.OpenAIResponsesRequest{Tools: json.RawMessage(`[{"type":"web_search"}]`)}

	cases := []struct {
		name       string
		request    dto.Request
		usage      *dto.Usage
		prices     map[string]float64
		groupRatio float64
		wantKey    string
		wantPrice  float64
		wantQuota  int64
	}{
		{
			name:    "detail key is used",
			request: chatReq,
			usage: &dto.Usage{ToolUsage: map[string]int{"web_search": 2}, ToolUsageDetails: map[string]map[string]int{
				"web_search": {"doubao": 2},
			}},
			prices:     map[string]float64{"ark_web_search.doubao": 10},
			groupRatio: 0.5,
			wantKey:    "ark_web_search.doubao",
			wantPrice:  10,
			wantQuota:  10000000,
		},
		{
			name:    "fallback key is used",
			request: chatReq,
			usage: &dto.Usage{ToolUsage: map[string]int{"custom": 1}, ToolUsageDetails: map[string]map[string]int{
				"custom": {"other": 1},
			}},
			prices:     map[string]float64{"ark_custom": 5},
			groupRatio: 1,
			wantKey:    "ark_custom",
			wantPrice:  5,
			wantQuota:  5000000,
		},
		{
			name:       "explicit zero detail does not fall back",
			request:    chatReq,
			usage:      &dto.Usage{ToolUsage: map[string]int{"web_search": 1}, ToolUsageDetails: map[string]map[string]int{"web_search": {"doubao": 1}}},
			prices:     map[string]float64{"ark_web_search.doubao": 0, "ark_web_search": 99},
			groupRatio: 1,
			wantKey:    "ark_web_search.doubao",
			wantPrice:  0,
			wantQuota:  0,
		},
		{
			name:       "chat web_search without details uses doubao",
			request:    chatReq,
			usage:      &dto.Usage{ToolUsage: map[string]int{"web_search": 1}},
			prices:     map[string]float64{"ark_web_search.doubao": 10, "ark_web_search.search_engine": 20},
			groupRatio: 1,
			wantKey:    "ark_web_search.doubao",
			wantPrice:  10,
			wantQuota:  10000000,
		},
		{
			name:       "responses sources doubao uses doubao",
			request:    responsesDoubao,
			usage:      &dto.Usage{ToolUsage: map[string]int{"web_search": 1}},
			prices:     map[string]float64{"ark_web_search.doubao": 10, "ark_web_search.search_engine": 20},
			groupRatio: 1,
			wantKey:    "ark_web_search.doubao",
			wantPrice:  10,
			wantQuota:  10000000,
		},
		{
			name:       "responses default uses search_engine",
			request:    responsesDefault,
			usage:      &dto.Usage{ToolUsage: map[string]int{"web_search": 1}},
			prices:     map[string]float64{"ark_web_search.doubao": 10, "ark_web_search.search_engine": 20},
			groupRatio: 1,
			wantKey:    "ark_web_search.search_engine",
			wantPrice:  20,
			wantQuota:  20000000,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := arkRelayInfo(tc.request, tc.prices)
			quota, usageOut, priceOut, waived := calculateArkToolSurcharge(info, tc.usage, tc.groupRatio)
			require.False(t, waived)
			require.Equal(t, tc.wantPrice, priceOut[tc.wantKey])
			require.Positive(t, usageOut[tc.wantKey])
			require.Equal(t, tc.wantQuota, quota.Round(0).IntPart())
		})
	}
}

func TestCalculateArkToolSurchargeMissingAndFrozenAndNonVolc(t *testing.T) {
	missing := arkRelayInfo(&dto.GeneralOpenAIRequest{}, map[string]float64{})
	quota, usageOut, priceOut, _ := calculateArkToolSurcharge(missing, &dto.Usage{ToolUsage: map[string]int{"unknown_tool": 1}}, 1)
	require.True(t, quota.IsZero())
	require.Equal(t, 1, usageOut["ark_unknown_tool"])
	require.Zero(t, priceOut["ark_unknown_tool"])

	frozen := arkRelayInfo(&dto.GeneralOpenAIRequest{}, map[string]float64{"ark_web_search.doubao": 3})
	frozenQuota, _, frozenPriceOut, _ := calculateArkToolSurcharge(frozen, &dto.Usage{ToolUsage: map[string]int{"web_search": 1}}, 1)
	require.Equal(t, float64(3), frozenPriceOut["ark_web_search.doubao"])
	require.Equal(t, int64(3000000), frozenQuota.Round(0).IntPart())

	nonVolc := arkRelayInfo(&dto.GeneralOpenAIRequest{}, map[string]float64{"ark_web_search.doubao": 3})
	nonVolc.ChannelType = 1
	quota, usageOut, priceOut, waived := calculateArkToolSurcharge(nonVolc, &dto.Usage{ToolUsage: map[string]int{"web_search": 1}}, 1)
	require.True(t, quota.IsZero())
	require.Empty(t, usageOut)
	require.Empty(t, priceOut)
	require.False(t, waived)
}

func TestDoubaoAppWaiverRatioAndTieredAndChannelGate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(w)
	req := &dto.OpenAIResponsesRequest{}
	info := arkRelayInfo(req, map[string]float64{"ark_doubao_app.deep_chat": 10})
	info.ResponsesUsageInfo = &relaycommon.ResponsesUsageInfo{BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
		"doubao_app": {ToolName: "doubao_app"},
	}}

	declaredOnlyUsage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 100,
		TotalTokens:      1100,
		ToolUsage:        map[string]int{"doubao_app": 0},
	}
	declaredOnly := calculateTextQuotaSummary(ctx, info, declaredOnlyUsage)
	require.False(t, declaredOnly.ArkDoubaoAppTokenWaived, "declaration without upstream doubao_app usage must not waive tokens")
	require.Equal(t, 9000000, declaredOnly.Quota, "ratio path keeps normal token billing")
	require.Equal(t, 999999, composeTieredTextQuota(info, declaredOnly, 999999, &billingexpr.TieredResult{ActualQuotaBeforeGroup: 999999}), "tiered path keeps normal token billing")

	usage := &dto.Usage{
		PromptTokens:     1000,
		CompletionTokens: 100,
		TotalTokens:      1100,
		ToolUsage:        map[string]int{"doubao_app": 1},
		ToolUsageDetails: map[string]map[string]int{"doubao_app": {"deep_chat": 1}},
	}
	summary := calculateTextQuotaSummary(ctx, info, usage)
	require.True(t, summary.ArkDoubaoAppTokenWaived)
	require.Equal(t, int64(10000000), summary.ToolCallSurchargeQuota.Round(0).IntPart())
	require.Equal(t, 10000000, summary.Quota, "ratio path must retain only the tool surcharge")

	tieredQuota := composeTieredTextQuota(info, summary, 999999, &billingexpr.TieredResult{ActualQuotaBeforeGroup: 999999})
	require.Equal(t, 10000000, tieredQuota, "tiered path must retain only the tool surcharge")

	nonVolc := arkRelayInfo(req, map[string]float64{"ark_doubao_app.deep_chat": 10})
	nonVolc.ChannelType = 1
	nonVolc.ResponsesUsageInfo = info.ResponsesUsageInfo
	summary2 := calculateTextQuotaSummary(ctx, nonVolc, usage)
	require.False(t, summary2.ArkDoubaoAppTokenWaived)
}

func TestComposeTieredTextQuotaWaiverWithoutSurcharge(t *testing.T) {
	info := arkRelayInfo(&dto.OpenAIResponsesRequest{}, nil)
	summary := textQuotaSummary{ArkDoubaoAppTokenWaived: true, ToolCallSurchargeQuota: decimal.Zero}
	require.Zero(t, composeTieredTextQuota(info, summary, 1234, nil))
}

func TestArkDoubaoAppRequestedDetectionSources(t *testing.T) {
	info := arkRelayInfo(&dto.OpenAIResponsesRequest{}, nil)
	info.ResponsesUsageInfo = &relaycommon.ResponsesUsageInfo{BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
		"doubao_app": {ToolName: "doubao_app"},
	}}
	require.False(t, arkDoubaoAppRequested(info, nil), "request BuiltInTools declaration alone")
	require.False(t, arkDoubaoAppRequested(info, &dto.Usage{ToolUsage: map[string]int{"doubao_app": 0}}), "zero upstream tool usage")
	require.True(t, arkDoubaoAppRequested(arkRelayInfo(&dto.OpenAIResponsesRequest{}, nil), &dto.Usage{ToolUsage: map[string]int{"doubao_app": 1}}), "usage detection")

	nonVolc := arkRelayInfo(&dto.OpenAIResponsesRequest{}, nil)
	nonVolc.ChannelType = 1
	nonVolc.ResponsesUsageInfo = info.ResponsesUsageInfo
	require.False(t, arkDoubaoAppRequested(nonVolc, &dto.Usage{ToolUsage: map[string]int{"doubao_app": 1}}), "non-Volc channel")
}
