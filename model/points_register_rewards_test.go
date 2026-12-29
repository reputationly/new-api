package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func withPointsGrantTest(t *testing.T, mutate func(ps *operation_setting.PointsSetting)) {
	t.Helper()
	ps := operation_setting.GetPointsSetting()
	backup := *ps
	backup.ChannelRewards = append([]operation_setting.ChannelPointsReward(nil), ps.ChannelRewards...)
	backup.RegisterRewards = append([]operation_setting.RegisterPointsReward(nil), ps.RegisterRewards...)
	backup.EnabledChannels = append([]int(nil), ps.EnabledChannels...)
	backup.EnabledGroups = append([]string(nil), ps.EnabledGroups...)
	t.Cleanup(func() { *ps = backup })

	ps.Enabled = true
	ps.RequireKyc = false
	ps.ChannelRewards = nil
	ps.RegisterRewards = nil
	ps.NewUserPoints = 0
	ps.NewUserExpireDays = 0
	if mutate != nil {
		mutate(ps)
	}
}

func TestNewUserPointsGrantForMethod_MethodRulePrecedence(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.NewUserPoints = 10
		ps.NewUserExpireDays = 1
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodGitHub, Enabled: true, Points: 100, ExpireDays: 30},
		}
	})

	points, quota, channel, expireDays := NewUserPointsGrantForMethod(0, operation_setting.RegisterMethodGitHub)
	require.Equal(t, 100, points)
	require.Equal(t, common.PointsToQuota(100), quota)
	require.Empty(t, channel)
	require.Equal(t, 30, expireDays)
}

func TestNewUserPointsGrantForMethod_MissingMethodWithExplicitRulesGrantsNothing(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.NewUserPoints = 10
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodPassword, Enabled: true, Points: 50},
		}
	})

	points, quota, channel, expireDays := NewUserPointsGrantForMethod(0, operation_setting.RegisterMethodGitHub)
	require.Zero(t, points, "显式规则列表里没有该方式不得回落旧全局配置")
	require.Zero(t, quota)
	require.Empty(t, channel)
	require.Zero(t, expireDays)
}

func TestNewUserPointsGrantForMethod_DisabledRuleDoesNotFallBack(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.NewUserPoints = 10
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodGitHub, Enabled: false, Points: 100, ExpireDays: 30},
		}
	})

	points, quota, _, _ := NewUserPointsGrantForMethod(0, operation_setting.RegisterMethodGitHub)
	require.Zero(t, points, "停用的按方式规则不回落旧全局配置")
	require.Zero(t, quota)
}

func TestNewUserPointsGrantForMethod_EnabledRuleWithZeroPointsGrantsNothing(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.NewUserPoints = 10
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodGitHub, Enabled: true, Points: 0},
		}
	})

	points, quota, _, _ := NewUserPointsGrantForMethod(0, operation_setting.RegisterMethodGitHub)
	require.Zero(t, points)
	require.Zero(t, quota)
}

func TestNewUserPointsGrantForMethod_ChannelOverridesMethodRule(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodGitHub, Enabled: true, Points: 100, ExpireDays: 30},
		}
		ps.ChannelRewards = []operation_setting.ChannelPointsReward{
			{InviterId: 7, Points: 500, Enabled: true, Remark: "渠道A", ExpireDays: 7},
		}
	})

	points, quota, channel, expireDays := NewUserPointsGrantForMethod(7, operation_setting.RegisterMethodGitHub)
	require.Equal(t, 500, points)
	require.Equal(t, common.PointsToQuota(500), quota)
	require.Equal(t, "渠道A", channel)
	require.Equal(t, 7, expireDays)
}

func TestNewUserPointsGrantForMethod_ChannelZeroBlocksMethodRule(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodGitHub, Enabled: true, Points: 100, ExpireDays: 30},
		}
		ps.ChannelRewards = []operation_setting.ChannelPointsReward{
			{InviterId: 7, Points: 0, Enabled: true, Remark: "不送"},
		}
	})

	points, quota, channel, expireDays := NewUserPointsGrantForMethod(7, operation_setting.RegisterMethodGitHub)
	require.Zero(t, points, "渠道规则覆盖成 0 时不得回落按方式规则")
	require.Zero(t, quota)
	require.Empty(t, channel)
	require.Zero(t, expireDays)
}

