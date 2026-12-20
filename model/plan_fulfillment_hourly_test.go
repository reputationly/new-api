package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func resetPlanFulfillmentHourly(t *testing.T) {
	t.Helper()
	truncateTables(t)
	require.NoError(t, DB.Exec("DELETE FROM plan_fulfillment_hourly").Error)
	require.NoError(t, DB.Exec("DELETE FROM plan_fulfillment_meta").Error)
}

func planFulfillmentOther(t *testing.T, kv map[string]interface{}) string {
	t.Helper()
	b, err := common.Marshal(kv)
	require.NoError(t, err)
	return string(b)
}

func insertPlanFulfillmentTestLog(t *testing.T, row *Log) {
	t.Helper()
	if row.Username == "" {
		row.Username = "plan-fulfillment"
	}
	if row.ModelName == "" {
		row.ModelName = "test-model"
	}
	require.NoError(t, LOG_DB.Create(row).Error)
}

func planStatByPlan(t *testing.T, rows []*PlanFulfillmentHourly) map[int]*PlanFulfillmentHourly {
	t.Helper()
	out := make(map[int]*PlanFulfillmentHourly, len(rows))
	for _, row := range rows {
		out[row.PlanId] = row
	}
	return out
}

// 日志解析/小时聚合必须与原来 service 里的逐条逻辑一致：等值/成本/退款净额化、
// 无成本单列、退款不减调用次数、subscription_id 反查套餐、超额只数消费。
func TestAggregatePlanFulfillmentByHour_QuotaSemantics(t *testing.T) {
	resetPlanFulfillmentHourly(t)
	hour := baseHour()
	require.NoError(t, DB.Create(&UserSubscription{Id: 9001, UserId: 1, PlanId: 2, Status: "active"}).Error)

	logs := []*Log{
		{CreatedAt: hour + 10, Type: LogTypeConsume, Quota: 1000,
			Other: planFulfillmentOther(t, map[string]interface{}{
				"billing_source": "entitlement", "entitlement_plan_id": float64(1), "cost_quota": float64(500),
			})},
		{CreatedAt: hour + 20, Type: LogTypeConsume, Quota: 2000,
			Other: planFulfillmentOther(t, map[string]interface{}{
				"billing_source": "entitlement", "entitlement_plan_id": float64(1),
			})},
		{CreatedAt: hour + 30, Type: LogTypeRefund, Quota: 500,
			Other: planFulfillmentOther(t, map[string]interface{}{
				"billing_source": "entitlement", "entitlement_plan_id": float64(1), "cost_quota": float64(250),
			})},
		// 只有 subscription_id，要经 user_subscriptions 反查到 plan 2
		{CreatedAt: hour + 40, Type: LogTypeConsume, Quota: 300,
			Other: planFulfillmentOther(t, map[string]interface{}{
				"billing_source": "subscription", "subscription_id": float64(9001), "cost_quota": float64(150),
			})},
		{CreatedAt: hour + 50, Type: LogTypeConsume, Quota: 400,
			Other: planFulfillmentOther(t, map[string]interface{}{
				"billing_source":       "wallet",
				"entitlement_fallback": map[string]interface{}{"plan_id": float64(1), "reason": "count_exhausted"},
			})},
		// 退款不算超额次数（资金侧另有净额）
		{CreatedAt: hour + 60, Type: LogTypeRefund, Quota: 999,
			Other: planFulfillmentOther(t, map[string]interface{}{
				"billing_source":       "wallet",
				"entitlement_fallback": map[string]interface{}{"plan_id": float64(1)},
			})},
		{CreatedAt: hour + 70, Type: LogTypeConsume, Quota: 777,
			Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "wallet"})},
		{CreatedAt: hour + 80, Type: LogTypeConsume, Quota: 555, Other: "not-json"},
	}
	for _, row := range logs {
		insertPlanFulfillmentTestLog(t, row)
	}

	rows, err := aggregatePlanFulfillmentByHour(hour, hour+3600)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	byPlan := planStatByPlan(t, rows)

	p1 := byPlan[1]
	require.NotNil(t, p1)
	require.Equal(t, int64(2), p1.CallCount, "退款不计调用次数")
	require.Equal(t, int64(1), p1.UncostedCalls)
	require.Equal(t, float64(2500), p1.ValueQuota, "1000 + 2000 - 500")
	require.Equal(t, float64(250), p1.CostQuota, "500 - 250")
	require.Equal(t, float64(2000), p1.UncostedQuota)
	require.Equal(t, int64(1), p1.OverageCount)
	require.Equal(t, float64(400), p1.OverageQuota)

	p2 := byPlan[2]
	require.NotNil(t, p2)
	require.Equal(t, int64(1), p2.CallCount)
	require.Equal(t, float64(300), p2.ValueQuota)
	require.Equal(t, float64(150), p2.CostQuota)

	// 与直查 logs 的读路径完全一致。
	want, err := loadPlanFulfillmentLogStatsLive(hour, hour+3600-1)
	require.NoError(t, err)
	require.Equal(t, want[1].CallCount, p1.CallCount)
	require.Equal(t, want[1].ValueQuota, p1.ValueQuota)
	require.Equal(t, want[2].CostQuota, p2.CostQuota)
}

