package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func resetFundConsumeStats(t *testing.T) {
	t.Helper()
	truncateTables(t)
	require.NoError(t, DB.Exec("DELETE FROM fund_consume_hourly").Error)
	require.NoError(t, DB.Exec("DELETE FROM fund_consume_meta").Error)
	PurgeFundReportCaches()
	t.Cleanup(PurgeFundReportCaches)
}

func insertFundConsumeTestLog(t *testing.T, row *Log) {
	t.Helper()
	if row.Username == "" {
		row.Username = "fund"
	}
	if row.ModelName == "" {
		row.ModelName = "test-model"
	}
	require.NoError(t, LOG_DB.Create(row).Error)
}

// 按小时汇总与直接查 logs 的四个净额字段必须逐项一致：消费/退款取负、
// 积分与授信取负、现金逐行截 0，以及订阅/权益日志整条排除。
func TestAggregateFundConsumeByHour_MatchesLive(t *testing.T) {
	resetFundConsumeStats(t)
	hour := baseHour()

	rows := []*Log{
		{UserId: 1, CreatedAt: hour + 10, Type: LogTypeConsume, Quota: 100, PointsConsumed: 30},
		{UserId: 1, CreatedAt: hour + 20, Type: LogTypeRefund, Quota: 20, PointsConsumed: 10},
		{UserId: 1, CreatedAt: hour + 3600 + 30, Type: LogTypeConsume, Quota: 200, CreditConsumed: 50},
		{UserId: 1, CreatedAt: hour + 3600 + 40, Type: LogTypeConsume, Quota: 500, Other: `{"billing_source":"entitlement"}`},
		{UserId: 1, CreatedAt: hour + 3600 + 50, Type: LogTypeConsume, Quota: 300, Other: `{"billing_source":"subscription"}`},
		{UserId: 1, CreatedAt: hour + 60, Type: LogTypeError, Quota: 999},
	}
	for _, row := range rows {
		insertFundConsumeTestLog(t, row)
	}

	got, err := aggregateFundConsumeByHour(hour, hour+7200)
	require.NoError(t, err)
	require.Len(t, got, 2)
	byHour := make(map[int64]*FundConsumeHourly, len(got))
	for _, row := range got {
		byHour[row.HourTs] = row
	}

	// 第一小时：消费 100/积分 30 + 退款 20/积分 10 → 总 80、积分 20、现金 60。
	first := byHour[hour]
	require.NotNil(t, first)
	require.Equal(t, int64(80), first.TotalQuota)
	require.Equal(t, int64(20), first.PointsConsumed)
	require.Equal(t, int64(0), first.CreditConsumed)
	require.Equal(t, int64(60), first.CashConsumed)

	// 第二小时：消费 200/授信 50 → 总 200、现金 150；权益与订阅整条剔除。
	second := byHour[hour+3600]
	require.NotNil(t, second)
	require.Equal(t, int64(200), second.TotalQuota)
	require.Equal(t, int64(0), second.PointsConsumed)
	require.Equal(t, int64(50), second.CreditConsumed)
	require.Equal(t, int64(150), second.CashConsumed)

	want, err := getFundConsumeStatsLive(hour, hour+7200-1)
	require.NoError(t, err)
	var sum FundConsumeStats
	for _, row := range got {
		addFundConsumeStats(&sum, &FundConsumeStats{
			TotalQuota: row.TotalQuota, PointsConsumed: row.PointsConsumed,
			CreditConsumed: row.CreditConsumed, CashConsumed: row.CashConsumed,
		})
	}
	require.Equal(t, want.TotalQuota, sum.TotalQuota)
	require.Equal(t, want.PointsConsumed, sum.PointsConsumed)
	require.Equal(t, want.CreditConsumed, sum.CreditConsumed)
	require.Equal(t, want.CashConsumed, sum.CashConsumed)
}

