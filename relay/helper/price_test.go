package helper

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestModelPriceHelperTieredUsesPreloadedRequestInput(t *testing.T) {
	gin.SetMode(gin.TestMode)

	saved := map[string]string{}
	require.NoError(t, config.GlobalConfig.SaveToDB(func(key, value string) error {
		saved[key] = value
		return nil
	}))
	t.Cleanup(func() {
		require.NoError(t, config.GlobalConfig.LoadFromDB(saved))
	})

	require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
		"billing_setting.billing_mode": `{"tiered-test-model":"tiered_expr"}`,
		"billing_setting.billing_expr": `{"tiered-test-model":"v2:param(\"stream\") == true ? tier(\"stream\", p * 3) : tier(\"base\", p * 2)"}`,
	}))

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	req := httptest.NewRequest(http.MethodPost, "/api/channel/test/1", nil)
	req.Body = nil
	req.ContentLength = 0
	req.Header.Set("Content-Type", "application/json")
	ctx.Request = req
	ctx.Set("group", "default")

	info := &relaycommon.RelayInfo{
		OriginModelName: "tiered-test-model",
		UserGroup:       "default",
		UsingGroup:      "default",
		RequestHeaders:  map[string]string{"Content-Type": "application/json"},
		BillingRequestInput: &billingexpr.RequestInput{
			Headers: map[string]string{"Content-Type": "application/json"},
			Body:    []byte(`{"stream":true}`),
		},
	}

	priceData, err := ModelPriceHelper(ctx, info, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	// v2 系数是 ¥/百万 tokens：p × 3 = 3000 → 3000 / 10⁶ × QuotaPerYuan = 3000000（分组 1）
	require.Equal(t, 3_000_000, priceData.QuotaToPreConsume)
	require.NotNil(t, info.TieredBillingSnapshot)
	require.Equal(t, "stream", info.TieredBillingSnapshot.EstimatedTier)
	require.Equal(t, billing_setting.BillingModeTieredExpr, info.TieredBillingSnapshot.BillingMode)
	require.Zero(t, info.TieredBillingSnapshot.QuotaPerUnit)
}

func TestModelPriceHelperFreezesUpstreamCostFX(t *testing.T) {
	oldRate := billing_setting.ModelSourceRate2JSONString()
	t.Cleanup(func() { require.NoError(t, billing_setting.UpdateModelSourceRateByJSONString(oldRate)) })
	require.NoError(t, billing_setting.UpdateModelSourceRateByJSONString("6.8"))
	ctx, _ := gin.CreateTestContext(nil)
	info := &relaycommon.RelayInfo{OriginModelName: "gpt-4o-mini", UserGroup: "default", UsingGroup: "default"}
	_, err := ModelPriceHelper(ctx, info, 1000, &types.TokenCountMeta{})
	require.NoError(t, err)
	require.NoError(t, billing_setting.UpdateModelSourceRateByJSONString("7.3"))
	require.Equal(t, 6.8, info.PriceData.UpstreamCostFX)
}

// 视频计费矩阵是第四个定价源。不登记的话，只靠矩阵定价的模型会从 /v1/models
// 消失（controller/model.go:137,184），且计费入口会先于矩阵报 model_price_error。
// tiered_expr 当年登记了，这里对齐。
func TestHasModelBillingConfigRecognizesVideoMatrix(t *testing.T) {
	const m = "kling-only-matrix"
	require.False(t, HasModelBillingConfig(m), "前置：该模型没有任何 legacy 定价")

	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(
		`{"kling-only-matrix":{"mode":"per_call","per_call":{"720p":{"5":0.2}}}}`))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	require.True(t, HasModelBillingConfig(m))
}

func TestFreezeToolPricesPreservesConfiguredZeroArkPrice(t *testing.T) {
	prices, _, _, err := freezeToolPrices("doubao-test")
	if err != nil {
		t.Fatal(err)
	}
	price, ok := prices["ark_mcp"]
	if !ok {
		t.Fatal("ark_mcp missing from frozen tool prices")
	}
	if price != 0 {
		t.Fatalf("ark_mcp price=%v, want explicit zero", price)
	}
	for _, key := range []string{"ark_web_search.doubao", "ark_doubao_app.deep_chat", "ark_video_web_search"} {
		if _, ok := prices[key]; !ok {
			t.Fatalf("%s missing from frozen tool prices", key)
		}
	}
}
