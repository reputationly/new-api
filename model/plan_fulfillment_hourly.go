package model

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm/clause"
)

// 套餐履约率报表的按「套餐 × 小时」预聚合。
//
// 之前 BuildPlanFulfillmentReport 直接 ScanPlanRelatedLogs：要在 logs 上用三条
// other LIKE 扫整个时间窗。线上实测（2026-12-20）30 天窗口扫 58.3 万行要 3.66s，
// 且生产当时一条套餐日志都没有——时间全花在空扫上。这里沿用 fund_consume_hourly
// 的做法，把每个套餐每小时的日志贡献物化，读路径只按小时数聚合。
const (
	planFulfillmentRollupInterval   = 10 * time.Minute
	planFulfillmentRerollHours      = 2
	planFulfillmentRollupChunkHours = 24 * 7
)

// PlanFulfillmentLogStat 一个套餐在某个时间窗内的日志侧汇总。字段与
// service.planAccum 的日志部分同名语义（金额单位 quota；成本为成本比 × 原价的浮点）。
type PlanFulfillmentLogStat struct {
	PlanId        int
	CallCount     int64
	UncostedCalls int64
	ValueQuota    float64
	CostQuota     float64
	UncostedQuota float64
	OverageCount  int64
	OverageQuota  float64
}

func (s *PlanFulfillmentLogStat) add(other *PlanFulfillmentLogStat) {
	if s == nil || other == nil {
		return
	}
	s.CallCount += other.CallCount
	s.UncostedCalls += other.UncostedCalls
	s.ValueQuota += other.ValueQuota
	s.CostQuota += other.CostQuota
	s.UncostedQuota += other.UncostedQuota
	s.OverageCount += other.OverageCount
	s.OverageQuota += other.OverageQuota
}

// PlanFulfillmentHourly 单个套餐在某个小时内的日志侧汇总。
type PlanFulfillmentHourly struct {
	Id            int     `json:"id" gorm:"primaryKey"`
	PlanId        int     `json:"plan_id" gorm:"uniqueIndex:uk_plan_fulfillment_hour,priority:1;not null"`
	HourTs        int64   `json:"hour_ts" gorm:"uniqueIndex:uk_plan_fulfillment_hour,priority:2;index:idx_plan_fulfillment_hour_ts;not null"`
	CallCount     int64   `json:"call_count" gorm:"not null;default:0"`
	UncostedCalls int64   `json:"uncosted_calls" gorm:"not null;default:0"`
	ValueQuota    float64 `json:"value_quota" gorm:"not null;default:0"`
	CostQuota     float64 `json:"cost_quota" gorm:"not null;default:0"`
	UncostedQuota float64 `json:"uncosted_quota" gorm:"not null;default:0"`
	OverageCount  int64   `json:"overage_count" gorm:"not null;default:0"`
	OverageQuota  float64 `json:"overage_quota" gorm:"not null;default:0"`
	UpdatedAt     int64   `json:"updated_at" gorm:"not null;default:0"`
}

func (PlanFulfillmentHourly) TableName() string { return "plan_fulfillment_hourly" }

// PlanFulfillmentMeta 汇总进度，语义同 FundConsumeMeta：只有
// [FirstRolledHour, LastRolledHour] 闭区间内的小时是已物化的。
type PlanFulfillmentMeta struct {
	Id              int   `json:"id" gorm:"primaryKey"`
	FirstRolledHour int64 `json:"first_rolled_hour" gorm:"not null;default:-1"`
	LastRolledHour  int64 `json:"last_rolled_hour" gorm:"not null;default:-1"`
	UpdatedAt       int64 `json:"updated_at" gorm:"not null;default:0"`
}

func (PlanFulfillmentMeta) TableName() string { return "plan_fulfillment_meta" }

// planNumberOf 从 other 的 JSON 反序列化结果里取数值（JSON 数字默认是 float64）。
func planNumberOf(other map[string]interface{}, key string) (float64, bool) {
	v, ok := other[key].(float64)
	return v, ok
}