func TestNewUserPointsGrantForMethod_DisabledChannelFallsBackToMethodRule(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodGitHub, Enabled: true, Points: 100, ExpireDays: 30},
		}
		ps.ChannelRewards = []operation_setting.ChannelPointsReward{
			{InviterId: 7, Points: 500, Enabled: false, Remark: "已停用"},
		}
	})

	points, _, channel, expireDays := NewUserPointsGrantForMethod(7, operation_setting.RegisterMethodGitHub)
	require.Equal(t, 100, points)
	require.Empty(t, channel)
	require.Equal(t, 30, expireDays)
}

func TestNewUserPointsGrantForMethod_LegacyFallbackOnlyWhenRulesEmpty(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.NewUserPoints = 60
		ps.NewUserExpireDays = 14
	})

	points, quota, channel, expireDays := NewUserPointsGrantForMethod(0, operation_setting.RegisterMethodGitHub)
	require.Equal(t, 60, points)
	require.Equal(t, common.PointsToQuota(60), quota)
	require.Empty(t, channel)
	require.Equal(t, 14, expireDays)

	// 无注册方式的旧内部调用同样走旧兜底
	points, _, _, expireDays = NewUserPointsGrantForMethod(0, "")
	require.Equal(t, 60, points)
	require.Equal(t, 14, expireDays)
}

func TestNewUserPointsGrantForMethod_NoMethodWithExplicitRulesGrantsNothing(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.NewUserPoints = 60
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodPassword, Enabled: true, Points: 50},
		}
	})

	points, quota, _, _ := NewUserPointsGrantForMethod(0, "")
	require.Zero(t, points, "管理员创建/旧内部调用不得获得按方式奖励")
	require.Zero(t, quota)
}

func TestNewUserPointsGrantForMethod_MasterSwitchOff(t *testing.T) {
	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.Enabled = false
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodGitHub, Enabled: true, Points: 100, ExpireDays: 30},
		}
	})

	points, quota, channel, expireDays := NewUserPointsGrantForMethod(0, operation_setting.RegisterMethodGitHub)
	require.Zero(t, points)
	require.Zero(t, quota)
	require.Empty(t, channel)
	require.Zero(t, expireDays)
}

// 同一注册方式在一次注册里只解析一次：实际到账、到期天数和日志必须一致。
func TestInsert_AppliesRegistrationMethodReward(t *testing.T) {
	truncateTables(t)

	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.NewUserPoints = 999
		ps.NewUserExpireDays = 1
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodPassword, Enabled: true, Points: 77, ExpireDays: 5},
			{Method: operation_setting.RegisterMethodGitHub, Enabled: false, Points: 888, ExpireDays: 30},
		}
	})

	now := common.GetTimestamp()
	u := &User{
		Username:           "reg_method_1",
		Password:           "pass12345",
		DisplayName:        "t",
		RegistrationMethod: operation_setting.RegisterMethodPassword,
	}
	require.NoError(t, u.Insert(0))

	var persisted User
	require.NoError(t, DB.Where("id = ?", u.Id).First(&persisted).Error)
	require.Equal(t, common.PointsToQuota(77), persisted.PointsBalance)

	lot := onlyLotOfSource(t, u.Id, FundSourceRegister)
	require.EqualValues(t, common.PointsToQuota(77), lot.Amount)
	require.Equal(t, ExpireAtDays(now, 5), lot.ExpiresAt)

	var logs []Log
	require.NoError(t, DB.Where("user_id = ? AND type = ?", u.Id, LogTypeSystem).Find(&logs).Error)
	joined := ""
	for _, l := range logs {
		joined += l.Content + "\n"
	}
	require.Contains(t, joined, "新用户注册赠送 77 积分")
	require.Contains(t, joined, "有效期至")
}

