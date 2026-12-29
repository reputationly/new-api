package controller

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupSessionControllerTest(t *testing.T) (*gin.Engine, *model.User) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := "file:controller-session-" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))

	prevDB := model.DB
	prevRedis := common.RedisEnabled
	prevSecret := common.SessionSecret
	prevSecure := common.SessionCookieSecure
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "controller-session-test-secret"
	common.SessionCookieSecure = false
	t.Cleanup(func() {
		model.DB = prevDB
		common.RedisEnabled = prevRedis
		common.SessionSecret = prevSecret
		common.SessionCookieSecure = prevSecure
	})

	hashed, err := common.Password2Hash("oldpass123")
	require.NoError(t, err)
	user := &model.User{
		Username:       "controller-session-user",
		Password:       hashed,
		Status:         common.UserStatusEnabled,
		Role:           common.RoleCommonUser,
		Group:          "default",
		AffCode:        "controller-session-aff",
		SessionVersion: 1,
	}
	require.NoError(t, db.Create(user).Error)

	store := cookie.NewStore([]byte(common.SessionSecret))
	store.Options(sessions.Options{
		Path:     "/",
		MaxAge:   common.SessionMaxAgeSeconds,
		HttpOnly: true,
		Secure:   common.SessionCookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
	engine := gin.New()
	engine.Use(sessions.Sessions("session", store))
	engine.GET("/test-login", func(c *gin.Context) {
		current, err := model.GetUserById(user.Id, false)
		if err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		sv := current.SessionVersion
		if raw := c.Query("sv"); raw != "" {
			parsed, err := strconv.Atoi(raw)
			if err != nil {
				c.Status(http.StatusBadRequest)
				return
			}
			sv = parsed
		}
		session := sessions.Default(c)
		session.Set("id", current.Id)
		session.Set("username", current.Username)
		session.Set("role", current.Role)
		session.Set("status", current.Status)
		session.Set("group", current.Group)
		session.Set("sv", sv)
		if err := session.Save(); err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.Status(http.StatusOK)
	})
	return engine, user
}

func sessionTestLogin(t *testing.T, engine *gin.Engine, query string) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test-login"+query, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == "session" {
			return ck
		}
	}
	t.Fatal("没有下发 session cookie")
	return nil
}

func sessionTestRequest(engine *gin.Engine, method, path, body string, cookie *http.Cookie, userId int) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if userId > 0 {
		req.Header.Set("New-Api-User", strconv.Itoa(userId))
	}
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, req)
	return rec
}

// 绑定接口不能只信 cookie 里的 id：改密码后旧 cookie 访问 /self 已是 401，
// 但同一个旧 cookie 仍能调用这些接口，所以它们必须走同一套查库 + 状态 + 版本校验。
func TestBindingHandlersRejectRevokedSession(t *testing.T) {
	engine, _ := setupSessionControllerTest(t)
	engine.POST("/email-bind", EmailBind)
	engine.POST("/wechat-bind", WeChatBind)
	engine.GET("/telegram-bind", TelegramBind)
	engine.GET("/oauth-bind", func(c *gin.Context) { handleOAuthBind(c, nil) })
	engine.GET("/github-bind", GitHubBind)
	engine.GET("/discord-bind", DiscordBind)
	engine.GET("/linuxdo-bind", LinuxDoBind)
	engine.GET("/oidc-bind", OidcBind)
	engine.GET("/check-session", func(c *gin.Context) {
		if _, ok := requireSessionUser(c); !ok {
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	stale := sessionTestLogin(t, engine, "?sv=0")
	valid := sessionTestLogin(t, engine, "")

	for _, tc := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "邮箱绑定", method: http.MethodPost, path: "/email-bind", body: `{}`},
		{name: "微信绑定", method: http.MethodPost, path: "/wechat-bind", body: `{}`},
		{name: "Telegram 绑定", method: http.MethodGet, path: "/telegram-bind"},
		{name: "第三方 OAuth 绑定", method: http.MethodGet, path: "/oauth-bind"},
		{name: "GitHub 绑定", method: http.MethodGet, path: "/github-bind"},
		{name: "Discord 绑定", method: http.MethodGet, path: "/discord-bind"},
		{name: "LinuxDO 绑定", method: http.MethodGet, path: "/linuxdo-bind"},
		{name: "OIDC 绑定", method: http.MethodGet, path: "/oidc-bind"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := sessionTestRequest(engine, tc.method, tc.path, tc.body, stale, 0)
			require.Equal(t, http.StatusUnauthorized, rec.Code)
		})
	}

	require.Equal(t, http.StatusUnauthorized,
		sessionTestRequest(engine, http.MethodGet, "/check-session", "", stale, 0).Code)
	require.Equal(t, http.StatusOK,
		sessionTestRequest(engine, http.MethodGet, "/check-session", "", valid, 0).Code)
}

// 改密码只应踢掉其他设备：当前浏览器通过刷新 cookie 里的 sv 继续在线。
func TestPasswordChangeKeepsCurrentSessionAndRevokesOldCookie(t *testing.T) {
	engine, user := setupSessionControllerTest(t)
	engine.PUT("/self", middleware.UserAuth(), UpdateSelf)
	engine.GET("/protected", middleware.UserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	oldCookie := sessionTestLogin(t, engine, "")
	rec := sessionTestRequest(engine, http.MethodPut, "/self",
		`{"original_password":"oldpass123","password":"newpass1234"}`, oldCookie, user.Id)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"success":true`)

	updated, err := model.GetUserById(user.Id, true)
	require.NoError(t, err)
	require.Equal(t, 2, updated.SessionVersion)
	require.True(t, common.ValidatePasswordAndHash("newpass1234", updated.Password))

	var newCookie *http.Cookie
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == "session" {
			newCookie = ck
		}
	}
	require.NotNil(t, newCookie, "改密码后应下发刷新过 sv 的 session cookie")

	require.Equal(t, http.StatusUnauthorized,
		sessionTestRequest(engine, http.MethodGet, "/protected", "", oldCookie, user.Id).Code)
	require.Equal(t, http.StatusOK,
		sessionTestRequest(engine, http.MethodGet, "/protected", "", newCookie, user.Id).Code)
}
