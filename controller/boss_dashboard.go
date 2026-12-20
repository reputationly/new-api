package controller

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

type bossDashboardRange struct {
	StartDate string `json:"start_date"`
	EndDate   string `json:"end_date"`
	Days      int    `json:"days"`
}

func parseBossDashboardRange(c *gin.Context) (bossDashboardRange, int64, int64, bool) {
	now := time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600))
	endDate := strings.TrimSpace(c.Query("end_date"))
	startDate := strings.TrimSpace(c.Query("start_date"))
	if endDate == "" {
		endDate = now.Format("2006-01-02")
	}
	if startDate == "" {
		endDay, err := time.ParseInLocation("2006-01-02", endDate, now.Location())
		if err != nil {
			common.ApiErrorMsg(c, "结束日期格式应为 YYYY-MM-DD")
			return bossDashboardRange{}, 0, 0, false
		}
		startDate = endDay.AddDate(0, 0, -(30 - 1)).Format("2006-01-02")
	}
	start, endExclusive, err := model.BossDateRangeUnix(startDate, endDate)
	if err != nil {
		common.ApiErrorMsg(c, err.Error())
		return bossDashboardRange{}, 0, 0, false
	}
	days := int((endExclusive - start) / 86400)
	return bossDashboardRange{StartDate: startDate, EndDate: endDate, Days: days}, start, endExclusive, true
}

func GetBossDashboardOverview(c *gin.Context) {
	r, start, endExclusive, ok := parseBossDashboardRange(c)
	if !ok {
		return
	}

	cfg := operation_setting.GetBossDashboardSettingSnapshot()
	volcanoChannelIDs := cfg.VolcanoChannelIDs

	newAPI, err := model.GetBossNewAPIUsage(start, endExclusive, volcanoChannelIDs)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	silicon, err := model.GetBossSiliconUsage(r.StartDate, r.EndDate)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 火山引擎的用量/账单按 T+1 口径出数：即使同步器当天拿到了数据，
	// 看板也不把“今天”纳入火山汇总，避免把尚未出账的数字当成已结算结果。
	// GetBossVolcanoSummary 还会按账户最后一次用量/账单都成功的同步时间
	// 过滤掉未确认完整的日期；故这里返回的数据截止日可能早于昨天。
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	now := time.Now().In(loc)
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	volcanoQueryEndDate := r.EndDate
	if volcanoQueryEndDate >= today {
		volcanoQueryEndDate = yesterday
	}
	volcano, err := model.GetBossVolcanoSummary(r.StartDate, volcanoQueryEndDate)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	volcanoDataEndDate := ""
	volcanoDataStartDate := ""
	if volcano.CompleteThrough != "" && volcano.CompleteFrom != "" {
		volcanoDataEndDate = volcano.CompleteThrough
		if volcanoDataEndDate > yesterday {
			volcanoDataEndDate = yesterday
		}
		volcanoDataStartDate = volcano.CompleteFrom
	}

	common.ApiSuccess(c, gin.H{
		"range":                   r,
		"new_api":                 newAPI,
		"silicon":                 silicon,
		"volcano":                 volcano,
		"today":                   today,
		"volcano_data_start_date": volcanoDataStartDate,
		"volcano_data_end_date":   volcanoDataEndDate,
		"totals": gin.H{
			"total_tokens":  newAPI.NonVolcano.TotalTokens + silicon.TotalTokens + volcano.TotalTokens,
			"request_count": newAPI.NonVolcano.RequestCount + silicon.RequestCount + volcano.RequestCount,
			"amount_micros": volcano.AmountMicros,
		},
		"generated_at": common.GetTimestamp(),
	})
}

func GetBossDashboardConfig(c *gin.Context) {
	cfg := operation_setting.GetBossDashboardSettingSnapshot()
	channels, err := model.GetBossChannelOptions()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"volcano_channel_ids": cfg.VolcanoChannelIDs,
		"channels":            channels,
	})
}

type bossDashboardConfigRequest struct {
	VolcanoChannelIDs []int `json:"volcano_channel_ids"`
}

func normalizeBossDashboardChannelIDs(ids []int) []int {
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

func UpdateBossDashboardConfig(c *gin.Context) {
	var req bossDashboardConfigRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "请求体不是合法的 JSON")
		return
	}
	if len(req.VolcanoChannelIDs) > 500 {
		common.ApiErrorMsg(c, "火山渠道数量不能超过 500 个")
		return
	}
	ids := normalizeBossDashboardChannelIDs(req.VolcanoChannelIDs)
	data, err := common.Marshal(ids)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.UpdateOption("boss_dashboard_setting.volcano_channel_ids", string(data)); err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordLog(c.GetInt("id"), model.LogTypeManage,
		fmt.Sprintf("更新 boss 看板火山渠道名单（%d 个渠道）", len(ids)))
	common.ApiSuccess(c, gin.H{"volcano_channel_ids": ids})
}

