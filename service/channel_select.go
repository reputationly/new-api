package service

import (
	"errors"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
)

type RetryParam struct {
	Ctx                  *gin.Context
	TokenGroup           string
	ModelName            string
	Retry                *int
	PreferredChannelID   int
	PreferredChannelUsed bool
	resetNextTry         bool
}

func (p *RetryParam) GetRetry() int {
	if p.Retry == nil {
		return 0
	}
	return *p.Retry
}

func (p *RetryParam) SetRetry(retry int) {
	p.Retry = &retry
}

func (p *RetryParam) IncreaseRetry() {
	if p.resetNextTry {
		p.resetNextTry = false
		return
	}
	if p.Retry == nil {
		p.Retry = new(int)
	}
	*p.Retry++
}

func (p *RetryParam) ResetRetryNextTry() {
	p.resetNextTry = true
}

// CacheGetRandomSatisfiedChannel tries to get a random channel that satisfies the requirements.
// 尝试获取一个满足要求的随机渠道。
//
// For "auto" tokenGroup with cross-group Retry enabled:
// 对于启用了跨分组重试的 "auto" tokenGroup：
//
//   - Each group will exhaust all its priorities before moving to the next group.
//     每个分组会用完所有优先级后才会切换到下一个分组。
//
//   - Uses ContextKeyAutoGroupIndex to track current group index.
//     使用 ContextKeyAutoGroupIndex 跟踪当前分组索引。
//
//   - Uses ContextKeyAutoGroupRetryIndex to track the global Retry count when current group started.
//     使用 ContextKeyAutoGroupRetryIndex 跟踪当前分组开始时的全局重试次数。
//
//   - priorityRetry = Retry - startRetryIndex, represents the priority level within current group.
//     priorityRetry = Retry - startRetryIndex，表示当前分组内的优先级级别。
//
//   - When GetRandomSatisfiedChannel returns nil (priorities exhausted), moves to next group.
//     当 GetRandomSatisfiedChannel 返回 nil（优先级用完）时，切换到下一个分组。
//
// Example flow (2 groups, each with 2 priorities, RetryTimes=3):
// 示例流程（2个分组，每个有2个优先级，RetryTimes=3）：
//
//	Retry=0: GroupA, priority0 (startRetryIndex=0, priorityRetry=0)
//	         分组A, 优先级0
//
//	Retry=1: GroupA, priority1 (startRetryIndex=0, priorityRetry=1)
//	         分组A, 优先级1
//
//	Retry=2: GroupA exhausted → GroupB, priority0 (startRetryIndex=2, priorityRetry=0)
//	         分组A用完 → 分组B, 优先级0
//
//	Retry=3: GroupB, priority1 (startRetryIndex=2, priorityRetry=1)
//	         分组B, 优先级1
//
// arkAssetChannelFilter 从 gin context 读素材库渠道过滤器（存在与否、类型不对都视为无）。
// service 包不 import arkassetlib（依赖方向约束），过滤器由 arkassetlib 以
// func(*model.Channel) bool 形态写入 context。
func arkAssetChannelFilter(c *gin.Context) func(*model.Channel) bool {
	if c == nil {
		return nil
	}
	v, ok := common.GetContextKey(c, constant.ContextKeyArkAssetChannelFilter)
	if !ok {
		return nil
	}
	if fn, ok := v.(func(*model.Channel) bool); ok {
		return fn
	}
	return nil
}

// preferPointsChannel 返回本次请求选路时是否应优先收窄到支持积分抵扣的渠道。
//
// 口径：
//   - 只有本次主资金源是钱包时才生效：wallet_only / wallet_first，以及
//     subscription_first 且没有可能付款的订阅/权益。订阅/套餐权益仍然优先——
//     有活跃订阅且可能为这个模型付款时保持普通选路。新式套餐没有老式额度时，
//     只有命中模型的套餐权益才阻止积分优先；没有权益覆盖的模型会落到钱包，
//     因此仍按积分优先选路。
//   - 积分总开关开启、渠道白名单非空（空白名单 = 所有渠道都支持积分，无需收窄）、
//     当前用户有积分。积分与会话计费偏好优先取请求上下文（TokenAuth 已写入）；
//     体验区 /pg 的 UserAuth 不写这些字段，缺失时回源 GetUserCache。
//     真正扣费时由 NewBillingSession 再校验。
//
// 这里只决定“优先”：分组内没有任何支持积分的渠道时由调用方回退普通选路。
func preferPointsChannel(c *gin.Context, tokenGroup, modelName string) bool {
	if c == nil {
		return false
	}
	if cached, ok := c.Get(string(constant.ContextKeyPreferPointsChannel)); ok {
		if preferred, ok := cached.(bool); ok {
			return preferred
		}
	}
	preferred := computePreferPointsChannel(c, tokenGroup, modelName)
	common.SetContextKey(c, constant.ContextKeyPreferPointsChannel, preferred)
	return preferred
}

