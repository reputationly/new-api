package controller

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// GetBossDashboardChartConfig 返回全局看板的图表展示配置和数据源枚举。
func GetBossDashboardChartConfig(c *gin.Context) {
	cfg := operation_setting.GetBossDashboardChartConfigSnapshot()
	common.ApiSuccess(c, gin.H{
		"title":          cfg.Title,
		"series":         cfg.Series,
		"source_options": operation_setting.BossDashboardChartSourceOptions(),
	})
}

// UpdateBossDashboardChartConfig 保存图表大标题、四色显示名称、数据源和显隐开关。
func UpdateBossDashboardChartConfig(c *gin.Context) {
	var req operation_setting.BossDashboardChartConfig
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "请求体不是合法的 JSON")
		return
	}
	cfg, err := operation_setting.NormalizeBossDashboardChartConfig(req)
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	data, err := common.Marshal(cfg)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.UpdateOption("boss_dashboard_setting.chart", string(data)); err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordLog(c.GetInt("id"), model.LogTypeManage,
		fmt.Sprintf("更新全局看板图表配置「%s」", cfg.Title))
	common.ApiSuccess(c, gin.H{
		"title":          cfg.Title,
		"series":         cfg.Series,
		"source_options": operation_setting.BossDashboardChartSourceOptions(),
	})
}
