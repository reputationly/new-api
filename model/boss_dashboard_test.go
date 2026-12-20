package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestGetBossNewAPIUsageExcludesConfiguredVolcanoChannels(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&Log{}))
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	day := time.Date(2038, 1, 2, 0, 0, 0, 0, loc)

	rows := []*Log{
		// 次日凌晨（北京时间）属于 day 1。
		{UserId: 990001, CreatedAt: day.Unix() + 1, Type: LogTypeConsume, ChannelId: 1, PromptTokens: 100, CompletionTokens: 50, Quota: 10},
		{UserId: 990001, CreatedAt: day.Unix() + 2, Type: LogTypeConsume, ChannelId: 2, PromptTokens: 20, CompletionTokens: 5, Quota: 2},
		// day 2。
		{UserId: 990001, CreatedAt: day.Unix() + 86400 + 1, Type: LogTypeConsume, ChannelId: 1, PromptTokens: 200, CompletionTokens: 100, Quota: 20},
		{UserId: 990001, CreatedAt: day.Unix() + 86400 + 2, Type: LogTypeConsume, ChannelId: 2, PromptTokens: 30, CompletionTokens: 10, Quota: 3},
		// 非消费日志不计入 token。
		{UserId: 990001, CreatedAt: day.Unix() + 3, Type: LogTypeRefund, ChannelId: 2, Quota: 99},
		{UserId: 990001, CreatedAt: day.Unix() + 4, Type: LogTypeError, ChannelId: 1},
	}
	require.NoError(t, DB.Create(rows).Error)
	t.Cleanup(func() {
		DB.Where("user_id = ?", 990001).Delete(&Log{})
	})

	got, err := GetBossNewAPIUsage(day.Unix(), day.AddDate(0, 0, 2).Unix(), []int{2, 2, 0, -1})
	require.NoError(t, err)

	require.Equal(t, []int{2}, got.VolcanoChannelIDs)
	require.Equal(t, BossUsageTotals{RequestCount: 2, InputTokens: 300, OutputTokens: 150, TotalTokens: 450, Quota: 30}, got.NonVolcano)
	require.Equal(t, BossUsageTotals{RequestCount: 4, InputTokens: 350, OutputTokens: 165, TotalTokens: 515, Quota: 35}, got.All)
	require.Equal(t, BossUsageTotals{RequestCount: 2, InputTokens: 50, OutputTokens: 15, TotalTokens: 65, Quota: 5}, got.VolcanoExcluded)

	require.Len(t, got.Daily, 2)
	require.Equal(t, "2038-01-02", got.Daily[0].Date)
	require.Equal(t, int64(150), got.Daily[0].TotalTokens)
	require.Equal(t, int64(1), got.Daily[0].RequestCount)
	require.Equal(t, "2038-01-03", got.Daily[1].Date)
	require.Equal(t, int64(300), got.Daily[1].TotalTokens)

	// 未配置火山渠道时，全量就是纳入合计的数量，不能凭空出现扣除。
	allIncluded, err := GetBossNewAPIUsage(day.Unix(), day.AddDate(0, 0, 2).Unix(), nil)
	require.NoError(t, err)
	require.Equal(t, allIncluded.All, allIncluded.NonVolcano)
	require.Zero(t, allIncluded.VolcanoExcluded.TotalTokens)
	require.Empty(t, allIncluded.VolcanoChannelIDs)

	// 两个排除 ID 会展开成多组 IN 占位符，确认参数顺序没有错位。
	multiple, err := GetBossNewAPIUsage(day.Unix(), day.AddDate(0, 0, 2).Unix(), []int{3, 2})
	require.NoError(t, err)
	require.Equal(t, []int{2, 3}, multiple.VolcanoChannelIDs)
	require.Equal(t, got.VolcanoExcluded, multiple.VolcanoExcluded)
	require.Equal(t, got.NonVolcano, multiple.NonVolcano)
}

