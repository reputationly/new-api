package controller

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	bossdashboard "github.com/QuantumNous/new-api/service/bossdashboard"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupBossDashboardTestDB(t *testing.T) *gorm.DB {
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
		&model.Log{},
		&model.Option{},
		&model.Channel{},
		&model.BossSiliconUsageDaily{},
		&model.BossSiliconSyncDay{},
		&model.BossVolcanoAccount{},
		&model.BossVolcanoUsageDaily{},
		&model.BossVolcanoBillDaily{},
	))
	return db
}

func callBossDashboardHandler(t *testing.T, method string, handler func(*gin.Context), path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	return callBossDashboardHandlerWithParams(t, method, handler, path, body, nil)
}

func callBossDashboardHandlerWithParams(t *testing.T, method string, handler func(*gin.Context), path string, body string, params gin.Params) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ctx.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Params = params
	handler(ctx)
	return rec
}

func TestIngestBossSiliconUsageStoresAndReplaces(t *testing.T) {
	db := setupBossDashboardTestDB(t)

	payload := `{"days":[{"date":"2098-03-01","rows":[
		{"channel_id":11,"channel_name":"ch-a","channel_model_id":1,"channel_model_name":"model-a","channel_model_label":"Model A","request_count":10,"success_count":9,"failure_count":1,"input_tokens":100,"cached_input_tokens":30,"uncached_input_tokens":70,"output_tokens":20,"output_reasoning_tokens":0,"total_tokens":120},
		{"channel_id":12,"channel_name":"ch-b","channel_model_id":2,"channel_model_name":"model-b","channel_model_label":"Model B","request_count":5,"success_count":5,"failure_count":0,"input_tokens":50,"cached_input_tokens":0,"uncached_input_tokens":50,"output_tokens":10,"output_reasoning_tokens":0,"total_tokens":60}
	]}]}`
	rec := callBossDashboardHandler(t, http.MethodPost, IngestBossSiliconUsage, "/", payload)
	require.Equal(t, http.StatusOK, rec.Code)
	var resp map[string]any
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp))
	require.Equal(t, true, resp["success"])

	var rows []model.BossSiliconUsageDaily
	require.NoError(t, db.Where("stat_date = ?", "2098-03-01").Order("channel_id").Find(&rows).Error)
	require.Len(t, rows, 2)
	require.Equal(t, int64(120), rows[0].TotalTokens)
	require.Equal(t, int64(30), rows[0].CachedInputTokens)
	require.NotZero(t, rows[0].SyncedAt)

	// 缺少 rows 或显式 null 不能被当成“零消耗”，必须拒绝并保留旧快照。
	for _, invalid := range []string{
		`{"days":[{"date":"2098-03-01"}]}`,
		`{"days":[{"date":"2098-03-01","rows":null}]}`,
	} {
		rec = callBossDashboardHandler(t, http.MethodPost, IngestBossSiliconUsage, "/", invalid)
		require.Equal(t, false, mustJSONSuccess(t, rec.Body.String()))
		require.NoError(t, db.Where("stat_date = ?", "2098-03-01").Find(&rows).Error)
		require.Len(t, rows, 2)
	}

	// 再传更少的一行：应整日替换，旧行不能保留。
	replacement := `{"days":[{"date":"2098-03-01","rows":[
		{"channel_id":11,"channel_name":"ch-a","channel_model_id":1,"channel_model_name":"model-a","channel_model_label":"Model A","request_count":1,"success_count":1,"failure_count":0,"input_tokens":5,"cached_input_tokens":0,"uncached_input_tokens":5,"output_tokens":2,"output_reasoning_tokens":0,"total_tokens":7}
	]}]}`
	rec = callBossDashboardHandler(t, http.MethodPost, IngestBossSiliconUsage, "/", replacement)
	require.Equal(t, true, mustJSONSuccess(t, rec.Body.String()))
	require.NoError(t, db.Where("stat_date = ?", "2098-03-01").Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, int64(7), rows[0].TotalTokens)
}

func mustJSONSuccess(t *testing.T, body string) any {
	t.Helper()
	var resp map[string]any
	require.NoError(t, common.UnmarshalJsonStr(body, &resp))
	return resp["success"]
}

func TestIngestBossSiliconUsageRejectsInvalidPayload(t *testing.T) {
	setupBossDashboardTestDB(t)

	cases := []string{
		`{}`,
		`{"days":[{"date":"not-a-date","rows":[]}]}`,
		`{"days":[{"date":"2098-04-01","rows":[{"channel_id":1,"total_tokens":-1}]}]}`,
		`{"days":[{"date":"2098-04-01","rows":[{"channel_id":1,"channel_model_id":1,"request_count":1,"success_count":1,"failure_count":0,"input_tokens":5,"cached_input_tokens":0,"uncached_input_tokens":5,"output_tokens":2,"output_reasoning_tokens":0,"total_tokens":"bad"}]}]}`,
		`{"days":[{"date":"2098-04-01","rows":[{"channel_id":1,"channel_model_id":1,"request_count":1,"success_count":1,"failure_count":0,"input_tokens":5,"cached_input_tokens":0,"uncached_input_tokens":5,"output_tokens":2,"total_tokens":7}]}]}`,
		`{"days":[{"date":"2098-04-01","rows":[]},{"date":"2098-04-01","rows":[]}]}`,
	}
	for _, c := range cases {
		rec := callBossDashboardHandler(t, http.MethodPost, IngestBossSiliconUsage, "/", c)
		require.Contains(t, rec.Body.String(), `"success":false`, "payload: %s", c)
	}
}

