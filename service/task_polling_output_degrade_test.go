package service

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
)

func TestNonOBSDeliveryURL(t *testing.T) {
	task := &model.Task{TaskID: "pub-x"}

	// 上游直链原样交付。
	if got := nonOBSDeliveryURL(task, "https://cdn.example.com/out/a.mp4"); got != "https://cdn.example.com/out/a.mp4" {
		t.Fatalf("上游直链应原样返回，得到 %q", got)
	}
	// data: 走本任务的代理端点（data 本体留在 task.Data 里由代理读出）。
	want := taskcommon.BuildProxyURL(task.TaskID)
	if got := nonOBSDeliveryURL(task, "data:video/mp4;base64,AAAA"); got != want {
		t.Fatalf("data: 应返回代理地址 %q，得到 %q", want, got)
	}
	// 没有非 OBS 形态（nfs-only）时返回空。
	if got := nonOBSDeliveryURL(task, ""); got != "" {
		t.Fatalf("空上游地址应返回空，得到 %q", got)
	}
}

// pollAdaptor 固定返回一份上游回执的轮询适配器。
type pollAdaptor struct {
	result *relaycommon.TaskInfo
}

func (a *pollAdaptor) Init(_ *relaycommon.RelayInfo) {}
func (a *pollAdaptor) FetchTask(string, string, map[string]any, string) (*http.Response, error) {
	// 故意不给 success=true：走 adaptor.ParseTaskResult 那条解析路径。
	return &http.Response{
		StatusCode: 200,
		Body:       io.NopCloser(strings.NewReader(`{"success":false}`)),
		Header:     http.Header{},
	}, nil
}
func (a *pollAdaptor) ParseTaskResult([]byte) (*relaycommon.TaskInfo, error) { return a.result, nil }
func (a *pollAdaptor) AdjustBillingOnComplete(_ *model.Task, _ *relaycommon.TaskInfo) int {
	return 0
}

// withOutputModeration 把产物审核钩子与落盘都换成测试 stub：
// 落盘一律成功返回 obs:// 引用（产物因此进入 OBS 审核闸），审核结论由 result 控制。
func withOutputModeration(t *testing.T, result types.OutputModerationResult) {
	t.Helper()
	origPersist, origMod := persistTaskResult, ModerateTaskOutputFunc
	t.Cleanup(func() { persistTaskResult, ModerateTaskOutputFunc = origPersist, origMod })
	persistTaskResult = func(context.Context, *model.Task, string, string) (string, bool) {
		return "obs://fake/x.mp4", true
	}
	ModerateTaskOutputFunc = func(context.Context, *model.Task, string, string) types.OutputModerationResult {
		return result
	}
	resetOutputModerationBudget()
}

func seedPollingTask(t *testing.T, uid, quota int) *model.Task {
	t.Helper()
	task := &model.Task{
		TaskID:    "poll-degrade-" + strings.Repeat("x", 3),
		UserId:    uid,
		ChannelId: 1,
		Action:    constant.TaskActionGenerate,
		Status:    model.TaskStatusInProgress,
		Quota:     quota,
		Group:     "default",
	}
	task.Properties.OriginModelName = "h3-video"
	task.PrivateData.UpstreamTaskID = "up-1"
	task.PrivateData.BillingSource = BillingSourceWallet
	require.NoError(t, task.Insert())
	return task
}

func runPoll(t *testing.T, task *model.Task, result *relaycommon.TaskInfo) {
	t.Helper()
	baseURL := "http://upstream.invalid"
	ch := &model.Channel{Type: 1, Key: "k", BaseURL: &baseURL}
	adaptor := &pollAdaptor{result: result}
	err := updateVideoSingleTask(context.Background(), adaptor, ch, task.TaskID, map[string]*model.Task{task.TaskID: task})
	require.NoError(t, err)
}

// 审核不可用 + 上游直链：降级原样交付，任务照旧成功结算、不退款。
func TestOutputModerationUnavailableDegradesToUpstreamURL(t *testing.T) {
	truncate(t)
	const uid, initQuota, taskQuota = 71, 5000, 2000
	seedUser(t, uid, initQuota)
	withOutputModeration(t, types.OutputModerationResult{Unavailable: true, Reason: "审核节点异常"})

	task := seedPollingTask(t, uid, taskQuota)
	upstream := "https://cdn.example.com/out/a.mp4"
	runPoll(t, task, &relaycommon.TaskInfo{
		Status: string(model.TaskStatusSuccess),
		Url:    upstream,
	})

	require.EqualValues(t, model.TaskStatusSuccess, task.Status, "有非 OBS 交付形态时不该判失败")
	require.Equal(t, upstream, task.PrivateData.ResultURL, "应降级回上游直链交付")
	require.Equal(t, initQuota, getUserQuota(t, uid), "降级交付照常计费，不能退款")
}

