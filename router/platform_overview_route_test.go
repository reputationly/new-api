package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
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

func TestPlatformOverviewRequiresAdmin(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.Log{},
		&model.Ability{},
		&model.UserEnterprise{},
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
		{Id: 8101, Username: "overview-common", Password: "password123", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "po1"},
		{Id: 8102, Username: "overview-admin", Password: "password123", Role: common.RoleAdminUser, Status: common.UserStatusEnabled, AffCode: "po2"},
	}
	for i := range users {
		users[i].SetAccessToken(fmt.Sprintf("overview-token-%d", users[i].Id))
		require.NoError(t, db.Create(&users[i]).Error)
	}

	engine := gin.New()
	engine.Use(sessions.Sessions("platform-overview-test", cookie.NewStore([]byte("test-only-cookie"))))
	SetApiRouter(engine)

	do := func(id int, token string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet,
			"/api/platform/overview?start_date=2030-01-01&end_date=2030-01-01", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("New-Api-User", strconv.Itoa(id))
		}
		engine.ServeHTTP(rec, req)
		return rec
	}

	// 未携带凭证 -> 401。
	require.Equal(t, http.StatusUnauthorized, do(0, "").Code)

	// 普通用户 -> 权限不足。
	rec := do(users[0].Id, "overview-token-8101")
	var resp struct {
		Success bool `json:"success"`
	}
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
	require.False(t, resp.Success, rec.Body.String())

	// 管理员 -> 可查询。
	rec = do(users[1].Id, "overview-token-8102")
	resp.Success = false
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &resp), rec.Body.String())
	require.True(t, resp.Success, rec.Body.String())
	require.Contains(t, rec.Body.String(), `"model_count":0`)
}
