package model

import (
	"sort"
	"time"

	"github.com/QuantumNous/new-api/common"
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

// platformGroupColumn 返回当前数据库下 group 列的引用形式。测试等未走完整
// InitDB 的场景 commonGroupCol 可能尚未初始化，按数据库类型兜底。
func platformGroupColumn() string {
	if commonGroupCol != "" {
		return commonGroupCol
	}
	if common.UsingPostgreSQL {
		return `"group"`
	}
	return "`group`"
}

// GetPlatformUsageByGroup 从消费日志实时汇总区间 [start, endExclusive) 内
// 每个分组的调用次数、token、每日趋势和按总 token 倒序的前 10 个模型。
//
// 只统计 type=consume 的日志；日界按北京时间切分，缺失的日期补零。
func GetPlatformUsageByGroup(start int64, endExclusive int64) (map[string]*PlatformGroupUsage, error) {
	groupExpr := "COALESCE(" + platformGroupColumn() + ", '')"
	hourExpr := "created_at - created_at % 3600"
	var hourRows []platformGroupHourRow
	err := LOG_DB.Model(&Log{}).
		Select(groupExpr+" AS group_name, "+hourExpr+" AS hour_bucket, COUNT(*) AS request_count, "+
			"COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, "+
			"COALESCE(SUM(completion_tokens), 0) AS completion_tokens").
		Where("type = ? AND created_at >= ? AND created_at < ?", LogTypeConsume, start, endExclusive).
		Group(groupExpr + ", hour_bucket").
		Order("group_name ASC, hour_bucket ASC").
		Scan(&hourRows).Error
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
			}
			byGroup[row.GroupName] = usage
		}
		usage.RequestCount += row.RequestCount
		usage.PromptTokens += row.PromptTokens
		usage.CompletionTokens += row.CompletionTokens

		day := time.Unix(row.HourBucket, 0).In(bossDashboardLocation).Format("2006-01-02")
		dailyByGroup[row.GroupName] = appendPlatformDaily(dailyByGroup[row.GroupName], row, day)
	}

	// 先按 (分组, 模型) 聚合，再在 Go 里截取每组的前 10 名：
	// 这样一次查询就能得到所有分组的 TOP10，不随分组数增加查询次数。
	var modelRows []platformGroupModelRow
	err = LOG_DB.Model(&Log{}).
		Select(groupExpr+" AS group_name, model_name, COUNT(*) AS request_count, "+
			"COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, "+
			"COALESCE(SUM(completion_tokens), 0) AS completion_tokens, "+
			"COALESCE(SUM(prompt_tokens), 0) + COALESCE(SUM(completion_tokens), 0) AS total_tokens").
		Where("type = ? AND created_at >= ? AND created_at < ? AND model_name <> ''", LogTypeConsume, start, endExclusive).
		Group(groupExpr + ", model_name").
		Order("group_name ASC, total_tokens DESC, model_name ASC").
		Scan(&modelRows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range modelRows {
		usage := byGroup[row.GroupName]
		if usage == nil {
			usage = &PlatformGroupUsage{
				Group:     row.GroupName,
				Daily:     []PlatformDailyUsage{},
				TopModels: []PlatformModelUsage{},
			}
			byGroup[row.GroupName] = usage
		}
		if len(usage.TopModels) < 10 {
			usage.TopModels = append(usage.TopModels, PlatformModelUsage{
				ModelName:        row.ModelName,
				RequestCount:     row.RequestCount,
				PromptTokens:     row.PromptTokens,
				CompletionTokens: row.CompletionTokens,
				TotalTokens:      row.TotalTokens,
			})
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
		if usage.TopModels == nil {
			usage.TopModels = []PlatformModelUsage{}
		}
	}
	return byGroup, nil
}

func appendPlatformDaily(days map[string]*PlatformDailyUsage, row platformGroupHourRow, date string) map[string]*PlatformDailyUsage {
	if days == nil {
		days = make(map[string]*PlatformDailyUsage)
	}
	daily := days[date]
	if daily == nil {
		daily = &PlatformDailyUsage{Date: date}
		days[date] = daily
	}
	daily.RequestCount += row.RequestCount
	daily.PromptTokens += row.PromptTokens
	daily.CompletionTokens += row.CompletionTokens
	daily.TotalTokens += row.PromptTokens + row.CompletionTokens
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

// GetPlatformTopModelUsage 按模型名汇总 MaaS 消费日志（type=2）的 token，返回
// 前 limit 个模型。excludeChannelIDs 用于剔除计入火山账户数据的渠道，避免与
// 火山账户用量重复；传入与全局看板相同的名单即可。
func GetPlatformTopModelUsage(start int64, endExclusive int64, excludeChannelIDs []int, limit int) ([]PlatformModelUsage, error) {
	if limit <= 0 {
		limit = 10
	}
	excluded := make([]int, 0, len(excludeChannelIDs))
	for _, id := range excludeChannelIDs {
		if id > 0 {
			excluded = append(excluded, id)
		}
	}
	query := LOG_DB.Model(&Log{}).
		Select("model_name, COUNT(*) AS request_count, "+
			"COALESCE(SUM(prompt_tokens), 0) AS prompt_tokens, "+
			"COALESCE(SUM(completion_tokens), 0) AS completion_tokens, "+
			"COALESCE(SUM(prompt_tokens), 0) + COALESCE(SUM(completion_tokens), 0) AS total_tokens").
		Where("type = ? AND created_at >= ? AND created_at < ? AND model_name <> ''", LogTypeConsume, start, endExclusive)
	if len(excluded) > 0 {
		query = query.Where("channel_id NOT IN ?", excluded)
	}
	models := make([]PlatformModelUsage, 0, limit)
	if err := query.Group("model_name").
		Order("total_tokens DESC, model_name ASC").
		Limit(limit).
		Scan(&models).Error; err != nil {
		return nil, err
	}
	return models, nil
}