// 审核不可用 + data: 产物：代理地址交付，task.Data 必须保留（代理从里面读 data 本体）。
func TestOutputModerationUnavailableDegradesToDataProxy(t *testing.T) {
	truncate(t)
	const uid, initQuota, taskQuota = 72, 5000, 2000
	seedUser(t, uid, initQuota)
	withOutputModeration(t, types.OutputModerationResult{Unavailable: true, Reason: "审核节点异常"})

	task := seedPollingTask(t, uid, taskQuota)
	runPoll(t, task, &relaycommon.TaskInfo{
		Status: string(model.TaskStatusSuccess),
		Url:    "data:video/mp4;base64,AAAA",
	})

	require.EqualValues(t, model.TaskStatusSuccess, task.Status)
	require.Equal(t, taskcommon.BuildProxyURL(task.TaskID), task.PrivateData.ResultURL,
		"data: 产物应走本任务的代理端点交付")
	require.NotNil(t, task.Data, "代理端点从 task.Data 读 data 本体，不能清掉")
	require.Equal(t, initQuota, getUserQuota(t, uid), "降级交付照常计费，不能退款")
}

// 审核不可用 + nfs-only（没有任何非 OBS 交付形态）：失败并退款。
func TestOutputModerationUnavailableNFSOnlyFailsAndRefunds(t *testing.T) {
	truncate(t)
	const uid, initQuota, taskQuota = 73, 5000, 2000
	seedUser(t, uid, initQuota)
	withOutputModeration(t, types.OutputModerationResult{Unavailable: true, Reason: "审核节点异常"})

	task := seedPollingTask(t, uid, taskQuota)
	runPoll(t, task, &relaycommon.TaskInfo{
		Status:  string(model.TaskStatusSuccess),
		NFSPath: "/nfs-output/t2v/x.mp4",
	})

	require.EqualValues(t, model.TaskStatusFailure, task.Status, "没有非 OBS 交付形态时只能失败")
	require.NotEmpty(t, task.FailReason)
	require.Empty(t, task.PrivateData.ResultURL)
	require.Nil(t, task.Data)
	require.Equal(t, initQuota+taskQuota, getUserQuota(t, uid), "未交付必须退还预扣")
}

// 审核预算耗尽时先延期；累计延期超过上限后必须失败退款，不能无限重新落盘。
func TestOutputModerationBudgetExhaustedDefersWithCap(t *testing.T) {
	truncate(t)
	const uid, initQuota, taskQuota = 74, 5000, 2000
	seedUser(t, uid, initQuota)
	withOutputModeration(t, types.OutputModerationResult{})
	t.Cleanup(resetOutputModerationBudget)
	outputModerationSpent = outputModerationCycleBudget

	task := seedPollingTask(t, uid, taskQuota)
	upstream := "https://cdn.example.com/out/a.mp4"
	runPoll(t, task, &relaycommon.TaskInfo{
		Status: string(model.TaskStatusSuccess),
		Url:    upstream,
	})

	require.EqualValues(t, model.TaskStatusInProgress, task.Status)
	require.Empty(t, task.PrivateData.ResultURL, "延期期间不能暴露未审 URL")
	require.Equal(t, 1, task.PrivateData.ModerationDeferCount)
	require.Equal(t, initQuota, getUserQuota(t, uid), "延期不结算也不退款")

	// 模拟已连续延期到上限，下一轮预算仍耗尽时必须收口失败并退款。
	task.PrivateData.ModerationDeferCount = maxOutputModerationDeferrals
	runPoll(t, task, &relaycommon.TaskInfo{
		Status: string(model.TaskStatusSuccess),
		Url:    upstream,
	})

	require.EqualValues(t, model.TaskStatusFailure, task.Status)
	require.NotEmpty(t, task.FailReason)
	require.Empty(t, task.PrivateData.ResultURL)
	require.Equal(t, initQuota+taskQuota, getUserQuota(t, uid), "超过延期上限必须退款")
}
