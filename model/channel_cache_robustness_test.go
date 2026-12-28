package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupChannelCacheRobustnessTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}))

	previousDB := DB
	previousMemoryCache := common.MemoryCacheEnabled
	previousRDB, previousRedisEnabled := common.RDB, common.RedisEnabled
	DB = db
	common.MemoryCacheEnabled = true
	common.RDB, common.RedisEnabled = nil, false
	t.Cleanup(func() {
		DB = previousDB
		common.MemoryCacheEnabled = previousMemoryCache
		common.RDB, common.RedisEnabled = previousRDB, previousRedisEnabled
		_ = sqlDB.Close()
	})
	InitChannelCache()
	return db
}

func seedChannelCacheRobustnessChannel(t *testing.T, db *gorm.DB, status int) *Channel {
	t.Helper()
	channel := &Channel{
		Name:   "channel-cache-robustness",
		Type:   1,
		Key:    "sk-channel-cache-robustness",
		Status: status,
		Group:  "default",
		Models: "channel-cache-robustness-model",
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&Ability{
		ChannelId: channel.Id,
		Group:     "default",
		Model:     "channel-cache-robustness-model",
		Enabled:   status == common.ChannelStatusEnabled,
	}).Error)
	return channel
}

func countDBQueriesAfterReady(t *testing.T, db *gorm.DB) *int {
	t.Helper()
	count := new(int)
	name := "test:count_queries:" + t.Name()
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(name, func(tx *gorm.DB) {
		*count = *count + 1
	}))
	return count
}

func TestUpdateChannelStatusFastPathSkipsDatabaseForCachedSameStatus(t *testing.T) {
	db := setupChannelCacheRobustnessTestDB(t)
	channel := seedChannelCacheRobustnessChannel(t, db, common.ChannelStatusAutoDisabled)
	InitChannelCache()
	queries := countDBQueriesAfterReady(t, db)

	require.False(t, UpdateChannelStatus(channel.Id, "", common.ChannelStatusAutoDisabled, "repeat"))
	require.Zero(t, *queries, "缓存命中且单 Key 已是目标状态时不应再查库")

	require.True(t, UpdateChannelStatus(channel.Id, "", common.ChannelStatusEnabled, ""))
	require.Greater(t, *queries, 0, "状态真实变化时仍必须查库")
}

func TestUpdateChannelStatusFastPathExcludesMultiKeyChannels(t *testing.T) {
	db := setupChannelCacheRobustnessTestDB(t)
	channel := seedChannelCacheRobustnessChannel(t, db, common.ChannelStatusManuallyDisabled)
	channel.Key = "sk-multi-1\nsk-multi-2"
	channel.ChannelInfo = ChannelInfo{IsMultiKey: true, MultiKeySize: 2}
	require.NoError(t, db.Save(channel).Error)
	InitChannelCache()
	queries := countDBQueriesAfterReady(t, db)

	require.False(t, UpdateChannelStatus(channel.Id, "sk-multi-1", common.ChannelStatusManuallyDisabled, "repeat"))
	require.Greater(t, *queries, 0, "多密钥渠道即使缓存状态相同也不能走缓存快速路径")
}

func TestInitChannelCacheKeepsOldCacheOnDatabaseError(t *testing.T) {
	t.Run("channels query fails", func(t *testing.T) {
		db := setupChannelCacheRobustnessTestDB(t)
		channel := seedChannelCacheRobustnessChannel(t, db, common.ChannelStatusEnabled)
		InitChannelCache()
		before, err := GetRandomSatisfiedChannel("default", "channel-cache-robustness-model", 0)
		require.NoError(t, err)
		require.NotNil(t, before)

		require.NoError(t, db.Migrator().DropTable(&Channel{}))
		InitChannelCache()

		after, err := GetRandomSatisfiedChannel("default", "channel-cache-robustness-model", 0)
		require.NoError(t, err)
		require.NotNil(t, after, "渠道表查询失败时必须保留旧缓存")
		require.Equal(t, channel.Id, after.Id)
	})

	t.Run("abilities query fails", func(t *testing.T) {
		db := setupChannelCacheRobustnessTestDB(t)
		channel := seedChannelCacheRobustnessChannel(t, db, common.ChannelStatusEnabled)
		InitChannelCache()
		before, err := GetRandomSatisfiedChannel("default", "channel-cache-robustness-model", 0)
		require.NoError(t, err)
		require.NotNil(t, before)

		require.NoError(t, db.Migrator().DropTable(&Ability{}))
		InitChannelCache()

		after, err := GetRandomSatisfiedChannel("default", "channel-cache-robustness-model", 0)
		require.NoError(t, err)
		require.NotNil(t, after, "abilities 表查询失败时必须保留旧缓存")
		require.Equal(t, channel.Id, after.Id)
	})
}