func computePreferPointsChannel(c *gin.Context, tokenGroup, modelName string) bool {
	ps := operation_setting.GetPointsSetting()
	if !ps.Enabled || len(ps.EnabledChannels) == 0 {
		return false
	}
	if tokenGroup != "auto" && !operation_setting.IsPointsEnabledForGroup(tokenGroup) {
		return false
	}
	userId := common.GetContextKeyInt(c, constant.ContextKeyUserId)
	if userId <= 0 {
		return false
	}
	points, userSetting := userFundingContext(c, userId)
	if points <= 0 {
		return false
	}
	switch common.NormalizeBillingPreference(userSetting.BillingPreference) {
	case "subscription_only":
		return false
	case "subscription_first":
		hasBenefit, err := model.HasPotentialSubscriptionPayment(userId, modelName)
		if err != nil || hasBenefit {
			return false
		}
	}
	return true
}

// userFundingContext 读取选路所需的积分余额与计费偏好。TokenAuth 已把二者写入
// 请求上下文；体验区等 UserAuth 路径只设置了用户 ID，此时回源用户缓存补查。
func userFundingContext(c *gin.Context, userId int) (int, dto.UserSetting) {
	points, hasPoints := contextInt(c, constant.ContextKeyUserPoints)
	userSetting, hasSetting := common.GetContextKeyType[dto.UserSetting](c, constant.ContextKeyUserSetting)
	if hasPoints && hasSetting {
		return points, userSetting
	}
	userCache, err := model.GetUserCache(userId)
	if err != nil {
		return 0, dto.UserSetting{}
	}
	if !hasPoints {
		points = userCache.PointsBalance
	}
	if !hasSetting {
		userSetting = userCache.GetSetting()
	}
	return points, userSetting
}

func contextInt(c *gin.Context, key constant.ContextKey) (int, bool) {
	v, ok := c.Get(string(key))
	if !ok {
		return 0, false
	}
	n, ok := v.(int)
	return n, ok
}

func combineChannelFilters(base, extra func(*model.Channel) bool) func(*model.Channel) bool {
	if base == nil {
		return extra
	}
	return func(ch *model.Channel) bool {
		return base(ch) && extra(ch)
	}
}

func attemptedChannelIDs(c *gin.Context) map[int]bool {
	ids := make(map[int]bool)
	if c == nil {
		return ids
	}
	for _, raw := range c.GetStringSlice("use_channel") {
		id, err := strconv.Atoi(raw)
		if err == nil && id > 0 {
			ids[id] = true
		}
	}
	return ids
}

