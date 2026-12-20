package model

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// BossVolcanoAccount 是老板看板里的一个火山引擎账户。
// AccessKeyId 明文保存（AK 本身不是密钥，页面也只会显示掩码）；
// SecretAccessKey 只保存 common.EncryptBossVolcanoSecret 的密文。
type BossVolcanoAccount struct {
	Id                 int     `json:"id" gorm:"primaryKey"`
	Name               string  `json:"name" gorm:"type:varchar(100);not null"`
	AccountId          *string `json:"account_id,omitempty" gorm:"type:varchar(64);uniqueIndex"`
	AccessKeyId        string  `json:"-" gorm:"type:varchar(128);not null"`
	SecretAccessKey    string  `json:"-" gorm:"type:text;not null"`
	Enabled            bool    `json:"enabled" gorm:"not null"`
	IdentityPending    bool    `json:"identity_pending" gorm:"not null;default:false"`
	CredentialVersion  int64   `json:"-" gorm:"not null;default:0"`
	UsageCoverageStart string  `json:"usage_coverage_start" gorm:"type:varchar(10);not null;default:''"`
	BillCoverageStart  string  `json:"bill_coverage_start" gorm:"type:varchar(10);not null;default:''"`
	UsageSyncedAt      int64   `json:"usage_synced_at"`
	BillSyncedAt       int64   `json:"bill_synced_at"`
	LastSyncError      string  `json:"last_sync_error" gorm:"type:text"`
	CreatedAt          int64   `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt          int64   `json:"updated_at" gorm:"autoUpdateTime"`
}

func (BossVolcanoAccount) TableName() string { return "boss_volcano_accounts" }

// AccountIdValue 返回已确认的官方 AccountID；未确认时为空。
func (a *BossVolcanoAccount) AccountIdValue() string {
	if a == nil || a.AccountId == nil {
		return ""
	}
	return *a.AccountId
}

// ErrBossVolcanoAccountChanged 表示同步过程中账户被编辑、删除或凭证版本已变化。
// 旧任务不能再写入快照或同步状态。
var ErrBossVolcanoAccountChanged = errors.New("火山账户凭证或状态已变化，请重新同步")

type BossVolcanoUsageDaily struct {
	Id           int    `json:"id" gorm:"primaryKey"`
	AccountRefId int    `json:"account_ref_id" gorm:"not null;uniqueIndex:idx_boss_volcano_usage_daily,priority:1"`
	StatDate     string `json:"stat_date" gorm:"type:varchar(10);not null;uniqueIndex:idx_boss_volcano_usage_daily,priority:2"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	RequestCount int64  `json:"request_count"`
	SyncedAt     int64  `json:"synced_at"`
}

func (BossVolcanoUsageDaily) TableName() string { return "boss_volcano_usage_daily" }

type BossVolcanoBillDaily struct {
	Id           int    `json:"id" gorm:"primaryKey"`
	AccountRefId int    `json:"account_ref_id" gorm:"not null;uniqueIndex:idx_boss_volcano_bill_daily,priority:1"`
	StatDate     string `json:"stat_date" gorm:"type:varchar(10);not null;uniqueIndex:idx_boss_volcano_bill_daily,priority:2"`
	AmountMicros int64  `json:"amount_micros"`
	SyncedAt     int64  `json:"synced_at"`
}

func (BossVolcanoBillDaily) TableName() string { return "boss_volcano_bill_daily" }

func ListBossVolcanoAccounts() ([]BossVolcanoAccount, error) {
	var accounts []BossVolcanoAccount
	err := DB.Order("id ASC").Find(&accounts).Error
	return accounts, err
}

func GetBossVolcanoAccount(id int) (*BossVolcanoAccount, error) {
	var account BossVolcanoAccount
	err := DB.First(&account, id).Error
	return &account, err
}

func CreateBossVolcanoAccount(account *BossVolcanoAccount) error {
	return DB.Create(account).Error
}

func UpdateBossVolcanoAccount(id int, updates map[string]any) error {
	return DB.Model(&BossVolcanoAccount{}).Where("id = ?", id).Updates(updates).Error
}

func SetBossVolcanoSyncErrorForVersion(id int, credentialVersion int64, message string) error {
	return DB.Model(&BossVolcanoAccount{}).
		Where("id = ? AND credential_version = ?", id, credentialVersion).
		Updates(map[string]any{"last_sync_error": message}).Error
}

