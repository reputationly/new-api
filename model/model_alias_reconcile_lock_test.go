package model

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestReconcileHiddenModelAbilitiesReloadsAfterCandidateScan(t *testing.T) {
	db := setupChannelAliasCacheTestDB(t)
	alias := `{"public-model":"internal-model"}`
	channel := &Channel{
		Name:       "alias-reconcile-concurrent-writer",
		Type:       1,
		Key:        "sk-alias-reconcile-concurrent-writer",
		Status:     common.ChannelStatusEnabled,
		Group:      "default",
		Models:     "public-model,internal-model",
		ModelAlias: &alias,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	InitModelAliasCache()

	// 用另一条连接模拟写副本：在 Reconcile 完成候选渠道扫描之后、逐个重建之前，
	// 把渠道改成新模型并禁用。旧实现会把扫描到的旧对象写回 abilities。
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	writerDB, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	writerSQLDB, err := writerDB.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = writerSQLDB.Close() })

	var (
		once             sync.Once
		simulatedUpdate  bool
		simulatedErr     error
		callbackName     = "test:update_channel_after_alias_candidate_scan"
		channelSliceType = reflect.TypeOf((*[]*Channel)(nil))
	)
	require.NoError(t, db.Callback().Query().After("gorm:query").Register(callbackName, func(tx *gorm.DB) {
		if tx.Statement == nil || reflect.TypeOf(tx.Statement.Dest) != channelSliceType {
			return
		}
		once.Do(func() {
			simulatedUpdate = true
			simulatedErr = writerDB.Model(&Channel{}).Where("id = ?", channel.Id).Updates(map[string]interface{}{
				"models": "public-model,new-model",
				"status": common.ChannelStatusManuallyDisabled,
			}).Error
		})
	}))

	ReconcileHiddenModelAbilities([]string{"internal-model"})
	require.NoError(t, simulatedErr)
	require.True(t, simulatedUpdate, "必须实际制造出扫描后、重建前的渠道保存")

	var abilities []Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).Order("model").Find(&abilities).Error)
	require.Len(t, abilities, 2)
	gotModels := make([]string, 0, len(abilities))
	for _, ability := range abilities {
		gotModels = append(gotModels, ability.Model)
		require.False(t, ability.Enabled, "对账必须使用事务内重新读取的已禁用渠道")
	}
	require.ElementsMatch(t, []string{"public-model", "new-model"}, gotModels)
	require.NotContains(t, gotModels, "internal-model", "旧快照中的内部名不得被写回")
}

func TestRebuildChannelAbilitiesAfterAliasChangeReloadsLatestChannel(t *testing.T) {
	db := setupChannelAliasCacheTestDB(t)
	alias := `{"public-model":"internal-model"}`
	channel := &Channel{
		Name:       "alias-reconcile-latest-row",
		Type:       1,
		Key:        "sk-alias-reconcile-latest-row",
		Status:     common.ChannelStatusEnabled,
		Group:      "default",
		Models:     "public-model,internal-model",
		ModelAlias: &alias,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, channel.AddAbilities(nil))
	InitModelAliasCache()

	// 模拟另一个副本在批量扫描之后保存了渠道：模型列表已变化且渠道被禁用。
	// channel 这个局部变量仍是旧值，重建必须重新读取数据库中的最新行。
	require.NoError(t, db.Model(&Channel{}).Where("id = ?", channel.Id).Updates(map[string]interface{}{
		"models": "public-model,new-model",
		"status": common.ChannelStatusManuallyDisabled,
	}).Error)

	require.NoError(t, rebuildChannelAbilitiesAfterAliasChange(channel.Id))

	var abilities []Ability
	require.NoError(t, db.Where("channel_id = ?", channel.Id).Order("model").Find(&abilities).Error)
	require.Len(t, abilities, 2)
	gotModels := make([]string, 0, len(abilities))
	for _, ability := range abilities {
		gotModels = append(gotModels, ability.Model)
		require.False(t, ability.Enabled, "重建必须采用渠道最新状态")
	}
	require.ElementsMatch(t, []string{"public-model", "new-model"}, gotModels)
	require.NotContains(t, gotModels, "internal-model", "隐藏内部名不得被旧快照带回 abilities")
}

func TestChannelAliasRebuildQueryUsesRowLockForMySQLAndPostgres(t *testing.T) {
	previousSQLite := common.UsingSQLite
	t.Cleanup(func() { common.UsingSQLite = previousSQLite })

	cases := []struct {
		name      string
		dialector gorm.Dialector
		sqlite    bool
	}{
		{name: "mysql", dialector: mysqlDryRunDialector(t)},
		{
			name:      "postgres",
			dialector: postgres.Open("postgres://u:p@127.0.0.1:1/none?sslmode=disable"),
		},
		{name: "sqlite", dialector: sqlite.Open(":memory:"), sqlite: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			common.UsingSQLite = tc.sqlite
			db, err := gorm.Open(tc.dialector, &gorm.Config{
				DryRun:               true,
				DisableAutomaticPing: true,
			})
			require.NoError(t, err)
			sql := strings.ToUpper(db.ToSQL(func(tx *gorm.DB) *gorm.DB {
				return channelAliasRebuildQuery(tx, 42).Find(&Channel{})
			}))
			if tc.sqlite {
				require.NotContains(t, sql, "FOR UPDATE", "SQLite 不执行行锁，由写事务获取库级写锁")
				return
			}
			require.Contains(t, sql, "FOR UPDATE")
		})
	}
}