// parsePlanFulfillmentLog 解析一条消费/退款日志对套餐履约报表的贡献。
//
// 口径与原来的 service.BuildPlanFulfillmentReport 逐条一致：
//   - entitlement / subscription：等值按 quota 净额化，成本取 other.cost_quota 净额化；
//     没有 cost_quota 时记入「成本未知」；只有消费日志计调用次数。
//   - entitlement_fallback：只在消费日志里计超额次数与金额。
//   - 只有 subscription_id、没有 plan id 的日志：返回 subId 供调用方反查套餐。
func parsePlanFulfillmentLog(l *Log) (planId, subId int, stat PlanFulfillmentLogStat, ok bool) {
	var other map[string]interface{}
	if err := common.UnmarshalJsonStr(l.Other, &other); err != nil || other == nil {
		return 0, 0, stat, false
	}
	if l.Type != LogTypeConsume && l.Type != LogTypeRefund {
		return 0, 0, stat, false
	}

	sign := 1.0
	if l.Type == LogTypeRefund {
		sign = -1
	}
	quota := float64(l.Quota)

	if bs := other["billing_source"]; bs == LogBillingEntitlement || bs == LogBillingSubscription {
		if pid, has := planNumberOf(other, "entitlement_plan_id"); has && pid > 0 {
			planId = int(pid)
		} else if pid, has := planNumberOf(other, "subscription_plan_id"); has && pid > 0 {
			planId = int(pid)
		} else if sid, has := planNumberOf(other, "subscription_id"); has && sid > 0 {
			subId = int(sid)
		} else {
			return 0, 0, stat, false
		}
		stat.ValueQuota = sign * quota
		cost, hasCost := planNumberOf(other, "cost_quota")
		if hasCost {
			stat.CostQuota = sign * cost
		} else {
			stat.UncostedQuota = sign * quota
		}
		if l.Type == LogTypeConsume {
			stat.CallCount = 1
			if !hasCost {
				stat.UncostedCalls = 1
			}
		}
		return planId, subId, stat, true
	}

	if fb, has := other["entitlement_fallback"].(map[string]interface{}); has && l.Type == LogTypeConsume {
		if pid, hasPid := planNumberOf(fb, "plan_id"); hasPid && pid > 0 {
			stat.OverageCount = 1
			stat.OverageQuota = quota
			return int(pid), 0, stat, true
		}
	}
	return 0, 0, stat, false
}

