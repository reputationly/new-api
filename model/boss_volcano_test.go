package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func bossVolcanoTestStringPtr(value string) *string { return &value }

func setBossVolcanoTestSyncedAt(t *testing.T, id int, date string) {
	t.Helper()
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	day, err := time.ParseInLocation("2006-01-02", date, loc)
	require.NoError(t, err)
	ts := day.Add(8 * time.Hour).Unix()
	require.NoError(t, UpdateBossVolcanoAccount(id, map[string]any{
		"usage_synced_at":      ts,
		"bill_synced_at":       ts,
		"usage_coverage_start": gorm.Expr("CASE WHEN COALESCE(usage_coverage_start, '') = '' THEN ? ELSE usage_coverage_start END", "2000-01-01"),
		"bill_coverage_start":  gorm.Expr("CASE WHEN COALESCE(bill_coverage_start, '') = '' THEN ? ELSE bill_coverage_start END", "2000-01-01"),
	}))
}

func TestBossVolcanoSummaryUsesEnabledAccountsForTotals(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossVolcanoAccount{}, &BossVolcanoUsageDaily{}, &BossVolcanoBillDaily{}))

	enabled := BossVolcanoAccount{Name: "volc-test-enabled", AccountId: bossVolcanoTestStringPtr("210001"), AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	disabled := BossVolcanoAccount{Name: "volc-test-disabled", AccountId: bossVolcanoTestStringPtr("210002"), AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: false}
	require.NoError(t, DB.Create(&enabled).Error)
	require.NoError(t, DB.Create(&disabled).Error)
	t.Cleanup(func() {
		DB.Where("name LIKE ?", "volc-test-%").Delete(&BossVolcanoAccount{})
		DB.Where("stat_date IN ?", []string{"2098-05-01", "2098-05-02"}).Delete(&BossVolcanoUsageDaily{})
		DB.Where("stat_date IN ?", []string{"2098-05-01", "2098-05-02"}).Delete(&BossVolcanoBillDaily{})
	})

	require.NoError(t, ReplaceBossVolcanoUsage(enabled.Id, "2098-05-01", "2098-05-02", []BossVolcanoUsageDaily{
		{StatDate: "2098-05-01", InputTokens: 100, OutputTokens: 50, TotalTokens: 150, RequestCount: 2},
		{StatDate: "2098-05-02", InputTokens: 20, OutputTokens: 10, TotalTokens: 30, RequestCount: 1},
	}))
	require.NoError(t, ReplaceBossVolcanoUsage(disabled.Id, "2098-05-01", "2098-05-02", []BossVolcanoUsageDaily{
		{StatDate: "2098-05-01", InputTokens: 999, OutputTokens: 1, TotalTokens: 1000, RequestCount: 9},
	}))
	require.NoError(t, ReplaceBossVolcanoBill(enabled.Id, "2098-05-01", "2098-05-02", []BossVolcanoBillDaily{
		{StatDate: "2098-05-01", AmountMicros: 1_234_567},
		{StatDate: "2098-05-02", AmountMicros: -234_567},
	}))
	require.NoError(t, ReplaceBossVolcanoBill(disabled.Id, "2098-05-01", "2098-05-02", []BossVolcanoBillDaily{
		{StatDate: "2098-05-01", AmountMicros: 9_999_999},
	}))
	setBossVolcanoTestSyncedAt(t, enabled.Id, "2098-05-03")
	setBossVolcanoTestSyncedAt(t, disabled.Id, "2098-05-03")

	got, err := GetBossVolcanoSummary("2098-05-01", "2098-05-02")
	require.NoError(t, err)
	require.Equal(t, "2098-05-02", got.CompleteThrough)
	require.Len(t, got.Accounts, 2)
	require.Equal(t, int64(180), got.TotalTokens)
	require.Equal(t, int64(3), got.RequestCount)
	require.Equal(t, int64(1_000_000), got.AmountMicros)
	require.Equal(t, int64(120), got.InputTokens)
	require.Equal(t, int64(60), got.OutputTokens)
	require.Len(t, got.Daily, 2)
	require.Equal(t, "2098-05-01", got.Daily[0].Date)
	require.Equal(t, int64(150), got.Daily[0].TotalTokens)
	require.Equal(t, int64(1_234_567), got.Daily[0].AmountMicros)
	require.Equal(t, "2098-05-02", got.Daily[1].Date)
	require.Equal(t, int64(30), got.Daily[1].TotalTokens)
	require.Equal(t, int64(-234_567), got.Daily[1].AmountMicros)

	var enabledRow, disabledRow *BossVolcanoAccountSummary
	for i := range got.Accounts {
		switch got.Accounts[i].Id {
		case enabled.Id:
			enabledRow = &got.Accounts[i]
		case disabled.Id:
			disabledRow = &got.Accounts[i]
		}
	}
	require.NotNil(t, enabledRow)
	require.NotNil(t, disabledRow)
	require.Equal(t, int64(180), enabledRow.TotalTokens)
	require.Equal(t, int64(1_000_000), enabledRow.AmountMicros)
	require.False(t, disabledRow.Enabled)
	require.Equal(t, int64(1000), disabledRow.TotalTokens, "禁用账户仍在列表里可核对，但不能进入合计")
}