type bossSiliconIngestRow struct {
	ChannelId             *int   `json:"channel_id"`
	ChannelName           string `json:"channel_name"`
	ChannelModelId        *int   `json:"channel_model_id"`
	ChannelModelName      string `json:"channel_model_name"`
	ChannelModelLabel     string `json:"channel_model_label"`
	RequestCount          *int64 `json:"request_count"`
	SuccessCount          *int64 `json:"success_count"`
	FailureCount          *int64 `json:"failure_count"`
	InputTokens           *int64 `json:"input_tokens"`
	CachedInputTokens     *int64 `json:"cached_input_tokens"`
	UncachedInputTokens   *int64 `json:"uncached_input_tokens"`
	OutputTokens          *int64 `json:"output_tokens"`
	OutputReasoningTokens *int64 `json:"output_reasoning_tokens"`
	TotalTokens           *int64 `json:"total_tokens"`
}

type bossSiliconIngestDay struct {
	Date string                  `json:"date"`
	Rows *[]bossSiliconIngestRow `json:"rows"`
}

type bossSiliconIngestRequest struct {
	Days []bossSiliconIngestDay `json:"days"`
}

func bossSiliconRowIsValid(row bossSiliconIngestRow) bool {
	if row.ChannelId == nil || row.ChannelModelId == nil ||
		row.RequestCount == nil || row.SuccessCount == nil || row.FailureCount == nil ||
		row.InputTokens == nil || row.CachedInputTokens == nil || row.UncachedInputTokens == nil ||
		row.OutputTokens == nil || row.OutputReasoningTokens == nil || row.TotalTokens == nil {
		return false
	}
	if *row.ChannelId < 0 || *row.ChannelModelId < 0 {
		return false
	}
	values := []*int64{
		row.RequestCount, row.SuccessCount, row.FailureCount,
		row.InputTokens, row.CachedInputTokens, row.UncachedInputTokens,
		row.OutputTokens, row.OutputReasoningTokens, row.TotalTokens,
	}
	for _, v := range values {
		if *v < 0 {
			return false
		}
	}
	return true
}

// IngestBossSiliconUsage 接收硅基同步器写来的每日快照。鉴权走
// BOSS_DASHBOARD_SYNC_TOKEN（见 middleware.BossDashboardSyncAuth），不是管理员会话。
func IngestBossSiliconUsage(c *gin.Context) {
	var req bossSiliconIngestRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "请求体不是合法的 JSON")
		return
	}
	if len(req.Days) == 0 {
		common.ApiErrorMsg(c, "days 不能为空")
		return
	}
	if len(req.Days) > 400 {
		common.ApiErrorMsg(c, "单次最多写入 400 天的数据")
		return
	}

	seenDays := make(map[string]struct{}, len(req.Days))
	inputs := make([]model.BossSiliconUsageDayInput, 0, len(req.Days))
	totalRows := 0
	for i := range req.Days {
		day := &req.Days[i]
		day.Date = strings.TrimSpace(day.Date)
		if _, err := time.ParseInLocation("2006-01-02", day.Date, time.FixedZone("Asia/Shanghai", 8*3600)); err != nil {
			common.ApiErrorMsg(c, fmt.Sprintf("第 %d 天的日期格式应为 YYYY-MM-DD", i+1))
			return
		}
		if _, ok := seenDays[day.Date]; ok {
			common.ApiErrorMsg(c, "同一次请求中出现了重复日期："+day.Date)
			return
		}
		seenDays[day.Date] = struct{}{}
		if day.Rows == nil {
			common.ApiErrorMsg(c, fmt.Sprintf("%s 缺少 rows 数组（空消耗请显式传 []）", day.Date))
			return
		}
		dayRows := *day.Rows
		if len(dayRows) > 5000 {
			common.ApiErrorMsg(c, "单日渠道模型行数不能超过 5000")
			return
		}
		rows := make([]model.BossSiliconUsageDaily, 0, len(dayRows))
		for j := range dayRows {
			row := dayRows[j]
			if !bossSiliconRowIsValid(row) {
				common.ApiErrorMsg(c, fmt.Sprintf("%s 第 %d 行包含非法数值", day.Date, j+1))
				return
			}
			rows = append(rows, model.BossSiliconUsageDaily{
				ChannelId:             *row.ChannelId,
				ChannelName:           row.ChannelName,
				ChannelModelId:        *row.ChannelModelId,
				ChannelModelName:      row.ChannelModelName,
				ChannelModelLabel:     row.ChannelModelLabel,
				RequestCount:          *row.RequestCount,
				SuccessCount:          *row.SuccessCount,
				FailureCount:          *row.FailureCount,
				InputTokens:           *row.InputTokens,
				CachedInputTokens:     *row.CachedInputTokens,
				UncachedInputTokens:   *row.UncachedInputTokens,
				OutputTokens:          *row.OutputTokens,
				OutputReasoningTokens: *row.OutputReasoningTokens,
				TotalTokens:           *row.TotalTokens,
			})
		}
		totalRows += len(rows)
		inputs = append(inputs, model.BossSiliconUsageDayInput{Date: day.Date, Rows: rows})
	}

	if err := model.ReplaceBossSiliconUsageDays(inputs); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{"days": len(inputs), "rows": totalRows})
}
