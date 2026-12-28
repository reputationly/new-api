package config

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

type snapshotTestConfig struct {
	Name   string            `json:"name"`
	Items  []int             `json:"items"`
	Lookup map[string]string `json:"lookup"`
}

func TestConfigSnapshotIsolatedAndRefreshes(t *testing.T) {
	cm := NewConfigManager()
	raw := &snapshotTestConfig{
		Name:   "old",
		Items:  []int{1, 2},
		Lookup: map[string]string{"a": "1"},
	}
	cm.Register("snapshot_test", raw)
	cm.RegisterSnapshot("snapshot_test")

	first := cm.snapshotValue("snapshot_test").(*snapshotTestConfig)
	require.Equal(t, "old", first.Name)
	require.Equal(t, []int{1, 2}, first.Items)
	require.Equal(t, map[string]string{"a": "1"}, first.Lookup)

	found, err := cm.UpdateFromMap("snapshot_test", map[string]string{
		"name":   "new",
		"items":  "[3,4]",
		"lookup": `{"b":"2"}`,
	})
	require.True(t, found)
	require.NoError(t, err)

	second := cm.snapshotValue("snapshot_test").(*snapshotTestConfig)
	require.NotSame(t, first, second, "配置更新后必须发布新快照，而不是原地改旧快照")
	require.Equal(t, "old", first.Name, "已发给在途请求的旧快照必须保持不变")
	require.Equal(t, []int{1, 2}, first.Items)
	require.Equal(t, "new", second.Name)
	require.Equal(t, []int{3, 4}, second.Items)
	require.Equal(t, map[string]string{"b": "2"}, second.Lookup)
	require.Equal(t, "new", raw.Name)
	require.Equal(t, "old", first.Name)

	second.Items[0] = 99
	second.Lookup["b"] = "mutated"
	require.Equal(t, []int{3, 4}, raw.Items, "快照必须深拷贝切片")
	require.Equal(t, map[string]string{"b": "2"}, raw.Lookup, "快照必须深拷贝 map")
}

func TestConfigSnapshotConcurrentUpdateAndRead(t *testing.T) {
	cm := NewConfigManager()
	cm.Register("snapshot_race", &snapshotTestConfig{Name: "v0", Items: []int{0}, Lookup: map[string]string{"k": "v"}})
	cm.RegisterSnapshot("snapshot_race")

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					snapshot := cm.snapshotValue("snapshot_race").(*snapshotTestConfig)
					_ = snapshot.Name
					_ = snapshot.Items
					_ = snapshot.Lookup
				}
			}
		}()
	}
	for i := 0; i < 100; i++ {
		found, err := cm.UpdateFromMap("snapshot_race", map[string]string{
			"name":   "updated",
			"items":  "[1,2,3]",
			"lookup": `{"a":"b"}`,
		})
		require.True(t, found)
		require.NoError(t, err)
	}
	close(stop)
	wg.Wait()
}
