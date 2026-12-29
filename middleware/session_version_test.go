package middleware

import (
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

func setupSessionVersionTest(t *testing.T) (*gin.Engine, *model.User) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dsn := "file:sessionver-" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()) + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))

	prevDB := model.DB
	prevRedis := common.RedisEnabled
	prevSecret := common.SessionSecret
	prevSecure := common.SessionCookieSecure
	model.DB = db
	common.RedisEnabled = false
	common.SessionSecret = "session-version-test-secret"
	common.SessionCookieSecure = false
	t.Cleanup(func() {
		model.DB = prevDB
		common.RedisEnabled = prevRedis
		common.SessionSecret = prevSecret
		common.SessionCookieSecure = prevSecure
	})

	user := &model.User{
		Username: "sv-user",
		Password: "x",
		Status:   common.UserStatusEnabled,
		Role:     common.RoleCommonUser,
		Group:    "default",
		AffCode:  "sv-aff",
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
	loginAt := func(c *gin.Context) int64 {
		if raw := c.Query("login_at"); raw != "" {
			if parsed, err := strconv.ParseInt(raw, 10, 64); err == nil && parsed > 0 {
				return parsed
			}
		}
		return common.GetTimestamp()
	}
	engine.GET("/login", func(c *gin.Context) {
		current, err := model.GetUserById(user.Id, false)
		if err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		session := sessions.Default(c)
		session.Set("id", current.Id)
		session.Set("username", current.Username)
		session.Set("role", current.Role)
		session.Set("status", current.Status)
		session.Set("group", current.Group)
		session.Set("sv", current.SessionVersion)
		session.Set("login_at", loginAt(c))
		if err := session.Save(); err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.Status(http.StatusOK)
	})
	// 模拟部署前签发、不含 sv 的旧会话
	engine.GET("/login-legacy", func(c *gin.Context) {
		current, err := model.GetUserById(user.Id, false)
		if err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		session := sessions.Default(c)
		session.Set("id", current.Id)
		session.Set("username", current.Username)
		session.Set("role", current.Role)
		session.Set("status", current.Status)
		session.Set("group", current.Group)
		session.Set("login_at", loginAt(c))
		if err := session.Save(); err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.Status(http.StatusOK)
	})
	engine.GET("/protected", UserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})
	engine.GET("/token-or-user", TokenOrUserAuth(), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true, "id": c.GetInt("id")})
	})
	return engine, user
}

func loginCookie(t *testing.T, engine *gin.Engine, path string) *http.Cookie {
	t.Helper()
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	require.Equal(t, http.StatusOK, rec.Code)
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == "session" {
			return ck
		}
	}
	t.Fatalf("%s 没有下发 session cookie", path)
	return nil
}

func requestWithCookie(engine *gin.Engine, path string, cookie *http.Cookie, userId int) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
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

func TestUserAuthRejectsSessionAfterVersionBump(t *testing.T) {
	engine, user := setupSessionVersionTest(t)
	cookie := loginCookie(t, engine, "/login")

	rec := requestWithCookie(engine, "/protected", cookie, user.Id)
	require.Equal(t, http.StatusOK, rec.Code)

	require.NoError(t, model.IncrementUserSessionVersion(user.Id))
	rec = requestWithCookie(engine, "/protected", cookie, user.Id)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	for _, cleared := range rec.Result().Cookies() {
		require.NotEqual(t, "session", cleared.Name, "版本不匹配时不应清 cookie，避免误删刚刷新的会话")
	}

	// 其他设备用新版本重新登录后正常
	fresh := loginCookie(t, engine, "/login")
	rec = requestWithCookie(engine, "/protected", fresh, user.Id)
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestUserAuthAllowsLegacySessionUntilVersionBumped(t *testing.T) {
	engine, user := setupSessionVersionTest(t)
	legacy := loginCookie(t, engine, "/login-legacy")

	rec := requestWithCookie(engine, "/protected", legacy, user.Id)
	require.Equal(t, http.StatusOK, rec.Code)

	require.NoError(t, model.IncrementUserSessionVersion(user.Id))
	rec = requestWithCookie(engine, "/protected", legacy, user.Id)
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

// 任何 session.Save()（例如无需登录的 /api/oauth/state）都会重签 cookie 的 Max-Age，
// 但绝对有效期必须以登录时的 login_at 为准，不能因此无限续期。
func TestSessionLifetimeCannotBeExtendedBySessionSave(t *testing.T) {
	engine, user := setupSessionVersionTest(t)
	engine.GET("/touch", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set("touched", true)
		if err := session.Save(); err != nil {
			c.Status(http.StatusInternalServerError)
			return
		}
		c.Status(http.StatusOK)
	})

	expiredAt := common.GetTimestamp() - int64(common.SessionMaxAgeSeconds) - 60
	cookie := loginCookie(t, engine, "/login?login_at="+strconv.FormatInt(expiredAt, 10))
	require.Equal(t, http.StatusUnauthorized,
		requestWithCookie(engine, "/protected", cookie, user.Id).Code)

	touchResp := requestWithCookie(engine, "/touch", cookie, 0)
	require.Equal(t, http.StatusOK, touchResp.Code)
	var renewed *http.Cookie
	for _, ck := range touchResp.Result().Cookies() {
		if ck.Name == "session" {
			renewed = ck
		}
	}
	require.NotNil(t, renewed, "session.Save 应重新签发 cookie")
	require.Equal(t, http.StatusUnauthorized,
		requestWithCookie(engine, "/protected", renewed, user.Id).Code,
		"重新 Save 不能延长以 login_at 为准的绝对有效期")
}

func TestTokenOrUserAuthUsesDatabaseStatusAndVersion(t *testing.T) {
	engine, user := setupSessionVersionTest(t)
	cookie := loginCookie(t, engine, "/login")

	rec := requestWithCookie(engine, "/token-or-user", cookie, 0)
	require.Equal(t, http.StatusOK, rec.Code)

	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Update("status", common.UserStatusDisabled).Error)
	rec = requestWithCookie(engine, "/token-or-user", cookie, 0)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", user.Id).
		Update("status", common.UserStatusEnabled).Error)
	require.NoError(t, model.IncrementUserSessionVersion(user.Id))
	rec = requestWithCookie(engine, "/token-or-user", cookie, 0)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	fresh := loginCookie(t, engine, "/login")
	rec = requestWithCookie(engine, "/token-or-user", fresh, 0)
	require.Equal(t, http.StatusOK, rec.Code)
}
