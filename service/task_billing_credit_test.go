package service

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPostConsumeQuota_LegacyWalletCredit(t *testing.T) {
	for _, tc := range []struct {
		name                                 string
		start, limit, amount, wallet, credit int
	}{
		{"split", 700, 5000, 1000, 0, 300},
		{"only_new_overdraft", -200, 5000, 1000, -200, 1000},
		{"no_credit_line", 1000, 0, 1000, 0, 0},
		{"refund", -200, 5000, -100, -100, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			const uid = 9750
			seedUser(t, uid, tc.start)
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", uid).
				Update("credit_limit", tc.limit).Error)
			info := &relaycommon.RelayInfo{UserId: uid, IsPlayground: true}
			funded, err := PostConsumeQuota(info, tc.amount, 0, false)
			require.NoError(t, err)
			require.True(t, funded)
			var user model.User
			require.NoError(t, model.DB.First(&user, uid).Error)
			require.Equal(t, tc.wallet, user.Quota)
			require.EqualValues(t, tc.credit, user.CreditUsed)
			require.Equal(t, tc.credit, info.CreditConsumed)
		})
	}
}

func TestPostConsumeQuota_RejectsMissingSubscription(t *testing.T) {
	info := &relaycommon.RelayInfo{BillingSource: BillingSourceSubscription}
	funded, err := PostConsumeQuota(info, 1000, 0, false)
	require.ErrorContains(t, err, "subscription id is missing")
	require.False(t, funded)
	require.Zero(t, info.CreditConsumed)
}

func TestChargeViolationFee_LegacyWalletCreditReconciles(t *testing.T) {
	truncate(t)
	const uid = 9751
	const yuan = common.QuotaPerYuan
	seedUser(t, uid, 7*yuan)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", uid).
		Update("credit_limit", 5*yuan).Error)
	_, err := model.InitFundBaseline(1)
	require.NoError(t, err)
	settings := model_setting.GetGrokSettings()
	original := *settings
	t.Cleanup(func() { *settings = original })
	settings.ViolationDeductionEnabled = true
	settings.ViolationDeductionAmount = 10
	wasEnabled := common.LogConsumeEnabled
	common.LogConsumeEnabled = false
	t.Cleanup(func() { common.LogConsumeEnabled = wasEnabled })

	info := &relaycommon.RelayInfo{
		UserId: uid, IsPlayground: true, CreditConsumed: 123,
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	apiErr := types.NewError(errors.New("usage policy"), types.ErrorCodeViolationFeeGrokCSAM)
	require.True(t, ChargeViolationFeeIfNeeded(ctx, info, apiErr))
	var log model.Log
	require.NoError(t, model.LOG_DB.Where("user_id = ? AND type = ?", uid, model.LogTypeConsume).Take(&log).Error)
	require.Equal(t, 10*yuan, log.Quota)
	require.Equal(t, 3*yuan, log.CreditConsumed)
	report, err := model.CheckFundConsistency()
	require.NoError(t, err)
	require.True(t, report.AllOK, "%+v", report.Items)
}

func TestChargeViolationFee_WhenAvailableFundsAreInsufficient(t *testing.T) {
	settings := model_setting.GetGrokSettings()
	original := *settings
	t.Cleanup(func() { *settings = original })
	settings.ViolationDeductionEnabled = true
	settings.ViolationDeductionAmount = 10

	const yuan = common.QuotaPerYuan
	for _, tc := range []struct {
		name                             string
		wallet, limit, credit, remaining int
	}{
		{"with_credit", 2 * yuan, 3 * yuan, 3 * yuan, -5 * yuan},
		{"no_credit", 2 * yuan, 0, 0, -8 * yuan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			const uid = 9753
			seedUser(t, uid, tc.wallet)
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", uid).
				Update("credit_limit", tc.limit).Error)
			_, err := model.InitFundBaseline(1)
			require.NoError(t, err)
			info := &relaycommon.RelayInfo{UserId: uid, IsPlayground: true, ChannelMeta: &relaycommon.ChannelMeta{}}
			info.PriceData.GroupRatioInfo.GroupRatio = 1
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
			apiErr := types.NewError(errors.New("usage policy"), types.ErrorCodeViolationFeeGrokCSAM)
			require.True(t, ChargeViolationFeeIfNeeded(ctx, info, apiErr))

			var user model.User
			require.NoError(t, model.DB.First(&user, uid).Error)
			require.Equal(t, tc.remaining, user.Quota)
			require.EqualValues(t, tc.credit, user.CreditUsed)
			var log model.Log
			require.NoError(t, model.LOG_DB.Where("user_id = ? AND type = ?", uid, model.LogTypeConsume).Take(&log).Error)
			require.Equal(t, 10*yuan, log.Quota)
			require.Equal(t, tc.credit, log.CreditConsumed)
			report, err := model.CheckFundConsistency()
			require.NoError(t, err)
			require.True(t, report.AllOK, "%+v", report.Items)
		})
	}
}

