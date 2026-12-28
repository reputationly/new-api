package model

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestLoadOptionsFromDatabaseSkipsUnchangedConfigWrites(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Option{}))
	require.NoError(t, db.Create(&Option{Key: "moderation.mode", Value: "observe"}).Error)
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		_ = sqlDB.Close()
	})
	withOptionMap(t)

	settings := system_setting.GetModerationSettings()
	common.OptionMapRWMutex.Lock()
	previousMode := settings.Mode
	settings.Mode = system_setting.ModerationModeObserve
	common.OptionMap["moderation.mode"] = "observe"
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		settings.Mode = previousMode
		common.OptionMapRWMutex.Unlock()
	})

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
					_ = settings.Mode
				}
			}
		}()
	}
	for i := 0; i < 100; i++ {
		loadOptionsFromDatabase(false)
	}
	close(stop)
	wg.Wait()

	require.NoError(t, db.Model(&Option{}).
		Where("`key` = ?", "moderation.mode").
		Update("value", "blocking").Error)
	loadOptionsFromDatabase(false)
	require.Equal(t, system_setting.ModerationModeBlocking, settings.Mode, "实际变化的配置仍必须重放生效")
}
