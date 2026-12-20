package model

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"gorm.io/gorm"
)

// Boss 看板单次查询的最大天数，与「对账管理」里的收入报表同口径：
// 消耗侧要扫 logs 表，不设上限会让一次请求拖垮数据库。
const BossDashboardMaxRangeDays = 92

// 看板固定按北京时间切日。中国没有夏令时，用固定时区避免容器缺 tzdata 时
// time.LoadLocation 失败，也保证跨环境口径一致。
const bossDashboardOffsetSeconds int64 = 8 * 3600

var bossDashboardLocation = time.FixedZone("Asia/Shanghai", int(bossDashboardOffsetSeconds))

// BossUsageTotals 是 new-api 消耗的统一口径。
// InputTokens 对应日志的 prompt_tokens，OutputTokens 对应 completion_tokens；
// Quota 是平台额度，前端按系统汇率换算展示。
type BossUsageTotals struct {
	RequestCount int64 `json:"request_count"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
	Quota        int64 `json:"quota"`
}

func (t *BossUsageTotals) add(other BossUsageTotals) {
	t.RequestCount += other.RequestCount
	t.InputTokens += other.InputTokens
	t.OutputTokens += other.OutputTokens
	t.TotalTokens += other.TotalTokens
	t.Quota += other.Quota
}

type BossUsageDaily struct {
	Date         string `json:"date"`
	RequestCount int64  `json:"request_count"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	TotalTokens  int64  `json:"total_tokens"`
	Quota        int64  `json:"quota"`
	Synced       *bool  `json:"synced,omitempty"`
}

// BossNewAPIUsage 是 new-api 侧汇总。All 是未扣火山渠道的全量；
// NonVolcano 是看板真正纳入合计的口径；VolcanoExcluded 是管理员指定渠道的小计。
type BossNewAPIUsage struct {
	NonVolcano        BossUsageTotals  `json:"non_volcano"`
	All               BossUsageTotals  `json:"all"`
	VolcanoExcluded   BossUsageTotals  `json:"volcano_excluded"`
	VolcanoChannelIDs []int            `json:"volcano_channel_ids"`
	Daily             []BossUsageDaily `json:"daily"`
}

type bossHourlyUsageRow struct {
	HourBucket          int64 `gorm:"column:hour_bucket"`
	RequestCount        int64 `gorm:"column:request_count"`
	InputTokens         int64 `gorm:"column:input_tokens"`
	OutputTokens        int64 `gorm:"column:output_tokens"`
	Quota               int64 `gorm:"column:quota"`
	VolcanoRequestCount int64 `gorm:"column:volcano_request_count"`
	VolcanoInputTokens  int64 `gorm:"column:volcano_input_tokens"`
	VolcanoOutputTokens int64 `gorm:"column:volcano_output_tokens"`
	VolcanoQuota        int64 `gorm:"column:volcano_quota"`
}

// BossDateRangeUnix 把北京时间自然日起止转成 [start, endExclusive) 的 Unix 秒。
func BossDateRangeUnix(startDate, endDate string) (start int64, endExclusive int64, err error) {
	startDay, err := time.ParseInLocation("2006-01-02", startDate, bossDashboardLocation)
	if err != nil {
		return 0, 0, fmt.Errorf("起始日期格式应为 YYYY-MM-DD")
	}
	endDay, err := time.ParseInLocation("2006-01-02", endDate, bossDashboardLocation)
	if err != nil {
		return 0, 0, fmt.Errorf("结束日期格式应为 YYYY-MM-DD")
	}
	if endDay.Before(startDay) {
		return 0, 0, fmt.Errorf("结束日期不能早于起始日期")
	}
	days := int(endDay.Sub(startDay).Hours()/24) + 1
	if days > BossDashboardMaxRangeDays {
		return 0, 0, fmt.Errorf("查询跨度不得超过 %d 天", BossDashboardMaxRangeDays)
	}
	return startDay.Unix(), endDay.AddDate(0, 0, 1).Unix(), nil
}

