package service

import (
	"context"
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

func arkSeedanceTask(userID, channelID, quota int) *model.Task {
	task := makeTask(userID, channelID, quota, 0, BillingSourceWallet, 0)
	task.Platform = constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeVolcEngine))
	task.Properties.OriginModelName = "doubao-seedance-2-5-260628"
	price := 20.0
	task.PrivateData.BillingContext.OriginModelName = task.Properties.OriginModelName
	task.PrivateData.BillingContext.ArkVideoWebSearchPrice = &price
	task.PrivateData.BillingContext.GroupRatio = 1
	return task
}

func arkSeedanceResult() *relaycommon.TaskInfo {
	return &relaycommon.TaskInfo{
		Status:         model.TaskStatusSuccess,
		TotalTokens:    1_000_000,
		VideoToolUsage: map[string]int{"web_search": 2},
	}
}

func seedArkFunding(t *testing.T, userID, channelID int) {
	t.Helper()
	seedUser(t, userID, 200_000_000)
	seedChannel(t, channelID)
}

func TestPrepareArkVideoWebSearchChargeUsesFrozenPriceAndGroupRatio(t *testing.T) {
	task := arkSeedanceTask(1, 1, 0)
	task.PrivateData.BillingContext.GroupRatio = 0.5
	charge := prepareArkVideoWebSearchCharge(context.Background(), task, arkSeedanceResult())
	require.Equal(t, 2, charge.count)
	require.InDelta(t, 20.0, charge.price, 1e-9)
	// 2 / 1000 × ¥20 × 0.5 × QuotaPerYuan = 20,000,000。
	require.Equal(t, 20_000_000, charge.quota)
	require.Equal(t, 2, task.PrivateData.ArkVideoWebSearchCount)
}

func TestArkVideoWebSearchSurchargeOnTokenMatrixBranch(t *testing.T) {
	truncate(t)
	seedArkFunding(t, 9101, 9101)
	task := arkSeedanceTask(9101, 9101, 1_000_000)
	task.PrivateData.UpstreamTaskID = "cgt-test-upstream"
	task.PrivateData.BillingContext.DeferredUsage = true
	task.PrivateData.BillingContext.VideoBilling = &model.TaskVideoBilling{
		Mode: "token", UnitPrice: 0.001, Resolution: "1080p", PreconsumeTokensEst: 12345,
	}
	settleTaskBillingOnComplete(context.Background(), &mockAdaptor{}, task, arkSeedanceResult())
	// token 矩阵 1m × ¥0.001/1m = 1,000,000；附加 2×20/1000 = 40,000,000。
	require.Equal(t, 41_000_000, task.Quota)
	log := getLastLog(t)
	require.NotNil(t, log)
	require.Contains(t, log.Other, "ark_video_web_search_count")
	require.Contains(t, log.Content, "视频联网搜索 2 次 × ¥0.02 = ¥0.04")
	require.Contains(t, log.Content, "预扣估算tokens=12345")
	require.Contains(t, log.Other, `"upstream_task_id":"cgt-test-upstream"`)
	require.NotContains(t, log.Content, "ark_video_web_search附加")
}

func TestArkVideoWebSearchChargeAllowsAliasModelName(t *testing.T) {
	truncate(t)
	seedArkFunding(t, 9103, 9103)
	task := arkSeedanceTask(9103, 9103, 1_000_000)
	task.Properties.OriginModelName = "seedance-alias"
	task.PrivateData.BillingContext.OriginModelName = "seedance-alias"

	charge := prepareArkVideoWebSearchCharge(context.Background(), task, arkSeedanceResult())
	require.Equal(t, 2, charge.count)
	require.Equal(t, 40_000_000, charge.quota)
	require.False(t, charge.missing)
}

func TestArkVideoWebSearchSurchargeOnLegacyTokenBranch(t *testing.T) {
	truncate(t)
	seedArkFunding(t, 9102, 9102)
	task := arkSeedanceTask(9102, 9102, 1)
	task.PrivateData.BillingContext.PricingCurrency = "CNY"
	task.PrivateData.BillingContext.ModelRatio = 0.001
	settleTaskBillingOnComplete(context.Background(), &mockAdaptor{}, task, arkSeedanceResult())
	// legacy token：1m × 0.001 × 1000 = 1,000,000；附加 40,000,000。
	require.Equal(t, 41_000_000, task.Quota)
}

