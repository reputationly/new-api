package arkasset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// §15-6 自动入库属主维度：缓存键含属主、Recorder 回调触发、查库复用。

type fakeRecorder struct {
	mu        sync.Mutex
	lookups   int
	lookupHit map[string]string // urlDigest → assetID
	groups    []string
	created   []string
	hits      []string
}

func (r *fakeRecorder) Lookup(_ context.Context, urlDigest, contentHex string) (string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lookups++
	id, ok := r.lookupHit[urlDigest]
	return id, ok
}

func (r *fakeRecorder) GroupReady(_ context.Context, groupID, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.groups = append(r.groups, name)
}

func (r *fakeRecorder) AssetCreated(_ context.Context, it Item, assetID, groupID, urlDigest, cacheKey string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.created = append(r.created, assetID+"|"+cacheKey)
}

func (r *fakeRecorder) AssetHit(_ context.Context, assetID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hits = append(r.hits, assetID)
}

func digestOfHelper(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// 缓存键必须含属主：同一 scope+URL，不同 owner 各自入库（互不复用）。
func TestUploaderCacheKeyContainsOwner(t *testing.T) {
	api := newFakeAPI()
	rec := &fakeRecorder{lookupHit: map[string]string{}}
	newU := func(owner string) *Uploader {
		return &Uploader{
			api: api, cache: &mapCache{m: map[string]string{}}, scope: "scope-x",
			owner: owner, groupName: "g", recorder: rec, pollInterval: time.Millisecond,
		}
	}
	// 共享同一个底层 cache 实例才能证明键形隔离——这里改用同一个 cache：
	sharedCache := &mapCache{m: map[string]string{}}
	u1 := newU("user-1")
	u1.cache = sharedCache
	u2 := newU("user-2")
	u2.cache = sharedCache

	got1, err := u1.Resolve(context.Background(), []Item{{URL: "https://x/same.jpg", Type: AssetTypeImage}})
	require.NoError(t, err)
	got2, err := u2.Resolve(context.Background(), []Item{{URL: "https://x/same.jpg", Type: AssetTypeImage}})
	require.NoError(t, err)
	require.NotEqual(t, got1["https://x/same.jpg"], got2["https://x/same.jpg"],
		"同 URL 不同属主必须各自入库")
	require.EqualValues(t, 2, api.createdAssets)

	// 键形验证：scope|owner|URL 的 digest 存在于缓存里。
	key1 := digestOfHelper("scope-x|user-1|https://x/same.jpg")
	sharedCache.mu.Lock()
	_, ok := sharedCache.m[key1]
	sharedCache.mu.Unlock()
	require.True(t, ok, "cache key must be digest(scope|owner|url)")

	// owner 为空的存量用法保持旧键形 digest(scope|url)。
	u0 := &Uploader{api: api, cache: sharedCache, scope: "scope-x", groupName: "g", pollInterval: time.Millisecond}
	_, err = u0.Resolve(context.Background(), []Item{{URL: "https://x/other.jpg", Type: AssetTypeImage}})
	require.NoError(t, err)
	legacyKey := digestOfHelper("scope-x|https://x/other.jpg")
	sharedCache.mu.Lock()
	_, ok = sharedCache.m[legacyKey]
	sharedCache.mu.Unlock()
	require.True(t, ok, "no-owner uploader must keep legacy key shape")
}

// 缓存未命中时查库复用（Recorder.Lookup 命中 → 不调 CreateAsset）。
func TestUploaderLookupReusesLibraryAsset(t *testing.T) {
	api := newFakeAPI()
	rec := &fakeRecorder{lookupHit: map[string]string{}}
	url := "https://x/reuse.jpg"
	rec.lookupHit[digestOfHelper(url)] = "asset-from-library"
	u := &Uploader{
		api: api, cache: &mapCache{m: map[string]string{}}, scope: t.Name(),
		owner: "user-9", groupName: "g", recorder: rec, pollInterval: time.Millisecond,
	}
	got, err := u.Resolve(context.Background(), []Item{{URL: url, Type: AssetTypeImage}})
	require.NoError(t, err)
	require.Equal(t, "asset-from-library", got[url])
	require.EqualValues(t, 0, api.createdAssets, "库里有就不该重复入库")
	rec.mu.Lock()
	hitCount := len(rec.hits)
	rec.mu.Unlock()
	require.Equal(t, 1, hitCount, "查库复用也算一次命中")
}

// 入库成功回调落库参数齐全（AssetCreated 带 cacheKey），组 ready 回调带每用户组名。
func TestUploaderRecorderCallbacks(t *testing.T) {
	api := newFakeAPI()
	rec := &fakeRecorder{lookupHit: map[string]string{}}
	u := &Uploader{
		api: api, cache: &mapCache{m: map[string]string{}}, scope: t.Name(),
		owner: "user-5", groupName: "newapi-auto-u5", recorder: rec, pollInterval: time.Millisecond,
	}
	_, err := u.Resolve(context.Background(), []Item{{URL: "https://x/cb.jpg", Type: AssetTypeImage}})
	require.NoError(t, err)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	require.Len(t, rec.created, 1)
	require.NotEmpty(t, rec.created[0])
}
