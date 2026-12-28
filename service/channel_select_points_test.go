package service

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 积分优先选路：
// 有可用积分且本次走钱包时，优先只在允许积分抵扣的渠道里按原优先级/权重选；
// 订阅/套餐权益仍优先；分组内没有任何积分渠道时回退普通选路。

func resetPointsChannelSelectionTest(t *testing.T) {
	t.Helper()
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Ability{}))
	require.NoError(t, model.DB.Exec("DELETE FROM abilities").Error)
	t.Cleanup(func() {
		model.DB.Exec("DELETE FROM abilities")
	})
	prevMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = prevMem })
}

func seedPointsSelectionChannel(t *testing.T, id int, group, modelName string, priority int64, weight uint) {
	t.Helper()
	p := priority
	w := weight
	require.NoError(t, model.DB.Create(&model.Channel{
		Id:       id,
		Name:     "points-select-" + modelName,
		Type:     1,
		Status:   common.ChannelStatusEnabled,
		Group:    group,
		Models:   modelName,
		Priority: &p,
		Weight:   &w,
	}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group:     group,
		Model:     modelName,
		ChannelId: id,
		Enabled:   true,
		Priority:  &p,
		Weight:    weight,
	}).Error)
}

func pointsSelectionContext(userId, points int, pref, userGroup string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserId, userId)
	common.SetContextKey(c, constant.ContextKeyUserPoints, points)
	common.SetContextKey(c, constant.ContextKeyUserSetting, dto.UserSetting{BillingPreference: pref})
	common.SetContextKey(c, constant.ContextKeyUserGroup, userGroup)
	return c
}

func sampleSelectedChannelIDs(t *testing.T, c *gin.Context, group, modelName string, n int) map[int]int {
	t.Helper()
	seen := make(map[int]int)
	for i := 0; i < n; i++ {
		ch, _, err := CacheGetRandomSatisfiedChannel(&RetryParam{
			Ctx:        c,
			TokenGroup: group,
			ModelName:  modelName,
		})
		require.NoError(t, err)
		require.NotNil(t, ch)
		seen[ch.Id]++
	}
	return seen
}

func enablePointsSelectionMemoryCache(t *testing.T) {
	t.Helper()
	common.MemoryCacheEnabled = true
	model.InitChannelCache()
	t.Cleanup(func() { common.MemoryCacheEnabled = false })
}

func selectPointsChannel(t *testing.T, c *gin.Context, group, modelName string, retry int) *model.Channel {
	t.Helper()
	ch, _, err := CacheGetRandomSatisfiedChannel(&RetryParam{
		Ctx:        c,
		TokenGroup: group,
		ModelName:  modelName,
		Retry:      &retry,
	})
	require.NoError(t, err)
	require.NotNil(t, ch)
	return ch
}

func withPointsSelectionSettings(t *testing.T) *operation_setting.PointsSetting {
	t.Helper()
	withPointsSettingForBilling(t, func(ps *operation_setting.PointsSetting) {
		ps.Enabled = true
		ps.EnabledGroups = []string{"default"}
		ps.EnabledChannels = []int{9601}
	})
	return operation_setting.GetPointsSetting()
}

func TestCacheGetRandomSatisfiedChannel_PointsUserAlwaysPicksPointsChannel(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	seedPointsSelectionChannel(t, 9601, "default", "gpt-points", 0, 100)
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 0, 100)
	withPointsSelectionSettings(t)

	c := pointsSelectionContext(97001, 500000, "", "default")
	seen := sampleSelectedChannelIDs(t, c, "default", "gpt-points", 40)
	require.Equal(t, map[int]int{9601: 40}, seen, "有积分时同优先级/同权重只应选中白名单渠道")
}

func TestCacheGetRandomSatisfiedChannel_NoPointsKeepsWeightedRouting(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	seedPointsSelectionChannel(t, 9601, "default", "gpt-points", 0, 100)
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 0, 100)
	withPointsSelectionSettings(t)

	// 没有积分：不应触发积分偏好，两个渠道都应有机会被选中。
	c := pointsSelectionContext(97002, 0, "", "default")
	seen := sampleSelectedChannelIDs(t, c, "default", "gpt-points", 60)
	require.Contains(t, seen, 9601)
	require.Contains(t, seen, 9602)
}

