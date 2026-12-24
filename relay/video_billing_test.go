package relay

import (
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const videoMatrixCfg = `{
  "doubao-seedance-2-0-260128": {
    "mode": "token",
    "token": {
      "720p":  { "with_video": 4.6027, "without_video": 7.5616 },
      "1080p": { "with_video": 5.0959, "without_video": 8.3836 }
    },
    "estimate": {"enabled": true, "max_output_seconds": 30, "max_reference_video_seconds": 30, "pixel_profile": "seedance_2_5"}
  },
  "kling-v2-master": {
    "mode": "per_call",
    "per_call": { "720p": { "5": 0.2, "10": 0.4 } }
  },
  "ltx2.5": {
    "mode": "per_second",
    "per_second": { "544p": 0.01, "1080p": 0.05, "2k": 0.1 }
  },
  "magi-2": {
    "mode": "per_second",
    "per_second": { "*": 0.5 }
  }
}`

func videoPricingCtx(t *testing.T, model string, req relaycommon.TaskSubmitReq) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(videoMatrixCfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("task_request", req)

	info := &relaycommon.RelayInfo{OriginModelName: model}
	info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	info.PriceData = types.PriceData{
		GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1},
	}
	return c, info
}

func TestApplyVideoPricing_TokenModeFreezesUnitPrice(t *testing.T) {
	c, info := videoPricingCtx(t, "doubao-seedance-2-0-260128",
		relaycommon.TaskSubmitReq{Size: "1920x1080"})

	require.True(t, applyVideoPricing(c, info))
	require.NotNil(t, info.VideoBilling)
	require.Equal(t, ratio_setting.VideoPriceModeToken, info.VideoBilling.Mode)
	require.Equal(t, "1080p", info.VideoBilling.Resolution)
	require.False(t, info.VideoBilling.HasVideoInput)
	require.InDelta(t, 8.3836, info.VideoBilling.UnitPrice, 1e-9)
}

// UsePrice 若为 true，controller 会把 PerCallBilling 也置为 true，
// 轮询期的 settleTaskBillingOnComplete 第 0 步就会跳过全部差额结算——
// 结果是 720p 与 1080p 收一样的钱。这条断言守住那道门。
func TestApplyVideoPricingFreezesConvertedTokenMatrix(t *testing.T) {
	c, info := videoPricingCtx(t, "doubao-seedance-2-0-260128", relaycommon.TaskSubmitReq{})
	entry, ok := ratio_setting.GetVideoPricing(info.OriginModelName)
	require.True(t, ok)
	info.VideoPricingAtSubmit = &entry
	info.PriceData.PricingCurrency = "USD"
	info.PriceData.ModelSourceRate = 6.8
	require.True(t, applyVideoPricing(c, info))
	require.NotNil(t, info.VideoBilling)
	original, hit := entry.LookupToken("720p", false)
	require.True(t, hit)
	converted, hit := info.VideoBilling.TokenPrices.LookupToken("720p", false)
	require.True(t, hit)
	require.InDelta(t, original*6.8, converted, 1e-9)
}

func TestApplyVideoPricing_TokenModeForcesUsePriceOff(t *testing.T) {
	c, info := videoPricingCtx(t, "doubao-seedance-2-0-260128",
		relaycommon.TaskSubmitReq{Size: "720p"})
	info.PriceData.UsePrice = true // 模型配的是「固定价格」

	require.True(t, applyVideoPricing(c, info))
	require.False(t, info.PriceData.UsePrice)
}

func TestApplyVideoPricing_HasVideoInputPicksCheaperColumn(t *testing.T) {
	c, info := videoPricingCtx(t, "doubao-seedance-2-0-260128", relaycommon.TaskSubmitReq{
		Size:     "720p",
		Metadata: map[string]any{"reference_videos": []any{"https://a/v.mp4"}},
	})

	require.True(t, applyVideoPricing(c, info))
	require.True(t, info.VideoBilling.HasVideoInput)
	require.InDelta(t, 4.6027, info.VideoBilling.UnitPrice, 1e-9)
}

func TestApplyVideoPricing_PerCallSetsFinalQuota(t *testing.T) {
	c, info := videoPricingCtx(t, "kling-v2-master",
		relaycommon.TaskSubmitReq{Size: "720p", Duration: 10})

	require.True(t, applyVideoPricing(c, info))
	require.True(t, info.PriceData.UsePrice)
	require.InDelta(t, 0.4, info.PriceData.ModelPrice, 1e-9)
	require.Equal(t, int(0.4*common.QuotaPerYuan), info.PriceData.Quota)
}

func TestApplyVideoPricing_PerCallScalesByGroupRatio(t *testing.T) {
	c, info := videoPricingCtx(t, "kling-v2-master",
		relaycommon.TaskSubmitReq{Size: "720p", Duration: 5})
	info.PriceData.GroupRatioInfo.GroupRatio = 0.5

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, int(0.2*common.QuotaPerYuan*0.5), info.PriceData.Quota)
}

