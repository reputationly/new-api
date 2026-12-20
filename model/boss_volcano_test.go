package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBossVolcanoSummaryUsesEnabledAccountsForTotals(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossVolcanoAccount{}, &BossVolcanoUsageDaily{}, &BossVolcanoBillDaily{}))

	enabled := BossVolcanoAccount{Name: "volc-test-enabled", AccountId: "210001", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	disabled := BossVolcanoAccount{Name: "volc-test-disabled", AccountId: "210002", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: false}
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

	got, err := GetBossVolcanoSummary("2098-05-01", "2098-05-02")
	require.NoError(t, err)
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

	got, err := GetBossVolcanoSummary("2098-06-01", "2098-06-03")
	require.NoError(t, err)
	require.Len(t, got.Accounts, 1)
	require.Equal(t, int64(65), got.TotalTokens)
	require.NoError(t, DB.Where("account_ref_id = ?", account.Id).Delete(&BossVolcanoUsageDaily{}).Error)
}
