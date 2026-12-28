package oauth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/golang-jwt/jwt/v5"
)

const (
	oidcTestClientID = "whaihub-portal"
	oidcTestKeyID    = "test-key"
)

var (
	oidcTestKeyOnce sync.Once
	oidcTestKey     *rsa.PrivateKey
	oidcTestKeyErr  error
)

func getOIDCTestKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	oidcTestKeyOnce.Do(func() {
		oidcTestKey, oidcTestKeyErr = rsa.GenerateKey(rand.Reader, 2048)
	})
	if oidcTestKeyErr != nil {
		t.Fatalf("generate RSA key: %v", oidcTestKeyErr)
	}
	return oidcTestKey
}

func writeOIDCTestJSON(w http.ResponseWriter, value any) {
	data, err := common.Marshal(value)
	if err != nil {
		http.Error(w, "encode response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func newOIDCTestServer(t *testing.T, privateKey *rsa.PrivateKey) string {
	t.Helper()
	t.Cleanup(resetOIDCCacheForTest)
	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeOIDCTestJSON(w, map[string]any{
			"issuer":   server.URL,
			"jwks_uri": server.URL + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		publicKey := &privateKey.PublicKey
		writeOIDCTestJSON(w, map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
				"kid": oidcTestKeyID,
				"n":   base64.RawURLEncoding.EncodeToString(publicKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(publicKey.E)).Bytes()),
			}},
		})
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

func resetOIDCCacheForTest() {
	oidcMetadataCacheMu.Lock()
	oidcDiscoveryCache = make(map[string]cachedOIDCDiscovery)
	oidcJWKSCache = make(map[string]cachedOIDCJWKS)
	oidcMetadataCacheMu.Unlock()
}

func newOIDCTestProvider(issuerURL string) *GenericOAuthProvider {
	return NewGenericOAuthProvider(&model.CustomOAuthProvider{
		ClientId:  oidcTestClientID,
		WellKnown: issuerURL + "/.well-known/openid-configuration",
	})
}

func oidcTestClaims(issuer, nonce string, expiresAt, issuedAt time.Time) jwt.MapClaims {
	return jwt.MapClaims{
		"iss":   issuer,
		"sub":   "u12",
		"aud":   oidcTestClientID,
		"nonce": nonce,
		"exp":   expiresAt.Unix(),
		"iat":   issuedAt.Unix(),
	}
}

func signOIDCTestToken(t *testing.T, privateKey *rsa.PrivateKey, keyID string, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	if keyID != "" {
		token.Header["kid"] = keyID
	}
	signed, err := token.SignedString(privateKey)
	if err != nil {
		t.Fatalf("sign id_token: %v", err)
	}
	return signed
}

func TestVerifyIDTokenSkipsProvidersWithoutDiscovery(t *testing.T) {
	provider := NewGenericOAuthProvider(&model.CustomOAuthProvider{ClientId: oidcTestClientID})

	subject, err := provider.VerifyIDToken(context.Background(), &OAuthToken{}, "nonce")
	if err != nil {
		t.Fatalf("provider without discovery should keep OAuth2 behavior: %v", err)
	}
	if subject != "" {
		t.Fatalf("provider without discovery should not return a subject, got %q", subject)
	}
}

func TestVerifyIDTokenValid(t *testing.T) {
	privateKey := getOIDCTestKey(t)
	issuerURL := newOIDCTestServer(t, privateKey)
	provider := newOIDCTestProvider(issuerURL)
	now := time.Now()
	token := &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID,
		oidcTestClaims(issuerURL, "nonce-123", now.Add(5*time.Minute), now))}

	subject, err := provider.VerifyIDToken(context.Background(), token, "nonce-123")
	if err != nil {
		t.Fatalf("valid id_token should pass: %v", err)
	}
	if subject != "u12" {
		t.Fatalf("verified subject = %q, want u12", subject)
	}
}

