package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
)

type oidcHandlerTestProvider struct {
	token          *oauth.OAuthToken
	subject        string
	verifyErr      error
	userInfo       *oauth.OAuthUser
	userInfoErr    error
	subjectErr     error
	gotNonce       string
	gotSubject     string
	userInfoCalled bool
}

func (p *oidcHandlerTestProvider) GetName() string           { return "OIDC Test" }
func (p *oidcHandlerTestProvider) IsEnabled() bool           { return true }
func (p *oidcHandlerTestProvider) GetProviderPrefix() string { return "oidc_test_" }

func (p *oidcHandlerTestProvider) ExchangeToken(context.Context, string, *gin.Context) (*oauth.OAuthToken, error) {
	return p.token, nil
}

func (p *oidcHandlerTestProvider) GetUserInfo(context.Context, *oauth.OAuthToken) (*oauth.OAuthUser, error) {
	p.userInfoCalled = true
	return p.userInfo, p.userInfoErr
}

func (p *oidcHandlerTestProvider) IsUserIDTaken(string) bool { return false }

func (p *oidcHandlerTestProvider) FillUserByProviderID(*model.User, string) error { return nil }

func (p *oidcHandlerTestProvider) SetProviderUserID(user *model.User, providerUserID string) {
	user.OidcId = providerUserID
}

func (p *oidcHandlerTestProvider) VerifyIDToken(_ context.Context, _ *oauth.OAuthToken, nonce string) (string, error) {
	p.gotNonce = nonce
	return p.subject, p.verifyErr
}

func (p *oidcHandlerTestProvider) VerifyUserInfoSubject(subject string, _ *oauth.OAuthUser) error {
	p.gotSubject = subject
	return p.subjectErr
}

func newOAuthTestEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(sessions.Sessions("oauth-test-session", cookie.NewStore([]byte("oauth-test-secret"))))
	return engine
}

// seedPasswordVerification 模拟用户刚用登录密码确认过身份，绑定入口才会放行。
func seedPasswordVerification(session sessions.Session) {
	session.Set(SecureVerificationSessionKey, common.GetTimestamp())
	session.Set(secureVerificationMethodSessionKey, middleware.VerificationMethodPassword)
}

type oauthHandlerTestResult struct {
	Success bool           `json:"success"`
	Message string         `json:"message"`
	Data    map[string]any `json:"data"`
}