// 读路径拆成「头部零头 logs + 整小时汇总表 + 尾部零头 logs」，
// 拼接结果必须与直接聚合 logs 完全一致（不能重复也不能漏掉边界）。
func TestGetFundConsumeStatsFromRollup_HeadAndTail(t *testing.T) {
	resetFundConsumeStats(t)
	hour := baseHour()

	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 300, Type: LogTypeConsume, Quota: 1000})         // 早于 start，必须排除
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 1800, Type: LogTypeConsume, Quota: 100})         // 头部零头
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 3599, Type: LogTypeRefund, Quota: 10})           // 头部零头（退款）
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 3600 + 60, Type: LogTypeConsume, Quota: 200})    // 汇总表整小时
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 7200 + 900, Type: LogTypeConsume, Quota: 300})   // 尾部零头（未汇总）
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 7200 + 5000, Type: LogTypeConsume, Quota: 7000}) // 晚于 end，必须排除

	_, err := rollFundConsumeRange(hour, hour+7200)
	require.NoError(t, err)
	require.NoError(t, saveFundConsumeMeta(hour, hour+3600)) // 前两小时已物化

	start := hour + 1800
	end := hour + 7200 + 1200
	got, err := getFundConsumeStats(start, end)
	require.NoError(t, err)
	want, err := getFundConsumeStatsLive(start, end)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

// 只汇总了第一小时时，第二小时必须退回 logs 现算，不能静默少报。
func TestGetFundConsumeStatsFromRollup_UnrolledHourFallsBackToLogs(t *testing.T) {
	resetFundConsumeStats(t)
	hour := baseHour()

	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 10, Type: LogTypeConsume, Quota: 100})
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 3600 + 10, Type: LogTypeConsume, Quota: 7})

	_, err := rollFundConsumeRange(hour, hour+3600)
	require.NoError(t, err)
	require.NoError(t, saveFundConsumeMeta(hour, hour))

	want, err := getFundConsumeStatsLive(hour, hour+7200-1)
	require.NoError(t, err)
	got, err := getFundConsumeStats(hour, hour+7200-1)
	require.NoError(t, err)
	require.Equal(t, int64(107), got.TotalQuota, "未汇总的第二小时必须从 logs 补上")
	require.Equal(t, want, got)
}

// 完全没有 meta（首次部署、回填未完成）时整段退回 logs，不能返回空。
func TestGetFundConsumeStatsFromRollup_NoMetaFallsBackToLogs(t *testing.T) {
	resetFundConsumeStats(t)
	hour := baseHour()

	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 10, Type: LogTypeConsume, Quota: 42})

	want, err := getFundConsumeStatsLive(hour, hour+3600-1)
	require.NoError(t, err)
	got, err := getFundConsumeStats(hour, hour+3600-1)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

// 同一小时重算两次，库里仍是一行、值不叠加。
func TestRollFundConsumeRange_Idempotent(t *testing.T) {
	resetFundConsumeStats(t)
	hour := baseHour()

	for i := 0; i < 3; i++ {
		insertFundConsumeTestLog(t, &Log{
			UserId: 10, CreatedAt: hour + int64(i), Type: LogTypeConsume, Quota: 100,
		})
	}
	_, err := rollFundConsumeRange(hour, hour+3600)
	require.NoError(t, err)
	_, err = rollFundConsumeRange(hour, hour+3600)
	require.NoError(t, err)

	var rows []*FundConsumeHourly
	require.NoError(t, DB.Where("hour_ts = ?", hour).Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, int64(300), rows[0].TotalQuota)
	require.Equal(t, int64(300), rows[0].CashConsumed)
}

// 首次回填起点从最早的消费/退款日志所在小时开始（自洽校验的窗口会一直往后长，
// 固定 N 天的回填迟早会把基线甩出覆盖区）。
func TestEarliestFundConsumeHour(t *testing.T) {
	resetFundConsumeStats(t)
	hour := baseHour()

	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 123, Type: LogTypeConsume, Quota: 1})
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour + 50, Type: LogTypeError, Quota: 1}) // 非消费/退款不计
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: hour - 3600 + 50, Type: LogTypeConsume, Quota: 1})

	got, err := earliestFundConsumeHour(floorToHour(common.GetTimestamp()))
	require.NoError(t, err)
	require.Equal(t, hour-3600, got)
}