func TestBossDateRangeUnixValidatesRange(t *testing.T) {
	start, end, err := BossDateRangeUnix("2038-01-02", "2038-01-02")
	require.NoError(t, err)
	require.Equal(t, int64(86400), end-start)

	_, _, err = BossDateRangeUnix("2038-01-03", "2038-01-02")
	require.ErrorContains(t, err, "不能早于")

	_, _, err = BossDateRangeUnix("2038-01-01", "2038-04-03")
	require.ErrorContains(t, err, "92")
}

func TestBossSiliconUsageReplacesDaysAndAggregates(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossSiliconUsageDaily{}, &BossSiliconSyncDay{}))
	t.Cleanup(func() {
		DB.Where("stat_date IN ?", []string{"2098-01-01", "2098-01-02"}).Delete(&BossSiliconUsageDaily{})
		DB.Where("stat_date IN ?", []string{"2098-01-01", "2098-01-02"}).Delete(&BossSiliconSyncDay{})
	})

	day1 := []BossSiliconUsageDayInput{{
		Date: "2098-01-01",
		Rows: []BossSiliconUsageDaily{
			{ChannelId: 11, ChannelName: "ch-a", ChannelModelId: 1, ChannelModelName: "model-a", ChannelModelLabel: "Model A",
				RequestCount: 10, SuccessCount: 9, FailureCount: 1, InputTokens: 100, CachedInputTokens: 30, UncachedInputTokens: 70,
				OutputTokens: 20, TotalTokens: 120},
			{ChannelId: 12, ChannelName: "ch-b", ChannelModelId: 2, ChannelModelName: "model-a", ChannelModelLabel: "Model A",
				RequestCount: 5, SuccessCount: 5, InputTokens: 50, OutputTokens: 10, TotalTokens: 60},
		},
	}, {
		Date: "2098-01-02",
		Rows: []BossSiliconUsageDaily{
			{ChannelId: 11, ChannelName: "ch-a", ChannelModelId: 3, ChannelModelName: "model-b", ChannelModelLabel: "Model B",
				RequestCount: 1, SuccessCount: 1, InputTokens: 7, OutputTokens: 3, TotalTokens: 10},
		},
	}}
	require.NoError(t, ReplaceBossSiliconUsageDays(day1))

	got, err := GetBossSiliconUsage("2098-01-01", "2098-01-02")
	require.NoError(t, err)
	require.Equal(t, int64(16), got.RequestCount)
	require.Equal(t, int64(190), got.TotalTokens)
	require.Equal(t, int64(157), got.InputTokens)
	require.Equal(t, int64(30), got.CachedInputTokens)
	require.Len(t, got.Models, 2)
	require.Equal(t, "Model A", got.Models[0].ModelName)
	require.Equal(t, int64(180), got.Models[0].TotalTokens)
	require.Len(t, got.Daily, 2)
	require.Equal(t, 2, got.SyncedDays)
	require.Zero(t, got.UnsyncedDays)
	require.NotNil(t, got.Daily[0].Synced)
	require.True(t, *got.Daily[0].Synced)
	require.Equal(t, int64(180), got.Daily[0].TotalTokens)
	require.Equal(t, int64(10), got.Daily[1].TotalTokens)
	require.NotZero(t, got.LastSyncedAt)

	// 重跑同一天时整体替换，历史天保留，不能累加出双份。
	require.NoError(t, ReplaceBossSiliconUsageDays([]BossSiliconUsageDayInput{{
		Date: "2098-01-01",
		Rows: []BossSiliconUsageDaily{
			{ChannelId: 11, ChannelName: "ch-a", ChannelModelId: 1, ChannelModelName: "model-a", ChannelModelLabel: "Model A",
				RequestCount: 1, SuccessCount: 1, InputTokens: 5, OutputTokens: 2, TotalTokens: 7},
			{ChannelId: 11, ChannelName: "ch-a", ChannelModelId: 1, ChannelModelName: "model-a", ChannelModelLabel: "Model A",
				RequestCount: 99, SuccessCount: 99, TotalTokens: 199},
		},
	}}))

	got, err = GetBossSiliconUsage("2098-01-01", "2098-01-02")
	require.NoError(t, err)
	require.Equal(t, int64(2), got.RequestCount)
	require.Equal(t, int64(17), got.TotalTokens, "同日重跑应为替换而不是累加；重复键只保留第一条")
	require.Len(t, got.Daily, 2)
	require.Equal(t, int64(7), got.Daily[0].TotalTokens)
	require.Equal(t, int64(10), got.Daily[1].TotalTokens)
	require.Len(t, got.Models, 2)
	require.Equal(t, "Model B", got.Models[0].ModelName)
	require.Equal(t, int64(10), got.Models[0].TotalTokens)
}

