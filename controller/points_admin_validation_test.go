package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func pointsOptionValidationHandlers() []struct {
	name    string
	handler gin.HandlerFunc
} {
	return []struct {
		name    string
		handler gin.HandlerFunc
	}{
		{"admin", UpdatePointsAdminOption},
		{"root", UpdateOption},
	}
}

func TestPointsOptions_StrictValidationRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"bool yes", `{"key":"checkin_setting.enabled","value":"yes"}`, "true 或 false"},
		{"bool uppercase", `{"key":"points_setting.enabled","value":"TRUE"}`, "true 或 false"},
		{"bool number", `{"key":"points_setting.require_kyc","value":1}`, "true 或 false"},
		{"bool blank", `{"key":"points_setting.enabled","value":" "}`, "true 或 false"},
		{"bool junk", `{"key":"points_setting.require_kyc","value":"not-bool"}`, "true 或 false"},

		{"quota per point abc", `{"key":"points_setting.quota_per_point","value":"abc"}`, "有限数字"},
		{"quota per point negative", `{"key":"points_setting.quota_per_point","value":"-5"}`, "有限数字"},
		{"quota per point negative decimal", `{"key":"points_setting.quota_per_point","value":"-0.1"}`, "有限数字"},
		{"quota per point NaN", `{"key":"points_setting.quota_per_point","value":"NaN"}`, "有限数字"},
		{"quota per point Inf", `{"key":"points_setting.quota_per_point","value":"Inf"}`, "有限数字"},
		{"quota per point overflow", `{"key":"points_setting.quota_per_point","value":"1e999"}`, "有限数字"},
		{"quota per point hex", `{"key":"points_setting.quota_per_point","value":"0x10"}`, "有限数字"},
		{"quota per point underscore", `{"key":"points_setting.quota_per_point","value":"1_000"}`, "有限数字"},
		{"quota per point empty", `{"key":"points_setting.quota_per_point","value":""}`, "有限数字"},

		{"min quota junk", `{"key":"checkin_setting.min_quota","value":"abc"}`, "非负整数"},
		{"min quota float", `{"key":"checkin_setting.min_quota","value":"1.5"}`, "非负整数"},
		{"max quota negative", `{"key":"checkin_setting.max_quota","value":"-1"}`, "非负整数"},
		{"min points NaN", `{"key":"checkin_setting.min_points","value":"NaN"}`, "非负整数"},
		{"max points exponent", `{"key":"checkin_setting.max_points","value":"1e2"}`, "非负整数"},
		{"kyc verified negative", `{"key":"points_setting.kyc_verified_points","value":"-1"}`, "非负整数"},
		{"kyc inviter negative", `{"key":"points_setting.kyc_inviter_points","value":"-1"}`, "非负整数"},
		{"kyc inviter float", `{"key":"points_setting.kyc_inviter_points","value":"1.0"}`, "非负整数"},
		{"kyc verified plus sign", `{"key":"points_setting.kyc_verified_points","value":"+5"}`, "非负整数"},
		{"kyc verified Inf", `{"key":"points_setting.kyc_verified_points","value":"Inf"}`, "非负整数"},
		{"expire weeks overflow", `{"key":"checkin_setting.points_expire_weeks","value":"53"}`, "积分有效期"},
		{"expire weeks negative", `{"key":"checkin_setting.points_expire_weeks","value":"-1"}`, "积分有效期"},
		{"expire weeks float", `{"key":"checkin_setting.points_expire_weeks","value":"1.5"}`, "积分有效期"},
		{"expire days overflow", `{"key":"points_setting.kyc_verified_expire_days","value":"3651"}`, "积分有效期"},
		{"expire days negative", `{"key":"points_setting.kyc_inviter_expire_days","value":"-1"}`, "积分有效期"},
		{"expire days junk", `{"key":"points_setting.kyc_verified_expire_days","value":"abc"}`, "积分有效期"},

		{"channels junk", `{"key":"points_setting.enabled_channels","value":"not-json"}`, "渠道"},
		{"channels object", `{"key":"points_setting.enabled_channels","value":"{}"}`, "渠道"},
		{"channels number", `{"key":"points_setting.enabled_channels","value":"123"}`, "渠道"},
		{"channels null", `{"key":"points_setting.enabled_channels","value":"null"}`, "渠道"},
		{"channels string", `{"key":"points_setting.enabled_channels","value":"\"abc\""}`, "渠道"},
		{"channels zero", `{"key":"points_setting.enabled_channels","value":"[0]"}`, "渠道"},
		{"channels negative", `{"key":"points_setting.enabled_channels","value":"[-1,2]"}`, "渠道"},
		{"channels float", `{"key":"points_setting.enabled_channels","value":"[1.5]"}`, "渠道"},
		{"channels numeric string", `{"key":"points_setting.enabled_channels","value":"[\"1\"]"}`, "渠道"},
		{"channels mixed", `{"key":"points_setting.enabled_channels","value":"[1,0]"}`, "渠道"},
		{"channels empty", `{"key":"points_setting.enabled_channels","value":""}`, "渠道"},

		{"min quota greater than max", `{"key":"checkin_setting.min_quota","value":"10001"}`, "签到最小额度不能大于最大额度（当前最大额度为 10000）"},
		{"max quota less than min", `{"key":"checkin_setting.max_quota","value":"999"}`, "签到最大额度不能小于最小额度（当前最小额度为 1000）"},
		{"min points greater than max", `{"key":"checkin_setting.min_points","value":"1"}`, "签到最小积分不能大于最大积分（当前最大积分为 0）"},
		{"channels unclosed", `{"key":"points_setting.enabled_channels","value":"[1,2"}`, "渠道"},
	}
	for _, handlerCase := range pointsOptionValidationHandlers() {
		t.Run(handlerCase.name, func(t *testing.T) {
			db := setupPointsAdminAPIDB(t)
			snapshotPointsAdminConfig(t, "points_setting", map[string]string{"enabled": "false"})
			snapshotPointsAdminConfig(t, "checkin_setting", map[string]string{
				"min_quota": "1000", "max_quota": "10000", "min_points": "0", "max_points": "0",
			})
			backupPointsAdminGlobalFlags(t)
			beforePoints, err := config.ConfigToMap(config.GlobalConfig.Get("points_setting"))
			require.NoError(t, err)
			beforeCheckin, err := config.ConfigToMap(config.GlobalConfig.Get("checkin_setting"))
			require.NoError(t, err)

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					w := putJSON(t, handlerCase.handler, tc.body, map[string]int{"id": 7})
					require.Contains(t, w.Body.String(), `"success":false`, tc.body)
					require.Contains(t, w.Body.String(), tc.want, tc.body)
				})
			}

			var count int64
			require.NoError(t, db.Model(&model.Option{}).Count(&count).Error)
			require.Zero(t, count, "被拒绝的写入不得落库")
			afterPoints, err := config.ConfigToMap(config.GlobalConfig.Get("points_setting"))
			require.NoError(t, err)
			afterCheckin, err := config.ConfigToMap(config.GlobalConfig.Get("checkin_setting"))
			require.NoError(t, err)
			require.Equal(t, beforePoints, afterPoints, "被拒绝的写入不得改动积分配置快照")
			require.Equal(t, beforeCheckin, afterCheckin, "被拒绝的写入不得改动签到配置快照")
			require.Empty(t, common.OptionMap)
		})
	}
}