func TestChannelSettingsGettersDoNotWriteBackBadJSON(t *testing.T) {
	db := setupChannelCacheRobustnessTestDB(t)
	badSetting := "{bad-json"
	channel := &Channel{
		Name:          "bad-json-channel",
		Type:          1,
		Key:           "sk-bad-json",
		Status:        common.ChannelStatusEnabled,
		Group:         "default",
		Models:        "bad-json-model",
		Setting:       &badSetting,
		OtherSettings: "{bad-other-json",
	}
	require.NoError(t, db.Create(channel).Error)

	loaded, err := GetChannelById(channel.Id, true)
	require.NoError(t, err)
	require.Empty(t, loaded.GetSetting().Proxy)
	require.Empty(t, loaded.GetOtherSettings().VertexKeyType)

	var stored Channel
	require.NoError(t, db.First(&stored, channel.Id).Error)
	require.Equal(t, badSetting, *stored.Setting, "坏 setting JSON 不得被 getter 写回")
	require.Equal(t, "{bad-other-json", stored.OtherSettings, "坏 settings JSON 不得被 getter 写回")
}

func TestValidateSettingsRejectsMalformedOtherSettings(t *testing.T) {
	require.NoError(t, (&Channel{OtherSettings: ""}).ValidateSettings())
	require.NoError(t, (&Channel{OtherSettings: `{}`}).ValidateSettings())
	require.Error(t, (&Channel{OtherSettings: `{bad-json`}).ValidateSettings())
}

func TestUpdateChannelStatusHandlesCacheMissAndRestoresRoutingOnEnable(t *testing.T) {
	t.Run("cache miss still updates database", func(t *testing.T) {
		db := setupChannelCacheRobustnessTestDB(t)
		channel := seedChannelCacheRobustnessChannel(t, db, common.ChannelStatusEnabled)
		// 故意不重建缓存，模拟缓存尚未包含这个渠道。
		require.True(t, UpdateChannelStatus(channel.Id, "", common.ChannelStatusManuallyDisabled, "cache-miss-test"))

		var stored Channel
		require.NoError(t, db.First(&stored, channel.Id).Error)
		require.Equal(t, common.ChannelStatusManuallyDisabled, stored.Status)
		routed, err := GetRandomSatisfiedChannel("default", "channel-cache-robustness-model", 0)
		require.NoError(t, err)
		require.Nil(t, routed)
	})

	t.Run("enable restores group routing", func(t *testing.T) {
		db := setupChannelCacheRobustnessTestDB(t)
		channel := seedChannelCacheRobustnessChannel(t, db, common.ChannelStatusEnabled)
		InitChannelCache()
		routed, err := GetRandomSatisfiedChannel("default", "channel-cache-robustness-model", 0)
		require.NoError(t, err)
		require.NotNil(t, routed)

		require.True(t, UpdateChannelStatus(channel.Id, "", common.ChannelStatusManuallyDisabled, "disable-test"))
		routed, err = GetRandomSatisfiedChannel("default", "channel-cache-robustness-model", 0)
		require.NoError(t, err)
		require.Nil(t, routed)

		require.True(t, UpdateChannelStatus(channel.Id, "", common.ChannelStatusEnabled, ""))
		routed, err = GetRandomSatisfiedChannel("default", "channel-cache-robustness-model", 0)
		require.NoError(t, err)
		require.NotNil(t, routed, "重新启用后必须恢复该渠道在 group/model 索引中的路由")
	})

	t.Run("write failure leaves cache unchanged", func(t *testing.T) {
		db := setupChannelCacheRobustnessTestDB(t)
		channel := seedChannelCacheRobustnessChannel(t, db, common.ChannelStatusEnabled)
		InitChannelCache()
		require.NoError(t, db.Migrator().DropTable(&Channel{}))

		require.False(t, UpdateChannelStatus(channel.Id, "", common.ChannelStatusAutoDisabled, "write-fail-test"))
		routed, err := GetRandomSatisfiedChannel("default", "channel-cache-robustness-model", 0)
		require.NoError(t, err)
		require.NotNil(t, routed, "写库失败不得先改动内存缓存状态")
	})
}
