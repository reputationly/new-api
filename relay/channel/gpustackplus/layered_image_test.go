package gpustackplus

import (
	"encoding/json"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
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
func TestLayersFromImageRequestAcceptsNumberAndString(t *testing.T) {
	cases := []struct {
		name string
		raw  map[string]string
		want int
	}{
		{"数字", map[string]string{"layers": `3`}, 3},
		{"数字字符串", map[string]string{"layers": `"4"`}, 4},
		{"缺失", map[string]string{}, 0},
		{"非法", map[string]string{"layers": `"abc"`}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := layersFromImageRequest(layeredReq(c.raw)); got != c.want {
				t.Fatalf("layers = %d, want %d", got, c.want)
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