func TestCheckinRangeValidationUsesPersistedCounterpart(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", nil)
	snapshotPointsAdminConfig(t, "checkin_setting", map[string]string{
		"min_quota": "1000", "max_quota": "10000", "min_points": "5", "max_points": "10",
	})
	backupPointsAdminGlobalFlags(t)
	require.NoError(t, db.Create(&model.Option{Key: "checkin_setting.max_quota", Value: "20000"}).Error)
	require.NoError(t, db.Create(&model.Option{Key: "checkin_setting.min_points", Value: "7"}).Error)

	// 持久化的 max_quota=20000 覆盖旧快照 10000，min_quota=15000 应被接受
	w := putJSON(t, UpdatePointsAdminOption,
		`{"key":"checkin_setting.min_quota","value":"15000"}`, map[string]int{"id": 7})
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())
	require.Equal(t, "15000", optionValueFromDB(t, "checkin_setting.min_quota"))

	// min_quota 已持久化 15000，max_quota=12000 被拒绝
	w = putJSON(t, UpdatePointsAdminOption,
		`{"key":"checkin_setting.max_quota","value":"12000"}`, map[string]int{"id": 7})
	require.Contains(t, w.Body.String(), `"success":false`)
	require.Contains(t, w.Body.String(), "当前最小额度为 15000")

	// 持久化的 min_points=7 覆盖快照 5，max_points=6 被拒绝
	w = putJSON(t, UpdatePointsAdminOption,
		`{"key":"checkin_setting.max_points","value":"6"}`, map[string]int{"id": 7})
	require.Contains(t, w.Body.String(), `"success":false`)
	require.Contains(t, w.Body.String(), "当前最小积分为 7")

	// 等于当前最小值的边界写入成功
	w = putJSON(t, UpdatePointsAdminOption,
		`{"key":"checkin_setting.max_points","value":"7"}`, map[string]int{"id": 7})
	require.Contains(t, w.Body.String(), `"success":true`, w.Body.String())

	// root 入口使用同一校验：持久化 max_quota=20000
	w = putJSON(t, UpdateOption,
		`{"key":"checkin_setting.min_quota","value":"20001"}`, map[string]int{"id": 7})
	require.Contains(t, w.Body.String(), `"success":false`)
	require.Contains(t, w.Body.String(), "当前最大额度为 20000")
}