func TestCacheGetRandomSatisfiedChannel_FallsBackWhenNoPointsChannel(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	seedPointsSelectionChannel(t, 9601, "default", "gpt-points", 0, 100)
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 0, 100)
	ps := withPointsSelectionSettings(t)
	ps.EnabledChannels = []int{9699} // 本模型没有任何支持积分的渠道

	c := pointsSelectionContext(97003, 500000, "", "default")
	seen := sampleSelectedChannelIDs(t, c, "default", "gpt-points", 60)
	require.Contains(t, seen, 9601)
	require.Contains(t, seen, 9602)
}

func TestCacheGetRandomSatisfiedChannel_PointsPreferenceBeatsPriority(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	// 现金渠道优先级更高；积分渠道是低优先级备选。有积分时仍应选积分渠道。
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 10, 100)
	seedPointsSelectionChannel(t, 9601, "default", "gpt-points", 0, 100)
	withPointsSelectionSettings(t)

	c := pointsSelectionContext(97004, 500000, "", "default")
	seen := sampleSelectedChannelIDs(t, c, "default", "gpt-points", 30)
	require.Equal(t, map[int]int{9601: 30}, seen)

	noPoints := pointsSelectionContext(97005, 0, "", "default")
	seen = sampleSelectedChannelIDs(t, noPoints, "default", "gpt-points", 10)
	require.Equal(t, map[int]int{9602: 10}, seen, "没有积分时按原优先级选最高层渠道")
}

func TestCacheGetRandomSatisfiedChannel_PointsFilterKeepsAssetFilter(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	seedPointsSelectionChannel(t, 9601, "default", "gpt-points", 0, 100)
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 0, 100)
	withPointsSelectionSettings(t)

	c := pointsSelectionContext(97006, 500000, "", "default")
	// 素材库 scope 只允许 9602（非积分渠道）。积分过滤后没有候选，回退时要保留
	// 素材库过滤，不能把 9601 放进来。
	common.SetContextKey(c, constant.ContextKeyArkAssetChannelFilter, func(ch *model.Channel) bool {
		return ch.Id == 9602
	})
	seen := sampleSelectedChannelIDs(t, c, "default", "gpt-points", 20)
	require.Equal(t, map[int]int{9602: 20}, seen)
}

func TestPreferPointsChannel_Guards(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	ps := withPointsSelectionSettings(t)
	preferred := func(points int, pref, group string) bool {
		return preferPointsChannel(pointsSelectionContext(97010, points, pref, "default"), group, "gpt-points")
	}

	require.True(t, preferred(500000, "wallet_only", "default"), "钱包路径 + 有积分 + 分组/渠道白名单命中")
	require.False(t, preferred(0, "wallet_only", "default"), "没有积分")
	require.False(t, preferred(500000, "wallet_only", "vip"), "分组不在积分白名单")
	require.False(t, preferred(500000, "subscription_only", "default"), "只走订阅时不会用积分")

	ps.EnabledChannels = nil
	require.False(t, preferred(500000, "wallet_only", "default"), "空白名单 = 所有渠道都可抵扣，无需收窄")
	ps.EnabledChannels = []int{9601}
	ps.Enabled = false
	require.False(t, preferred(500000, "wallet_only", "default"), "积分总开关关闭")
	ps.Enabled = true

	// subscription_first 默认偏好：有活跃订阅时订阅/权益先行，不按积分选路。
	seedSubscription(t, 88001, 97010, 1000, 0)
	require.False(t, preferred(500000, "subscription_first", "default"))
	require.False(t, preferred(500000, "", "default"), "未配置计费偏好按 subscription_first 处理")
	require.True(t, preferred(500000, "wallet_first", "default"), "wallet_first 以钱包为主，仍按积分优先选路")
}

func TestCacheGetRandomSatisfiedChannel_SubscriptionFirstKeepsNormalRouting(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	seedPointsSelectionChannel(t, 9601, "default", "gpt-points", 0, 100)
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 0, 100)
	withPointsSelectionSettings(t)
	seedSubscription(t, 88002, 97020, 1000, 0)

	c := pointsSelectionContext(97020, 500000, "subscription_first", "default")
	seen := sampleSelectedChannelIDs(t, c, "default", "gpt-points", 60)
	require.Contains(t, seen, 9601)
	require.Contains(t, seen, 9602, "订阅优先时保持原选路，不因积分改道")
}

