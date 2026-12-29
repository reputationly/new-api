package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func callPointsOptionWithActor(
	t *testing.T,
	handler gin.HandlerFunc,
	body string,
) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("id", 77)
	c.Set("username", "points-admin")
	c.Set("role", common.RoleAdminUser)
	c.Set(common.RequestIdKey, "req-points-1")
	c.Request = httptest.NewRequest(http.MethodPut, "/x", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Request.RemoteAddr = "203.0.113.9:4321"
	handler(c)
	return w
}

type decodedOptionAudit struct {
	AdminInfo struct {
		Action        string `json:"action"`
		AdminID       int    `json:"admin_id"`
		AdminUsername string `json:"admin_username"`
		AdminRole     int    `json:"admin_role"`
		OperatorIP    string `json:"operator_ip"`
		TotalChanges  int    `json:"total_changes"`
		Changes       []struct {
			Key          string `json:"key"`
			Before       any    `json:"before"`
			After        any    `json:"after"`
			BeforeExists bool   `json:"before_exists"`
			AfterExists  bool   `json:"after_exists"`
		} `json:"changes"`
	} `json:"admin_info"`
}

func decodeOptionAudit(t *testing.T, log model.Log) decodedOptionAudit {
	t.Helper()
	var decoded decodedOptionAudit
	require.NoError(t, common.UnmarshalJsonStr(log.Other, &decoded), log.Other)
	return decoded
}

func requireAuditActor(t *testing.T, log model.Log) {
	t.Helper()
	require.Equal(t, model.LogTypeManage, log.Type)
	require.Equal(t, 77, log.UserId)
	require.Equal(t, "points-admin", log.Username)
	require.Equal(t, "203.0.113.9", log.Ip)
	require.Equal(t, "req-points-1", log.RequestId)
}

func TestPointsAdminOptionWriteAuditsManageLog(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", nil)
	snapshotPointsAdminConfig(t, "checkin_setting", nil)
	backupPointsAdminGlobalFlags(t)

	// 校验失败：不落库、不写审计
	w := callPointsOptionWithActor(t, UpdatePointsAdminOption,
		`{"key":"points_setting.quota_per_point","value":"abc"}`)
	require.Contains(t, w.Body.String(), `"success":false`)
	var optionCount, logCount int64
	require.NoError(t, db.Model(&model.Option{}).Count(&optionCount).Error)
	require.NoError(t, db.Model(&model.Log{}).Where("type = ?", model.LogTypeManage).Count(&logCount).Error)
	require.Zero(t, optionCount)
	require.Zero(t, logCount)
	require.Zero(t, operation_setting.GetPointsSetting().QuotaPerPoint)

	require.NoError(t, db.Create(&model.Option{Key: "points_setting.quota_per_point", Value: "12.5"}).Error)
	w = callPointsOptionWithActor(t, UpdatePointsAdminOption,
		`{"key":"points_setting.quota_per_point","value":" 25 "}`)
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())
	require.Equal(t, "25", optionValueFromDB(t, "points_setting.quota_per_point"))
	require.Equal(t, 25.0, operation_setting.GetPointsSetting().QuotaPerPoint)

	var logs []model.Log
	require.NoError(t, db.Where("type = ?", model.LogTypeManage).Find(&logs).Error)
	require.Len(t, logs, 1)
	log := logs[0]
	requireAuditActor(t, log)
	require.Contains(t, log.Content, "修改积分管理配置")
	require.Contains(t, log.Content, "1 项变更")
	audit := decodeOptionAudit(t, log)
	require.Equal(t, "points_option_update", audit.AdminInfo.Action)
	require.Equal(t, 77, audit.AdminInfo.AdminID)
	require.Equal(t, "points-admin", audit.AdminInfo.AdminUsername)
	require.Equal(t, common.RoleAdminUser, audit.AdminInfo.AdminRole)
	require.Equal(t, "203.0.113.9", audit.AdminInfo.OperatorIP)
	require.Equal(t, 1, audit.AdminInfo.TotalChanges)
	require.Len(t, audit.AdminInfo.Changes, 1)
	change := audit.AdminInfo.Changes[0]
	require.Equal(t, "points_setting.quota_per_point", change.Key)
	require.Equal(t, 12.5, change.Before)
	require.Equal(t, 25.0, change.After)
	require.True(t, change.BeforeExists)
	require.True(t, change.AfterExists)

	// 相同值再次保存也算一次成功写入：仍产生审计记录（before=after）
	w = callPointsOptionWithActor(t, UpdatePointsAdminOption,
		`{"key":"points_setting.quota_per_point","value":"25"}`)
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())
	require.NoError(t, db.Where("type = ?", model.LogTypeManage).Order("id").Find(&logs).Error)
	require.Len(t, logs, 2)
	noopAudit := decodeOptionAudit(t, logs[1])
	require.Equal(t, "points_option_update", noopAudit.AdminInfo.Action)
	require.Equal(t, 25.0, noopAudit.AdminInfo.Changes[0].Before)
	require.Equal(t, 25.0, noopAudit.AdminInfo.Changes[0].After)

	// 再次校验失败：DB 与审计都不变
	w = callPointsOptionWithActor(t, UpdatePointsAdminOption,
		`{"key":"points_setting.quota_per_point","value":"NaN"}`)
	require.Contains(t, w.Body.String(), `"success":false`)
	require.Equal(t, "25", optionValueFromDB(t, "points_setting.quota_per_point"))
	require.NoError(t, db.Model(&model.Log{}).Where("type = ?", model.LogTypeManage).Count(&logCount).Error)
	require.EqualValues(t, 2, logCount)
}

