package ratio_setting

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 内置数据必须覆盖官方已经发布的年份，且只收「放假日期」——
// 调休上班的周末不是节假日，不能因为补班把周六算成工作日高峰。
func TestCNHolidayDataset(t *testing.T) {
	years := CNHolidayYears()
	require.Contains(t, years, 2026)
	require.Contains(t, years, 2027, "新增 2028 等年份后这里仍必须通过，不能写死年份列表")
	for _, date := range []string{
		"2026-02-23", "2026-09-25", "2026-10-01", "2027-02-05",
	} {
		require.Contains(t, cnHolidayDates, date)
	}
	for _, date := range []string{
		"2026-10-08", // 国庆假期后的工作日
		"2026-10-10", // 调休上班的周六
		"2026-02-14", // 春节调休上班的周六
	} {
		require.NotContains(t, cnHolidayDates, date)
	}
}

func TestCNHolidayMissingYears(t *testing.T) {
	require.Empty(t, CNHolidayMissingYears(time.Date(2026, time.October, 15, 0, 0, 0, 0, time.UTC)),
		"10 月只要求当年：2026 已在内置数据里")
	require.Empty(t, CNHolidayMissingYears(time.Date(2026, time.November, 15, 0, 0, 0, 0, time.UTC)),
		"11 月起同时检查下一年：2027 已在内置数据里")
	require.Equal(t, []int{9998, 9999}, CNHolidayMissingYears(time.Date(9998, time.November, 15, 0, 0, 0, 0, time.UTC)),
		"11 月起当年和下一年的缺失都要报出来")
	require.Equal(t, []int{9998}, CNHolidayMissingYears(time.Date(9998, time.October, 15, 0, 0, 0, 0, time.UTC)),
		"10 月不催下一年")
}

func peakWindow(excludeCNHolidays bool) TimeWindow {
	return TimeWindow{
		Label:             "高峰时段",
		TZ:                "Asia/Shanghai",
		ExcludeCNHolidays: excludeCNHolidays,
		Segments: []TimeSegment{
			{Start: "09:00", End: "12:00", Days: []int{1, 2, 3, 4, 5}},
			{Start: "14:00", End: "18:00", Days: []int{1, 2, 3, 4, 5}},
		},
	}
}

// 官方口径：周一至周五（不含中国法定节假日）09:00-12:00、14:00-18:00 为高峰。
func TestTimeWindow_ExcludeCNHolidays(t *testing.T) {
	peak := peakWindow(true)

	require.False(t, peak.ActiveAt(at(t, 17, 10, 0)), "2026-10-01 周四国庆假期，不是高峰")
	require.False(t, peak.ActiveAt(at(t, 11, 10, 0)), "2026-09-25 周五中秋节，不是高峰")
	require.True(t, peak.ActiveAt(at(t, 24, 10, 0)), "2026-10-08 周四节后恢复高峰")
	require.True(t, peak.ActiveAt(at(t, 25, 10, 0)), "2026-10-09 周五正常高峰")
	require.False(t, peak.ActiveAt(at(t, 26, 10, 0)), "2026-10-10 周六调休上班仍按周末，不是高峰")
	require.False(t, peak.ActiveAt(at(t, 23, 10, 0)), "2026-10-07 周三仍在国庆假期内")
	require.False(t, peak.ActiveAt(at(t, 12, 10, 0)), "2026-09-26 周六本来就不在周一至周五内")

	withoutFlag := peakWindow(false)
	require.True(t, withoutFlag.ActiveAt(at(t, 17, 10, 0)), "未勾选时法定节假日仍按周一至周五判定")
	require.True(t, withoutFlag.ActiveAt(at(t, 11, 10, 0)))
}

// 节假日会让「排节假日」的窗口停用一天；Until 必须直接跳到节后第一个生效点，
// 不能沿用按星期推导的 9 天候选窗口（春节连休 9 天会算不出来）。
func TestTimeWindow_NextBoundarySkipsCNHolidays(t *testing.T) {
	peak := peakWindow(true)
	next, ok := peak.NextBoundary(time.Date(2026, 9, 30, 18, 0, 0, 0, shanghai))
	require.True(t, ok)
	require.Equal(t, time.Date(2026, 10, 8, 9, 0, 0, 0, shanghai), next)

	// 春节假期 2026-02-15 至 02-23，节前最后一个工作日 02-13（周五）18:00 之后
	// 要到 02-24（周二）09:00 才恢复高峰。
	next, ok = peak.NextBoundary(time.Date(2026, 2, 13, 18, 0, 0, 0, shanghai))
	require.True(t, ok)
	require.Equal(t, time.Date(2026, 2, 24, 9, 0, 0, 0, shanghai), next)

	// 节前工作日内的 12:00 边界不受影响。
	next, ok = peak.NextBoundary(at(t, 16, 10, 0))
	require.True(t, ok)
	require.Equal(t, at(t, 16, 12, 0), next)
}