func CacheGetRandomSatisfiedChannel(param *RetryParam) (*model.Channel, string, error) {
	var channel *model.Channel
	var err error
	selectGroup := param.TokenGroup
	param.PreferredChannelUsed = false
	userGroup := common.GetContextKeyString(param.Ctx, constant.ContextKeyUserGroup)
	channelFilter := arkAssetChannelFilter(param.Ctx)
	preferPoints := preferPointsChannel(param.Ctx, param.TokenGroup, param.ModelName)
	usedChannelIDs := attemptedChannelIDs(param.Ctx)
	selectChannel := func(group string, retry int) (*model.Channel, bool, error) {
		applyPointsFilter := preferPoints && operation_setting.IsPointsEnabledForGroup(group)
		if !applyPointsFilter {
			return model.GetRandomSatisfiedChannelFilteredWithPreference(
				group, param.ModelName, retry, channelFilter, param.PreferredChannelID)
		}
		// 积分渠道优先，但不再反复试同一条：按最高剩余优先级选尚未试过的积分渠道。
		pointsFilter := combineChannelFilters(channelFilter, func(ch *model.Channel) bool {
			return operation_setting.IsPointsEnabledForChannel(ch.Id) && !usedChannelIDs[ch.Id]
		})
		ch, preferredUsed, selectErr := model.GetRandomSatisfiedChannelFilteredWithPreference(
			group, param.ModelName, 0, pointsFilter, param.PreferredChannelID)
		if selectErr != nil || ch != nil {
			return ch, preferredUsed, selectErr
		}
		// 积分渠道都已试过（或没有）：回退普通渠道，同样从最高优先级重新开始，
		// 并先排除已失败的渠道，避免在普通渠道上继续卡在同一个失败渠道。
		fallbackFilter := channelFilter
		if len(usedChannelIDs) > 0 {
			fallbackFilter = combineChannelFilters(channelFilter, func(ch *model.Channel) bool {
				return !usedChannelIDs[ch.Id]
			})
		}
		ch, preferredUsed, selectErr = model.GetRandomSatisfiedChannelFilteredWithPreference(
			group, param.ModelName, 0, fallbackFilter, param.PreferredChannelID)
		if selectErr != nil || ch != nil || len(usedChannelIDs) == 0 {
			return ch, preferredUsed, selectErr
		}
		// 该分组的所有候选渠道都已经试过：退回原有的重试层次语义，允许重新复用，
		// 不把可用性降到父提交之下。
		return model.GetRandomSatisfiedChannelFilteredWithPreference(
			group, param.ModelName, retry, channelFilter, param.PreferredChannelID)
	}

	if param.TokenGroup == "auto" {
		if len(setting.GetAutoGroups()) == 0 {
			return nil, selectGroup, errors.New("auto groups is not enabled")
		}
		autoGroups := GetUserAutoGroup(userGroup)

		// startGroupIndex: the group index to start searching from
		// startGroupIndex: 开始搜索的分组索引
		startGroupIndex := 0
		crossGroupRetry := common.GetContextKeyBool(param.Ctx, constant.ContextKeyTokenCrossGroupRetry)

		if lastGroupIndex, exists := common.GetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex); exists {
			if idx, ok := lastGroupIndex.(int); ok {
				startGroupIndex = idx
			}
		}

		for i := startGroupIndex; i < len(autoGroups); i++ {
			autoGroup := autoGroups[i]
			// Calculate priorityRetry for current group
			// 计算当前分组的 priorityRetry
			priorityRetry := param.GetRetry()
			// If moved to a new group, reset priorityRetry and update startRetryIndex
			// 如果切换到新分组，重置 priorityRetry 并更新 startRetryIndex
			if i > startGroupIndex {
				priorityRetry = 0
			}
			logger.LogDebug(param.Ctx, "Auto selecting group: %s, priorityRetry: %d", autoGroup, priorityRetry)

			var preferredUsed bool
			channel, preferredUsed, _ = selectChannel(autoGroup, priorityRetry)
			if channel == nil {
				param.PreferredChannelUsed = false
				// Current group has no available channel for this model, try next group
				// 当前分组没有该模型的可用渠道，尝试下一个分组
				logger.LogDebug(param.Ctx, "No available channel in group %s for model %s at priorityRetry %d, trying next group", autoGroup, param.ModelName, priorityRetry)
				// 重置状态以尝试下一个分组
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupRetryIndex, 0)
				// Reset retry counter so outer loop can continue for next group
				// 重置重试计数器，以便外层循环可以为下一个分组继续
				param.SetRetry(0)
				continue
			}
			param.PreferredChannelUsed = preferredUsed
			common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroup, autoGroup)
			selectGroup = autoGroup
			logger.LogDebug(param.Ctx, "Auto selected group: %s", autoGroup)

			// Prepare state for next retry
			// 为下一次重试准备状态
			if crossGroupRetry && priorityRetry >= common.RetryTimes {
				// Current group has exhausted all retries, prepare to switch to next group
				// This request still uses current group, but next retry will use next group
				// 当前分组已用完所有重试次数，准备切换到下一个分组
				// 本次请求仍使用当前分组，但下次重试将使用下一个分组
				logger.LogDebug(param.Ctx, "Current group %s retries exhausted (priorityRetry=%d >= RetryTimes=%d), preparing switch to next group for next retry", autoGroup, priorityRetry, common.RetryTimes)
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i+1)
				// Reset retry counter so outer loop can continue for next group
				// 重置重试计数器，以便外层循环可以为下一个分组继续
				param.SetRetry(0)
				param.ResetRetryNextTry()
			} else {
				// Stay in current group, save current state
				// 保持在当前分组，保存当前状态
				common.SetContextKey(param.Ctx, constant.ContextKeyAutoGroupIndex, i)
			}
			break
		}
	} else {
		var preferredUsed bool
		channel, preferredUsed, err = selectChannel(param.TokenGroup, param.GetRetry())
		if err != nil {
			return nil, param.TokenGroup, err
		}
		param.PreferredChannelUsed = preferredUsed
	}
	return channel, selectGroup, nil
}
