package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPlatformOverviewScopedKeyIsolation(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Log{},
		&model.Ability{},
		&model.UserEnterprise{},
		&model.PlatformOverviewAPIKey{},
		&model.BossSiliconUsageDaily{},
		&model.BossSiliconSyncDay{},
		&model.BossVolcanoAccount{},
		&model.BossVolcanoUsageDaily{},
		&model.BossVolcanoBillDaily{},
	))

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevRedis := common.RedisEnabled
	model.DB, model.LOG_DB = db, db
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.RedisEnabled = prevRedis
		_ = sqlDB.Close()
	})

	users := []model.User{
		{Id: 8201, Username: "overview-scoped-common", Password: "password123", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "po-sc-1"},
		{Id: 8202, Username: "overview-scoped-admin", Password: "password123", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AffCode: "po-sc-2"},
		{Id: 8203, Username: "overview-scoped-root", Password: "password123", Role: common.RoleRootUser, Status: common.UserStatusEnabled, AffCode: "po-sc-3"},
	}
	for i := range users {
		users[i].SetAccessToken(fmt.Sprintf("overview-scoped-token-%d", users[i].Id))
		require.NoError(t, db.Create(&users[i]).Error)
	}
	root := users[2]

	engine := gin.New()
	engine.Use(sessions.Sessions("platform-overview-scoped-test", cookie.NewStore([]byte("test-only-cookie"))))
	SetApiRouter(engine)

	do := func(method, path, token string, userID int, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if userID > 0 {
			req.Header.Set("New-Api-User", strconv.Itoa(userID))
		}
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(rec, req)
		return rec
	}
	parseSuccess := func(rec *httptest.ResponseRecorder) bool {
		var resp struct {
			Success bool `json:"success"`
		}
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
		return resp.Success
	}

	// 管理员不是 root：不能用 Key 管理接口。
	rec := do(http.MethodGet, "/api/platform/overview/keys", "overview-scoped-token-8202", users[1].Id, "")
	require.False(t, parseSuccess(rec), rec.Body.String())

	// root 生成一个 30 天有效的只读 Key。
	rec = do(http.MethodPost, "/api/platform/overview/keys", "overview-scoped-token-8203", root.Id,
		`{"name":"third-party-site","expires_in_days":30}`)
	require.Equal(t, http.StatusOK, rec.Code)
	var created struct {
		Success bool `json:"success"`
		Data    struct {
			Id        int    `json:"id"`
			Key       string `json:"key"`
			KeyPrefix string `json:"key_prefix"`
			ExpiresAt int64  `json:"expires_at"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &created), rec.Body.String())
	require.True(t, created.Success, rec.Body.String())
	require.True(t, strings.HasPrefix(created.Data.Key, model.PlatformOverviewAPIKeyPrefix))
	require.Len(t, created.Data.Key, len(model.PlatformOverviewAPIKeyPrefix)+48)
	require.Equal(t, created.Data.Key[:model.PlatformOverviewAPIKeyPrefixLength], created.Data.KeyPrefix)
	require.Positive(t, created.Data.ExpiresAt)

	// 只读 Key 可以在不带 New-Api-User 的情况下访问平台概览。
	scopedKey := created.Data.Key
	rec = do(http.MethodGet, "/api/platform/overview?start_date=2030-01-01&end_date=2030-01-01", scopedKey, 0, "")
	require.True(t, parseSuccess(rec), rec.Body.String())
	require.Contains(t, rec.Body.String(), `"model_count":0`)

	// 只读 Key 不能访问其他管理接口（不会被当作管理员 token）。
	rec = do(http.MethodGet, "/api/platform/overview/keys", scopedKey, 0, "")
	require.False(t, parseSuccess(rec), rec.Body.String())

	// 列表不返回明文和哈希。
	rec = do(http.MethodGet, "/api/platform/overview/keys", "overview-scoped-token-8203", root.Id, "")
	require.True(t, parseSuccess(rec), rec.Body.String())
	require.NotContains(t, rec.Body.String(), scopedKey)
	require.NotContains(t, rec.Body.String(), `"key_hash"`)
	require.Contains(t, rec.Body.String(), created.Data.KeyPrefix)

	// 吊销后立即失效。
	rec = do(http.MethodDelete, "/api/platform/overview/keys/"+strconv.Itoa(created.Data.Id), "overview-scoped-token-8203", root.Id, "")
	require.True(t, parseSuccess(rec), rec.Body.String())
	rec = do(http.MethodGet, "/api/platform/overview?start_date=2030-01-01&end_date=2030-01-01", scopedKey, 0, "")
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.False(t, parseSuccess(rec), rec.Body.String())

	// 过期的 Key 同样失效。
	rec = do(http.MethodPost, "/api/platform/overview/keys", "overview-scoped-token-8203", root.Id,
		`{"name":"expiring"}`)
	var expiring struct {
		Success bool `json:"success"`
		Data    struct {
			Id  int    `json:"id"`
			Key string `json:"key"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &expiring), rec.Body.String())
	require.True(t, expiring.Success, rec.Body.String())
	require.NoError(t, model.DB.Model(&model.PlatformOverviewAPIKey{}).
		Where("id = ?", expiring.Data.Id).
		Update("expires_at", common.GetTimestamp()-1).Error)
	rec = do(http.MethodGet, "/api/platform/overview?start_date=2030-01-01&end_date=2030-01-01", expiring.Data.Key, 0, "")
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	require.False(t, parseSuccess(rec), rec.Body.String())

}
