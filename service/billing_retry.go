package service

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

// ReconcileBillingForChannelRetry 在重试选定新渠道后、请求发往新渠道前调用。
//
// 重试可能把请求从“支持积分抵扣的渠道”切到普通渠道（或反过来）。预扣费在重试
// 循环之前只创建了一次 BillingSession，如果不在换渠道时重定资金，就会出现：
// 用积分抵扣了非白名单渠道的消费，账实不符。这里只重定钱包/混扣两种会话：
//   - Hybrid → 新渠道不支持积分：退回旧预扣，按新渠道重新选择资金并预扣；
//   - Wallet → 新渠道支持积分且用户有积分：同样重建，按钱包路径用积分优先。
//
// 重建会走完整的 NewBillingSession：若新渠道命中订阅/权益则按偏好切换，信任旁路、
// 令牌预扣和所需额度都用原会话的参数重新判定。订阅/权益会话本身不在这里重建，
// 它们与重试渠道的匹配是既有的另一条边界。
//
// 失败时返回错误，调用方不应继续向该渠道发请求；退款成功后会话被清空，旧预扣已退回。
func ReconcileBillingForChannelRetry(c *gin.Context, relayInfo *relaycommon.RelayInfo, channelId int) *types.NewAPIError {
	if relayInfo == nil {
		return nil
	}
	session, ok := relayInfo.Billing.(*BillingSession)
	if !ok || session == nil {
		return nil
	}

	source := session.fundingSource()
	if source != BillingSourceWallet && source != BillingSourceHybrid {
		return nil
	}
	group := relayInfo.UsingGroup
	if group == "auto" {
		if autoGroup := common.GetContextKeyString(c, constant.ContextKeyAutoGroup); autoGroup != "" {
			group = autoGroup
		}
	}
	pointsEligible := walletPointsEligibleForChannel(group, channelId)
	needRebuild := false
	switch source {
	case BillingSourceHybrid:
		needRebuild = !pointsEligible
	case BillingSourceWallet:
		if pointsEligible {
			points, err := model.GetUserPoints(relayInfo.UserId, false)
			needRebuild = err == nil && points > 0
		}
	}
	if !needRebuild {
		return nil
	}

	requestedQuota := session.requestedQuotaValue()
	if err := session.RefundAndWaitForRetry(c); err != nil {
		return types.NewError(
			fmt.Errorf("重试切换渠道时退还旧预扣失败: %w", err),
			types.ErrorCodeUpdateDataError,
			types.ErrOptionWithSkipRetry(),
		)
	}
	resetRelayInfoFunding(relayInfo)
	if apiErr := PreConsumeBilling(c, requestedQuota, relayInfo); apiErr != nil {
		return apiErr
	}
	return nil
}

// walletPointsEligibleForChannel 与 NewBillingSession.tryWallet 的 useHybrid 条件一致，
// 但不包含用户积分余额判断（调用方按当前资金类型决定是否需要看余额）。
func walletPointsEligibleForChannel(group string, channelId int) bool {
	return operation_setting.GetPointsSetting().Enabled &&
		operation_setting.IsPointsEnabledForGroup(group) &&
		operation_setting.IsPointsEnabledForChannel(channelId)
}

// resetRelayInfoFunding 清掉上一次尝试同步到 RelayInfo 的资金归因字段，避免新会话
// 选择了另一类资金后仍残留订阅/权益信息进入日志或任务私有数据。
func resetRelayInfoFunding(info *relaycommon.RelayInfo) {
	info.Billing = nil
	info.BillingSource = ""
	info.FinalPreConsumedQuota = 0
	info.PointsConsumed = 0
	info.CreditConsumed = 0

	info.SubscriptionId = 0
	info.SubscriptionPreConsumed = 0
	info.SubscriptionPostDelta = 0
	info.SubscriptionPlanId = 0
	info.SubscriptionPlanTitle = ""
	info.SubscriptionAmountTotal = 0
	info.SubscriptionAmountUsedAfterPreConsume = 0

	info.EntitlementId = 0
	info.EntitlementPlanId = 0
	info.EntitlementPointsSpent = 0
	info.EntitlementPlanTitle = ""
	info.EntitlementLimitCount = 0
	info.EntitlementUsedCount = 0
	info.EntitlementFallback = nil
}

func (s *BillingSession) fundingSource() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settled || s.refunded || s.fundingSettled || s.funding == nil {
		return ""
	}
	return s.funding.Source()
}

func (s *BillingSession) requestedQuotaValue() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requestedQuota
}
