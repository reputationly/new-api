package model

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	bossVolcanoLegacyUnverifiedPrefix = "bosslegacyunverified:"
	bossVolcanoLegacyDuplicatePrefix  = "bosslegacyduplicate:"
)

type bossVolcanoLegacyAccountIDRow struct {
	Id        int     `gorm:"column:id"`
	AccountId *string `gorm:"column:account_id"`
}

// prepareBossVolcanoAccountIdentityMigration 在第一版表结构还没有唯一索引时，
// 给重复的 account_id 临时分配唯一占位值。第一版允许手填 AccountID，也允许
// 多个账户的 AccountID 都是空字符串；直接建唯一索引会让旧库升级直接启动失败。
//
// 这里不删除任何账户或快照。占位值在 AutoMigrate 完成（列变为可空）后由
// finishBossVolcanoAccountIdentityMigration 改回 NULL。
func prepareBossVolcanoAccountIdentityMigration(db *gorm.DB) error {
	if !db.Migrator().HasTable("boss_volcano_accounts") {
		return nil
	}
	var rows []bossVolcanoLegacyAccountIDRow
	if err := db.Raw("SELECT id, account_id FROM boss_volcano_accounts ORDER BY id ASC").Scan(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}

	duplicateCounts := make(map[string]int, len(rows))
	for i := range rows {
		if rows[i].AccountId != nil && *rows[i].AccountId != "" {
			duplicateCounts[*rows[i].AccountId]++
		}
	}
	seenNonEmpty := make(map[string]struct{}, len(rows))
	for i := range rows {
		row := rows[i]
		accountId := ""
		if row.AccountId != nil {
			accountId = *row.AccountId
		}
		newValue := ""
		if accountId == "" {
			newValue = bossVolcanoLegacyUnverifiedPrefix + strconv.Itoa(row.Id)
		} else if duplicateCounts[accountId] > 1 {
			if _, seen := seenNonEmpty[accountId]; !seen {
				seenNonEmpty[accountId] = struct{}{}
				continue
			}
			newValue = bossVolcanoLegacyDuplicatePrefix + strconv.Itoa(row.Id)
		}
		if newValue == "" {
			continue
		}
		if err := db.Exec("UPDATE boss_volcano_accounts SET account_id = ? WHERE id = ?", newValue, row.Id).Error; err != nil {
			return err
		}
	}
	return nil
}

// finishBossVolcanoAccountIdentityMigration 把第一版空 AccountID 和重复占位值
// 规范化为 NULL。空 AccountID 的账户只是变为未验证；重复绑定中未保留的账户会
// 被停用并留下错误说明，管理员可以继续查看数据后自行处理。
func finishBossVolcanoAccountIdentityMigration(db *gorm.DB) error {
	if !db.Migrator().HasTable("boss_volcano_accounts") ||
		!db.Migrator().HasColumn(&BossVolcanoAccount{}, "identity_pending") {
		return nil
	}
	unverifiedPattern := bossVolcanoLegacyUnverifiedPrefix + "%"
	duplicatePattern := bossVolcanoLegacyDuplicatePrefix + "%"

	unverifiedResult := db.Model(&BossVolcanoAccount{}).
		Where("account_id = '' OR account_id LIKE ?", unverifiedPattern).
		Updates(map[string]any{"account_id": nil, "identity_pending": true})
	if unverifiedResult.Error != nil {
		return unverifiedResult.Error
	}
	duplicateResult := db.Model(&BossVolcanoAccount{}).
		Where("account_id LIKE ?", duplicatePattern).
		Updates(map[string]any{
			"account_id":       nil,
			"identity_pending": true,
			"enabled":          false,
			"last_sync_error":  "升级迁移：AccountID 与其他账户重复，已解除绑定并停用；请核对后处理",
		})
	if duplicateResult.Error != nil {
		return duplicateResult.Error
	}
	if unverifiedResult.RowsAffected > 0 || duplicateResult.RowsAffected > 0 {
		common.SysLog("火山账户迁移：已规范化历史空 AccountID 和重复绑定账户")
	}
	return nil
}
