package service

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

// 按量计费的异步图片任务要按引擎实测的分量用量结算，口径与同步链路一致。
//
// 回归的是一笔真实账单：minimax-h3-image 4K 1:1（引擎报 input 10 / output 16384，
// 模型倍率 ¥15/1M、输出 1.6667 倍、分组-模型规则 0.4x）在体验区（走异步）被扣了
// ¥1.5，而同步 /v1 同一请求只扣 ¥0.1639——预扣锚点 25 万 tokens 成了终值。
func TestImageTaskSettlesByMeasuredUsage(t *testing.T) {
	truncate(t)
	seedUser(t, 1, 0)
	seedToken(t, 1, 1, "sk-image-billing", 0)
	seedChannel(t, 1)

	const (
		modelRatio      = 15.0                                                                  // ¥15 / 1M tokens（输入价）
		groupRatio      = 0.4                                                                   // 分组-模型专属规则
		completionRatio = 1.6666666666666667                                                    // ¥25 / 1M tokens
		imageRatio      = 0.6666666666666666                                                    // ¥10 / 1M tokens
		preConsumed     = int(250_000 * modelRatio * common.QuotaPerMillionTokens * groupRatio) // ¥1.5
		expectedQuota   = 163_900_000                                                           // ¥0.1639
	)

	task := makeTask(1, 1, preConsumed, 1, BillingSourceWallet, 0)
	task.APIProtocol = model.TaskAPIProtocolImage
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelRatio:      modelRatio,
		GroupRatio:      groupRatio,
		CompletionRatio: completionRatio,
		ImageRatio:      imageRatio,
		OriginModelName: "minimax-h3-image",
		PriceUnit:       common.PriceUnitCNY,
		DeferredUsage:   true,
	}
	require.NoError(t, model.DB.Create(task).Error)

	settled := recalculateImageTaskQuotaByUsage(context.Background(), task, &relaycommon.TaskInfo{
		PromptTokens:     10,
		CompletionTokens: 16384,
		TotalTokens:      16394,
		ImageTokens:      0,
	})
	require.True(t, settled, "引擎报了用量就必须走实测结算，不能落回预扣锚点")
	require.Equal(t, expectedQuota, task.Quota)

	// 延迟记账：这一条终值日志是整单唯一的记账记录，输入/输出列都要带上，
	// 否则前端拼不出「tokens × 单价 × 倍率 = 金额」，对账也无法逐项核对。
	log := getLastLog(t)
	require.NotNil(t, log)
	require.Equal(t, expectedQuota, log.Quota)
	require.Equal(t, 10, log.PromptTokens)
	require.Equal(t, 16384, log.CompletionTokens)

	// 回显的快照要能撑起查询端点。
	require.NotNil(t, task.PrivateData.BilledUsage)
	require.Equal(t, 16384, task.PrivateData.BilledUsage.CompletionTokens)
}

// 引擎没报用量（老门面 / 空 usage）时不能伪造：结算侧必须放行给兜底，
// 否则会拿 0 当实测把一单真实消耗记成免费。
func TestImageTaskWithoutUsageFallsBack(t *testing.T) {
	truncate(t)
	seedUser(t, 1, 0)
	seedChannel(t, 1)

	task := makeTask(1, 1, 1_500_000_000, 0, BillingSourceWallet, 0)
	task.APIProtocol = model.TaskAPIProtocolImage
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelRatio:      15,
		GroupRatio:      0.4,
		CompletionRatio: 1.6666666666666667,
		OriginModelName: "minimax-h3-image",
		DeferredUsage:   true,
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.False(t, recalculateImageTaskQuotaByUsage(context.Background(), task, &relaycommon.TaskInfo{
		TotalTokens: 0,
	}))
}

// 按次计费的图片任务（dall-e 那类）不该被这条路径接管：它们的价在提交时就定死了。
func TestImageTaskPerCallBillingIsNotRecomputed(t *testing.T) {
	truncate(t)
	seedUser(t, 1, 0)
	seedChannel(t, 1)

	task := makeTask(1, 1, 1_000, 0, BillingSourceWallet, 0)
	task.APIProtocol = model.TaskAPIProtocolImage
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelPrice:      0.02,
		GroupRatio:      1,
		PerCallBilling:  true,
		OriginModelName: "dall-e-3",
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.False(t, recalculateImageTaskQuotaByUsage(context.Background(), task, &relaycommon.TaskInfo{
		PromptTokens:     1,
		CompletionTokens: 0,
	}))
	_ = time.Now()
}