// 客户端只给 seconds 时，kling 等按次渠道上游会用自己的默认值（5 秒），
// 按 seconds 查表就会「按 10 秒收费、只出 5 秒」。必须未命中而不是照 10 秒收。
func TestApplyVideoPricing_PerCallIgnoresSecondsField(t *testing.T) {
	c, info := videoPricingCtx(t, "kling-v2-master",
		relaycommon.TaskSubmitReq{Size: "720p", Seconds: "10"})

	require.False(t, applyVideoPricing(c, info))
	require.Nil(t, info.VideoBilling)
	require.False(t, info.PriceData.UsePrice)
}

// seconds 与 duration 都给时，以上游真正读的 duration 为准。
func TestApplyVideoPricing_PerCallPrefersDurationOverSeconds(t *testing.T) {
	c, info := videoPricingCtx(t, "kling-v2-master",
		relaycommon.TaskSubmitReq{Size: "720p", Seconds: "10", Duration: 5})

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, 5, info.VideoBilling.Seconds)
	require.InDelta(t, 0.2, info.PriceData.ModelPrice, 1e-9)
}

// ModelPriceHelperPerCall 会在旧的 ModelPrice/ModelRatio 为 0 时置 FreeModel=true，
// 而 relay_task.go 拿它当预扣闸。矩阵命中即单价 > 0，必须把这个标志推翻——
// 不推翻的话 per_call 会「跳过预扣 + 结算早退」变成永久免费，
// token 会「跳过预扣但照常补扣」造成透支。
func TestApplyVideoPricing_RecomputesFreeModel(t *testing.T) {
	for _, mode := range []struct {
		name  string
		model string
		req   relaycommon.TaskSubmitReq
	}{
		{"token", "doubao-seedance-2-0-260128", relaycommon.TaskSubmitReq{Size: "720p"}},
		{"per_call", "kling-v2-master", relaycommon.TaskSubmitReq{Size: "720p", Duration: 5}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			c, info := videoPricingCtx(t, mode.model, mode.req)
			info.PriceData.FreeModel = true // 旧价格为 0 时 ModelPriceHelperPerCall 的结论

			require.True(t, applyVideoPricing(c, info))
			require.False(t, info.PriceData.FreeModel, "矩阵有正价，这一单不该被当成免费")
		})
	}
}

// 分组倍率为 0 是真免费，矩阵不该把它翻成收费。
func TestApplyVideoPricing_ZeroGroupRatioStaysFree(t *testing.T) {
	c, info := videoPricingCtx(t, "doubao-seedance-2-0-260128",
		relaycommon.TaskSubmitReq{Size: "720p"})
	info.PriceData.GroupRatioInfo.GroupRatio = 0

	require.True(t, applyVideoPricing(c, info))
	require.True(t, info.PriceData.FreeModel)
}

// 按次矩阵的格子里就是终价，不该逼运营再补一个假的 legacy ModelPrice；
// token 模式则仍需 ModelRatio 当预扣锚点，不能放行。
func TestVideoPerCallPriceable(t *testing.T) {
	cases := []struct {
		name  string
		model string
		req   relaycommon.TaskSubmitReq
		want  bool
	}{
		{"按次命中", "kling-v2-master", relaycommon.TaskSubmitReq{Size: "720p", Duration: 5}, true},
		{"按次缺该秒数", "kling-v2-master", relaycommon.TaskSubmitReq{Size: "720p", Duration: 7}, false},
		{"按次缺 duration", "kling-v2-master", relaycommon.TaskSubmitReq{Size: "720p"}, false},
		{"token 模式不放行", "doubao-seedance-2-0-260128", relaycommon.TaskSubmitReq{Size: "720p"}, false},
		{"未配矩阵", "sora-2", relaycommon.TaskSubmitReq{Size: "720p", Duration: 5}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, info := videoPricingCtx(t, tc.model, tc.req)
			require.Equal(t, tc.want, videoPerCallPriceable(c, info))
		})
	}
}

func TestVideoPerCallPriceable_NilSafe(t *testing.T) {
	c, _ := videoPricingCtx(t, "kling-v2-master", relaycommon.TaskSubmitReq{})
	require.False(t, videoPerCallPriceable(c, nil))
}

// 未命中一律返回 false，调用方据此走改造前的 EstimateBilling 路径——
// 改动因此是惰性的：没配的模型行为一个字节不变。
func TestApplyVideoPricing_Misses(t *testing.T) {
	cases := []struct {
		name  string
		model string
		req   relaycommon.TaskSubmitReq
	}{
		{"模型未配置", "sora-2", relaycommon.TaskSubmitReq{Size: "720p"}},
		{"按次表缺该秒数", "kling-v2-master", relaycommon.TaskSubmitReq{Size: "720p", Duration: 7}},
		{"按次缺 duration", "kling-v2-master", relaycommon.TaskSubmitReq{Size: "720p"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, info := videoPricingCtx(t, tc.model, tc.req)
			require.False(t, applyVideoPricing(c, info))
			require.Nil(t, info.VideoBilling)
		})
	}
}

