package model

import (
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// PlatformDailyUsage 是平台概览中按北京时间自然日汇总的消耗。
// RequestCount 等于消费日志条数；TotalTokens 为输入与输出 token 之和。
type PlatformDailyUsage struct {
	Date             string `json:"date"`
	RequestCount     int64  `json:"request_count"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
}

// PlatformModelUsage 是平台概览中单个模型的 token 消耗汇总。
type PlatformModelUsage struct {
	ModelName        string `json:"model_name"`
	RequestCount     int64  `json:"request_count"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
}

// PlatformGroupUsage 是某个分组在统计区间内的用量汇总。
// ModelCount 是该分组当前启用的模型数；用量与每日/TOP10 都来自消费日志。
type PlatformGroupUsage struct {
	Group            string               `json:"group"`
	ModelCount       int                  `json:"model_count"`
	RequestCount     int64                `json:"request_count"`
	PromptTokens     int64                `json:"prompt_tokens"`
	CompletionTokens int64                `json:"completion_tokens"`
	TotalTokens      int64                `json:"total_tokens"`
	Daily            []PlatformDailyUsage `json:"daily"`
	TopModels        []PlatformModelUsage `json:"top_models"`
	// AllModels 是该分组下所有可见模型的汇总（TopModels 只是它的前 10 条），
	// 仅供控制器合并多分组 TOP10 用，不对外输出。
	AllModels []PlatformModelUsage `json:"-"`
}

type platformGroupHourRow struct {
	GroupName        string `gorm:"column:group_name"`
	HourBucket       int64  `gorm:"column:hour_bucket"`
	RequestCount     int64  `gorm:"column:request_count"`
	PromptTokens     int64  `gorm:"column:prompt_tokens"`
	CompletionTokens int64  `gorm:"column:completion_tokens"`
}

type platformGroupModelRow struct {
	GroupName        string `gorm:"column:group_name"`
	ModelName        string `gorm:"column:model_name"`
	RequestCount     int64  `gorm:"column:request_count"`
	PromptTokens     int64  `gorm:"column:prompt_tokens"`
	CompletionTokens int64  `gorm:"column:completion_tokens"`
	TotalTokens      int64  `gorm:"column:total_tokens"`
}

type platformModelHourRow struct {
	HourBucket       int64  `gorm:"column:hour_bucket"`
	ModelName        string `gorm:"column:model_name"`
	RequestCount     int64  `gorm:"column:request_count"`
	PromptTokens     int64  `gorm:"column:prompt_tokens"`
	CompletionTokens int64  `gorm:"column:completion_tokens"`
}

// platformGroupColumn 返回主库下 group 列的引用形式，供 abilities 等主库表使用。
// 测试等未走完整 InitDB 的场景 commonGroupCol 可能尚未初始化，按数据库类型兜底。
func platformGroupColumn() string {
	if commonGroupCol != "" {
		return commonGroupCol
	}
	if common.UsingPostgreSQL {
		return `"group"`
	}
	return "`group`"
}

// platformLogGroupColumn 返回日志库下 group 列的引用形式。日志库可能通过 LOG_SQL_DSN
// 独立部署，方言与主库不同，所以必须用 logGroupCol，不能借用 commonGroupCol。
func platformLogGroupColumn() string {
	if logGroupCol != "" {
		return logGroupCol
	}
	if LOG_DB != nil && LOG_DB.Dialector != nil && LOG_DB.Dialector.Name() == "postgres" {
		return `"group"`
	}
	return "`group`"
}

// platformGroupHourUsageQuery / platformGroupModelUsageQuery 拆成独立函数，便于
// 方言测试用 ToSQL 检查日志库的 group 列引用是否走 logGroupCol。
func platformGroupHourUsageQuery(db *gorm.DB, start int64, endExclusive int64) *gorm.DB {
	groupExpr := "COALESCE(" + platformLogGroupColumn() + ", '')"
	hourExpr := "created_at - created_at % 3600"
	return db.Model(&Log{}).
		Select(groupExpr+" AS group_name, "+hourExpr+" AS hour_bucket, COUNT(*) AS request_count, "+
			"COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, "+
			"COALESCE(SUM(completion_tokens), 0) AS completion_tokens").
		Where("type = ? AND created_at >= ? AND created_at < ?", LogTypeConsume, start, endExclusive).
		Group(groupExpr + ", hour_bucket").
		Order("group_name ASC, hour_bucket ASC")
}

func platformGroupModelUsageQuery(db *gorm.DB, start int64, endExclusive int64) *gorm.DB {
	groupExpr := "COALESCE(" + platformLogGroupColumn() + ", '')"
	return db.Model(&Log{}).
		Select(groupExpr+" AS group_name, model_name, COUNT(*) AS request_count, "+
			"COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, "+
			"COALESCE(SUM(completion_tokens), 0) AS completion_tokens, "+
			"COALESCE(SUM(prompt_tokens), 0) + COALESCE(SUM(completion_tokens), 0) AS total_tokens").
		Where("type = ? AND created_at >= ? AND created_at < ? AND model_name <> ''", LogTypeConsume, start, endExclusive).
		Group(groupExpr + ", model_name").
		Order("group_name ASC, total_tokens DESC, model_name ASC")
}

// GetPlatformUsageByGroup 从消费日志实时汇总区间 [start, endExclusive) 内
// 每个分组的调用次数、token、每日趋势和按总 token 倒序的前 10 个模型。
//
// 只统计 type=consume 的日志；日界按北京时间切分，缺失的日期补零。
func GetPlatformUsageByGroup(start int64, endExclusive int64) (map[string]*PlatformGroupUsage, error) {
	var hourRows []platformGroupHourRow
	err := platformGroupHourUsageQuery(LOG_DB, start, endExclusive).Scan(&hourRows).Error
	if err != nil {
		return nil, err
	}

	byGroup := make(map[string]*PlatformGroupUsage)
	dailyByGroup := make(map[string]map[string]*PlatformDailyUsage)
	for _, row := range hourRows {
		usage := byGroup[row.GroupName]
		if usage == nil {
			usage = &PlatformGroupUsage{
				Group:     row.GroupName,
				Daily:     []PlatformDailyUsage{},
				TopModels: []PlatformModelUsage{},
				AllModels: []PlatformModelUsage{},
			}
			byGroup[row.GroupName] = usage
		}
		usage.RequestCount += row.RequestCount
		usage.PromptTokens += row.PromptTokens
		usage.CompletionTokens += row.CompletionTokens

		day := time.Unix(row.HourBucket, 0).In(bossDashboardLocation).Format("2006-01-02")
		dailyByGroup[row.GroupName] = appendPlatformDaily(
			dailyByGroup[row.GroupName], day, row.RequestCount, row.PromptTokens, row.CompletionTokens)
	}

	// 先按 (分组, 模型) 聚合。AllModels 保留完整结果供多分组再合并；TopModels
	// 才是本组前 10 名，最多只截一次。
	var modelRows []platformGroupModelRow
	err = platformGroupModelUsageQuery(LOG_DB, start, endExclusive).Scan(&modelRows).Error
	if err != nil {
		return nil, err
	}
	hidden := HasHiddenModelNames()
	for _, row := range modelRows {
		usage := byGroup[row.GroupName]
		if usage == nil {
			usage = &PlatformGroupUsage{
				Group:     row.GroupName,
				Daily:     []PlatformDailyUsage{},
				TopModels: []PlatformModelUsage{},
				AllModels: []PlatformModelUsage{},
			}
			byGroup[row.GroupName] = usage
		}
		if hidden && IsHiddenModelName(row.ModelName) {
			continue
		}
		item := PlatformModelUsage{
			ModelName:        row.ModelName,
			RequestCount:     row.RequestCount,
			PromptTokens:     row.PromptTokens,
			CompletionTokens: row.CompletionTokens,
			TotalTokens:      row.TotalTokens,
		}
		usage.AllModels = append(usage.AllModels, item)
		if len(usage.TopModels) < 10 {
			usage.TopModels = append(usage.TopModels, item)
		}
	}

	dates := BossDateKeys(start, endExclusive)
	for group, usage := range byGroup {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
		usage.Daily = make([]PlatformDailyUsage, 0, len(dates))
		dailyByDate := dailyByGroup[group]
		for _, date := range dates {
			if daily := dailyByDate[date]; daily != nil {
				usage.Daily = append(usage.Daily, *daily)
			} else {
				usage.Daily = append(usage.Daily, PlatformDailyUsage{Date: date})
			}
		}
	}
	return byGroup, nil
}

func appendPlatformDaily(days map[string]*PlatformDailyUsage, date string, requestCount, promptTokens, completionTokens int64) map[string]*PlatformDailyUsage {
	if days == nil {
		days = make(map[string]*PlatformDailyUsage)
	}
	daily := days[date]
	if daily == nil {
		daily = &PlatformDailyUsage{Date: date}
		days[date] = daily
	}
	daily.RequestCount += requestCount
	daily.PromptTokens += promptTokens
	daily.CompletionTokens += completionTokens
	daily.TotalTokens += promptTokens + completionTokens
	return days
}

// GetEnabledModelNamesByGroup 返回每个分组当前启用的模型名（已去重、已过滤隐藏模型，
// 每组按名称排序）。分组取自 abilities.group，即请求实际路由到的分组。
func GetEnabledModelNamesByGroup() (map[string][]string, error) {
	groupCol := platformGroupColumn()
	var rows []struct {
		GroupName string `gorm:"column:group_name"`
		ModelName string `gorm:"column:model_name"`
	}
	err := DB.Table("abilities").
		Select(groupCol+" AS group_name, model AS model_name").
		Where("enabled = ?", true).
		Group(groupCol + ", model").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}

	hidden := HasHiddenModelNames()
	modelsByGroup := make(map[string][]string)
	for _, row := range rows {
		if hidden && IsHiddenModelName(row.ModelName) {
			continue
		}
		modelsByGroup[row.GroupName] = append(modelsByGroup[row.GroupName], row.ModelName)
	}
	for group := range modelsByGroup {
		sort.Strings(modelsByGroup[group])
	}
	return modelsByGroup, nil
}

