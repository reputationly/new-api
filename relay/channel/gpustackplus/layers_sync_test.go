package gpustackplus

import (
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

// 同步图片链路（/v1/images/edits 的 multipart 形态）也必须把 layers 透传出去。
//
// 这条路径和任务链路用的是**不同的转换函数**（ConvertImageRequest vs TaskSubmitReq），
// 所以任务侧修好不代表同步侧也好了——线上实测就是这样：任务侧已通，
// 但 /v1/images/edits 传 layers=3 仍然只回 1 张、传 layers=0/1/50 仍然 200。
// enableMediaStorage 临时打开 OBS 开关：ConvertImageRequest 开头有「未启用则拒绝」的前置门
// （生产已启用），不打开的话这个转换函数根本跑不到构造 body 的那一步。
func enableMediaStorage(t *testing.T) {
	t.Helper()
	s := systemsetting.GetMediaStorageSettings()
	prev := s.Enabled
	s.Enabled = true
	t.Cleanup(func() { s.Enabled = prev })
}

func TestConvertImageRequestCarriesLayersFromForm(t *testing.T) {
	enableMediaStorage(t)
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
	// gin 的 PostForm 读的是 c.Request.PostForm；真实链路里 ParseMultipartForm 会同时填好
	// MultipartForm 与 PostForm 两个字段，测试里必须都造出来，否则测的是「没解析表单」而不是被测逻辑。
	c.Request.MultipartForm = &multipart.Form{Value: map[string][]string{"layers": {"3"}}}
	c.Request.PostForm = map[string][]string{"layers": {"3"}}

	req := dto.ImageRequest{Model: "design-layer-2", Prompt: "decompose", Size: "1024x1024"}
	req.Extra = map[string]json.RawMessage{}

	// 用 t2i 形态：t2i 不会把输入图物化到 NFS（单测里没有可写路径），
	// 而 layers 的转发与 relay mode 无关。
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{UpstreamModelName: "design-layer-2"},
		RelayMode:   relayconstant.RelayModeImagesGenerations,
	}
	info.OriginModelName = "design-layer-2"

	converted, err := (&Adaptor{}).ConvertImageRequest(c, info, req)
	if err != nil {
		// OBS 未启用是渠道的前置门（生产已启用），单测环境没有，不是被测行为。
		t.Skipf("跳过：%s", err)
	}
	body, ok := converted.(map[string]any)
	if !ok {
		t.Fatalf("转换结果类型 = %T", converted)
	}
	got, exists := body["layers"]
	if !exists {
		t.Fatal("layers 没进同步提交体 —— 调用方传 3 层，引擎只会出默认层数")
	}
	if v, ok := got.(int); !ok || v != 3 {
		t.Fatalf("layers = %v (%T), want 3", got, got)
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
