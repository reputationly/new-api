package helper

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestModelPriceHelperPerImagePreConsumeWithoutLegacyPrice(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const model = "seedream-per-image-helper-test"
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(`{"seedream-per-image-helper-test":{"mode":"per_image","per_image":{"tiers":[{"max_pixels":2610000,"price":0.13},{"max_pixels":4630000,"price":0.23}],"input_image":0.05}}}`))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	ctx, _ := gin.CreateTestContext(nil)
	req := &dto.ImageRequest{
		Model: model,
		Size:  "2048x2048",
		Image: json.RawMessage(`"ref"`),
		Extra: map[string]json.RawMessage{
			"sequential_image_generation":         json.RawMessage(`"auto"`),
			"sequential_image_generation_options": json.RawMessage(`{"max_images":7}`),
		},
	}
	info := &relaycommon.RelayInfo{OriginModelName: model, UserGroup: "default", UsingGroup: "default", Request: req}
	priceData, err := ModelPriceHelper(ctx, info, 100, &types.TokenCountMeta{})
	require.NoError(t, err, "per_image 自身就是完整定价源，不能再要求 ModelPrice/ModelRatio")
	require.True(t, priceData.UsePrice)
	// 7 × 0.23 + 1 × 0.05 = 1.66 元。
	require.InDelta(t, 1.66, priceData.ModelPrice, 1e-9)
	require.Equal(t, int(1.66*common.QuotaPerYuan), priceData.QuotaToPreConsume)
	require.False(t, priceData.FreeModel)
	require.True(t, HasModelBillingConfig(model))
}

func TestModelPriceHelperPerImageLayerDefaultAndGroupRatio(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const model = "seedream-per-image-layer-test"
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(`{"seedream-per-image-layer-test":{"mode":"per_image","per_image":{"tiers":[{"max_pixels":999999999,"price":0.5}],"input_image":0.1}}}`))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	ctx, _ := gin.CreateTestContext(nil)
	req := &dto.ImageRequest{Model: model, Size: "bad-size", Image: json.RawMessage(`["a","b"]`), Extra: map[string]json.RawMessage{"layer_decomposition": json.RawMessage(`true`)}}
	info := &relaycommon.RelayInfo{OriginModelName: model, UserGroup: "default", UsingGroup: "default", Request: req}
	priceData, err := ModelPriceHelper(ctx, info, 100, &types.TokenCountMeta{})
	require.NoError(t, err)
	// layer 默认 30+1 张，无法解析的尺寸进最高档；31×0.5+2×0.1=15.7。
	require.InDelta(t, 15.7, priceData.ModelPrice, 1e-9)
	require.Equal(t, int(15.7*common.QuotaPerYuan), priceData.QuotaToPreConsume)
}

func TestModelPriceHelperPerImageAppliesGroupRatio(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const model = "seedream-per-image-group-test"
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(`{"seedream-per-image-group-test":{"mode":"per_image","per_image":{"tiers":[{"max_pixels":999999999,"price":1}],"input_image":0}}}`))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })
	savedGroup := ratio_setting.GroupRatio2JSONString()
	t.Cleanup(func() { _ = ratio_setting.UpdateGroupRatioByJSONString(savedGroup) })
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":0.5}`))

	ctx, _ := gin.CreateTestContext(nil)
	info := &relaycommon.RelayInfo{OriginModelName: model, UserGroup: "default", UsingGroup: "default", Request: &dto.ImageRequest{Model: model, Size: "1K"}}
	priceData, err := ModelPriceHelper(ctx, info, 100, &types.TokenCountMeta{})
	require.NoError(t, err)
	require.Equal(t, int(0.5*common.QuotaPerYuan), priceData.QuotaToPreConsume)
}
