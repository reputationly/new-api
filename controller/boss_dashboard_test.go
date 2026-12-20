package controller

import (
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
		{"channel_id":11,"channel_name":"ch-a","channel_model_id":1,"channel_model_name":"model-a","channel_model_label":"Model A","request_count":10,"success_count":9,"failure_count":1,"input_tokens":100,"cached_input_tokens":30,"uncached_input_tokens":70,"output_tokens":20,"total_tokens":120},
		{"channel_id":12,"channel_name":"ch-b","channel_model_id":2,"channel_model_name":"model-b","channel_model_label":"Model B","request_count":5,"input_tokens":50,"output_tokens":10,"total_tokens":60}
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

	// 再传更少的一行：应整日替换，旧行不能保留。
	replacement := `{"days":[{"date":"2098-03-01","rows":[
		{"channel_id":11,"channel_name":"ch-a","channel_model_id":1,"channel_model_name":"model-a","channel_model_label":"Model A","request_count":1,"input_tokens":5,"output_tokens":2,"total_tokens":7}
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
			NewAPI             *model.BossNewAPIUsage    `json:"new_api"`
			Silicon            *model.BossSiliconUsage   `json:"silicon"`
			Volcano            *model.BossVolcanoSummary `json:"volcano"`
			Today              string                    `json:"today"`
			VolcanoDataEndDate string                    `json:"volcano_data_end_date"`
			Totals             struct {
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

	parse := func(body string) struct {
		Success bool
		Data    struct {
			Range struct {
				StartDate string `json:"start_date"`
				EndDate   string `json:"end_date"`
			} `json:"range"`
			Volcano            *model.BossVolcanoSummary `json:"volcano"`
			Today              string                    `json:"today"`
			VolcanoDataEndDate string                    `json:"volcano_data_end_date"`
			Totals             struct {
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
				Volcano            *model.BossVolcanoSummary `json:"volcano"`
				Today              string                    `json:"today"`
				VolcanoDataEndDate string                    `json:"volcano_data_end_date"`
				Totals             struct {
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
	create := `{"name":"火山测试","account_id":"2100001","access_key_id":"AKLT1234567890ABCD","secret_access_key":"SK-DO-NOT-EXPOSE","enabled":true}`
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
			writeBossVolcTestResponse(t, w, map[string]any{"Fields": fields, "Data": data})
		case "ListBillDetail":
			list := []map[string]any{}
			if payload["BillPeriod"] == currentPeriod {
				list = []map[string]any{
					{"ExpenseDate": endDate, "Product": "ark_bd", "PayableAmount": "1.2345", "Currency": "CNY"},
				}
			}
			writeBossVolcTestResponse(t, w, map[string]any{"Total": len(list), "Limit": 300, "List": list})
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
	require.Equal(t, "2100099", reloaded.AccountId)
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
