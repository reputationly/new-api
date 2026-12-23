package controller

import (
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

// platformOverviewResponse 是管理员查看平台整体数据用的汇总结构。
//
// 顶层 model_count/models/request_count/total_tokens/daily/top_models 都是 group
// 指定分组（默认 default，可传多个分组）的合并口径；groups 给出所有分组的同级用量。
// 多个分组合并时：用量与每日直接相加，models 取并集，top_models 按模型名合并后
// 再取前 10。UserCount 是未删除用户总数（含管理员和子账户），EnterpriseCount 是
// 企业认证审核通过数，这两个计数保持平台全量口径，不随 group 过滤。调用次数/token
// 只统计消费日志（type=2），区间默认最近 30 天。
type platformOverviewResponse struct {
	Range            bossDashboardRange         `json:"range"`
	Group            string                     `json:"group"`
	ModelCount       int                        `json:"model_count"`
	RequestCount     int64                      `json:"request_count"`
	PromptTokens     int64                      `json:"prompt_tokens"`
	CompletionTokens int64                      `json:"completion_tokens"`
	TotalTokens      int64                      `json:"total_tokens"`
	UserCount        int64                      `json:"user_count"`
	EnterpriseCount  int64                      `json:"enterprise_count"`
	Daily            []model.PlatformDailyUsage `json:"daily"`
	TopModels        []model.PlatformModelUsage `json:"top_models"`
	Models           []string                   `json:"models"`
	Groups           []model.PlatformGroupUsage `json:"groups"`
	Global           *platformGlobalUsage       `json:"global"`
	GeneratedAt      int64                      `json:"generated_at"`
}

// platformGlobalUsage 是对外展示用的整体用量：包含全局看板的三类来源，但
// 不返回来源名称或分项，避免对外暴露来源结构。来源拆分只在管理端全局看板查询。
// CompleteThrough 是整体数据可确信完整的最后一天（没有则空），IsPartial 表示
// 所选区间有未完整覆盖的日期；两者同样不带来源信息。
type platformGlobalUsage struct {
	RequestCount     int64                      `json:"request_count"`
	PromptTokens     int64                      `json:"prompt_tokens"`
	CompletionTokens int64                      `json:"completion_tokens"`
	TotalTokens      int64                      `json:"total_tokens"`
	Daily            []model.PlatformDailyUsage `json:"daily"`
	TopModels        []model.PlatformModelUsage `json:"top_models"`
	Other            model.PlatformModelUsage   `json:"other"`
	CompleteThrough  string                     `json:"complete_through"`
	IsPartial        bool                       `json:"is_partial"`
}

// GetPlatformOverview 管理端平台概览。
// GET /api/platform/overview?group=default,vip&start_date=YYYY-MM-DD&end_date=YYYY-MM-DD
// group 默认 default；支持逗号分隔或多个同名参数（?group=default&group=vip）。
// 顶层模型数、模型列表、用量、每日趋势、TOP10 均为所选分组合并后的口径，
// groups 字段另给出所有分组的同级用量供查看其他分组。日期按北京时间，默认最近
// 30 天（含当天），跨度上限 92 天。
func GetPlatformOverview(c *gin.Context) {
	dateRange, start, endExclusive, ok := parseBossDashboardRange(c)
	if !ok {
		return
	}
	selectedGroups := parsePlatformOverviewGroups(c)

	usageByGroup, err := model.GetPlatformUsageByGroup(start, endExclusive)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	modelsByGroup, err := model.GetEnabledModelNamesByGroup()
	if err != nil {
		common.ApiError(c, err)
		return
	}

	// 保证所选分组都有零值汇总，即使它没有日志也没有启用的模型。
	for _, group := range selectedGroups {
		if _, ok := usageByGroup[group]; !ok {
			usageByGroup[group] = newEmptyPlatformGroupUsage(group, start, endExclusive)
		}
	}

	groupNames := make([]string, 0, len(usageByGroup)+len(modelsByGroup))
	seenGroups := make(map[string]struct{}, len(usageByGroup)+len(modelsByGroup))
	for name := range usageByGroup {
		seenGroups[name] = struct{}{}
		groupNames = append(groupNames, name)
	}
	for name := range modelsByGroup {
		if _, ok := seenGroups[name]; ok {
			continue
		}
		groupNames = append(groupNames, name)
	}
	sort.Strings(groupNames)
	groups := make([]model.PlatformGroupUsage, 0, len(groupNames))
	for _, name := range groupNames {
		usage := usageByGroup[name]
		if usage == nil {
			usage = newEmptyPlatformGroupUsage(name, start, endExclusive)
		}
		usage.ModelCount = len(modelsByGroup[name])
		groups = append(groups, *usage)
	}

	// 合并所选分组：用量与每日直接相加，models 取并集，TOP10 按模型名合并。
	dates := model.BossDateKeys(start, endExclusive)
	daily := make([]model.PlatformDailyUsage, 0, len(dates))
	dailyIndex := make(map[string]int, len(dates))
	for _, date := range dates {
		dailyIndex[date] = len(daily)
		daily = append(daily, model.PlatformDailyUsage{Date: date})
	}
	modelSet := make(map[string]struct{})
	topByModel := make(map[string]*model.PlatformModelUsage)
	var requestCount, promptTokens, completionTokens int64
	for _, group := range selectedGroups {
		usage := usageByGroup[group]
		requestCount += usage.RequestCount
		promptTokens += usage.PromptTokens
		completionTokens += usage.CompletionTokens
		for i := range usage.Daily {
			day := usage.Daily[i]
			index, ok := dailyIndex[day.Date]
			if !ok {
				continue
			}
			daily[index].RequestCount += day.RequestCount
			daily[index].PromptTokens += day.PromptTokens
			daily[index].CompletionTokens += day.CompletionTokens
			daily[index].TotalTokens += day.TotalTokens
		}
		for _, item := range usage.AllModels {
			merged := topByModel[item.ModelName]
			if merged == nil {
				merged = &model.PlatformModelUsage{ModelName: item.ModelName}
				topByModel[item.ModelName] = merged
			}
			merged.RequestCount += item.RequestCount
			merged.PromptTokens += item.PromptTokens
			merged.CompletionTokens += item.CompletionTokens
			merged.TotalTokens += item.TotalTokens
		}
		for _, name := range modelsByGroup[group] {
			modelSet[name] = struct{}{}
		}
	}
	models := make([]string, 0, len(modelSet))
	for name := range modelSet {
		models = append(models, name)
	}
	sort.Strings(models)

	topModels := make([]model.PlatformModelUsage, 0, len(topByModel))
	for _, item := range topByModel {
		topModels = append(topModels, *item)
	}
	sort.Slice(topModels, func(i, j int) bool {
		if topModels[i].TotalTokens != topModels[j].TotalTokens {
			return topModels[i].TotalTokens > topModels[j].TotalTokens
		}
		return topModels[i].ModelName < topModels[j].ModelName
	})
	if len(topModels) > 10 {
		topModels = topModels[:10]
	}

	globalUsage, err := getPlatformGlobalUsage(dateRange, start, endExclusive)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	var userCount int64
	if err := model.DB.Model(&model.User{}).Count(&userCount).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	var enterpriseCount int64
	if err := model.DB.Model(&model.UserEnterprise{}).
		Where("status = ?", model.EnterpriseStatusApproved).
		Count(&enterpriseCount).Error; err != nil {
		common.ApiError(c, err)
		return
	}

	common.ApiSuccess(c, platformOverviewResponse{
		Range:            dateRange,
		Group:            strings.Join(selectedGroups, ","),
		ModelCount:       len(models),
		RequestCount:     requestCount,
		PromptTokens:     promptTokens,
		CompletionTokens: completionTokens,
		TotalTokens:      promptTokens + completionTokens,
		UserCount:        userCount,
		EnterpriseCount:  enterpriseCount,
		Daily:            daily,
		TopModels:        topModels,
		Models:           models,
		Groups:           groups,
		Global:           globalUsage,
		GeneratedAt:      common.GetTimestamp(),
	})
}

// getPlatformGlobalUsage 复用全局看板的三来源口径得到对外整体用量：
// MaaS 平台非火山渠道 + 硅基流动 + 火山引擎。只返回合并后的结果。
func getPlatformGlobalUsage(dateRange bossDashboardRange, start int64, endExclusive int64) (*platformGlobalUsage, error) {
	cfg := operation_setting.GetBossDashboardSettingSnapshot()
	maas, err := model.GetPlatformMaaSUsage(start, endExclusive, cfg.VolcanoChannelIDs)
	if err != nil {
		return nil, err
	}
	silicon, err := model.GetBossSiliconUsage(dateRange.StartDate, dateRange.EndDate)
	if err != nil {
		return nil, err
	}

	// 火山用量是 T+1：今天不纳入整体，与全局看板保持一致。
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	now := time.Now().In(loc)
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	volcanoEndDate := dateRange.EndDate
	if volcanoEndDate >= today {
		volcanoEndDate = yesterday
	}
	volcano, err := model.GetBossVolcanoSummary(dateRange.StartDate, volcanoEndDate)
	if err != nil {
		return nil, err
	}

	out := &platformGlobalUsage{
		RequestCount:     maas.RequestCount + silicon.RequestCount + volcano.RequestCount,
		PromptTokens:     maas.PromptTokens + silicon.InputTokens + volcano.InputTokens,
		CompletionTokens: maas.CompletionTokens + silicon.OutputTokens + volcano.OutputTokens,
		TotalTokens:      maas.TotalTokens + silicon.TotalTokens + volcano.TotalTokens,
	}

	// MaaS 的模型分布和总量来自同一份聚合结果；前 10 名之外的模型、空模型名
	// 以及硅基/火山用量全部合并成 other，对外不区分来源。
	out.TopModels = maas.Models
	if len(out.TopModels) > 10 {
		out.TopModels = out.TopModels[:10]
	}
	var topRequestCount, topPromptTokens, topCompletionTokens, topTotalTokens int64
	for _, item := range out.TopModels {
		topRequestCount += item.RequestCount
		topPromptTokens += item.PromptTokens
		topCompletionTokens += item.CompletionTokens
		topTotalTokens += item.TotalTokens
	}
	out.Other = model.PlatformModelUsage{
		ModelName:        "other",
		RequestCount:     out.RequestCount - topRequestCount,
		PromptTokens:     out.PromptTokens - topPromptTokens,
		CompletionTokens: out.CompletionTokens - topCompletionTokens,
		TotalTokens:      out.TotalTokens - topTotalTokens,
	}

	dates := model.BossDateKeys(start, endExclusive)
	dailyIndex := make(map[string]int, len(dates))
	daily := make([]model.PlatformDailyUsage, len(dates))
	for i, date := range dates {
		dailyIndex[date] = i
		daily[i].Date = date
	}
	addDaily := func(date string, requestCount, promptTokens, completionTokens, totalTokens int64) {
		index, ok := dailyIndex[date]
		if !ok {
			return
		}
		daily[index].RequestCount += requestCount
		daily[index].PromptTokens += promptTokens
		daily[index].CompletionTokens += completionTokens
		daily[index].TotalTokens += totalTokens
	}
	for _, row := range maas.Daily {
		addDaily(row.Date, row.RequestCount, row.PromptTokens, row.CompletionTokens, row.TotalTokens)
	}
	for _, row := range silicon.Daily {
		addDaily(row.Date, row.RequestCount, row.InputTokens, row.OutputTokens, row.TotalTokens)
	}
	for _, row := range volcano.Daily {
		addDaily(row.Date, row.RequestCount, row.InputTokens, row.OutputTokens, row.TotalTokens)
	}
	out.Daily = daily
	out.CompleteThrough, out.IsPartial = platformGlobalCompleteness(dateRange, silicon, volcano)
	return out, nil
}

// platformGlobalCompleteness 计算对外整体数据“完整统计到”的日期，并返回是否
// 存在未完整覆盖的日期。只给日期和布尔值，不暴露来源。
func platformGlobalCompleteness(dateRange bossDashboardRange, silicon *model.BossSiliconUsage, volcano *model.BossVolcanoSummary) (string, bool) {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	now := time.Now().In(loc)
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")

	completeThrough := dateRange.EndDate
	partial := false
	if completeThrough >= today {
		completeThrough = yesterday
		partial = true
	}

	enabledVolcano := false
	for _, account := range volcano.Accounts {
		if account.Enabled {
			enabledVolcano = true
			break
		}
	}
	volcanoIncomplete := false
	if enabledVolcano {
		if volcano.CompleteFrom == "" || volcano.CompleteThrough == "" {
			volcanoIncomplete = true
			partial = true
		} else {
			if volcano.CompleteFrom > dateRange.StartDate {
				partial = true
			}
			if volcano.CompleteThrough < completeThrough {
				completeThrough = volcano.CompleteThrough
			}
		}
	}

	if volcanoIncomplete {
		completeThrough = ""
	} else {
		for _, day := range silicon.Daily {
			if day.Synced != nil && *day.Synced {
				continue
			}
			// 出现第一个未同步日期后，之前的日期才算完整。
			partial = true
			if completeThrough != "" {
				if previous := previousDateString(day.Date, loc); previous < completeThrough {
					completeThrough = previous
				}
			}
			break
		}
	}

	if completeThrough != "" && completeThrough < dateRange.StartDate {
		completeThrough = ""
	}
	if completeThrough != dateRange.EndDate {
		partial = true
	}
	return completeThrough, partial
}

func previousDateString(date string, loc *time.Location) string {
	parsed, err := time.ParseInLocation("2006-01-02", date, loc)
	if err != nil {
		return ""
	}
	return parsed.AddDate(0, 0, -1).Format("2006-01-02")
}

// parsePlatformOverviewGroups 解析 group 参数：支持逗号分隔（group=default,vip）
// 和重复参数（group=default&group=vip），去重并去除空白；空值回退 default。
func parsePlatformOverviewGroups(c *gin.Context) []string {
	groups := make([]string, 0)
	seen := make(map[string]struct{})
	for _, raw := range c.QueryArray("group") {
		for _, part := range strings.Split(raw, ",") {
			name := strings.TrimSpace(part)
			if name == "" {
				continue
			}
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			groups = append(groups, name)
		}
	}
	if len(groups) == 0 {
		return []string{"default"}
	}
	return groups
}

// newEmptyPlatformGroupUsage 生成一个指定分组的零值汇总，每日数组按日期补零。
func newEmptyPlatformGroupUsage(group string, start int64, endExclusive int64) *model.PlatformGroupUsage {
	dates := model.BossDateKeys(start, endExclusive)
	daily := make([]model.PlatformDailyUsage, 0, len(dates))
	for _, date := range dates {
		daily = append(daily, model.PlatformDailyUsage{Date: date})
	}
	return &model.PlatformGroupUsage{
		Group:     group,
		Daily:     daily,
		TopModels: []model.PlatformModelUsage{},
	}
}
