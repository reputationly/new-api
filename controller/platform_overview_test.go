package controller

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupPlatformOverviewTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevRedis := common.RedisEnabled
	model.DB = db
	model.LOG_DB = db
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.RedisEnabled = prevRedis
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, db.AutoMigrate(
		&model.User{},
		&model.UserEnterprise{},
		&model.Ability{},
		&model.Log{},
		&model.BossSiliconUsageDaily{},
		&model.BossSiliconSyncDay{},
		&model.BossVolcanoAccount{},
		&model.BossVolcanoUsageDaily{},
		&model.BossVolcanoBillDaily{},
	))
	return db
}

func TestGetPlatformOverviewAggregatesUsage(t *testing.T) {
	db := setupPlatformOverviewTestDB(t)

	location := time.FixedZone("Asia/Shanghai", 8*3600)
	day1 := time.Date(2030, 1, 1, 0, 0, 0, 0, location).Unix()
	day2 := day1 + 86400

	users := []model.User{
		{Username: "platform-overview-a", Password: "password123", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "p1"},
		{Username: "platform-overview-b", Password: "password123", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, AffCode: "p2"},
	}
	for i := range users {
		require.NoError(t, db.Create(&users[i]).Error)
	}
	deletedUser := model.User{Username: "platform-overview-deleted", Password: "password123", AffCode: "p3"}
	require.NoError(t, db.Create(&deletedUser).Error)
	require.NoError(t, db.Delete(&deletedUser).Error)

	enterprises := []model.UserEnterprise{
		{UserId: users[0].Id, CompanyName: "Approved Co", Status: model.EnterpriseStatusApproved},
		{UserId: users[1].Id, CompanyName: "Pending Co", Status: model.EnterpriseStatusPending},
	}
	require.NoError(t, db.Create(&enterprises).Error)
	deletedEnterprise := model.UserEnterprise{UserId: users[1].Id, CompanyName: "Deleted Co", Status: model.EnterpriseStatusApproved}
	require.NoError(t, db.Create(&deletedEnterprise).Error)
	require.NoError(t, db.Delete(&deletedEnterprise).Error)

	abilities := []model.Ability{
		{Group: "default", Model: "model-a", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "model-a", ChannelId: 2, Enabled: true},
		{Group: "default", Model: "model-b", ChannelId: 1, Enabled: true},
		{Group: "default", Model: "model-c", ChannelId: 1, Enabled: false},
		{Group: "vip", Model: "model-vip", ChannelId: 1, Enabled: true},
	}
	require.NoError(t, db.Create(&abilities).Error)

	logs := []model.Log{
		{CreatedAt: day1 + 60, Type: model.LogTypeConsume, Group: "default", ModelName: "model-a", PromptTokens: 100, CompletionTokens: 20},
		{CreatedAt: day1 + 120, Type: model.LogTypeConsume, Group: "default", ModelName: "model-a", PromptTokens: 50, CompletionTokens: 10},
		{CreatedAt: day2 + 60, Type: model.LogTypeConsume, Group: "default", ModelName: "model-b", PromptTokens: 200, CompletionTokens: 30},
		{CreatedAt: day2 + 120, Type: model.LogTypeConsume, Group: "vip", ModelName: "model-vip", PromptTokens: 300, CompletionTokens: 50},
		// 错误日志不算消费；区间外的消费不算。
		{CreatedAt: day1 + 30, Type: model.LogTypeError, Group: "default", ModelName: "model-b", PromptTokens: 999, CompletionTokens: 999},
		{CreatedAt: day1 - 1, Type: model.LogTypeConsume, Group: "default", ModelName: "model-b", PromptTokens: 777, CompletionTokens: 777},
	}
	require.NoError(t, db.Create(&logs).Error)

	rec := callBossDashboardHandler(t, http.MethodGet, GetPlatformOverview,
		"/api/platform/overview?start_date=2030-01-01&end_date=2030-01-02", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Success bool                     `json:"success"`
		Data    platformOverviewResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp), rec.Body.String())
	require.True(t, resp.Success, rec.Body.String())

	data := resp.Data
	require.Equal(t, "2030-01-01", data.Range.StartDate)
	require.Equal(t, "2030-01-02", data.Range.EndDate)
	require.Equal(t, 2, data.Range.Days)

	require.Equal(t, "default", data.Group)
	require.Equal(t, 2, data.ModelCount)
	require.Equal(t, []string{"model-a", "model-b"}, data.Models)
	require.Equal(t, int64(3), data.RequestCount)
	require.Equal(t, int64(350), data.PromptTokens)
	require.Equal(t, int64(60), data.CompletionTokens)
	require.Equal(t, int64(410), data.TotalTokens)
	require.Equal(t, int64(2), data.UserCount)
	require.Equal(t, int64(1), data.EnterpriseCount)
	require.Positive(t, data.GeneratedAt)
	// global 不按 group 过滤，是三个来源的整体口径；本夹具没有硅基/火山数据。
	require.NotNil(t, data.Global)
	require.Equal(t, int64(4), data.Global.RequestCount)
	require.Equal(t, int64(760), data.Global.TotalTokens)

	require.Len(t, data.Daily, 2)
	require.Equal(t, model.PlatformDailyUsage{
		Date: "2030-01-01", RequestCount: 2, PromptTokens: 150, CompletionTokens: 30, TotalTokens: 180,
	}, data.Daily[0])
	require.Equal(t, model.PlatformDailyUsage{
		Date: "2030-01-02", RequestCount: 1, PromptTokens: 200, CompletionTokens: 30, TotalTokens: 230,
	}, data.Daily[1])

	require.Len(t, data.TopModels, 2)
	require.Equal(t, model.PlatformModelUsage{
		ModelName: "model-b", RequestCount: 1, PromptTokens: 200, CompletionTokens: 30, TotalTokens: 230,
	}, data.TopModels[0])
	require.Equal(t, model.PlatformModelUsage{
		ModelName: "model-a", RequestCount: 2, PromptTokens: 150, CompletionTokens: 30, TotalTokens: 180,
	}, data.TopModels[1])

	// 其他分组的用量也随 groups 返回，每组带模型数、每日趋势和 TOP10。
	require.Len(t, data.Groups, 2)
	require.Equal(t, "default", data.Groups[0].Group)
	require.Equal(t, 2, data.Groups[0].ModelCount)
	require.Equal(t, data.RequestCount, data.Groups[0].RequestCount)
	require.Equal(t, data.Daily, data.Groups[0].Daily)
	require.Equal(t, "vip", data.Groups[1].Group)
	require.Equal(t, 1, data.Groups[1].ModelCount)
	require.Equal(t, int64(1), data.Groups[1].RequestCount)
	require.Equal(t, int64(300), data.Groups[1].PromptTokens)
	require.Equal(t, int64(50), data.Groups[1].CompletionTokens)
	require.Equal(t, int64(350), data.Groups[1].TotalTokens)
	require.Len(t, data.Groups[1].Daily, 2)
	require.Equal(t, model.PlatformDailyUsage{Date: "2030-01-01"}, data.Groups[1].Daily[0])
	require.Equal(t, model.PlatformDailyUsage{
		Date: "2030-01-02", RequestCount: 1, PromptTokens: 300, CompletionTokens: 50, TotalTokens: 350,
	}, data.Groups[1].Daily[1])
	require.Len(t, data.Groups[1].TopModels, 1)
	require.Equal(t, "model-vip", data.Groups[1].TopModels[0].ModelName)
	require.Equal(t, int64(350), data.Groups[1].TopModels[0].TotalTokens)

	// 指定 group=vip 时，顶层指标切换到 vip 分组。
	rec = callBossDashboardHandler(t, http.MethodGet, GetPlatformOverview,
		"/api/platform/overview?group=vip&start_date=2030-01-01&end_date=2030-01-02", "")
	var vipResp struct {
		Success bool                     `json:"success"`
		Data    platformOverviewResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &vipResp), rec.Body.String())
	require.True(t, vipResp.Success, rec.Body.String())
	require.Equal(t, "vip", vipResp.Data.Group)
	require.Equal(t, 1, vipResp.Data.ModelCount)
	require.Equal(t, []string{"model-vip"}, vipResp.Data.Models)
	require.Equal(t, int64(1), vipResp.Data.RequestCount)
	require.Equal(t, int64(350), vipResp.Data.TotalTokens)
	require.Equal(t, int64(2), vipResp.Data.UserCount)
	require.Equal(t, int64(1), vipResp.Data.EnterpriseCount)

	// 多个分组用逗号分隔时，顶层指标为所选分组的合并口径。
	rec = callBossDashboardHandler(t, http.MethodGet, GetPlatformOverview,
		"/api/platform/overview?group=default,vip&start_date=2030-01-01&end_date=2030-01-02", "")
	var multiResp struct {
		Success bool                     `json:"success"`
		Data    platformOverviewResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &multiResp), rec.Body.String())
	require.True(t, multiResp.Success, rec.Body.String())
	require.Equal(t, "default,vip", multiResp.Data.Group)
	require.Equal(t, 3, multiResp.Data.ModelCount)
	require.Equal(t, []string{"model-a", "model-b", "model-vip"}, multiResp.Data.Models)
	require.Equal(t, int64(4), multiResp.Data.RequestCount)
	require.Equal(t, int64(650), multiResp.Data.PromptTokens)
	require.Equal(t, int64(110), multiResp.Data.CompletionTokens)
	require.Equal(t, int64(760), multiResp.Data.TotalTokens)
	require.Len(t, multiResp.Data.Daily, 2)
	require.Equal(t, model.PlatformDailyUsage{
		Date: "2030-01-01", RequestCount: 2, PromptTokens: 150, CompletionTokens: 30, TotalTokens: 180,
	}, multiResp.Data.Daily[0])
	require.Equal(t, model.PlatformDailyUsage{
		Date: "2030-01-02", RequestCount: 2, PromptTokens: 500, CompletionTokens: 80, TotalTokens: 580,
	}, multiResp.Data.Daily[1])
	require.Len(t, multiResp.Data.TopModels, 3)
	require.Equal(t, "model-vip", multiResp.Data.TopModels[0].ModelName)
	require.Equal(t, "model-b", multiResp.Data.TopModels[1].ModelName)
	require.Equal(t, "model-a", multiResp.Data.TopModels[2].ModelName)
	require.Equal(t, int64(350), multiResp.Data.TopModels[0].TotalTokens)
	require.Equal(t, int64(230), multiResp.Data.TopModels[1].TotalTokens)
	require.Equal(t, int64(180), multiResp.Data.TopModels[2].TotalTokens)
	// groups 仍返回所有分组的独立明细。
	require.Len(t, multiResp.Data.Groups, 2)

	// 同一个 group 参数重复传也支持，顺序按首次出现、自动去重。
	rec = callBossDashboardHandler(t, http.MethodGet, GetPlatformOverview,
		"/api/platform/overview?group=default&group=vip&group=default&start_date=2030-01-01&end_date=2030-01-02", "")
	var repeatedResp struct {
		Success bool                     `json:"success"`
		Data    platformOverviewResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &repeatedResp), rec.Body.String())
	require.True(t, repeatedResp.Success, rec.Body.String())
	require.Equal(t, "default,vip", repeatedResp.Data.Group)
	require.Equal(t, int64(4), repeatedResp.Data.RequestCount)
}

