package oauth

import (
	"context"
	"crypto/rsa"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/golang-jwt/jwt/v5"
)

const (
	oidcHTTPTimeout       = 10 * time.Second
	oidcClockSkew         = 60 * time.Second
	oidcMaxResponseBytes  = 1 << 20
	oidcMaxErrorBodyBytes = 512
)

var oidcHTTPClient = &http.Client{Timeout: oidcHTTPTimeout}

type oidcDiscoveryDocument struct {
	Issuer  string `json:"issuer"`
	JWKSURI string `json:"jwks_uri"`
}

type oidcJWKS struct {
	Keys []oidcJWK `json:"keys"`
}

type oidcJWK struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type oidcIDTokenClaims struct {
	Nonce string `json:"nonce"`
	jwt.RegisteredClaims
}

// VerifyIDToken validates the OIDC id_token when this custom provider has a
// discovery document configured. Providers without one keep the OAuth2 behavior.
// It returns the verified subject so callers can bind it to userinfo.
func (p *GenericOAuthProvider) VerifyIDToken(ctx context.Context, token *OAuthToken, expectedNonce string) (string, error) {
	wellKnownURL := strings.TrimSpace(p.config.WellKnown)
	if wellKnownURL == "" {
		return "", nil
	}
	if token == nil {
		return "", errors.New("token is missing")
	}
	if strings.TrimSpace(token.IDToken) == "" {
		return "", errors.New("id_token is missing")
	}
	if expectedNonce == "" {
		return "", errors.New("nonce is missing from the login session")
	}

	discovery, err := getCachedOIDCDiscovery(ctx, wellKnownURL)
	if err != nil {
		return "", err
	}

	jwksURL := strings.TrimSpace(discovery.JWKSURI)
	keys, err := getCachedOIDCJWKS(ctx, jwksURL)
	if err != nil {
		return "", err
	}

	claims := &oidcIDTokenClaims{}
	parsed, err := jwt.ParseWithClaims(
		token.IDToken,
		claims,
		func(t *jwt.Token) (any, error) {
			if t.Method.Alg() != jwt.SigningMethodRS256.Alg() {
				return nil, fmt.Errorf("unexpected signing method: %s", t.Method.Alg())
			}
			kid, _ := t.Header["kid"].(string)
			publicKey, err := selectRSAPublicKey(keys, kid)
			if err == nil {
				return publicKey, nil
			}
			// Key rotation can introduce a new kid before the cache TTL expires.
			keys, err = fetchAndCacheOIDCJWKS(ctx, jwksURL)
			if err != nil {
				return nil, fmt.Errorf("refresh JWKS after key lookup failed: %w", err)
			}
			return selectRSAPublicKey(keys, kid)
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}),
		jwt.WithIssuer(discovery.Issuer),
		jwt.WithAudience(p.config.ClientId),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(oidcClockSkew),
	)
	if err != nil {
		return "", fmt.Errorf("id_token validation failed: %w", err)
	}
	if parsed == nil || !parsed.Valid {
		return "", errors.New("id_token is invalid")
	}
	if claims.Subject == "" {
		return "", errors.New("id_token subject is missing")
	}
	if subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(expectedNonce)) != 1 {
		return "", errors.New("id_token nonce does not match")
	}
	return claims.Subject, nil
}

// VerifyUserInfoSubject enforces the OIDC requirement that the userinfo subject
// matches the verified ID token. Non-standard userinfo endpoints without a sub
// claim (for example GitLab's /api/v4/user) have nothing to compare.
func (p *GenericOAuthProvider) VerifyUserInfoSubject(subject string, user *OAuthUser) error {
	if subject == "" {
		return errors.New("id_token subject is missing")
	}
	if user == nil {
		return errors.New("userinfo is missing")
	}
	if user.Subject == "" {
		return nil
	}
	if subtle.ConstantTimeCompare([]byte(subject), []byte(user.Subject)) != 1 {
		return errors.New("userinfo subject does not match id_token subject")
	}
	return nil
}

func fetchOIDCDiscovery(ctx context.Context, rawURL string) (*oidcDiscoveryDocument, error) {
	var document oidcDiscoveryDocument
	if err := fetchOIDCJSON(ctx, rawURL, &document); err != nil {
		return nil, fmt.Errorf("fetch OIDC discovery document: %w", err)
	}
	document.Issuer = strings.TrimSpace(document.Issuer)
	document.JWKSURI = strings.TrimSpace(document.JWKSURI)
	if document.Issuer == "" || document.JWKSURI == "" {
		return nil, errors.New("OIDC discovery document is missing issuer or jwks_uri")
	}
	return &document, nil
}

func fetchOIDCJWKS(ctx context.Context, rawURL string) ([]oidcJWK, error) {
	var document oidcJWKS
	if err := fetchOIDCJSON(ctx, rawURL, &document); err != nil {
		return nil, fmt.Errorf("fetch OIDC JWKS: %w", err)
	}
	if len(document.Keys) == 0 {
		return nil, errors.New("OIDC JWKS contains no keys")
	}
	return document.Keys, nil
}

func fetchOIDCJSON(ctx context.Context, rawURL string, target any) error {
	parsedURL, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsedURL.Host == "" || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		return errors.New("OIDC URL must be a valid http(s) URL")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsedURL.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")

	resp, err := oidcHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, oidcMaxErrorBodyBytes))
		return fmt.Errorf("unexpected HTTP status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := common.DecodeJson(io.LimitReader(resp.Body, oidcMaxResponseBytes), target); err != nil {
		return err
	}
	return nil
}

func selectRSAPublicKey(keys []oidcJWK, kid string) (*rsa.PublicKey, error) {
	candidates := make([]*rsa.PublicKey, 0, 1)
	for _, key := range keys {
		if key.Kty != "RSA" {
			continue
		}
		if key.Use != "" && key.Use != "sig" {
			continue
		}
		if key.Alg != "" && key.Alg != jwt.SigningMethodRS256.Alg() {
			continue
		}
		if kid != "" && key.Kid != kid {
			continue
		}
		publicKey, err := parseRSAJWK(key)
		if err != nil {
			if kid != "" && key.Kid == kid {
				return nil, err
			}
			continue
		}
		candidates = append(candidates, publicKey)
	}
	if len(candidates) == 0 {
		return nil, fmt.Errorf("no matching RSA signing key for kid %q", kid)
	}
	if len(candidates) > 1 {
		return nil, fmt.Errorf("multiple RSA signing keys found for kid %q", kid)
	}
	return candidates[0], nil
}

func parseRSAJWK(key oidcJWK) (*rsa.PublicKey, error) {
	modulusBytes, err := base64.RawURLEncoding.DecodeString(key.N)
	if err != nil || len(modulusBytes) == 0 {
		return nil, errors.New("invalid RSA modulus in JWKS")
	}
	exponentBytes, err := base64.RawURLEncoding.DecodeString(key.E)
	if err != nil || len(exponentBytes) == 0 || len(exponentBytes) > 4 {
		return nil, errors.New("invalid RSA exponent in JWKS")
	}
	exponent := 0
	for _, b := range exponentBytes {
		exponent = exponent<<8 | int(b)
	}
	if exponent < 3 {
		return nil, errors.New("invalid RSA exponent in JWKS")
	}
	return &rsa.PublicKey{
		N: new(big.Int).SetBytes(modulusBytes),
		E: exponent,
	}, nil
}