func TestChargeViolationFee_RefundsPrechargeBeforeChargingWallet(t *testing.T) {
	truncate(t)
	const uid = 9752
	const yuan = common.QuotaPerYuan
	seedUser(t, uid, 7*yuan)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", uid).
		Update("credit_limit", 5*yuan).Error)
	settings := model_setting.GetGrokSettings()
	original := *settings
	t.Cleanup(func() { *settings = original })
	settings.ViolationDeductionEnabled = true
	settings.ViolationDeductionAmount = 3

	info := &relaycommon.RelayInfo{
		UserId: uid, IsPlayground: true, ForcePreConsume: true,
		UserSetting: dto.UserSetting{BillingPreference: "wallet_only"},
		ChannelMeta: &relaycommon.ChannelMeta{},
	}
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
	apiErr := PreConsumeBilling(ctx, 6*yuan, info)
	require.Nil(t, apiErr)
	var user model.User
	require.NoError(t, model.DB.First(&user, uid).Error)
	require.Equal(t, yuan, user.Quota)

	apiErr = types.NewError(errors.New("usage policy"), types.ErrorCodeViolationFeeGrokCSAM)
	require.True(t, ChargeViolationFeeIfNeeded(ctx, info, apiErr))
	require.NoError(t, info.Billing.RefundAndWait(ctx))
	require.NoError(t, model.DB.First(&user, uid).Error)
	require.Equal(t, 4*yuan, user.Quota)
	require.Zero(t, user.CreditUsed)
	var log model.Log
	require.NoError(t, model.LOG_DB.Where("user_id = ? AND type = ?", uid, model.LogTypeConsume).Take(&log).Error)
	require.Equal(t, 3*yuan, log.Quota)
	require.Zero(t, log.CreditConsumed)
}

type failingViolationFeeRefund struct{ relaycommon.BillingSettler }

func (failingViolationFeeRefund) RefundAndWait(*gin.Context) error {
	return errors.New("refund failed")
}

func TestChargeViolationFee_SkipsChargeWhenRefundFails(t *testing.T) {
	info := &relaycommon.RelayInfo{Billing: failingViolationFeeRefund{}}
	info.PriceData.GroupRatioInfo.GroupRatio = 1
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	apiErr := types.NewError(errors.New("usage policy"), types.ErrorCodeViolationFeeGrokCSAM)
	require.False(t, ChargeViolationFeeIfNeeded(ctx, info, apiErr))
}

