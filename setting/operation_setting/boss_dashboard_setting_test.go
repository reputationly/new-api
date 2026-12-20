package operation_setting

import (
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

func TestGetBossDashboardSettingSnapshotConcurrentWithConfigUpdate(t *testing.T) {
	setting := GetBossDashboardSetting()
	original := append([]int(nil), setting.VolcanoChannelIDs...)
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		setting.VolcanoChannelIDs = original
		common.OptionMapRWMutex.Unlock()
	})
	common.OptionMapRWMutex.Lock()
	_ = config.UpdateConfigFromMap(setting, map[string]string{
		"volcano_channel_ids": "[1,2,3]",
	})
	common.OptionMapRWMutex.Unlock()

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			common.OptionMapRWMutex.Lock()
			_ = config.UpdateConfigFromMap(setting, map[string]string{
				"volcano_channel_ids": "[1,2,3]",
			})
			common.OptionMapRWMutex.Unlock()
		}
	}()

	for i := 0; i < 2000; i++ {
		snapshot := GetBossDashboardSettingSnapshot()
		if len(snapshot.VolcanoChannelIDs) != 3 {
			close(stop)
			wg.Wait()
			t.Fatalf("snapshot 读到不一致的渠道列表：%v", snapshot.VolcanoChannelIDs)
		}
	}
	close(stop)
	wg.Wait()

	snapshot := GetBossDashboardSettingSnapshot()
	snapshot.VolcanoChannelIDs[0] = 999
	next := GetBossDashboardSettingSnapshot()
	if next.VolcanoChannelIDs[0] == 999 {
		t.Fatal("修改 snapshot 不应反向影响全局配置")
	}
}
