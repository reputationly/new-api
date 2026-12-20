package model

import (
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 对账报表的消费日志按小时预聚合。
//
// 为什么不再直查 logs：线上实测（2026-12-20）logs 164 万行 / 1.82GB，
// 30 天聚合扫 57.6 万行要 2.65s、基线（2026-09-24）至今扫 80.5 万行要 3.29s，
// 且这两个接口每次打开对账页都各算一遍（summary 与 consistency）。
// 汇总表沿用 group_stats_hourly 的做法：后台按小时重算、绝对值覆盖，
// 读路径成本从「窗口内日志行数」降到「窗口内小时数」。
const (
	fundConsumeStatsRollupInterval   = 10 * time.Minute
	fundConsumeStatsRerollHours      = 2
	fundConsumeStatsRollupChunkHours = 24 * 7
)

// FundConsumeHourly 一小时间窗内的净消费汇总，口径与 getFundConsumeStatsLive 完全一致：
// 消费与退款按类型取负净额化，套餐权益/订阅不动钱包的日志整条剔除。
type FundConsumeHourly struct {
	Id             int   `json:"id" gorm:"primaryKey"`
	HourTs         int64 `json:"hour_ts" gorm:"uniqueIndex:uk_fund_consume_hour,priority:1;not null"`
	TotalQuota     int64 `json:"total_quota" gorm:"not null;default:0"`
	PointsConsumed int64 `json:"points_consumed" gorm:"not null;default:0"`
	CreditConsumed int64 `json:"credit_consumed" gorm:"not null;default:0"`
	CashConsumed   int64 `json:"cash_consumed" gorm:"not null;default:0"`
	UpdatedAt      int64 `json:"updated_at" gorm:"not null;default:0"`
}

func (FundConsumeHourly) TableName() string { return "fund_consume_hourly" }

// FundConsumeMeta 汇总进度：只有 [FirstRolledHour, LastRolledHour] 闭区间内的小时是已物化的。
// 两端都记，理由同 GroupStatsMeta：没有请求的小时不会写行，取 MAX 会停在旧值；
// 起点用于识别「早于回填深度」的区间，必须退回 logs，宁可慢也不能少报。
type FundConsumeMeta struct {
	Id              int   `json:"id" gorm:"primaryKey"`
	FirstRolledHour int64 `json:"first_rolled_hour" gorm:"not null;default:-1"`
	LastRolledHour  int64 `json:"last_rolled_hour" gorm:"not null;default:-1"`
	UpdatedAt       int64 `json:"updated_at" gorm:"not null;default:0"`
}

func (FundConsumeMeta) TableName() string { return "fund_consume_meta" }

// aggregateFundConsumeByHour 按小时聚合 [startHour, endHourExclusive) 内的消费与退款日志。
func aggregateFundConsumeByHour(startHour, endHourExclusive int64) ([]*FundConsumeHourly, error) {
	if endHourExclusive <= startHour {
		return nil, nil
	}
	var rows []*FundConsumeHourly
	err := fundConsumeLogsQuery(LOG_DB).
		Select(logHourBucketExpr+" as hour_ts, "+fundConsumeStatsAggregateSelect()).
		Where("logs.created_at >= ? AND logs.created_at < ?", startHour, endHourExclusive).
		Group(logHourBucketExpr).
		Scan(&rows).Error
	return rows, err
}

// ---------------------------------------------------------------------------
// 汇总任务
// ---------------------------------------------------------------------------

var fundConsumeStatsRollupMu sync.Mutex

// StartFundConsumeStatsRollupTask 启动小时汇总任务（仅主节点）。
//
// 主节点切换时新主节点从 meta 的进度继续；多副本各跑一遍只会把同一小时重算 N 次
// （写入幂等，但没必要），所以同 group_stats_hourly 一样只在主节点启动。
func StartFundConsumeStatsRollupTask() {
	if !common.IsMasterNode {
		return
	}
	go func() {
		fundConsumeStatsRollupOnce()
		ticker := time.NewTicker(fundConsumeStatsRollupInterval)
		defer ticker.Stop()
		for range ticker.C {
			fundConsumeStatsRollupOnce()
		}
	}()
}

// RollFundConsumeStatsOnce 供测试与运维手动触发一次汇总。
func RollFundConsumeStatsOnce() { fundConsumeStatsRollupOnce() }

func fundConsumeStatsRollupOnce() {
	if !fundConsumeStatsRollupMu.TryLock() {
		return
	}
	defer fundConsumeStatsRollupMu.Unlock()

	now := common.GetTimestamp()
	currentHour := floorToHour(now)
	lastCompleted := currentHour - 3600
	if lastCompleted <= 0 {
		return
	}

	firstRolled, lastRolled, err := getFundConsumeMeta()
	if err != nil {
		common.SysError("读取资金消费汇总进度失败: " + err.Error())
		return
	}

	from := lastRolled + 3600
	if firstRolled < 0 || lastRolled < 0 {
		// 首次部署：从最早的消费日志开始回填，而不是只回填最近 N 天。
		// 自洽校验的时间范围是「基线至今」，基线固定在 2026-09-24，会一直往前走；
		// 只回填一个固定天数的话，过一阵子基线就会落到覆盖区之外，又退回整段扫 logs。
		from, err = earliestFundConsumeHour(currentHour)
		if err != nil {
			// 不能把查询失败当成「没有日志」：那样 first_rolled_hour 会被写成最近时间，
			// 之后只从 last+3600 往前推，更早的历史永远不再回填（结果仍对，但会一直慢）。
			// 中止本轮，留待下个 tick 重试。
			common.SysError("读取最早消费日志时间失败: " + err.Error())
			return
		}
	}
	// 每次顺带重算最近几个已完结小时，吸收多副本时钟偏差导致的迟到写入。
	if rerollFrom := lastCompleted - int64(fundConsumeStatsRerollHours-1)*3600; from > rerollFrom {
		from = rerollFrom
	}
	if from > lastCompleted {
		return
	}

	isCatchUp := (lastCompleted-from)/3600+1 > int64(fundConsumeStatsRerollHours)+1
	total := 0
	for start := from; start <= lastCompleted; start += fundConsumeStatsRollupChunkHours * 3600 {
		end := start + fundConsumeStatsRollupChunkHours*3600
		if end > lastCompleted+3600 {
			end = lastCompleted + 3600
		}
		n, err := rollFundConsumeRange(start, end)
		if err != nil {
			common.SysError("资金消费汇总写入失败: " + err.Error())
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
			if err := saveFundConsumeMeta(newFirst, newLast); err != nil {
				common.SysError("保存资金消费汇总进度失败: " + err.Error())
				return
			}
			firstRolled, lastRolled = newFirst, newLast
		}
	}
	if isCatchUp {
		common.SysLog(fmt.Sprintf("资金消费汇总: 回填至 %s，本次写入 %d 行",
			time.Unix(lastRolled, 0).Format("2006-01-02 15:04"), total))
	}
}

// earliestFundConsumeHour 取最早一条消费/退款日志所在的小时。没有日志时退化为上一小时。
// 查询出错必须把 error 交回调用方，不能当成「没有日志」推进 meta。
func earliestFundConsumeHour(currentHour int64) (int64, error) {
	var minTs int64
	if err := LOG_DB.Table("logs").
		Where("logs.type IN ?", []int{LogTypeConsume, LogTypeRefund}).
		Select("COALESCE(MIN(logs.created_at), 0)").
		Scan(&minTs).Error; err != nil {
		return 0, err
	}
	if minTs <= 0 {
		return currentHour - 3600, nil
	}
	return floorToHour(minTs), nil
}

// rollFundConsumeRange 重算 [startHour, endHourExclusive) 内的小时并绝对值覆盖。
func rollFundConsumeRange(startHour, endHourExclusive int64) (int, error) {
	rows, err := aggregateFundConsumeByHour(startHour, endHourExclusive)
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	now := common.GetTimestamp()
	for _, row := range rows {
		row.UpdatedAt = now
	}
	err = DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "hour_ts"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"total_quota", "points_consumed", "credit_consumed", "cash_consumed", "updated_at",
		}),
	}).CreateInBatches(rows, 200).Error
	if err != nil {
		return 0, err
	}
	return len(rows), nil
}

