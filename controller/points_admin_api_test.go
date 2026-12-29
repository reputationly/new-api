package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupPointsAdminAPIDB(t *testing.T) *gorm.DB {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(
		&model.Option{}, &model.User{}, &model.Log{},
		&model.CustomOAuthProvider{}, &model.UserOAuthBinding{},
	))

	prevDB, prevLogDB := model.DB, model.LOG_DB
	prevRedis, prevSQLite := common.RedisEnabled, common.UsingSQLite
	prevOptionMap := common.OptionMap
	model.DB, model.LOG_DB = db, db
	common.RedisEnabled = false
	common.UsingSQLite = true
	common.OptionMap = map[string]string{}
	t.Cleanup(func() {
		model.DB, model.LOG_DB = prevDB, prevLogDB
		common.RedisEnabled, common.UsingSQLite = prevRedis, prevSQLite
		common.OptionMap = prevOptionMap
		_ = sqlDB.Close()
	})
	return db
}

func snapshotPointsAdminConfig(t *testing.T, name string, updates map[string]string) {
	t.Helper()
	cfg := config.GlobalConfig.Get(name)
	require.NotNil(t, cfg)
	backup, err := config.ConfigToMap(cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = config.GlobalConfig.UpdateFromMap(name, backup)
	})
	if updates != nil {
		found, err := config.GlobalConfig.UpdateFromMap(name, updates)
		require.True(t, found)
		require.NoError(t, err)
	}
}

func backupPointsAdminGlobalFlags(t *testing.T) {
	t.Helper()
	origRegister := common.RegisterEnabled
	origPassword := common.PasswordRegisterEnabled
	origGitHub := common.GitHubOAuthEnabled
	origLinuxDO := common.LinuxDOOAuthEnabled
	origWeChat := common.WeChatAuthEnabled
	t.Cleanup(func() {
		common.RegisterEnabled = origRegister
		common.PasswordRegisterEnabled = origPassword
		common.GitHubOAuthEnabled = origGitHub
		common.LinuxDOOAuthEnabled = origLinuxDO
		common.WeChatAuthEnabled = origWeChat
	})
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.GitHubOAuthEnabled = false
	common.LinuxDOOAuthEnabled = false
	common.WeChatAuthEnabled = false
}

func seedPointsAdminProvider(t *testing.T, db *gorm.DB, id int, name, slug string, enabled bool) {
	t.Helper()
	require.NoError(t, db.Create(&model.CustomOAuthProvider{
		Id:                    id,
		Name:                  name,
		Slug:                  slug,
		Enabled:               enabled,
		ClientId:              "client-id",
		ClientSecret:          "super-secret-value",
		AuthorizationEndpoint: "https://oauth.example.com/authorize",
		TokenEndpoint:         "https://oauth.example.com/token",
		UserInfoEndpoint:      "https://oauth.example.com/userinfo",
	}).Error)
}

func getPointsAdminHandler(t *testing.T, handler gin.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/x", nil)
	handler(c)
	return w
}

type pointsAdminOptionsResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"data"`
}

type pointsAdminRewardRule struct {
	Enabled    bool `json:"enabled"`
	Points     int  `json:"points"`
	ExpireDays int  `json:"expire_days"`
}

type pointsAdminRewardMethod struct {
	Method     string                `json:"method"`
	Name       string                `json:"name"`
	Kind       string                `json:"kind"`
	ProviderId int                   `json:"provider_id"`
	Slug       string                `json:"slug"`
	Open       bool                  `json:"open"`
	Reason     string                `json:"reason"`
	Rule       pointsAdminRewardRule `json:"rule"`
}

type pointsAdminRewardsResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    struct {
		RegisterEnabled bool                      `json:"register_enabled"`
		Methods         []pointsAdminRewardMethod `json:"methods"`
	} `json:"data"`
}

func decodePointsAdminRewards(t *testing.T, body []byte) pointsAdminRewardsResponse {
	t.Helper()
	var resp pointsAdminRewardsResponse
	require.NoError(t, common.Unmarshal(body, &resp), string(body))
	return resp
}

func findRewardMethod(t *testing.T, methods []pointsAdminRewardMethod, method string) pointsAdminRewardMethod {
	t.Helper()
	for _, m := range methods {
		if m.Method == method {
			return m
		}
	}
	t.Fatalf("method %s not found in %+v", method, methods)
	return pointsAdminRewardMethod{}
}

func TestPointsAdminOptions_GETExactAllowlistAndDBValues(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", nil)
	snapshotPointsAdminConfig(t, "checkin_setting", nil)

	// OptionMap 里的值会被数据库覆盖；不在白名单的键不得出现在响应里。
	common.OptionMap = map[string]string{
		"checkin_setting.enabled":        "false",
		"points_setting.enabled":         "false",
		"points_setting.new_user_points": "123",
	}
	require.NoError(t, db.Create(&model.Option{Key: "checkin_setting.enabled", Value: "true"}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "points_setting.enabled", Value: "true"}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "points_setting.new_user_points", Value: "456"}).Error)

	w := getPointsAdminHandler(t, GetPointsAdminOptions)
	var resp pointsAdminOptionsResponse
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &resp), w.Body.String())
	require.True(t, resp.Success)
	require.Len(t, resp.Data, len(pointsAdminOptionKeys))

	gotKeys := make([]string, 0, len(resp.Data))
	values := make(map[string]string, len(resp.Data))
	for _, opt := range resp.Data {
		gotKeys = append(gotKeys, opt.Key)
		values[opt.Key] = opt.Value
	}
	expectedKeys := []string{
		"checkin_setting.enabled",
		"checkin_setting.min_quota",
		"checkin_setting.max_quota",
		"checkin_setting.reward_type",
		"checkin_setting.min_points",
		"checkin_setting.max_points",
		"checkin_setting.points_expire_weeks",
		"points_setting.enabled",
		"points_setting.require_kyc",
		"points_setting.quota_per_point",
		"points_setting.kyc_verified_points",
		"points_setting.kyc_inviter_points",
		"points_setting.kyc_verified_expire_days",
		"points_setting.kyc_inviter_expire_days",
		"points_setting.enabled_channels",
		"points_setting.channel_rewards",
	}
	require.Equal(t, expectedKeys, gotKeys)
	require.Equal(t, "true", values["checkin_setting.enabled"])
	require.Equal(t, "true", values["points_setting.enabled"])
	require.Equal(t, "quota", values["checkin_setting.reward_type"], "缺失键应回落到默认配置值")
	require.NotContains(t, values, "points_setting.new_user_points")
	require.NotContains(t, values, "points_setting.register_rewards")
	require.NotContains(t, values, "points_setting.enabled_groups")
}

func TestPointsAdminOptions_PUTWritesAllowlistedKeysAndValidates(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", nil)
	snapshotPointsAdminConfig(t, "checkin_setting", nil)
	backupPointsAdminGlobalFlags(t)

	// 白名单内全部键都可通过该接口写入并落库。
	cases := []struct {
		key  string
		body string
	}{
		{"checkin_setting.enabled", `{"key":"checkin_setting.enabled","value":true}`},
		{"checkin_setting.min_quota", `{"key":"checkin_setting.min_quota","value":100}`},
		{"checkin_setting.max_quota", `{"key":"checkin_setting.max_quota","value":200}`},
		{"checkin_setting.reward_type", `{"key":"checkin_setting.reward_type","value":"points"}`},
		{"checkin_setting.max_points", `{"key":"checkin_setting.max_points","value":10}`},
		{"checkin_setting.min_points", `{"key":"checkin_setting.min_points","value":5}`},
		{"checkin_setting.points_expire_weeks", `{"key":"checkin_setting.points_expire_weeks","value":2}`},
		{"points_setting.enabled", `{"key":"points_setting.enabled","value":true}`},
		{"points_setting.require_kyc", `{"key":"points_setting.require_kyc","value":false}`},
		{"points_setting.quota_per_point", `{"key":"points_setting.quota_per_point","value":100}`},
		{"points_setting.kyc_verified_points", `{"key":"points_setting.kyc_verified_points","value":11}`},
		{"points_setting.kyc_inviter_points", `{"key":"points_setting.kyc_inviter_points","value":12}`},
		{"points_setting.kyc_verified_expire_days", `{"key":"points_setting.kyc_verified_expire_days","value":30}`},
		{"points_setting.kyc_inviter_expire_days", `{"key":"points_setting.kyc_inviter_expire_days","value":60}`},
		{"points_setting.enabled_channels", `{"key":"points_setting.enabled_channels","value":"[1,2]"}`},
		{"points_setting.channel_rewards", `{"key":"points_setting.channel_rewards","value":"[{\"inviter_id\":7,\"username\":\"a\",\"points\":500,\"enabled\":true,\"expire_days\":3}]"}`},
	}
	for _, c := range cases {
		w := putJSON(t, UpdatePointsAdminOption, c.body, nil)
		require.Contains(t, w.Body.String(), `"success":true`, "%s: %s", c.key, w.Body.String())
		var opt model.Option
		require.NoError(t, db.Where("`key` = ?", c.key).First(&opt).Error, "%s 应落库", c.key)
		require.NotEmpty(t, opt.Value, c.key)
	}

	require.True(t, operation_setting.GetCheckinSetting().Enabled)
	require.Equal(t, "points", operation_setting.GetCheckinSetting().RewardType)
	ps := operation_setting.GetPointsSetting()
	require.True(t, ps.Enabled)
	require.False(t, ps.RequireKyc)
	require.Equal(t, []int{1, 2}, ps.EnabledChannels)
	require.Len(t, ps.ChannelRewards, 1)
	require.Equal(t, 7, ps.ChannelRewards[0].InviterId)
	require.Equal(t, 30, ps.KycVerifiedExpireDays)
	require.Equal(t, 60, ps.KycInviterExpireDays)

	// 现有校验仍然生效：非法 reward_type / 越界有效期 / 重复渠道邀请人
	bad := []struct {
		body string
		want string
	}{
		{`{"key":"checkin_setting.reward_type","value":"bogus"}`, "签到奖励类型"},
		{`{"key":"checkin_setting.reward_type","value":"quota"}`, "签到奖励"},
		{`{"key":"checkin_setting.points_expire_weeks","value":999}`, "积分有效期"},
		{`{"key":"checkin_setting.points_expire_weeks","value":-1}`, "积分有效期"},
		{`{"key":"points_setting.kyc_verified_expire_days","value":3651}`, "积分有效期"},
		{`{"key":"points_setting.kyc_inviter_expire_days","value":-1}`, "积分有效期"},
		{`{"key":"points_setting.channel_rewards","value":"[{\"inviter_id\":7,\"username\":\"a\",\"points\":1,\"enabled\":true},{\"inviter_id\":7,\"username\":\"a\",\"points\":2,\"enabled\":true}]"}`, "只能配一条"},
	}
	for _, b := range bad {
		w := putJSON(t, UpdatePointsAdminOption, b.body, nil)
		require.Contains(t, w.Body.String(), `"success":false`, b.body)
		require.Contains(t, w.Body.String(), b.want, b.body)
	}

	// 边界值仍可写入
	w := putJSON(t, UpdatePointsAdminOption,
		`{"key":"checkin_setting.points_expire_weeks","value":`+strconvItoa(operation_setting.MaxPointsExpireWeeks)+`}`, nil)
	require.Contains(t, w.Body.String(), `"success":true`)
}

func strconvItoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func TestPointsAdminOptions_RejectsKeysOutsideAllowlist(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", nil)
	snapshotPointsAdminConfig(t, "checkin_setting", nil)
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true

	blocked := []struct {
		key   string
		value string
	}{
		{"points_setting.new_user_points", "999"},
		{"points_setting.new_user_expire_days", "30"},
		{"points_setting.register_rewards", "[]"},
		{"points_setting.enabled_groups", "default"},
		{"RegisterEnabled", "false"},
		{"SystemName", "hacked"},
		{"checkin_setting.unknown", "1"},
		{"", "x"},
		{" checkin_setting.enabled", "true"},
	}
	for _, b := range blocked {
		body := `{"key":"` + b.key + `","value":"` + b.value + `"}`
		w := putJSON(t, UpdatePointsAdminOption, body, nil)
		require.Equal(t, http.StatusOK, w.Code)
		require.Contains(t, w.Body.String(), `"success":false`, body)
		require.Contains(t, w.Body.String(), "不允许", body)
	}

	var count int64
	require.NoError(t, db.Model(&model.Option{}).Count(&count).Error)
	require.Zero(t, count, "白名单外的键不得落库")
	require.True(t, common.RegisterEnabled)
	require.NotContains(t, common.OptionMap, "SystemName")
	require.NotContains(t, common.OptionMap, "RegisterEnabled")
}

func TestRegistrationRewards_GETIncludesDisabledCustomProvidersAndStates(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{
		"register_rewards": `[
			{"method":"github","enabled":true,"points":100,"expire_days":30},
			{"method":"custom:12","enabled":true,"points":88,"expire_days":0}
		]`,
	})
	snapshotPointsAdminConfig(t, "discord", map[string]string{"enabled": "true"})
	snapshotPointsAdminConfig(t, "oidc", map[string]string{"enabled": "false"})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.GitHubOAuthEnabled = false
	common.LinuxDOOAuthEnabled = true
	common.WeChatAuthEnabled = false
	seedPointsAdminProvider(t, db, 12, "江城模镜", "jiangcheng-mojing", true)
	seedPointsAdminProvider(t, db, 14, "停用 Provider", "old-provider", false)

	w := getPointsAdminHandler(t, GetRegistrationRewards)
	resp := decodePointsAdminRewards(t, w.Body.Bytes())
	require.True(t, resp.Success)
	require.True(t, resp.Data.RegisterEnabled)
	require.NotContains(t, w.Body.String(), "super-secret-value")
	require.NotContains(t, w.Body.String(), "telegram")
	require.Contains(t, w.Body.String(), `"rule":{"enabled":false,"points":0,"expire_days":0}`)
	require.Len(t, resp.Data.Methods, 8)

	var gotOrder []string
	for _, m := range resp.Data.Methods {
		gotOrder = append(gotOrder, m.Method)
	}
	require.Equal(t, []string{
		"password", "discord", "linuxdo", "custom:12",
		"github", "oidc", "wechat", "custom:14",
	}, gotOrder)

	password := findRewardMethod(t, resp.Data.Methods, "password")
	require.Equal(t, "邮箱 / 密码注册", password.Name)
	require.Equal(t, "password", password.Kind)
	require.True(t, password.Open)
	require.Empty(t, password.Reason)
	require.Zero(t, password.ProviderId)
	require.Empty(t, password.Slug)
	require.Equal(t, pointsAdminRewardRule{}, password.Rule)

	github := findRewardMethod(t, resp.Data.Methods, "github")
	require.Equal(t, "GitHub", github.Name)
	require.Equal(t, "builtin_oauth", github.Kind)
	require.False(t, github.Open)
	require.Equal(t, "method_disabled", github.Reason)
	require.Equal(t, pointsAdminRewardRule{Enabled: true, Points: 100, ExpireDays: 30}, github.Rule)

	discord := findRewardMethod(t, resp.Data.Methods, "discord")
	require.Equal(t, "Discord", discord.Name)
	require.True(t, discord.Open)

	oidc := findRewardMethod(t, resp.Data.Methods, "oidc")
	require.Equal(t, "OIDC", oidc.Name)
	require.False(t, oidc.Open)
	require.Equal(t, "method_disabled", oidc.Reason)

	linuxdo := findRewardMethod(t, resp.Data.Methods, "linuxdo")
	require.Equal(t, "LinuxDO", linuxdo.Name)
	require.True(t, linuxdo.Open)

	wechat := findRewardMethod(t, resp.Data.Methods, "wechat")
	require.Equal(t, "微信", wechat.Name)
	require.False(t, wechat.Open)
	require.Equal(t, "method_disabled", wechat.Reason)

	custom := findRewardMethod(t, resp.Data.Methods, "custom:12")
	require.Equal(t, "江城模镜", custom.Name)
	require.Equal(t, "custom_oauth", custom.Kind)
	require.Equal(t, 12, custom.ProviderId)
	require.Equal(t, "jiangcheng-mojing", custom.Slug)
	require.True(t, custom.Open)
	require.Equal(t, pointsAdminRewardRule{Enabled: true, Points: 88, ExpireDays: 0}, custom.Rule)

	disabledCustom := findRewardMethod(t, resp.Data.Methods, "custom:14")
	require.Equal(t, "停用 Provider", disabledCustom.Name)
	require.Equal(t, "custom_oauth", disabledCustom.Kind)
	require.Equal(t, 14, disabledCustom.ProviderId)
	require.Equal(t, "old-provider", disabledCustom.Slug)
	require.False(t, disabledCustom.Open)
	require.Equal(t, "method_disabled", disabledCustom.Reason)
}

func TestRegistrationRewards_GETGlobalRegisterDisabledClosesAllRows(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{"register_rewards": "[]"})
	snapshotPointsAdminConfig(t, "discord", map[string]string{"enabled": "true"})
	snapshotPointsAdminConfig(t, "oidc", map[string]string{"enabled": "true"})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = false
	common.PasswordRegisterEnabled = true
	common.GitHubOAuthEnabled = true
	common.LinuxDOOAuthEnabled = true
	common.WeChatAuthEnabled = true
	seedPointsAdminProvider(t, db, 12, "江城模镜", "jiangcheng-mojing", true)

	w := getPointsAdminHandler(t, GetRegistrationRewards)
	resp := decodePointsAdminRewards(t, w.Body.Bytes())
	require.True(t, resp.Success)
	require.False(t, resp.Data.RegisterEnabled)
	require.Len(t, resp.Data.Methods, 7)

	var gotOrder []string
	for _, m := range resp.Data.Methods {
		gotOrder = append(gotOrder, m.Method)
		require.False(t, m.Open, m.Method)
		require.Equal(t, "global_disabled", m.Reason, m.Method)
	}
	require.Equal(t, []string{
		"password", "github", "discord", "oidc", "linuxdo", "wechat", "custom:12",
	}, gotOrder)
}

func TestRegistrationRewards_PUTMergesPreservesClosedAndDropsUnknown(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{
		"new_user_points": "999",
		"register_rewards": `[
			{"method":"oidc","enabled":true,"points":66,"expire_days":9},
			{"method":"custom:14","enabled":true,"points":44,"expire_days":4},
			{"method":"custom:99","enabled":true,"points":500,"expire_days":0},
			{"method":"discord","enabled":true,"points":25,"expire_days":5},
			{"method":"github","enabled":false,"points":0,"expire_days":0}
		]`,
	})
	snapshotPointsAdminConfig(t, "discord", map[string]string{"enabled": "true"})
	snapshotPointsAdminConfig(t, "oidc", map[string]string{"enabled": "false"})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.GitHubOAuthEnabled = true
	common.LinuxDOOAuthEnabled = false
	common.WeChatAuthEnabled = true
	seedPointsAdminProvider(t, db, 12, "江城模镜", "jiangcheng-mojing", true)
	seedPointsAdminProvider(t, db, 14, "停用 Provider", "old-provider", false)

	body := `{"rules":[
		{"method":"password","enabled":true,"points":111,"expire_days":30},
		{"method":"github","enabled":true,"points":222,"expire_days":0},
		{"method":"custom:12","enabled":true,"points":333,"expire_days":10},
		{"method":"custom:14","enabled":true,"points":44,"expire_days":4}
	]}`
	w := putJSON(t, UpdateRegistrationRewards, body, nil)
	resp := decodePointsAdminRewards(t, w.Body.Bytes())
	require.True(t, resp.Success, w.Body.String())

	expected := map[string]pointsAdminRewardRule{
		"password":  {Enabled: true, Points: 111, ExpireDays: 30},
		"github":    {Enabled: true, Points: 222, ExpireDays: 0},
		"discord":   {Enabled: true, Points: 25, ExpireDays: 5},
		"oidc":      {Enabled: true, Points: 66, ExpireDays: 9},
		"linuxdo":   {Enabled: false, Points: 0, ExpireDays: 0},
		"wechat":    {Enabled: false, Points: 0, ExpireDays: 0},
		"custom:12": {Enabled: true, Points: 333, ExpireDays: 10},
		"custom:14": {Enabled: true, Points: 44, ExpireDays: 4},
	}
	require.Len(t, resp.Data.Methods, len(expected))
	for method, wantRule := range expected {
		got := findRewardMethod(t, resp.Data.Methods, method)
		require.Equal(t, wantRule, got.Rule, method)
	}

	var opt model.Option
	require.NoError(t, db.Where("`key` = ?", "points_setting.register_rewards").First(&opt).Error)
	var persisted []operation_setting.RegisterPointsReward
	require.NoError(t, common.UnmarshalJsonStr(opt.Value, &persisted))
	require.Len(t, persisted, len(expected))
	var persistedMethods []string
	for _, rule := range persisted {
		persistedMethods = append(persistedMethods, rule.Method)
		want, ok := expected[rule.Method]
		require.True(t, ok, "不应包含当前列表外的方法：%s", rule.Method)
		require.Equal(t, want, pointsAdminRewardRule{
			Enabled: rule.Enabled, Points: rule.Points, ExpireDays: rule.ExpireDays,
		}, rule.Method)
	}
	require.Equal(t, []string{
		"password", "github", "discord", "oidc", "linuxdo", "wechat", "custom:12", "custom:14",
	}, persistedMethods)

	// GET 返回与 PUT 相同的 payload
	getResp := decodePointsAdminRewards(t, getPointsAdminHandler(t, GetRegistrationRewards).Body.Bytes())
	require.True(t, getResp.Success)
	require.Equal(t, resp.Data, getResp.Data)

	// 显式规则存在时绝不再回落旧全局 new_user_points
	points, quota, channel, expireDays := model.NewUserPointsGrantForMethod(0, "linuxdo")
	require.Zero(t, points)
	require.Zero(t, quota)
	require.Empty(t, channel)
	require.Zero(t, expireDays)
}

func TestRegistrationRewards_PUTRejectsClosedMethodChanges(t *testing.T) {
	setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{"register_rewards": "[]"})
	snapshotPointsAdminConfig(t, "oidc", map[string]string{"enabled": "false"})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true

	// 关闭且没有已存规则：改成启用/非零即拒绝
	w := putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":true,"points":10,"expire_days":0}]}`, nil)
	require.Contains(t, w.Body.String(), `"success":false`)
	require.Contains(t, w.Body.String(), "未开放注册")
	var count int64
	require.NoError(t, model.DB.Model(&model.Option{}).Count(&count).Error)
	require.Zero(t, count, "被拒绝的保存不得写库")

	// 关闭但提交已存储的相同值：接受
	w = putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":false,"points":0,"expire_days":0}]}`, nil)
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())

	// 关闭且有存量规则：改值拒绝，原值保留
	require.NoError(t, model.UpdateOption("points_setting.register_rewards",
		`[{"method":"oidc","enabled":true,"points":66,"expire_days":9}]`))
	w = putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":true,"points":67,"expire_days":9}]}`, nil)
	require.Contains(t, w.Body.String(), `"success":false`)
	rule, ok := operation_setting.GetRegisterPointsReward("oidc")
	require.True(t, ok)
	require.Equal(t, 66, rule.Points, "关闭方式的存量规则必须保留")

	// 全局注册关闭时所有方式都不可改
	common.RegisterEnabled = false
	require.NoError(t, model.UpdateOption("points_setting.register_rewards",
		`[{"method":"oidc","enabled":true,"points":66,"expire_days":9}]`))
	w = putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":true,"points":70,"expire_days":9}]}`, nil)
	require.Contains(t, w.Body.String(), `"success":false`)
}

