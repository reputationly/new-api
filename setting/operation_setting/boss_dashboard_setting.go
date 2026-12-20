package operation_setting

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// BossDashboardSetting 是老板看板的管理员配置。
// VolcanoChannelIDs 由管理员在渠道列表中指定：这些渠道在 new-api 汇总里会被剔除，
// 对应的火山消耗由火山账户官方数据补回，避免两边重复计数。
// 用渠道 ID 而不是 channel type，是因为同一类型（例如 OpenAI 兼容）的渠道地址
// 可能指向火山，也可能是其他供应商，只有管理员最清楚哪些渠道要归到火山账户里。
type BossDashboardSetting struct {
	VolcanoChannelIDs []int `json:"volcano_channel_ids"`
}

var bossDashboardSetting = BossDashboardSetting{
	VolcanoChannelIDs: []int{},
}

func init() {
	config.GlobalConfig.Register("boss_dashboard_setting", &bossDashboardSetting)
}

func GetBossDashboardSetting() *BossDashboardSetting {
	return &bossDashboardSetting
}

// GetBossDashboardSettingSnapshot 返回可在锁外安全读取的配置副本。
// 配置写入和 SyncOptions 会原地下发新切片，调用方不能直接复制
// GetBossDashboardSetting() 返回的切片。
func GetBossDashboardSettingSnapshot() BossDashboardSetting {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()

	cfg := bossDashboardSetting
	cfg.VolcanoChannelIDs = append([]int(nil), cfg.VolcanoChannelIDs...)
	return cfg
}
