package model

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

const registerRewardsOptionKey = "points_setting.register_rewards"

// GetStoredRegisterRewards 返回当前持久化的注册方式奖励规则。
//
// 以 options 表为准，而不是读本副本的内存快照：多副本下管理员在副本 A 保存后，
// 副本 B 最多要等一个同步周期才刷新内存。若写路径（保存规则、删除自定义 OAuth
// provider）拿 B 的旧快照做读改写，会把 A 刚保存的规则覆盖掉。
//
// 仅当 options 表里还没有这一行时回退到内存配置：这覆盖了尚未落库的默认值，
// 也兼容只直接改内存配置的单元测试。行存在但值非法时返回错误，绝不静默回退。
func GetStoredRegisterRewards() ([]operation_setting.RegisterPointsReward, error) {
	memoryRules := func() []operation_setting.RegisterPointsReward {
		ps := operation_setting.GetPointsSetting()
		if ps == nil {
			return nil
		}
		return append([]operation_setting.RegisterPointsReward(nil), ps.RegisterRewards...)
	}
	// 极简测试库可能只迁移了 OAuth 相关表；没有 options 表就没有已持久化规则。
	if DB == nil || !DB.Migrator().HasTable(&Option{}) {
		return memoryRules(), nil
	}
	values, err := getOptionValues(DB, []string{registerRewardsOptionKey})
	if err != nil {
		return nil, err
	}
	raw, persisted := values[registerRewardsOptionKey]
	if !persisted {
		return memoryRules(), nil
	}
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var rules []operation_setting.RegisterPointsReward
	if err := common.Unmarshal([]byte(raw), &rules); err != nil {
		return nil, err
	}
	return rules, nil
}

// MigrateLegacyRegisterRewards 将旧版全局 new_user_points / new_user_expire_days
// 一次性迁移为按注册方式显式配置的 register_rewards。
//
// 幂等：已有非空规则列表时直接跳过；旧积分为 0 时无内容可迁移，不写入空规则
// （否则后续旧全局兜底会失效）。迁移失败不吞错，下次启动会重试。
func MigrateLegacyRegisterRewards() error {
	ps := operation_setting.GetPointsSetting()
	if ps == nil || ps.NewUserPoints <= 0 {
		return nil
	}
	// 以持久化规则为准，避免重启的 master 在启动窗口用旧内存覆盖其他副本刚保存的配置。
	stored, err := GetStoredRegisterRewards()
	if err != nil {
		return err
	}
	if len(stored) > 0 {
		return nil
	}
	providers, err := GetAllCustomOAuthProviders()
	if err != nil {
		return err
	}
	expireDays := ps.NewUserExpireDays
	if expireDays < 0 {
		expireDays = 0
	} else if expireDays > operation_setting.MaxPointsExpireDays {
		expireDays = operation_setting.MaxPointsExpireDays
	}
	rules := make([]operation_setting.RegisterPointsReward, 0, len(operation_setting.BuiltinRegisterMethods())+len(providers))
	for _, method := range operation_setting.BuiltinRegisterMethods() {
		rules = append(rules, operation_setting.RegisterPointsReward{
			Method:     method.Method,
			Enabled:    true,
			Points:     ps.NewUserPoints,
			ExpireDays: expireDays,
		})
	}
	for _, provider := range providers {
		rules = append(rules, operation_setting.RegisterPointsReward{
			Method:     operation_setting.CustomRegisterMethod(provider.Id),
			Enabled:    true,
			Points:     ps.NewUserPoints,
			ExpireDays: expireDays,
		})
	}
	data, err := common.Marshal(rules)
	if err != nil {
		return err
	}
	if err := UpdateOption("points_setting.register_rewards", string(data)); err != nil {
		return err
	}
	common.SysLog(fmt.Sprintf(
		"已将旧版新用户注册赠送 %d 积分迁移为 %d 条按注册方式奖励规则（有效期 %d 天）",
		ps.NewUserPoints, len(rules), expireDays))
	return nil
}

// removeRegisterRewardForMethod 删除某个注册方式的奖励规则并通过配置管线持久化。
// 没有对应规则时是 no-op，不触碰 options 表。
func removeRegisterRewardForMethod(method string) error {
	ps := operation_setting.GetPointsSetting()
	if ps == nil {
		return nil
	}
	rules, err := GetStoredRegisterRewards()
	if err != nil {
		return err
	}
	if len(rules) == 0 {
		return nil
	}
	kept := make([]operation_setting.RegisterPointsReward, 0, len(rules))
	removed := false
	for _, rule := range rules {
		if rule.Method == method {
			removed = true
			continue
		}
		kept = append(kept, rule)
	}
	if !removed {
		return nil
	}
	data, err := common.Marshal(kept)
	if err != nil {
		return err
	}
	if err := UpdateOption("points_setting.register_rewards", string(data)); err != nil {
		if DB.Migrator().HasTable(&Option{}) {
			return err
		}
		// 极简测试环境可能没有 options 表：至少同步内存配置，避免残留规则。
		_, _ = config.GlobalConfig.UpdateFromMap("points_setting", map[string]string{
			"register_rewards": string(data),
		})
		common.SysError("failed to persist register reward removal: " + err.Error())
	}
	return nil
}

func removeCustomOAuthRegisterReward(providerId int) error {
	return removeRegisterRewardForMethod(operation_setting.CustomRegisterMethod(providerId))
}