// token 模式查不到单价时仍要冻结 Mode——它是「上游返回用量计费」的判据。
//
// 图生视频、参考生视频按设计不下发 size（画幅跟随输入图），供应商的 resolution
// 本就是可选参数、ratio=adaptive 时画幅跟随输入、draft 还会强制 480p。显式估算
// 已给出完整预扣时不再回退旧锚点，结算仍按上游回执补查单价。
func TestApplyVideoPricing_TokenModeFreezesWithoutResolution(t *testing.T) {
	cases := map[string]relaycommon.TaskSubmitReq{
		"不下发 size（图生视频）": {},
		"只有宽高比":          {Size: "16:9"},
		"档位未配价":          {Size: "4k"},
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			c, info := videoPricingCtx(t, "doubao-seedance-2-0-260128", req)

			require.True(t, applyVideoPricing(c, info), "显式估算已经是完整预扣，不能再走 OtherRatios")

			require.NotNil(t, info.VideoBilling, "必须冻结，否则延迟记账不生效")
			require.Equal(t, ratio_setting.VideoPriceModeToken, info.VideoBilling.Mode)
			require.Zero(t, info.VideoBilling.UnitPrice, "单价留 0，由结算侧按回执补查")
		})
	}
}

// 参考生视频带参考视频时，冻结的 has_video_input 必须为真——结算侧靠它选
// with_video 那一列。判据与豆包适配器拼 video_url 的键完全同源。
func TestApplyVideoPricing_TokenModeFreezesVideoInputWithoutResolution(t *testing.T) {
	c, info := videoPricingCtx(t, "doubao-seedance-2-0-260128", relaycommon.TaskSubmitReq{
		Metadata: map[string]any{"reference_videos": []any{"https://a/v.mp4"}},
	})

	require.True(t, applyVideoPricing(c, info))
	require.NotNil(t, info.VideoBilling)
	require.True(t, info.VideoBilling.HasVideoInput)
}

func TestApplyVideoPricing_NoTaskRequestIsSafe(t *testing.T) {
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(videoMatrixCfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{OriginModelName: "doubao-seedance-2-0-260128"}
	info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}

	require.False(t, applyVideoPricing(c, info))
	require.False(t, applyVideoPricing(c, nil))
}

// ── per_second ────────────────────────────────────────────────────────────
//
// 时长连续的自建模型（minimax-h3 4~15 秒、LTX-2.5 1080p 到 17.7 秒）用这条路。
// 结算口径与 per_call 完全一致：提交时定死终价，轮询期不差额结算。

func TestApplyVideoPricing_PerSecondMultipliesByDuration(t *testing.T) {
	c, info := videoPricingCtx(t, "ltx2.5",
		relaycommon.TaskSubmitReq{Size: "1080P", Duration: 12})

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, ratio_setting.VideoPriceModePerSecond, info.VideoBilling.Mode)
	require.Equal(t, "1080p", info.VideoBilling.Resolution)
	require.Equal(t, 12, info.VideoBilling.Seconds)
	// UnitPrice 冻的是**每秒单价**，不是总价——日志与对账靠 unit_price × seconds 反算
	require.InDelta(t, 0.05, info.VideoBilling.UnitPrice, 1e-9)

	require.True(t, info.PriceData.UsePrice)
	require.InDelta(t, 0.05*12, info.PriceData.ModelPrice, 1e-9)
	require.Equal(t, int(0.05*12*common.QuotaPerYuan), info.PriceData.Quota)
}

// 同一分辨率下时长翻倍，价格必须跟着翻倍——这正是改造前做不到的：
// 无论 4 秒还是 15 秒都收固定的 model_price。
func TestApplyVideoPricing_PerSecondScalesWithDuration(t *testing.T) {
	quotaFor := func(sec int) int {
		c, info := videoPricingCtx(t, "ltx2.5",
			relaycommon.TaskSubmitReq{Size: "1080p", Duration: sec})
		require.True(t, applyVideoPricing(c, info))
		return info.PriceData.Quota
	}
	require.Equal(t, 2*quotaFor(5), quotaFor(10))
}

// 2K 是 LTX 最贵的档，也是 VideoResolutionTier 的档位正则曾经漏掉的那个。
// 漏掉时返回空行名 → 未命中 → 静默回退固定单价，最贵的档反而收得最少。
func TestApplyVideoPricing_PerSecond2KResolves(t *testing.T) {
	c, info := videoPricingCtx(t, "ltx2.5",
		relaycommon.TaskSubmitReq{Size: "2K", Duration: 10})

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, "2k", info.VideoBilling.Resolution)
	require.InDelta(t, 0.1*10, info.PriceData.ModelPrice, 1e-9)
}

func TestApplyVideoPricing_PerSecondScalesByGroupRatio(t *testing.T) {
	c, info := videoPricingCtx(t, "ltx2.5",
		relaycommon.TaskSubmitReq{Size: "544p", Duration: 8})
	info.PriceData.GroupRatioInfo.GroupRatio = 0.5

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, int(0.01*8*common.QuotaPerYuan*0.5), info.PriceData.Quota)
}

// 秒数缺失时不能按 0 秒算出 0 元——那等于白送。必须未命中、回退旧路径。
func TestApplyVideoPricing_PerSecondMissingDurationMisses(t *testing.T) {
	for _, req := range []relaycommon.TaskSubmitReq{
		{Size: "1080p"},               // 没给 duration
		{Size: "1080p", Duration: 0},  // 显式 0
		{Size: "1080p", Seconds: "8"}, // 只给 seconds：上游读的是 duration，会按默认时长出片
		{Size: "720p", Duration: 8},   // 未配的档位不回退到相邻档
		{Size: "16:9", Duration: 8},   // 比例形态不含分辨率信息
	} {
		c, info := videoPricingCtx(t, "ltx2.5", req)
		require.Falsef(t, applyVideoPricing(c, info), "req=%+v", req)
		require.Zerof(t, info.PriceData.Quota, "req=%+v", req)
	}
}