func TestOverdraftSettlement_CreditCapReconciles(t *testing.T) {
	const uid, yuan = 9754, common.QuotaPerYuan
	for _, tc := range []struct {
		name   string
		async  bool
		points int
		credit int
	}{
		{"sync_wallet", false, 0, 2 * yuan},
		{"async_wallet", true, 0, 2 * yuan},
		{"sync_hybrid", false, 2 * yuan, yuan},
		{"async_hybrid", true, 2 * yuan, yuan},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncate(t)
			seedUser(t, uid, -4*yuan)
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", uid).
				Updates(map[string]interface{}{"credit_limit": 5 * yuan, "credit_used": 3 * yuan, "points_balance": tc.points}).Error)
			_, err := model.InitFundBaseline(1)
			require.NoError(t, err)

			const amount = 3 * yuan
			var funding FundingSource = &WalletFunding{userId: uid}
			if tc.points > 0 {
				funding = &HybridFunding{userId: uid}
			}
			if tc.async {
				task := makeVideoTask(t, uid, uid, 0, nil)
				task.PrivateData.BillingSource = funding.Source()
				require.True(t, recalculateTaskQuota(context.Background(), task, amount, taskSettledUsage{}, "测试授信结转上限"))
				require.Equal(t, tc.credit, task.PrivateData.CreditConsumed)
			} else {
				info := &relaycommon.RelayInfo{UserId: uid, IsPlayground: true, BillingSource: funding.Source(), ChannelMeta: &relaycommon.ChannelMeta{}}
				info.TaskRelayInfo = &relaycommon.TaskRelayInfo{}
				info.PriceData.Quota = amount
				session := &BillingSession{relayInfo: info, funding: funding}
				require.NoError(t, session.Settle(amount))
				require.Equal(t, tc.credit, info.CreditConsumed)
				ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
				ctx.Request = httptest.NewRequest("POST", "/v1/chat/completions", nil)
				LogTaskConsumption(ctx, info)
			}

			quota, used := userQuotaAndCreditUsed(t, uid)
			require.Equal(t, -4*yuan-(amount-tc.points-tc.credit), quota)
			require.EqualValues(t, 3*yuan+tc.credit, used)
			var log model.Log
			require.NoError(t, model.LOG_DB.Where("user_id = ? AND type = ?", uid, model.LogTypeConsume).Take(&log).Error)
			require.Equal(t, amount, log.Quota)
			require.Equal(t, tc.points, log.PointsConsumed)
			require.Equal(t, tc.credit, log.CreditConsumed)
			report, err := model.CheckFundConsistency()
			require.NoError(t, err)
			require.True(t, report.AllOK, "%+v", report.Items)
		})
	}
}

// 异步轮询期的差额补扣必须也结转透支。
//
// 同步路径由 BillingSession.syncCreditConsumed 做，这条差额结算是另一条入口。
// 不补的话：补扣把 quota 打成负数后永久停在那里、credit_used 不增、日志记 0——
// 负余额被算进现金口径，现金账与信用账**各自都能自洽**，每日校验抓不到，
// 而应收被实实在在地低估、授信上限对异步补扣形同虚设。
func TestRecalculate_TopUpChargeSettlesOverdraft(t *testing.T) {
	truncate(t)
	const uid = 9701
	// 授信客户的典型形态：0 预付余额 + 授信额度
	seedUser(t, uid, 0)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", uid).
		Update("credit_limit", 100000).Error)

	task := makeVideoTask(t, uid, uid, 1000, nil) // 非延迟记账
	task.PrivateData.BillingContext.GroupRatio = 1.0
	model.UpdateUserUsedQuotaAndRequestCount(uid, 1000)

	// 提交时预扣 1000 已结转成欠款（模拟 syncCreditConsumed 的结果）
	require.NoError(t, model.DecreaseUserQuota(uid, 1000, true))
	settled, err := model.SettleOverdraftToCredit(uid, 1000)
	require.NoError(t, err)
	require.Equal(t, int64(1000), settled)
	task.PrivateData.CreditConsumed = 1000

	// 轮询期发现实际用量更高，补扣 500
	RecalculateTaskQuota(context.Background(), task, 1500, "测试差额补扣")

	var u model.User
	require.NoError(t, model.DB.Select("quota", "credit_used").
		Where("id = ?", uid).First(&u).Error)
	require.Equal(t, 0, u.Quota, "补扣造成的透支必须结转，不能让 quota 停在负数")
	require.Equal(t, int64(1500), u.CreditUsed, "应收要涵盖补扣部分，否则被低估")
	require.Equal(t, 1500, task.PrivateData.CreditConsumed,
		"任务上的信用实付要同步更新，退款时才能原路冲销")

	// 补扣日志要记这次新增的授信，否则对账在信用侧对不上
	var log model.Log
	require.NoError(t, model.DB.Order("id desc").First(&log).Error)
	require.Equal(t, model.LogTypeConsume, log.Type)
	require.Equal(t, 500, log.Quota)
	require.Equal(t, 500, log.CreditConsumed, "本次补扣中由授信承担的部分")
}