func TestGetBossSiliconUsageFillsMissingDates(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossSiliconUsageDaily{}, &BossSiliconSyncDay{}))
	t.Cleanup(func() {
		DB.Where("stat_date IN ?", []string{"2098-02-01", "2098-02-02", "2098-02-03"}).Delete(&BossSiliconUsageDaily{})
		DB.Where("stat_date IN ?", []string{"2098-02-01", "2098-02-02", "2098-02-03"}).Delete(&BossSiliconSyncDay{})
	})
	require.NoError(t, ReplaceBossSiliconUsageDays([]BossSiliconUsageDayInput{{
		Date: "2098-02-02",
		Rows: []BossSiliconUsageDaily{{ChannelId: 1, ChannelModelId: 1, TotalTokens: 5, RequestCount: 1}},
	}}))

	got, err := GetBossSiliconUsage("2098-02-01", "2098-02-03")
	require.NoError(t, err)
	require.Len(t, got.Daily, 3)
	require.Equal(t, 1, got.SyncedDays)
	require.Equal(t, 2, got.UnsyncedDays)
	require.Equal(t, "2098-02-01", got.Daily[0].Date)
	require.Zero(t, got.Daily[0].TotalTokens)
	require.NotNil(t, got.Daily[0].Synced)
	require.False(t, *got.Daily[0].Synced)
	require.Equal(t, int64(5), got.Daily[1].TotalTokens)
	require.True(t, *got.Daily[1].Synced)
	require.Zero(t, got.Daily[2].TotalTokens)
	require.NotZero(t, got.LastSyncedAt)
}

func TestBossSiliconZeroDayStillCountsAsSynced(t *testing.T) {
	require.NoError(t, DB.AutoMigrate(&BossSiliconUsageDaily{}, &BossSiliconSyncDay{}))
	t.Cleanup(func() {
		DB.Where("stat_date = ?", "2098-03-03").Delete(&BossSiliconUsageDaily{})
		DB.Where("stat_date = ?", "2098-03-03").Delete(&BossSiliconSyncDay{})
	})
	require.NoError(t, ReplaceBossSiliconUsageDays([]BossSiliconUsageDayInput{{
		Date: "2098-03-03",
		Rows: []BossSiliconUsageDaily{},
	}}))

	got, err := GetBossSiliconUsage("2098-03-03", "2098-03-03")
	require.NoError(t, err)
	require.Zero(t, got.TotalTokens)
	require.NotZero(t, got.LastSyncedAt)
	require.Equal(t, 1, got.SyncedDays)
	require.Zero(t, got.UnsyncedDays)
	require.Len(t, got.Daily, 1)
	require.NotNil(t, got.Daily[0].Synced)
	require.True(t, *got.Daily[0].Synced, "成功同步但没有消耗，也必须标记为已同步")
}

func TestBossDateKeysUsesShanghaiMidnight(t *testing.T) {
	// 2038-01-01 16:00 UTC = 2038-01-02 00:00 北京时间。
	start := time.Date(2038, 1, 1, 16, 0, 0, 0, time.UTC).Unix()
	keys := BossDateKeys(start, start+3*86400)
	require.Equal(t, []string{"2038-01-02", "2038-01-03", "2038-01-04"}, keys)
}