// 提交侧与结算侧的延迟记账判据必须成对：提交时不记账，结算时才记账。
// 两边不一致的后果是「记两次」或「一次都不记」。
func TestDeferredUsageBillingPairsImageTask(t *testing.T) {
	image := &relaycommon.RelayInfo{
		RelayMode:     relayconstant.RelayModeImageSubmit,
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		PriceData:     types.PriceData{ModelRatio: 15},
	}
	require.True(t, IsDeferredUsageBilling(image), "按量计费的异步图片要走延迟记账")

	perCall := &relaycommon.RelayInfo{
		RelayMode:     relayconstant.RelayModeImageSubmit,
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		PriceData:     types.PriceData{ModelPrice: 0.02, UsePrice: true},
	}
	require.False(t, IsDeferredUsageBilling(perCall), "按次计费的图片在提交时就定死了价")

	task := &model.Task{
		PrivateData: model.TaskPrivateData{BillingContext: &model.TaskBillingContext{DeferredUsage: true}},
	}
	require.True(t, isDeferredTaskUsageBilling(task))

	// 存量任务（本次改动前提交）没有 DeferredUsage，必须沿用原视频矩阵判据，
	// 否则它们会在结算侧被当成「提交时已记账」而只补差额——账上凭空少一单。
	legacy := &model.Task{
		PrivateData: model.TaskPrivateData{BillingContext: &model.TaskBillingContext{
			VideoBilling: &model.TaskVideoBilling{Mode: ratio_setting.VideoPriceModeToken},
		}},
	}
	require.True(t, isDeferredTaskUsageBilling(legacy))
}

// 端到端：从轮询期的 settleTaskBillingOnComplete 进，覆盖守卫顺序（按次计费 →
// 聚合流水线 → 适配器调整 → 视频矩阵 → 图片实测用量），确保图片那条分支真的可达。
func TestSettle_ImageTaskUsesMeasuredUsage(t *testing.T) {
	truncate(t)
	ctx := context.Background()

	const userID, tokenID, channelID = 41, 41, 41
	const preConsumed = 1_500_000_000 // 25 万 tokens 锚点 × 15 × 0.4
	const wantQuota = 163_900_000     // 引擎实测：输入 10 + 输出 16384×1.6667

	seedUser(t, userID, 0)
	seedToken(t, tokenID, userID, "sk-image-settle", 0)
	seedChannel(t, channelID)

	task := makeTask(userID, channelID, preConsumed, tokenID, BillingSourceWallet, 0)
	task.APIProtocol = model.TaskAPIProtocolImage
	task.Properties.RequestPath = "/pg/images/generations"
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelRatio:      15,
		GroupRatio:      0.4,
		CompletionRatio: 1.6666666666666667,
		ImageRatio:      0.6666666666666666,
		OriginModelName: "minimax-h3-image",
		PriceUnit:       common.PriceUnitCNY,
		DeferredUsage:   true,
	}
	require.NoError(t, model.DB.Create(task).Error)

	settleTaskBillingOnComplete(ctx, &mockAdaptor{}, task, &relaycommon.TaskInfo{
		Status:           model.TaskStatusSuccess,
		PromptTokens:     10,
		CompletionTokens: 16384,
		TotalTokens:      16394,
	})

	require.Equal(t, wantQuota, task.Quota, "必须按实测用量结算，不能停在预扣锚点")
	// 预扣 1.5e9 是多扣的，差额要退回余额（测试里用户没真付过，故表现为净增）。
	require.Equal(t, preConsumed-wantQuota, getUserQuota(t, userID))

	log := getLastLog(t)
	require.NotNil(t, log)
	require.Equal(t, wantQuota, log.Quota)
	require.Equal(t, 10, log.PromptTokens)
	require.Equal(t, 16384, log.CompletionTokens)
	require.Contains(t, log.Other, "/pg/images/generations", "延迟记账的日志仍要能看出入口")
}

// completion_ratio 显式配 0 = 输出免费，与同步链路一致。结算侧若把它当
// 「缺省」补成 1，就会把这类模型按原价再收一遍输出。
func TestImageTaskHonoursZeroCompletionRatio(t *testing.T) {
	truncate(t)
	seedUser(t, 1, 0)
	seedChannel(t, 1)

	task := makeTask(1, 1, 1_500_000_000, 0, BillingSourceWallet, 0)
	task.APIProtocol = model.TaskAPIProtocolImage
	task.PrivateData.BillingContext = &model.TaskBillingContext{
		ModelRatio:      15,
		GroupRatio:      0.4,
		CompletionRatio: 0, // 输出免费
		OriginModelName: "minimax-h3-image",
		DeferredUsage:   true,
	}
	require.NoError(t, model.DB.Create(task).Error)

	require.True(t, recalculateImageTaskQuotaByUsage(context.Background(), task, &relaycommon.TaskInfo{
		PromptTokens:     10,
		CompletionTokens: 16384,
	}))
	// 只剩输入：10 × 15 × 0.4 × 1000
	require.Equal(t, 60_000, task.Quota)
}
