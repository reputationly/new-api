package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func bossSyncTestRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/sync", BossDashboardSyncAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	return r
}

func TestBossDashboardSyncAuthRejectsMissingToken(t *testing.T) {
	router := bossSyncTestRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/sync", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestBossDashboardSyncAuthRejectsWrongToken(t *testing.T) {
	t.Setenv("BOSS_DASHBOARD_SYNC_TOKEN", "expected-token")
	router := bossSyncTestRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/sync", nil)
	req.Header.Set(BossDashboardSyncTokenHeader, "wrong-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestBossDashboardSyncAuthAcceptsExpectedToken(t *testing.T) {
	t.Setenv("BOSS_DASHBOARD_SYNC_TOKEN", "expected-token")
	router := bossSyncTestRouter(t)
	req := httptest.NewRequest(http.MethodPost, "/sync", nil)
	req.Header.Set(BossDashboardSyncTokenHeader, "expected-token")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
}