// 混扣任务退款同样要先冲销授信欠款。
//
// 冲销逻辑若只放在纯钱包分支，混扣任务（BillingSource=points_wallet）的退款会绕过它，
// 信用部分被退进钱包而 credit_used 一分不减——与积分被洗成真实余额是同一条套利通道。
func TestTaskAdjustFunding_HybridRefundReversesCredit(t *testing.T) {
	truncate(t)
	const uid = 9702
	seedUser(t, uid, 0)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", uid).
		Updates(map[string]interface{}{"credit_limit": 100000, "credit_used": 800}).Error)

	task := makeVideoTask(t, uid, uid, 1000, nil)
	task.PrivateData.BillingSource = BillingSourceHybrid
	task.PrivateData.PointsConsumed = 200
	task.PrivateData.CreditConsumed = 800 // 混扣任务里由授信承担的部分

	// 全额退款
	require.NoError(t, taskAdjustFunding(task, -1000))

	var u model.User
	require.NoError(t, model.DB.Select("quota", "credit_used").
		Where("id = ?", uid).First(&u).Error)
	require.Equal(t, int64(0), u.CreditUsed,
		"混扣任务的信用部分必须冲销，否则退款把欠款洗成了可用余额")
	require.Equal(t, 0, task.PrivateData.CreditConsumed)
	require.Equal(t, 0, u.Quota,
		"信用冲销掉 800 后仅余 200 走积分原路退，不应有现金进账")
}

// 纯钱包任务的混合退款：信用与现金按拆分各退各的。
func TestTaskAdjustFunding_WalletRefundSplitsCreditAndCash(t *testing.T) {
	truncate(t)
	const uid = 9703
	seedUser(t, uid, 0)
	require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", uid).
		Updates(map[string]interface{}{"credit_limit": 100000, "credit_used": 300}).Error)

	task := makeVideoTask(t, uid, uid, 1000, nil)
	task.PrivateData.CreditConsumed = 300 // 1000 的消费里只有 300 走了授信

	require.NoError(t, taskAdjustFunding(task, -1000))

	var u model.User
	require.NoError(t, model.DB.Select("quota", "credit_used").
		Where("id = ?", uid).First(&u).Error)
	require.Equal(t, int64(0), u.CreditUsed, "先冲欠款")
	require.Equal(t, 700, u.Quota, "其余才退现金")
}