func TestInsert_LegacyCallerGetsNoPerMethodRewardWhenRulesExist(t *testing.T) {
	truncateTables(t)

	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.NewUserPoints = 999
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodPassword, Enabled: true, Points: 77, ExpireDays: 5},
		}
	})

	u := &User{Username: "reg_legacy_1", Password: "pass12345", DisplayName: "t"}
	require.NoError(t, u.Insert(0))

	var persisted User
	require.NoError(t, DB.Where("id = ?", u.Id).First(&persisted).Error)
	require.Zero(t, persisted.PointsBalance, "无注册方式不得获得按方式奖励")
}

func TestOAuthRegister_AppliesMethodRewardAndLogsExpiry(t *testing.T) {
	truncateTables(t)

	withPointsGrantTest(t, func(ps *operation_setting.PointsSetting) {
		ps.RegisterRewards = []operation_setting.RegisterPointsReward{
			{Method: operation_setting.RegisterMethodGitHub, Enabled: true, Points: 33, ExpireDays: 10},
		}
	})

	now := common.GetTimestamp()
	u := &User{
		Username:           "oauth_method_1",
		Password:           "pass12345",
		DisplayName:        "t",
		RegistrationMethod: operation_setting.RegisterMethodGitHub,
	}
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		return u.InsertWithTx(tx, 0)
	}))
	u.FinalizeOAuthUserCreation(0)

	var persisted User
	require.NoError(t, DB.Where("id = ?", u.Id).First(&persisted).Error)
	require.Equal(t, common.PointsToQuota(33), persisted.PointsBalance)

	lot := onlyLotOfSource(t, u.Id, FundSourceRegister)
	require.Equal(t, ExpireAtDays(now, 10), lot.ExpiresAt)

	var logs []Log
	require.NoError(t, DB.Where("user_id = ? AND type = ?", u.Id, LogTypeSystem).Find(&logs).Error)
	joined := ""
	for _, l := range logs {
		joined += l.Content + "\n"
	}
	require.Contains(t, joined, "新用户注册赠送 33 积分")
	require.Contains(t, joined, "有效期至")
}

func snapshotPointsConfigForTest(t *testing.T) {
	t.Helper()
	cfg := config.GlobalConfig.Get("points_setting")
	require.NotNil(t, cfg)
	backup, err := config.ConfigToMap(cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = config.GlobalConfig.UpdateFromMap("points_setting", backup)
	})
}

func snapshotConfigModuleForTest(t *testing.T, name string) {
	t.Helper()
	cfg := config.GlobalConfig.Get(name)
	require.NotNil(t, cfg)
	backup, err := config.ConfigToMap(cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = config.GlobalConfig.UpdateFromMap(name, backup)
	})
}

func setConfigModuleForTest(t *testing.T, name string, updates map[string]string) {
	t.Helper()
	found, err := config.GlobalConfig.UpdateFromMap(name, updates)
	require.True(t, found)
	require.NoError(t, err)
}

func backupRegisterMethodFlagsForTest(t *testing.T) {
	t.Helper()
	origRegister := common.RegisterEnabled
	origPassword := common.PasswordRegisterEnabled
	origGitHub := common.GitHubOAuthEnabled
	origLinuxDO := common.LinuxDOOAuthEnabled
	origWeChat := common.WeChatAuthEnabled
	t.Cleanup(func() {
		common.RegisterEnabled = origRegister
		common.PasswordRegisterEnabled = origPassword
		common.GitHubOAuthEnabled = origGitHub
		common.LinuxDOOAuthEnabled = origLinuxDO
		common.WeChatAuthEnabled = origWeChat
	})
}

func setupRegisterRewardsModelDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Option{}, &CustomOAuthProvider{}, &UserOAuthBinding{}))

	prevDB, prevLogDB := DB, LOG_DB
	prevOptionMap := common.OptionMap
	prevRedis := common.RedisEnabled
	prevSQLite := common.UsingSQLite
	DB, LOG_DB = db, db
	common.OptionMap = map[string]string{}
	common.RedisEnabled = false
	common.UsingSQLite = true
	t.Cleanup(func() {
		DB, LOG_DB = prevDB, prevLogDB
		common.OptionMap = prevOptionMap
		common.RedisEnabled = prevRedis
		common.UsingSQLite = prevSQLite
		_ = sqlDB.Close()
	})
	snapshotPointsConfigForTest(t)
	return db
}

