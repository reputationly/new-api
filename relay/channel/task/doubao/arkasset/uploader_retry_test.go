package arkasset

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 修复项 4：CreateAsset 失败（组被删类错误）清组缓存后重试一次——重新 ensureGroup
// 再入库，用户删掉自动入库组后下一个生成请求不应失败。

type failOnceCreateAPI struct {
	fakeAPI
	createCalls int32
	groupIDs    []string
}

func (f *failOnceCreateAPI) CreateAsset(ctx context.Context, groupID, url, assetType, name string) (string, error) {
	n := atomic.AddInt32(&f.createCalls, 1)
	f.mu.Lock()
	f.groupIDs = append(f.groupIDs, groupID)
	f.mu.Unlock()
	if n == 1 {
		return "", &APIError{Code: "NotFound.AssetGroup", Message: "group does not exist", HTTPStatus: 404}
	}
	return f.fakeAPI.CreateAsset(ctx, groupID, url, assetType, name)
}

func TestUploaderRetriesOnceAfterGroupGone(t *testing.T) {
	api := &failOnceCreateAPI{fakeAPI: *newFakeAPI()}
	api.existingGroup = "" // 第一次 CreateGroup 得 group-new
	u := &Uploader{
		api: api, cache: &mapCache{m: map[string]string{}}, scope: "scope-r",
		groupName: "g-retry", pollInterval: time.Millisecond,
	}
	// 预热组缓存：groupIDs 里存一个已被上游删除的旧组 id。
	groupIDs.Store(u.groupKey(), "group-deleted")

	got, err := u.Resolve(context.Background(), []Item{{URL: "https://x/r.jpg", Type: AssetTypeImage}})
	require.NoError(t, err, "组缓存失效后必须自动重试成功")
	require.NotEmpty(t, got["https://x/r.jpg"])
	require.EqualValues(t, 2, api.createCalls, "第一次失败 + 重试一次")
	require.Equal(t, "group-deleted", api.groupIDs[0], "第一次用缓存里的死组")
	require.Equal(t, "group-new", api.groupIDs[1], "重试必须重新 ensureGroup 拿到新组")
}

// 重试也失败 → 报错，不无限重试。
type alwaysFailCreateAPI struct {
	fakeAPI
	createCalls int32
}

func (f *alwaysFailCreateAPI) CreateAsset(_ context.Context, _, _, _, _ string) (string, error) {
	atomic.AddInt32(&f.createCalls, 1)
	return "", &APIError{Code: "NotFound.AssetGroup", Message: "still broken", HTTPStatus: 404}
}

func TestUploaderRetryExhaustedReturnsError(t *testing.T) {
	api := &alwaysFailCreateAPI{fakeAPI: *newFakeAPI()}
	u := &Uploader{
		api: api, cache: &mapCache{m: map[string]string{}}, scope: "scope-r2",
		groupName: "g-retry2", pollInterval: time.Millisecond,
	}
	_, err := u.Resolve(context.Background(), []Item{{URL: "https://x/r2.jpg", Type: AssetTypeImage}})
	require.Error(t, err)
	require.EqualValues(t, 2, api.createCalls, "最多重试一次")
}

// 修复项 11：Item.Key 非空时缓存/查库键用 Key 而不是 URL——同一内容每次签名 URL
// 不同也只入库一次。
func TestUploaderKeyDedupesAcrossSignedURLs(t *testing.T) {
	api := newFakeAPI()
	api.existingGroup = "grp-1"
	sharedCache := &mapCache{m: map[string]string{}}
	u := &Uploader{
		api: api, cache: sharedCache, scope: "scope-k", owner: "user-1",
		groupName: "g", pollInterval: time.Millisecond,
	}
	key := "sha256:deadbeef"
	_, err := u.Resolve(context.Background(), []Item{{URL: "https://obs/x?sig=1", Type: AssetTypeImage, Key: key}})
	require.NoError(t, err)
	got2, err := u.Resolve(context.Background(), []Item{{URL: "https://obs/x?sig=2", Type: AssetTypeImage, Key: key}})
	require.NoError(t, err)
	require.EqualValues(t, 1, api.createdAssets, "同内容不同签名 URL 只能入库一次")
	require.NotEmpty(t, got2["https://obs/x?sig=2"])

	// Key 为空时退回 URL 语义：两个不同 URL 各自入库。
	_, err = u.Resolve(context.Background(), []Item{{URL: "https://obs/y?sig=1", Type: AssetTypeImage}})
	require.NoError(t, err)
	_, err = u.Resolve(context.Background(), []Item{{URL: "https://obs/y?sig=2", Type: AssetTypeImage}})
	require.NoError(t, err)
	require.EqualValues(t, 3, api.createdAssets)
}

// C20：网络错误/超时不触发清组重试（避免「上游已建、本地无行」孤儿）。
type networkFailCreateAPI struct {
	fakeAPI
	createCalls int32
}

func (f *networkFailCreateAPI) CreateAsset(_ context.Context, _, _, _, _ string) (string, error) {
	atomic.AddInt32(&f.createCalls, 1)
	return "", errors.New("dial tcp: i/o timeout")
}

func TestUploaderNoRetryOnNetworkError(t *testing.T) {
	api := &networkFailCreateAPI{fakeAPI: *newFakeAPI()}
	u := &Uploader{
		api: api, cache: &mapCache{m: map[string]string{}}, scope: "scope-net",
		groupName: "g-net", pollInterval: time.Millisecond,
	}
	_, err := u.Resolve(context.Background(), []Item{{URL: "https://x/net.jpg", Type: AssetTypeImage}})
	require.Error(t, err)
	require.EqualValues(t, 1, api.createCalls, "网络错误不得重试")
}
