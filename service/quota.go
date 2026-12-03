package service

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type TokenDetails struct {
	TextTokens  int
	AudioTokens int
}

type QuotaInfo struct {
	InputDetails  TokenDetails
	OutputDetails TokenDetails
	ModelName     string
	UsePrice      bool
	ModelPrice    float64
	ModelRatio    float64
	GroupRatio    float64
	// TimeFactors 是命中时段的分量系数表；整单只乘 input，其余分量折进各自倍率。
	TimeFactors map[string]float64
}

func hasCustomModelRatio(modelName string, currentRatio float64) bool {
	defaultRatio, exists := ratio_setting.GetDefaultModelRatioMap()[modelName]
	if !exists {
		return true
	}
	return currentRatio != defaultRatio
}

func calculateAudioQuota(info QuotaInfo, snapshot ...types.PriceData) int {
	if info.UsePrice {
		modelPrice := decimal.NewFromFloat(info.ModelPrice)
		// 按次价是人民币，直接 × QuotaPerYuan 得 quota。
		// per_call 分量系数与预扣侧同一约定（ScaleComponent = f_percall / f_input）。
		dQuotaPerYuan := decimal.NewFromInt(common.QuotaPerYuan)
		groupRatio := decimal.NewFromFloat(info.GroupRatio)

		quota := modelPrice.Mul(dQuotaPerYuan).Mul(groupRatio).
			Mul(decimal.NewFromFloat(types.ScaleComponent("per_call", info.TimeFactors)))
		return int(quota.Round(0).IntPart())
	}

	// 输出侧时段系数与输入侧不同时（如闲时输入 5 折、输出 8.75 折），
	// 差额在这里折进 completion_ratio —— 整单乘的是输入侧系数。
	completionRatio := decimal.NewFromFloat(
		ratio_setting.GetCompletionRatio(info.ModelName) *
			types.ScaleComponent("output", info.TimeFactors),
	)
	audioRatio := decimal.NewFromFloat(ratio_setting.GetAudioRatio(info.ModelName) * types.ScaleComponent("audio_input", info.TimeFactors))
	audioCompletionRatio := decimal.NewFromFloat(ratio_setting.GetAudioCompletionRatio(info.ModelName) * types.ScaleComponent("audio_output", info.TimeFactors) / types.ScaleComponent("audio_input", info.TimeFactors))
	if len(snapshot) != 0 && snapshot[0].PricingCurrency != "" {
		completionRatio = decimal.NewFromFloat(snapshot[0].CompletionRatio)
		audioRatio = decimal.NewFromFloat(snapshot[0].AudioRatio)
		audioCompletionRatio = decimal.NewFromFloat(snapshot[0].AudioCompletionRatio)
	}

	groupRatio := decimal.NewFromFloat(info.GroupRatio)
	modelRatio := decimal.NewFromFloat(info.ModelRatio)
	// 倍率路径：与 service/text_quota.go 同一约定，倍率是「¥/百万 tokens」，
	// 乘 QuotaPerMillionTokens（=1000）才是 quota/token。
	ratio := groupRatio.Mul(modelRatio).Mul(decimal.NewFromInt(common.QuotaPerMillionTokens))

	inputTextTokens := decimal.NewFromInt(int64(info.InputDetails.TextTokens))
	outputTextTokens := decimal.NewFromInt(int64(info.OutputDetails.TextTokens))
	inputAudioTokens := decimal.NewFromInt(int64(info.InputDetails.AudioTokens))
	outputAudioTokens := decimal.NewFromInt(int64(info.OutputDetails.AudioTokens))

	quota := decimal.Zero
	quota = quota.Add(inputTextTokens)
	quota = quota.Add(outputTextTokens.Mul(completionRatio))
	quota = quota.Add(inputAudioTokens.Mul(audioRatio))
	quota = quota.Add(outputAudioTokens.Mul(audioRatio).Mul(audioCompletionRatio))

	quota = quota.Mul(ratio)

	// If ratio is not zero and quota is less than or equal to zero, set quota to 1
	if !ratio.IsZero() && quota.LessThanOrEqual(decimal.Zero) {
		quota = decimal.NewFromInt(1)
	}

	return int(quota.Round(0).IntPart())
}

func realtimeTieredParams(usage *dto.RealtimeUsage) billingexpr.TokenParams {
	return billingexpr.TokenParams{
		P:   float64(usage.InputTokens),
		C:   float64(usage.OutputTokens),
		Len: float64(usage.InputTokens),
	}
}

func PreWssConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, _ *dto.RealtimeUsage, totalUsage *dto.RealtimeUsage) error {
	if snap := relayInfo.TieredBillingSnapshot; snap != nil {
		var input billingexpr.RequestInput
		if relayInfo.BillingRequestInput != nil {
			input = *relayInfo.BillingRequestInput
		}
		result, err := billingexpr.ComputeTieredQuotaWithRequest(snap, realtimeTieredParams(totalUsage), input)
		if err != nil {
			return err
		}
		if result.ActualQuotaAfterGroup == 0 {
			return nil
		}
		if relayInfo.Billing == nil {
			return fmt.Errorf("realtime tiered billing session is unavailable")
		}
		return relayInfo.Billing.Reserve(result.ActualQuotaAfterGroup)
	}
	if relayInfo.UsePrice || relayInfo.PriceData.UsePrice || totalUsage.TotalTokens == 0 {
		return nil
	}
	quota := realtimeAudioQuota(relayInfo, relayInfo.OriginModelName, totalUsage)
	if quota == 0 {
		return nil
	}
	if relayInfo.Billing == nil {
		return fmt.Errorf("realtime billing session is unavailable")
	}
	if err := relayInfo.Billing.Reserve(quota); err != nil {
		return err
	}
	logger.LogInfo(ctx, fmt.Sprintf("realtime streaming reserve quota success, total quota: %d", quota))
	return nil
}

func realtimeAudioQuota(info *relaycommon.RelayInfo, modelName string, usage *dto.RealtimeUsage) int {
	price := info.PriceData
	return calculateAudioQuota(QuotaInfo{
		InputDetails:  TokenDetails{TextTokens: usage.InputTokenDetails.TextTokens, AudioTokens: usage.InputTokenDetails.AudioTokens},
		OutputDetails: TokenDetails{TextTokens: usage.OutputTokenDetails.TextTokens, AudioTokens: usage.OutputTokenDetails.AudioTokens},
		ModelName:     modelName,
		UsePrice:      price.UsePrice,
		ModelPrice:    price.ModelPrice,
		ModelRatio:    price.ModelRatio,
		GroupRatio:    price.GroupRatioInfo.GroupRatio,
		TimeFactors:   price.GroupRatioInfo.TimeFactors,
	}, price)
}

func PostWssConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, modelName string,
	usage *dto.RealtimeUsage, extraContent string) {

	var tieredResult *billingexpr.TieredResult
	tieredParams := realtimeTieredParams(usage)
	tieredParams = FillTieredRuntimeTokenParams(relayInfo, usage.InputTokens, usage.InputTokenDetails.CachedTokens, usage.OutputTokens, tieredParams)
	tieredOk, tieredQuota, tieredRes := TryTieredSettle(relayInfo, tieredParams)
	if tieredOk {
		tieredResult = tieredRes
	}

	useTimeSeconds := time.Now().Unix() - relayInfo.StartTime.Unix()
	tokenName := ctx.GetString("token_name")
	completionRatio := decimal.NewFromFloat(
		ratio_setting.GetCompletionRatio(modelName) *
			types.ScaleComponent(
				"output",
				relayInfo.PriceData.GroupRatioInfo.TimeFactors,
			),
	)
	tf := relayInfo.PriceData.GroupRatioInfo.TimeFactors
	audioRatio := decimal.NewFromFloat(ratio_setting.GetAudioRatio(relayInfo.OriginModelName) * types.ScaleComponent("audio_input", tf))
	audioCompletionRatio := decimal.NewFromFloat(ratio_setting.GetAudioCompletionRatio(modelName) * types.ScaleComponent("audio_output", tf) / types.ScaleComponent("audio_input", tf))

	modelRatio := relayInfo.PriceData.ModelRatio
	groupRatio := relayInfo.PriceData.GroupRatioInfo.GroupRatio
	modelPrice := relayInfo.PriceData.ModelPrice
	usePrice := relayInfo.PriceData.UsePrice

	quota := realtimeAudioQuota(relayInfo, modelName, usage)
	if tieredOk {
		quota = tieredQuota
	}

	totalTokens := usage.TotalTokens
	var logContent string
	if !usePrice {
		logContent = fmt.Sprintf("模型倍率 %.2f，补全倍率 %.2f，音频倍率 %.2f，音频补全倍率 %.2f，分组倍率 %.2f",
			modelRatio, completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), groupRatio)
	} else {
		logContent = fmt.Sprintf("模型价格 %.2f，分组倍率 %.2f", modelPrice, groupRatio)
	}

	// record all the consume log even if quota is 0
	if totalTokens == 0 {
		// in this case, must be some error happened
		// we cannot just return, because we may have to return the pre-consumed quota
		quota = 0
		logContent += "（可能是上游超时）"
		logger.LogError(ctx, fmt.Sprintf("total tokens is 0, cannot consume quota, userId %d, channelId %d, "+
			"tokenId %d, model %s， pre-consumed quota %d", relayInfo.UserId, relayInfo.ChannelId, relayInfo.TokenId, modelName, relayInfo.FinalPreConsumedQuota))
	} else {
		model.UpdateUserUsedQuotaAndRequestCount(relayInfo.UserId, quota)
		model.UpdateChannelUsedQuota(relayInfo.ChannelId, quota)
	}

	if err := SettleBilling(ctx, relayInfo, quota); err != nil {
		logger.LogError(ctx, "error settling billing: "+err.Error())
	}

	logModel := modelName
	if extraContent != "" {
		logContent += ", " + extraContent
	}
	other := GenerateWssOtherInfo(ctx, relayInfo, usage, modelRatio, groupRatio,
		completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), modelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	if tieredResult != nil {
		InjectTieredBillingInfo(other, relayInfo, tieredResult)
	}
	model.RecordConsumeLog(ctx, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     usage.InputTokens,
		CompletionTokens: usage.OutputTokens,
		ModelName:        logModel,
		TokenName:        tokenName,
		Quota:            quota,
		PointsConsumed:   relayInfo.PointsConsumed,
		CreditConsumed:   relayInfo.CreditConsumed,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeSeconds:   int(useTimeSeconds),
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	})
}

func CalcOpenRouterCacheCreateTokens(usage dto.Usage, priceData types.PriceData) int {
	if priceData.CacheCreationRatio == 1 {
		return 0
	}
	// 语义是「倍率 → 人民币/token」：倍率是 ¥/百万 tokens，所以 ratio / 10⁶ = ¥/token。
	// 与内部记账单位（QuotaPerYuan / QuotaPerUnit）无关。
	quotaPrice := priceData.ModelRatio / 1_000_000
	promptCacheCreatePrice := quotaPrice * priceData.CacheCreationRatio
	promptCacheReadPrice := quotaPrice * priceData.CacheRatio
	completionPrice := quotaPrice * priceData.CompletionRatio

	cost, ok := usage.Cost.(float64)
	if !ok || cost <= 0 || priceData.UpstreamCostFX <= 0 || quotaPrice <= 0 {
		return -1
	}
	cost *= priceData.UpstreamCostFX
	totalPromptTokens := float64(usage.PromptTokens)
	completionTokens := float64(usage.CompletionTokens)
	promptCacheReadTokens := float64(usage.PromptTokensDetails.CachedTokens)

	return int(math.Round((cost -
		totalPromptTokens*quotaPrice +
		promptCacheReadTokens*(quotaPrice-promptCacheReadPrice) -
		completionTokens*completionPrice) /
		(promptCacheCreatePrice - quotaPrice)))
}