func TestVerifyIDTokenRejectsInvalidTokens(t *testing.T) {
	privateKey := getOIDCTestKey(t)
	issuerURL := newOIDCTestServer(t, privateKey)
	provider := newOIDCTestProvider(issuerURL)
	now := time.Now()
	validFrom := now.Add(-time.Minute)
	validUntil := now.Add(5 * time.Minute)
	validNonce := "nonce-123"
	validToken := func() *OAuthToken {
		return &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID,
			oidcTestClaims(issuerURL, validNonce, validUntil, validFrom))}
	}

	tests := []struct {
		name  string
		token func() *OAuthToken
		nonce string
	}{
		{
			name:  "missing id_token",
			token: func() *OAuthToken { return &OAuthToken{} },
			nonce: validNonce,
		},
		{
			name:  "missing session nonce",
			token: validToken,
			nonce: "",
		},
		{
			name: "missing subject",
			token: func() *OAuthToken {
				claims := oidcTestClaims(issuerURL, validNonce, validUntil, validFrom)
				delete(claims, "sub")
				return &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID, claims)}
			},
			nonce: validNonce,
		},
		{
			name: "wrong nonce",
			token: func() *OAuthToken {
				return &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID,
					oidcTestClaims(issuerURL, "other-nonce", validUntil, validFrom))}
			},
			nonce: validNonce,
		},
		{
			name: "wrong issuer",
			token: func() *OAuthToken {
				return &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID,
					oidcTestClaims("https://other-issuer.example", validNonce, validUntil, validFrom))}
			},
			nonce: validNonce,
		},
		{
			name: "wrong audience",
			token: func() *OAuthToken {
				claims := oidcTestClaims(issuerURL, validNonce, validUntil, validFrom)
				claims["aud"] = "another-client"
				return &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID, claims)}
			},
			nonce: validNonce,
		},
		{
			name: "unknown key id",
			token: func() *OAuthToken {
				return &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, "other-key",
					oidcTestClaims(issuerURL, validNonce, validUntil, validFrom))}
			},
			nonce: validNonce,
		},
		{
			name: "expired beyond clock skew",
			token: func() *OAuthToken {
				return &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID,
					oidcTestClaims(issuerURL, validNonce, now.Add(-2*time.Minute), now.Add(-5*time.Minute)))}
			},
			nonce: validNonce,
		},
		{
			name: "bad signature",
			token: func() *OAuthToken {
				otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
				if err != nil {
					t.Fatalf("generate second RSA key: %v", err)
				}
				return &OAuthToken{IDToken: signOIDCTestToken(t, otherKey, oidcTestKeyID,
					oidcTestClaims(issuerURL, validNonce, validUntil, validFrom))}
			},
			nonce: validNonce,
		},
		{
			name: "HS256 token",
			token: func() *OAuthToken {
				token := jwt.NewWithClaims(jwt.SigningMethodHS256,
					oidcTestClaims(issuerURL, validNonce, validUntil, validFrom))
				token.Header["kid"] = oidcTestKeyID
				signed, err := token.SignedString([]byte("not-an-rsa-key"))
				if err != nil {
					t.Fatalf("sign HS256 token: %v", err)
				}
				return &OAuthToken{IDToken: signed}
			},
			nonce: validNonce,
		},
		{
			name: "alg none token",
			token: func() *OAuthToken {
				token := jwt.NewWithClaims(jwt.SigningMethodNone,
					oidcTestClaims(issuerURL, validNonce, validUntil, validFrom))
				token.Header["kid"] = oidcTestKeyID
				signed, err := token.SignedString(jwt.UnsafeAllowNoneSignatureType)
				if err != nil {
					t.Fatalf("sign alg none token: %v", err)
				}
				return &OAuthToken{IDToken: signed}
			},
			nonce: validNonce,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := provider.VerifyIDToken(context.Background(), tc.token(), tc.nonce); err == nil {
				t.Fatal("expected id_token verification to fail")
			}
		})
	}
}

