package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 新用户初始额度已下线：旧库里的 QuotaForNewUser 行不参与加载，且不允许再被写入。
func TestRetiredQuotaForNewUserIsIgnoredAndCannotBeWritten(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&Option{}))
	require.NoError(t, db.Create(&Option{Key: "QuotaForNewUser", Value: "123"}).Error)

	previousDB := DB
	DB = db
	t.Cleanup(func() { DB = previousDB })
	previousMap := common.OptionMap
	common.OptionMap = map[string]string{}
	t.Cleanup(func() { common.OptionMap = previousMap })

	loadOptionsFromDatabase(false)
	_, loaded := common.OptionMap["QuotaForNewUser"]
	require.False(t, loaded, "旧库里的已下线配置不得重新载入内存")
	_, exposed := OptionValuesFromDatabase()["QuotaForNewUser"]
	require.False(t, exposed, "已下线配置不得出现在设置接口的数据里")

	require.ErrorContains(t, UpdateOption("QuotaForNewUser", "456"), "已停用")
	require.ErrorContains(t, ValidateOptionValueForBatch("QuotaForNewUser", "456"), "已停用")

	var stored Option
	require.NoError(t, db.Where("`key` = ?", "QuotaForNewUser").First(&stored).Error)
	require.Equal(t, "123", stored.Value, "拒绝写入后旧行应保持不变")
}