func TestPointsOptions_StrictValidationNormalizesValidValues(t *testing.T) {
	cases := []struct {
		key        string
		body       string
		wantStored string
	}{
		{"checkin_setting.enabled", `{"key":"checkin_setting.enabled","value":" true "}`, "true"},
		{"points_setting.require_kyc", `{"key":"points_setting.require_kyc","value":"  false "}`, "false"},
		{"points_setting.enabled", `{"key":"points_setting.enabled","value":true}`, "true"},
		{"checkin_setting.max_quota", `{"key":"checkin_setting.max_quota","value":" 20000 "}`, "20000"},
		{"checkin_setting.min_quota", `{"key":"checkin_setting.min_quota","value":"20000"}`, "20000"},
		{"checkin_setting.max_points", `{"key":"checkin_setting.max_points","value":10}`, "10"},
		{"checkin_setting.min_points", `{"key":"checkin_setting.min_points","value":" 5 "}`, "5"},
		{"checkin_setting.min_points", `{"key":"checkin_setting.min_points","value":"10"}`, "10"},
		{"checkin_setting.points_expire_weeks", `{"key":"checkin_setting.points_expire_weeks","value":" 52 "}`, "52"},
		{"points_setting.quota_per_point", `{"key":"points_setting.quota_per_point","value":" 12.50 "}`, "12.5"},
		{"points_setting.quota_per_point", `{"key":"points_setting.quota_per_point","value":"1e2"}`, "100"},
		{"points_setting.quota_per_point", `{"key":"points_setting.quota_per_point","value":0}`, "0"},
		{"points_setting.kyc_verified_points", `{"key":"points_setting.kyc_verified_points","value":" 007 "}`, "7"},
		{"points_setting.kyc_inviter_points", `{"key":"points_setting.kyc_inviter_points","value":0}`, "0"},
		{"points_setting.kyc_verified_expire_days", `{"key":"points_setting.kyc_verified_expire_days","value":" 3650 "}`, "3650"},
		{"points_setting.kyc_inviter_expire_days", `{"key":"points_setting.kyc_inviter_expire_days","value":0}`, "0"},
		{"points_setting.enabled_channels", `{"key":"points_setting.enabled_channels","value":"[]"}`, "[]"},
		{"points_setting.enabled_channels", `{"key":"points_setting.enabled_channels","value":" [1, 2, 3] "}`, "[1,2,3]"},
		{"points_setting.enabled_channels", `{"key":"points_setting.enabled_channels","value":[4, 5, 6]}`, "[4,5,6]"},
	}
	for _, handlerCase := range pointsOptionValidationHandlers() {
		t.Run(handlerCase.name, func(t *testing.T) {
			db := setupPointsAdminAPIDB(t)
			snapshotPointsAdminConfig(t, "points_setting", map[string]string{"enabled": "false", "require_kyc": "true"})
			snapshotPointsAdminConfig(t, "checkin_setting", map[string]string{
				"min_quota": "1000", "max_quota": "10000", "min_points": "0", "max_points": "0",
			})
			backupPointsAdminGlobalFlags(t)

			for _, tc := range cases {
				w := putJSON(t, handlerCase.handler, tc.body, map[string]int{"id": 7})
				require.Contains(t, w.Body.String(), `"success":true`, "%s: %s", tc.key, w.Body.String())
				var opt model.Option
				require.NoError(t, db.Where("`key` = ?", tc.key).First(&opt).Error)
				require.Equal(t, tc.wantStored, opt.Value, tc.key)
				require.Equal(t, tc.wantStored, common.OptionMap[tc.key], tc.key)
			}

			checkin := operation_setting.GetCheckinSetting()
			require.True(t, checkin.Enabled)
			require.Equal(t, 20000, checkin.MaxQuota)
			require.Equal(t, 20000, checkin.MinQuota)
			require.Equal(t, 10, checkin.MaxPoints)
			require.Equal(t, 10, checkin.MinPoints)
			require.Equal(t, 52, checkin.PointsExpireWeeks)

			points := operation_setting.GetPointsSetting()
			require.True(t, points.Enabled)
			require.False(t, points.RequireKyc)
			require.Equal(t, 0.0, points.QuotaPerPoint)
			require.Equal(t, 7, points.KycVerifiedPoints)
			require.Equal(t, 0, points.KycInviterPoints)
			require.Equal(t, 3650, points.KycVerifiedExpireDays)
			require.Equal(t, 0, points.KycInviterExpireDays)
			require.Equal(t, []int{4, 5, 6}, points.EnabledChannels)
		})
	}
}