// per_second 必须和 per_call 一样能脱离 legacy 价格独立定价，
// 否则模型没配 model_price 时 RelayTaskSubmit 会以「未配置价格」拒掉。
func TestVideoPerCallPriceable_PerSecond(t *testing.T) {
	c, info := videoPricingCtx(t, "ltx2.5",
		relaycommon.TaskSubmitReq{Size: "1080p", Duration: 6})
	require.True(t, videoPerCallPriceable(c, info))

	c, info = videoPricingCtx(t, "ltx2.5", relaycommon.TaskSubmitReq{Size: "1080p"})
	require.False(t, videoPerCallPriceable(c, info), "秒数缺失时不能放行")
}

// 免费分组仍然免费——FreeModel 只取决于分组倍率，与矩阵是否命中无关。
func TestApplyVideoPricing_PerSecondZeroGroupRatioStaysFree(t *testing.T) {
	c, info := videoPricingCtx(t, "ltx2.5",
		relaycommon.TaskSubmitReq{Size: "1080p", Duration: 10})
	info.PriceData.GroupRatioInfo.GroupRatio = 0

	require.True(t, applyVideoPricing(c, info))
	require.True(t, info.PriceData.FreeModel)
	require.Zero(t, info.PriceData.Quota)
}

// ── D：秒数的渠道分叉 ──────────────────────────────────────────────────
//
// gpustackplus（自建：LTX-2.5 / MiniMax-H3 / wan2.2 系列）在 adaptor.go:513-517
// 明确把 Seconds 当 Duration 的回落，而 kling/vidu/jimeng 完全忽略 Seconds。
// 计费侧只认 Duration 的话，自建模型会「引擎按 10 秒出片、计费拿到 0 秒、
// 矩阵未命中、按固定价收」——时长越长亏越多。
//
// 判据必须是渠道而不是模型名或引擎族：wan2.2 系列同样走 gpustackplus 的回落，
// 但它没有声明 engine（isMiniMaxH3 / isLTX25 都不命中），按引擎族白名单会漏掉它。

func videoPricingCtxOnPlatform(t *testing.T, channelType int, model string, req relaycommon.TaskSubmitReq) (*gin.Context, *relaycommon.RelayInfo) {
	t.Helper()
	c, info := videoPricingCtx(t, model, req)
	c.Set("channel_type", channelType)
	return c, info
}

func TestApplyVideoPricing_PerSecondHonorsSecondsOnSelfHosted(t *testing.T) {
	c, info := videoPricingCtxOnPlatform(t, constant.ChannelTypeGPUStackPlus, "ltx2.5",
		relaycommon.TaskSubmitReq{Size: "1080p", Seconds: "10"})

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, 10, info.VideoBilling.Seconds)
	require.InDelta(t, 0.05*10, info.PriceData.ModelPrice, 1e-9)
}

// 同一份请求换个渠道就必须落空——kling 上游按自己的默认 5 秒出片，
// 认了 Seconds 就是按 10 秒收、只出 5 秒。
func TestApplyVideoPricing_PerCallIgnoresSecondsOnThirdParty(t *testing.T) {
	c, info := videoPricingCtxOnPlatform(t, constant.ChannelTypeKling, "kling-v2-master",
		relaycommon.TaskSubmitReq{Size: "720p", Seconds: "10"})

	require.False(t, applyVideoPricing(c, info))
	require.Zero(t, info.PriceData.Quota)
}

// Duration 永远优先，与渠道无关
func TestApplyVideoPricing_DurationBeatsSecondsEverywhere(t *testing.T) {
	for _, ch := range []int{constant.ChannelTypeGPUStackPlus, constant.ChannelTypeKling} {
		c, info := videoPricingCtxOnPlatform(t, ch, "ltx2.5",
			relaycommon.TaskSubmitReq{Size: "1080p", Duration: 6, Seconds: "20"})
		require.Truef(t, applyVideoPricing(c, info), "channelType=%d", ch)
		require.Equalf(t, 6, info.VideoBilling.Seconds, "channelType=%d", ch)
	}
}

// 渠道未知时退回保守口径：宁可未命中走旧路径，也不冒多收的风险
func TestApplyVideoPricing_PerSecondUnknownPlatformStaysConservative(t *testing.T) {
	c, info := videoPricingCtx(t, "ltx2.5",
		relaycommon.TaskSubmitReq{Size: "1080p", Seconds: "10"})
	require.False(t, applyVideoPricing(c, info))
}