func TestTaskRefund_AfterCreditSettlement(t *testing.T) {
	const uid = 9704
	const yuan = common.QuotaPerYuan
	const credit = 3 * yuan
	for _, tc := range []struct {
		name                     string
		settled, points, actual  int
		cashRefund, creditRefund int
		deferred                 bool
		consumeLogDisabled       bool
	}{
		{name: "fully settled", settled: 3, cashRefund: 3},
		{name: "partly settled", settled: 2, cashRefund: 2, creditRefund: 1},
		{name: "unsettled", creditRefund: 3},
		{name: "hybrid", settled: 2, points: 1, cashRefund: 2, creditRefund: 1},
		{name: "downward recalculation", settled: 2, actual: 1, cashRefund: 1, creditRefund: 1},
		{name: "deferred failure", settled: 2, cashRefund: 2, creditRefund: 1, deferred: true},
		{name: "deferred downward recalculation", settled: 2, actual: 1, cashRefund: 1, creditRefund: 1, deferred: true},
		{name: "deferred failure with consumption logs disabled", settled: 2, cashRefund: 2, creditRefund: 1, deferred: true, consumeLogDisabled: true},
		{name: "deferred downward recalculation with consumption logs disabled", settled: 2, actual: 1, cashRefund: 1, creditRefund: 1, deferred: true, consumeLogDisabled: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := common.LogConsumeEnabled
			common.LogConsumeEnabled = !tc.consumeLogDisabled
			t.Cleanup(func() { common.LogConsumeEnabled = previous })
			truncate(t)
			seedUser(t, uid, 0)
			seedChannel(t, uid)
			require.NoError(t, model.DB.Model(&model.User{}).Where("id = ?", uid).
				Updates(map[string]interface{}{"credit_limit": 5 * yuan, "credit_used": credit}).Error)

			points := tc.points * yuan
			quota := credit + points
			task := makeVideoTask(t, uid, uid, quota, nil)
			task.PrivateData.CreditConsumed = credit
			task.PrivateData.PointsConsumed = points
			task.PrivateData.BillingContext.DeferredUsage = tc.deferred
			if points > 0 {
				task.PrivateData.BillingSource = BillingSourceHybrid
			}
			require.NoError(t, task.Update())
			if !tc.deferred {
				model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
					UserId: uid, LogType: model.LogTypeConsume, Quota: quota,
					PointsConsumed: points, CreditConsumed: credit,
				})
				model.UpdateUserUsedQuotaAndRequestCount(uid, quota)
				model.UpdateChannelUsedQuota(uid, quota)
			}
			if tc.settled > 0 {
				require.NoError(t, model.SettleUserCredit(uid, int64(tc.settled)*yuan))
			}
			if tc.consumeLogDisabled {
				model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
					UserId: uid, LogType: model.LogTypeConsume, Quota: 1,
				})
			}

			actual := tc.actual * yuan
			if actual == 0 {
				RefundTaskQuota(context.Background(), task, "上游返回失败")
			} else {
				usage := taskSettledUsage{CompletionTokens: 123}
				require.True(t, recalculateTaskQuota(context.Background(), task, actual, usage, "实际用量结算"))
			}

			var user model.User
			require.NoError(t, model.DB.First(&user, uid).Error)
			require.Equal(t, tc.cashRefund*yuan, user.Quota)
			require.Zero(t, user.CreditUsed)
			require.Equal(t, int64(tc.settled)*yuan, user.CreditSettled)
			require.Equal(t, points, user.PointsBalance)
			require.Equal(t, actual, user.UsedQuota)
			require.Equal(t, credit-tc.creditRefund*yuan, task.PrivateData.CreditConsumed)
			log := getLastLog(t)
			require.NotNil(t, log)
			require.Equal(t, model.LogTypeRefund, log.Type)
			require.Equal(t, quota-actual, log.Quota)
			require.Equal(t, points, log.PointsConsumed)
			require.Equal(t, tc.creditRefund*yuan, log.CreditConsumed)
			if tc.consumeLogDisabled {
				var logs []model.Log
				require.NoError(t, model.LOG_DB.Where("user_id = ?", uid).Order("id").Find(&logs).Error)
				require.Len(t, logs, 2)
				require.Equal(t, model.LogTypeConsume, logs[0].Type)
				require.Equal(t, quota, logs[0].Quota)
				require.Equal(t, credit, logs[0].CreditConsumed)
				require.Equal(t, model.LogTypeRefund, logs[1].Type)
			}
			if tc.deferred && actual > 0 {
				var precharge model.Log
				require.NoError(t, model.LOG_DB.Where("type = ?", model.LogTypeConsume).First(&precharge).Error)
				require.Equal(t, 123, precharge.CompletionTokens)
				require.Zero(t, log.CompletionTokens)
			}

			summary, err := model.GetFundSummary(0, common.GetTimestamp())
			require.NoError(t, err)
			require.Equal(t, int64(actual), summary.Consume.TotalQuota)
			require.Equal(t, int64(tc.cashRefund)*-yuan, summary.Consume.CashConsumed)
			require.Equal(t, user.CreditUsed, summary.Consume.CreditConsumed-user.CreditSettled)
		})
	}
}