func UpdateBossVolcanoAccountCredentials(id int, updates map[string]any) error {
	updates["credential_version"] = gorm.Expr("credential_version + 1")
	return UpdateBossVolcanoAccount(id, updates)
}

// BindBossVolcanoAccountIdentity 用上游返回的官方 AccountID 绑定账户。
// account_id 列有唯一索引，保证同一火山账号不会被两个看板账户重复统计。
// credentialVersion 必须与上游请求开始时读取的账户版本一致，避免旧凭证
// 的同步任务在管理员刚更换凭证后仍然写入身份状态。
func BindBossVolcanoAccountIdentity(id int, accountId string, credentialVersion int64) error {
	var existing int64
	if err := DB.Model(&BossVolcanoAccount{}).
		Where("account_id = ? AND id <> ?", accountId, id).
		Count(&existing).Error; err != nil {
		return err
	}
	if existing > 0 {
		return fmt.Errorf("该火山官方账号（AccountID %s）已绑定到其他账户", accountId)
	}
	result := DB.Model(&BossVolcanoAccount{}).
		Where("id = ? AND credential_version = ?", id, credentialVersion).
		Updates(map[string]any{
			"account_id":       accountId,
			"identity_pending": false,
		})
	if result.Error != nil {
		return fmt.Errorf("绑定火山官方 AccountID 失败（该账号可能已被其他账户占用）：%w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrBossVolcanoAccountChanged
	}
	return nil
}

// ConfirmBossVolcanoAccountIdentity 在凭证更新后，由返回同一官方 AccountID 的
// 用量同步确认身份有效。版本不匹配时不做任何修改。
func ConfirmBossVolcanoAccountIdentity(id int, credentialVersion int64) error {
	result := DB.Model(&BossVolcanoAccount{}).
		Where("id = ? AND credential_version = ? AND identity_pending = ?",
			id, credentialVersion, true).
		Updates(map[string]any{"identity_pending": false})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrBossVolcanoAccountChanged
	}
	return nil
}

func lockBossVolcanoAccountForSync(tx *gorm.DB, id int, credentialVersion int64) error {
	var account BossVolcanoAccount
	query := tx.Where("id = ?", id)
	if tx.Dialector.Name() != "sqlite" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := query.First(&account).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrBossVolcanoAccountChanged
		}
		return err
	}
	if account.CredentialVersion != credentialVersion {
		return ErrBossVolcanoAccountChanged
	}
	return nil
}

// DeleteBossVolcanoAccount 把账户的日快照一并清掉，避免删除后历史统计还挂在汇总里。
func DeleteBossVolcanoAccount(id int) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("account_ref_id = ?", id).Delete(&BossVolcanoUsageDaily{}).Error; err != nil {
			return err
		}
		if err := tx.Where("account_ref_id = ?", id).Delete(&BossVolcanoBillDaily{}).Error; err != nil {
			return err
		}
		return tx.Delete(&BossVolcanoAccount{}, id).Error
	})
}

func replaceBossVolcanoUsageTx(tx *gorm.DB, accountRefId int, startDate, endDate string, rows []BossVolcanoUsageDaily, now int64) error {
	if err := tx.Where("account_ref_id = ? AND stat_date >= ? AND stat_date <= ?",
		accountRefId, startDate, endDate).Delete(&BossVolcanoUsageDaily{}).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	filtered := make([]BossVolcanoUsageDaily, 0, len(rows))
	for i := range rows {
		row := rows[i]
		if row.StatDate < startDate || row.StatDate > endDate {
			continue
		}
		row.Id = 0
		row.AccountRefId = accountRefId
		row.SyncedAt = now
		filtered = append(filtered, row)
	}
	if len(filtered) == 0 {
		return nil
	}
	return tx.CreateInBatches(&filtered, 200).Error
}

func ReplaceBossVolcanoUsage(accountRefId int, startDate, endDate string, rows []BossVolcanoUsageDaily) error {
	now := common.GetTimestamp()
	return DB.Transaction(func(tx *gorm.DB) error {
		return replaceBossVolcanoUsageTx(tx, accountRefId, startDate, endDate, rows, now)
	})
}