func TestGetBossDashboardOverviewCombinesSources(t *testing.T) {
	db := setupBossDashboardTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	start := time.Date(2024, 5, 1, 0, 0, 0, 0, loc)
	day1 := start.AddDate(0, 0, 1)

	require.NoError(t, db.Create([]*model.Log{
		{UserId: 990002, CreatedAt: start.Unix() + 1, Type: model.LogTypeConsume, ChannelId: 1, PromptTokens: 100, CompletionTokens: 50, Quota: 10},
		{UserId: 990002, CreatedAt: start.Unix() + 2, Type: model.LogTypeConsume, ChannelId: 2, PromptTokens: 20, CompletionTokens: 5, Quota: 2},
		{UserId: 990002, CreatedAt: day1.Unix() + 1, Type: model.LogTypeConsume, ChannelId: 1, PromptTokens: 10, CompletionTokens: 5, Quota: 1},
	}).Error)
	require.NoError(t, model.ReplaceBossSiliconUsageDays([]model.BossSiliconUsageDayInput{{
		Date: "2024-05-01",
		Rows: []model.BossSiliconUsageDaily{{ChannelId: 3, ChannelModelId: 3, ChannelModelLabel: "Silicon Model", RequestCount: 3, InputTokens: 30, OutputTokens: 5, TotalTokens: 35}},
	}}))
	volcanoAccount := &model.BossVolcanoAccount{Name: "火山测试账户", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	require.NoError(t, db.Create(volcanoAccount).Error)
	require.NoError(t, model.ReplaceBossVolcanoUsage(volcanoAccount.Id, "2024-05-01", "2024-05-02", []model.BossVolcanoUsageDaily{
		{StatDate: "2024-05-01", InputTokens: 40, OutputTokens: 20, TotalTokens: 60, RequestCount: 2},
	}))
	require.NoError(t, model.ReplaceBossVolcanoBill(volcanoAccount.Id, "2024-05-01", "2024-05-02", []model.BossVolcanoBillDaily{
		{StatDate: "2024-05-01", AmountMicros: 5_000_000},
	}))
	setBossVolcanoTestSyncedAt(t, volcanoAccount.Id, "2024-05-03")

	setting := operation_setting.GetBossDashboardSetting()
	old := append([]int(nil), setting.VolcanoChannelIDs...)
	setting.VolcanoChannelIDs = []int{2}
	t.Cleanup(func() { setting.VolcanoChannelIDs = old })

	rec := callBossDashboardHandler(t, http.MethodGet, GetBossDashboardOverview,
		"/api/boss-dashboard/overview?start_date=2024-05-01&end_date=2024-05-02", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Range struct {
				StartDate string `json:"start_date"`
				EndDate   string `json:"end_date"`
				Days      int    `json:"days"`
			} `json:"range"`
			NewAPI               *model.BossNewAPIUsage    `json:"new_api"`
			Silicon              *model.BossSiliconUsage   `json:"silicon"`
			Volcano              *model.BossVolcanoSummary `json:"volcano"`
			Today                string                    `json:"today"`
			VolcanoDataStartDate string                    `json:"volcano_data_start_date"`
			VolcanoDataEndDate   string                    `json:"volcano_data_end_date"`
			Totals               struct {
				TotalTokens  int64 `json:"total_tokens"`
				RequestCount int64 `json:"request_count"`
				AmountMicros int64 `json:"amount_micros"`
			} `json:"totals"`
		} `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp))
	require.True(t, resp.Success)
	require.Equal(t, 2, resp.Data.Range.Days)
	require.Equal(t, []int{2}, resp.Data.NewAPI.VolcanoChannelIDs)

	// 非火山：day1 150 + day2 15；火山渠道：day1 25；硅基：35；火山账户：60。
	require.Equal(t, int64(165), resp.Data.NewAPI.NonVolcano.TotalTokens)
	require.Equal(t, int64(25), resp.Data.NewAPI.VolcanoExcluded.TotalTokens)
	require.Equal(t, int64(190), resp.Data.NewAPI.All.TotalTokens)
	require.Equal(t, int64(35), resp.Data.Silicon.TotalTokens)
	require.Len(t, resp.Data.Volcano.Accounts, 1)
	require.Equal(t, int64(60), resp.Data.Volcano.TotalTokens)
	require.Equal(t, int64(5_000_000), resp.Data.Volcano.AmountMicros)
	require.Equal(t, "2024-05-02", resp.Data.VolcanoDataEndDate)
	require.Equal(t, int64(260), resp.Data.Totals.TotalTokens)
	require.Equal(t, int64(7), resp.Data.Totals.RequestCount)
	require.Equal(t, int64(5_000_000), resp.Data.Totals.AmountMicros)
}

func TestBossDashboardConfigNormalizesChannelIDs(t *testing.T) {
	require.Equal(t, []int{1, 3, 5}, normalizeBossDashboardChannelIDs([]int{5, 0, 3, 5, 1, -1}))
}

func TestGetBossDashboardOverviewDefersVolcanoDataForToday(t *testing.T) {
	db := setupBossDashboardTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	now := time.Now().In(loc)
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")

	account := &model.BossVolcanoAccount{Name: "volcano-tplus1", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	require.NoError(t, db.Create(account).Error)
	require.NoError(t, model.ReplaceBossVolcanoUsage(account.Id, yesterday, today, []model.BossVolcanoUsageDaily{
		{StatDate: yesterday, InputTokens: 60, OutputTokens: 40, TotalTokens: 100, RequestCount: 2},
		{StatDate: today, InputTokens: 900, OutputTokens: 99, TotalTokens: 999, RequestCount: 9},
	}))
	require.NoError(t, model.ReplaceBossVolcanoBill(account.Id, yesterday, today, []model.BossVolcanoBillDaily{
		{StatDate: yesterday, AmountMicros: 1_000_000},
		{StatDate: today, AmountMicros: 9_000_000},
	}))
	setBossVolcanoTestSyncedAt(t, account.Id, today)

	parse := func(body string) struct {
		Success bool
		Data    struct {
			Range struct {
				StartDate string `json:"start_date"`
				EndDate   string `json:"end_date"`
			} `json:"range"`
			Volcano              *model.BossVolcanoSummary `json:"volcano"`
			Today                string                    `json:"today"`
			VolcanoDataStartDate string                    `json:"volcano_data_start_date"`
			VolcanoDataEndDate   string                    `json:"volcano_data_end_date"`
			Totals               struct {
				TotalTokens int64 `json:"total_tokens"`
			} `json:"totals"`
		}
	} {
		var resp struct {
			Success bool
			Data    struct {
				Range struct {
					StartDate string `json:"start_date"`
					EndDate   string `json:"end_date"`
				} `json:"range"`
				Volcano              *model.BossVolcanoSummary `json:"volcano"`
				Today                string                    `json:"today"`
				VolcanoDataStartDate string                    `json:"volcano_data_start_date"`
				VolcanoDataEndDate   string                    `json:"volcano_data_end_date"`
				Totals               struct {
					TotalTokens int64 `json:"total_tokens"`
				} `json:"totals"`
			}
		}
		require.NoError(t, common.UnmarshalJsonStr(body, &resp))
		return resp
	}

	todayOnly := parse(callBossDashboardHandler(t, http.MethodGet, GetBossDashboardOverview,
		"/api/boss-dashboard/overview?start_date="+today+"&end_date="+today, "").Body.String())
	require.True(t, todayOnly.Success)
	require.Equal(t, today, todayOnly.Data.Today)
	require.Equal(t, yesterday, todayOnly.Data.VolcanoDataEndDate)
	require.Zero(t, todayOnly.Data.Volcano.TotalTokens, "选择今天时火山引擎应为空")
	require.Zero(t, todayOnly.Data.Volcano.AmountMicros)
	require.Empty(t, todayOnly.Data.Volcano.Daily)
	require.Len(t, todayOnly.Data.Volcano.Accounts, 1)

	withYesterday := parse(callBossDashboardHandler(t, http.MethodGet, GetBossDashboardOverview,
		"/api/boss-dashboard/overview?start_date="+yesterday+"&end_date="+today, "").Body.String())
	require.Equal(t, int64(100), withYesterday.Data.Volcano.TotalTokens, "跨到今天时仍统计到昨天")
	require.Equal(t, int64(1_000_000), withYesterday.Data.Volcano.AmountMicros)
}

func TestGetBossDashboardOverviewHidesNotYetCompletedVolcanoDay(t *testing.T) {
	db := setupBossDashboardTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	now := time.Now().In(loc)
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")
	dayBefore := now.AddDate(0, 0, -2).Format("2006-01-02")

	account := &model.BossVolcanoAccount{Name: "volcano-incomplete", AccessKeyId: "ak", SecretAccessKey: "enc", Enabled: true}
	require.NoError(t, db.Create(account).Error)
	require.NoError(t, model.ReplaceBossVolcanoUsage(account.Id, dayBefore, yesterday, []model.BossVolcanoUsageDaily{
		{StatDate: dayBefore, InputTokens: 30, OutputTokens: 20, TotalTokens: 50, RequestCount: 1},
		{StatDate: yesterday, InputTokens: 60, OutputTokens: 40, TotalTokens: 100, RequestCount: 2},
	}))
	require.NoError(t, model.ReplaceBossVolcanoBill(account.Id, dayBefore, yesterday, []model.BossVolcanoBillDaily{
		{StatDate: dayBefore, AmountMicros: 1_000_000},
		{StatDate: yesterday, AmountMicros: 2_000_000},
	}))
	// 昨天 15:00 的同步只拿到了当时尚未结束的用量，不能被视为“昨天完整数据”。
	old := now.AddDate(0, 0, -1)
	partial := time.Date(old.Year(), old.Month(), old.Day(), 15, 0, 0, 0, loc).Unix()
	require.NoError(t, model.UpdateBossVolcanoAccount(account.Id, map[string]any{
		"usage_synced_at":      partial,
		"bill_synced_at":       partial,
		"usage_coverage_start": dayBefore,
		"bill_coverage_start":  dayBefore,
	}))

	rec := callBossDashboardHandler(t, http.MethodGet, GetBossDashboardOverview,
		"/api/boss-dashboard/overview?start_date="+dayBefore+"&end_date="+yesterday, "")
	var resp struct {
		Success bool `json:"success"`
		Data    struct {
			Volcano              *model.BossVolcanoSummary `json:"volcano"`
			Today                string                    `json:"today"`
			VolcanoDataStartDate string                    `json:"volcano_data_start_date"`
			VolcanoDataEndDate   string                    `json:"volcano_data_end_date"`
			Totals               struct {
				TotalTokens  int64 `json:"total_tokens"`
				AmountMicros int64 `json:"amount_micros"`
			} `json:"totals"`
		} `json:"data"`
	}
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp))
	require.True(t, resp.Success)
	require.Equal(t, today, resp.Data.Today)
	require.Equal(t, dayBefore, resp.Data.VolcanoDataStartDate)
	require.Equal(t, dayBefore, resp.Data.VolcanoDataEndDate)
	require.Equal(t, int64(50), resp.Data.Volcano.TotalTokens)
	require.Equal(t, int64(1_000_000), resp.Data.Volcano.AmountMicros)
	require.Equal(t, int64(50), resp.Data.Totals.TotalTokens)
	require.Equal(t, int64(1_000_000), resp.Data.Totals.AmountMicros)
}

func TestUpdateBossDashboardConfigPersistsVolcanoChannels(t *testing.T) {
	setupBossDashboardTestDB(t)
	prevOptionMap := common.OptionMap
	common.OptionMap = make(map[string]string)
	t.Cleanup(func() { common.OptionMap = prevOptionMap })
	old := append([]int(nil), operation_setting.GetBossDashboardSetting().VolcanoChannelIDs...)
	t.Cleanup(func() {
		if err := model.UpdateOption("boss_dashboard_setting.volcano_channel_ids", "[]"); err != nil {
			t.Logf("restore boss dashboard channel config: %v", err)
		}
		operation_setting.GetBossDashboardSetting().VolcanoChannelIDs = old
	})

	rec := callBossDashboardHandler(t, http.MethodPut, UpdateBossDashboardConfig, "/",
		`{"volcano_channel_ids":[5,2,2,0,-1,3]}`)
	require.Contains(t, rec.Body.String(), `"success":true`, rec.Body.String())
	require.Equal(t, []int{2, 3, 5}, operation_setting.GetBossDashboardSetting().VolcanoChannelIDs)
	require.NotNil(t, model.DB)
}

func TestBossVolcanoAccountEncryptsSecretAndCanDisable(t *testing.T) {
	db := setupBossDashboardTestDB(t)
	create := `{"name":"火山测试","access_key_id":"AKLT1234567890ABCD","secret_access_key":"SK-DO-NOT-EXPOSE","enabled":true}`
	rec := callBossDashboardHandler(t, http.MethodPost, CreateBossVolcanoAccount, "/", create)
	var created map[string]any
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &created))
	require.Equal(t, true, created["success"])
	require.NotContains(t, rec.Body.String(), "SK-DO-NOT-EXPOSE")
	data := created["data"].(map[string]any)
	require.Equal(t, "AKLT****ABCD", data["access_key_id_masked"])
	id := int(data["id"].(float64))

	var account model.BossVolcanoAccount
	require.NoError(t, db.First(&account, id).Error)
	require.Empty(t, account.AccountIdValue(), "官方 AccountID 必须由同步结果回填，不能由请求手填")
	require.NotEqual(t, "SK-DO-NOT-EXPOSE", account.SecretAccessKey)
	require.True(t, common.IsBossVolcanoCipher(account.SecretAccessKey))
	plain, err := common.DecryptBossVolcanoSecret(account.SecretAccessKey)
	require.NoError(t, err)
	require.Equal(t, "SK-DO-NOT-EXPOSE", plain)

	update := `{"name":"火山测试改名","enabled":false,"secret_access_key":""}`
	rec = callBossDashboardHandlerWithParams(t, http.MethodPut, UpdateBossVolcanoAccount, "/", update,
		gin.Params{{Key: "id", Value: strconv.Itoa(id)}})
	var updated map[string]any
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &updated))
	require.Equal(t, true, updated["success"])
	require.NoError(t, db.First(&account, id).Error)
	require.Equal(t, "火山测试改名", account.Name)
	require.False(t, account.Enabled)
	require.Equal(t, plain, mustDecryptBossVolcanoSecret(t, account.SecretAccessKey), "未填新 SK 时保持原密文")

	require.NoError(t, model.ReplaceBossVolcanoUsage(id, "2098-07-01", "2098-07-01", []model.BossVolcanoUsageDaily{
		{StatDate: "2098-07-01", TotalTokens: 1},
	}))
	rec = callBossDashboardHandlerWithParams(t, http.MethodDelete, DeleteBossVolcanoAccount, "/", "",
		gin.Params{{Key: "id", Value: strconv.Itoa(id)}})
	require.Contains(t, rec.Body.String(), `"success":true`)
	var accountCount, usageCount int64
	require.NoError(t, db.Model(&model.BossVolcanoAccount{}).Where("id = ?", id).Count(&accountCount).Error)
	require.NoError(t, db.Model(&model.BossVolcanoUsageDaily{}).Where("account_ref_id = ?", id).Count(&usageCount).Error)
	require.Zero(t, accountCount)
	require.Zero(t, usageCount)
}

func mustDecryptBossVolcanoSecret(t *testing.T, encrypted string) string {
	t.Helper()
	plain, err := common.DecryptBossVolcanoSecret(encrypted)
	require.NoError(t, err)
	return plain
}

func setBossVolcanoTestSyncedAt(t *testing.T, id int, date string) {
	t.Helper()
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	day, err := time.ParseInLocation("2006-01-02", date, loc)
	require.NoError(t, err)
	ts := day.Add(8 * time.Hour).Unix()
	require.NoError(t, model.UpdateBossVolcanoAccount(id, map[string]any{
		"usage_synced_at":      ts,
		"bill_synced_at":       ts,
		"usage_coverage_start": gorm.Expr("CASE WHEN COALESCE(usage_coverage_start, '') = '' THEN ? ELSE usage_coverage_start END", "2000-01-01"),
		"bill_coverage_start":  gorm.Expr("CASE WHEN COALESCE(bill_coverage_start, '') = '' THEN ? ELSE bill_coverage_start END", "2000-01-01"),
	}))
}

func writeBossVolcTestResponse(t *testing.T, w http.ResponseWriter, result any) {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"ResponseMetadata": map[string]any{"RequestId": "test-request"},
		"Result":           result,
	})
	require.NoError(t, err)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(payload)
}

func readBossVolcRequestPayload(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	require.NoError(t, err)
	var payload map[string]any
	require.NoError(t, common.Unmarshal(body, &payload))
	return payload
}

func TestSyncBossVolcanoAccountStoresUsageAndBill(t *testing.T) {
	db := setupBossDashboardTestDB(t)
	startDate, endDate := bossVolcanoSyncRange()
	currentPeriod := endDate[:7]

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action := r.URL.Query().Get("Action")
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, common.Unmarshal(body, &payload))

		switch action {
		case "GetInferenceUsage":
			fields := []map[string]any{
				{"Name": "AccountID"}, {"Name": "Day"}, {"Name": "InputTokens"},
				{"Name": "OutputTokens"}, {"Name": "TotalTokens"}, {"Name": "ReqCnt"},
			}
			data := [][]any{}
			if payload["EndTime"] == endDate {
				data = [][]any{{"2100099", endDate, 100, "50", 150, 2}}
			}
			writeBossVolcTestResponse(t, w, map[string]any{"Fields": fields, "Data": data, "DataCount": len(data)})
		case "ListBillDetail":
			list := []map[string]any{}
			if payload["BillPeriod"] == currentPeriod {
				list = []map[string]any{
					{"ExpenseDate": endDate, "Product": "ark_bd", "PayableAmount": "1.2345", "Currency": "CNY"},
				}
			}
			writeBossVolcTestResponse(t, w, map[string]any{"Total": len(list), "Limit": 300, "NextToken": "", "List": list})
		default:
			t.Errorf("unexpected Volcengine Action: %s", action)
			writeBossVolcTestResponse(t, w, map[string]any{})
		}
	}))
	defer srv.Close()

	prevFactory := newBossVolcanoClient
	newBossVolcanoClient = func(accessKeyId, secretAccessKey string) *bossdashboard.VolcClient {
		require.Equal(t, "AK-test", accessKeyId)
		require.Equal(t, "SK-test", secretAccessKey)
		client := bossdashboard.NewVolcClient(accessKeyId, secretAccessKey)
		client.HTTPClient = srv.Client()
		client.ArkEndpoint = srv.URL
		client.BillingEndpoint = srv.URL
		return client
	}
	t.Cleanup(func() { newBossVolcanoClient = prevFactory })

	encrypted, err := common.EncryptBossVolcanoSecret("SK-test")
	require.NoError(t, err)
	account := model.BossVolcanoAccount{
		Name:            "volc-test-sync",
		AccessKeyId:     "AK-test",
		SecretAccessKey: encrypted,
		Enabled:         true,
	}
	require.NoError(t, db.Create(&account).Error)

	rec := callBossDashboardHandlerWithParams(t, http.MethodPost, SyncBossVolcanoAccount, "/", "",
		gin.Params{{Key: "id", Value: strconv.Itoa(account.Id)}})
	var resp map[string]any
	require.NoError(t, common.UnmarshalJsonStr(rec.Body.String(), &resp))
	require.Equal(t, true, resp["success"], rec.Body.String())

	var reloaded model.BossVolcanoAccount
	require.NoError(t, db.First(&reloaded, account.Id).Error)
	require.Equal(t, "2100099", reloaded.AccountIdValue())
	require.False(t, reloaded.IdentityPending)
	require.NotZero(t, reloaded.UsageSyncedAt)
	require.NotZero(t, reloaded.BillSyncedAt)
	require.Empty(t, reloaded.LastSyncError)

	var usage []model.BossVolcanoUsageDaily
	require.NoError(t, db.Where("account_ref_id = ?", account.Id).Find(&usage).Error)
	require.Len(t, usage, 1)
	require.Equal(t, endDate, usage[0].StatDate)
	require.Equal(t, int64(150), usage[0].TotalTokens)
	require.Equal(t, int64(2), usage[0].RequestCount)
	require.GreaterOrEqual(t, usage[0].StatDate, startDate)

	var bills []model.BossVolcanoBillDaily
	require.NoError(t, db.Where("account_ref_id = ?", account.Id).Find(&bills).Error)
	require.Len(t, bills, 1)
	require.Equal(t, int64(1_234_500), bills[0].AmountMicros)
}

func TestSyncBossVolcanoAccountRejectsDuplicateOfficialAccount(t *testing.T) {
	db := setupBossDashboardTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	yesterday := time.Now().In(loc).AddDate(0, 0, -1).Format("2006-01-02")
	_, endDate := bossVolcanoSyncRange()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload := readBossVolcRequestPayload(t, r)
		switch r.URL.Query().Get("Action") {
		case "GetInferenceUsage":
			data := [][]any{}
			if payload["EndTime"] == endDate {
				data = [][]any{{"2100777", yesterday, "100", "0", "100", "1"}}
			}
			writeBossVolcTestResponse(t, w, map[string]any{
				"Fields": []map[string]any{
					{"Name": "AccountID"}, {"Name": "Day"}, {"Name": "InputTokens"},
					{"Name": "OutputTokens"}, {"Name": "TotalTokens"}, {"Name": "ReqCnt"},
				},
				"DataCount": len(data),
				"Data":      data,
			})
		case "ListBillDetail":
			list := []map[string]any{}
			if payload["BillPeriod"] == yesterday[:7] {
				list = []map[string]any{
					{"ExpenseDate": yesterday, "Product": "ark_bd", "PayableAmount": "1", "Currency": "CNY"},
				}
			}
			writeBossVolcTestResponse(t, w, map[string]any{
				"Total": len(list), "NextToken": "", "List": list,
			})
		default:
			t.Errorf("unexpected Volcengine Action: %s", r.URL.Query().Get("Action"))
		}
	}))
	defer srv.Close()

	prevFactory := newBossVolcanoClient
	newBossVolcanoClient = func(accessKeyId, secretAccessKey string) *bossdashboard.VolcClient {
		client := bossdashboard.NewVolcClient(accessKeyId, secretAccessKey)
		client.HTTPClient = srv.Client()
		client.ArkEndpoint = srv.URL
		client.BillingEndpoint = srv.URL
		return client
	}
	t.Cleanup(func() { newBossVolcanoClient = prevFactory })

	createAccount := func(name, ak string) *model.BossVolcanoAccount {
		encrypted, err := common.EncryptBossVolcanoSecret("SK-test")
		require.NoError(t, err)
		account := &model.BossVolcanoAccount{
			Name: name, AccessKeyId: ak, SecretAccessKey: encrypted, Enabled: true,
		}
		require.NoError(t, db.Create(account).Error)
		return account
	}
	first := createAccount("volc-test-duplicate-a", "AK-a")
	second := createAccount("volc-test-duplicate-b", "AK-b")
	sync := func(id int) *httptest.ResponseRecorder {
		return callBossDashboardHandlerWithParams(t, http.MethodPost, SyncBossVolcanoAccount, "/", "",
			gin.Params{{Key: "id", Value: strconv.Itoa(id)}})
	}

	rec := sync(first.Id)
	require.Contains(t, rec.Body.String(), `"success":true`, rec.Body.String())
	var firstReloaded, secondReloaded model.BossVolcanoAccount
	require.NoError(t, db.First(&firstReloaded, first.Id).Error)
	require.Equal(t, "2100777", firstReloaded.AccountIdValue())

	rec = sync(second.Id)
	require.Contains(t, rec.Body.String(), `"success":false`, rec.Body.String())
	require.Contains(t, rec.Body.String(), "已绑定到其他账户")
	require.NoError(t, db.First(&secondReloaded, second.Id).Error)
	require.Empty(t, secondReloaded.AccountIdValue())
	require.Contains(t, secondReloaded.LastSyncError, "已绑定到其他账户")

	var secondUsage, secondBill int64
	require.NoError(t, db.Model(&model.BossVolcanoUsageDaily{}).Where("account_ref_id = ?", second.Id).Count(&secondUsage).Error)
	require.NoError(t, db.Model(&model.BossVolcanoBillDaily{}).Where("account_ref_id = ?", second.Id).Count(&secondBill).Error)
	require.Zero(t, secondUsage)
	require.Zero(t, secondBill)

	// 第二个启用账户没有完成同步：按共同完整区间口径，顶部此时应为空；
	// 停用它后确认第一账户的数据只出现一次，没有被重复账户翻倍。
	require.NoError(t, model.UpdateBossVolcanoAccount(second.Id, map[string]any{"enabled": false}))
	summary, err := model.GetBossVolcanoSummary(yesterday, yesterday)
	require.NoError(t, err)
	require.Equal(t, int64(100), summary.TotalTokens, "同账户第二个 AK 不能把总量翻倍")
	require.Equal(t, int64(1_000_000), summary.AmountMicros)
}

func TestSyncBossVolcanoAccountMalformedResponsePreservesSnapshots(t *testing.T) {
	db := setupBossDashboardTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	yesterday := time.Now().In(loc).AddDate(0, 0, -1).Format("2006-01-02")
	_, endDate := bossVolcanoSyncRange()
	malformed := false

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if malformed {
			writeBossVolcTestResponse(t, w, map[string]any{})
			return
		}
		switch r.URL.Query().Get("Action") {
		case "GetInferenceUsage":
			payload := readBossVolcRequestPayload(t, r)
			data := [][]any{}
			if payload["EndTime"] == endDate {
				data = [][]any{{"2100888", yesterday, "120", "80", "200", "2"}}
			}
			writeBossVolcTestResponse(t, w, map[string]any{
				"Fields": []map[string]any{
					{"Name": "AccountID"}, {"Name": "Day"}, {"Name": "InputTokens"},
					{"Name": "OutputTokens"}, {"Name": "TotalTokens"}, {"Name": "ReqCnt"},
				},
				"DataCount": len(data),
				"Data":      data,
			})
		case "ListBillDetail":
			payload := readBossVolcRequestPayload(t, r)
			list := []map[string]any{}
			if payload["BillPeriod"] == yesterday[:7] {
				list = []map[string]any{
					{"ExpenseDate": yesterday, "Product": "ark_bd", "PayableAmount": "2", "Currency": "CNY"},
				}
			}
			writeBossVolcTestResponse(t, w, map[string]any{
				"Total": len(list), "NextToken": "", "List": list,
			})
		}
	}))
	defer srv.Close()

	prevFactory := newBossVolcanoClient
	newBossVolcanoClient = func(accessKeyId, secretAccessKey string) *bossdashboard.VolcClient {
		client := bossdashboard.NewVolcClient(accessKeyId, secretAccessKey)
		client.HTTPClient = srv.Client()
		client.ArkEndpoint = srv.URL
		client.BillingEndpoint = srv.URL
		return client
	}
	t.Cleanup(func() { newBossVolcanoClient = prevFactory })

	encrypted, err := common.EncryptBossVolcanoSecret("SK-test")
	require.NoError(t, err)
	account := &model.BossVolcanoAccount{
		Name: "volc-test-malformed", AccessKeyId: "AK-test", SecretAccessKey: encrypted, Enabled: true,
	}
	require.NoError(t, db.Create(account).Error)
	sync := func() *httptest.ResponseRecorder {
		return callBossDashboardHandlerWithParams(t, http.MethodPost, SyncBossVolcanoAccount, "/", "",
			gin.Params{{Key: "id", Value: strconv.Itoa(account.Id)}})
	}

	rec := sync()
	require.Contains(t, rec.Body.String(), `"success":true`, rec.Body.String())
	malformed = true
	rec = sync()
	require.Contains(t, rec.Body.String(), `"success":false`, rec.Body.String())
	require.Contains(t, rec.Body.String(), "DataCount")

	var usage []model.BossVolcanoUsageDaily
	var bills []model.BossVolcanoBillDaily
	require.NoError(t, db.Where("account_ref_id = ?", account.Id).Find(&usage).Error)
	require.NoError(t, db.Where("account_ref_id = ?", account.Id).Find(&bills).Error)
	require.Len(t, usage, 1)
	require.Equal(t, int64(200), usage[0].TotalTokens)
	require.Len(t, bills, 1)
	require.Equal(t, int64(2_000_000), bills[0].AmountMicros)

	var reloaded model.BossVolcanoAccount
	require.NoError(t, db.First(&reloaded, account.Id).Error)
	require.Contains(t, reloaded.LastSyncError, "DataCount")
	summary, err := model.GetBossVolcanoSummary(yesterday, yesterday)
	require.NoError(t, err)
	require.Equal(t, int64(200), summary.TotalTokens)
	require.Equal(t, int64(2_000_000), summary.AmountMicros)
}

func TestSyncBossVolcanoAccountDoesNotWriteAfterCredentialChange(t *testing.T) {
	db := setupBossDashboardTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	yesterday := time.Now().In(loc).AddDate(0, 0, -1).Format("2006-01-02")
	_, endDate := bossVolcanoSyncRange()

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	blockFirst := true
	billCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if blockFirst {
			blockFirst = false
			started <- struct{}{}
			<-release
		}
		switch r.URL.Query().Get("Action") {
		case "GetInferenceUsage":
			payload := readBossVolcRequestPayload(t, r)
			data := [][]any{}
			if payload["EndTime"] == endDate {
				data = [][]any{{"2100777", yesterday, "10", "10", "20", "1"}}
			}
			writeBossVolcTestResponse(t, w, map[string]any{
				"Fields": []map[string]any{
					{"Name": "AccountID"}, {"Name": "Day"}, {"Name": "InputTokens"},
					{"Name": "OutputTokens"}, {"Name": "TotalTokens"}, {"Name": "ReqCnt"},
				},
				"DataCount": len(data), "Data": data,
			})
		case "ListBillDetail":
			billCalls++
			writeBossVolcTestResponse(t, w, map[string]any{"Total": 0, "NextToken": "", "List": []map[string]any{}})
		}
	}))
	defer srv.Close()

	prevFactory := newBossVolcanoClient
	newBossVolcanoClient = func(accessKeyId, secretAccessKey string) *bossdashboard.VolcClient {
		client := bossdashboard.NewVolcClient(accessKeyId, secretAccessKey)
		client.HTTPClient = srv.Client()
		client.ArkEndpoint = srv.URL
		client.BillingEndpoint = srv.URL
		return client
	}
	t.Cleanup(func() { newBossVolcanoClient = prevFactory })

	encrypted, err := common.EncryptBossVolcanoSecret("SK-old")
	require.NoError(t, err)
	account := &model.BossVolcanoAccount{
		Name: "volc-test-race", AccountId: ptrString("2100777"),
		AccessKeyId: "AK-old", SecretAccessKey: encrypted, Enabled: true,
	}
	require.NoError(t, db.Create(account).Error)
	require.NoError(t, model.ReplaceBossVolcanoUsage(account.Id, yesterday, yesterday, []model.BossVolcanoUsageDaily{
		{StatDate: yesterday, TotalTokens: 77},
	}))

	done := make(chan error, 1)
	go func() { done <- syncBossVolcanoAccount(context.Background(), account) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("等待旧凭证同步请求超时")
	}

	rec := callBossDashboardHandlerWithParams(t, http.MethodPut, UpdateBossVolcanoAccount, "/",
		`{"access_key_id":"AK-new","secret_access_key":"SK-new"}`,
		gin.Params{{Key: "id", Value: strconv.Itoa(account.Id)}})
	require.Contains(t, rec.Body.String(), `"success":true`, rec.Body.String())
	close(release)
	require.ErrorIs(t, <-done, model.ErrBossVolcanoAccountChanged)

	var reloaded model.BossVolcanoAccount
	require.NoError(t, db.First(&reloaded, account.Id).Error)
	require.True(t, reloaded.IdentityPending)
	require.Equal(t, int64(1), reloaded.CredentialVersion)
	require.Equal(t, "AK-new", reloaded.AccessKeyId)
	require.Zero(t, reloaded.UsageSyncedAt)
	require.Zero(t, reloaded.BillSyncedAt)
	require.Zero(t, billCalls, "凭证版本已变化时不应继续请求账单")

	var rows []model.BossVolcanoUsageDaily
	require.NoError(t, db.Where("account_ref_id = ?", account.Id).Find(&rows).Error)
	require.Len(t, rows, 1)
	require.Equal(t, int64(77), rows[0].TotalTokens, "旧同步任务不能覆盖凭证变更后的快照")
}

func TestSyncBossVolcanoAccountCredentialChangeRequiresSameIdentity(t *testing.T) {
	db := setupBossDashboardTestDB(t)
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	yesterday := time.Now().In(loc).AddDate(0, 0, -1).Format("2006-01-02")
	_, endDate := bossVolcanoSyncRange()
	officialAccountID := "2100002"
	billCalls := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("Action") {
		case "GetInferenceUsage":
			payload := readBossVolcRequestPayload(t, r)
			data := [][]any{}
			if payload["EndTime"] == endDate {
				data = [][]any{{officialAccountID, yesterday, "0", "0", "500", "1"}}
			}
			writeBossVolcTestResponse(t, w, map[string]any{
				"Fields": []map[string]any{
					{"Name": "AccountID"}, {"Name": "Day"}, {"Name": "InputTokens"},
					{"Name": "OutputTokens"}, {"Name": "TotalTokens"}, {"Name": "ReqCnt"},
				},
				"DataCount": len(data),
				"Data":      data,
			})
		case "ListBillDetail":
			billCalls++
			payload := readBossVolcRequestPayload(t, r)
			list := []map[string]any{}
			if payload["BillPeriod"] == yesterday[:7] {
				list = []map[string]any{
					{"ExpenseDate": yesterday, "Product": "ark_bd", "PayableAmount": "1", "Currency": "CNY"},
				}
			}
			writeBossVolcTestResponse(t, w, map[string]any{
				"Total": len(list), "NextToken": "", "List": list,
			})
		}
	}))
	defer srv.Close()

	prevFactory := newBossVolcanoClient
	newBossVolcanoClient = func(accessKeyId, secretAccessKey string) *bossdashboard.VolcClient {
		client := bossdashboard.NewVolcClient(accessKeyId, secretAccessKey)
		client.HTTPClient = srv.Client()
		client.ArkEndpoint = srv.URL
		client.BillingEndpoint = srv.URL
		return client
	}
	t.Cleanup(func() { newBossVolcanoClient = prevFactory })

	oldEncrypted, err := common.EncryptBossVolcanoSecret("SK-old")
	require.NoError(t, err)
	account := &model.BossVolcanoAccount{
		Name: "volc-test-rebind", AccountId: ptrString("2100001"),
		AccessKeyId: "AK-old", SecretAccessKey: oldEncrypted, Enabled: true,
	}
	require.NoError(t, db.Create(account).Error)
	require.NoError(t, model.ReplaceBossVolcanoUsage(account.Id, yesterday, yesterday, []model.BossVolcanoUsageDaily{
		{StatDate: yesterday, TotalTokens: 50, RequestCount: 1},
	}))
	require.NoError(t, model.ReplaceBossVolcanoBill(account.Id, yesterday, yesterday, []model.BossVolcanoBillDaily{
		{StatDate: yesterday, AmountMicros: 500_000},
	}))

	rec := callBossDashboardHandlerWithParams(t, http.MethodPut, UpdateBossVolcanoAccount, "/",
		`{"access_key_id":"AK-new","secret_access_key":"SK-new"}`,
		gin.Params{{Key: "id", Value: strconv.Itoa(account.Id)}})
	require.Contains(t, rec.Body.String(), `"success":true`, rec.Body.String())
	var reloaded model.BossVolcanoAccount
	require.NoError(t, db.First(&reloaded, account.Id).Error)
	require.True(t, reloaded.IdentityPending)

	sync := func() *httptest.ResponseRecorder {
		return callBossDashboardHandlerWithParams(t, http.MethodPost, SyncBossVolcanoAccount, "/", "",
			gin.Params{{Key: "id", Value: strconv.Itoa(account.Id)}})
	}
	rec = sync()
	require.Contains(t, rec.Body.String(), `"success":false`, rec.Body.String())
	require.Contains(t, rec.Body.String(), "不一致")
	require.Zero(t, billCalls, "身份不一致时不应继续请求账单，避免把另一个账号的账单写进来")

	var usage []model.BossVolcanoUsageDaily
	var bills []model.BossVolcanoBillDaily
	require.NoError(t, db.Where("account_ref_id = ?", account.Id).Find(&usage).Error)
	require.NoError(t, db.Where("account_ref_id = ?", account.Id).Find(&bills).Error)
	require.Len(t, usage, 1)
	require.Equal(t, int64(50), usage[0].TotalTokens)
	require.Len(t, bills, 1)
	require.Equal(t, int64(500_000), bills[0].AmountMicros)
	require.NoError(t, db.First(&reloaded, account.Id).Error)
	require.True(t, reloaded.IdentityPending)

	// 换回原账号的凭证：唯一身份匹配后允许写入，并解除待验证状态。
	officialAccountID = "2100001"
	rec = sync()
	require.Contains(t, rec.Body.String(), `"success":true`, rec.Body.String())
	require.NoError(t, db.First(&reloaded, account.Id).Error)
	require.False(t, reloaded.IdentityPending)
	require.Empty(t, reloaded.LastSyncError)
	require.NoError(t, db.Where("account_ref_id = ?", account.Id).Find(&usage).Error)
	require.Len(t, usage, 1)
	require.Equal(t, int64(500), usage[0].TotalTokens)
}