// BossDateKeys 返回闭区间内的北京时间日期串，用来把按小时聚合的数据补齐成
// 连续的时间轴（前端画图不依赖后端补零）。
func BossDateKeys(start, endExclusive int64) []string {
	if endExclusive <= start {
		return nil
	}
	startDay := time.Unix(start, 0).In(bossDashboardLocation)
	endDay := time.Unix(endExclusive-1, 0).In(bossDashboardLocation)
	startDay = time.Date(startDay.Year(), startDay.Month(), startDay.Day(), 0, 0, 0, 0, bossDashboardLocation)
	endDay = time.Date(endDay.Year(), endDay.Month(), endDay.Day(), 0, 0, 0, 0, bossDashboardLocation)
	keys := make([]string, 0, 32)
	for d := startDay; !d.After(endDay); d = d.AddDate(0, 0, 1) {
		keys = append(keys, d.Format("2006-01-02"))
	}
	return keys
}

func bossDayKey(unixSeconds int64) string {
	return time.Unix(unixSeconds, 0).In(bossDashboardLocation).Format("2006-01-02")
}

func normalizeBossChannelIDs(ids []int) []int {
	if len(ids) == 0 {
		return []int{}
	}
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	sort.Ints(out)
	return out
}

func bossInListExpr(ids []int, column string, valueExpr string) string {
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	return fmt.Sprintf("CASE WHEN %s IN (%s) THEN %s ELSE 0 END", column, placeholders, valueExpr)
}

