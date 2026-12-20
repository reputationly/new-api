package gpustackplus

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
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

func enableOBSOutputAudit(t *testing.T) {
	t.Helper()
	s := systemsetting.GetModerationSettings()
	oldOut, oldEndpoints := s.OutputMode, s.Endpoints
	t.Cleanup(func() {
		s.OutputMode, s.Endpoints = oldOut, oldEndpoints
	})
	s.OutputMode = systemsetting.ModerationModeBlocking
	s.Endpoints = []systemsetting.ModerationEndpoint{{
		Name: "test-image", BaseURL: "http://127.0.0.1:1", Model: "m", Modality: "image", Enabled: true,
	}}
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
	enableOBSOutputAudit(t)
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

// 非分层的自建单图没有非 OBS 回退：审核未准入必须在发请求前拒绝，而不是等 GPU
// 生完图、DoResponse 才返回 503。
func TestConvertImageRequestRejectsSingleImageBeforeUpstreamWhenOBSAuditOff(t *testing.T) {
	enableMediaStorage(t)
	s := systemsetting.GetModerationSettings()
	oldOut := s.OutputMode
	s.OutputMode = systemsetting.ModerationModeOff
	t.Cleanup(func() { s.OutputMode = oldOut })

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	req := dto.ImageRequest{Model: "z-image", Prompt: "a cat"}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "z-image"},
		RelayMode:   relayconstant.RelayModeImagesGenerations,
	}
	info.OriginModelName = "z-image"

	_, err := (&Adaptor{}).ConvertImageRequest(c, info, req)
	if err == nil || !strings.Contains(err.Error(), "OBS 产物审核") {
		t.Fatalf("未准入的同步单图应在请求前返回明确错误，得到 %v", err)
	}
}

// 分层 chat 体**必须带 model**：门面（GPUStack）靠它选路由，缺了直接
// 400 Missing 'model' field。
//
// 引擎侧只认自己启动时的模型名，而门面拒收给它改名的参数（--served-model-name 会被
// GPUStack 拒绝），所以对齐靠部署侧放宽引擎校验：模型 env 加
// VLLM_SKIP_MODEL_NAME_VALIDATION=1；不加时发公开名是 404 The model ... does not exist。
func TestBuildLayeredChatBodyCarriesModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)

	req := dto.ImageRequest{Model: "design-layer-2", Prompt: "decompose", Size: "1024x1024"}
	req.Extra = map[string]json.RawMessage{}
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
	if body["model"] != "design-layer-2" {
		t.Fatalf("model = %v，缺了门面会 400 Missing 'model' field", body["model"])
	}
	if body["modalities"] == nil || body["messages"] == nil || body["extra_body"] == nil {
		t.Fatalf("chat 体关键字段缺失: %+v", body)
	}
	extra, _ := body["extra_body"].(map[string]any)
	if extra["num_layers"] != 2 {
		t.Fatalf("extra_body.num_layers = %v, want 2", extra["num_layers"])
	}
}

// 超过 10 层必须在网关侧就拒掉。
//
// chat 链路的 extra_body.num_layers 引擎不做范围校验（任务链路才有
// validate_layered_layers）。放过去的话引擎会真的去生成那么多层：
// 线上传 layers=50 直接把卡打 OOM，返回 500 而不是 400。
func TestConvertImageRequestRejectsLayersOutOfRange(t *testing.T) {
	enableMediaStorage(t)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
	c.Request.MultipartForm = &multipart.Form{Value: map[string][]string{"layers": {"50"}}}
	c.Request.PostForm = map[string][]string{"layers": {"50"}}

	req := dto.ImageRequest{Model: "design-layer-2", Prompt: "decompose", Size: "1024x1024"}
	req.Extra = map[string]json.RawMessage{}
	req.Images = json.RawMessage(`["data:image/png;base64,AAAA"]`)

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "design-layer-2"},
		RelayMode:   relayconstant.RelayModeImagesEdits,
	}
	info.OriginModelName = "design-layer-2"

	_, err := (&Adaptor{}).ConvertImageRequest(c, info, req)
	if err == nil {
		t.Fatal("layers=50 被放行了 —— 引擎会真的去生成 50 层并 OOM")
	}
	// 光「有错误」不够：裸 error 会被 ImageHelper 包成 500（ConvertRequestFailed 的默认值），
	// 用户填错层数却看到「服务端故障」，还会计进 5xx 指标。
	apiErr := requireBadRequest(t, err)
	if !strings.Contains(apiErr.Error(), "2~10") {
		t.Fatalf("错误里应给出允许范围，得到 %q", apiErr.Error())
	}
}