func TestPointsAdminOptionAuditFailureRollsBackOptionWrite(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", nil)
	backupPointsAdminGlobalFlags(t)
	require.NoError(t, db.Migrator().DropTable(&model.Log{}))

	w := callPointsOptionWithActor(t, UpdatePointsAdminOption,
		`{"key":"points_setting.enabled","value":"true"}`)
	require.Contains(t, w.Body.String(), `"success":false`, w.Body.String())

	var count int64
	require.NoError(t, db.Model(&model.Option{}).
		Where("`key` = ?", "points_setting.enabled").Count(&count).Error)
	require.Zero(t, count, "审计写入失败时配置写入必须随事务回滚")
	require.False(t, operation_setting.GetPointsSetting().Enabled)
}

func TestRegistrationRewardsSaveAuditsManageLog(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	oldRules := `[{"method":"password","enabled":false,"points":0,"expire_days":0}]`
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{"register_rewards": oldRules})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	require.NoError(t, db.Create(&model.Option{
		Key: "points_setting.register_rewards", Value: oldRules,
	}).Error)

	w := callPointsOptionWithActor(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"password","enabled":true,"points":50,"expire_days":7}]}`)
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())

	var logs []model.Log
	require.NoError(t, db.Where("type = ?", model.LogTypeManage).Find(&logs).Error)
	require.Len(t, logs, 1)
	log := logs[0]
	requireAuditActor(t, log)
	require.Contains(t, log.Content, "修改注册积分奖励规则")
	require.Contains(t, log.Content, "1 项变更")
	audit := decodeOptionAudit(t, log)
	require.Equal(t, "points_registration_rewards_update", audit.AdminInfo.Action)
	require.Equal(t, 1, audit.AdminInfo.TotalChanges)
	require.Len(t, audit.AdminInfo.Changes, 1)
	change := audit.AdminInfo.Changes[0]
	require.Equal(t, "points_setting.register_rewards", change.Key)
	require.True(t, change.BeforeExists)
	require.True(t, change.AfterExists)
	beforeRules, ok := change.Before.([]any)
	require.True(t, ok, "before 应为规则数组：%#v", change.Before)
	require.Len(t, beforeRules, 1)
	afterRules, ok := change.After.([]any)
	require.True(t, ok, "after 应为规则数组：%#v", change.After)
	require.Len(t, afterRules, 6)
	firstAfter, ok := afterRules[0].(map[string]any)
	require.True(t, ok, "%#v", afterRules[0])
	require.Equal(t, "password", firstAfter["method"])
	require.Equal(t, true, firstAfter["enabled"])
	require.EqualValues(t, 50, firstAfter["points"])
	require.EqualValues(t, 7, firstAfter["expire_days"])

	storedBeforeInvalid := optionValueFromDB(t, "points_setting.register_rewards")
	w = callPointsOptionWithActor(t, UpdateRegistrationRewards,
		`{"rules":[{"method":"password","enabled":true,"points":0,"expire_days":0}]}`)
	require.Contains(t, w.Body.String(), `"success":false`)
	require.Equal(t, storedBeforeInvalid, optionValueFromDB(t, "points_setting.register_rewards"))
	var logCount int64
	require.NoError(t, db.Model(&model.Log{}).Where("type = ?", model.LogTypeManage).Count(&logCount).Error)
	require.EqualValues(t, 1, logCount)
}

func TestRootOptionWritesAuditPointsKeysOnly(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", nil)
	snapshotPointsAdminConfig(t, "checkin_setting", nil)
	backupPointsAdminGlobalFlags(t)
	require.NoError(t, db.Create(&model.Option{Key: "checkin_setting.enabled", Value: "false"}).Error)

	w := callPointsOptionWithActor(t, UpdateOption,
		`{"key":"checkin_setting.enabled","value":" true "}`)
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())
	require.Equal(t, "true", optionValueFromDB(t, "checkin_setting.enabled"))
	require.True(t, operation_setting.GetCheckinSetting().Enabled)

	var logs []model.Log
	require.NoError(t, db.Where("type = ?", model.LogTypeManage).Order("id").Find(&logs).Error)
	require.Len(t, logs, 1)
	requireAuditActor(t, logs[0])
	require.Contains(t, logs[0].Content, "修改积分管理配置")
	audit := decodeOptionAudit(t, logs[0])
	require.Equal(t, "points_option_update", audit.AdminInfo.Action)
	require.Equal(t, "checkin_setting.enabled", audit.AdminInfo.Changes[0].Key)
	require.Equal(t, false, audit.AdminInfo.Changes[0].Before)
	require.Equal(t, true, audit.AdminInfo.Changes[0].After)

	rulesJSON := `[{"method":"password","enabled":false,"points":0,"expire_days":0}]`
	payload, err := common.Marshal(map[string]any{
		"key": "points_setting.register_rewards", "value": rulesJSON,
	})
	require.NoError(t, err)
	w = callPointsOptionWithActor(t, UpdateOption, string(payload))
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())
	require.NoError(t, db.Where("type = ?", model.LogTypeManage).Order("id").Find(&logs).Error)
	require.Len(t, logs, 2)
	require.Equal(t, "points_registration_rewards_update", decodeOptionAudit(t, logs[1]).AdminInfo.Action)

	// 非 16 个管理键、也非 register_rewards 的 key 不产生审计日志
	w = callPointsOptionWithActor(t, UpdateOption,
		`{"key":"points_setting.new_user_expire_days","value":"30"}`)
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())
	var logCount int64
	require.NoError(t, db.Model(&model.Log{}).Where("type = ?", model.LogTypeManage).Count(&logCount).Error)
	require.EqualValues(t, 2, logCount)
	require.Equal(t, "30", optionValueFromDB(t, "points_setting.new_user_expire_days"))
}
