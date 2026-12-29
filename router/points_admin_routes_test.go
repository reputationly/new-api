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

func TestPointsAdminRoutesRequireAdminAndOptionStaysRoot(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.Option{}, &model.User{}, &model.Log{},
		&model.CustomOAuthProvider{}, &model.UserOAuthBinding{},
	))

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevOptions := common.OptionMap
	prevRedis, prevSQLite := common.RedisEnabled, common.UsingSQLite
	model.DB, model.LOG_DB = db, db
	common.OptionMap = map[string]string{}
	common.RedisEnabled = false
	common.UsingSQLite = true
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.OptionMap = prevOptions
		common.RedisEnabled, common.UsingSQLite = prevRedis, prevSQLite
		_ = sqlDB.Close()
	})

	for i, role := range []int{common.RoleCommonUser, common.RoleAdminUser, common.RoleRootUser} {
		user := model.User{
			Id:       i + 1,
			Username: fmt.Sprintf("points-admin-actor-%d", i+1),
			Role:     role,
			Status:   common.UserStatusEnabled,
			AffCode:  strconv.Itoa(i + 1),
		}
		user.SetAccessToken(fmt.Sprintf("points-admin-token-%d", i+1))
		require.NoError(t, db.Create(&user).Error)
	}

	engine := gin.New()
	engine.Use(sessions.Sessions("points-admin-route-test", cookie.NewStore([]byte("test-only-cookie"))))
	SetApiRouter(engine)
	request := func(id int, method, path, body string) string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("New-Api-User", strconv.Itoa(id))
		req.Header.Set("Authorization", fmt.Sprintf("Bearer points-admin-token-%d", id))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(w, req)
		return w.Body.String()
	}

	// 普通用户不得访问积分管理接口的任何读写入口
	for _, call := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/points/admin/options", ""},
		{http.MethodPut, "/api/points/admin/options", `{"key":"points_setting.enabled","value":true}`},
		{http.MethodGet, "/api/points/admin/registration-rewards", ""},
		{http.MethodPut, "/api/points/admin/registration-rewards", `{"rules":[]}`},
	} {
		require.Contains(t, request(1, call.method, call.path, call.body), `"success":false`,
			"%s %s", call.method, call.path)
	}

	// 管理员可读积分管理配置与注册奖励
	require.Contains(t, request(2, http.MethodGet, "/api/points/admin/options", ""), `"success":true`)
	require.Contains(t, request(2, http.MethodGet, "/api/points/admin/registration-rewards", ""), `"success":true`)

	// 但 /api/option/ 仍是 RootAuth，管理员不能借它写任意配置
	require.Contains(t, request(2, http.MethodGet, "/api/option/", ""), `"success":false`)
	require.Contains(t, request(2, http.MethodPut, "/api/option/",
		`{"key":"checkin_setting.enabled","value":true}`), `"success":false`)

	// 管理员不能通过积分管理接口写入白名单外的键
	require.Contains(t, request(2, http.MethodPut, "/api/points/admin/options",
		`{"key":"SystemName","value":"hacked"}`), `"success":false`)
	var count int64
	require.NoError(t, db.Model(&model.Option{}).Where("`key` = ?", "SystemName").Count(&count).Error)
	require.Zero(t, count)

	// 超管既能用积分管理接口，也仍能访问 /api/option/
	require.Contains(t, request(3, http.MethodPut, "/api/points/admin/options",
		`{"key":"points_setting.enabled","value":true}`), `"success":true`)
	require.Contains(t, request(3, http.MethodGet, "/api/option/", ""), `"success":true`)
	require.Contains(t, request(3, http.MethodPut, "/api/points/admin/registration-rewards",
		`{"rules":[]}`), `"success":true`)
}