func TestCacheGetRandomSatisfiedChannel_AutoGroupKeepsOrder(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	withGroupsForDisableTest(t, `{"default":"默认","vip":"vip"}`, ``, `["default","vip"]`)
	// auto 分组顺序是用户显式配置的路由顺序；积分偏好只在分组内部生效。
	// 第一组 default 只有非积分渠道时仍选它，不改选后面的 vip 积分渠道。
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 0, 100)
	seedPointsSelectionChannel(t, 9601, "vip", "gpt-points", 0, 100)
	ps := withPointsSelectionSettings(t)
	ps.EnabledGroups = []string{"vip"}

	c := pointsSelectionContext(97030, 500000, "", "default")
	seen := sampleSelectedChannelIDs(t, c, "auto", "gpt-points", 20)
	require.Equal(t, map[int]int{9602: 20}, seen)
}

// 重试切到普通渠道：积分渠道优先试，试完（或没有未试过的）后回退普通渠道。
// 内存缓存与数据库两条路径都要覆盖。
func TestCacheGetRandomSatisfiedChannel_PointsRetryFallsBackToUntriedNormalChannel(t *testing.T) {
	for _, memory := range []bool{false, true} {
		for _, tc := range []struct {
			name           string
			pointsPriority int64
			normalPriority int64
		}{
			{name: "points-higher", pointsPriority: 10, normalPriority: 0},
			{name: "normal-higher", pointsPriority: 0, normalPriority: 10},
		} {
			t.Run(fmt.Sprintf("memory=%v/%s", memory, tc.name), func(t *testing.T) {
				resetPointsChannelSelectionTest(t)
				seedPointsSelectionChannel(t, 9601, "default", "gpt-points", tc.pointsPriority, 100)
				seedPointsSelectionChannel(t, 9602, "default", "gpt-points", tc.normalPriority, 100)
				if memory {
					enablePointsSelectionMemoryCache(t)
				}
				withPointsSelectionSettings(t)

				c := pointsSelectionContext(97040, 500000, "", "default")
				first := selectPointsChannel(t, c, "default", "gpt-points", 0)
				require.Equal(t, 9601, first.Id, "首轮应优先积分渠道")

				c.Set("use_channel", []string{"9601"})
				second := selectPointsChannel(t, c, "default", "gpt-points", 1)
				require.Equal(t, 9602, second.Id, "重试应切到尚未试过的普通渠道")
			})
		}
	}
}

func TestCacheGetRandomSatisfiedChannel_TriesEachUntriedPointsChannelBeforeNormal(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	seedPointsSelectionChannel(t, 9601, "default", "gpt-points", 10, 100)
	seedPointsSelectionChannel(t, 9603, "default", "gpt-points", 5, 100)
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 0, 100)
	ps := withPointsSelectionSettings(t)
	ps.EnabledChannels = []int{9601, 9603}

	c := pointsSelectionContext(97041, 500000, "", "default")
	require.Equal(t, 9601, selectPointsChannel(t, c, "default", "gpt-points", 0).Id)
	c.Set("use_channel", []string{"9601"})
	require.Equal(t, 9603, selectPointsChannel(t, c, "default", "gpt-points", 1).Id,
		"第二个优先级层的未试积分渠道也要先用")
	c.Set("use_channel", []string{"9601", "9603"})
	require.Equal(t, 9602, selectPointsChannel(t, c, "default", "gpt-points", 2).Id,
		"积分渠道都试过后回退普通渠道")
}

func TestCacheGetRandomSatisfiedChannel_AutoGroupSelectsPointsChannelAndFallsBack(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	withGroupsForDisableTest(t, `{"default":"默认"}`, ``, `["default"]`)
	seedPointsSelectionChannel(t, 9601, "default", "gpt-points", 10, 100)
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 0, 100)
	withPointsSelectionSettings(t)

	c := pointsSelectionContext(97042, 500000, "", "default")
	require.Equal(t, 9601, selectPointsChannel(t, c, "auto", "gpt-points", 0).Id)
	c.Set("use_channel", []string{"9601"})
	require.Equal(t, 9602, selectPointsChannel(t, c, "auto", "gpt-points", 1).Id)
}