func setPointsSettingForTest(t *testing.T, updates map[string]string) {
	t.Helper()
	found, err := config.GlobalConfig.UpdateFromMap("points_setting", updates)
	require.True(t, found)
	require.NoError(t, err)
}

func seedCustomOAuthProviderForTest(t *testing.T, db *gorm.DB, id int, name string, enabled bool) *CustomOAuthProvider {
	t.Helper()
	provider := &CustomOAuthProvider{
		Id:           id,
		Name:         name,
		Slug:         "custom-" + name,
		Enabled:      enabled,
		ClientId:     "client-id",
		ClientSecret: "client-secret",
	}
	require.NoError(t, db.Create(provider).Error)
	return provider
}

func TestMigrateLegacyRegisterRewards_SeedsOpenMethodsAndDisablesClosed(t *testing.T) {
	db := setupRegisterRewardsModelDB(t)
	snapshotConfigModuleForTest(t, "discord")
	snapshotConfigModuleForTest(t, "oidc")
	backupRegisterMethodFlagsForTest(t)
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.GitHubOAuthEnabled = false
	common.LinuxDOOAuthEnabled = false
	common.WeChatAuthEnabled = true
	setConfigModuleForTest(t, "discord", map[string]string{"enabled": "true"})
	setConfigModuleForTest(t, "oidc", map[string]string{"enabled": "false"})
	seedCustomOAuthProviderForTest(t, db, 12, "jiangcheng", true)
	seedCustomOAuthProviderForTest(t, db, 14, "disabled-provider", false)
	setPointsSettingForTest(t, map[string]string{
		"new_user_points":      "100",
		"new_user_expire_days": "30",
		"register_rewards":     "[]",
	})

	require.NoError(t, MigrateLegacyRegisterRewards())

	ps := operation_setting.GetPointsSetting()
	require.Len(t, ps.RegisterRewards, 8)

	expected := map[string]operation_setting.RegisterPointsReward{
		"password":  {Method: "password", Enabled: true, Points: 100, ExpireDays: 30},
		"github":    {Method: "github", Enabled: false, Points: 0, ExpireDays: 0},
		"discord":   {Method: "discord", Enabled: true, Points: 100, ExpireDays: 30},
		"oidc":      {Method: "oidc", Enabled: false, Points: 0, ExpireDays: 0},
		"linuxdo":   {Method: "linuxdo", Enabled: false, Points: 0, ExpireDays: 0},
		"wechat":    {Method: "wechat", Enabled: true, Points: 100, ExpireDays: 30},
		"custom:12": {Method: "custom:12", Enabled: true, Points: 100, ExpireDays: 30},
		"custom:14": {Method: "custom:14", Enabled: false, Points: 0, ExpireDays: 0},
	}
	var methods []string
	for _, rule := range ps.RegisterRewards {
		methods = append(methods, rule.Method)
		require.Equal(t, expected[rule.Method], rule, rule.Method)
	}
	require.Equal(t, []string{
		"password", "github", "discord", "oidc", "linuxdo", "wechat", "custom:12", "custom:14",
	}, methods)

	var opt Option
	require.NoError(t, db.Where("`key` = ?", "points_setting.register_rewards").First(&opt).Error)
	var persisted []operation_setting.RegisterPointsReward
	require.NoError(t, common.UnmarshalJsonStr(opt.Value, &persisted))
	require.Len(t, persisted, 8)
	for _, rule := range persisted {
		require.Equal(t, expected[rule.Method], rule, rule.Method)
	}

	// 幂等：再次执行不会覆盖/重复写入
	require.NoError(t, MigrateLegacyRegisterRewards())
	require.Len(t, operation_setting.GetPointsSetting().RegisterRewards, 8)
}

