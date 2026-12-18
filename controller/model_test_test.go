package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

func TestSignModelTestToken(t *testing.T) {
	secret := "01234567890123456789012345678901"
	now := time.Unix(1_800_000_000, 0)
	tokenString, err := signModelTestToken("42", 10, 1, secret, now)
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	})
	if err != nil || !token.Valid {
		t.Fatalf("parse token: %v", err)
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		t.Fatal("unexpected claims type")
	}
	checks := map[string]interface{}{
		"iss":    "new-api",
		"aud":    "model-service-test",
		"sub":    "42",
		"role":   float64(10),
		"status": float64(1),
	}
	for key, want := range checks {
		if got := claims[key]; got != want {
			t.Fatalf("claim %s = %#v, want %#v", key, got, want)
		}
	}
	if claims["exp"].(float64)-claims["iat"].(float64) != 120 {
		t.Fatalf("unexpected token lifetime")
	}
}

func TestStartModelTestRedirectsWithScopedToken(t *testing.T) {
	secret := "01234567890123456789012345678901"
	t.Setenv("MST_TEST_SITE_URL", "https://test.example.com")
	t.Setenv("MST_SSO_SECRET", secret)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/model-test/start", nil)
	c.Set("id", 42)
	c.Set("role", 0)
	StartModelTest(c)

	if recorder.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d: %s", recorder.Code, http.StatusFound, recorder.Body.String())
	}
	location, err := url.Parse(recorder.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse location: %v", err)
	}
	if location.Host != "test.example.com" || location.Path != "/api/auth/callback" {
		t.Fatalf("unexpected callback URL: %s", location.String())
	}
	tokenString := location.Query().Get("token")
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		return []byte(secret), nil
	})
	if err != nil || !token.Valid {
		t.Fatalf("parse callback token: %v", err)
	}
	claims := token.Claims.(jwt.MapClaims)
	if claims["sub"] != "42" || claims["aud"] != "model-service-test" || claims["status"] != float64(1) {
		t.Fatalf("unexpected claims: %#v", claims)
	}
}

func TestStartModelTestPreservesEmbedFlag(t *testing.T) {
	secret := "01234567890123456789012345678901"
	t.Setenv("MST_TEST_SITE_URL", "https://test.example.com")
	t.Setenv("MST_SSO_SECRET", secret)

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/model-test/start?embed=1", nil)
	c.Set("id", 42)
	c.Set("role", 0)
	StartModelTest(c)

	if recorder.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusFound)
	}
	location, err := url.Parse(recorder.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse location: %v", err)
	}
	if location.Query().Get("embed") != "1" {
		t.Fatalf("embed flag missing from callback URL: %s", location.String())
	}
}

func TestStartModelTestRequiresConfiguration(t *testing.T) {
	t.Setenv("MST_TEST_SITE_URL", "")
	t.Setenv("MST_SSO_SECRET", "")
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/model-test/start", nil)
	StartModelTest(c)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if strings.TrimSpace(recorder.Body.String()) == "" || body["success"] != false {
		t.Fatalf("unexpected response: %s", recorder.Body.String())
	}
}
