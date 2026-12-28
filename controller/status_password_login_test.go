package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
)

func TestGetStatusExposesPasswordLoginEnabled(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previous := common.PasswordLoginEnabled
	t.Cleanup(func() { common.PasswordLoginEnabled = previous })

	for _, enabled := range []bool{true, false} {
		common.PasswordLoginEnabled = enabled
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/status", nil)
		GetStatus(c)

		var response struct {
			Success bool           `json:"success"`
			Data    map[string]any `json:"data"`
		}
		if err := common.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatalf("decode status response: %v", err)
		}
		if !response.Success {
			t.Fatalf("status request failed: %s", rec.Body.String())
		}
		got, ok := response.Data["password_login_enabled"].(bool)
		if !ok || got != enabled {
			t.Fatalf("password_login_enabled = %v, want %v", response.Data["password_login_enabled"], enabled)
		}
	}
}