// videoPerCallPriceable 与 applyVideoPricing 必须用同一套秒数口径，
// 否则会「放行了预扣闸却定不出价」。
func TestVideoPerCallPriceable_SecondsMatchesApply(t *testing.T) {
	c, info := videoPricingCtxOnPlatform(t, constant.ChannelTypeGPUStackPlus, "ltx2.5",
		relaycommon.TaskSubmitReq{Size: "1080p", Seconds: "10"})
	require.True(t, videoPerCallPriceable(c, info))

	c, info = videoPricingCtxOnPlatform(t, constant.ChannelTypeKling, "ltx2.5",
		relaycommon.TaskSubmitReq{Size: "1080p", Seconds: "10"})
	require.False(t, videoPerCallPriceable(c, info))
}

// 按次视频：矩阵单价（¥/次）× QuotaPerYuan 会落在 N−ε 上
// （¥0.0099999999 × 10⁹ = 9,999,999.9），截断会少收 1 quota。
func TestApplyVideoPricing_PerCallRoundsUp(t *testing.T) {
	const cfg = `{"rounding-video":{"mode":"per_call","per_call":{"720p":{"5":0.0099999999}}}}`
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("task_request", relaycommon.TaskSubmitReq{Size: "720p", Duration: 5})

	info := &relaycommon.RelayInfo{OriginModelName: "rounding-video"}
	info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	info.PriceData = types.PriceData{GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, 10_000_000, info.PriceData.Quota, "¥0.0099999999 应四舍五入为 10,000,000 quota")
}

// 客户端不传 size/分辨率时，per_second 要用配置的 "*" 兜底行，而不是整单退回固定价。
//
// 回归的是实测账：h3-fl2va 配了 per_second（"*": 0.5/s），但请求不带分辨率时
// LookupPerSecond 直接判未命中 → 退回 model_price 3/次 → 同一单 2 s 被按默认
// 8.7 s 档的固定价收 ¥1.2，而按秒应是 0.5 × 2 × 0.4 = ¥0.4。
func TestApplyVideoPricing_PerSecondFallsBackToStarRow(t *testing.T) {
	cfg := `{"h3-test": {"mode": "per_second", "per_second": {"*": 0.5, "1080p": 0.8}}}`
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat", Duration: 2})

	info := &relaycommon.RelayInfo{OriginModelName: "h3-test"}
	info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	info.PriceData = types.PriceData{GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 0.4}}

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, ratio_setting.VideoPriceModePerSecond, info.VideoBilling.Mode)
	require.Equal(t, ratio_setting.VideoPriceRowFallback, info.VideoBilling.Resolution,
		"取的是兜底档，日志要能看出来")
	require.InDelta(t, 0.5, info.VideoBilling.UnitPrice, 1e-9)
	require.Equal(t, int(0.5*2*common.QuotaPerYuan*0.4), info.PriceData.Quota)
}

// 没配 "*" 行时仍要未命中并回退旧路径——兜底不是「猜一个价」。
func TestApplyVideoPricing_PerSecondWithoutStarRowStillMisses(t *testing.T) {
	c, info := videoPricingCtx(t, "ltx2.5",
		relaycommon.TaskSubmitReq{Prompt: "a cat", Duration: 2})

	require.False(t, applyVideoPricing(c, info))
	require.Zero(t, info.PriceData.Quota)
}

// per_call 表配了 "*" 行时，客户端不传 size 也要按该行 × 秒数计价。
//
// 与 per_second 同一个缺口：空行名此前直接判未命中，整单退回固定价——按次表里
// 「分辨率 × 秒数」两个维度一起丢掉。
func TestApplyVideoPricing_PerCallFallsBackToStarRow(t *testing.T) {
	cfg := `{"kling-star": {"mode": "per_call", "per_call": {"*": {"5": 0.2, "10": 0.4}}}}`
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("task_request", relaycommon.TaskSubmitReq{Prompt: "a cat", Duration: 10})

	info := &relaycommon.RelayInfo{OriginModelName: "kling-star"}
	info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	info.PriceData = types.PriceData{GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 0.5}}

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, ratio_setting.VideoPriceModePerCall, info.VideoBilling.Mode)
	require.Equal(t, ratio_setting.VideoPriceRowFallback, info.VideoBilling.Resolution)
	require.InDelta(t, 0.4, info.VideoBilling.UnitPrice, 1e-9)
	require.Equal(t, int(0.4*common.QuotaPerYuan*0.5), info.PriceData.Quota)
}

// 超分（relayvsr 那种「输出时长 = 输入时长、画幅非入参」的玩法）：只要运营配了
// per_second 行，秒数由输入文件探测、行名走兜底行，提交时就能按秒定价。
//
// 这条测试是「配置一填就生效」的证据：此前 relayvsr 只能按次收 ¥3，60 秒的片子与
// 2 秒同价，长片必亏。
func TestApplyVideoPricing_SRPerSecondFromProbedInput(t *testing.T) {
	cfg := `{"relayvsr": {"mode": "per_second", "per_second": {"*": 0.2}}}`
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	const userID = 42
	root := withNFSRoot(t)
	path := filepath.Join(root, "sr-x", "2026", "09", "06", "42", "src.mp4")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, mp4Bytes(25, 200), 0o644)) // 8 秒

	c := probeCtx(t, userID)
	c.Set("task_request", *srReq(path))
	info := &relaycommon.RelayInfo{OriginModelName: "relayvsr"}
	info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	info.PriceData = types.PriceData{GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}

	require.True(t, applyVideoPricing(c, info), "超分必须能按探测到的输入时长定价")
	require.Equal(t, 8, info.VideoBilling.Seconds)
	require.InDelta(t, 0.2, info.VideoBilling.UnitPrice, 1e-9)
	require.Equal(t, int(0.2*8*common.QuotaPerYuan), info.PriceData.Quota)
}