func TestArkVideoWebSearchSurchargeOnAdaptorBranch(t *testing.T) {
	truncate(t)
	seedArkFunding(t, 9103, 9103)
	task := arkSeedanceTask(9103, 9103, 1)
	settleTaskBillingOnComplete(context.Background(), &mockAdaptor{adjustReturn: 1000}, task, arkSeedanceResult())
	require.Equal(t, 40_001_000, task.Quota)
}

func TestArkVideoWebSearchSurchargeOnPerCallBranch(t *testing.T) {
	truncate(t)
	seedArkFunding(t, 9104, 9104)
	task := arkSeedanceTask(9104, 9104, 1000)
	task.PrivateData.BillingContext.PerCallBilling = true
	settleTaskBillingOnComplete(context.Background(), &mockAdaptor{}, task, arkSeedanceResult())
	require.Equal(t, 40_001_000, task.Quota)
	log := getLastLog(t)
	require.NotNil(t, log)
	require.Contains(t, log.Content, "视频联网搜索 2 次 × ¥0.02 = ¥0.04")
}

func TestArkVideoWebSearchMissingFrozenPriceBillsZero(t *testing.T) {
	truncate(t)
	seedArkFunding(t, 9105, 9105)
	task := arkSeedanceTask(9105, 9105, 1000)
	task.PrivateData.BillingContext.PerCallBilling = true
	task.PrivateData.BillingContext.ArkVideoWebSearchPrice = nil
	settleTaskBillingOnComplete(context.Background(), &mockAdaptor{}, task, arkSeedanceResult())
	require.Equal(t, 1000, task.Quota)
}

func TestArkVideoWebSearchFrozenPriceDoesNotFollowLivePrice(t *testing.T) {
	task := arkSeedanceTask(1, 1, 0)
	frozen := *task.PrivateData.BillingContext.ArkVideoWebSearchPrice
	charge1 := prepareArkVideoWebSearchCharge(context.Background(), task, arkSeedanceResult())

	cfg := config.GlobalConfig.Get("tool_price_setting").(*operation_setting.ToolPriceSetting)
	oldPrices := cfg.Prices
	t.Cleanup(func() {
		cfg.Prices = oldPrices
		operation_setting.RebuildToolPriceIndex()
	})
	changed := make(map[string]float64, len(oldPrices)+1)
	for key, value := range oldPrices {
		changed[key] = value
	}
	changed["ark_video_web_search"] = 999
	cfg.Prices = changed
	operation_setting.RebuildToolPriceIndex()

	charge2 := prepareArkVideoWebSearchCharge(context.Background(), task, arkSeedanceResult())
	require.Equal(t, charge1.quota, charge2.quota)
	require.Equal(t, int((2*frozen/1000)*common.QuotaPerYuan), charge2.quota)
	require.NotEqual(t, int((2*999/1000)*common.QuotaPerYuan), charge2.quota)
}

func TestArkVideoWebSearchSurchargeOnAggregateParentMatrixBranch(t *testing.T) {
	truncate(t)
	seedArkFunding(t, 9106, 9106)
	task := arkSeedanceTask(9106, 9106, 1_000_000)
	task.PrivateData.BillingContext.DeferredUsage = true
	task.PrivateData.BillingContext.VideoBilling = &model.TaskVideoBilling{
		Mode: "token", UnitPrice: 0.001, Resolution: "1080p",
	}
	task.PrivateData.Aggregate = &model.TaskAggregateInfo{
		Stage:                2,
		Stage1BillableTokens: 1_000_000,
		Stage1TotalTokens:    1_000_000,
		Stage1VideoToolUsage: map[string]int{"web_search": 2},
	}
	settleTaskBillingOnComplete(context.Background(), &mockAdaptor{}, task, &relaycommon.TaskInfo{Status: model.TaskStatusSuccess})
	require.Equal(t, 41_000_000, task.Quota)
}
