package gpustackplus

import (
	"io"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// 分层图片模型的拆层数必须出现在发往门面的提交体里。
//
// 缺陷形态是「静默无效果」而不是报错：TaskSubmitReq 只解自己声明的键，顶层 layers
// 没声明就被丢弃，引擎按默认层数出图，连引擎对非法层数（0/1/50）的 400 都不会发生。
// 只有走到 BuildRequestBody 这一层才测得出来。
func buildLayersBody(t *testing.T, layers int) map[string]any {
	t.Helper()
	c := newTestGinContext()
	req := relaycommon.TaskSubmitReq{
		Model:    "design-layer-2",
		Prompt:   "decompose into layers",
		Size:     "1024x1024",
		Layers:   layers,
		Metadata: map[string]any{"task_type": "t2i"},
	}
	c.Set("task_request", req)

	info := &relaycommon.RelayInfo{
		UserId:        1,
		TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_layers"},
		ChannelMeta:   &relaycommon.ChannelMeta{UpstreamModelName: "design-layer-2"},
	}
	info.OriginModelName = "design-layer-2"

	reader, err := (&TaskAdaptor{}).BuildRequestBody(c, info)
	if err != nil {
		t.Fatalf("BuildRequestBody: %s", err)
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("read body: %s", err)
	}
	var body map[string]any
	if err := common.Unmarshal(raw, &body); err != nil {
		t.Fatalf("body is not valid json: %s", err)
	}
	return body
}

func TestBuildRequestBodyCarriesLayers(t *testing.T) {
	body := buildLayersBody(t, 3)
	got, ok := body["layers"]
	if !ok {
		t.Fatalf("layers 没进提交体 —— 调用方传了 3 层，引擎只会按默认层数出图")
	}
	// JSON 数字解回来是 float64。
	if f, ok := got.(float64); !ok || int(f) != 3 {
		t.Fatalf("layers = %v (%T), want 3", got, got)
	}
}

// 未指定层数时不能凭空塞一个 0 进去：0 会被引擎当成非法值拒绝。
func TestBuildRequestBodyOmitsLayersWhenUnset(t *testing.T) {
	body := buildLayersBody(t, 0)
	if v, ok := body["layers"]; ok {
		t.Fatalf("未指定层数却下发了 layers=%v，引擎会以「layers must be between 2 and 10」拒绝", v)
	}
}