func getFundConsumeMeta() (int64, int64, error) {
	var meta FundConsumeMeta
	if err := DB.Where("id = ?", 1).Limit(1).Find(&meta).Error; err != nil {
		return -1, -1, err
	}
	if meta.Id == 0 {
		return -1, -1, nil
	}
	return meta.FirstRolledHour, meta.LastRolledHour, nil
}

func saveFundConsumeMeta(firstHour, lastHour int64) error {
	meta := &FundConsumeMeta{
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

// getFundConsumeStatsFromRollup 汇总 [start, end]（含两端）的净消费。
//
// 区间拆成三段：头部零头小时（logs）、已汇总的整小时（汇总表）、尾部零头与未汇总区间
// （logs）。未汇总的区间一律退回 logs，宁可慢也不能少报——定时任务停机或首次回填未完成
// 时，汇总表的残缺结果会让对账数字悄悄变小。
func getFundConsumeStatsFromRollup(start, end int64) (*FundConsumeStats, error) {
	stats := &FundConsumeStats{}
	if end < start {
		return stats, nil
	}

	firstRolled, lastRolled, err := getFundConsumeMeta()
	if err != nil {
		return nil, err
	}
	// 已物化的是 [firstRolled, lastRolled] 闭区间，换算成半开区间 [coveredStart, coveredEnd)。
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
		part, err := queryFundConsumeHours(tableStart, tableEnd)
		if err != nil {
			return nil, err
		}
		addFundConsumeStats(stats, part)
		if start < tableStart {
			part, err = getFundConsumeStatsLive(start, tableStart-1)
			if err != nil {
				return nil, err
			}
			addFundConsumeStats(stats, part)
		}
		if tableEnd <= end {
			part, err = getFundConsumeStatsLive(tableEnd, end)
			if err != nil {
				return nil, err
			}
			addFundConsumeStats(stats, part)
		}
		return stats, nil
	}

	part, err := getFundConsumeStatsLive(start, end)
	if err != nil {
		return nil, err
	}
	addFundConsumeStats(stats, part)
	return stats, nil
}

// queryFundConsumeHours 从汇总表读整小时区间 [startHour, endHourExclusive)。
func queryFundConsumeHours(startHour, endHourExclusive int64) (*FundConsumeStats, error) {
	stats := &FundConsumeStats{}
	if endHourExclusive <= startHour {
		return stats, nil
	}
	err := DB.Table(FundConsumeHourly{}.TableName()).
		Select("COALESCE(SUM(total_quota), 0) as total_quota, "+
			"COALESCE(SUM(points_consumed), 0) as points_consumed, "+
			"COALESCE(SUM(credit_consumed), 0) as credit_consumed, "+
			"COALESCE(SUM(cash_consumed), 0) as cash_consumed").
		Where("hour_ts >= ? AND hour_ts < ?", startHour, endHourExclusive).
		Scan(stats).Error
	if err != nil {
		return nil, err
	}
	return stats, nil
}

func addFundConsumeStats(dst, src *FundConsumeStats) {
	if dst == nil || src == nil {
		return
	}
	dst.TotalQuota += src.TotalQuota
	dst.PointsConsumed += src.PointsConsumed
	dst.CreditConsumed += src.CreditConsumed
	dst.CashConsumed += src.CashConsumed
}

// fundConsumeLogsQuery 是直查 logs 的公共过滤条件（live 与小时聚合同一口径）。
func fundConsumeLogsQuery(db *gorm.DB) *gorm.DB {
	return db.Table("logs").
		Where("logs.type IN ?", []int{LogTypeConsume, LogTypeRefund}).
		Where("COALESCE(logs.other, '') NOT LIKE ?", logOtherSubscriptionPattern).
		Where("COALESCE(logs.other, '') NOT LIKE ?", logOtherEntitlementPattern)
}

// fundConsumeStatsAggregateSelect 四个净额聚合表达式；live 查询与小时聚合共用，
// 避免两处口径漂移（退款取负、现金逐行 max 截 0、积分/授信取负）。
func fundConsumeStatsAggregateSelect() string {
	return fmt.Sprintf(
		"COALESCE(SUM(CASE WHEN type = %[1]d THEN -quota ELSE quota END),0) as total_quota, "+
			"COALESCE(SUM(CASE WHEN type = %[1]d THEN -points_consumed ELSE points_consumed END),0) as points_consumed, "+
			"COALESCE(SUM(CASE WHEN type = %[1]d THEN -credit_consumed ELSE credit_consumed END),0) as credit_consumed, "+
			"COALESCE(SUM((CASE WHEN type = %[1]d THEN -1 ELSE 1 END) * "+
			"(CASE WHEN quota - points_consumed - credit_consumed > 0 THEN quota - points_consumed - credit_consumed ELSE 0 END)),0) as cash_consumed",
		LogTypeRefund)
}
