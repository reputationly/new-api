package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

type oauthSessionProbe struct {
	OAuthState any `json:"oauth_state"`
	OAuthNonce any `json:"oauth_nonce"`
	Username   any `json:"username"`
	ID         any `json:"id"`
}

func runOAuthCallbackWithSessionProbe(
	t *testing.T,
	provider *oidcHandlerTestProvider,
	slug string,
	seedUser *model.User,
) (oauthHandlerTestResult, oauthSessionProbe) {
	t.Helper()
	oauth.Register(slug, provider)
	t.Cleanup(func() { oauth.Unregister(slug) })

	engine := newOAuthTestEngine()
	engine.GET("/seed", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set("oauth_state", "state-123")
		session.Set("oauth_nonce", "nonce-123")
		if seedUser != nil {
			session.Set("id", seedUser.Id)
			session.Set("username", seedUser.Username)
			session.Set("sv", seedUser.SessionVersion)
			session.Set("login_at", common.GetTimestamp())
			seedPasswordVerification(session)
		}
		if err := session.Save(); err != nil {
			c.String(http.StatusInternalServerError, err.Error())
			return
		}
		c.Status(http.StatusOK)
	})
	engine.GET("/api/oauth/:provider", HandleOAuth)
	engine.GET("/session", func(c *gin.Context) {
		session := sessions.Default(c)
		c.JSON(http.StatusOK, gin.H{
			"oauth_state": session.Get("oauth_state"),
			"oauth_nonce": session.Get("oauth_nonce"),
			"username":    session.Get("username"),
			"id":          session.Get("id"),
		})
	})

	seedResp := httptest.NewRecorder()
	engine.ServeHTTP(seedResp, httptest.NewRequest(http.MethodGet, "/seed", nil))
	if seedResp.Code != http.StatusOK {
		t.Fatalf("seed session status = %d: %s", seedResp.Code, seedResp.Body.String())
	}
	seedCookies := seedResp.Result().Cookies()

	callbackReq := httptest.NewRequest(
		http.MethodGet,
		"/api/oauth/"+slug+"?code=code-123&state=state-123",
		nil,
	)
	for _, cookie := range seedCookies {
		callbackReq.AddCookie(cookie)
	}
	callbackResp := httptest.NewRecorder()
	engine.ServeHTTP(callbackResp, callbackReq)

	var result oauthHandlerTestResult
	if err := common.Unmarshal(callbackResp.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode callback response: %v", err)
	}

	probeReq := httptest.NewRequest(http.MethodGet, "/session", nil)
	cookies := callbackResp.Result().Cookies()
	if len(cookies) == 0 {
		cookies = seedCookies
	}
	for _, cookie := range cookies {
		probeReq.AddCookie(cookie)
	}
	probeResp := httptest.NewRecorder()
	engine.ServeHTTP(probeResp, probeReq)

	var session oauthSessionProbe
	if err := common.Unmarshal(probeResp.Body.Bytes(), &session); err != nil {
		t.Fatalf("decode session probe response: %v", err)
	}
	return result, session
}

func TestOAuthLoginSuccessCreatesUserAndClearsRequestState(t *testing.T) {
	db := setupRegisterTestDB(t)
	if err := i18n.Init(); err != nil {
		t.Fatalf("initialize i18n: %v", err)
	}

	const username = "oidc_login_user"
	provider := &oidcHandlerTestProvider{
		token:   &oauth.OAuthToken{AccessToken: "access-token", IDToken: "id-token"},
		subject: "u-oidc-login",
		userInfo: &oauth.OAuthUser{
			ProviderUserID: "u-oidc-login",
			Username:       username,
			DisplayName:    "OIDC Login",
		},
	}

	result, session := runOAuthCallbackWithSessionProbe(t, provider, "oidc-success-login", nil)
	if !result.Success {
		t.Fatalf("login callback should succeed: %+v", result)
	}
	if provider.gotNonce != "nonce-123" || provider.gotSubject != "u-oidc-login" {
		t.Fatalf("verification inputs: nonce=%q subject=%q", provider.gotNonce, provider.gotSubject)
	}
	if session.OAuthState != nil || session.OAuthNonce != nil {
		t.Fatalf("OAuth request state should be cleared after login: %+v", session)
	}
	if session.Username != username {
		t.Fatalf("session username = %v, want %s", session.Username, username)
	}
	if got, ok := result.Data["has_password"].(bool); !ok || got {
		t.Fatalf("new OAuth user has_password = %v, want false", result.Data["has_password"])
	}
	if _, ok := result.Data["password"]; ok {
		t.Fatal("login response must not expose password hash")
	}

	var user model.User
	if err := db.Where("username = ?", username).First(&user).Error; err != nil {
		t.Fatalf("load created user: %v", err)
	}
	if user.OidcId != "u-oidc-login" {
		t.Fatalf("created user oidc_id = %q, want u-oidc-login", user.OidcId)
	}
}

func TestOAuthBindSuccessLinksIdentityAndClearsRequestState(t *testing.T) {
	db := setupRegisterTestDB(t)
	if err := i18n.Init(); err != nil {
		t.Fatalf("initialize i18n: %v", err)
	}

	user := &model.User{
		Username: "bind-victim",
		Password: "hashed-placeholder",
		Role:     common.RoleCommonUser,
		Status:   common.UserStatusEnabled,
		AffCode:  "bindaff",
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("seed bind user: %v", err)
	}

	provider := &oidcHandlerTestProvider{
		token:    &oauth.OAuthToken{AccessToken: "access-token", IDToken: "id-token"},
		subject:  "u-oidc-bind",
		userInfo: &oauth.OAuthUser{ProviderUserID: "u-oidc-bind"},
	}

	result, session := runOAuthCallbackWithSessionProbe(t, provider, "oidc-success-bind", user)
	if !result.Success {
		t.Fatalf("bind callback should succeed: %+v", result)
	}
	if result.Data["action"] != "bind" {
		t.Fatalf("bind callback data = %+v, want action=bind", result.Data)
	}
	if provider.gotNonce != "nonce-123" || provider.gotSubject != "u-oidc-bind" {
		t.Fatalf("verification inputs: nonce=%q subject=%q", provider.gotNonce, provider.gotSubject)
	}
	if session.OAuthState != nil || session.OAuthNonce != nil {
		t.Fatalf("OAuth request state should be cleared after binding: %+v", session)
	}
	if session.Username != user.Username {
		t.Fatalf("session username = %v, want %s", session.Username, user.Username)
	}

	var updated model.User
	if err := db.First(&updated, user.Id).Error; err != nil {
		t.Fatalf("load bound user: %v", err)
	}
	if updated.OidcId != "u-oidc-bind" {
		t.Fatalf("bound user oidc_id = %q, want u-oidc-bind", updated.OidcId)
	}
}
