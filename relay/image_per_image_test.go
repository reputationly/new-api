package relay

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const testPerImageCfg = `{"doubao-seedream-test":{"mode":"per_image","per_image":{"tiers":[{"max_pixels":2610000,"price":0.13},{"max_pixels":4630000,"price":0.23},{"max_pixels":8300000,"price":0.52}],"input_image":0.05}}}`

func perImageTestCtx(t *testing.T) (*gin.Context, *relaycommon.RelayInfo, *dto.ImageRequest) {
	t.Helper()
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(testPerImageCfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{
		OriginModelName: "doubao-seedream-test",
		PriceData:       types.PriceData{UsePrice: true, GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}, OtherRatios: map[string]float64{"n": 2}},
	}
	req := &dto.ImageRequest{Size: "2048x2048"}
	return c, info, req
}

func TestApplyPerImagePricingMixedSizesAndInputImage(t *testing.T) {
	c, info, req := perImageTestCtx(t)
	info.ImageResponseDataCaptured = true
	info.ImageResponseData = []dto.ImageData{
		{Url: "u1", Size: "2048x2048"},
		{Url: "u2", Size: "1024x1024"},
		{Url: "u3"}, // 无 size → 请求尺寸档
	}
	info.ImageResponseInputImagesSet = true
	info.ImageResponseInputImages = 1

	require.True(t, applyPerImagePricing(c, info, req))
	require.InDelta(t, 0.64, info.PriceData.ModelPrice, 1e-9)
	require.NotContains(t, info.PriceData.OtherRatios, "n")
	pi := info.ImagePerImageBilling
	require.NotNil(t, pi)
	require.Equal(t, 1, pi.InputCount)
	require.Len(t, pi.TierCounts, 2)
	require.Equal(t, 1, pi.TierCounts[0].Count)
	require.Equal(t, 2610000, pi.TierCounts[0].MaxPixels)
	require.Equal(t, 2, pi.TierCounts[1].Count)
	require.Equal(t, 4630000, pi.TierCounts[1].MaxPixels)
}

func TestApplyPerImagePricingMissingResponseAndRequestSizeUses2K(t *testing.T) {
	c, info, req := perImageTestCtx(t)
	req.Size = ""
	info.ImageResponseDataCaptured = true
	info.ImageResponseData = []dto.ImageData{{Url: "u1"}}

	require.True(t, applyPerImagePricing(c, info, req))
	require.InDelta(t, 0.23, info.PriceData.ModelPrice, 1e-9)
	require.Len(t, info.ImagePerImageBilling.TierCounts, 1)
	require.Equal(t, 4630000, info.ImagePerImageBilling.TierCounts[0].MaxPixels)
	require.InDelta(t, 0.23, info.ImagePerImageBilling.TierCounts[0].Price, 1e-9)
}

func TestApplyPerImagePricingOverTopTierUsesTopPrice(t *testing.T) {
	c, info, req := perImageTestCtx(t)
	info.ImageResponseDataCaptured = true
	info.ImageResponseData = []dto.ImageData{{Url: "u", Size: "5000x5000"}}
	require.True(t, applyPerImagePricing(c, info, req))
	require.InDelta(t, 0.52, info.PriceData.ModelPrice, 1e-9)
	require.Equal(t, 8300000, info.ImagePerImageBilling.TierCounts[0].MaxPixels)
}

func TestApplyPerImagePricingParsedZeroSuccessIsZero(t *testing.T) {
	c, info, req := perImageTestCtx(t)
	req.Image = []byte(`"ref"`)
	info.ImageResponseDataCaptured = true
	info.ImageResponseData = []dto.ImageData{{Size: "2048x2048"}, {Url: "u", Error: []byte(`{"code":"blocked"`)}}
	require.True(t, applyPerImagePricing(c, info, req))
	require.Zero(t, info.PriceData.ModelPrice)
	require.Empty(t, info.ImagePerImageBilling.TierCounts)
}

