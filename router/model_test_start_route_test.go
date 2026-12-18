package router

import (
	"net/http"
	"net/http/httptest"
	"net/url"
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

func TestModelTestStartAcceptsBrowserSessionWithoutUserHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))
	prevDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = prevDB
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	user := model.User{
		Id:       7,
		Username: "model-test-browser",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		AffCode:  "model-test-browser-aff",
		Group:    "default",
	}
	require.NoError(t, db.Create(&user).Error)
	t.Setenv("MST_TEST_SITE_URL", "https://test.example.com")
	t.Setenv("MST_SSO_SECRET", "01234567890123456789012345678901")

	engine := gin.New()
	engine.Use(sessions.Sessions("session", cookie.NewStore([]byte("test-cookie-secret"))))
	engine.GET("/__test_login", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set("id", user.Id)
		session.Set("username", user.Username)
		session.Set("role", user.Role)
		session.Set("status", user.Status)
		session.Set("group", user.Group)
		require.NoError(t, session.Save())
		c.Status(http.StatusNoContent)
	})
	SetApiRouter(engine)

	loginRecorder := httptest.NewRecorder()
	engine.ServeHTTP(loginRecorder, httptest.NewRequest(http.MethodGet, "/__test_login", nil))
	require.Equal(t, http.StatusNoContent, loginRecorder.Code)
	cookies := loginRecorder.Result().Cookies()
	require.NotEmpty(t, cookies)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/model-test/start", nil)
	request.AddCookie(cookies[0])
	engine.ServeHTTP(recorder, request)

	require.Equal(t, http.StatusFound, recorder.Code, recorder.Body.String())
	location, err := url.Parse(recorder.Header().Get("Location"))
	require.NoError(t, err)
	require.Equal(t, "test.example.com", location.Host)
	require.Equal(t, "/api/auth/callback", location.Path)
	require.NotEmpty(t, location.Query().Get("token"))
	require.False(t, strings.Contains(recorder.Body.String(), "New-Api-User"))

	// Without either a browser session or the API request header the route
	// must still reject the caller.
	unauthenticated := httptest.NewRecorder()
	engine.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/api/model-test/start", nil))
	require.Equal(t, http.StatusUnauthorized, unauthenticated.Code)
}