// 超分段按输入的**真实**时长计费，不能用向上取整后的秒数。
//
// 回归实测：H3 生成段 5 s 请求出来是 5.167 s 的片子，超分段的输入就是它；
// 探测内部为列名取整成 6 s 后，按秒单价乘的就是 6 s —— 比交付的片子多收一成六。
func TestApplyVideoPricing_SRPerSecondUsesExactProbedSeconds(t *testing.T) {
	cfg := `{"relayvsr": {"mode": "per_second", "per_second": {"2k": 0.2, "*": 0.2}}}`
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	const userID = 42
	root := withNFSRoot(t)
	path := filepath.Join(root, "sr-x", "2026", "09", "06", "42", "src.mp4")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	// 124 帧 / 24 fps = 5.1667 s（H3 5 s 请求的交付时长）
	require.NoError(t, os.WriteFile(path, mp4Bytes(24, 124), 0o644))

	c := probeCtx(t, userID)
	c.Set("task_request", *srReq(path))
	info := &relaycommon.RelayInfo{OriginModelName: "relayvsr"}
	info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
	info.PriceData = types.PriceData{GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, 6, info.VideoBilling.Seconds, "列名仍用取整值")
	require.InDelta(t, 5.167, info.VideoBilling.DeliveredSeconds, 1e-9, "计费乘数是精确秒数")
	require.Equal(t, int(math.Round(0.2*5.167*common.QuotaPerYuan)), info.PriceData.Quota)
}

func seedancePreconsumeInfo(model string) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		OriginModelName: model,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeVolcEngine},
	}
}

func seedance25Estimate() *ratio_setting.TokenEstimate {
	return &ratio_setting.TokenEstimate{Enabled: true, MaxOutputSeconds: 30, MaxReferenceVideoSeconds: 30, PixelProfile: ratio_setting.TokenEstimatePixelSeedance25}
}

func seedance26Estimate() *ratio_setting.TokenEstimate {
	return &ratio_setting.TokenEstimate{Enabled: true, MaxOutputSeconds: 30, MaxReferenceVideoSeconds: 30, PixelProfile: ratio_setting.TokenEstimatePixelSeedance26}
}

func seedance26FlashEstimate() *ratio_setting.TokenEstimate {
	return &ratio_setting.TokenEstimate{Enabled: true, MaxOutputSeconds: 30, MaxReferenceVideoSeconds: 30, PixelProfile: ratio_setting.TokenEstimatePixelSeedance26Flash}
}

// Seedance 2.6 的像素表取自数据宝接口文档第 06 节。
func TestArkSeedance26PixelProfile(t *testing.T) {
	cases := []struct {
		resolution, ratio string
		w, h              int
	}{
		{"720p", "16:9", 1280, 720},
		{"720p", "4:3", 1112, 834},
		{"720p", "21:9", 1470, 630},
		{"1080p", "4:3", 1664, 1248},
		{"4k", "9:16", 2160, 3840},
		{"4k", "21:9", 4398, 1886},
	}
	for _, tc := range cases {
		w, h, ok := seedancePixelCell(ratio_setting.TokenEstimatePixelSeedance26, tc.resolution, tc.ratio)
		require.True(t, ok, "%s %s", tc.resolution, tc.ratio)
		require.Equal(t, tc.w, w)
		require.Equal(t, tc.h, h)
	}
	// 2.6 没有 480p 档位（文档第 01/02 节）。
	_, _, ok := seedancePixelCell(ratio_setting.TokenEstimatePixelSeedance26, "480p", "16:9")
	require.False(t, ok)

	tokens := seedanceEstimateTokens(nil, &relaycommon.TaskSubmitReq{
		Duration: 5,
		Metadata: map[string]any{"ratio": "16:9"},
	}, seedance26Estimate(), "720p", false)
	require.Equal(t, int64(108000), tokens)
}

func TestArkSeedance26FlashPixelProfile(t *testing.T) {
	cases := []struct {
		resolution, ratio string
		w, h              int
	}{
		{"480p", "16:9", 854, 480},
		{"480p", "21:9", 992, 432},
		{"720p", "4:3", 1112, 834},
		{"1080p", "1:1", 1440, 1440},
		{"1080p", "21:9", 2206, 946},
	}
	for _, tc := range cases {
		w, h, ok := seedancePixelCell(ratio_setting.TokenEstimatePixelSeedance26Flash, tc.resolution, tc.ratio)
		require.True(t, ok, "%s %s", tc.resolution, tc.ratio)
		require.Equal(t, tc.w, w)
		require.Equal(t, tc.h, h)
	}
	// 2.6 Flash 没有 4k 档位（官方像素表注明 2.6-flash 不支持 4k）。
	_, _, ok := seedancePixelCell(ratio_setting.TokenEstimatePixelSeedance26Flash, "4k", "16:9")
	require.False(t, ok)

	tokens := seedanceEstimateTokens(nil, &relaycommon.TaskSubmitReq{
		Duration: 5,
		Metadata: map[string]any{"ratio": "16:9"},
	}, seedance26FlashEstimate(), "480p", false)
	require.Equal(t, int64(48038), tokens)
	tokens = seedanceEstimateTokens(nil, &relaycommon.TaskSubmitReq{
		Duration: 5,
		Metadata: map[string]any{"ratio": "16:9"},
	}, seedance26FlashEstimate(), "1080p", false)
	require.Equal(t, int64(243000), tokens)
}