// loadPlanFulfillmentLogStatsByHour 直接扫 logs，返回 hour -> planId -> 统计。
// hour 由日志的 created_at 取整到小时，与小时汇总表的键同口径。
func loadPlanFulfillmentLogStatsByHour(start, end int64) (map[int64]map[int]*PlanFulfillmentLogStat, error) {
	byHour := map[int64]map[int]*PlanFulfillmentLogStat{}
	byHourSub := map[int64]map[int]*PlanFulfillmentLogStat{}

	add := func(dst map[int64]map[int]*PlanFulfillmentLogStat, hour int64, id int, part *PlanFulfillmentLogStat) {
		hourStats := dst[hour]
		if hourStats == nil {
			hourStats = map[int]*PlanFulfillmentLogStat{}
			dst[hour] = hourStats
		}
		current := hourStats[id]
		if current == nil {
			copyPart := *part
			copyPart.PlanId = id
			hourStats[id] = &copyPart
			return
		}
		current.add(part)
	}

	err := ScanPlanRelatedLogs(start, end, func(logs []*Log) error {
		for _, l := range logs {
			planId, subId, part, ok := parsePlanFulfillmentLog(l)
			if !ok {
				continue
			}
			hour := floorToHour(l.CreatedAt)
			if planId > 0 {
				add(byHour, hour, planId, &part)
			} else {
				add(byHourSub, hour, subId, &part)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if len(byHourSub) > 0 {
		subIdSet := map[int]struct{}{}
		for _, subs := range byHourSub {
			for sid := range subs {
				subIdSet[sid] = struct{}{}
			}
		}
		subIds := make([]int, 0, len(subIdSet))
		for sid := range subIdSet {
			subIds = append(subIds, sid)
		}
		planOf, err := SubscriptionPlanIds(subIds)
		if err != nil {
			return nil, err
		}
		for hour, subs := range byHourSub {
			for sid, part := range subs {
				pid, ok := planOf[sid]
				if !ok {
					continue
				}
				add(byHour, hour, pid, part)
			}
		}
	}
	return byHour, nil
}

// aggregatePlanFulfillmentByHour 按「套餐 × 小时」重算 [startHour, endHourExclusive)。
func aggregatePlanFulfillmentByHour(startHour, endHourExclusive int64) ([]*PlanFulfillmentHourly, error) {
	if endHourExclusive <= startHour {
		return nil, nil
	}
	byHour, err := loadPlanFulfillmentLogStatsByHour(startHour, endHourExclusive-1)
	if err != nil {
		return nil, err
	}
	rows := make([]*PlanFulfillmentHourly, 0)
	for hour, stats := range byHour {
		for planId, stat := range stats {
			rows = append(rows, &PlanFulfillmentHourly{
				PlanId: planId, HourTs: hour,
				CallCount: stat.CallCount, UncostedCalls: stat.UncostedCalls,
				ValueQuota: stat.ValueQuota, CostQuota: stat.CostQuota,
				UncostedQuota: stat.UncostedQuota,
				OverageCount:  stat.OverageCount, OverageQuota: stat.OverageQuota,
			})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].HourTs != rows[j].HourTs {
			return rows[i].HourTs < rows[j].HourTs
		}
		return rows[i].PlanId < rows[j].PlanId
	})
	return rows, nil
}

// ---------------------------------------------------------------------------
// 汇总任务
// ---------------------------------------------------------------------------

var planFulfillmentRollupMu sync.Mutex

// StartPlanFulfillmentRollupTask 启动套餐履约日志的小时汇总任务（仅主节点）。
func StartPlanFulfillmentRollupTask() {
	if !common.IsMasterNode {
		return
	}
	go func() {
		planFulfillmentRollupOnce()
		ticker := time.NewTicker(planFulfillmentRollupInterval)
		defer ticker.Stop()
		for range ticker.C {
			planFulfillmentRollupOnce()
		}
	}()
}

// RollPlanFulfillmentStatsOnce 供测试与运维手动触发一次汇总。
func RollPlanFulfillmentStatsOnce() { planFulfillmentRollupOnce() }

func planFulfillmentRollupOnce() {
	if !planFulfillmentRollupMu.TryLock() {
		return
	}
	defer planFulfillmentRollupMu.Unlock()

	now := common.GetTimestamp()
	currentHour := floorToHour(now)
	lastCompleted := currentHour - 3600
	if lastCompleted <= 0 {
		return
	}

	firstRolled, lastRolled, err := getPlanFulfillmentMeta()
	if err != nil {
		common.SysError("读取套餐履约汇总进度失败: " + err.Error())
		return
	}

	from := lastRolled + 3600
	if firstRolled < 0 || lastRolled < 0 {
		// 与消费汇总同样：首次从最早的消费/退款日志开始回填，不能固定只回填 N 天。
		from, err = earliestConsumeLogHour(currentHour)
		if err != nil {
			common.SysError("读取最早消费日志时间失败: " + err.Error())
			return
		}
	}
	// 每次顺带重算最近几个已完结小时，吸收多副本时钟偏差导致的迟到写入。
	if rerollFrom := lastCompleted - int64(planFulfillmentRerollHours-1)*3600; from > rerollFrom {
		from = rerollFrom
	}
	if from > lastCompleted {
		return
	}

	isCatchUp := (lastCompleted-from)/3600+1 > int64(planFulfillmentRerollHours)+1
	total := 0
	for start := from; start <= lastCompleted; start += planFulfillmentRollupChunkHours * 3600 {
		end := start + planFulfillmentRollupChunkHours*3600
		if end > lastCompleted+3600 {
			end = lastCompleted + 3600
		}
		n, err := rollPlanFulfillmentRange(start, end)
		if err != nil {
			common.SysError("套餐履约汇总写入失败: " + err.Error())
			return
		}
		total += n
		chunkFirst, chunkLast := start, end-3600
		newFirst, newLast := firstRolled, lastRolled
		if newFirst < 0 || chunkFirst < newFirst {
			newFirst = chunkFirst
		}
		if chunkLast > newLast {
			newLast = chunkLast
		}
		if newFirst != firstRolled || newLast != lastRolled {
			if err := savePlanFulfillmentMeta(newFirst, newLast); err != nil {
				common.SysError("保存套餐履约汇总进度失败: " + err.Error())
				return
			}
			firstRolled, lastRolled = newFirst, newLast
		}
	}
	if isCatchUp {
		common.SysLog(fmt.Sprintf("套餐履约汇总: 回填至 %s，本次写入 %d 行",
			time.Unix(lastRolled, 0).Format("2006-01-02 15:04"), total))
	}
}

// rollPlanFulfillmentRange 重算 [startHour, endHourExclusive) 并按 (plan_id, hour_ts) 绝对值覆盖。
func rollPlanFulfillmentRange(startHour, endHourExclusive int64) (int, error) {
	rows, err := aggregatePlanFulfillmentByHour(startHour, endHourExclusive)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	now := common.GetTimestamp()
	for _, row := range rows {
		row.UpdatedAt = now
	}
	err = DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "plan_id"}, {Name: "hour_ts"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"call_count", "uncosted_calls", "value_quota", "cost_quota",
			"uncosted_quota", "overage_count", "overage_quota", "updated_at",
		}),
	}).CreateInBatches(rows, 200).Error
	if err != nil {
		return 0, err
	}
	return len(rows), nil
}

func getPlanFulfillmentMeta() (int64, int64, error) {
	var meta PlanFulfillmentMeta
	if err := DB.Where("id = ?", 1).Limit(1).Find(&meta).Error; err != nil {
		return -1, -1, err
	}
	if meta.Id == 0 {
		return -1, -1, nil
	}
	return meta.FirstRolledHour, meta.LastRolledHour, nil
}

