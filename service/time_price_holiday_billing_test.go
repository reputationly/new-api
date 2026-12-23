package service

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

// 节假日口径不是只停在 ResolveGroupRatioAt：这里把同一份时段配置解析出的
// TimeFactors / Final 喂进真正的文本结算函数，验证节假日按空闲价收费。
//
// 配置：常规输入 ¥2/1M、输出 ×4；高峰价 2/8（系数 1/1），空闲价 1/7（系数 .5/.875）。
// 1M 输入 + 1M 输出：节后高峰 10000000000 quota，国庆节假日 8000000000 quota。
func TestHolidayCatalogPriceFlowsIntoTextSettlement(t *testing.T) {
	savedModelRatio := ratio_setting.ModelRatio2JSONString()
	savedCompletionRatio := ratio_setting.CompletionRatio2JSONString()
	savedGroupRatio := ratio_setting.GroupRatio2JSONString()
	savedTimeRatio := ratio_setting.GroupTimeRatio2JSONString()
	t.Cleanup(func() {
		_ = ratio_setting.UpdateModelRatioByJSONString(savedModelRatio)
		_ = ratio_setting.UpdateCompletionRatioByJSONString(savedCompletionRatio)
		_ = ratio_setting.UpdateGroupRatioByJSONString(savedGroupRatio)
		_ = ratio_setting.UpdateGroupTimeRatioByJSONString(savedTimeRatio)
	})

	const modelName = "cn-holiday-settlement-test"
	require.NoError(t, ratio_setting.UpdateGroupRatioByJSONString(`{"default":1}`))
	require.NoError(t, ratio_setting.UpdateModelRatioByJSONString(`{"`+modelName+`":2}`))
	require.NoError(t, ratio_setting.UpdateCompletionRatioByJSONString(`{"`+modelName+`":4}`))
	require.NoError(t, ratio_setting.UpdateGroupTimeRatioByJSONString(`{
		"windows": {
		  "peak": {"label":"高峰时段","exclude_cn_holidays":true,"segments":[
		    {"start":"09:00","end":"12:00","days":[1,2,3,4,5]},
		    {"start":"14:00","end":"18:00","days":[1,2,3,4,5]}]},
		  "offpeak": {"label":"空闲时段","exclude_of":"peak"}
		},
		"rules": {"*": {"`+modelName+`": [
		  {"window":"peak","prices":{"input":2,"output":8}},
		  {"window":"offpeak","prices":{"input":1,"output":7}}
		]}}
	}`))

	loc := time.FixedZone("CST", 8*3600)
	usage := &dto.Usage{PromptTokens: 1_000_000, CompletionTokens: 1_000_000}
	charge := func(at time.Time) int {
		res := ratio_setting.ResolveGroupRatioAt("default", "default", modelName, at)
		require.NotEmpty(t, res.TimeWindow, "该时刻必须命中时段，否则测不到时段价")
		// 与 relay/helper.ModelPriceHelper 的倍率路径一致：模型倍率保持常规值，
		// 命中时段的 input 系数在 Final 里，output/cache 的差额由 ScaleComponent 折进
		// CompletionRatio 等相对倍率。
		priceData := types.PriceData{
			ModelRatio:      2,
			CompletionRatio: 4 * types.ScaleComponent("output", res.TimeFactors),
			GroupRatioInfo: types.GroupRatioInfo{
				GroupRatio:  res.Final,
				TimeFactors: res.TimeFactors,
			},
		}
		return calculateTextQuotaSummary(newTextQuotaCtx(t), textRelayInfo(priceData), usage).Quota
	}

	holidayPeakHour := time.Date(2026, 10, 1, 10, 0, 0, 0, loc) // 国庆节周四 10:00
	postHoliday := time.Date(2026, 10, 8, 10, 0, 0, 0, loc)     // 节后周四 10:00

	require.Equal(t, 8_000_000_000, charge(holidayPeakHour), "节假日全天走空闲价 1/7")
	require.Equal(t, 10_000_000_000, charge(postHoliday), "节后工作日同钟点恢复高峰价 2/8")
}
