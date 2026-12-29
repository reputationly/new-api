package controller

import (
	"fmt"
	"net/http"
	"sort"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
)

// pointsAdminOptionKeys 是积分管理页允许读写的精确配置白名单。
// 通用 /api/option/ 仍为 RootAuth，这里只开放这 16 个键给管理员。
var pointsAdminOptionKeys = []string{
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

var pointsAdminOptionKeySet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(pointsAdminOptionKeys))
	for _, key := range pointsAdminOptionKeys {
		set[key] = struct{}{}
	}
	return set
}()

func pointsOptionAudit(c *gin.Context, key string) *model.OptionAudit {
	action, summary := "points_option_update", "修改积分管理配置"
	if key == "points_setting.register_rewards" {
		action, summary = "points_registration_rewards_update", "修改注册积分奖励规则"
	}
	return &model.OptionAudit{
		ActorID:   c.GetInt("id"),
		Username:  c.GetString("username"),
		Role:      c.GetInt("role"),
		IP:        c.ClientIP(),
		RequestID: c.GetString(common.RequestIdKey),
		Action:    action,
		Summary:   summary,
		AlwaysLog: true,
	}
}

func isAuditedPointsOptionKey(key string) bool {
	if key == "points_setting.register_rewards" {
		return true
	}
	_, ok := pointsAdminOptionKeySet[key]
	return ok
}

// GetPointsAdminOptions 返回积分管理页需要的配置项（只含白名单键）。
func GetPointsAdminOptions(c *gin.Context) {
	defaults := config.GlobalConfig.ExportAllConfigs()
	values := make(map[string]string, len(pointsAdminOptionKeys))
	for _, key := range pointsAdminOptionKeys {
		if value, ok := defaults[key]; ok {
			values[key] = value
		}
	}
	// 内存配置可能已加载；再以数据库为准覆盖（多副本下保存后刷新也能读到最新值）。
	common.OptionMapRWMutex.RLock()
	for _, key := range pointsAdminOptionKeys {
		if raw, ok := common.OptionMap[key]; ok {
			values[key] = common.Interface2String(raw)
		}
	}
	common.OptionMapRWMutex.RUnlock()
	if stored, err := model.AllOption(); err == nil {
		for _, option := range stored {
			if _, allowed := pointsAdminOptionKeySet[option.Key]; allowed {
				values[option.Key] = option.Value
			}
		}
	} else {
		common.SysLog("failed to load option values from database: " + err.Error())
	}

	options := make([]model.Option, 0, len(pointsAdminOptionKeys))
	for _, key := range pointsAdminOptionKeys {
		options = append(options, model.Option{Key: key, Value: values[key]})
	}
	common.ApiSuccess(c, options)
}

// UpdatePointsAdminOption 按单个配置项写入，仅允许白名单键。
func UpdatePointsAdminOption(c *gin.Context) {
	var option OptionUpdateRequest
	if err := common.DecodeJson(c.Request.Body, &option); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": "无效的参数",
		})
		return
	}
	if _, ok := pointsAdminOptionKeySet[option.Key]; !ok {
		common.ApiErrorMsg(c, "该配置项不允许通过积分管理接口修改")
		return
	}
	applyOptionUpdate(c, option)
}

type registrationRewardRule struct {
	Enabled    bool `json:"enabled"`
	Points     int  `json:"points"`
	ExpireDays int  `json:"expire_days"`
}

type registrationRewardMethod struct {
	Method     string                 `json:"method"`
	Name       string                 `json:"name"`
	Kind       string                 `json:"kind"`
	ProviderId int                    `json:"provider_id,omitempty"`
	Slug       string                 `json:"slug,omitempty"`
	Open       bool                   `json:"open"`
	Reason     string                 `json:"reason"`
	Rule       registrationRewardRule `json:"rule"`
}

type registrationRewardsResponse struct {
	RegisterEnabled bool                       `json:"register_enabled"`
	Methods         []registrationRewardMethod `json:"methods"`
}

type registerMethodState struct {
	method        string
	name          string
	kind          string
	providerId    int
	slug          string
	methodEnabled bool
}

func builtinRegisterMethodKind(method string) string {
	if method == operation_setting.RegisterMethodPassword {
		return "password"
	}
	return "builtin_oauth"
}

// collectRegisterMethods 返回全部当前注册方式（固定内置顺序 + 按 id 升序的自定义
// provider，包含已停用的 provider）。
func collectRegisterMethods() ([]registerMethodState, error) {
	builtins := operation_setting.BuiltinRegisterMethods()
	states := make([]registerMethodState, 0, len(builtins))
	for _, method := range builtins {
		states = append(states, registerMethodState{
			method:        method.Method,
			name:          method.Name,
			kind:          builtinRegisterMethodKind(method.Method),
			methodEnabled: operation_setting.BuiltinRegisterMethodEnabled(method.Method),
		})
	}
	providers, err := model.GetAllCustomOAuthProviders()
	if err != nil {
		return nil, err
	}
	for _, provider := range providers {
		states = append(states, registerMethodState{
			method:        operation_setting.CustomRegisterMethod(provider.Id),
			name:          provider.Name,
			kind:          "custom_oauth",
			providerId:    provider.Id,
			slug:          provider.Slug,
			methodEnabled: provider.Enabled,
		})
	}
	return states, nil
}

func registerMethodOpen(registerEnabled bool, state registerMethodState) bool {
	return registerEnabled && state.methodEnabled
}

