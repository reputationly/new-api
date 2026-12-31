package controller

import (
	"net/http"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

type bossChartConfigTestResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		Title         string                                             `json:"title"`
		Series        []operation_setting.BossDashboardChartSeries       `json:"series"`
		SourceOptions []operation_setting.BossDashboardChartSourceOption `json:"source_options"`
	} `json:"data"`
}

func setBossDashboardChartConfigForTest(cfg operation_setting.BossDashboardChartConfig) {
	common.OptionMapRWMutex.Lock()
	defer common.OptionMapRWMutex.Unlock()
	operation_setting.GetBossDashboardSetting().Chart = cfg
}

func prepareBossChartConfigTest(t *testing.T) {
	t.Helper()
	setupBossDashboardTestDB(t)

	prevOptionMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	t.Cleanup(func() { common.OptionMap = prevOptionMap })

	old := operation_setting.GetBossDashboardChartConfigSnapshot()
	setBossDashboardChartConfigForTest(operation_setting.DefaultBossDashboardChartConfig())
	t.Cleanup(func() {
		setBossDashboardChartConfigForTest(old)
	})
}

func decodeBossChartConfigResponse(t *testing.T, body string) bossChartConfigTestResponse {
	t.Helper()
	var resp bossChartConfigTestResponse
	require.NoError(t, common.UnmarshalJsonStr(body, &resp), body)
	return resp
}

func TestGetBossDashboardChartConfigReturnsDefaultsAndEnums(t *testing.T) {
	prepareBossChartConfigTest(t)

	rec := callBossDashboardHandler(t, http.MethodGet, GetBossDashboardChartConfig, "/", "")
	resp := decodeBossChartConfigResponse(t, rec.Body.String())
	require.True(t, resp.Success, rec.Body.String())
	require.Equal(t, "近期token消耗", resp.Data.Title)
	require.Len(t, resp.Data.Series, 4)
	require.Equal(t, []string{"超算二期", "智算三期", "转售 token", "全量"}, []string{
		resp.Data.Series[0].Name, resp.Data.Series[1].Name, resp.Data.Series[2].Name, resp.Data.Series[3].Name,
	})
	require.Equal(t, []string{"maas", "silicon", "volcano", "total"}, []string{
		resp.Data.Series[0].Source, resp.Data.Series[1].Source, resp.Data.Series[2].Source, resp.Data.Series[3].Source,
	})
	require.Len(t, resp.Data.SourceOptions, 4)
	require.Equal(t, "maas", resp.Data.SourceOptions[0].Value)
	require.Equal(t, "全量（去重后）", resp.Data.SourceOptions[3].Label)
}

func TestUpdateBossDashboardChartConfigPersistsAndNormalizes(t *testing.T) {
	prepareBossChartConfigTest(t)

	body, err := common.Marshal(operation_setting.BossDashboardChartConfig{
		Title: "  自定义标题  ",
		Series: []operation_setting.BossDashboardChartSeries{
			{Color: "orange", Enabled: true, Name: " 合计 ", Source: "total"},
			{Color: "blue", Enabled: true, Name: " 蓝 ", Source: "silicon"},
			{Color: "teal", Enabled: false, Name: "", Source: "volcano"},
			{Color: "purple", Enabled: true, Name: " 紫 ", Source: "maas"},
		},
	})
	require.NoError(t, err)

	rec := callBossDashboardHandler(t, http.MethodPut, UpdateBossDashboardChartConfig, "/", string(body))
	resp := decodeBossChartConfigResponse(t, rec.Body.String())
	require.True(t, resp.Success, rec.Body.String())
	require.Equal(t, "自定义标题", resp.Data.Title)
	require.Equal(t, []string{"purple", "blue", "teal", "orange"}, []string{
		resp.Data.Series[0].Color, resp.Data.Series[1].Color, resp.Data.Series[2].Color, resp.Data.Series[3].Color,
	})
	require.Equal(t, []string{"紫", "蓝", "", "合计"}, []string{
		resp.Data.Series[0].Name, resp.Data.Series[1].Name, resp.Data.Series[2].Name, resp.Data.Series[3].Name,
	})
	require.False(t, resp.Data.Series[2].Enabled)

	stored, ok, err := model.GetOptionValueFromDatabase("boss_dashboard_setting.chart")
	require.NoError(t, err)
	require.True(t, ok)
	var storedCfg operation_setting.BossDashboardChartConfig
	require.NoError(t, common.UnmarshalJsonStr(stored, &storedCfg))
	require.Equal(t, "自定义标题", storedCfg.Title)
	require.Len(t, storedCfg.Series, 4)

	rec = callBossDashboardHandler(t, http.MethodGet, GetBossDashboardChartConfig, "/", "")
	resp = decodeBossChartConfigResponse(t, rec.Body.String())
	require.True(t, resp.Success)
	require.Equal(t, "自定义标题", resp.Data.Title)
	require.False(t, resp.Data.Series[2].Enabled)
}

func TestUpdateBossDashboardChartConfigRejectsInvalidWithoutChangingCurrent(t *testing.T) {
	prepareBossChartConfigTest(t)

	valid := operation_setting.DefaultBossDashboardChartConfig()
	valid.Title = "保持标题"
	setBossDashboardChartConfigForTest(valid)

	cases := []struct {
		name   string
		mutate func(*operation_setting.BossDashboardChartConfig)
	}{
		{name: "empty title", mutate: func(c *operation_setting.BossDashboardChartConfig) { c.Title = " " }},
		{name: "series count", mutate: func(c *operation_setting.BossDashboardChartConfig) { c.Series = c.Series[:3] }},
		{name: "bad source", mutate: func(c *operation_setting.BossDashboardChartConfig) { c.Series[0].Source = "other" }},
		{name: "duplicate enabled source", mutate: func(c *operation_setting.BossDashboardChartConfig) { c.Series[1].Source = "maas" }},
		{name: "all disabled", mutate: func(c *operation_setting.BossDashboardChartConfig) {
			for i := range c.Series {
				c.Series[i].Enabled = false
			}
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := operation_setting.DefaultBossDashboardChartConfig()
			tc.mutate(&cfg)
			body, err := common.Marshal(cfg)
			require.NoError(t, err)
			rec := callBossDashboardHandler(t, http.MethodPut, UpdateBossDashboardChartConfig, "/", string(body))
			resp := decodeBossChartConfigResponse(t, rec.Body.String())
			require.False(t, resp.Success, rec.Body.String())
			require.NotEmpty(t, resp.Message)
			require.Equal(t, "保持标题", operation_setting.GetBossDashboardChartConfigSnapshot().Title)
		})
	}
}