// 补集「其余时间」必须继承被排除时段的节假日排除：节假日高峰钟点也要命中
// 空闲档，否则会掉回未命中时的常规价。
func TestComplementInheritsCNHolidayExclusion(t *testing.T) {
	compiled, err := compileWindows(map[string]TimeWindow{
		"peak": peakWindow(true),
		"off":  {Label: "空闲时段", ExcludeOf: "peak"},
	})
	require.NoError(t, err)
	off := compiled["off"]
	require.True(t, off.complementIncludesCNHolidays)

	require.True(t, off.ActiveAt(at(t, 17, 10, 0)), "国庆节周四 10:00 在节假日全天空闲")
	require.True(t, off.ActiveAt(at(t, 17, 15, 0)), "国庆节周四 15:00 在节假日全天空闲")
	require.False(t, off.ActiveAt(at(t, 24, 10, 0)), "节后周四 10:00 是高峰，不在空闲档")

	next, ok := off.NextBoundary(time.Date(2026, 9, 30, 18, 0, 0, 0, shanghai))
	require.True(t, ok)
	require.Equal(t, time.Date(2026, 10, 8, 9, 0, 0, 0, shanghai), next,
		"空闲档从节前 18:00 一直生效到节后高峰开始")
}

func TestOfficialPeakOffPeakConfig_ExcludesCNHolidays(t *testing.T) {
	seedRatios(t, `{"default":1}`, `{}`, `{}`)
	require.NoError(t, UpdateModelRatioByJSONString(`{"m": 2}`))
	require.NoError(t, UpdateCompletionRatioByJSONString(`{"m": 4}`))
	t.Cleanup(func() {
		_ = UpdateModelRatioByJSONString(`{}`)
		_ = UpdateCompletionRatioByJSONString(`{}`)
	})

	cfg := `{
		"windows": {
		  "peak": {"label":"高峰时段","exclude_cn_holidays":true,"segments":[
		    {"start":"09:00","end":"12:00","days":[1,2,3,4,5]},
		    {"start":"14:00","end":"18:00","days":[1,2,3,4,5]}]},
		  "offpeak": {"label":"空闲时段","exclude_of":"peak"}
		},
		"rules": {"*": {"m": [
		  {"window":"peak","prices":{"input":2,"output":8}},
		  {"window":"offpeak","prices":{"input":1,"output":4}}
		]}}
	}`
	require.NoError(t, CheckGroupTimeRatio(cfg))
	seedTimeRatio(t, cfg)

	holidayPeakHour := at(t, 17, 10, 0) // 2026-10-01 周四 10:00
	res := ResolveGroupRatioAt("default", "default", "m", holidayPeakHour)
	require.Equal(t, "offpeak", res.TimeWindow)
	require.InDelta(t, 0.5, res.TimeFactors["input"], 1e-9)

	view, ok := ResolveTimeRatioView("default", "m", holidayPeakHour, res)
	require.True(t, ok)
	require.Equal(t, "空闲时段", view.Label)
	require.False(t, view.NormalApplies)
	var peakView, offView *TimeWindowView
	for i := range view.Windows {
		switch view.Windows[i].Label {
		case "高峰时段":
			peakView = &view.Windows[i]
		case "空闲时段":
			offView = &view.Windows[i]
		}
	}
	require.NotNil(t, peakView)
	require.NotNil(t, offView)
	require.True(t, peakView.ExcludeCNHolidays)
	require.True(t, offView.IncludesCNHolidays)
	require.False(t, peakView.Active)
	require.True(t, offView.Active)

	// 节后周四同一钟点恢复高峰。
	res = ResolveGroupRatioAt("default", "default", "m", at(t, 24, 10, 0))
	require.Equal(t, "peak", res.TimeWindow)
	require.InDelta(t, 1.0, res.TimeFactors["input"], 1e-9)

	// 调休上班的周六仍按周末判空闲。
	res = ResolveGroupRatioAt("default", "default", "m", at(t, 26, 10, 0))
	require.Equal(t, "offpeak", res.TimeWindow)

	// 没勾选排除的配置保持旧行为：国庆节的工作日高峰照常命中。
	legacy := `{
		"windows": {
		  "peak": {"label":"高峰时段","segments":[
		    {"start":"09:00","end":"12:00","days":[1,2,3,4,5]},
		    {"start":"14:00","end":"18:00","days":[1,2,3,4,5]}]}
		},
		"rules": {"*": {"m": [{"window":"peak","prices":{"input":2,"output":8}}]}}
	}`
	seedTimeRatio(t, legacy)
	res = ResolveGroupRatioAt("default", "default", "m", holidayPeakHour)
	require.Equal(t, "peak", res.TimeWindow)
}