func TestMigrateLegacyRegisterRewards_AllClosedStillPersistsDisabledRules(t *testing.T) {
	db := setupRegisterRewardsModelDB(t)
	snapshotConfigModuleForTest(t, "discord")
	snapshotConfigModuleForTest(t, "oidc")
	backupRegisterMethodFlagsForTest(t)
	common.RegisterEnabled = false
	common.PasswordRegisterEnabled = true
	common.GitHubOAuthEnabled = true
	common.LinuxDOOAuthEnabled = true
	common.WeChatAuthEnabled = true
	setConfigModuleForTest(t, "discord", map[string]string{"enabled": "true"})
	setConfigModuleForTest(t, "oidc", map[string]string{"enabled": "true"})
	seedCustomOAuthProviderForTest(t, db, 12, "jiangcheng", true)
	setPointsSettingForTest(t, map[string]string{
		"enabled":              "true",
		"new_user_points":      "100",
		"new_user_expire_days": "30",
		"register_rewards":     "[]",
	})

	require.NoError(t, MigrateLegacyRegisterRewards())
	rules := operation_setting.GetPointsSetting().RegisterRewards
	require.Len(t, rules, 7)
	for _, rule := range rules {
		require.False(t, rule.Enabled, rule.Method)
		require.Zero(t, rule.Points, rule.Method)
		require.Zero(t, rule.ExpireDays, rule.Method)
	}
	var opt Option
	require.NoError(t, db.Where("`key` = ?", "points_setting.register_rewards").First(&opt).Error)
	var persisted []operation_setting.RegisterPointsReward
	require.NoError(t, common.UnmarshalJsonStr(opt.Value, &persisted))
	require.Len(t, persisted, 7)

	// 幂等：再次启动迁移不得覆盖为启用，也不得重新回落旧全局赠分
	require.NoError(t, MigrateLegacyRegisterRewards())
	require.Len(t, operation_setting.GetPointsSetting().RegisterRewards, 7)

	// 方式之后重新开放，也不能自动拿旧版 new_user_points
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	points, quota, _, _ := NewUserPointsGrantForMethod(0, operation_setting.RegisterMethodPassword)
	require.Zero(t, points)
	require.Zero(t, quota)
}

func TestGetStoredRegisterRewards_PrefersPersistedDBOverStaleMemory(t *testing.T) {
	setupRegisterRewardsModelDB(t)
	require.NoError(t, UpdateOption(
		"points_setting.register_rewards",
		`[{"method":"github","enabled":true,"points":55,"expire_days":3}]`,
	))

	// 模拟落后副本：DB 已被其他副本更新，但这台机器的内存仍是旧规则。
	setPointsSettingForTest(t, map[string]string{
		"register_rewards": `[{"method":"password","enabled":true,"points":11,"expire_days":1}]`,
	})

	rules, err := GetStoredRegisterRewards()
	require.NoError(t, err)
	require.Len(t, rules, 1)
	require.Equal(t, operation_setting.RegisterMethodGitHub, rules[0].Method)
	require.Equal(t, 55, rules[0].Points)
	require.Equal(t, 3, rules[0].ExpireDays)
}

func TestGetStoredRegisterRewards_FallsBackToMemoryBeforeFirstPersist(t *testing.T) {
	setupRegisterRewardsModelDB(t)
	setPointsSettingForTest(t, map[string]string{
		"register_rewards": `[{"method":"wechat","enabled":true,"points":9,"expire_days":2}]`,
	})

	rules, err := GetStoredRegisterRewards()
	require.NoError(t, err)
	require.Len(t, rules, 1)
	require.Equal(t, operation_setting.RegisterMethodWeChat, rules[0].Method)
	require.Equal(t, 9, rules[0].Points)
}

func TestMigrateLegacyRegisterRewards_DoesNotSeedWhenLegacyPointsZero(t *testing.T) {
	db := setupRegisterRewardsModelDB(t)
	seedCustomOAuthProviderForTest(t, db, 12, "jiangcheng", true)
	setPointsSettingForTest(t, map[string]string{
		"new_user_points":      "0",
		"new_user_expire_days": "30",
		"register_rewards":     "[]",
	})

	require.NoError(t, MigrateLegacyRegisterRewards())
	require.Empty(t, operation_setting.GetPointsSetting().RegisterRewards)

	var count int64
	require.NoError(t, db.Model(&Option{}).Where("`key` = ?", "points_setting.register_rewards").Count(&count).Error)
	require.Zero(t, count)
}