func TestApplyPerImagePricingCaptureFailedUsesGeneratedImagesFallback(t *testing.T) {
	c, info, req := perImageTestCtx(t)
	info.ImageResponseGeneratedImagesSet = true
	info.ImageResponseGeneratedImages = 3
	require.True(t, applyPerImagePricing(c, info, req))
	require.InDelta(t, 0.69, info.PriceData.ModelPrice, 1e-9)
	require.Equal(t, 3, info.ImagePerImageBilling.TierCounts[0].Count)
}

func TestApplyPerImagePricingExplicitZeroGeneratedImagesIsZero(t *testing.T) {
	c, info, req := perImageTestCtx(t)
	req.Image = []byte(`"ref"`)
	info.ImageResponseGeneratedImagesSet = true
	info.ImageResponseGeneratedImages = 0
	require.True(t, applyPerImagePricing(c, info, req))
	require.Zero(t, info.PriceData.ModelPrice)
	require.Empty(t, info.ImagePerImageBilling.TierCounts)
}

func TestApplyPerImagePricingNoEvidenceKeepsPreconsume(t *testing.T) {
	c, info, req := perImageTestCtx(t)
	// 预扣按 2 张 2K + 1 张参考图估算：0.51 元。
	info.FinalPreConsumedQuota = int(0.51 * common.QuotaPerYuan)
	info.PriceData.QuotaToPreConsume = info.FinalPreConsumedQuota
	req.Image = []byte(`"ref"`)
	require.True(t, applyPerImagePricing(c, info, req))
	require.InDelta(t, 0.51, info.PriceData.ModelPrice, 1e-9)
}

func TestApplyPerImagePricingExplicitZeroInputImagesWins(t *testing.T) {
	c, info, req := perImageTestCtx(t)
	req.Image = []byte(`"ref"`)
	info.ImageResponseDataCaptured = true
	info.ImageResponseData = []dto.ImageData{{Url: "u", Size: "1024x1024"}}
	info.ImageResponseInputImagesSet = true
	info.ImageResponseInputImages = 0
	require.True(t, applyPerImagePricing(c, info, req))
	require.InDelta(t, 0.13, info.PriceData.ModelPrice, 1e-9)
	require.Zero(t, info.ImagePerImageBilling.InputCount)
}

func TestPerImageInvisibleToTaskPricing(t *testing.T) {
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(testPerImageCfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("task_request", relaycommon.TaskSubmitReq{Size: "2048x2048"})
	info := &relaycommon.RelayInfo{OriginModelName: "doubao-seedream-test", TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	require.False(t, applyVideoPricing(c, info), "per_image 只能服务同步图片，不能进入视频任务矩阵路径")
	require.Nil(t, info.VideoBilling)
}

func TestModerationBlockedBranchUsesPerImageSettlement(t *testing.T) {
	src := readRelaySource(t, "image_handler.go")
	branch := sliceBetween(t, src,
		"if relaycommon.IsOutputModerationBlocked(c) {", "// reset status code")
	require.Contains(t, branch, "applyPerImagePricing(c, info, request)")
	require.Contains(t, branch, "appendPerImageLogContent")
}

func TestAppendPerImageLogContentReadablePixelRanges(t *testing.T) {
	c, info, req := perImageTestCtx(t)
	info.ImageResponseDataCaptured = true
	info.ImageResponseData = []dto.ImageData{
		{Url: "u1", Size: "2048x2048"},
		{Url: "u2", Size: "1024x1024"},
	}
	info.ImageResponseInputImagesSet = true
	info.ImageResponseInputImages = 1
	require.True(t, applyPerImagePricing(c, info, req))

	lines := appendPerImageLogContent(nil, info)
	require.Len(t, lines, 1)
	require.Equal(t, "按张计费：≤261万像素 1 张 × ¥0.13，>261万 ~ ≤463万像素 1 张 × ¥0.23，参考图 1 张 × ¥0.05", lines[0])
}