func TestReplaceBossVolcanoUsageOnlyReplacesRequestedDays(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossVolcanoAccount{}, &BossVolcanoUsageDaily{}, &BossVolcanoBillDaily{}))
	account := BossVolcanoAccount{Name: "volc-test-scope", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	require.NoError(t, DB.Create(&account).Error)
	t.Cleanup(func() {
		_ = DeleteBossVolcanoAccount(account.Id)
	})

	require.NoError(t, ReplaceBossVolcanoUsage(account.Id, "2098-06-01", "2098-06-03", []BossVolcanoUsageDaily{
		{StatDate: "2098-06-01", TotalTokens: 10},
		{StatDate: "2098-06-02", TotalTokens: 20},
		{StatDate: "2098-06-03", TotalTokens: 30},
	}))
	// 只重跑一天：其余两天必须原样保留，绝不能把整个账户的历史擦掉。
	require.NoError(t, ReplaceBossVolcanoUsage(account.Id, "2098-06-02", "2098-06-02", []BossVolcanoUsageDaily{
		{StatDate: "2098-06-02", TotalTokens: 25},
	}))
	setBossVolcanoTestSyncedAt(t, account.Id, "2098-06-04")

	got, err := GetBossVolcanoSummary("2098-06-01", "2098-06-03")
	require.NoError(t, err)
	require.Len(t, got.Accounts, 1)
	require.Equal(t, int64(65), got.TotalTokens)
	require.NoError(t, DB.Where("account_ref_id = ?", account.Id).Delete(&BossVolcanoUsageDaily{}).Error)
}

func TestBossVolcanoSummaryHidesUnfinishedDays(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossVolcanoAccount{}, &BossVolcanoUsageDaily{}, &BossVolcanoBillDaily{}))
	account := BossVolcanoAccount{Name: "volc-test-incomplete", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	require.NoError(t, DB.Create(&account).Error)
	t.Cleanup(func() {
		_ = DeleteBossVolcanoAccount(account.Id)
		DB.Where("stat_date IN ?", []string{"2098-08-01", "2098-08-02"}).Delete(&BossVolcanoUsageDaily{})
	})
	require.NoError(t, ReplaceBossVolcanoUsage(account.Id, "2098-08-01", "2098-08-02", []BossVolcanoUsageDaily{
		{StatDate: "2098-08-01", TotalTokens: 10},
		{StatDate: "2098-08-02", TotalTokens: 20},
	}))
	require.NoError(t, ReplaceBossVolcanoBill(account.Id, "2098-08-01", "2098-08-02", []BossVolcanoBillDaily{
		{StatDate: "2098-08-01", AmountMicros: 100},
		{StatDate: "2098-08-02", AmountMicros: 200},
	}))
	setBossVolcanoTestSyncedAt(t, account.Id, "2098-08-02") // 当天 08:00 同步：8 月 2 日尚未结束，不能视为完整

	got, err := GetBossVolcanoSummary("2098-08-01", "2098-08-02")
	require.NoError(t, err)
	require.Equal(t, "2098-08-01", got.CompleteThrough)
	require.Equal(t, int64(10), got.TotalTokens)
	require.Equal(t, int64(100), got.AmountMicros)
	require.Len(t, got.Daily, 1)
	require.Equal(t, "2098-08-01", got.Daily[0].Date)

	// 次日再成功同步后，8 月 2 日才进入完整统计。
	setBossVolcanoTestSyncedAt(t, account.Id, "2098-08-03")
	got, err = GetBossVolcanoSummary("2098-08-01", "2098-08-02")
	require.NoError(t, err)
	require.Equal(t, "2098-08-02", got.CompleteThrough)
	require.Equal(t, int64(30), got.TotalTokens)
	require.Len(t, got.Daily, 2)
}

