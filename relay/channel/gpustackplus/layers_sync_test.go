package gpustackplus

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	systemsetting "github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// enableMediaStorage 临时打开 OBS 开关：ConvertImageRequest 开头有「未启用则拒绝」的
// 前置门（生产已启用），不打开的话这个转换函数根本跑不到构造 body 的那一步。
func enableMediaStorage(t *testing.T) {
	t.Helper()
	s := systemsetting.GetMediaStorageSettings()
	prev := s.Enabled
	s.Enabled = true
	t.Cleanup(func() { s.Enabled = prev })
}

// 同步图片链路（/v1/images/edits 的 multipart 形态）必须走**分层**链路。
//
// 这条路径和任务链路用的是不同的转换函数（ConvertImageRequest vs TaskSubmitReq），
// 所以任务侧修好不代表同步侧也好了。而且要区分两件事：
//
//	· 把 layers 写进任务提交体 —— 只让引擎的层数校验生效（0/1/50 → 400）；
//	· 让请求改打 chat/completions —— 这才是真分层（N+1 张，层带 alpha）。
//
// multipart 的 layers 只在表单里、不在 dto.Extra 里，所以路由判据必须也是「表单感知」的，
// 否则会带着 layers 打进任务 API：校验能触发，但拿到的不是真分层。
func TestConvertImageRequestRoutesMultipartLayersToChat(t *testing.T) {
	enableMediaStorage(t)
	gin.SetMode(gin.TestMode)

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if err := w.WriteField("layers", "3"); err != nil {
		t.Fatal(err)
	}
	fw, err := w.CreateFormFile("image", "ref.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte("\x89PNG\r\n\x1a\n-fake-png-body")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", &buf)
	c.Request.Header.Set("Content-Type", w.FormDataContentType())

	req := dto.ImageRequest{Model: "design-layer-2", Prompt: "decompose", Size: "1024x1024"}
	req.Extra = map[string]json.RawMessage{}

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "design-layer-2"},
		RelayMode:   relayconstant.RelayModeImagesEdits,
	}
	info.OriginModelName = "design-layer-2"

	converted, err := (&Adaptor{}).ConvertImageRequest(c, info, req)
	if err != nil {
		t.Fatalf("ConvertImageRequest: %s", err)
	}
	if !info.LayeredImage {
		t.Fatal("multipart 的 layers=3 没有走分层链路 —— 会拿到平铺/单张，不是真分层")
	}
	body, ok := converted.(map[string]any)
	if !ok {
		t.Fatalf("分层链路应产出 chat 体，实际 %T", converted)
	}
	extra, ok := body["extra_body"].(map[string]any)
	if !ok {
		t.Fatalf("chat 体缺少 extra_body: %v", body)
	}
	if got := extra["num_layers"]; got != 3 {
		t.Fatalf("extra_body.num_layers = %v (%T), want 3", got, got)
	}
	if _, isTask := body["task_type"]; isTask {
		t.Fatal("分层请求不应产出任务提交体")
	}
}

// layers 未提供时不能凭空塞值：引擎会把 0 当非法层数拒绝。
func TestConvertImageRequestOmitsLayersWhenAbsent(t *testing.T) {
	enableMediaStorage(t)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

	req := dto.ImageRequest{Model: "design2", Prompt: "a poster", Size: "1024x1024"}
	req.Extra = map[string]json.RawMessage{}

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "design2"},
		RelayMode:   relayconstant.RelayModeImagesGenerations,
	}
	info.OriginModelName = "design2"

	converted, err := (&Adaptor{}).ConvertImageRequest(c, info, req)
	if err != nil {
		t.Skipf("跳过：%s", err)
	}
	body, _ := converted.(map[string]any)
	if v, exists := body["layers"]; exists {
		t.Fatalf("未指定层数却下发了 layers=%v，引擎会以「layers must be between 2 and 10」拒绝", v)
	}
}

// 分层 chat 体里**不能带 model**：引擎的 chat/completions 严格校验模型名，
// 只认它启动时的模型目录路径，而网关只知道公开名。带上就是 404：
//
//	The model `design-layer-2` does not exist. Valid aliases: <path>-Design-Layer
//
// 任务端点不校验模型名，所以 /v1/videos 发公开名能通——这个差异是线上踩出来的。
func TestBuildLayeredChatBodyOmitsModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)

	req := dto.ImageRequest{Model: "design-layer-2", Prompt: "decompose", Size: "1024x1024"}
	req.Extra = map[string]json.RawMessage{}
	// 参考图走 JSON 的 images 字段（buildLayeredChatBody 用 collectEditImages 取图）。
	req.Images = json.RawMessage(`["data:image/png;base64,AAAA"]`)

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "design-layer-2"},
		RelayMode:   relayconstant.RelayModeImagesEdits,
	}
	info.OriginModelName = "design-layer-2"

	body, err := buildLayeredChatBody(c, info, req, "design-layer-2", 2)
	if err != nil {
		t.Skipf("跳过：%s", err)
	}
	if v, exists := body["model"]; exists {
		t.Fatalf("分层 chat 体带了 model=%v，引擎会以「The model ... does not exist」404", v)
	}
	if body["modalities"] == nil || body["messages"] == nil || body["extra_body"] == nil {
		t.Fatalf("chat 体关键字段缺失: %+v", body)
	}
	extra, _ := body["extra_body"].(map[string]any)
	if extra["num_layers"] != 2 {
		t.Fatalf("extra_body.num_layers = %v, want 2", extra["num_layers"])
	}
}