func savePlanFulfillmentMeta(firstHour, lastHour int64) error {
	meta := &PlanFulfillmentMeta{
		Id:              1,
		FirstRolledHour: firstHour,
		LastRolledHour:  lastHour,
		UpdatedAt:       common.GetTimestamp(),
	}
	return DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"first_rolled_hour", "last_rolled_hour", "updated_at",
		}),
	}).Create(meta).Error
}

// ---------------------------------------------------------------------------
// 读路径
// ---------------------------------------------------------------------------

// GetPlanFulfillmentLogStats 返回 [start, end]（含两端）内各套餐的日志侧汇总。
//
// 与 getFundConsumeStats 同样的三段拆分：头部零头（logs）、已汇总的整小时（汇总表）、
// 尾部零头与未汇总区间（logs）；未覆盖时整段退回 logs，结果正确优先。
func GetPlanFulfillmentLogStats(start, end int64) (map[int]*PlanFulfillmentLogStat, error) {
	stats := map[int]*PlanFulfillmentLogStat{}
	if end < start {
		return stats, nil
	}

	firstRolled, lastRolled, err := getPlanFulfillmentMeta()
	if err != nil {
		return nil, err
	}
	coveredStart, coveredEnd := int64(0), int64(0)
	if firstRolled >= 0 && lastRolled >= firstRolled {
		coveredStart = firstRolled
		coveredEnd = lastRolled + 3600
	}

	tableStart := ceilToHour(start)
	if tableStart < coveredStart {
		tableStart = coveredStart
	}
	tableEnd := floorToHour(end + 1)
	if tableEnd > coveredEnd {
		tableEnd = coveredEnd
	}

	if tableStart < tableEnd {
		part, err := queryPlanFulfillmentHours(tableStart, tableEnd)
		if err != nil {
			return nil, err
		}
		mergePlanFulfillmentLogStats(stats, part)
		if start < tableStart {
			part, err = loadPlanFulfillmentLogStatsLive(start, tableStart-1)
			if err != nil {
				return nil, err
			}
			mergePlanFulfillmentLogStats(stats, part)
		}
		if tableEnd <= end {
			part, err = loadPlanFulfillmentLogStatsLive(tableEnd, end)
			if err != nil {
				return nil, err
			}
			mergePlanFulfillmentLogStats(stats, part)
		}
		return stats, nil
	}

	part, err := loadPlanFulfillmentLogStatsLive(start, end)
	if err != nil {
		return nil, err
	}
	mergePlanFulfillmentLogStats(stats, part)
	return stats, nil
}

// loadPlanFulfillmentLogStatsLive 直查 logs 区间（可跨小时），按套餐合并。
func loadPlanFulfillmentLogStatsLive(start, end int64) (map[int]*PlanFulfillmentLogStat, error) {
	byHour, err := loadPlanFulfillmentLogStatsByHour(start, end)
	if err != nil {
		return nil, err
	}
	stats := map[int]*PlanFulfillmentLogStat{}
	for _, perPlan := range byHour {
		mergePlanFulfillmentLogStats(stats, perPlan)
	}
	return stats, nil
}

func queryPlanFulfillmentHours(startHour, endHourExclusive int64) (map[int]*PlanFulfillmentLogStat, error) {
	stats := map[int]*PlanFulfillmentLogStat{}
	if endHourExclusive <= startHour {
		return stats, nil
	}
	var rows []*PlanFulfillmentLogStat
	err := DB.Table(PlanFulfillmentHourly{}.TableName()).
		Select("plan_id, "+
			"COALESCE(SUM(call_count), 0) as call_count, "+
			"COALESCE(SUM(uncosted_calls), 0) as uncosted_calls, "+
			"COALESCE(SUM(value_quota), 0) as value_quota, "+
			"COALESCE(SUM(cost_quota), 0) as cost_quota, "+
			"COALESCE(SUM(uncosted_quota), 0) as uncosted_quota, "+
			"COALESCE(SUM(overage_count), 0) as overage_count, "+
			"COALESCE(SUM(overage_quota), 0) as overage_quota").
		Where("hour_ts >= ? AND hour_ts < ?", startHour, endHourExclusive).
		Group("plan_id").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		stats[row.PlanId] = row
	}
	return stats, nil
}

func mergePlanFulfillmentLogStats(dst, src map[int]*PlanFulfillmentLogStat) {
	for planId, s := range src {
		if s == nil {
			continue
		}
		current := dst[planId]
		if current == nil {
			copyStat := *s
			copyStat.PlanId = planId
			dst[planId] = &copyStat
			continue
		}
		current.add(s)
	}
}