func buildRegistrationRewardsResponse(
	states []registerMethodState,
	rules []operation_setting.RegisterPointsReward,
) registrationRewardsResponse {
	registerEnabled := common.RegisterEnabled
	methods := make([]registrationRewardMethod, 0, len(states))
	ruleByMethod := make(map[string]operation_setting.RegisterPointsReward, len(rules))
	for _, rule := range rules {
		ruleByMethod[rule.Method] = rule
	}
	for _, state := range states {
		open := registerMethodOpen(registerEnabled, state)
		reason := ""
		if !open {
			if !registerEnabled {
				reason = "global_disabled"
			} else {
				reason = "method_disabled"
			}
		}
		method := registrationRewardMethod{
			Method:     state.method,
			Name:       state.name,
			Kind:       state.kind,
			ProviderId: state.providerId,
			Slug:       state.slug,
			Open:       open,
			Reason:     reason,
		}
		if rule, ok := ruleByMethod[state.method]; ok {
			method.Rule = registrationRewardRule{
				Enabled:    rule.Enabled,
				Points:     rule.Points,
				ExpireDays: rule.ExpireDays,
			}
		}
		methods = append(methods, method)
	}
	// 开放的行排在前面，关闭的排在后面；同类保持内置顺序 / provider id 顺序。
	sort.SliceStable(methods, func(i, j int) bool {
		return methods[i].Open && !methods[j].Open
	})
	return registrationRewardsResponse{
		RegisterEnabled: registerEnabled,
		Methods:         methods,
	}
}

// GetRegistrationRewards 返回所有注册方式及其奖励规则。
func GetRegistrationRewards(c *gin.Context) {
	states, err := collectRegisterMethods()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	rules, err := model.GetStoredRegisterRewards()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, buildRegistrationRewardsResponse(states, rules))
}

type updateRegistrationRewardsRequest struct {
	Rules []operation_setting.RegisterPointsReward `json:"rules"`
}

// UpdateRegistrationRewards 保存按注册方式的奖励规则。
//
// 只有当前开放的注册方式允许修改；关闭方式沿用已存规则（提交相同值可接受）。
// 保存后为每个当前方式写入显式条目（不存在则用停用/0 默认值），并丢弃已不在
// 当前方式列表中的规则（例如已删除的自定义 provider）。
func UpdateRegistrationRewards(c *gin.Context) {
	var req updateRegistrationRewardsRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "无效的参数")
		return
	}
	states, err := collectRegisterMethods()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	stateByMethod := make(map[string]registerMethodState, len(states))
	for _, state := range states {
		stateByMethod[state.method] = state
	}
	storedRules, err := model.GetStoredRegisterRewards()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	stored := make(map[string]operation_setting.RegisterPointsReward)
	for _, rule := range storedRules {
		stored[rule.Method] = rule
	}

	submitted := make(map[string]operation_setting.RegisterPointsReward, len(req.Rules))
	for _, rule := range req.Rules {
		if _, exists := submitted[rule.Method]; exists {
			common.ApiErrorMsg(c, fmt.Sprintf("注册方式 %s 提交了多条奖励规则", rule.Method))
			return
		}
		if _, ok := stateByMethod[rule.Method]; !ok {
			common.ApiErrorMsg(c, fmt.Sprintf("未知的注册方式：%s", rule.Method))
			return
		}
		if err := operation_setting.ValidateRegisterPointsReward(rule); err != nil {
			common.ApiErrorMsg(c, err.Error())
			return
		}
		submitted[rule.Method] = rule
	}

	registerEnabled := common.RegisterEnabled
	for method, rule := range submitted {
		state := stateByMethod[method]
		if registerMethodOpen(registerEnabled, state) {
			continue
		}
		existing, ok := stored[method]
		if !ok {
			existing = operation_setting.RegisterPointsReward{Method: method}
		}
		if sameRegisterRewardValues(existing, rule) {
			continue
		}
		// 关闭方式允许把已启用的存量奖励关掉，但必须保持原 points/expire 不变。
		if existing.Enabled && !rule.Enabled &&
			existing.Points == rule.Points && existing.ExpireDays == rule.ExpireDays {
			continue
		}
		if rule.Enabled && !existing.Enabled {
			common.ApiErrorMsg(c, fmt.Sprintf("%s 当前未开放注册，开放后才能启用奖励", state.name))
		} else {
			common.ApiErrorMsg(c, fmt.Sprintf("%s 当前未开放注册，仅可关闭已启用的奖励或保持不变", state.name))
		}
		return
	}

	newRules := make([]operation_setting.RegisterPointsReward, 0, len(states))
	for _, state := range states {
		if rule, ok := submitted[state.method]; ok {
			rule.Method = state.method
			newRules = append(newRules, rule)
			continue
		}
		if rule, ok := stored[state.method]; ok {
			rule.Method = state.method
			newRules = append(newRules, rule)
			continue
		}
		newRules = append(newRules, operation_setting.RegisterPointsReward{Method: state.method})
	}

	data, err := common.Marshal(newRules)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.UpdateOptionWithAudit(
		"points_setting.register_rewards",
		string(data),
		pointsOptionAudit(c, "points_setting.register_rewards"),
	); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, buildRegistrationRewardsResponse(states, newRules))
}

func sameRegisterRewardValues(a, b operation_setting.RegisterPointsReward) bool {
	return a.Enabled == b.Enabled && a.Points == b.Points && a.ExpireDays == b.ExpireDays
}
