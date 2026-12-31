package operation_setting

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
)

func TestNormalizeBossDashboardChartConfigTrimsAndOrders(t *testing.T) {
	input := BossDashboardChartConfig{
		Title: "  测试图表  ",
		Series: []BossDashboardChartSeries{
			{Color: "orange", Enabled: true, Name: " 合计 ", Source: "total"},
			{Color: "teal", Enabled: false, Name: "", Source: "volcano"},
			{Color: "blue", Enabled: true, Name: " 蓝 ", Source: "silicon"},
			{Color: "purple", Enabled: true, Name: " 紫 ", Source: "maas"},
		},
	}

	got, err := NormalizeBossDashboardChartConfig(input)
	if err != nil {
		t.Fatalf("normalize failed: %v", err)
	}
	if got.Title != "测试图表" {
		t.Fatalf("title = %q", got.Title)
	}
	if len(got.Series) != 4 {
		t.Fatalf("series len = %d", len(got.Series))
	}
	wantColors := []string{"purple", "blue", "teal", "orange"}
	wantNames := []string{"紫", "蓝", "", "合计"}
	wantSources := []string{"maas", "silicon", "volcano", "total"}
	for i := range got.Series {
		if got.Series[i].Color != wantColors[i] || got.Series[i].Name != wantNames[i] || got.Series[i].Source != wantSources[i] {
			t.Fatalf("series[%d] = %+v", i, got.Series[i])
		}
	}
	if got.Series[2].Enabled {
		t.Fatal("disabled series should stay disabled")
	}
}

func TestNormalizeBossDashboardChartConfigRejectsInvalid(t *testing.T) {
	valid := DefaultBossDashboardChartConfig()
	tooLongTitle := strings.Repeat("长", BossDashboardChartTitleMaxRunes+1)
	tooLongName := strings.Repeat("名", BossDashboardChartNameMaxRunes+1)

	cases := []struct {
		name   string
		mutate func(*BossDashboardChartConfig)
	}{
		{name: "empty title", mutate: func(c *BossDashboardChartConfig) { c.Title = "  " }},
		{name: "long title", mutate: func(c *BossDashboardChartConfig) { c.Title = tooLongTitle }},
		{name: "series count", mutate: func(c *BossDashboardChartConfig) { c.Series = c.Series[:3] }},
		{name: "duplicate color", mutate: func(c *BossDashboardChartConfig) { c.Series[1].Color = "purple" }},
		{name: "unknown color", mutate: func(c *BossDashboardChartConfig) { c.Series[0].Color = "pink" }},
		{name: "bad source", mutate: func(c *BossDashboardChartConfig) { c.Series[0].Source = "unknown" }},
		{name: "long name", mutate: func(c *BossDashboardChartConfig) { c.Series[0].Name = tooLongName }},
		{name: "none enabled", mutate: func(c *BossDashboardChartConfig) {
			for i := range c.Series {
				c.Series[i].Enabled = false
			}
		}},
		{name: "duplicate enabled source", mutate: func(c *BossDashboardChartConfig) { c.Series[1].Source = "maas" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := cloneBossDashboardChartConfig(valid)
			tc.mutate(&cfg)
			if _, err := NormalizeBossDashboardChartConfig(cfg); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestNormalizeBossDashboardChartConfigAllowsDuplicateDisabledSources(t *testing.T) {
	cfg := DefaultBossDashboardChartConfig()
	cfg.Series[2].Enabled = false
	cfg.Series[3].Enabled = false
	cfg.Series[3].Source = "volcano"

	if _, err := NormalizeBossDashboardChartConfig(cfg); err != nil {
		t.Fatalf("disabled duplicate should be allowed: %v", err)
	}
}

func TestGetBossDashboardChartConfigSnapshotFallsBackAndClones(t *testing.T) {
	common.OptionMapRWMutex.Lock()
	original := cloneBossDashboardChartConfig(bossDashboardSetting.Chart)
	bossDashboardSetting.Chart = BossDashboardChartConfig{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		bossDashboardSetting.Chart = original
		common.OptionMapRWMutex.Unlock()
	})

	defaults := DefaultBossDashboardChartConfig()
	got := GetBossDashboardChartConfigSnapshot()
	if got.Title != defaults.Title || len(got.Series) != len(defaults.Series) {
		t.Fatalf("fallback = %+v", got)
	}

	common.OptionMapRWMutex.Lock()
	bossDashboardSetting.Chart = BossDashboardChartConfig{
		Title: "  自定义  ",
		Series: []BossDashboardChartSeries{
			{Color: "purple", Enabled: true, Name: "紫", Source: "maas"},
			{Color: "blue", Enabled: true, Name: "蓝", Source: "silicon"},
			{Color: "teal", Enabled: true, Name: "青", Source: "volcano"},
			{Color: "orange", Enabled: true, Name: "橙", Source: "total"},
		},
	}
	common.OptionMapRWMutex.Unlock()

	got = GetBossDashboardChartConfigSnapshot()
	if got.Title != "自定义" {
		t.Fatalf("snapshot title = %q", got.Title)
	}
	got.Series[0].Name = "改坏"
	again := GetBossDashboardChartConfigSnapshot()
	if again.Series[0].Name == "改坏" {
		t.Fatal("mutating snapshot should not affect global chart config")
	}
}
