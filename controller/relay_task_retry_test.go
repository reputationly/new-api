package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestShouldRetryTaskRelaySkipsLocalQuotaError(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", nil)
	taskErr := &dto.TaskError{
		Code:       "ark_asset_quota_exceeded",
		StatusCode: http.StatusForbidden,
		LocalError: true,
	}
	require.False(t, shouldRetryTaskRelay(c, 1, taskErr, 3),
		"LocalError 的 403 配额错误不能跨渠道重试")
}