func TestVerifyIDTokenAllowsConfiguredClockSkew(t *testing.T) {
	privateKey := getOIDCTestKey(t)
	issuerURL := newOIDCTestServer(t, privateKey)
	provider := newOIDCTestProvider(issuerURL)
	now := time.Now()
	token := &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID,
		oidcTestClaims(issuerURL, "nonce-123", now.Add(-30*time.Second), now.Add(-5*time.Minute)))}

	if _, err := provider.VerifyIDToken(context.Background(), token, "nonce-123"); err != nil {
		t.Fatalf("expiry within 60s clock skew should pass: %v", err)
	}
}

func TestVerifyIDTokenRejectsUnavailableDiscovery(t *testing.T) {
	privateKey := getOIDCTestKey(t)
	issuerURL := newOIDCTestServer(t, privateKey)
	provider := NewGenericOAuthProvider(&model.CustomOAuthProvider{
		ClientId:  oidcTestClientID,
		WellKnown: issuerURL + "/missing-discovery",
	})
	now := time.Now()
	token := &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID,
		oidcTestClaims(issuerURL, "nonce-123", now.Add(5*time.Minute), now))}

	if _, err := provider.VerifyIDToken(context.Background(), token, "nonce-123"); err == nil {
		t.Fatal("expected discovery failure to reject login")
	}
}

func TestVerifyIDTokenDoesNotCacheInvalidDiscovery(t *testing.T) {
	resetOIDCCacheForTest()
	t.Cleanup(resetOIDCCacheForTest)

	privateKey := getOIDCTestKey(t)
	var invalid atomic.Bool
	invalid.Store(true)
	var discoveryHits atomic.Int32
	mux := http.NewServeMux()
	var server *httptest.Server
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		discoveryHits.Add(1)
		if invalid.Load() {
			writeOIDCTestJSON(w, map[string]any{"code": 500})
			return
		}
		writeOIDCTestJSON(w, map[string]any{
			"issuer":   server.URL,
			"jwks_uri": server.URL + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		publicKey := &privateKey.PublicKey
		writeOIDCTestJSON(w, map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
				"kid": oidcTestKeyID,
				"n":   base64.RawURLEncoding.EncodeToString(publicKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(publicKey.E)).Bytes()),
			}},
		})
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)

	provider := newOIDCTestProvider(server.URL)
	now := time.Now()
	token := &OAuthToken{IDToken: signOIDCTestToken(t, privateKey, oidcTestKeyID,
		oidcTestClaims(server.URL, "nonce-123", now.Add(5*time.Minute), now))}

	if _, err := provider.VerifyIDToken(context.Background(), token, "nonce-123"); err == nil {
		t.Fatal("invalid discovery document should reject login")
	}
	invalid.Store(false)
	subject, err := provider.VerifyIDToken(context.Background(), token, "nonce-123")
	if err != nil {
		t.Fatalf("valid discovery should not be blocked by previously cached invalid document: %v", err)
	}
	if subject != "u12" {
		t.Fatalf("verified subject = %q, want u12", subject)
	}
	if discoveryHits.Load() != 2 {
		t.Fatalf("invalid discovery must not be cached; discovery hits = %d, want 2", discoveryHits.Load())
	}
}

func TestVerifyUserInfoSubject(t *testing.T) {
	tests := []struct {
		name    string
		subject string
		user    *OAuthUser
		wantErr bool
	}{
		{
			name:    "matching subject with non-sub mapping",
			subject: "u12",
			user:    &OAuthUser{ProviderUserID: "tester@example.com", Subject: "u12"},
		},
		{
			name:    "mismatched subject with non-sub mapping",
			subject: "u12",
			user:    &OAuthUser{ProviderUserID: "tester@example.com", Subject: "u99"},
			wantErr: true,
		},
		{
			name:    "missing id_token subject",
			subject: "",
			user:    &OAuthUser{Subject: "u12"},
			wantErr: true,
		},
		{
			name:    "missing userinfo",
			subject: "u12",
			wantErr: true,
		},
		{
			name:    "non-standard userinfo without sub is unchanged",
			subject: "u12",
			user:    &OAuthUser{ProviderUserID: "12"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			provider := NewGenericOAuthProvider(&model.CustomOAuthProvider{})
			err := provider.VerifyUserInfoSubject(tc.subject, tc.user)
			if (err != nil) != tc.wantErr {
				t.Fatalf("VerifyUserInfoSubject() error = %v, wantErr = %v", err, tc.wantErr)
			}
		})
	}
}