func PostAudioConsumeQuota(ctx *gin.Context, relayInfo *relaycommon.RelayInfo, usage *dto.Usage, extraContent string) {

	var tieredUsedVars map[string]bool
	if snap := relayInfo.TieredBillingSnapshot; snap != nil {
		tieredUsedVars = billingexpr.UsedVars(snap.ExprString)
	}
	var tieredResult *billingexpr.TieredResult
	tieredParams := BuildTieredTokenParams(usage, false, tieredUsedVars)
	tieredParams = FillTieredRuntimeParams(relayInfo, usage, tieredParams)
	tieredOk, tieredQuota, tieredRes := TryTieredSettle(relayInfo, tieredParams)
	if tieredOk {
		tieredResult = tieredRes
	}

	useTimeSeconds := time.Now().Unix() - relayInfo.StartTime.Unix()
	textInputTokens := usage.PromptTokensDetails.TextTokens
	textOutTokens := usage.CompletionTokenDetails.TextTokens

	audioInputTokens := usage.PromptTokensDetails.AudioTokens
	audioOutTokens := usage.CompletionTokenDetails.AudioTokens

	tokenName := ctx.GetString("token_name")
	completionRatio := decimal.NewFromFloat(
		ratio_setting.GetCompletionRatio(relayInfo.OriginModelName) *
			types.ScaleComponent(
				"output",
				relayInfo.PriceData.GroupRatioInfo.TimeFactors,
			),
	)
	tf := relayInfo.PriceData.GroupRatioInfo.TimeFactors
	audioRatio := decimal.NewFromFloat(ratio_setting.GetAudioRatio(relayInfo.OriginModelName) * types.ScaleComponent("audio_input", tf))
	audioCompletionRatio := decimal.NewFromFloat(ratio_setting.GetAudioCompletionRatio(relayInfo.OriginModelName) * types.ScaleComponent("audio_output", tf) / types.ScaleComponent("audio_input", tf))

	modelRatio := relayInfo.PriceData.ModelRatio
	groupRatio := relayInfo.PriceData.GroupRatioInfo.GroupRatio
	modelPrice := relayInfo.PriceData.ModelPrice
	usePrice := relayInfo.PriceData.UsePrice

	quotaInfo := QuotaInfo{
		InputDetails: TokenDetails{
			TextTokens:  textInputTokens,
			AudioTokens: audioInputTokens,
		},
		OutputDetails: TokenDetails{
			TextTokens:  textOutTokens,
			AudioTokens: audioOutTokens,
		},
		ModelName:   relayInfo.OriginModelName,
		UsePrice:    usePrice,
		ModelRatio:  modelRatio,
		GroupRatio:  groupRatio,
		TimeFactors: relayInfo.PriceData.GroupRatioInfo.TimeFactors,
	}

	quota := calculateAudioQuota(quotaInfo, relayInfo.PriceData)
	if tieredOk {
		quota = tieredQuota
	}

	totalTokens := usage.TotalTokens
	var logContent string
	if !usePrice {
		logContent = fmt.Sprintf("模型倍率 %.2f，补全倍率 %.2f，音频倍率 %.2f，音频补全倍率 %.2f，分组倍率 %.2f",
			modelRatio, completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), groupRatio)
	} else {
		logContent = fmt.Sprintf("模型价格 %.2f，分组倍率 %.2f", modelPrice, groupRatio)
	}

	// record all the consume log even if quota is 0
	if totalTokens == 0 {
		// in this case, must be some error happened
		// we cannot just return, because we may have to return the pre-consumed quota
		quota = 0
		logContent += "（可能是上游超时）"
		logger.LogError(ctx, fmt.Sprintf("total tokens is 0, cannot consume quota, userId %d, channelId %d, "+
			"tokenId %d, model %s， pre-consumed quota %d", relayInfo.UserId, relayInfo.ChannelId, relayInfo.TokenId, relayInfo.OriginModelName, relayInfo.FinalPreConsumedQuota))
	} else {
		model.UpdateUserUsedQuotaAndRequestCount(relayInfo.UserId, quota)
		model.UpdateChannelUsedQuota(relayInfo.ChannelId, quota)
	}

	if err := SettleBilling(ctx, relayInfo, quota); err != nil {
		logger.LogError(ctx, "error settling billing: "+err.Error())
	}

	logModel := relayInfo.OriginModelName
	if extraContent != "" {
		logContent += ", " + extraContent
	}
	other := GenerateAudioOtherInfo(ctx, relayInfo, usage, modelRatio, groupRatio,
		completionRatio.InexactFloat64(), audioRatio.InexactFloat64(), audioCompletionRatio.InexactFloat64(), modelPrice, relayInfo.PriceData.GroupRatioInfo.GroupSpecialRatio)
	if tieredResult != nil {
		InjectTieredBillingInfo(other, relayInfo, tieredResult)
	}
	model.RecordConsumeLog(ctx, relayInfo.UserId, model.RecordConsumeLogParams{
		ChannelId:        relayInfo.ChannelId,
		PromptTokens:     usage.PromptTokens,
		CompletionTokens: usage.CompletionTokens,
		ModelName:        logModel,
		TokenName:        tokenName,
		Quota:            quota,
		PointsConsumed:   relayInfo.PointsConsumed,
		CreditConsumed:   relayInfo.CreditConsumed,
		Content:          logContent,
		TokenId:          relayInfo.TokenId,
		UseTimeSeconds:   int(useTimeSeconds),
		IsStream:         relayInfo.IsStream,
		Group:            relayInfo.UsingGroup,
		Other:            other,
	})
	gopool.Go(func() {
		perfmetrics.RecordRelaySample(relayInfo, true, int64(usage.CompletionTokens))
	})
}