func TestGetPlatformOverviewZeroFillsEmptyDays(t *testing.T) {
	setupPlatformOverviewTestDB(t)

	rec := callBossDashboardHandler(t, http.MethodGet, GetPlatformOverview,
		"/api/platform/overview?start_date=2030-02-01&end_date=2030-02-03", "")

	var resp struct {
		Success bool                     `json:"success"`
		Data    platformOverviewResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp), rec.Body.String())
	require.True(t, resp.Success, rec.Body.String())
	require.Len(t, resp.Data.Daily, 3)
	for i, day := range []string{"2030-02-01", "2030-02-02", "2030-02-03"} {
		require.Equal(t, day, resp.Data.Daily[i].Date)
		require.Zero(t, resp.Data.Daily[i].RequestCount)
		require.Zero(t, resp.Data.Daily[i].TotalTokens)
	}
	require.NotNil(t, resp.Data.TopModels)
	require.NotNil(t, resp.Data.Models)
}

func TestGetPlatformOverviewRejectsTooLongRange(t *testing.T) {
	setupPlatformOverviewTestDB(t)

	rec := callBossDashboardHandler(t, http.MethodGet, GetPlatformOverview,
		"/api/platform/overview?start_date=2030-01-01&end_date=2030-06-01", "")
	var resp struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp), rec.Body.String())
	require.False(t, resp.Success)
	require.Contains(t, resp.Message, "查询跨度不得超过 92 天")
}