func TestVerifyIDTokenCachesMetadataAndRefreshesForRotatedKey(t *testing.T) {
	resetOIDCCacheForTest()
	t.Cleanup(resetOIDCCacheForTest)

	keyA := getOIDCTestKey(t)
	keyB, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rotated RSA key: %v", err)
	}

	var (
		discoveryHits atomic.Int32
		jwksHits      atomic.Int32
		keyMu         sync.Mutex
		currentKey    = keyA
		currentKid    = "key-a"
	)
	var server *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		discoveryHits.Add(1)
		writeOIDCTestJSON(w, map[string]any{
			"issuer":   server.URL,
			"jwks_uri": server.URL + "/jwks",
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		jwksHits.Add(1)
		keyMu.Lock()
		key := currentKey
		kid := currentKid
		keyMu.Unlock()
		publicKey := &key.PublicKey
		writeOIDCTestJSON(w, map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
				"kid": kid,
				"n":   base64.RawURLEncoding.EncodeToString(publicKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(publicKey.E)).Bytes()),
			}},
		})
	})
	server = httptest.NewServer(mux)
	t.Cleanup(server.Close)

	provider := newOIDCTestProvider(server.URL)
	now := time.Now()
	tokenA := &OAuthToken{IDToken: signOIDCTestToken(t, keyA, "key-a",
		oidcTestClaims(server.URL, "nonce-123", now.Add(5*time.Minute), now))}
	for i := 0; i < 2; i++ {
		subject, err := provider.VerifyIDToken(context.Background(), tokenA, "nonce-123")
		if err != nil {
			t.Fatalf("valid cached verification %d failed: %v", i+1, err)
		}
		if subject != "u12" {
			t.Fatalf("verified subject = %q, want u12", subject)
		}
	}
	if discoveryHits.Load() != 1 || jwksHits.Load() != 1 {
		t.Fatalf("metadata should be cached after first login: discovery=%d jwks=%d",
			discoveryHits.Load(), jwksHits.Load())
	}

	keyMu.Lock()
	currentKey = keyB
	currentKid = "key-b"
	keyMu.Unlock()
	tokenB := &OAuthToken{IDToken: signOIDCTestToken(t, keyB, "key-b",
		oidcTestClaims(server.URL, "nonce-123", now.Add(5*time.Minute), now))}
	if _, err := provider.VerifyIDToken(context.Background(), tokenB, "nonce-123"); err != nil {
		t.Fatalf("rotated key should trigger a JWKS refresh and verify: %v", err)
	}
	if discoveryHits.Load() != 1 {
		t.Fatalf("discovery should still come from cache, got %d hits", discoveryHits.Load())
	}
	if jwksHits.Load() != 2 {
		t.Fatalf("new kid should refresh JWKS once, got %d hits", jwksHits.Load())
	}

	oidcMetadataCacheMu.Lock()
	discoveryKey := strings.TrimSpace(provider.GetConfig().WellKnown)
	discoveryEntry := oidcDiscoveryCache[discoveryKey]
	discoveryEntry.expiresAt = time.Now().Add(-time.Second)
	oidcDiscoveryCache[discoveryKey] = discoveryEntry
	jwksKey := strings.TrimSpace(server.URL + "/jwks")
	jwksEntry := oidcJWKSCache[jwksKey]
	jwksEntry.expiresAt = time.Now().Add(-time.Second)
	oidcJWKSCache[jwksKey] = jwksEntry
	oidcMetadataCacheMu.Unlock()

	if _, err := provider.VerifyIDToken(context.Background(), tokenB, "nonce-123"); err != nil {
		t.Fatalf("expired cache should refresh and verify: %v", err)
	}
	if discoveryHits.Load() != 2 || jwksHits.Load() != 3 {
		t.Fatalf("expired metadata should be refreshed: discovery=%d jwks=%d",
			discoveryHits.Load(), jwksHits.Load())
	}
}
