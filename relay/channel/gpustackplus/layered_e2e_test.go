package gpustackplus

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
)

// newGinCtx 提供一个最小可用的 gin 上下文（本包内没有现成 helper，
// 与 task/gpustackplus 里的那个同构）。
func newGinCtx() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
	return c
}

// 端到端：用真机上的 Design-Layer 实例验证整条分层链路。
//
// 需要显式开启，因为它依赖真实 GPU 实例：
//
//	E2E_LAYERED_BASE_URL=http://gpu30:40058 \
//	E2E_LAYERED_MODEL=/nfs-models/wuhanjisuan894/models/Ming-Image-0.2-Design-Layer \
//	E2E_LAYERED_IMAGE=/nfs-output/prod-baseline-20261114/ref_person.png \
//	go test ./relay/channel/gpustackplus/ -run E2ELayered -v
//
// 断言三件事：请求确实改打成 chat/completions、响应解析出 N+1 张、层里真的有透明像素。
func TestE2ELayeredImageReturnsAllLayers(t *testing.T) {
	baseURL := strings.TrimSpace(os.Getenv("E2E_LAYERED_BASE_URL"))
	model := strings.TrimSpace(os.Getenv("E2E_LAYERED_MODEL"))
	imagePath := strings.TrimSpace(os.Getenv("E2E_LAYERED_IMAGE"))
	if baseURL == "" || model == "" || imagePath == "" {
		t.Skip("未设置 E2E_LAYERED_* 环境变量，跳过真机端到端")
	}
	raw, err := os.ReadFile(imagePath)
	if err != nil {
		t.Fatalf("读参考图: %s", err)
	}
	const wantLayers = 2

	req := dto.ImageRequest{
		Model: "design-layer-2",
		Prompt: "Decompose this image into 2 layers with the following specifications:\n\n" +
			"Number of layers: 2\nLayer 1: the person.\nLayer 2: a solid background.",
		Size:  "1024x1024",
		Image: json.RawMessage(`"data:image/png;base64,` + base64.StdEncoding.EncodeToString(raw) + `"`),
	}
	req.Extra = map[string]json.RawMessage{"layers": json.RawMessage(`2`)}

	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelBaseUrl:    baseURL,
			UpstreamModelName: model,
		},
		RelayMode: relayconstant.RelayModeImagesEdits,
		UserId:    1,
	}
	info.OriginModelName = "design-layer-2"

	// 直接调分层构建器而不是 ConvertImageRequest：后者开头有"OBS 必须启用"的前置门
	// （生产上已启用），测试进程里没有 OBS 配置。分层链路本身的逻辑全在这里，
	// 少掉的只是那道前置门。
	c := newGinCtx()
	converted, err := buildLayeredChatBody(c, info, req, model, wantLayers)
	if err != nil {
		t.Fatalf("buildLayeredChatBody: %s", err)
	}
	info.LayeredImage = true

	url, err := (&Adaptor{}).GetRequestURL(info)
	if err != nil {
		t.Fatalf("GetRequestURL: %s", err)
	}
	if !strings.HasSuffix(url, "/v1/chat/completions") {
		t.Fatalf("分层请求应打到 chat/completions，实际 %q", url)
	}

	body, _ := json.Marshal(converted)
	httpReq, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(string(body)))
	httpReq.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		t.Fatalf("请求引擎: %s", err)
	}

	// DoResponse 直接往 gin 的 Writer 写，所以测试上下文要和我们读响应用的是同一个 recorder。
	rec := httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httpReq
	_, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
	if apiErr != nil {
		t.Fatalf("DoResponse: %s", apiErr.Error())
	}

	var out struct {
		Data []struct {
			B64Json string `json:"b64_json"`
			Url     string `json:"url"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("解析响应: %s", err)
	}
	if len(out.Data) != wantLayers+1 {
		t.Fatalf("分层数 = %d, want %d（合成图 + N 层）", len(out.Data), wantLayers+1)
	}
	// 第 2 张必须是**带透明像素的层**，而不是整张不透明。
	// 这是"真分层 vs 平铺"的判据：同样是 N 张，/v1/images/edits 给的两张都是 0% 透明。
	b64 := out.Data[1].B64Json
	if b64 == "" {
		t.Skipf("第二张是 OBS URL（存储已启用），本进程不解码；数量断言已通过")
	}
	raw2, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		t.Fatalf("解码第二张: %s", err)
	}
	img, err := png.Decode(bytes.NewReader(raw2))
	if err != nil {
		t.Fatalf("解析第二张 PNG: %s", err)
	}
	b := img.Bounds()
	total, transparent := 0, 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			total++
			if a == 0 {
				transparent++
			}
		}
	}
	ratio := float64(transparent) / float64(total)
	if ratio < 0.05 {
		t.Fatalf("第二张只有 %.1f%% 全透明，看起来是平铺输出而不是分层（分层实测约 50%%）", ratio*100)
	}
	t.Logf("第二张透明像素占比 %.1f%% —— 真分层", ratio*100)
}