func TestRegistrationRewards_PUTAllowedClosedRuleDisableAndNoop(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{
		"register_rewards": `[{"method":"oidc","enabled":true,"points":66,"expire_days":9}]`,
	})
	snapshotPointsAdminConfig(t, "oidc", map[string]string{"enabled": "false"})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true

	// 关闭方式禁止启用/改值
	w := putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":true,"points":67,"expire_days":9}]}`, nil)
	require.Contains(t, w.Body.String(), `"success":false`)
	w = putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":false,"points":67,"expire_days":9}]}`, nil)
	require.Contains(t, w.Body.String(), `"success":false`)

	// 与存量规则完全一致 no-op：接受
	w = putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":true,"points":66,"expire_days":9}]}`, nil)
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())

	// 关闭方式允许把已启用的存量规则关掉，且保留原 points/expire
	w = putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":false,"points":66,"expire_days":9}]}`, nil)
	resp := decodePointsAdminRewards(t, w.Body.Bytes())
	require.True(t, resp.Success, w.Body.String())
	oidc := findRewardMethod(t, resp.Data.Methods, "oidc")
	require.Equal(t, pointsAdminRewardRule{Enabled: false, Points: 66, ExpireDays: 9}, oidc.Rule)

	var opt model.Option
	require.NoError(t, db.Where("`key` = ?", "points_setting.register_rewards").First(&opt).Error)
	var persisted []operation_setting.RegisterPointsReward
	require.NoError(t, common.UnmarshalJsonStr(opt.Value, &persisted))
	var persistedOIDC operation_setting.RegisterPointsReward
	for _, rule := range persisted {
		if rule.Method == "oidc" {
			persistedOIDC = rule
		}
	}
	require.Equal(t, operation_setting.RegisterPointsReward{
		Method: "oidc", Enabled: false, Points: 66, ExpireDays: 9,
	}, persistedOIDC)

	// 已关闭的存量规则：再次启用、改积分、清零都拒绝；相同 disabled 值可重复保存
	for _, body := range []string{
		`{"rules":[{"method":"oidc","enabled":true,"points":66,"expire_days":9}]}`,
		`{"rules":[{"method":"oidc","enabled":false,"points":67,"expire_days":9}]}`,
		`{"rules":[{"method":"oidc","enabled":false,"points":0,"expire_days":0}]}`,
	} {
		w = putJSON(t, UpdateRegistrationRewards, body, nil)
		require.Contains(t, w.Body.String(), `"success":false`, body)
	}
	w = putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":false,"points":66,"expire_days":9}]}`, nil)
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())

	// 全局注册关闭时同样允许关闭存量已启用规则
	common.RegisterEnabled = false
	require.NoError(t, model.UpdateOption("points_setting.register_rewards",
		`[{"method":"oidc","enabled":true,"points":66,"expire_days":9}]`))
	w = putJSON(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"oidc","enabled":false,"points":66,"expire_days":9}]}`, nil)
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())
}

func TestRegistrationRewards_PUTValidationErrors(t *testing.T) {
	setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{"register_rewards": "[]"})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true

	bad := []struct {
		body string
		want string
	}{
		{`{"rules":[{"method":"password","enabled":true,"points":10,"expire_days":0},{"method":"password","enabled":false,"points":0,"expire_days":0}]}`, "多条奖励规则"},
		{`{"rules":[{"method":"telegram","enabled":true,"points":10,"expire_days":0}]}`, "未知的注册方式"},
		{`{"rules":[{"method":"custom:999","enabled":true,"points":10,"expire_days":0}]}`, "未知的注册方式"},
		{`{"rules":[{"method":"password","enabled":true,"points":0,"expire_days":0}]}`, "积分必须大于 0"},
		{`{"rules":[{"method":"password","enabled":false,"points":-5,"expire_days":0}]}`, "不能为负"},
		{`{"rules":[{"method":"password","enabled":true,"points":10,"expire_days":-1}]}`, "有效期"},
		{`{"rules":[{"method":"password","enabled":true,"points":10,"expire_days":3651}]}`, "有效期"},
		{`{`, ""},
	}
	for _, b := range bad {
		w := putJSON(t, UpdateRegistrationRewards, b.body, nil)
		require.Contains(t, w.Body.String(), `"success":false`, b.body)
		if b.want != "" {
			require.Contains(t, w.Body.String(), b.want, b.body)
		}
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.Option{}).Count(&count).Error)
	require.Zero(t, count)
	require.Empty(t, operation_setting.GetPointsSetting().RegisterRewards)
}

func TestRegistrationRewards_UsesPersistedDBRulesOverStaleMemory(t *testing.T) {
	setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{"register_rewards": "[]"})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true
	common.GitHubOAuthEnabled = true
	common.LinuxDOOAuthEnabled = false

	// DB 是另一个副本刚写入的新规则；本副本内存随后被模拟成落后的旧规则。
	require.NoError(t, model.UpdateOption("points_setting.register_rewards", `[
		{"method":"password","enabled":true,"points":111,"expire_days":5},
		{"method":"github","enabled":true,"points":222,"expire_days":6},
		{"method":"linuxdo","enabled":true,"points":333,"expire_days":7}
	]`))
	staleRules := `[
		{"method":"password","enabled":false,"points":1,"expire_days":0},
		{"method":"linuxdo","enabled":false,"points":0,"expire_days":0}
	]`
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{
		"register_rewards": staleRules,
	})

	getResp := decodePointsAdminRewards(t, getPointsAdminHandler(t, GetRegistrationRewards).Body.Bytes())
	require.True(t, getResp.Success)
	require.Equal(t,
		pointsAdminRewardRule{Enabled: true, Points: 111, ExpireDays: 5},
		findRewardMethod(t, getResp.Data.Methods, "password").Rule)
	require.Equal(t,
		pointsAdminRewardRule{Enabled: true, Points: 333, ExpireDays: 7},
		findRewardMethod(t, getResp.Data.Methods, "linuxdo").Rule,
		"GET 必须读取 DB 规则，而不是落后副本内存")

	// 只保存开放中的 password/github；关闭的 linuxdo 必须沿用 DB 里的旧规则，
	// 不能被本副本的旧内存覆盖成 0。
	w := putJSON(t, UpdateRegistrationRewards, `{"rules":[
		{"method":"password","enabled":true,"points":111,"expire_days":5},
		{"method":"github","enabled":true,"points":444,"expire_days":6}
	]}`, nil)
	resp := decodePointsAdminRewards(t, w.Body.Bytes())
	require.True(t, resp.Success, w.Body.String())
	require.Equal(t,
		pointsAdminRewardRule{Enabled: true, Points: 444, ExpireDays: 6},
		findRewardMethod(t, resp.Data.Methods, "github").Rule)
	require.Equal(t,
		pointsAdminRewardRule{Enabled: true, Points: 333, ExpireDays: 7},
		findRewardMethod(t, resp.Data.Methods, "linuxdo").Rule,
		"关闭方式的 DB 规则必须保留")
}