func TestArkSeedanceEstimateTokensOfficialShape(t *testing.T) {
	tokens := seedanceEstimateTokens(nil, &relaycommon.TaskSubmitReq{
		Duration: 5,
		Metadata: map[string]any{"ratio": "16:9"},
	}, seedance25Estimate(), "720p", false)
	require.Equal(t, int64(108000), tokens)
	require.InDelta(t, 7.56, float64(tokens)/1e6*70, 1e-9)

	// 2.5 的 480p 16:9 是 854×480（5s=48000 tokens, ¥3.36）；本表取 2.0/2.5 并集后更大的 864×496。
	official480Tokens := math.Ceil(5 * 854 * 480 * 24 / 1024.0)
	require.Equal(t, 48038.0, official480Tokens)
	require.InDelta(t, 3.36, official480Tokens/1e6*70, 0.003)
	tokens = seedanceEstimateTokens(nil, &relaycommon.TaskSubmitReq{
		Duration: 5,
		Metadata: map[string]any{"ratio": "16:9"},
	}, seedance25Estimate(), "480p", false)
	require.Equal(t, int64(48038), tokens)
}

func TestArkSeedanceEstimateTokensFallbacks(t *testing.T) {
	// adaptive/缺失比例取该分辨率最大面积；720p 最大为 4:3 1112×834。
	tokens := seedanceEstimateTokens(nil, &relaycommon.TaskSubmitReq{
		Duration: 5,
		Metadata: map[string]any{"ratio": "adaptive"},
	}, seedance25Estimate(), "720p", false)
	require.Equal(t, int64(math.Ceil(5.0*1112*834*24/1024)), tokens)

	// duration=-1/缺失按 2.5 的模型上限 30s；空 resolution 按 Ark 默认 720p；draft 强制 480p。
	tokens = seedanceEstimateTokens(nil, &relaycommon.TaskSubmitReq{
		Duration: -1,
		Metadata: map[string]any{"ratio": "16:9"},
	}, seedance25Estimate(), "", false)
	require.Equal(t, int64(math.Ceil(30.0*1280*720*24/1024)), tokens)
	tokens = seedanceEstimateTokens(nil, &relaycommon.TaskSubmitReq{
		Duration: 5,
		Metadata: map[string]any{"ratio": "16:9", "draft": true},
	}, seedance25Estimate(), "1080p", false)
	require.Equal(t, int64(48038), tokens)

	// 参考视频无法探测时，整段参考视频时长按 2.5 的上限 30s 兜底。
	tokens = seedanceEstimateTokens(nil, &relaycommon.TaskSubmitReq{
		Duration: 4,
		Metadata: map[string]any{"ratio": "16:9", "reference_videos": []any{"https://invalid.example/no.mp4"}},
	}, seedance25Estimate(), "480p", true)
	require.Equal(t, int64(math.Ceil(34.0*854*480*24/1024)), tokens)
}

func TestApplyVideoPricingArkSeedancePreconsumeQuota(t *testing.T) {
	c, info := videoPricingCtx(t, "doubao-seedance-2-0-260128",
		relaycommon.TaskSubmitReq{Size: "1280x720", Duration: 5, Metadata: map[string]any{"ratio": "16:9"}})
	info.ChannelMeta = &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeVolcEngine}
	info.PriceData.GroupRatioInfo.GroupRatio = 1

	require.True(t, applyVideoPricing(c, info))
	require.Equal(t, int64(108000), info.VideoBilling.PreconsumeTokensEst)
	expected := int(math.Round(108000.0 / 1e6 * 7.5616 * common.QuotaPerYuan))
	require.Equal(t, expected, info.PriceData.Quota)
}

func TestApplyVideoPricingEstimateAbsentKeepsLegacyAnchor(t *testing.T) {
	for _, estimateJSON := range []string{"", `,"estimate":{"enabled":false}`} {
		cfg := `{"m":{"mode":"token","token":{"720p":{"without_video":1}}` + estimateJSON + `}}`
		require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
		gin.SetMode(gin.TestMode)
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("task_request", relaycommon.TaskSubmitReq{Size: "1280x720", Duration: 5})
		info := &relaycommon.RelayInfo{OriginModelName: "m", TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
		info.PriceData = types.PriceData{GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}, Quota: 123456}
		require.True(t, applyVideoPricing(c, info))
		require.Equal(t, 123456, info.PriceData.Quota)
		require.Zero(t, info.VideoBilling.PreconsumeTokensEst)
	}
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })
}