func PreConsumeTokenQuota(relayInfo *relaycommon.RelayInfo, quota int) error {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	if relayInfo.IsPlayground {
		return nil
	}
	//if relayInfo.TokenUnlimited {
	//	return nil
	//}
	token, err := model.GetTokenByKey(relayInfo.TokenKey, false)
	if err != nil {
		return err
	}
	if !relayInfo.TokenUnlimited && token.RemainQuota < quota {
		return fmt.Errorf("token quota is not enough, token remain quota: %s, need quota: %s", logger.FormatQuota(token.RemainQuota), logger.FormatQuota(quota))
	}
	err = model.DecreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, quota)
	if err != nil {
		return err
	}
	return nil
}

func PostConsumeQuota(relayInfo *relaycommon.RelayInfo, quota int, preConsumedQuota int, sendEmail bool) (bool, error) {
	return postConsumeQuota(relayInfo, quota, preConsumedQuota, sendEmail, model.ChargeLegacyWallet)
}

func postConsumeQuota(relayInfo *relaycommon.RelayInfo, quota int, preConsumedQuota int, sendEmail bool, chargeWallet func(int, int) (int, error)) (funded bool, err error) {
	// 1) Consume from wallet quota OR subscription item
	if relayInfo != nil && relayInfo.BillingSource == BillingSourceSubscription {
		if relayInfo.SubscriptionId == 0 {
			return false, errors.New("subscription id is missing")
		}
		delta := int64(quota)
		if delta != 0 {
			if err := model.PostConsumeUserSubscriptionDelta(relayInfo.SubscriptionId, delta); err != nil {
				return false, err
			}
			relayInfo.SubscriptionPostDelta += delta
		}
	} else {
		// Wallet
		if quota > 0 {
			var credit int
			credit, err = chargeWallet(relayInfo.UserId, quota)
			relayInfo.CreditConsumed += credit
		} else {
			err = model.IncreaseUserQuota(relayInfo.UserId, -quota, false)
		}
		if err != nil {
			return false, err
		}
	}

	if !relayInfo.IsPlayground {
		if quota > 0 {
			err = model.DecreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, quota)
		} else {
			err = model.IncreaseTokenQuota(relayInfo.TokenId, relayInfo.TokenKey, -quota)
		}
		if err != nil {
			return true, err
		}
	}

	if sendEmail {
		if (quota + preConsumedQuota) != 0 {
			checkAndSendQuotaNotify(relayInfo, quota, preConsumedQuota)
		}
	}

	return true, nil
}

// shouldSendWalletQuotaWarn 判断这次结算是否要发「额度即将用尽」。
//
// consumeQuota 里可能含由营销积分抵扣的部分，那部分钱包一分没动。拿整笔去减
// 钱包余额，会让「0 元 + 有积分」的用户在每一笔成功请求后都收到余额不足提醒——
// 与 entitlement 分支跳过告警是同一个理由（误报比不报更糟）。
// 结算把积分向上取整到整积分时 pointsConsumed 可能略大于总额，此时钱包支出为 0。
func shouldSendWalletQuotaWarn(userQuota int, consumeQuota int, pointsConsumed int, threshold int) bool {
	walletConsume := consumeQuota - pointsConsumed
	if walletConsume <= 0 {
		return false
	}
	return userQuota-walletConsume < threshold
}

// quotaRemindMuted 判断额度提醒是否整体静音：运营关掉全局开关，或用户自己没有订阅。
// 两层开关是 AND 关系：全局关 = 一律不发；全局开 = 只发给主动打开了「接收额度提醒」
// 的用户。两种途径都只影响「发不发」，不影响阈值本身。
func quotaRemindMuted(userSetting dto.UserSetting) bool {
	return !common.QuotaRemindEnabled || !userSetting.QuotaRemindEnabled
}

