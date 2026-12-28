package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/stretchr/testify/require"
)

// 复现控制器的 auto 跨分组重试时序：getChannel 在当前分组重试耗尽时会把
// retryParam 清零。资金重定不能再根据 retry 计数判断是否执行。
func TestAutoCrossGroupRetryReconcilesFundingAfterRetryReset(t *testing.T) {
	resetPointsChannelSelectionTest(t)
	withGroupsForDisableTest(t, `{"default":"默认","vip":"vip"}`, ``, `["default","vip"]`)
	withPointsSelectionSettings(t) // 只有 default 分组、9601 渠道可用积分
	seedPointsSelectionChannel(t, 9601, "default", "gpt-auto-retry", 10, 100)
	seedPointsSelectionChannel(t, 9602, "default", "gpt-auto-retry", 0, 100)
	seedPointsSelectionChannel(t, 9604, "vip", "gpt-auto-retry", 0, 100)
	seedBillingUser(t, 94120, 50000, 50000)

	prevRetryTimes := common.RetryTimes
	common.RetryTimes = 1
	t.Cleanup(func() { common.RetryTimes = prevRetryTimes })

	c := pointsSelectionContext(94120, 50000, "", "default")
	common.SetContextKey(c, constant.ContextKeyTokenCrossGroupRetry, true)

	// 首轮：auto 选 default 分组里的积分渠道 9601，并按它创建混扣会话。
	initialParam := &RetryParam{Ctx: c, TokenGroup: "auto", ModelName: "gpt-auto-retry", Retry: new(int)}
	ch0, group0, err := CacheGetRandomSatisfiedChannel(initialParam)
	require.NoError(t, err)
	require.NotNil(t, ch0)
	require.Equal(t, 9601, ch0.Id)

	info := newTestRelayInfoWithoutChannelMeta(94120, "default")
	info.IsPlayground = true
	info.OriginModelName = "gpt-auto-retry"
	info.UsingGroup = group0
	common.SetContextKey(c, constant.ContextKeyChannelId, ch0.Id)
	session, apiErr := NewBillingSession(c, info, 1000)
	require.Nil(t, apiErr)
	require.NotNil(t, session)
	info.Billing = session
	require.Equal(t, BillingSourceHybrid, session.funding.Source())

	// 第二次尝试：失败后重试计数为 1；auto 在当前分组耗尽重试时会把计数清零。
	c.Set("use_channel", []string{"9601"})
	retry := 1
	attempt2 := &RetryParam{Ctx: c, TokenGroup: "auto", ModelName: "gpt-auto-retry", Retry: &retry}
	ch1, group1, err := CacheGetRandomSatisfiedChannel(attempt2)
	require.NoError(t, err)
	require.NotNil(t, ch1)
	require.Equal(t, 9602, ch1.Id)
	require.Equal(t, "default", group1)
	require.Zero(t, attempt2.GetRetry(), "auto 分组会把重试计数清零")

	info.UsingGroup = group1
	common.SetContextKey(c, constant.ContextKeyChannelId, ch1.Id)
	require.Nil(t, ReconcileBillingForChannelRetry(c, info, ch1.Id),
		"retry 被清零后仍必须按新渠道重定资金")
	quota, points := readUserBalances(t, 94120)
	require.Equal(t, 49000, quota, "普通渠道由钱包承担 1000")
	require.Equal(t, 50000, points, "积分退回")
	require.Equal(t, BillingSourceWallet, info.BillingSource)

	// 第三次尝试：切到 vip 分组（不在积分白名单），余额仍应是钱包资金。
	c.Set("use_channel", []string{"9601", "9602"})
	attempt3 := &RetryParam{Ctx: c, TokenGroup: "auto", ModelName: "gpt-auto-retry", Retry: new(int)}
	ch2, group2, err := CacheGetRandomSatisfiedChannel(attempt3)
	require.NoError(t, err)
	require.NotNil(t, ch2)
	require.Equal(t, 9604, ch2.Id)
	require.Equal(t, "vip", group2)

	info.UsingGroup = group2
	common.SetContextKey(c, constant.ContextKeyChannelId, ch2.Id)
	require.Nil(t, ReconcileBillingForChannelRetry(c, info, ch2.Id))
	require.Equal(t, BillingSourceWallet, info.BillingSource)
	quota, points = readUserBalances(t, 94120)
	require.Equal(t, 49000, quota)
	require.Equal(t, 50000, points)
}