// GetBossNewAPIUsage 从 logs 实时聚合 new-api 消耗，并在同一次 SQL 里算出
// 管理员指定火山渠道的小计。必须一次查询同时拿全量与火山小计：分两次查在
// 高流量下会有新日志落到两次查询之间，减出来可能是负数。
//
// request_count 这里等于 LogTypeConsume 日志行数：异步任务的差额结算可能再追加
// 一条消费日志，所以它不等同于真实请求次数。前端按“消费记录数”口径展示。
func GetBossNewAPIUsage(start, endExclusive int64, volcanoChannelIDs []int) (*BossNewAPIUsage, error) {
	ids := normalizeBossChannelIDs(volcanoChannelIDs)

	hourExpr := "created_at - created_at % 3600"
	selectExpr := hourExpr + " AS hour_bucket, " +
		"COUNT(*) AS request_count, " +
		"COALESCE(SUM(prompt_tokens), 0) AS input_tokens, " +
		"COALESCE(SUM(completion_tokens), 0) AS output_tokens, " +
		"COALESCE(SUM(quota), 0) AS quota"
	args := make([]any, 0, len(ids)*4)
	if len(ids) == 0 {
		selectExpr += ", 0 AS volcano_request_count, 0 AS volcano_input_tokens, 0 AS volcano_output_tokens, 0 AS volcano_quota"
	} else {
		for i := 0; i < 4; i++ {
			for _, id := range ids {
				args = append(args, id)
			}
		}
		selectExpr += ", " +
			"COALESCE(SUM(" + bossInListExpr(ids, "channel_id", "1") + "), 0) AS volcano_request_count, " +
			"COALESCE(SUM(" + bossInListExpr(ids, "channel_id", "prompt_tokens") + "), 0) AS volcano_input_tokens, " +
			"COALESCE(SUM(" + bossInListExpr(ids, "channel_id", "completion_tokens") + "), 0) AS volcano_output_tokens, " +
			"COALESCE(SUM(" + bossInListExpr(ids, "channel_id", "quota") + "), 0) AS volcano_quota"
	}

	var rows []bossHourlyUsageRow
	err := LOG_DB.Model(&Log{}).
		Select(selectExpr, args...).
		Where("type = ? AND created_at >= ? AND created_at < ?", LogTypeConsume, start, endExclusive).
		Group("hour_bucket").
		Order("hour_bucket ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	out := &BossNewAPIUsage{VolcanoChannelIDs: ids}
	byDay := make(map[string]*BossUsageDaily, 32)
	for _, row := range rows {
		all := BossUsageTotals{
			RequestCount: row.RequestCount,
			InputTokens:  row.InputTokens,
			OutputTokens: row.OutputTokens,
			TotalTokens:  row.InputTokens + row.OutputTokens,
			Quota:        row.Quota,
		}
		excluded := BossUsageTotals{
			RequestCount: row.VolcanoRequestCount,
			InputTokens:  row.VolcanoInputTokens,
			OutputTokens: row.VolcanoOutputTokens,
			TotalTokens:  row.VolcanoInputTokens + row.VolcanoOutputTokens,
			Quota:        row.VolcanoQuota,
		}
		nonVolcano := BossUsageTotals{
			RequestCount: all.RequestCount - excluded.RequestCount,
			InputTokens:  all.InputTokens - excluded.InputTokens,
			OutputTokens: all.OutputTokens - excluded.OutputTokens,
			TotalTokens:  all.TotalTokens - excluded.TotalTokens,
			Quota:        all.Quota - excluded.Quota,
		}
		out.All.add(all)
		out.VolcanoExcluded.add(excluded)
		out.NonVolcano.add(nonVolcano)

		day := bossDayKey(row.HourBucket)
		d := byDay[day]
		if d == nil {
			d = &BossUsageDaily{Date: day}
			byDay[day] = d
		}
		d.RequestCount += nonVolcano.RequestCount
		d.InputTokens += nonVolcano.InputTokens
		d.OutputTokens += nonVolcano.OutputTokens
		d.TotalTokens += nonVolcano.TotalTokens
		d.Quota += nonVolcano.Quota
	}

	for _, day := range BossDateKeys(start, endExclusive) {
		d := &BossUsageDaily{Date: day}
		if got := byDay[day]; got != nil {
			d = got
		}
		out.Daily = append(out.Daily, *d)
	}
	return out, nil
}

// BossSiliconUsageDaily 是硅基（光谷）面板的日 × 渠道 × 模型快照。
// 面板没有长期 API Token，数据由外部同步器经管理员授权后写入，因此看板不直接
// 依赖线上网页；渠道/模型 id 保留原始值用于定位，展示时仍以 label/name 为准。
type BossSiliconUsageDaily struct {
	Id                    int    `json:"id" gorm:"primaryKey"`
	StatDate              string `json:"stat_date" gorm:"type:varchar(10);not null;uniqueIndex:idx_boss_silicon_daily,priority:1"`
	ChannelId             int    `json:"channel_id" gorm:"not null;uniqueIndex:idx_boss_silicon_daily,priority:2"`
	ChannelName           string `json:"channel_name" gorm:"type:varchar(255);not null;default:''"`
	ChannelModelId        int    `json:"channel_model_id" gorm:"not null;uniqueIndex:idx_boss_silicon_daily,priority:3"`
	ChannelModelName      string `json:"channel_model_name" gorm:"type:varchar(255);not null;default:''"`
	ChannelModelLabel     string `json:"channel_model_label" gorm:"type:varchar(255);not null;default:''"`
	RequestCount          int64  `json:"request_count"`
	SuccessCount          int64  `json:"success_count"`
	FailureCount          int64  `json:"failure_count"`
	InputTokens           int64  `json:"input_tokens"`
	CachedInputTokens     int64  `json:"cached_input_tokens"`
	UncachedInputTokens   int64  `json:"uncached_input_tokens"`
	OutputTokens          int64  `json:"output_tokens"`
	OutputReasoningTokens int64  `json:"output_reasoning_tokens"`
	TotalTokens           int64  `json:"total_tokens"`
	SyncedAt              int64  `json:"synced_at"`
}

func (BossSiliconUsageDaily) TableName() string { return "boss_silicon_usage_daily" }

// BossSiliconSyncDay 记录硅基同步器成功覆盖过的自然日；即使某天真实零消耗、
// 没有任何 usage 行，也会留下一条同步记录，用来区分「零消耗」和「未同步」。
type BossSiliconSyncDay struct {
	StatDate string `json:"stat_date" gorm:"type:varchar(10);primaryKey"`
	SyncedAt int64  `json:"synced_at"`
	RowCount int    `json:"row_count"`
}

func (BossSiliconSyncDay) TableName() string { return "boss_silicon_sync_days" }

type BossSiliconUsageTotals struct {
	RequestCount          int64 `json:"request_count"`
	SuccessCount          int64 `json:"success_count"`
	FailureCount          int64 `json:"failure_count"`
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	UncachedInputTokens   int64 `json:"uncached_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	OutputReasoningTokens int64 `json:"output_reasoning_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

func (t *BossSiliconUsageTotals) add(other BossSiliconUsageTotals) {
	t.RequestCount += other.RequestCount
	t.SuccessCount += other.SuccessCount
	t.FailureCount += other.FailureCount
	t.InputTokens += other.InputTokens
	t.CachedInputTokens += other.CachedInputTokens
	t.UncachedInputTokens += other.UncachedInputTokens
	t.OutputTokens += other.OutputTokens
	t.OutputReasoningTokens += other.OutputReasoningTokens
	t.TotalTokens += other.TotalTokens
}

type BossSiliconModelUsage struct {
	ModelName string `json:"model_name"`
	BossSiliconUsageTotals
}

type BossSiliconUsage struct {
	BossSiliconUsageTotals
	Models       []BossSiliconModelUsage `json:"models"`
	Daily        []BossUsageDaily        `json:"daily"`
	LastSyncedAt int64                   `json:"last_synced_at"`
	SyncedDays   int                     `json:"synced_days"`
	UnsyncedDays int                     `json:"unsynced_days"`
}

func siliconRowTotals(row *BossSiliconUsageDaily) BossSiliconUsageTotals {
	return BossSiliconUsageTotals{
		RequestCount:          row.RequestCount,
		SuccessCount:          row.SuccessCount,
		FailureCount:          row.FailureCount,
		InputTokens:           row.InputTokens,
		CachedInputTokens:     row.CachedInputTokens,
		UncachedInputTokens:   row.UncachedInputTokens,
		OutputTokens:          row.OutputTokens,
		OutputReasoningTokens: row.OutputReasoningTokens,
		TotalTokens:           row.TotalTokens,
	}
}

func siliconModelName(row *BossSiliconUsageDaily) string {
	for _, name := range []string{row.ChannelModelLabel, row.ChannelModelName} {
		if s := strings.TrimSpace(name); s != "" {
			return s
		}
	}
	return fmt.Sprintf("模型 %d", row.ChannelModelId)
}

func GetBossSiliconUsage(startDate, endDate string) (*BossSiliconUsage, error) {
	out := &BossSiliconUsage{}
	var rows []BossSiliconUsageDaily
	err := DB.Where("stat_date >= ? AND stat_date <= ?", startDate, endDate).
		Order("stat_date ASC, id ASC").
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	var syncDays []BossSiliconSyncDay
	if err := DB.Where("stat_date >= ? AND stat_date <= ?", startDate, endDate).
		Find(&syncDays).Error; err != nil {
		return nil, err
	}
	syncDaySet := make(map[string]struct{}, len(syncDays))
	for i := range syncDays {
		syncDaySet[syncDays[i].StatDate] = struct{}{}
		if syncDays[i].SyncedAt > out.LastSyncedAt {
			out.LastSyncedAt = syncDays[i].SyncedAt
		}
	}

	models := make(map[string]*BossSiliconModelUsage)
	byDay := make(map[string]*BossUsageDaily)
	for i := range rows {
		row := &rows[i]
		totals := siliconRowTotals(row)
		out.BossSiliconUsageTotals.add(totals)
		name := siliconModelName(row)
		model := models[name]
		if model == nil {
			model = &BossSiliconModelUsage{ModelName: name}
			models[name] = model
		}
		model.BossSiliconUsageTotals.add(totals)

		day := byDay[row.StatDate]
		if day == nil {
			day = &BossUsageDaily{Date: row.StatDate}
			byDay[row.StatDate] = day
		}
		day.RequestCount += row.RequestCount
		day.InputTokens += row.InputTokens
		day.OutputTokens += row.OutputTokens
		day.TotalTokens += row.TotalTokens
	}

	out.Models = make([]BossSiliconModelUsage, 0, len(models))
	for _, m := range models {
		out.Models = append(out.Models, *m)
	}
	sort.Slice(out.Models, func(i, j int) bool {
		if out.Models[i].TotalTokens != out.Models[j].TotalTokens {
			return out.Models[i].TotalTokens > out.Models[j].TotalTokens
		}
		return out.Models[i].ModelName < out.Models[j].ModelName
	})

	if start, endExclusive, err := BossDateRangeUnix(startDate, endDate); err == nil {
		for _, day := range BossDateKeys(start, endExclusive) {
			d := &BossUsageDaily{Date: day}
			if got := byDay[day]; got != nil {
				d = got
			}
			_, synced := syncDaySet[day]
			if synced {
				out.SyncedDays++
			} else {
				out.UnsyncedDays++
			}
			d.Synced = &synced
			out.Daily = append(out.Daily, *d)
		}
	}
	return out, nil
}

type BossSiliconUsageDayInput struct {
	Date string
	Rows []BossSiliconUsageDaily
}

// ReplaceBossSiliconUsageDays 按天整体替换硅基快照：同一天重跑会覆盖旧数据，
// 不会重复累加；SyncAt 由服务端统一写入，不信任调用方时钟。
func ReplaceBossSiliconUsageDays(days []BossSiliconUsageDayInput) error {
	now := common.GetTimestamp()
	return DB.Transaction(func(tx *gorm.DB) error {
		for _, day := range days {
			if err := tx.Where("stat_date = ?", day.Date).Delete(&BossSiliconUsageDaily{}).Error; err != nil {
				return err
			}
			if err := tx.Where("stat_date = ?", day.Date).Delete(&BossSiliconSyncDay{}).Error; err != nil {
				return err
			}
			if len(day.Rows) == 0 {
				if err := tx.Create(&BossSiliconSyncDay{
					StatDate: day.Date,
					SyncedAt: now,
					RowCount: 0,
				}).Error; err != nil {
					return err
				}
				continue
			}
			rows := make([]BossSiliconUsageDaily, 0, len(day.Rows))
			seen := make(map[string]struct{}, len(day.Rows))
			for _, row := range day.Rows {
				row.Id = 0
				row.StatDate = day.Date
				row.SyncedAt = now
				key := fmt.Sprintf("%d-%d", row.ChannelId, row.ChannelModelId)
				if _, ok := seen[key]; ok {
					// 重复键说明上游返回异常；保留第一条，避免把错误数据重复插入。
					continue
				}
				seen[key] = struct{}{}
				rows = append(rows, row)
			}
			if err := tx.CreateInBatches(&rows, 200).Error; err != nil {
				return err
			}
			if err := tx.Create(&BossSiliconSyncDay{
				StatDate: day.Date,
				SyncedAt: now,
				RowCount: len(rows),
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

type BossChannelOption struct {
	Id       int    `json:"id"`
	Name     string `json:"name"`
	Type     int    `json:"type"`
	TypeName string `json:"type_name" gorm:"-"`
	Status   int    `json:"status"`
	Tag      string `json:"tag"`
}

// GetBossChannelOptions 只给看板的火山渠道选择器返回管理所需的最小字段，
// 不读也不返回渠道密钥、base_url 等敏感配置。
func GetBossChannelOptions() ([]BossChannelOption, error) {
	var rows []BossChannelOption
	err := DB.Model(&Channel{}).
		Select("id, name, type, status, COALESCE(tag, '') AS tag").
		Order("id ASC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for i := range rows {
		rows[i].TypeName = constant.GetChannelTypeName(rows[i].Type)
	}
	return rows, nil
}
