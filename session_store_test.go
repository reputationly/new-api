package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/securecookie"
	"github.com/stretchr/testify/require"
)

// 会话只在浏览器侧按 MaxAge 清理是不够的：服务端必须同样拒绝超期 cookie，
// 否则被复制走的 cookie 仍能用 gorilla/securecookie 默认的 30 天。
func TestSessionStoreRejectsCookiesOlderThanMaxAge(t *testing.T) {
	previousSecret := common.SessionSecret
	common.SessionSecret = "session-store-expiry-test-secret"
	t.Cleanup(func() { common.SessionSecret = previousSecret })

	store := newSessionStore()
	values := map[interface{}]interface{}{"id": 7, "username": "alice"}
	now := time.Now()

	cases := []struct {
		name      string
		issuedAt  time.Time
		wantError bool
	}{
		{name: "刚签发的 cookie", issuedAt: now.Add(-1 * time.Hour)},
		{name: "6 天前签发的 cookie", issuedAt: now.Add(-6 * 24 * time.Hour)},
		{name: "超过 6 天 23 小时的 cookie", issuedAt: now.Add(-7 * 24 * time.Hour), wantError: true},
		{name: "29 天前签发的 cookie", issuedAt: now.Add(-29 * 24 * time.Hour), wantError: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			value := forgeSessionCookie(t, common.SessionSecret, "session", values, tc.issuedAt)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.AddCookie(&http.Cookie{Name: "session", Value: value})

			session, err := store.New(req, "session")
			if tc.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, 7, session.Values["id"])
		})
	}
}

// 浏览器侧属性与 SESSION_COOKIE_SECURE 开关保持一致。
func TestSessionStoreCookieAttributes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	previousSecret := common.SessionSecret
	previousSecure := common.SessionCookieSecure
	common.SessionSecret = "session-store-attribute-test-secret"
	t.Cleanup(func() {
		common.SessionSecret = previousSecret
		common.SessionCookieSecure = previousSecure
	})

	for _, secure := range []bool{true, false} {
		common.SessionCookieSecure = secure
		engine := gin.New()
		engine.Use(sessions.Sessions("session", newSessionStore()))
		engine.GET("/login", func(c *gin.Context) {
			session := sessions.Default(c)
			session.Set("id", 7)
			if err := session.Save(); err != nil {
				t.Errorf("save session: %v", err)
			}
			c.Status(http.StatusOK)
		})

		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/login", nil))
		require.Equal(t, http.StatusOK, recorder.Code)

		var cookie *http.Cookie
		for _, ck := range recorder.Result().Cookies() {
			if ck.Name == "session" {
				cookie = ck
				break
			}
		}
		require.NotNil(t, cookie, "secure=%v 时应下发 session cookie", secure)
		require.Equal(t, common.SessionMaxAgeSeconds, cookie.MaxAge)
		require.Equal(t, secure, cookie.Secure)
		require.True(t, cookie.HttpOnly)
		require.Equal(t, http.SameSiteStrictMode, cookie.SameSite)
		require.Equal(t, "/", cookie.Path)
	}
}

// forgeSessionCookie 用与 securecookie 相同的格式重新签一个指定签发时间的 cookie。
// 直接改 timestamp 需要重新计算 HMAC，这里复刻 Encode 的格式（name|ts|payload|mac）。
func forgeSessionCookie(t *testing.T, secret, name string, values map[interface{}]interface{}, issuedAt time.Time) string {
	t.Helper()
	codec := securecookie.New([]byte(secret), nil)
	encoded, err := codec.Encode(name, values)
	require.NoError(t, err)

	raw, err := base64.URLEncoding.DecodeString(encoded)
	require.NoError(t, err)
	parts := strings.SplitN(string(raw), "|", 3)
	require.Len(t, parts, 3)

	timestamp := strconv.FormatInt(issuedAt.Unix(), 10)
	payload := parts[1]
	mac := hmac.New(sha256.New, []byte(secret))
	_, err = mac.Write([]byte(name + "|" + timestamp + "|" + payload))
	require.NoError(t, err)

	forged := timestamp + "|" + payload + "|" + string(mac.Sum(nil))
	return base64.URLEncoding.EncodeToString([]byte(forged))
}