func TestApplyVideoPricingSeedanceEstimateMatrixMissSkipsVideoInputRatio(t *testing.T) {
	cfg := `{"seedance20-miss":{"mode":"token","token":{"720p":{"with_video":4.6027}},"estimate":{"enabled":true,"max_output_seconds":15,"max_reference_video_seconds":15,"pixel_profile":"seedance_2_0"}}}`
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("task_request", relaycommon.TaskSubmitReq{
		Size:     "1920x1080", // 矩阵只配 720p，提交时必定 miss，结算再由上游回执补查。
		Duration: 4,
		Metadata: map[string]any{
			"ratio":            "16:9",
			"reference_videos": []any{"https://invalid.example/no.mp4"},
		},
	})
	info := &relaycommon.RelayInfo{OriginModelName: "seedance20-miss", TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	info.PriceData = types.PriceData{GroupRatioInfo: types.GroupRatioInfo{GroupRatio: 1}}

	require.True(t, applyVideoPricing(c, info), "显式估算后必须跳过适配器 EstimateBilling/OtherRatios")
	require.NotNil(t, info.VideoBilling)
	require.Zero(t, info.VideoBilling.UnitPrice, "单价仍留给结算侧按上游分辨率补查")
	expectedTokens := int64(math.Ceil((4.0 + 15.0) * 1920 * 1080 * 24 / 1024))
	require.Equal(t, expectedTokens, info.VideoBilling.PreconsumeTokensEst)
	expectedQuota := int(math.Round(float64(expectedTokens) / 1e6 * 4.6027 * common.QuotaPerYuan))
	require.Equal(t, expectedQuota, info.PriceData.Quota, "预扣就是估算本身，不能再乘 video_input≈0.607")
	require.False(t, info.PriceData.UsePrice)
}

// magi-2 的供应商价目表是「每秒 0.5 元」，且只按请求时长计费。这里同时守住三件事：
// 按秒单价来自矩阵、秒数取请求里的 duration、最终额度 = 单价 × 秒数（不再按 token 折算）。
func TestApplyVideoPricing_MagiPerSecondUsesRequestDuration(t *testing.T) {
	c, info := videoPricingCtx(t, "magi-2", relaycommon.TaskSubmitReq{Duration: 6})

	require.True(t, applyVideoPricing(c, info))
	require.True(t, info.PriceData.UsePrice)
	require.NotNil(t, info.VideoBilling)
	require.Equal(t, ratio_setting.VideoPriceModePerSecond, info.VideoBilling.Mode)
	require.InDelta(t, 0.5, info.VideoBilling.UnitPrice, 1e-9)
	require.InDelta(t, 3.0, info.PriceData.ModelPrice, 1e-9)
	require.Equal(t, int(3.0*common.QuotaPerYuan), info.PriceData.Quota)
	require.Zero(t, info.VideoBilling.DeliveredSeconds, "magi-2 不是 H3，不存在交付秒数换算")
}

// OpenAI /v1/videos 形状只给 seconds 时，magi-2 适配器会把它写进上游 duration。
// 计费侧必须同样认它，否则按秒矩阵被跳过、退回固定价。
func TestApplyVideoPricing_MagiPerSecondAcceptsSecondsFallback(t *testing.T) {
	c, info := videoPricingCtx(t, "magi-2", relaycommon.TaskSubmitReq{Seconds: "6"})
	c.Set("channel_type", constant.ChannelTypeMagiVideo)

	require.True(t, applyVideoPricing(c, info))
	require.InDelta(t, 3.0, info.PriceData.ModelPrice, 1e-9)
	require.Equal(t, int(3.0*common.QuotaPerYuan), info.PriceData.Quota)
}

// 带参考视频的请求也不能去 ffprobe 参考片：magi-2 的产出长度由 duration 决定，
// 与参考视频时长无关。拿探测值计价会既慢又错。
func TestApplyVideoPricing_MagiPerSecondDoesNotProbeReferenceVideo(t *testing.T) {
	c, info := videoPricingCtx(t, "magi-2", relaycommon.TaskSubmitReq{
		Seconds: "6",
		Metadata: map[string]any{
			"reference_videos": []any{"https://invalid.example/no.mp4"},
		},
	})
	c.Set("channel_type", constant.ChannelTypeMagiVideo)

	require.True(t, applyVideoPricing(c, info))
	require.InDelta(t, 3.0, info.PriceData.ModelPrice, 1e-9)
	require.Zero(t, info.VideoBilling.DeliveredSeconds)
}

// per_second 的模型不需要 ModelPrice/ModelRatio 当预扣锚点：提交侧靠这个门放行
// （relay_task.go 在 ModelPriceHelperPerCall 报 model_price_error 时会再问一次）。
func TestVideoPerCallPriceable_MagiPerSecond(t *testing.T) {
	c, info := videoPricingCtx(t, "magi-2", relaycommon.TaskSubmitReq{Duration: 5})
	c.Set("channel_type", constant.ChannelTypeMagiVideo)
	require.True(t, videoPerCallPriceable(c, info))
}

func TestVideoPerCallPriceable_MagiPerSecondNeedsSeconds(t *testing.T) {
	c, info := videoPricingCtx(t, "magi-2", relaycommon.TaskSubmitReq{})
	c.Set("channel_type", constant.ChannelTypeMagiVideo)
	require.False(t, videoPerCallPriceable(c, info), "没有时长就算不出按秒总价，不能放行")
}
