package arkasset

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeGroupProvider struct {
	id    string
	calls int32
}

func (f *fakeGroupProvider) SharedGroupID(context.Context, bool) (string, error) {
	atomic.AddInt32(&f.calls, 1)
	return f.id, nil
}

// 自动入库使用业务层共享组：不得再调用 FindGroup/CreateGroup 自建组。
func TestUploaderUsesSharedGroupProvider(t *testing.T) {
	api := newFakeAPI()
	provider := &fakeGroupProvider{id: "group-shared"}
	u := &Uploader{
		api:           api,
		cache:         &mapCache{m: map[string]string{}},
		scope:         t.Name(),
		groupName:     "g",
		groupProvider: provider,
		pollInterval:  time.Millisecond,
	}
	ids, err := u.Resolve(context.Background(), []Item{{URL: "https://x/a.jpg", Type: AssetTypeImage}})
	require.NoError(t, err)
	require.Len(t, ids, 1)
	require.Equal(t, int32(1), atomic.LoadInt32(&provider.calls))
	require.Equal(t, int32(0), atomic.LoadInt32(&api.createdGroups))
	require.Equal(t, "group-shared", api.lastGroupID)
}
