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

func setupChannelAliasCacheTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}, &ChannelModelCost{}))

	previousDB := DB
	previousMemoryCache := common.MemoryCacheEnabled
	previousSQLite := common.UsingSQLite
	previousRDB, previousRedisEnabled := common.RDB, common.RedisEnabled
	DB = db
	common.MemoryCacheEnabled = true
	common.UsingSQLite = true
	common.RDB, common.RedisEnabled = nil, false
	t.Cleanup(func() {
		DB = previousDB
		common.MemoryCacheEnabled = previousMemoryCache
		common.UsingSQLite = previousSQLite
		common.RDB, common.RedisEnabled = previousRDB, previousRedisEnabled
		_ = sqlDB.Close()
	})
	InitModelAliasCache()
	InitChannelCache()
	return db
}

func TestInitChannelCacheSkipsHiddenInternalNames(t *testing.T) {
	db := setupChannelAliasCacheTestDB(t)
	alias := `{"public-model":"internal-model"}`
	channel := &Channel{
		Name:       "alias-route-channel",
		Type:       1,
		Key:        "sk-alias-route",
		Status:     common.ChannelStatusEnabled,
		Group:      "default",
		Models:     "public-model,internal-model",
		ModelAlias: &alias,
	}
	require.NoError(t, db.Create(channel).Error)
	InitModelAliasCache()
	InitChannelCache()

	publicChannel, err := GetRandomSatisfiedChannel("default", "public-model", 0)
	require.NoError(t, err)
	require.NotNil(t, publicChannel)
	internalChannel, err := GetRandomSatisfiedChannel("default", "internal-model", 0)
	require.NoError(t, err)
	require.Nil(t, internalChannel, "内存路由索引也必须屏蔽模型别名的内部名")
}

func TestChannelCacheReloaderReconcilesChangedAliasAbilities(t *testing.T) {
	db := setupChannelAliasCacheTestDB(t)
	channel := &Channel{
		Name:   "alias-reconcile-channel",
		Type:   1,
		Key:    "sk-alias-reconcile",
		Status: common.ChannelStatusEnabled,
		Group:  "default",
		Models: "public-model,internal-model",
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	InitModelAliasCache()

	var internalAbilities int64
	require.NoError(t, db.Model(&Ability{}).
		Where("channel_id = ? AND model = ?", channel.Id, "internal-model").
		Count(&internalAbilities).Error)
	require.Equal(t, int64(1), internalAbilities)

	alias := `{"public-model":"internal-model"}`
	require.NoError(t, db.Model(&Channel{}).
		Where("id = ?", channel.Id).
		Update("model_alias", alias).Error)

	// 模拟非写副本通过 channels 版本域收到 alias 变更并执行重建。
	defaultCacheReloaders()[CacheDomainChannels]()

	require.NoError(t, db.Model(&Ability{}).
		Where("channel_id = ? AND model = ?", channel.Id, "internal-model").
		Count(&internalAbilities).Error)
	require.Zero(t, internalAbilities, "远端 alias 重载后必须清理内部名对应的 ability")

	var publicAbilities int64
	require.NoError(t, db.Model(&Ability{}).
		Where("channel_id = ? AND model = ?", channel.Id, "public-model").
		Count(&publicAbilities).Error)
	require.Equal(t, int64(1), publicAbilities)
}

func TestSyncModelAliasCacheOnceReconcilesChangedAbilities(t *testing.T) {
	db := setupChannelAliasCacheTestDB(t)
	channel := &Channel{
		Name:   "alias-periodic-reconcile-channel",
		Type:   1,
		Key:    "sk-alias-periodic-reconcile",
		Status: common.ChannelStatusEnabled,
		Group:  "default",
		Models: "public-model,internal-model",
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	InitModelAliasCache()

	alias := `{"public-model":"internal-model"}`
	require.NoError(t, db.Model(&Channel{}).
		Where("id = ?", channel.Id).
		Update("model_alias", alias).Error)

	syncModelAliasCacheOnce()

	var internalAbilities int64
	require.NoError(t, db.Model(&Ability{}).
		Where("channel_id = ? AND model = ?", channel.Id, "internal-model").
		Count(&internalAbilities).Error)
	require.Zero(t, internalAbilities, "无 Redis 兜底同步也必须清理新增的内部名 ability")
}