func TestGetPlatformOverviewDefaultsToLast30Days(t *testing.T) {
	setupPlatformOverviewTestDB(t)

	rec := callBossDashboardHandler(t, http.MethodGet, GetPlatformOverview, "/api/platform/overview", "")
	var resp struct {
		Success bool                     `json:"success"`
		Data    platformOverviewResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp), rec.Body.String())
	require.True(t, resp.Success, rec.Body.String())
	require.Equal(t, 30, resp.Data.Range.Days)
	require.Len(t, resp.Data.Daily, 30)
	require.Equal(t, resp.Data.Range.EndDate, resp.Data.Daily[29].Date)
}

func TestGetPlatformOverviewGlobalCombinesSourcesWithoutBreakdown(t *testing.T) {
	db := setupPlatformOverviewTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	start := time.Date(2024, 5, 1, 0, 0, 0, 0, loc)
	day2 := start.AddDate(0, 0, 1)

	require.NoError(t, db.Create([]*model.Log{
		{CreatedAt: start.Unix() + 1, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "model-a", PromptTokens: 100, CompletionTokens: 50, Quota: 10},
		{CreatedAt: start.Unix() + 2, Type: model.LogTypeConsume, ChannelId: 2, ModelName: "model-b", PromptTokens: 20, CompletionTokens: 5, Quota: 2},
		{CreatedAt: day2.Unix() + 1, Type: model.LogTypeConsume, ChannelId: 1, ModelName: "model-a", PromptTokens: 10, CompletionTokens: 5, Quota: 1},
	}).Error)
	require.NoError(t, model.ReplaceBossSiliconUsageDays([]model.BossSiliconUsageDayInput{{
		Date: "2024-05-01",
		Rows: []model.BossSiliconUsageDaily{{
			ChannelId: 3, ChannelModelId: 3, ChannelModelLabel: "Silicon Model",
			RequestCount: 3, SuccessCount: 3, InputTokens: 30, OutputTokens: 5, TotalTokens: 35,
		}},
	}}))

	volcanoAccount := &model.BossVolcanoAccount{Name: "火山测试账户", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	require.NoError(t, db.Create(volcanoAccount).Error)
	require.NoError(t, model.ReplaceBossVolcanoUsage(volcanoAccount.Id, "2024-05-01", "2024-05-02", []model.BossVolcanoUsageDaily{{
		StatDate: "2024-05-01", InputTokens: 40, OutputTokens: 20, TotalTokens: 60, RequestCount: 2,
	}}))
	require.NoError(t, model.ReplaceBossVolcanoBill(volcanoAccount.Id, "2024-05-01", "2024-05-02", []model.BossVolcanoBillDaily{{
		StatDate: "2024-05-01", AmountMicros: 5_000_000,
	}}))
	setBossVolcanoTestSyncedAt(t, volcanoAccount.Id, "2024-05-03")

	setting := operation_setting.GetBossDashboardSetting()
	old := append([]int(nil), setting.VolcanoChannelIDs...)
	setting.VolcanoChannelIDs = []int{2}
	t.Cleanup(func() { setting.VolcanoChannelIDs = old })

	rec := callBossDashboardHandler(t, http.MethodGet, GetPlatformOverview,
		"/api/platform/overview?start_date=2024-05-01&end_date=2024-05-02", "")
	var resp struct {
		Success bool                     `json:"success"`
		Data    platformOverviewResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp), rec.Body.String())
	require.True(t, resp.Success, rec.Body.String())

	// new-api 非火山 165 + 硅基 35 + 火山 60 = 260；调用数 2 + 3 + 2 = 7。
	require.NotNil(t, resp.Data.Global)
	require.Equal(t, int64(7), resp.Data.Global.RequestCount)
	require.Equal(t, int64(180), resp.Data.Global.PromptTokens)
	require.Equal(t, int64(80), resp.Data.Global.CompletionTokens)
	require.Equal(t, int64(260), resp.Data.Global.TotalTokens)
	require.Len(t, resp.Data.Global.Daily, 2)
	require.Equal(t, model.PlatformDailyUsage{
		Date: "2024-05-01", RequestCount: 6, PromptTokens: 170, CompletionTokens: 75, TotalTokens: 245,
	}, resp.Data.Global.Daily[0])
	require.Equal(t, model.PlatformDailyUsage{
		Date: "2024-05-02", RequestCount: 1, PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15,
	}, resp.Data.Global.Daily[1])

	// 模型级统计只取 MaaS 日志（已按火山渠道名单剔除），其余全部并入 other。
	require.Len(t, resp.Data.Global.TopModels, 1)
	require.Equal(t, model.PlatformModelUsage{
		ModelName: "model-a", RequestCount: 2, PromptTokens: 110, CompletionTokens: 55, TotalTokens: 165,
	}, resp.Data.Global.TopModels[0])
	require.Equal(t, model.PlatformModelUsage{
		ModelName: "other", RequestCount: 5, PromptTokens: 70, CompletionTokens: 25, TotalTokens: 95,
	}, resp.Data.Global.Other)
	// 硅基 05-02 未同步，整体数据只完整到 05-01。
	require.True(t, resp.Data.Global.IsPartial)
	require.Equal(t, "2024-05-01", resp.Data.Global.CompleteThrough)

	// 对外整体不返回来源字段/来源名称。
	body := rec.Body.String()
	require.NotContains(t, body, `"sources"`)
	require.NotContains(t, body, `"silicon"`)
	require.NotContains(t, body, `"volcano"`)
	require.NotContains(t, body, `"new_api"`)
}