// 汇总任务全链路：首次部署从最早日志所在小时开始回填到上一完整小时，
// 写进 meta 的首尾小时要正确；10 天的跨度覆盖多个 7 天分块。
// 增量运行要回算最近窗口，接住迟到落库的日志。
func TestFundConsumeStatsRollupOnce_BackfillsMetaAndRerolls(t *testing.T) {
	resetFundConsumeStats(t)

	now := common.GetTimestamp()
	currentHour := floorToHour(now)
	firstAt := currentHour - 10*86400 + 123
	midAt := currentHour - 25*3600 + 456

	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: firstAt, Type: LogTypeConsume, Quota: 100, PointsConsumed: 30})
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: midAt, Type: LogTypeRefund, Quota: 20, PointsConsumed: 10})
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: now, Type: LogTypeConsume, Quota: 300})

	RollFundConsumeStatsOnce()
	first, last, err := getFundConsumeMeta()
	require.NoError(t, err)
	require.Equal(t, floorToHour(firstAt), first, "首次回填从最早日志所在小时开始")

	afterHour := floorToHour(common.GetTimestamp())
	require.True(t, last == currentHour-3600 || last == afterHour-3600,
		"尾小时应推进到最近一个已完结小时，got=%d", last)
	require.Equal(t, int64(0), first%3600)
	require.Equal(t, int64(0), last%3600)

	check := func() {
		t.Helper()
		end := common.GetTimestamp()
		got, err := getFundConsumeStats(firstAt, end)
		require.NoError(t, err)
		want, err := getFundConsumeStatsLive(firstAt, end)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	check()

	// 在已物化的尾小时里补一条「迟到」的日志（等价于多副本时钟偏差）。
	// 下一轮若没有把 from 拉回最近的整小时窗口，这条日志就不会进汇总表。
	insertFundConsumeTestLog(t, &Log{UserId: 1, CreatedAt: last + 10, Type: LogTypeConsume, Quota: 50})
	RollFundConsumeStatsOnce()
	check()
}

// 首次查最早日志失败时必须中止本轮、不能推进 meta；否则 first_rolled_hour 会被写成
// 最近的时间，更早的历史永远回填不到，自洽校验会一直整段扫 logs。
func TestFundConsumeStatsRollupOnce_EarliestLogQueryErrorAborts(t *testing.T) {
	resetFundConsumeStats(t)
	saved := LOG_DB
	broken, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	brokenSQL, err := broken.DB()
	require.NoError(t, err)
	t.Cleanup(func() {
		LOG_DB = saved
		_ = brokenSQL.Close()
	})
	LOG_DB = broken // 这个库没有 logs 表 → 查最早日志必然报错

	RollFundConsumeStatsOnce()

	first, last, err := getFundConsumeMeta()
	require.NoError(t, err)
	require.Equal(t, int64(-1), first, "查询最早日志失败时不能写 first_rolled_hour")
	require.Equal(t, int64(-1), last, "查询最早日志失败时不能推进 last_rolled_hour")
}

// summary 缓存：同一 key 第二次命中旧值；refresh 强制重算；Purge 后再次重算。
func TestGetFundSummaryCached_RefreshAndPurge(t *testing.T) {
	resetFundConsumeStats(t)
	now := common.GetTimestamp()
	start, end := now-3600, now+3600

	seed := func(ref string) {
		_, err := InsertFundEntry(&FundEntry{
			UserId: 1, CreatedAt: now,
			Account: FundAccountCash, Kind: FundKindPrepay,
			QuotaDelta: 100000, CashFen: 5000,
			Source: FundSourceOnlinePay, RefType: FundRefTopUp, RefId: ref,
		})
		require.NoError(t, err)
	}
	revenue := func() int64 {
		s, err := GetFundSummaryCached(start, end, false)
		require.NoError(t, err)
		return s.Revenue.CashFenTotal
	}

	seed("cache-1")
	require.Equal(t, int64(5000), revenue())
	seed("cache-2")
	require.Equal(t, int64(5000), revenue(), "未 refresh 应命中缓存")
	refreshed, err := GetFundSummaryCached(start, end, true)
	require.NoError(t, err)
	require.Equal(t, int64(10000), refreshed.Revenue.CashFenTotal, "refresh 应强制重算")

	seed("cache-3")
	require.Equal(t, int64(10000), revenue(), "refresh 后的结果应已写回缓存")
	PurgeFundReportCaches()
	require.Equal(t, int64(15000), revenue(), "Purge 后应重新计算")
}

// 初始化基线会改变 consistency 的 has_baseline，必须让旧缓存失效。
func TestGetFundConsistencyCached_InvalidatedByBaselineInit(t *testing.T) {
	resetFundConsumeStats(t)
	require.NoError(t, DB.Create(&User{Id: 77, Username: "cache-baseline", Role: 1, Status: 1, Quota: 50000}).Error)

	before, err := GetFundConsistencyCached(false)
	require.NoError(t, err)
	require.False(t, before.HasBaseline)

	_, err = InitFundBaseline(1)
	require.NoError(t, err)

	after, err := GetFundConsistencyCached(false)
	require.NoError(t, err)
	require.True(t, after.HasBaseline, "InitFundBaseline 后旧的无基线缓存必须失效")
}
