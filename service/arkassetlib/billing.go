package arkassetlib

import (
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// FeeQuota 金额换算，与 service/violation_fee.go calcViolationFeeQuota 同一口径：
// quota = round(price × QuotaPerYuan × groupRatio)。price<=0 或结果<=0 时全流程跳过。
func FeeQuota(price float64, ownerGroup string) int {
	if price <= 0 {
		return 0
	}
	groupRatio := ratio_setting.GetGroupRatio(ownerGroup)
	if groupRatio <= 0 {
		return 0
	}
	quota := decimal.NewFromFloat(price).
		Mul(decimal.NewFromInt(common.QuotaPerYuan)).
		Mul(decimal.NewFromFloat(groupRatio)).
		Round(0).
		IntPart()
	if quota <= 0 {
		return 0
	}
	return int(quota)
}

// Principal 一次素材库请求的认证主体。
type Principal struct {
	UserId         int // 认证用户（可能是子账号）
	OwnerId        int // 有效属主
	ReadOnly       bool
	TokenId        int
	TokenKey       string
	TokenName      string
	TokenUnlimited bool
	ViaToken       bool
	Group          string // 属主用户分组（计费倍率）
	// UsingGroup 审核等能力使用的生效分组：令牌指定了分组就用令牌分组，
	// 否则回退到属主用户分组（与 relay 的 UsingGroup 口径一致）。
	UsingGroup string
}

// PrecheckBalance 余额预检：钱包可用额（含授信）与令牌剩余额度都要够。
func PrecheckBalance(p Principal, quota int) *ActionError {
	if quota <= 0 {
		return nil
	}
	avail, err := model.GetLegacyWalletAvailableQuota(p.OwnerId)
	if err != nil || avail < int64(quota) {
		return NewActionError(CodeInsufficientBalance, "余额不足，请先充值", http.StatusForbidden)
	}
	if p.ViaToken && !p.TokenUnlimited && p.TokenId > 0 {
		token, err := model.GetTokenById(p.TokenId)
		if err != nil || token == nil {
			return NewActionError(CodeInsufficientBalance, "余额不足，请先充值", http.StatusForbidden)
		}
		if token.RemainQuota < quota {
			return NewActionError(CodeInsufficientBalance, "令牌额度不足", http.StatusForbidden)
		}
	}
	return nil
}

// Charge 扣费并记消费日志。返回实际冲销的授信（存入素材/会话行供退款拆分）。
// quota<=0 时全流程跳过（不写日志）。
func Charge(c *gin.Context, p Principal, quota int, modelName, content, upstreamID string, baseAmount float64) (credit int, err error) {
	if quota <= 0 {
		return 0, nil
	}
	credit, err = model.ChargeLegacyWallet(p.OwnerId, quota)
	if err != nil {
		return 0, err
	}
	if p.ViaToken && !p.TokenUnlimited && p.TokenId > 0 {
		if err := model.DecreaseTokenQuota(p.TokenId, p.TokenKey, quota); err != nil {
			// 令牌扣减失败不能让钱包已扣的钱悬空：按 credit 拆分原路退回。
			if _, rerr := service.RefundWalletQuotaWithCredit(p.OwnerId, quota, credit); rerr != nil {
				common.SysLog(fmt.Sprintf("ark asset: rollback wallet failed for user %d: %s", p.OwnerId, rerr.Error()))
			}
			return 0, err
		}
	}
	model.UpdateUserUsedQuotaAndRequestCount(p.OwnerId, quota)
	other := map[string]interface{}{
		"ark_asset_fee": true,
		"price_unit":    common.PriceUnitCNY,
		"base_amount":   baseAmount,
		"group_ratio":   ratio_setting.GetGroupRatio(p.Group),
		"upstream_id":   upstreamID,
	}
	model.RecordConsumeLog(c, p.OwnerId, model.RecordConsumeLogParams{
		ModelName:                 modelName,
		Content:                   content,
		Quota:                     quota,
		CreditConsumed:            credit,
		TokenId:                   p.TokenId,
		TokenName:                 p.TokenName,
		Group:                     p.Group,
		Other:                     other,
		RequiredForReconciliation: credit > 0,
	})
	return credit, nil
}

// RefundAsset 入库失败退款（仅入库）。以条件更新 Refunded 防重——对账任务每 30s 扫一轮，
// 并发/重复扫描不能把同一笔退两次。返回是否实际执行了退款。
func RefundAsset(asset *model.ArkAsset) (bool, error) {
	if asset.ChargedQuota <= 0 || asset.Refunded {
		return false, nil
	}
	// 条件更新抢占退款权：只有抢到的那一轮执行资金操作。
	// Unscoped：上游 NotFound 的对账路径先软删再退款，默认 scope 会把软删行
	// 过滤掉导致永远退不了款。
	res := model.DB.Unscoped().Model(&model.ArkAsset{}).
		Where("id = ? AND refunded = ?", asset.Id, false).
		Update("refunded", true)
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		return false, nil
	}
	quota := asset.ChargedQuota
	reduced, err := service.RefundWalletQuotaWithCredit(asset.UserId, quota, asset.ChargedCredit)
	if err != nil {
		// 资金操作失败：放回 Refunded 让下轮重试。极端情况下下一轮与本轮并发——
		// 条件更新保证只有一轮真正动手。
		model.DB.Unscoped().Model(&model.ArkAsset{}).Where("id = ?", asset.Id).Update("refunded", false)
		return false, err
	}
	if asset.ChargedTokenId > 0 {
		if token, terr := model.GetTokenById(asset.ChargedTokenId); terr == nil && token != nil {
			if err := model.IncreaseTokenQuota(asset.ChargedTokenId, token.Key, quota); err != nil {
				common.SysLog(fmt.Sprintf("ark asset: refund token quota failed for asset %d: %s", asset.Id, err.Error()))
			}
		}
	}
	model.UpdateUserUsedQuotaOnly(asset.UserId, -quota)
	uc, uerr := model.GetUserCache(asset.UserId)
	group := ""
	if uerr == nil {
		group = uc.Group
	}
	model.RecordTaskBillingLog(model.RecordTaskBillingLogParams{
		UserId:    asset.UserId,
		LogType:   model.LogTypeRefund,
		Content:   "素材入库退款",
		ModelName: "ark-asset-create",
		Quota:     quota,
		TokenId:   asset.ChargedTokenId,
		Group:     group,
		Other: map[string]interface{}{
			"ark_asset_fee":    true,
			"ark_asset_refund": true,
			"price_unit":       common.PriceUnitCNY,
			"upstream_id":      asset.UpstreamAssetId,
		},
		// 实际冲销的授信。与 Quota 同为正数，由对账侧按负消费净额化。
		CreditConsumed:            reduced,
		RequiredForReconciliation: reduced > 0,
	})
	return true, nil
}
