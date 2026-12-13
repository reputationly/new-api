package magi

import (
	"context"
	"net/http"

	"github.com/QuantumNous/new-api/relay/channel/task/doubao"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// magi-2（Sand AI）的豆包直连协议。请求体、响应、状态机、计费维度与火山方舟的视频
// 任务完全一致（content[] + role、duration/ratio/resolution/seed/generate_audio 等），
// 唯一差异是端点路径：兼容网关把方舟的 /api/v3/contents/generations/tasks 暴露成
// <base_url>/contents/generations/tasks。所以这里只覆盖路径与模型清单，其余全部复用
// doubao 适配器，避免两套实现随上游演进漂移。
const taskAPIPath = "/contents/generations/tasks"

// ChannelName 是渠道类型标识（日志、模型归属）。
var ChannelName = "magi-video"

// ModelList 是默认模型清单。管理员仍可在渠道里添加该供应商的其它模型。
var ModelList = []string{"magi-2"}

type TaskAdaptor struct {
	doubao.TaskAdaptor
}

func (a *TaskAdaptor) Init(info *relaycommon.RelayInfo) {
	a.TaskAdaptor.Init(info)
	a.APIPath = taskAPIPath
}

func (a *TaskAdaptor) GetModelList() []string {
	return ModelList
}

func (a *TaskAdaptor) GetChannelName() string {
	return ChannelName
}

// FetchTask / CancelTask 也显式钉住路径：取消链路（controller.cancelUpstreamTask）
// 只拿渠道信息直接调 CancelTask，不经过 Init，靠 Init 设 APIPath 会退回方舟的
// /api/v3 路径，取消就会打到 404。这两个覆盖让路径与 Init 是否被调用无关。
func (a *TaskAdaptor) FetchTask(baseUrl, key string, body map[string]any, proxy string) (*http.Response, error) {
	a.APIPath = taskAPIPath
	return a.TaskAdaptor.FetchTask(baseUrl, key, body, proxy)
}

func (a *TaskAdaptor) CancelTask(ctx context.Context, baseURL, key, upstreamTaskID, proxy string) error {
	a.APIPath = taskAPIPath
	return a.TaskAdaptor.CancelTask(ctx, baseURL, key, upstreamTaskID, proxy)
}
