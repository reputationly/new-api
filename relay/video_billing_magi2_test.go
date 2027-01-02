package relay

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

// 自建 MAGI-2（magi-2-lite）走 GPUStackPlus 渠道，按公开名查价、按请求秒数计费；
// 省略时长时与适配器默认的 5 秒一致，且绝不探测参考视频。
func TestApplyVideoPricing_Magi2LiteSelfHostedPerSecond(t *testing.T) {
	const cfg = `{
	  "magi-2-lite": { "mode": "per_second", "per_second": { "*": 0.5 } }
	}`
	require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
	t.Cleanup(func() { _ = ratio_setting.UpdateVideoPricingByJSONString("") })

	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	previous, had := common.OptionMap["VideoModelConfig"]
	common.OptionMap["VideoModelConfig"] = `{"models":{"magi-2-lite":{"engine":"magi-2"}}}`
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		if had {
			common.OptionMap["VideoModelConfig"] = previous
		} else {
			delete(common.OptionMap, "VideoModelConfig")
		}
		common.OptionMapRWMutex.Unlock()
	})

	t.Run("explicit duration", func(t *testing.T) {
		c, info := videoPricingCtx(t, "magi-2-lite", relaycommon.TaskSubmitReq{
			Model:    "magi-2-lite",
			Duration: 6,
		})
		// videoPricingCtx 自带一份通用矩阵，会覆盖上面的专用配置，这里装回来。
		require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
		c.Set("channel_type", constant.ChannelTypeGPUStackPlus)

		require.True(t, applyVideoPricing(c, info))
		require.True(t, info.PriceData.UsePrice)
		require.NotNil(t, info.VideoBilling)
		require.Equal(t, ratio_setting.VideoPriceModePerSecond, info.VideoBilling.Mode)
		require.InDelta(t, 0.5, info.VideoBilling.UnitPrice, 1e-9)
		require.InDelta(t, 3.0, info.PriceData.ModelPrice, 1e-9)
		require.Equal(t, int(3.0*common.QuotaPerYuan), info.PriceData.Quota)
		require.Zero(t, info.VideoBilling.DeliveredSeconds)
	})

	t.Run("missing duration defaults to five seconds", func(t *testing.T) {
		c, info := videoPricingCtx(t, "magi-2-lite", relaycommon.TaskSubmitReq{
			Model: "magi-2-lite",
		})
		require.NoError(t, ratio_setting.UpdateVideoPricingByJSONString(cfg))
		c.Set("channel_type", constant.ChannelTypeGPUStackPlus)
		c.Set("original_model", "magi-2-lite")

		require.True(t, applyVideoPricing(c, info))
		require.True(t, info.PriceData.UsePrice)
		require.InDelta(t, 2.5, info.PriceData.ModelPrice, 1e-9)
	})
}