// ReplaceBossVolcanoUsageForSync 在账户行锁内校验凭证版本，再替换用量快照并推进
// 同步时间和覆盖起点。凭证被编辑或账户被删除时返回 ErrBossVolcanoAccountChanged，
// 且旧任务不会写入任何快照。
func ReplaceBossVolcanoUsageForSync(accountRefId int, credentialVersion int64, startDate, endDate string, rows []BossVolcanoUsageDaily) error {
	now := common.GetTimestamp()
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockBossVolcanoAccountForSync(tx, accountRefId, credentialVersion); err != nil {
			return err
		}
		if err := replaceBossVolcanoUsageTx(tx, accountRefId, startDate, endDate, rows, now); err != nil {
			return err
		}
		return tx.Model(&BossVolcanoAccount{}).
			Where("id = ? AND credential_version = ?", accountRefId, credentialVersion).
			Updates(map[string]any{
				"usage_synced_at": now,
				"usage_coverage_start": gorm.Expr(
					"CASE WHEN COALESCE(usage_coverage_start, '') = '' OR usage_coverage_start > ? THEN ? ELSE usage_coverage_start END",
					startDate, startDate),
			}).Error
	})
}

func replaceBossVolcanoBillTx(tx *gorm.DB, accountRefId int, startDate, endDate string, rows []BossVolcanoBillDaily, now int64) error {
	if err := tx.Where("account_ref_id = ? AND stat_date >= ? AND stat_date <= ?",
		accountRefId, startDate, endDate).Delete(&BossVolcanoBillDaily{}).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	filtered := make([]BossVolcanoBillDaily, 0, len(rows))
	for i := range rows {
		row := rows[i]
		if row.StatDate < startDate || row.StatDate > endDate {
			continue
		}
		row.Id = 0
		row.AccountRefId = accountRefId
		row.SyncedAt = now
		filtered = append(filtered, row)
	}
	if len(filtered) == 0 {
		return nil
	}
	return tx.CreateInBatches(&filtered, 200).Error
}

func ReplaceBossVolcanoBill(accountRefId int, startDate, endDate string, rows []BossVolcanoBillDaily) error {
	now := common.GetTimestamp()
	return DB.Transaction(func(tx *gorm.DB) error {
		return replaceBossVolcanoBillTx(tx, accountRefId, startDate, endDate, rows, now)
	})
}

func ReplaceBossVolcanoBillForSync(accountRefId int, credentialVersion int64, startDate, endDate string, rows []BossVolcanoBillDaily) error {
	now := common.GetTimestamp()
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockBossVolcanoAccountForSync(tx, accountRefId, credentialVersion); err != nil {
			return err
		}
		if err := replaceBossVolcanoBillTx(tx, accountRefId, startDate, endDate, rows, now); err != nil {
			return err
		}
		return tx.Model(&BossVolcanoAccount{}).
			Where("id = ? AND credential_version = ?", accountRefId, credentialVersion).
			Updates(map[string]any{
				"bill_synced_at": now,
				"bill_coverage_start": gorm.Expr(
					"CASE WHEN COALESCE(bill_coverage_start, '') = '' OR bill_coverage_start > ? THEN ? ELSE bill_coverage_start END",
					startDate, startDate),
			}).Error
	})
}

type BossVolcanoAccountSummary struct {
	Id              int    `json:"id"`
	Name            string `json:"name"`
	AccountId       string `json:"account_id"`
	Enabled         bool   `json:"enabled"`
	IdentityPending bool   `json:"identity_pending"`
	UsageSyncedAt   int64  `json:"usage_synced_at"`
	BillSyncedAt    int64  `json:"bill_synced_at"`
	CompleteFrom    string `json:"complete_from"`
	CompleteThrough string `json:"complete_through"`
	LastSyncError   string `json:"last_sync_error"`
	RequestCount    int64  `json:"request_count"`
	InputTokens     int64  `json:"input_tokens"`
	OutputTokens    int64  `json:"output_tokens"`
	TotalTokens     int64  `json:"total_tokens"`
	AmountMicros    int64  `json:"amount_micros"`
}

type BossVolcanoSummary struct {
	Accounts        []BossVolcanoAccountSummary `json:"accounts"`
	RequestCount    int64                       `json:"request_count"`
	InputTokens     int64                       `json:"input_tokens"`
	OutputTokens    int64                       `json:"output_tokens"`
	TotalTokens     int64                       `json:"total_tokens"`
	AmountMicros    int64                       `json:"amount_micros"`
	UsageSyncedAt   int64                       `json:"usage_synced_at"`
	BillSyncedAt    int64                       `json:"bill_synced_at"`
	CompleteFrom    string                      `json:"complete_from"`
	CompleteThrough string                      `json:"complete_through"`
	Daily           []BossVolcanoDailySummary   `json:"daily"`
}

