package model

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestPlatformOverviewTopModelsExcludeHiddenModelNames(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Log{}))

	prevDB, prevLogDB := DB, LOG_DB
	DB, LOG_DB = db, db
	modelAliasLock.Lock()
	prevHidden := modelAliasHidden
	modelAliasHidden = map[string]struct{}{"hidden-model": {}}
	modelAliasLock.Unlock()
	t.Cleanup(func() {
		DB, LOG_DB = prevDB, prevLogDB
		modelAliasLock.Lock()
		modelAliasHidden = prevHidden
		modelAliasLock.Unlock()
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})

	location := time.FixedZone("Asia/Shanghai", 8*3600)
	start := time.Date(2024, 8, 1, 0, 0, 0, 0, location).Unix()
	require.NoError(t, db.Create([]Log{
		{CreatedAt: start + 1, Type: LogTypeConsume, Group: "default", ModelName: "hidden-model", PromptTokens: 100},
		{CreatedAt: start + 2, Type: LogTypeConsume, Group: "default", ModelName: "visible-model", PromptTokens: 50},
	}).Error)

	// 整体模型榜过滤内部名，但总量仍包含这些日志。
	maas, err := GetPlatformMaaSUsage(start, start+86400, nil)
	require.NoError(t, err)
	require.Equal(t, int64(150), maas.TotalTokens)
	require.Len(t, maas.Models, 1)
	require.Equal(t, "visible-model", maas.Models[0].ModelName)

	// 分组榜同样过滤，但总量不受影响。
	byGroup, err := GetPlatformUsageByGroup(start, start+86400)
	require.NoError(t, err)
	usage := byGroup["default"]
	require.NotNil(t, usage)
	require.Equal(t, int64(150), usage.TotalTokens)
	require.Len(t, usage.TopModels, 1)
	require.Equal(t, "visible-model", usage.TopModels[0].ModelName)
	require.Len(t, usage.AllModels, 1)
	require.Equal(t, "visible-model", usage.AllModels[0].ModelName)
}
