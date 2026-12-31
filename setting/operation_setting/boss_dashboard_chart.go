package operation_setting

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	BossDashboardChartTitleMaxRunes = 30
	BossDashboardChartNameMaxRunes  = 20
)

const (
	BossDashboardChartColorPurple = "purple"
	BossDashboardChartColorBlue   = "blue"
	BossDashboardChartColorTeal   = "teal"
	BossDashboardChartColorOrange = "orange"

	BossDashboardChartSourceMaaS    = "maas"
	BossDashboardChartSourceSilicon = "silicon"
	BossDashboardChartSourceVolcano = "volcano"
	BossDashboardChartSourceTotal   = "total"
)

// bossDashboardChartColors 固定四个颜色及顺序；顺序同时就是 3D 图的深度顺序（前 → 后）。
var bossDashboardChartColors = []string{
	BossDashboardChartColorPurple,
	BossDashboardChartColorBlue,
	BossDashboardChartColorTeal,
	BossDashboardChartColorOrange,
}

type BossDashboardChartSeries struct {
	Color   string `json:"color"`
	Enabled bool   `json:"enabled"`
	Name    string `json:"name"`
	Source  string `json:"source"`
}

type BossDashboardChartConfig struct {
	Title  string                     `json:"title"`
	Series []BossDashboardChartSeries `json:"series"`
}

type BossDashboardChartSourceOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

var bossDashboardChartSourceOptions = []BossDashboardChartSourceOption{
	{Value: BossDashboardChartSourceMaaS, Label: "MaaS平台（已排除火山）"},
	{Value: BossDashboardChartSourceSilicon, Label: "910B硅基流动"},
	{Value: BossDashboardChartSourceVolcano, Label: "火山引擎"},
	{Value: BossDashboardChartSourceTotal, Label: "全量（去重后）"},
}

// BossDashboardChartSourceOptions 返回可配置的数据源枚举副本，供接口和配置 UI 共用。
func BossDashboardChartSourceOptions() []BossDashboardChartSourceOption {
	out := make([]BossDashboardChartSourceOption, len(bossDashboardChartSourceOptions))
	copy(out, bossDashboardChartSourceOptions)
	return out
}

func IsBossDashboardChartSource(value string) bool {
	for _, option := range bossDashboardChartSourceOptions {
		if option.Value == value {
			return true
		}
	}
	return false
}

func BossDashboardChartSourceLabel(value string) string {
	for _, option := range bossDashboardChartSourceOptions {
		if option.Value == value {
			return option.Label
		}
	}
	return ""
}

func cloneBossDashboardChartSeries(in []BossDashboardChartSeries) []BossDashboardChartSeries {
	out := make([]BossDashboardChartSeries, len(in))
	copy(out, in)
	return out
}

func cloneBossDashboardChartConfig(in BossDashboardChartConfig) BossDashboardChartConfig {
	out := in
	out.Series = cloneBossDashboardChartSeries(in.Series)
	return out
}

func DefaultBossDashboardChartConfig() BossDashboardChartConfig {
	return BossDashboardChartConfig{
		Title: "近期token消耗",
		Series: []BossDashboardChartSeries{
			{Color: BossDashboardChartColorPurple, Enabled: true, Name: "超算二期", Source: BossDashboardChartSourceMaaS},
			{Color: BossDashboardChartColorBlue, Enabled: true, Name: "智算三期", Source: BossDashboardChartSourceSilicon},
			{Color: BossDashboardChartColorTeal, Enabled: true, Name: "转售 token", Source: BossDashboardChartSourceVolcano},
			{Color: BossDashboardChartColorOrange, Enabled: true, Name: "全量", Source: BossDashboardChartSourceTotal},
		},
	}
}

// NormalizeBossDashboardChartConfig 清洗请求或旧配置并返回可直接落库的结构。
// 颜色按固定顺序重排，因此调用方传入四个颜色的顺序不影响结果。
func NormalizeBossDashboardChartConfig(cfg BossDashboardChartConfig) (BossDashboardChartConfig, error) {
	title := strings.TrimSpace(cfg.Title)
	if title == "" {
		return BossDashboardChartConfig{}, fmt.Errorf("图表大标题不能为空")
	}
	if utf8.RuneCountInString(title) > BossDashboardChartTitleMaxRunes {
		return BossDashboardChartConfig{}, fmt.Errorf("图表大标题不能超过 %d 个字", BossDashboardChartTitleMaxRunes)
	}
	if len(cfg.Series) != len(bossDashboardChartColors) {
		return BossDashboardChartConfig{}, fmt.Errorf("图表必须配置四个固定颜色")
	}

	byColor := make(map[string]BossDashboardChartSeries, len(cfg.Series))
	for _, series := range cfg.Series {
		color := strings.TrimSpace(series.Color)
		if _, exists := byColor[color]; exists {
			return BossDashboardChartConfig{}, fmt.Errorf("图表颜色配置重复")
		}
		byColor[color] = series
	}

	enabledCount := 0
	enabledSources := make(map[string]string)
	series := make([]BossDashboardChartSeries, 0, len(bossDashboardChartColors))
	for _, color := range bossDashboardChartColors {
		item, ok := byColor[color]
		if !ok {
			return BossDashboardChartConfig{}, fmt.Errorf("图表颜色配置不正确")
		}
		name := strings.TrimSpace(item.Name)
		if utf8.RuneCountInString(name) > BossDashboardChartNameMaxRunes {
			return BossDashboardChartConfig{}, fmt.Errorf("图例显示名称不能超过 %d 个字", BossDashboardChartNameMaxRunes)
		}
		source := strings.TrimSpace(item.Source)
		if !IsBossDashboardChartSource(source) {
			return BossDashboardChartConfig{}, fmt.Errorf("图表数据源不在可用枚举中")
		}
		if item.Enabled {
			enabledCount++
			if previous, exists := enabledSources[source]; exists {
				return BossDashboardChartConfig{}, fmt.Errorf("启用的图例不能使用同一个数据源（%s 与 %s）", chartSeriesLabel(previous), chartSeriesLabel(name))
			}
			enabledSources[source] = name
		}
		series = append(series, BossDashboardChartSeries{
			Color:   color,
			Enabled: item.Enabled,
			Name:    name,
			Source:  source,
		})
	}
	if enabledCount == 0 {
		return BossDashboardChartConfig{}, fmt.Errorf("至少需要启用一个图例")
	}
	return BossDashboardChartConfig{Title: title, Series: series}, nil
}

func chartSeriesLabel(name string) string {
	if name == "" {
		return "未命名图例"
	}
	return name
}
