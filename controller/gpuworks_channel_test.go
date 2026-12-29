package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// /api/models (DashboardListModels) 由 controller/model.go 的 init 按渠道类型
// 逐个 adaptor.GetModelList() 构建。这里锁住新类型 61 确实出现在那份映射里，
// 否则前端选中 GPUWorks 后无法预填模型列表。
func TestDashboardListModelsIncludesGPUWorksModels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)

	DashboardListModels(c)

	var payload struct {
		Success bool                `json:"success"`
		Data    map[string][]string `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &payload))
	require.True(t, payload.Success)
	require.Equal(t, []string{
		"qwen3.8-flash-fp8",
		"ling-3.3-flash",
		"glm-5.4-w4a8",
		"deepseek-v4-1-flash",
	}, payload.Data["61"])
}
