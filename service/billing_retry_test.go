package service

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func newRetryReconcileRelayInfo(userId int) *relaycommon.RelayInfo {
	info := newTestRelayInfoWithoutChannelMeta(userId, "default")
	info.IsPlayground = true // 跳过节流前的令牌扣减，聚焦资金来源
	info.OriginModelName = "gpt-points"
	return info
}

func readUserBalances(t *testing.T, userId int) (quota, points int) {
	t.Helper()
	var user model.User
	require.NoError(t, model.DB.Where("id = ?", userId).First(&user).Error)
	return user.Quota, user.PointsBalance
}

// 积分渠道 → 普通渠道：旧混扣必须退款，再按普通渠道的钱包资金重新预扣；
// 积分不能留在非白名单渠道的账上。
func TestReconcileBillingForChannelRetry_SwitchesHybridToWallet(t *testing.T) {
	truncate(t)
	withPointsSelectionSettings(t)
	seedBillingUser(t, 94101, 5000, 5000)

	c := newTestGinContext(9601)
	info := newRetryReconcileRelayInfo(94101)
	session, apiErr := NewBillingSession(c, info, 1000)
	require.Nil(t, apiErr)
	require.NotNil(t, session)
	info.Billing = session
	require.Equal(t, BillingSourceHybrid, session.funding.Source())

	quota, points := readUserBalances(t, 94101)
	require.Equal(t, 5000, quota)
	require.Equal(t, 4000, points, "预扣先扣 1000 积分")

	common.SetContextKey(c, constant.ContextKeyChannelId, 9602)
	require.Nil(t, ReconcileBillingForChannelRetry(c, info, 9602))

	rebuilt, ok := info.Billing.(*BillingSession)
	require.True(t, ok)
	require.Equal(t, BillingSourceWallet, rebuilt.funding.Source())
	require.Equal(t, BillingSourceWallet, info.BillingSource)
	quota, points = readUserBalances(t, 94101)
	require.Equal(t, 4000, quota, "按新渠道的钱包重新预扣 1000")
	require.Equal(t, 5000, points, "旧混扣的积分必须退回")
}

// 普通渠道 → 积分渠道：旧钱包预扣退回，按新渠道重新走积分优先的混扣。
func TestReconcileBillingForChannelRetry_SwitchesWalletToHybrid(t *testing.T) {
	truncate(t)
	withPointsSelectionSettings(t)
	seedBillingUser(t, 94102, 5000, 5000)

	c := newTestGinContext(9602)
	info := newRetryReconcileRelayInfo(94102)
	session, apiErr := NewBillingSession(c, info, 1000)
	require.Nil(t, apiErr)
	require.NotNil(t, session)
	info.Billing = session
	require.Equal(t, BillingSourceWallet, session.funding.Source())

	quota, points := readUserBalances(t, 94102)
	require.Equal(t, 4000, quota)
	require.Equal(t, 5000, points)

	common.SetContextKey(c, constant.ContextKeyChannelId, 9601)
	require.Nil(t, ReconcileBillingForChannelRetry(c, info, 9601))

	rebuilt, ok := info.Billing.(*BillingSession)
	require.True(t, ok)
	require.Equal(t, BillingSourceHybrid, rebuilt.funding.Source())
	require.Equal(t, BillingSourceHybrid, info.BillingSource)
	quota, points = readUserBalances(t, 94102)
	require.Equal(t, 5000, quota, "旧钱包预扣退出")
	require.Equal(t, 4000, points, "新渠道按混扣先扣 1000 积分")
}

// 重试切到普通渠道但钱包不足以承担：旧预扣必须退回、请求失败，不能继续执行。
func TestReconcileBillingForChannelRetry_RejectsWhenWalletInsufficient(t *testing.T) {
	truncate(t)
	withPointsSelectionSettings(t)
	seedBillingUser(t, 94103, 0, 5000)

	c := newTestGinContext(9601)
	info := newRetryReconcileRelayInfo(94103)
	session, apiErr := NewBillingSession(c, info, 1000)
	require.Nil(t, apiErr)
	require.NotNil(t, session)
	info.Billing = session

	common.SetContextKey(c, constant.ContextKeyChannelId, 9602)
	recErr := ReconcileBillingForChannelRetry(c, info, 9602)
	require.NotNil(t, recErr, "没有余额/授信时不能切到普通渠道")
	require.Equal(t, types.ErrorCodeInsufficientUserQuota, recErr.GetErrorCode())
	require.Nil(t, info.Billing, "旧会话已退款，不应留下可重复退款的会话")

	quota, points := readUserBalances(t, 94103)
	require.Equal(t, 0, quota)
	require.Equal(t, 5000, points, "失败也必须把旧混扣的积分退回来")
}

// 仍在积分白名单内换渠道时不应重建会话（避免无意义退款/重扣）。
func TestReconcileBillingForChannelRetry_NoopWithinSamePointsEligibility(t *testing.T) {
	truncate(t)
	withPointsSettingForBilling(t, func(ps *operation_setting.PointsSetting) {
		ps.Enabled = true
		ps.EnabledGroups = []string{"default"}
		ps.EnabledChannels = []int{9601, 9603}
	})
	seedBillingUser(t, 94104, 5000, 5000)

	c := newTestGinContext(9601)
	info := newRetryReconcileRelayInfo(94104)
	session, apiErr := NewBillingSession(c, info, 1000)
	require.Nil(t, apiErr)
	require.NotNil(t, session)
	info.Billing = session
	require.Equal(t, BillingSourceHybrid, session.funding.Source())

	common.SetContextKey(c, constant.ContextKeyChannelId, 9603)
	require.Nil(t, ReconcileBillingForChannelRetry(c, info, 9603))
	require.Same(t, session, info.Billing, "同属积分渠道时沿用原会话")
}

// 信任旁路在重试换渠道后要按新渠道重新判定：旧混扣会话被信任（未实际预扣），
// 换到普通渠道后钱包不再满足信任条件，必须补做钱包预扣。
func TestReconcileBillingForChannelRetry_ReevaluatesTrust(t *testing.T) {
	truncate(t)
	withPointsSelectionSettings(t)
	trustQuota := common.GetTrustQuota()
	// 余额恰好等于信任阈值：混扣按“余额+积分”判断可以信任；
	// 切到只扣余额的普通渠道后，余额不大于阈值，必须实际预扣。
	seedBillingUser(t, 94105, trustQuota, 100000)

	c := newTestGinContext(9601)
	info := newRetryReconcileRelayInfo(94105)
	info.TokenUnlimited = true
	session, apiErr := NewBillingSession(c, info, 1000)
	require.Nil(t, apiErr)
	require.NotNil(t, session)
	info.Billing = session
	require.Equal(t, BillingSourceHybrid, session.funding.Source())
	require.Zero(t, session.GetPreConsumedQuota(), "混扣走信任旁路，未实际预扣")

	quota, points := readUserBalances(t, 94105)
	require.Equal(t, trustQuota, quota)
	require.Equal(t, 100000, points)

	common.SetContextKey(c, constant.ContextKeyChannelId, 9602)
	require.Nil(t, ReconcileBillingForChannelRetry(c, info, 9602))

	rebuilt, ok := info.Billing.(*BillingSession)
	require.True(t, ok)
	require.Equal(t, BillingSourceWallet, rebuilt.funding.Source())
	require.Equal(t, 1000, rebuilt.GetPreConsumedQuota(), "普通渠道不能沿用混扣的信任豁免")
	quota, points = readUserBalances(t, 94105)
	require.Equal(t, trustQuota-1000, quota)
	require.Equal(t, 100000, points)
}