func TestMigrateLegacyRegisterRewards_DoesNotOverwriteExistingRules(t *testing.T) {
	db := setupRegisterRewardsModelDB(t)
	setPointsSettingForTest(t, map[string]string{
		"new_user_points":      "100",
		"new_user_expire_days": "30",
		"register_rewards":     `[{"method":"github","enabled":true,"points":55,"expire_days":3}]`,
	})

	require.NoError(t, MigrateLegacyRegisterRewards())
	rules := operation_setting.GetPointsSetting().RegisterRewards
	require.Len(t, rules, 1)
	require.Equal(t, operation_setting.RegisterMethodGitHub, rules[0].Method)
	require.Equal(t, 55, rules[0].Points)
	require.Equal(t, 3, rules[0].ExpireDays)

	var count int64
	require.NoError(t, db.Model(&Option{}).Where("`key` = ?", "points_setting.register_rewards").Count(&count).Error)
	require.Zero(t, count)
}

func TestDeleteCustomOAuthProvider_RemovesRegisterRewardRule(t *testing.T) {
	db := setupRegisterRewardsModelDB(t)
	seedCustomOAuthProviderForTest(t, db, 12, "jiangcheng", true)
	seedCustomOAuthProviderForTest(t, db, 13, "other", true)
	require.NoError(t, db.Create(&UserOAuthBinding{
		UserId: 501, ProviderId: 12, ProviderUserId: "sub-12",
	}).Error)
	require.NoError(t, db.Create(&UserOAuthBinding{
		UserId: 502, ProviderId: 13, ProviderUserId: "sub-13",
	}).Error)
	setPointsSettingForTest(t, map[string]string{
		"register_rewards": `[
			{"method":"github","enabled":true,"points":10,"expire_days":0},
			{"method":"custom:12","enabled":true,"points":20,"expire_days":5},
			{"method":"custom:13","enabled":true,"points":30,"expire_days":7}
		]`,
	})

	require.NoError(t, DeleteCustomOAuthProvider(12))

	_, ok := operation_setting.GetRegisterPointsReward("custom:12")
	require.False(t, ok, "删除 provider 后必须移除其奖励规则")
	rule, ok := operation_setting.GetRegisterPointsReward("custom:13")
	require.True(t, ok)
	require.Equal(t, 30, rule.Points)
	_, ok = operation_setting.GetRegisterPointsReward("github")
	require.True(t, ok)

	var opt Option
	require.NoError(t, db.Where("`key` = ?", "points_setting.register_rewards").First(&opt).Error)
	require.NotContains(t, opt.Value, "custom:12")
	require.Contains(t, opt.Value, "custom:13")
	require.Equal(t, opt.Value, common.OptionMap["points_setting.register_rewards"],
		"提交后应把新的 register_rewards 同步到内存配置")

	var provider CustomOAuthProvider
	require.Error(t, db.First(&provider, 12).Error)
	require.NoError(t, db.First(&provider, 13).Error)

	var binding UserOAuthBinding
	require.Error(t, db.Where("provider_id = ?", 12).First(&binding).Error)
	require.NoError(t, db.Where("provider_id = ?", 13).First(&binding).Error)
}

func TestDeleteCustomOAuthProvider_ProviderDeleteFailureRollsBackAll(t *testing.T) {
	db := setupRegisterRewardsModelDB(t)
	seedCustomOAuthProviderForTest(t, db, 12, "jiangcheng", true)
	seedCustomOAuthProviderForTest(t, db, 13, "other", true)
	require.NoError(t, db.Create(&UserOAuthBinding{
		UserId: 501, ProviderId: 12, ProviderUserId: "sub-12",
	}).Error)
	rulesJSON := `[
		{"method":"github","enabled":true,"points":10,"expire_days":0},
		{"method":"custom:12","enabled":true,"points":20,"expire_days":5},
		{"method":"custom:13","enabled":true,"points":30,"expire_days":7}
	]`
	require.NoError(t, db.Create(&Option{
		Key: registerRewardsOptionKey, Value: rulesJSON,
	}).Error)
	setPointsSettingForTest(t, map[string]string{"register_rewards": rulesJSON})
	require.NoError(t, db.Exec(
		"CREATE TRIGGER fail_provider_delete BEFORE DELETE ON custom_oauth_providers BEGIN SELECT RAISE(ABORT, 'forced provider delete failure'); END;",
	).Error)

	err := DeleteCustomOAuthProvider(12)
	require.Error(t, err)
	require.Contains(t, err.Error(), "forced provider delete failure")

	var opt Option
	require.NoError(t, db.Where("`key` = ?", registerRewardsOptionKey).First(&opt).Error)
	require.Equal(t, rulesJSON, opt.Value, "provider 删除失败时 options 行必须回滚")
	rule, ok := operation_setting.GetRegisterPointsReward("custom:12")
	require.True(t, ok, "失败回滚不得改动内存规则")
	require.Equal(t, 20, rule.Points)
	_, ok = operation_setting.GetRegisterPointsReward("custom:13")
	require.True(t, ok)
	require.NotContains(t, common.OptionMap, registerRewardsOptionKey,
		"事务失败时不得在提交前写入内存配置")

	var binding UserOAuthBinding
	require.NoError(t, db.Where("user_id = ? AND provider_id = ?", 501, 12).First(&binding).Error,
		"provider 删除失败时绑定删除必须回滚")
	var provider CustomOAuthProvider
	require.NoError(t, db.First(&provider, 12).Error)
	var otherProvider CustomOAuthProvider
	require.NoError(t, db.First(&otherProvider, 13).Error)
}