// PlatformMaaSUsage 是单次按 (小时, 模型) 聚合得到的 MaaS 平台（已剔除火山渠道）
// 整体用量。总量、每日、模型分布都来自这一份结果，避免多次查询之间新日志写入
// 造成 top_models + other 与总量对不上。
type PlatformMaaSUsage struct {
	RequestCount     int64                `json:"request_count"`
	PromptTokens     int64                `json:"prompt_tokens"`
	CompletionTokens int64                `json:"completion_tokens"`
	TotalTokens      int64                `json:"total_tokens"`
	Daily            []PlatformDailyUsage `json:"daily"`
	Models           []PlatformModelUsage `json:"models"`
}

// GetPlatformMaaSUsage 汇总 MaaS 平台的消费日志（type=2），并按全局看板的火山
// 渠道名单剔除已计入火山账户数据的渠道。返回的 Models 已过滤空模型名与隐藏模型，
// 且按 total_tokens 倒序排好；其他请求没有命名的用量只计入总量，不进入模型榜。
func GetPlatformMaaSUsage(start int64, endExclusive int64, excludeChannelIDs []int) (*PlatformMaaSUsage, error) {
	excluded := make([]int, 0, len(excludeChannelIDs))
	for _, id := range excludeChannelIDs {
		if id > 0 {
			excluded = append(excluded, id)
		}
	}
	hourExpr := "created_at - created_at % 3600"
	query := LOG_DB.Model(&Log{}).
		Select(hourExpr+" AS hour_bucket, model_name, COUNT(*) AS request_count, "+
			"COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, "+
			"COALESCE(SUM(completion_tokens), 0) AS completion_tokens").
		Where("type = ? AND created_at >= ? AND created_at < ?", LogTypeConsume, start, endExclusive)
	if len(excluded) > 0 {
		query = query.Where("channel_id NOT IN ?", excluded)
	}
	var rows []platformModelHourRow
	if err := query.Group(hourExpr + ", model_name").
		Order("hour_bucket ASC, model_name ASC").
		Scan(&rows).Error; err != nil {
		return nil, err
	}

	out := &PlatformMaaSUsage{}
	dailyByDate := make(map[string]*PlatformDailyUsage)
	modelsByName := make(map[string]*PlatformModelUsage)
	hidden := HasHiddenModelNames()
	for _, row := range rows {
		out.RequestCount += row.RequestCount
		out.PromptTokens += row.PromptTokens
		out.CompletionTokens += row.CompletionTokens
		date := time.Unix(row.HourBucket, 0).In(bossDashboardLocation).Format("2006-01-02")
		dailyByDate = appendPlatformDaily(dailyByDate, date, row.RequestCount, row.PromptTokens, row.CompletionTokens)
		if row.ModelName == "" || (hidden && IsHiddenModelName(row.ModelName)) {
			continue
		}
		item := modelsByName[row.ModelName]
		if item == nil {
			item = &PlatformModelUsage{ModelName: row.ModelName}
			modelsByName[row.ModelName] = item
		}
		item.RequestCount += row.RequestCount
		item.PromptTokens += row.PromptTokens
		item.CompletionTokens += row.CompletionTokens
		item.TotalTokens += row.PromptTokens + row.CompletionTokens
	}
	out.TotalTokens = out.PromptTokens + out.CompletionTokens

	dates := BossDateKeys(start, endExclusive)
	out.Daily = make([]PlatformDailyUsage, 0, len(dates))
	for _, date := range dates {
		if daily := dailyByDate[date]; daily != nil {
			out.Daily = append(out.Daily, *daily)
		} else {
			out.Daily = append(out.Daily, PlatformDailyUsage{Date: date})
		}
	}
	out.Models = make([]PlatformModelUsage, 0, len(modelsByName))
	for _, item := range modelsByName {
		out.Models = append(out.Models, *item)
	}
	sort.Slice(out.Models, func(i, j int) bool {
		if out.Models[i].TotalTokens != out.Models[j].TotalTokens {
			return out.Models[i].TotalTokens > out.Models[j].TotalTokens
		}
		return out.Models[i].ModelName < out.Models[j].ModelName
	})
	return out, nil
}
