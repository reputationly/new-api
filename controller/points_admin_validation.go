package controller

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"
)

var pointsOptionValueLabels = map[string]string{
	"checkin_setting.min_quota":          "签到最小额度",
	"checkin_setting.max_quota":          "签到最大额度",
	"checkin_setting.min_points":         "签到最小积分",
	"checkin_setting.max_points":         "签到最大积分",
	"points_setting.kyc_verified_points": "实名通过赠送积分",
	"points_setting.kyc_inviter_points":  "邀请人实名赠送积分",
}

func parseStrictBoolValue(raw string) (bool, error) {
	switch strings.TrimSpace(raw) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errors.New("必须是 true 或 false")
	}
}

func parseStrictNonNegativeIntValue(raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("必须是非负整数")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, errors.New("必须是非负整数")
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, errors.New("必须是非负整数")
	}
	return n, nil
}

func parseStrictNonNegativeFloatValue(raw string) (float64, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "_xX") {
		return 0, errors.New("必须是大于等于 0 的有限数字")
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0, errors.New("必须是大于等于 0 的有限数字")
	}
	if f == 0 {
		f = 0 // normalize -0
	}
	return f, nil
}

func parseEnabledChannelIDs(raw string) ([]int, error) {
	s := strings.TrimSpace(raw)
	if s == "" || !strings.HasPrefix(s, "[") {
		return nil, errors.New("必须是渠道 ID 正整数 JSON 数组")
	}
	ids := []int{}
	if err := common.UnmarshalJsonStr(s, &ids); err != nil {
		return nil, errors.New("必须是合法的渠道 ID 正整数 JSON 数组")
	}
	if ids == nil {
		ids = []int{}
	}
	for _, id := range ids {
		if id <= 0 {
			return nil, errors.New("中的渠道 ID 必须是正整数")
		}
	}
	return ids, nil
}

func currentCheckinBound(key string, snapshotValue int) (int, error) {
	raw, ok, err := model.GetOptionValueFromDatabase(key)
	if err != nil {
		return 0, fmt.Errorf("读取当前签到配置失败：%w", err)
	}
	if !ok {
		return snapshotValue, nil
	}
	parsed, err := parseStrictNonNegativeIntValue(raw)
	if err != nil {
		return 0, fmt.Errorf("当前 %s 持久化值不是合法非负整数", key)
	}
	return parsed, nil
}

func validateCheckinBoundConsistency(key string, value int) error {
	switch key {
	case "checkin_setting.min_quota":
		maxValue, err := currentCheckinBound("checkin_setting.max_quota", operation_setting.GetCheckinSetting().MaxQuota)
		if err != nil {
			return err
		}
		if value > maxValue {
			return fmt.Errorf("签到最小额度不能大于最大额度（当前最大额度为 %d）", maxValue)
		}
	case "checkin_setting.max_quota":
		minValue, err := currentCheckinBound("checkin_setting.min_quota", operation_setting.GetCheckinSetting().MinQuota)
		if err != nil {
			return err
		}
		if value < minValue {
			return fmt.Errorf("签到最大额度不能小于最小额度（当前最小额度为 %d）", minValue)
		}
	case "checkin_setting.min_points":
		maxValue, err := currentCheckinBound("checkin_setting.max_points", operation_setting.GetCheckinSetting().MaxPoints)
		if err != nil {
			return err
		}
		if value > maxValue {
			return fmt.Errorf("签到最小积分不能大于最大积分（当前最大积分为 %d）", maxValue)
		}
	case "checkin_setting.max_points":
		minValue, err := currentCheckinBound("checkin_setting.min_points", operation_setting.GetCheckinSetting().MinPoints)
		if err != nil {
			return err
		}
		if value < minValue {
			return fmt.Errorf("签到最大积分不能小于最小积分（当前最小积分为 %d）", minValue)
		}
	}
	return nil
}

// normalizePointsAdminOptionValue 对积分管理相关配置做严格校验并返回规范化后的值。
// handled=false 表示该键不在此函数处理范围（交给既有 switch 校验）。
func normalizePointsAdminOptionValue(key, raw string) (normalized string, handled bool, err error) {
	switch key {
	case "checkin_setting.enabled", "points_setting.enabled", "points_setting.require_kyc":
		parsed, parseErr := parseStrictBoolValue(raw)
		if parseErr != nil {
			return "", true, fmt.Errorf("%s 必须是 true 或 false", key)
		}
		return strconv.FormatBool(parsed), true, nil
	case "checkin_setting.min_quota", "checkin_setting.max_quota",
		"checkin_setting.min_points", "checkin_setting.max_points",
		"points_setting.kyc_verified_points", "points_setting.kyc_inviter_points":
		parsed, parseErr := parseStrictNonNegativeIntValue(raw)
		if parseErr != nil {
			return "", true, fmt.Errorf("%s必须是非负整数", pointsOptionValueLabels[key])
		}
		if checkErr := validateCheckinBoundConsistency(key, parsed); checkErr != nil {
			return "", true, checkErr
		}
		return strconv.Itoa(parsed), true, nil
	case "checkin_setting.points_expire_weeks":
		parsed, parseErr := parseStrictNonNegativeIntValue(raw)
		if parseErr != nil || parsed > operation_setting.MaxPointsExpireWeeks {
			return "", true, fmt.Errorf("积分有效期需是 0~%d 之间的整数（周，0 = 永不过期）", operation_setting.MaxPointsExpireWeeks)
		}
		return strconv.Itoa(parsed), true, nil
	case "points_setting.kyc_verified_expire_days",
		"points_setting.kyc_inviter_expire_days",
		"points_setting.new_user_expire_days":
		parsed, parseErr := parseStrictNonNegativeIntValue(raw)
		if parseErr != nil || parsed > operation_setting.MaxPointsExpireDays {
			return "", true, fmt.Errorf("积分有效期需是 0~%d 之间的整数（天，0 = 永不过期）", operation_setting.MaxPointsExpireDays)
		}
		return strconv.Itoa(parsed), true, nil
	case "points_setting.quota_per_point":
		parsed, parseErr := parseStrictNonNegativeFloatValue(raw)
		if parseErr != nil {
			return "", true, errors.New("points_setting.quota_per_point 必须是大于等于 0 的有限数字（0 = 自动）")
		}
		return strconv.FormatFloat(parsed, 'f', -1, 64), true, nil
	case "points_setting.enabled_channels":
		ids, parseErr := parseEnabledChannelIDs(raw)
		if parseErr != nil {
			return "", true, fmt.Errorf("points_setting.enabled_channels %s", parseErr.Error())
		}
		data, marshalErr := common.Marshal(ids)
		if marshalErr != nil {
			return "", true, marshalErr
		}
		return string(data), true, nil
	default:
		return raw, false, nil
	}
}