// 读路径拆成头部零头 + 汇总整小时 + 尾部零头，拼接结果必须与直查 logs 一致。
func TestGetPlanFulfillmentLogStats_HeadAndTail(t *testing.T) {
	resetPlanFulfillmentHourly(t)
	hour := baseHour()

	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: hour + 300, Type: LogTypeConsume, Quota: 1000,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(1)})})
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: hour + 1800, Type: LogTypeConsume, Quota: 100,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(1)})})
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: hour + 2000, Type: LogTypeConsume, Quota: 50,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "wallet",
			"entitlement_fallback": map[string]interface{}{"plan_id": float64(2)}})})
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: hour + 3600 + 60, Type: LogTypeConsume, Quota: 200,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(1)})})
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: hour + 3600 + 70, Type: LogTypeConsume, Quota: 250,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(2), "cost_quota": float64(100)})})
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: hour + 7200 + 900, Type: LogTypeConsume, Quota: 300,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "wallet",
			"entitlement_fallback": map[string]interface{}{"plan_id": float64(1)}})})
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: hour + 7200 + 5000, Type: LogTypeConsume, Quota: 7000,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(1)})})

	_, err := rollPlanFulfillmentRange(hour, hour+7200)
	require.NoError(t, err)
	require.NoError(t, savePlanFulfillmentMeta(hour, hour+3600)) // 前两小时已物化

	start := hour + 1800
	end := hour + 7200 + 1200
	got, err := GetPlanFulfillmentLogStats(start, end)
	require.NoError(t, err)
	want, err := loadPlanFulfillmentLogStatsLive(start, end)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

// 完全没有 meta 时整段退回 logs（首次部署/回填未完成）。
func TestGetPlanFulfillmentLogStats_NoMetaFallsBackToLogs(t *testing.T) {
	resetPlanFulfillmentHourly(t)
	hour := baseHour()
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: hour + 10, Type: LogTypeConsume, Quota: 42,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(1)})})

	got, err := GetPlanFulfillmentLogStats(hour, hour+3600-1)
	require.NoError(t, err)
	require.Equal(t, float64(42), got[1].ValueQuota)

	want, err := loadPlanFulfillmentLogStatsLive(hour, hour+3600-1)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

// 汇总任务全链路：从最早日志小时开始回填、推进 meta 到尾小时；迟到日志下一轮回算。
func TestPlanFulfillmentRollupOnce_BackfillsMetaAndRerolls(t *testing.T) {
	resetPlanFulfillmentHourly(t)

	now := common.GetTimestamp()
	currentHour := floorToHour(now)
	firstAt := currentHour - 10*86400 + 123
	midAt := currentHour - 25*3600 + 456

	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: firstAt, Type: LogTypeConsume, Quota: 1000,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(1)})})
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: midAt, Type: LogTypeConsume, Quota: 400,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "wallet",
			"entitlement_fallback": map[string]interface{}{"plan_id": float64(1)}})})
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: now, Type: LogTypeConsume, Quota: 300,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(1)})})

	RollPlanFulfillmentStatsOnce()
	first, last, err := getPlanFulfillmentMeta()
	require.NoError(t, err)
	require.Equal(t, floorToHour(firstAt), first)
	afterHour := floorToHour(common.GetTimestamp())
	require.True(t, last == currentHour-3600 || last == afterHour-3600)

	check := func() {
		t.Helper()
		end := common.GetTimestamp()
		got, err := GetPlanFulfillmentLogStats(firstAt, end)
		require.NoError(t, err)
		want, err := loadPlanFulfillmentLogStatsLive(firstAt, end)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	check()

	// 在已物化的尾小时里补一条「迟到」的日志，下一轮回算窗口必须把它接住。
	insertPlanFulfillmentTestLog(t, &Log{CreatedAt: last + 10, Type: LogTypeConsume, Quota: 50,
		Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(2)})})
	RollPlanFulfillmentStatsOnce()
	check()
}

// 同一小时重算两次不产生重复行、不累加。
func TestRollPlanFulfillmentRange_Idempotent(t *testing.T) {
	resetPlanFulfillmentHourly(t)
	hour := baseHour()
	for i := 0; i < 3; i++ {
		insertPlanFulfillmentTestLog(t, &Log{CreatedAt: hour + int64(i), Type: LogTypeConsume, Quota: 100,
			Other: planFulfillmentOther(t, map[string]interface{}{"billing_source": "entitlement", "entitlement_plan_id": float64(1)})})
	}
	_, err := rollPlanFulfillmentRange(hour, hour+3600)
	require.NoError(t, err)
	_, err = rollPlanFulfillmentRange(hour, hour+3600)
	require.NoError(t, err)

	var rows []*PlanFulfillmentHourly
	require.NoError(t, DB.Where("plan_id = ? AND hour_ts = ?", 1, hour).Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, int64(3), rows[0].CallCount)
	require.Equal(t, float64(300), rows[0].ValueQuota)
}