func TestBossVolcanoSummaryUsesCommonCoverageAcrossEnabledAccounts(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossVolcanoAccount{}, &BossVolcanoUsageDaily{}, &BossVolcanoBillDaily{}))
	accountA := BossVolcanoAccount{
		Name: "volc-test-common-a", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true,
		UsageCoverageStart: "2098-10-01", BillCoverageStart: "2098-10-01",
	}
	accountB := BossVolcanoAccount{
		Name: "volc-test-common-b", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true,
		UsageCoverageStart: "2098-10-01", BillCoverageStart: "2098-10-01",
	}
	require.NoError(t, DB.Create(&accountA).Error)
	require.NoError(t, DB.Create(&accountB).Error)
	t.Cleanup(func() {
		_ = DeleteBossVolcanoAccount(accountA.Id)
		_ = DeleteBossVolcanoAccount(accountB.Id)
	})
	for _, id := range []int{accountA.Id, accountB.Id} {
		require.NoError(t, ReplaceBossVolcanoUsage(id, "2098-10-01", "2098-10-02", []BossVolcanoUsageDaily{
			{StatDate: "2098-10-01", TotalTokens: 50},
			{StatDate: "2098-10-02", TotalTokens: 100},
		}))
		require.NoError(t, ReplaceBossVolcanoBill(id, "2098-10-01", "2098-10-02", []BossVolcanoBillDaily{
			{StatDate: "2098-10-01", AmountMicros: 100},
			{StatDate: "2098-10-02", AmountMicros: 500},
		}))
	}
	setAccounts := func(billDate string) {
		setBossVolcanoTestSyncedAt(t, accountA.Id, "2098-10-03")
		setBossVolcanoTestSyncedAt(t, accountB.Id, billDate)
	}
	setAccounts("2098-10-02")

	// B 只完整到 10-01，A 完整到 10-02：顶部、每日和每个启用账户
	// 都只能使用共同完整区间，不能让 10-02 的 A 进入合计。
	got, err := GetBossVolcanoSummary("2098-10-01", "2098-10-02")
	require.NoError(t, err)
	require.Equal(t, "2098-10-01", got.CompleteFrom)
	require.Equal(t, "2098-10-01", got.CompleteThrough)
	require.Equal(t, int64(100), got.TotalTokens)
	require.Equal(t, int64(200), got.AmountMicros)
	require.Len(t, got.Daily, 1)
	require.Equal(t, "2098-10-01", got.Daily[0].Date)
	require.Equal(t, int64(100), got.Daily[0].TotalTokens)
	require.Equal(t, int64(50), got.Accounts[0].TotalTokens)
	require.Equal(t, int64(50), got.Accounts[1].TotalTokens)

	// 查询首次覆盖之前的历史日期时，覆盖起点仍然可见，不能被当成已同步。
	early, err := GetBossVolcanoSummary("2098-01-01", "2098-01-02")
	require.NoError(t, err)
	require.Equal(t, "2098-10-01", early.CompleteFrom)
	require.Zero(t, early.TotalTokens)
	require.Empty(t, early.Daily)

	setAccounts("2098-10-03")
	got, err = GetBossVolcanoSummary("2098-10-01", "2098-10-02")
	require.NoError(t, err)
	require.Equal(t, "2098-10-02", got.CompleteThrough)
	require.Equal(t, int64(300), got.TotalTokens)
	require.Len(t, got.Daily, 2)
}