// 排除节假日的窗口在节假日停用后若没有别的窗口覆盖，常规价会真实命中：
// 「其余时段」那一行就不能按只看按周并集的结果被误删。
func TestNormalApplies_AccountsForHolidayExcludedWindows(t *testing.T) {
	seedRatios(t, `{"default":1}`, `{}`, `{}`)
	require.NoError(t, UpdateModelRatioByJSONString(`{"m": 2}`))
	t.Cleanup(func() { _ = UpdateModelRatioByJSONString(`{}`) })

	cfg := `{
		"windows": {
		  "night": {"label":"夜间","exclude_cn_holidays":true,"segments":[
		    {"start":"00:00","end":"08:00","days":[0,1,2,3,4,5,6]}]},
		  "day": {"label":"白天","segments":[
		    {"start":"08:00","end":"23:59","days":[0,1,2,3,4,5,6]}]},
		  "tail": {"label":"尾分钟","segments":[
		    {"start":"23:59","end":"00:00","days":[0,1,2,3,4,5,6]}]}
		},
		"rules": {"*": {"m": [
		  {"window":"night","prices":{"input":1}},
		  {"window":"day", "prices":{"input":2}},
		  {"window":"tail", "prices":{"input":2}}
		]}}
	}`
	require.NoError(t, CheckGroupTimeRatio(cfg))
	seedTimeRatio(t, cfg)

	atHolidayNight := at(t, 17, 2, 0) // 国庆节周四 02:00
	res := ResolveGroupRatioAt("default", "default", "m", atHolidayNight)
	require.Empty(t, res.TimeWindow, "节假日夜间不命中任何窗口，回落到常规价")
	view, ok := ResolveTimeRatioView("default", "m", atHolidayNight, res)
	require.True(t, ok)
	require.True(t, view.NormalApplies, "节假日夜间常规价会命中，其余时段行必须保留")
}

func TestCheckGroupTimeRatio_RejectsHolidayExclusionOnComplement(t *testing.T) {
	cfg := `{
		"windows": {
		  "peak": {"label":"高峰时段","exclude_cn_holidays":true,"segments":[
		    {"start":"09:00","end":"12:00","days":[1,2,3,4,5]}]},
		  "off": {"label":"空闲时段","exclude_of":"peak","exclude_cn_holidays":true}
		},
		"rules": {}
	}`
	err := CheckGroupTimeRatio(cfg)
	require.ErrorContains(t, err, "exclude_cn_holidays is not allowed on a complement window")
}

// 「不排节假日的高峰」+「排节假日高峰的其余时间」在普通日不重叠，到节假日
// 补集全天生效时才重叠。按周模式的校验会放过它，必须按节假日状态再查一遍。
func TestCheckGroupTimeRatio_RejectsHolidayOnlyOverlap(t *testing.T) {
	cfg := `{
		"windows": {
		  "peak_plain": {"label":"高峰时段-不排除节假日","segments":[
		    {"start":"09:00","end":"12:00","days":[1,2,3,4,5]}]},
		  "peak_excl": {"label":"高峰时段-排除节假日","exclude_cn_holidays":true,"segments":[
		    {"start":"09:00","end":"12:00","days":[1,2,3,4,5]}]},
		  "off_excl": {"label":"空闲时段","exclude_of":"peak_excl"}
		},
		"rules": {"*": {"m": [
		  {"window":"peak_plain","prices":{"input":2}},
		  {"window":"off_excl","prices":{"input":1}}
		]}}
	}`
	err := CheckGroupTimeRatio(cfg)
	require.ErrorContains(t, err, "overlap on Chinese statutory holidays")
	require.Contains(t, err.Error(), "peak_plain")
	require.Contains(t, err.Error(), "off_excl")
}
