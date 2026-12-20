package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type bossVolcanoAccountV1ForMigrationTest struct {
	Id              int    `gorm:"primaryKey"`
	Name            string `gorm:"type:varchar(100);not null"`
	AccountId       string `gorm:"type:varchar(64);not null;default:''"`
	AccessKeyId     string `gorm:"type:varchar(128);not null"`
	SecretAccessKey string `gorm:"type:text;not null"`
	Enabled         bool   `gorm:"not null"`
	UsageSyncedAt   int64
	BillSyncedAt    int64
	LastSyncError   string `gorm:"type:text"`
	CreatedAt       int64  `gorm:"autoCreateTime"`
	UpdatedAt       int64  `gorm:"autoUpdateTime"`
}

func (bossVolcanoAccountV1ForMigrationTest) TableName() string { return "boss_volcano_accounts" }

func TestBossVolcanoLegacyAccountIDMigration(t *testing.T) {
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })

	require.NoError(t, db.AutoMigrate(&bossVolcanoAccountV1ForMigrationTest{}, &BossVolcanoUsageDaily{}))
	rows := []*bossVolcanoAccountV1ForMigrationTest{
		{Name: "empty-a", AccountId: "", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true},
		{Name: "empty-b", AccountId: "", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true},
		{Name: "duplicate-a", AccountId: "210001", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true},
		{Name: "duplicate-b", AccountId: "210001", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true},
		{Name: "unique", AccountId: "210002", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true},
	}
	require.NoError(t, db.Create(rows).Error)
	require.NoError(t, db.Create(&BossVolcanoUsageDaily{AccountRefId: rows[3].Id, StatDate: "2098-09-01", TotalTokens: 9}).Error)

	require.NoError(t, prepareBossVolcanoAccountIdentityMigration(db))
	require.NoError(t, db.AutoMigrate(&BossVolcanoAccount{}))
	require.NoError(t, finishBossVolcanoAccountIdentityMigration(db))

	var accounts []BossVolcanoAccount
	require.NoError(t, db.Order("id ASC").Find(&accounts).Error)
	require.Len(t, accounts, 5, "迁移不能删除账户")
	require.Empty(t, accounts[0].AccountIdValue(), "重复空字符串应迁移为 NULL")
	require.Empty(t, accounts[1].AccountIdValue())
	require.True(t, accounts[0].IdentityPending)
	require.True(t, accounts[1].IdentityPending)
	require.Equal(t, "210001", accounts[2].AccountIdValue(), "重复 AccountID 保留最早一个")
	require.False(t, accounts[2].IdentityPending)
	require.Empty(t, accounts[3].AccountIdValue(), "重复绑定的其余账户解除绑定")
	require.True(t, accounts[3].IdentityPending)
	require.False(t, accounts[3].Enabled)
	require.Contains(t, accounts[3].LastSyncError, "重复")
	require.Equal(t, "210002", accounts[4].AccountIdValue())
	require.False(t, accounts[4].IdentityPending)

	var snapshotCount int64
	require.NoError(t, db.Model(&BossVolcanoUsageDaily{}).Where("account_ref_id = ?", rows[3].Id).Count(&snapshotCount).Error)
	require.Equal(t, int64(1), snapshotCount, "升级迁移不能删除历史快照")
}
