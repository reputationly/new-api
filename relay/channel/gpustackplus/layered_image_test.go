package gpustackplus

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

func layeredReq(extra map[string]string) dto.ImageRequest {
	r := dto.ImageRequest{Model: "design-layer-2", Prompt: "decompose", Size: "1024x1024"}
	out := map[string]json.RawMessage{}
	for k, v := range extra {
		out[k] = json.RawMessage(v)
	}
	r.Extra = out
	return r
}

// layers 在 dto.ImageRequest 里没有建模字段，只能落在 Extra；数字与数字字符串两种写法都要认，
// 否则调用方传 layers=3 却被当成未指定，退化成默认层数——而且不报错。
//
// 另外「显式传 0」必须是 ok=true：路由要把它送到引擎、由引擎回 400，
// 和「压根没传」混为一谈的话，用户填错的层数会被静默忽略。
func TestImageLayersFromAcceptsNumberAndString(t *testing.T) {
	cases := []struct {
		name   string
		raw    map[string]string
		want   int
		wantOK bool
	}{
		{"数字", map[string]string{"layers": `3`}, 3, true},
		{"数字字符串", map[string]string{"layers": `"4"`}, 4, true},
		{"显式 0", map[string]string{"layers": `0`}, 0, true},
		{"缺失", map[string]string{}, 0, false},
		{"非法", map[string]string{"layers": `"abc"`}, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gin.SetMode(gin.TestMode)
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
			got, ok := imageLayersFrom(c, layeredReq(tc.raw))
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("imageLayersFrom = (%d, %v), want (%d, %v)", got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// 分层请求必须打到引擎的 chat/completions，否则拿不到 N+1 张真分层。
func TestGetRequestURLRoutesLayeredImageToChat(t *testing.T) {
	base := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "http://gpu30:40058"}}
	got, err := (&Adaptor{}).GetRequestURL(base)
	if err != nil {
		t.Fatalf("GetRequestURL: %s", err)
	}
	if want := "http://gpu30:40058/v1/videos"; got != want {
		t.Fatalf("默认图片链路 = %q, want %q", got, want)
	}

	layered := &relaycommon.RelayInfo{
		ChannelMeta:  &relaycommon.ChannelMeta{ChannelBaseUrl: "http://gpu30:40058"},
		LayeredImage: true,
	}
	got, err = (&Adaptor{}).GetRequestURL(layered)
	if err != nil {
		t.Fatalf("GetRequestURL: %s", err)
	}
	if want := "http://gpu30:40058/v1/chat/completions"; got != want {
		t.Fatalf("分层链路 = %q, want %q", got, want)
	}
}

// 外链底图必须明确报错：引擎在离线集群里取不到外链，静默透传只会得到一个更难懂的失败。
func TestToImageDataURIRejectsRemoteURL(t *testing.T) {
	if _, err := toImageDataURI("https://example.com/a.png"); err == nil {
		t.Fatal("外链底图应当报错，实际放行了")
	}
	uri, err := toImageDataURI("AAAA")
	if err != nil {
		t.Fatalf("纯 base64 应当被包装成 data-uri: %s", err)
	}
	if uri != "data:image/png;base64,AAAA" {
		t.Fatalf("uri = %q", uri)
	}
	if uri, _ := toImageDataURI("data:image/png;base64,AAAA"); uri != "data:image/png;base64,AAAA" {
		t.Fatalf("已是 data-uri 时应原样返回，得到 %q", uri)
	}
}

// 分层链路的客户端错误必须是 400 + skip-retry，不能落到 ConvertRequestFailed 的默认 500：
// 用户少传参考图却看到「服务端故障」，而且 500 在默认自动重试范围里（500–503）。
func TestLayeredChatBodyClientErrorsAreBadRequest(t *testing.T) {
	c := newGinCtx()
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}

	_, err := buildLayeredChatBody(c, info, layeredReq(nil), "design-layer-2", 2)
	apiErr := requireBadRequest(t, err)
	if !strings.Contains(apiErr.Error(), "参考图") {
		t.Fatalf("缺参考图的错误应说明原因，得到 %q", apiErr.Error())
	}

	// 外链底图：引擎在离线集群里取不到，必须明确拒绝而不是透传
	withURL := layeredReq(nil)
	withURL.Image = json.RawMessage(`"https://example.com/a.png"`)
	_, err = buildLayeredChatBody(c, info, withURL, "design-layer-2", 2)
	apiErr2 := requireBadRequest(t, err)
	if !strings.Contains(apiErr2.Error(), "外链") {
		t.Fatalf("外链错误应说明原因，得到 %q", apiErr2.Error())
	}
}

func requireBadRequest(t *testing.T, err error) *types.NewAPIError {
	t.Helper()
	if err == nil {
		t.Fatal("应当返回错误，实际放行")
	}
	var apiErr *types.NewAPIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("错误应当是 *types.NewAPIError（否则 ImageHelper 会包成 500），得到 %T", err)
	}
	if apiErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("状态码 = %d, want 400", apiErr.StatusCode)
	}
	if !types.IsSkipRetryError(apiErr) {
		t.Fatal("客户端错误不应触发跨渠道重试")
	}
	return apiErr
}

// 送审只认 url 项：改写后响应是 data[].url；b64 形态没有判定节点能拉的地址。
func TestLayeredImageURLs(t *testing.T) {
	body := []byte(`{"created":1,"data":[{"url":"https://obs/a.png"},{"b64_json":"AAA"},{"url":"  https://obs/b.png  "}]}`)
	got := layeredImageURLs(body)
	if len(got) != 2 || got[0] != "https://obs/a.png" || got[1] != "https://obs/b.png" {
		t.Fatalf("layeredImageURLs = %v", got)
	}
	if u := layeredImageURLs([]byte(`not-json`)); u != nil {
		t.Fatalf("坏响应应返回 nil，得到 %v", u)
	}
}

// 交付张数必须记进 RelayInfo：按张计费的结算以 ImageResponseDataCaptured 为判据，
// 不置位就会被判成「拿不到张数」→「保留预扣」= 交付 N+1 张只按 1 张收。
func TestCaptureLayeredImageDataForPerImageBilling(t *testing.T) {
	info := &relaycommon.RelayInfo{}
	data := []dto.ImageData{{B64Json: "a"}, {B64Json: "b"}, {B64Json: "c"}}
	captureLayeredImageData(info, data)
	if !info.ImageResponseDataCaptured || !info.ImageResponseGeneratedImagesSet {
		t.Fatal("应当置位 captured / generated_images 两个判据")
	}
	if info.ImageResponseGeneratedImages != 3 || len(info.ImageResponseData) != 3 {
		t.Fatalf("生成的张数 = %d, data 项数 = %d, want 3", info.ImageResponseGeneratedImages, len(info.ImageResponseData))
	}
	// 空清单不应把判据置位（否则会把一次失败的请求算成「0 张成功」）
	empty := &relaycommon.RelayInfo{}
	captureLayeredImageData(empty, nil)
	if empty.ImageResponseDataCaptured {
		t.Fatal("空清单不应置位 captured")
	}
}
