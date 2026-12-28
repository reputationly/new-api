package oauth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
)

func TestGetUserInfoCapturesSubjectForNonSubMapping(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer access-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		writeOIDCTestJSON(w, map[string]any{
			"sub":                "u12",
			"preferred_username": "tester",
			"name":               "Test User",
			"email":              "tester@example.com",
		})
	}))
	t.Cleanup(server.Close)

	provider := NewGenericOAuthProvider(&model.CustomOAuthProvider{
		Name:             "Test",
		Slug:             "test",
		ClientId:         oidcTestClientID,
		UserInfoEndpoint: server.URL,
		UserIdField:      "email",
		UsernameField:    "preferred_username",
		DisplayNameField: "name",
		EmailField:       "email",
	})

	user, err := provider.GetUserInfo(context.Background(), &OAuthToken{
		AccessToken: "access-token",
		TokenType:   "Bearer",
	})
	if err != nil {
		t.Fatalf("GetUserInfo: %v", err)
	}
	if user.ProviderUserID != "tester@example.com" {
		t.Fatalf("provider user id = %q, want email mapping", user.ProviderUserID)
	}
	if user.Subject != "u12" {
		t.Fatalf("userinfo subject = %q, want u12", user.Subject)
	}
	if err := provider.VerifyUserInfoSubject("u12", user); err != nil {
		t.Fatalf("matching subject should pass even with email mapping: %v", err)
	}
	if err := provider.VerifyUserInfoSubject("u-other", user); err == nil {
		t.Fatal("mismatched subject should fail even with email mapping")
	}
}