func checkAndSendQuotaNotify(relayInfo *relaycommon.RelayInfo, quota int, preConsumedQuota int) {
	if quotaRemindMuted(relayInfo.UserSetting) {
		return
	}
	gopool.Go(func() {
		userSetting := relayInfo.UserSetting
		threshold := common.QuotaRemindThreshold
		if userSetting.QuotaWarningThreshold != 0 {
			threshold = int(userSetting.QuotaWarningThreshold)
		}

		quotaTooLow := shouldSendWalletQuotaWarn(relayInfo.UserQuota, quota+preConsumedQuota, relayInfo.PointsConsumed, threshold)
		if quotaTooLow {
			prompt := "您的额度即将用尽"
			topUpLink := fmt.Sprintf("%s/console/topup", system_setting.ServerAddress)

			// 根据通知方式生成不同的内容格式
			var content string
			var values []interface{}

			notifyType := userSetting.NotifyType
			if notifyType == "" {
				notifyType = dto.NotifyTypeEmail
			}

			if notifyType == dto.NotifyTypeBark {
				// Bark推送使用简短文本，不支持HTML
				content = "{{value}}，剩余额度：{{value}}，请及时充值"
				values = []interface{}{prompt, logger.FormatQuota(relayInfo.UserQuota)}
			} else if notifyType == dto.NotifyTypeGotify {
				content = "{{value}}，当前剩余额度为 {{value}}，请及时充值。"
				values = []interface{}{prompt, logger.FormatQuota(relayInfo.UserQuota)}
			} else {
				// 默认内容格式，适用于Email和Webhook（支持HTML）
				content = "{{value}}，当前剩余额度为 {{value}}，为了不影响您的使用，请及时充值。<br/>充值链接：<a href='{{value}}'>{{value}}</a>"
				values = []interface{}{prompt, logger.FormatQuota(relayInfo.UserQuota), topUpLink, topUpLink}
			}

			err := NotifyUser(relayInfo.UserId, relayInfo.UserEmail, relayInfo.UserSetting, dto.NewNotify(dto.NotifyTypeQuotaExceed, prompt, content, values))
			if err != nil {
				common.SysError(fmt.Sprintf("failed to send quota notify to user %d: %s", relayInfo.UserId, err.Error()))
			}
		}
	})
}

func checkAndSendSubscriptionQuotaNotify(relayInfo *relaycommon.RelayInfo) {
	if relayInfo == nil || quotaRemindMuted(relayInfo.UserSetting) {
		return
	}
	gopool.Go(func() {
		if relayInfo.SubscriptionId == 0 || relayInfo.SubscriptionAmountTotal <= 0 {
			return
		}

		userSetting := relayInfo.UserSetting
		threshold := common.QuotaRemindThreshold
		if userSetting.QuotaWarningThreshold != 0 {
			threshold = int(userSetting.QuotaWarningThreshold)
		}

		usedAfter := relayInfo.SubscriptionAmountUsedAfterPreConsume + relayInfo.SubscriptionPostDelta
		remaining := relayInfo.SubscriptionAmountTotal - usedAfter
		if remaining >= int64(threshold) {
			return
		}

		prompt := "您的订阅额度即将用尽"
		topUpLink := fmt.Sprintf("%s/console/topup", system_setting.ServerAddress)

		var content string
		var values []interface{}
		notifyType := userSetting.NotifyType
		if notifyType == "" {
			notifyType = dto.NotifyTypeEmail
		}

		if notifyType == dto.NotifyTypeBark {
			content = "{{value}}，剩余额度：{{value}}，请及时充值"
			values = []interface{}{prompt, logger.FormatQuota(int(remaining))}
		} else if notifyType == dto.NotifyTypeGotify {
			content = "{{value}}，当前剩余额度为 {{value}}，请及时充值。"
			values = []interface{}{prompt, logger.FormatQuota(int(remaining))}
		} else {
			content = "{{value}}，当前剩余额度为 {{value}}，为了不影响您的使用，请及时充值。<br/>充值链接：<a href='{{value}}'>{{value}}</a>"
			values = []interface{}{prompt, logger.FormatQuota(int(remaining)), topUpLink, topUpLink}
		}

		if err := NotifyUser(relayInfo.UserId, relayInfo.UserEmail, relayInfo.UserSetting, dto.NewNotify(dto.NotifyTypeQuotaExceed, prompt, content, values)); err != nil {
			common.SysError(fmt.Sprintf("failed to send subscription quota notify to user %d: %s", relayInfo.UserId, err.Error()))
		}
	})
}