type BossVolcanoDailySummary struct {
	Date         string `json:"date"`
	RequestCount int64  `json:"request_count"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	AmountMicros int64  `json:"amount_micros"`
}

type bossVolcanoUsageAgg struct {
	AccountRefId int
	RequestCount int64
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
}

type bossVolcanoUsageDayAgg struct {
	AccountRefId int
	StatDate     string
	RequestCount int64
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
}

type bossVolcanoBillDayAgg struct {
	AccountRefId int
	StatDate     string
	AmountMicros int64
}

// bossVolcanoCompleteThrough 根据用量和账单最近一次成功同步的时间，
// 计算截至哪一天的数据可以视为完整：
//   - 两端都必须成功同步过；
//   - 只有已经结束的自然日才算完整，因此是“两个同步时间中较早那天”的前一天。
//
// 这样 19 日下午同步到的 19 日半日数据不会被 20 日早上当作“昨天完整数据”展示。
func bossVolcanoCompleteThrough(account *BossVolcanoAccount) string {
	if account == nil || account.UsageSyncedAt <= 0 || account.BillSyncedAt <= 0 {
		return ""
	}
	usageDay := time.Unix(account.UsageSyncedAt, 0).In(bossDashboardLocation)
	billDay := time.Unix(account.BillSyncedAt, 0).In(bossDashboardLocation)
	syncDay := usageDay
	if billDay.Before(syncDay) {
		syncDay = billDay
	}
	return syncDay.AddDate(0, 0, -1).Format("2006-01-02")
}

// bossVolcanoCompleteFrom 返回该账户用量和账单都已经覆盖到的最早日期。
// 两侧取较晚的起点，确保返回区间内每一天两个指标都有成功的同步覆盖。
func bossVolcanoCompleteFrom(account *BossVolcanoAccount) string {
	if account == nil || account.UsageCoverageStart == "" || account.BillCoverageStart == "" {
		return ""
	}
	if account.UsageCoverageStart > account.BillCoverageStart {
		return account.UsageCoverageStart
	}
	return account.BillCoverageStart
}

// GetBossVolcanoSummary 汇总看板时间窗内的火山账户官方数据。
// 账户禁用后仍保留在 accounts 列表（管理员需要看到它），但不进入顶部合计。
func GetBossVolcanoSummary(startDate, endDate string) (*BossVolcanoSummary, error) {
	accounts, err := ListBossVolcanoAccounts()
	if err != nil {
		return nil, err
	}
	out := &BossVolcanoSummary{Accounts: make([]BossVolcanoAccountSummary, 0, len(accounts))}
	fromByAccount := make(map[int]string, len(accounts))
	throughByAccount := make(map[int]string, len(accounts))
	enabledFrom := ""
	enabledCutoff := ""
	enabledIncomplete := false
	enabledCount := 0
	for i := range accounts {
		from := bossVolcanoCompleteFrom(&accounts[i])
		cutoff := bossVolcanoCompleteThrough(&accounts[i])
		fromByAccount[accounts[i].Id] = from
		throughByAccount[accounts[i].Id] = cutoff
		if !accounts[i].Enabled {
			continue
		}
		enabledCount++
		if from == "" || cutoff == "" {
			enabledIncomplete = true
			continue
		}
		if enabledFrom == "" || from > enabledFrom {
			enabledFrom = from
		}
		if enabledCutoff == "" || cutoff < enabledCutoff {
			enabledCutoff = cutoff
		}
	}
	if enabledCount > 0 && !enabledIncomplete {
		out.CompleteFrom = enabledFrom
		out.CompleteThrough = enabledCutoff
	}

	var usageRows []bossVolcanoUsageDayAgg
	if err := DB.Model(&BossVolcanoUsageDaily{}).
		Select("account_ref_id, stat_date, COALESCE(SUM(request_count), 0) AS request_count, COALESCE(SUM(input_tokens), 0) AS input_tokens, COALESCE(SUM(output_tokens), 0) AS output_tokens, COALESCE(SUM(total_tokens), 0) AS total_tokens").
		Where("stat_date >= ? AND stat_date <= ?", startDate, endDate).
		Group("account_ref_id, stat_date").
		Scan(&usageRows).Error; err != nil {
		return nil, err
	}

	var billRows []bossVolcanoBillDayAgg
	if err := DB.Model(&BossVolcanoBillDaily{}).
		Select("account_ref_id, stat_date, COALESCE(SUM(amount_micros), 0) AS amount_micros").
		Where("stat_date >= ? AND stat_date <= ?", startDate, endDate).
		Group("account_ref_id, stat_date").
		Scan(&billRows).Error; err != nil {
		return nil, err
	}

	enabledByAccount := make(map[int]bool, len(accounts))
	displayFrom := make(map[int]string, len(accounts))
	displayThrough := make(map[int]string, len(accounts))
	for i := range accounts {
		account := &accounts[i]
		enabledByAccount[account.Id] = account.Enabled
		if account.Enabled {
			// 顶部合计、每日趋势和每个启用账户的展示都使用所有启用账户共同的完整区间。
			displayFrom[account.Id] = out.CompleteFrom
			displayThrough[account.Id] = out.CompleteThrough
		} else {
			// 停用账户不进入合计，仍可单独查看自己已覆盖的历史区间。
			displayFrom[account.Id] = fromByAccount[account.Id]
			displayThrough[account.Id] = throughByAccount[account.Id]
		}
	}
	usageByAccount := make(map[int]bossVolcanoUsageAgg, len(accounts))
	billByAccount := make(map[int]int64, len(accounts))
	daily := make(map[string]*BossVolcanoDailySummary)
	dailyFor := func(date string) *BossVolcanoDailySummary {
		row := daily[date]
		if row == nil {
			row = &BossVolcanoDailySummary{Date: date}
			daily[date] = row
		}
		return row
	}
	for _, row := range usageRows {
		from := displayFrom[row.AccountRefId]
		through := displayThrough[row.AccountRefId]
		if from == "" || through == "" || row.StatDate < from || row.StatDate > through {
			continue
		}
		agg := usageByAccount[row.AccountRefId]
		agg.AccountRefId = row.AccountRefId
		agg.RequestCount += row.RequestCount
		agg.InputTokens += row.InputTokens
		agg.OutputTokens += row.OutputTokens
		agg.TotalTokens += row.TotalTokens
		usageByAccount[row.AccountRefId] = agg
		if !enabledByAccount[row.AccountRefId] {
			continue
		}
		day := dailyFor(row.StatDate)
		day.RequestCount += row.RequestCount
		day.InputTokens += row.InputTokens
		day.OutputTokens += row.OutputTokens
		day.TotalTokens += row.TotalTokens
	}
	for _, row := range billRows {
		from := displayFrom[row.AccountRefId]
		through := displayThrough[row.AccountRefId]
		if from == "" || through == "" || row.StatDate < from || row.StatDate > through {
			continue
		}
		billByAccount[row.AccountRefId] += row.AmountMicros
		if !enabledByAccount[row.AccountRefId] {
			continue
		}
		dailyFor(row.StatDate).AmountMicros += row.AmountMicros
	}

	dates := make([]string, 0, len(daily))
	for date := range daily {
		dates = append(dates, date)
	}
	sort.Strings(dates)
	out.Daily = make([]BossVolcanoDailySummary, 0, len(dates))
	for _, date := range dates {
		out.Daily = append(out.Daily, *daily[date])
	}

	for i := range accounts {
		account := &accounts[i]
		usage := usageByAccount[account.Id]
		row := BossVolcanoAccountSummary{
			Id:              account.Id,
			Name:            account.Name,
			AccountId:       account.AccountIdValue(),
			Enabled:         account.Enabled,
			IdentityPending: account.IdentityPending,
			UsageSyncedAt:   account.UsageSyncedAt,
			BillSyncedAt:    account.BillSyncedAt,
			CompleteFrom:    displayFrom[account.Id],
			CompleteThrough: displayThrough[account.Id],
			LastSyncError:   account.LastSyncError,
			RequestCount:    usage.RequestCount,
			InputTokens:     usage.InputTokens,
			OutputTokens:    usage.OutputTokens,
			TotalTokens:     usage.TotalTokens,
			AmountMicros:    billByAccount[account.Id],
		}
		out.Accounts = append(out.Accounts, row)
		if account.UsageSyncedAt > out.UsageSyncedAt {
			out.UsageSyncedAt = account.UsageSyncedAt
		}
		if account.BillSyncedAt > out.BillSyncedAt {
			out.BillSyncedAt = account.BillSyncedAt
		}
		if !account.Enabled {
			continue
		}
		out.RequestCount += row.RequestCount
		out.InputTokens += row.InputTokens
		out.OutputTokens += row.OutputTokens
		out.TotalTokens += row.TotalTokens
		out.AmountMicros += row.AmountMicros
	}
	return out, nil
}