// 体验区 /pg 走 UserAuth，首次选路时上下文里没有积分与计费偏好；应回源用户缓存补查。
func TestCacheGetRandomSatisfiedChannel_UsesUserCacheWhenContextMissingPointsAndSetting(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	seedPointsSelectionChannel(t, 9601, "default", "gpt-points", 0, 100)
	seedPointsSelectionChannel(t, 9602, "default", "gpt-points", 0, 100)
	withPointsSelectionSettings(t)
	seedBillingUser(t, 97050, 0, 500000)
	require.NoError(t, model.DB.Model(&model.User{}).
		Where("id = ?", 97050).
		Update("setting", `{"billing_preference":"wallet_first"}`).Error)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserId, 97050)
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	// 刻意不写 ContextKeyUserPoints / ContextKeyUserSetting。
	seen := sampleSelectedChannelIDs(t, c, "default", "gpt-points", 20)
	require.Equal(t, map[int]int{9601: 20}, seen)

	require.NoError(t, model.DB.Model(&model.User{}).
		Where("id = ?", 97050).
		Update("setting", `{"billing_preference":"subscription_only"}`).Error)
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c2, constant.ContextKeyUserId, 97050)
	common.SetContextKey(c2, constant.ContextKeyUserGroup, "default")
	require.False(t, preferPointsChannel(c2, "default", "gpt-points"),
		"缺失上下文计费偏好时应从用户缓存读取 subscription_only")
}

// 新式套餐没有老式额度：权益未覆盖的模型最终走钱包，应允许积分优先选路。
func TestPreferPointsChannel_NewStyleSubscriptionWithoutCoverageUsesPointsRouting(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	withPointsSelectionSettings(t)
	seedBillingUser(t, 97060, 0, 500000)
	seedMatchableEntitlement(t, 97060, 10, 100000) // 权益只覆盖 gpt-test，订阅无老式额度

	require.True(t, preferPointsChannel(
		pointsSelectionContext(97060, 500000, "subscription_first", "default"),
		"default", "gpt-points"),
		"模型不在权益范围内，订阅无老式额度，实际会走钱包，可按积分优先选路")
	require.False(t, preferPointsChannel(
		pointsSelectionContext(97060, 500000, "subscription_first", "default"),
		"default", "gpt-test"),
		"模型命中权益时仍保持订阅/权益优先")

	require.NoError(t, model.DB.Model(&model.UserSubscriptionEntitlement{}).
		Where("user_id = ?", 97060).
		Updates(map[string]interface{}{"limit_count": 1, "used_count": 1}).Error)
	require.True(t, preferPointsChannel(
		pointsSelectionContext(97060, 500000, "subscription_first", "default"),
		"default", "gpt-test"),
		"权益次数用尽后会回退钱包，也应允许积分优先选路")
}

// 只有算力点、没有权益也没有老式额度的新式套餐：没有可支付套餐权益时按钱包，允许积分优先。
func TestPreferPointsChannel_NewStylePointsOnlySubscriptionUsesPointsRouting(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	withPointsSelectionSettings(t)
	seedBillingUser(t, 97061, 0, 500000)
	plan := &model.SubscriptionPlan{
		Title: "points-only", PriceAmount: 1, Currency: "CNY",
		DurationUnit: model.SubscriptionDurationMonth, DurationValue: 1, Enabled: true,
		ComputePointsPerPeriod: 1000,
	}
	require.NoError(t, model.DB.Create(plan).Error)
	now := model.GetDBTimestamp()
	require.NoError(t, model.DB.Create(&model.UserSubscription{
		UserId: 97061, PlanId: plan.Id, Status: "active",
		StartTime: now - 3600, EndTime: now + 3600,
	}).Error)

	require.True(t, preferPointsChannel(
		pointsSelectionContext(97061, 500000, "subscription_first", "default"),
		"default", "gpt-points"))
}
