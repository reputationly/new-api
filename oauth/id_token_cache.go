package oauth

import (
	"context"
	"strings"
	"sync"
	"time"
)

// Discovery and JWKS are reused briefly to avoid fetching them on every login.
// A key lookup miss triggers an immediate JWKS refresh, so key rotation still
// takes effect without waiting for the TTL.
const oidcMetadataCacheTTL = 10 * time.Minute

type cachedOIDCDiscovery struct {
	document  *oidcDiscoveryDocument
	expiresAt time.Time
}

type cachedOIDCJWKS struct {
	keys      []oidcJWK
	expiresAt time.Time
}

var (
	oidcMetadataCacheMu sync.RWMutex
	oidcDiscoveryCache  = make(map[string]cachedOIDCDiscovery)
	oidcJWKSCache       = make(map[string]cachedOIDCJWKS)
)

func getCachedOIDCDiscovery(ctx context.Context, rawURL string) (*oidcDiscoveryDocument, error) {
	key := strings.TrimSpace(rawURL)
	oidcMetadataCacheMu.RLock()
	entry, ok := oidcDiscoveryCache[key]
	oidcMetadataCacheMu.RUnlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.document, nil
	}

	document, err := fetchOIDCDiscovery(ctx, key)
	if err != nil {
		return nil, err
	}
	oidcMetadataCacheMu.Lock()
	oidcDiscoveryCache[key] = cachedOIDCDiscovery{
		document:  document,
		expiresAt: time.Now().Add(oidcMetadataCacheTTL),
	}
	oidcMetadataCacheMu.Unlock()
	return document, nil
}

func getCachedOIDCJWKS(ctx context.Context, rawURL string) ([]oidcJWK, error) {
	key := strings.TrimSpace(rawURL)
	oidcMetadataCacheMu.RLock()
	entry, ok := oidcJWKSCache[key]
	oidcMetadataCacheMu.RUnlock()
	if ok && time.Now().Before(entry.expiresAt) {
		return entry.keys, nil
	}
	return fetchAndCacheOIDCJWKS(ctx, key)
}

func fetchAndCacheOIDCJWKS(ctx context.Context, rawURL string) ([]oidcJWK, error) {
	key := strings.TrimSpace(rawURL)
	keys, err := fetchOIDCJWKS(ctx, key)
	if err != nil {
		return nil, err
	}
	oidcMetadataCacheMu.Lock()
	oidcJWKSCache[key] = cachedOIDCJWKS{
		keys:      keys,
		expiresAt: time.Now().Add(oidcMetadataCacheTTL),
	}
	oidcMetadataCacheMu.Unlock()
	return keys, nil
}