func TestGetPlatformOverviewMultiGroupTopModelsUsesCompleteLists(t *testing.T) {
	db := setupPlatformOverviewTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	start := time.Date(2024, 7, 1, 0, 0, 0, 0, loc)

	logs := make([]model.Log, 0, 24)
	addLog := func(group, modelName string, tokens int) {
		logs = append(logs, model.Log{
			CreatedAt: start.Unix() + 1, Type: model.LogTypeConsume,
			Group: group, ModelName: modelName, PromptTokens: tokens,
		})
	}
	// 每个分组自己有 10 个 100 token 的模型，shared 在每个分组都排不进前 10：
	// default 里 half=500、10 个 d-fill=100；vip 里 10 个 v-fill=100、half=80。
	// 合并完整数据后 half=580、shared=180 应排前两名；旧的“先各组截 10 再合并”
	// 会把 shared 丢掉，并把 half 算成 500。
	addLog("default", "half", 500)
	addLog("default", "shared", 90)
	addLog("vip", "shared", 90)
	addLog("vip", "half", 80)
	for i := 1; i <= 10; i++ {
		addLog("default", fmt.Sprintf("d-fill-%02d", i), 100)
		addLog("vip", fmt.Sprintf("v-fill-%02d", i), 100)
	}
	require.NoError(t, db.Create(&logs).Error)

	rec := callBossDashboardHandler(t, http.MethodGet, GetPlatformOverview,
		"/api/platform/overview?group=default,vip&start_date=2024-07-01&end_date=2024-07-01", "")
	var resp struct {
		Success bool                     `json:"success"`
		Data    platformOverviewResponse `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp), rec.Body.String())
	require.True(t, resp.Success, rec.Body.String())
	require.Len(t, resp.Data.TopModels, 10)
	require.Equal(t, "half", resp.Data.TopModels[0].ModelName)
	require.Equal(t, int64(580), resp.Data.TopModels[0].TotalTokens)
	require.Equal(t, "shared", resp.Data.TopModels[1].ModelName)
	require.Equal(t, int64(180), resp.Data.TopModels[1].TotalTokens)
}

func TestPlatformGlobalCompleteness(t *testing.T) {
	synced := true
	dateRange := bossDashboardRange{StartDate: "2024-05-01", EndDate: "2024-05-02", Days: 2}
	silicon := &model.BossSiliconUsage{Daily: []model.BossUsageDaily{
		{Date: "2024-05-01", Synced: &synced},
		{Date: "2024-05-02", Synced: &synced},
	}}
	volcano := &model.BossVolcanoSummary{
		Accounts:        []model.BossVolcanoAccountSummary{{Enabled: true}},
		CompleteFrom:    "2024-05-01",
		CompleteThrough: "2024-05-02",
	}
	completeThrough, partial := platformGlobalCompleteness(dateRange, silicon, volcano)
	require.Equal(t, "2024-05-02", completeThrough)
	require.False(t, partial)

	unsynced := false
	silicon.Daily[1].Synced = &unsynced
	completeThrough, partial = platformGlobalCompleteness(dateRange, silicon, volcano)
	require.Equal(t, "2024-05-01", completeThrough)
	require.True(t, partial)
}