func runOAuthCallback(t *testing.T, provider *oidcHandlerTestProvider, slug string, bind bool) oauthHandlerTestResult {
	t.Helper()
	oauth.Register(slug, provider)
	t.Cleanup(func() { oauth.Unregister(slug) })

	// bind 分支走的是已登录用户：给会话和数据库准备一个仍有效的用户，
	// 否则绑定入口会在校验 session_version 时先返回 401，测不到后面的 id_token 校验。
	var bindUser *model.User
	if bind {
		_, bindUser = setupSessionControllerTest(t)
	}

	engine := newOAuthTestEngine()
	engine.GET("/seed", func(c *gin.Context) {
		session := sessions.Default(c)
		session.Set("oauth_state", "state-123")
		session.Set("oauth_nonce", "nonce-123")
		if bind {
			session.Set("id", bindUser.Id)
			session.Set("username", "bound-user")
			session.Set("sv", bindUser.SessionVersion)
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

	seedResp := httptest.NewRecorder()
	engine.ServeHTTP(seedResp, httptest.NewRequest(http.MethodGet, "/seed", nil))
	if seedResp.Code != http.StatusOK {
		t.Fatalf("seed session status = %d: %s", seedResp.Code, seedResp.Body.String())
	}

	callbackReq := httptest.NewRequest(
		http.MethodGet,
		"/api/oauth/"+slug+"?code=code-123&state=state-123",
		nil,
	)
	for _, c := range seedResp.Result().Cookies() {
		callbackReq.AddCookie(c)
	}
	callbackResp := httptest.NewRecorder()
	engine.ServeHTTP(callbackResp, callbackReq)

	var result oauthHandlerTestResult
	if err := common.Unmarshal(callbackResp.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode callback response: %v", err)
	}
	return result
}

func TestGenerateOAuthCodeStoresStateAndNonce(t *testing.T) {
	engine := newOAuthTestEngine()
	engine.GET("/api/oauth/state", GenerateOAuthCode)
	engine.GET("/probe", func(c *gin.Context) {
		session := sessions.Default(c)
		c.JSON(http.StatusOK, gin.H{
			"state": session.Get("oauth_state"),
			"nonce": session.Get("oauth_nonce"),
		})
	})

	stateResp := httptest.NewRecorder()
	engine.ServeHTTP(stateResp, httptest.NewRequest(http.MethodGet, "/api/oauth/state?include_nonce=1", nil))
	if stateResp.Code != http.StatusOK {
		t.Fatalf("state endpoint status = %d", stateResp.Code)
	}

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			State string `json:"state"`
			Nonce string `json:"nonce"`
		} `json:"data"`
	}
	if err := common.Unmarshal(stateResp.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode state response: %v", err)
	}
	if !payload.Success || payload.Data.State == "" || payload.Data.Nonce == "" {
		t.Fatalf("state response should contain state and nonce: %s", stateResp.Body.String())
	}
	if payload.Data.State == payload.Data.Nonce {
		t.Fatal("state and nonce must be different")
	}

	probeReq := httptest.NewRequest(http.MethodGet, "/probe", nil)
	for _, c := range stateResp.Result().Cookies() {
		probeReq.AddCookie(c)
	}
	probeResp := httptest.NewRecorder()
	engine.ServeHTTP(probeResp, probeReq)

	var stored struct {
		State string `json:"state"`
		Nonce string `json:"nonce"`
	}
	if err := common.Unmarshal(probeResp.Body.Bytes(), &stored); err != nil {
		t.Fatalf("decode stored session values: %v", err)
	}
	if stored.State != payload.Data.State || stored.Nonce != payload.Data.Nonce {
		t.Fatalf("session values do not match response: %+v", stored)
	}

	legacyResp := httptest.NewRecorder()
	engine.ServeHTTP(legacyResp, httptest.NewRequest(http.MethodGet, "/api/oauth/state", nil))
	var legacy struct {
		Success bool   `json:"success"`
		Data    string `json:"data"`
	}
	if err := common.Unmarshal(legacyResp.Body.Bytes(), &legacy); err != nil {
		t.Fatalf("decode legacy state response: %v", err)
	}
	if !legacy.Success || legacy.Data == "" {
		t.Fatalf("state endpoint without include_nonce should keep returning a state string: %s", legacyResp.Body.String())
	}
}

func TestHandleOAuthRejectsInvalidIDTokenForLoginAndBind(t *testing.T) {
	if err := i18n.Init(); err != nil {
		t.Fatalf("initialize i18n: %v", err)
	}

	tests := []struct {
		name string
		bind bool
	}{
		{name: "login"},
		{name: "bind", bind: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := &oidcHandlerTestProvider{
				token:       &oauth.OAuthToken{AccessToken: "access-token", IDToken: "id-token"},
				verifyErr:   errors.New("invalid signature"),
				userInfoErr: errors.New("userinfo must not be called after id_token verification fails"),
			}
			slug := "oidc-handler-test-" + tc.name
			result := runOAuthCallback(t, provider, slug, tc.bind)
			if result.Success {
				t.Fatal("callback should fail when id_token verification fails")
			}
			if provider.gotNonce != "nonce-123" {
				t.Fatalf("verification nonce = %q, want nonce-123", provider.gotNonce)
			}
			if provider.userInfoCalled {
				t.Fatal("userinfo must not be fetched after id_token verification fails")
			}
		})
	}
}

func TestHandleOAuthRejectsMismatchedUserInfoSubject(t *testing.T) {
	if err := i18n.Init(); err != nil {
		t.Fatalf("initialize i18n: %v", err)
	}

	tests := []struct {
		name string
		bind bool
	}{
		{name: "login"},
		{name: "bind", bind: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := &oidcHandlerTestProvider{
				token:      &oauth.OAuthToken{AccessToken: "access-token", IDToken: "id-token"},
				subject:    "u12",
				userInfo:   &oauth.OAuthUser{ProviderUserID: "u99"},
				subjectErr: errors.New("userinfo subject does not match id_token subject"),
			}
			result := runOAuthCallback(t, provider, "oidc-subject-test-"+tc.name, tc.bind)

			if result.Success {
				t.Fatal("callback should fail when userinfo subject does not match id_token")
			}
			if provider.gotSubject != "u12" {
				t.Fatalf("verified subject = %q, want u12", provider.gotSubject)
			}
			if !provider.userInfoCalled {
				t.Fatal("userinfo should be fetched before checking its subject")
			}
		})
	}
}
