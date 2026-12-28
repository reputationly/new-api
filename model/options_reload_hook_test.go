package model

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestLoadOptionsFromDatabaseInvokesReloadHook(t *testing.T) {
	dsn := "file:" + t.Name() + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Option{}))
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		_ = sqlDB.Close()
	})

	previousHook := OptionsReloadHook
	calls := 0
	OptionsReloadHook = func() { calls++ }
	t.Cleanup(func() { OptionsReloadHook = previousHook })

	loadOptionsFromDatabase(false)
	require.Equal(t, 1, calls, "options 全量重放完成后必须调用 OptionsReloadHook")
}