func TestBossVolcanoIdentityIsUnique(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossVolcanoAccount{}))
	first := BossVolcanoAccount{Name: "volc-test-identity-a", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	second := BossVolcanoAccount{Name: "volc-test-identity-b", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	require.NoError(t, DB.Create(&first).Error)
	require.NoError(t, DB.Create(&second).Error)
	t.Cleanup(func() {
		DB.Where("id IN ?", []int{first.Id, second.Id}).Delete(&BossVolcanoAccount{})
	})

	require.NoError(t, BindBossVolcanoAccountIdentity(first.Id, "210099", first.CredentialVersion))
	var bound BossVolcanoAccount
	require.NoError(t, DB.First(&bound, first.Id).Error)
	require.Equal(t, "210099", bound.AccountIdValue())
	require.ErrorContains(t, BindBossVolcanoAccountIdentity(second.Id, "210099", second.CredentialVersion), "已绑定")
	require.Error(t, DB.Model(&BossVolcanoAccount{}).Where("id = ?", second.Id).Update("account_id", "210099").Error,
		"数据库唯一索引必须兜住并发绑定")
}

func TestBossVolcanoSyncWritesRequireMatchingCredentialVersion(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossVolcanoAccount{}, &BossVolcanoUsageDaily{}, &BossVolcanoBillDaily{}))
	account := BossVolcanoAccount{Name: "volc-test-version", AccessKeyId: "ak-old", SecretAccessKey: "enc", Enabled: true}
	require.NoError(t, DB.Create(&account).Error)
	t.Cleanup(func() {
		_ = DeleteBossVolcanoAccount(account.Id)
	})

	require.NoError(t, ReplaceBossVolcanoUsage(account.Id, "2098-09-01", "2098-09-01", []BossVolcanoUsageDaily{
		{StatDate: "2098-09-01", TotalTokens: 5},
	}))
	require.NoError(t, UpdateBossVolcanoAccountCredentials(account.Id, map[string]any{
		"access_key_id":    "ak-new",
		"identity_pending": true,
	}))
	var updated BossVolcanoAccount
	require.NoError(t, DB.First(&updated, account.Id).Error)
	require.Equal(t, int64(1), updated.CredentialVersion)

	// 旧凭证任务在编辑之后才写入：版本已经变化，必须失败且不改变旧快照。
	err := ReplaceBossVolcanoUsageForSync(account.Id, account.CredentialVersion, "2098-09-01", "2098-09-01",
		[]BossVolcanoUsageDaily{{StatDate: "2098-09-01", TotalTokens: 999}})
	require.ErrorIs(t, err, ErrBossVolcanoAccountChanged)
	var rows []BossVolcanoUsageDaily
	require.NoError(t, DB.Where("account_ref_id = ?", account.Id).Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, int64(5), rows[0].TotalTokens)

	require.NoError(t, ReplaceBossVolcanoUsageForSync(account.Id, updated.CredentialVersion, "2098-09-01", "2098-09-01",
		[]BossVolcanoUsageDaily{{StatDate: "2098-09-01", TotalTokens: 10}}))
	require.NoError(t, ReplaceBossVolcanoBillForSync(account.Id, updated.CredentialVersion, "2098-09-01", "2098-09-01",
		[]BossVolcanoBillDaily{{StatDate: "2098-09-01", AmountMicros: 100}}))
	require.NoError(t, DB.First(&updated, account.Id).Error)
	require.Equal(t, "2098-09-01", updated.UsageCoverageStart)
	require.Equal(t, "2098-09-01", updated.BillCoverageStart)
	require.NotZero(t, updated.UsageSyncedAt)
	require.NotZero(t, updated.BillSyncedAt)

	// 删除后旧任务也不能重新写入孤儿快照。
	require.NoError(t, DeleteBossVolcanoAccount(account.Id))
	err = ReplaceBossVolcanoUsageForSync(account.Id, updated.CredentialVersion, "2098-09-01", "2098-09-01",
		[]BossVolcanoUsageDaily{{StatDate: "2098-09-01", TotalTokens: 20}})
	require.ErrorIs(t, err, ErrBossVolcanoAccountChanged)
	var count int64
	require.NoError(t, DB.Model(&BossVolcanoUsageDaily{}).Where("account_ref_id = ?", account.Id).Count(&count).Error)
	require.Zero(t, count)
}