func TestDeleteCustomOAuthProvider_BindingDeleteFailureRollsBackRewards(t *testing.T) {
	db := setupRegisterRewardsModelDB(t)
	seedCustomOAuthProviderForTest(t, db, 12, "jiangcheng", true)
	require.NoError(t, db.Create(&UserOAuthBinding{
		UserId: 501, ProviderId: 12, ProviderUserId: "sub-12",
	}).Error)
	rulesJSON := `[
		{"method":"custom:12","enabled":true,"points":20,"expire_days":5},
		{"method":"custom:13","enabled":true,"points":30,"expire_days":7}
	]`
	require.NoError(t, db.Create(&Option{
		Key: registerRewardsOptionKey, Value: rulesJSON,
	}).Error)
	setPointsSettingForTest(t, map[string]string{"register_rewards": rulesJSON})
	require.NoError(t, db.Exec(
		"CREATE TRIGGER fail_binding_delete BEFORE DELETE ON user_oauth_bindings BEGIN SELECT RAISE(ABORT, 'forced binding delete failure'); END;",
	).Error)

	err := DeleteCustomOAuthProvider(12)
	require.Error(t, err)
	require.Contains(t, err.Error(), "forced binding delete failure")

	var opt Option
	require.NoError(t, db.Where("`key` = ?", registerRewardsOptionKey).First(&opt).Error)
	require.Equal(t, rulesJSON, opt.Value, "绑定删除失败时奖励规则改动必须回滚")
	rule, ok := operation_setting.GetRegisterPointsReward("custom:12")
	require.True(t, ok)
	require.Equal(t, 20, rule.Points)
	require.NotContains(t, common.OptionMap, registerRewardsOptionKey)

	var binding UserOAuthBinding
	require.NoError(t, db.Where("user_id = ? AND provider_id = ?", 501, 12).First(&binding).Error)
	var provider CustomOAuthProvider
	require.NoError(t, db.First(&provider, 12).Error)
}

func TestUpdateOption_ValidatesRegisterRewards(t *testing.T) {
	db := setupRegisterRewardsModelDB(t)
	setPointsSettingForTest(t, map[string]string{"register_rewards": "[]"})

	err := UpdateOption("points_setting.register_rewards",
		`[{"method":"github","enabled":true,"points":0,"expire_days":0}]`)
	require.Error(t, err)
	require.Contains(t, err.Error(), "积分必须大于 0")

	var count int64
	require.NoError(t, db.Model(&Option{}).Where("`key` = ?", "points_setting.register_rewards").Count(&count).Error)
	require.Zero(t, count)
	require.Empty(t, operation_setting.GetPointsSetting().RegisterRewards)

	require.NoError(t, UpdateOption("points_setting.register_rewards",
		`[{"method":"github","enabled":true,"points":10,"expire_days":2}]`))
	rule, ok := operation_setting.GetRegisterPointsReward("github")
	require.True(t, ok)
	require.Equal(t, 10, rule.Points)
	require.Equal(t, 2, rule.ExpireDays)
}
