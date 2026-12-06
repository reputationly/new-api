package imagebilling

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/require"
)

func cfg() *ratio_setting.PerImagePricing {
	return &ratio_setting.PerImagePricing{
		Tiers:      []ratio_setting.PerImageTier{{MaxPixels: 2610000, Price: 0.13}, {MaxPixels: 4630000, Price: 0.23}, {MaxPixels: 8300000, Price: 0.52}},
		InputImage: 0.05,
	}
}

func TestPixels(t *testing.T) {
	require.Equal(t, 1024*1024, Pixels("1K"))
	require.Equal(t, 2048*2048, Pixels("2k"))
	require.Equal(t, 1000*2000, Pixels("1000x2000"))
	require.Equal(t, 1000*2000, Pixels("1000*2000"))
	require.Equal(t, math.MaxInt, Pixels("bad"))
	require.Equal(t, 2048*2048, Pixels(""))
	require.Equal(t, 2048*2048, Pixels(" auto "))
}

func TestEstimatedOutputCount(t *testing.T) {
	n := uint(3)
	require.Equal(t, 3, EstimatedOutputCount(&dto.ImageRequest{N: &n}))
	require.Equal(t, 1, EstimatedOutputCount(&dto.ImageRequest{}))

	req := &dto.ImageRequest{Extra: map[string]json.RawMessage{
		"sequential_image_generation": json.RawMessage(`"auto"`),
	}}
	require.Equal(t, 15, EstimatedOutputCount(req))
	req.Extra["sequential_image_generation_options"] = json.RawMessage(`{"max_images":7}`)
	require.Equal(t, 7, EstimatedOutputCount(req))

	layer := &dto.ImageRequest{Extra: map[string]json.RawMessage{
		"layer_decomposition": json.RawMessage(`true`),
	}}
	require.Equal(t, 31, EstimatedOutputCount(layer))
	layer.Extra["layer_decomposition_options"] = json.RawMessage(`{"max_images":9}`)
	require.Equal(t, 10, EstimatedOutputCount(layer))
}

func TestEstimatePerImage(t *testing.T) {
	n := uint(2)
	req := &dto.ImageRequest{N: &n, Size: "2048x2048", Image: json.RawMessage(`["a","b"]`)}
	est := EstimatePerImage(cfg(), req)
	require.Equal(t, 2, est.OutputCount)
	require.Equal(t, 2, est.InputCount)
	require.InDelta(t, 0.23, est.OutputPrice, 1e-9)
	require.InDelta(t, 0.56, est.Total, 1e-9)
}

func TestEstimatePerImageSizeFallback(t *testing.T) {
	for _, size := range []string{"", "auto", " AUTO "} {
		est := EstimatePerImage(cfg(), &dto.ImageRequest{Size: size})
		require.InDelta(t, 0.23, est.OutputPrice, 1e-9, "size %q should use the 2K tier", size)
	}

	est := EstimatePerImage(cfg(), &dto.ImageRequest{Size: "garbage"})
	require.InDelta(t, 0.52, est.OutputPrice, 1e-9, "unparseable size keeps top-tier fallback")
}

// 显式关闭层分离（{"layer_decomposition": false} / null）不能被当成启用：
// Extra 会收下这两个值，按「键存在」判断就会预扣 31 张，余额不足的正常请求被拒。
func TestEstimatedOutputCountIgnoresDisabledLayerDecomposition(t *testing.T) {
	for _, raw := range []string{`false`, `null`, `"false"`} {
		req := &dto.ImageRequest{Extra: map[string]json.RawMessage{
			"layer_decomposition":         json.RawMessage(raw),
			"layer_decomposition_options": json.RawMessage(`{"max_images":30}`),
		}}
		if got := EstimatedOutputCount(req); got != 1 {
			t.Fatalf("layer_decomposition=%s 应只算 1 张，得到 %d", raw, got)
		}
	}

	enabled := &dto.ImageRequest{Extra: map[string]json.RawMessage{
		"layer_decomposition":         json.RawMessage(`true`),
		"layer_decomposition_options": json.RawMessage(`{"max_images":9}`),
	}}
	if got := EstimatedOutputCount(enabled); got != 10 {
		t.Fatalf("启用层分离应算 9+1 张，得到 %d", got)
	}
}

// 分层图像（gpustackplus 走 chat/completions 的那条链路）一次交付 N 张层 + 1 张合成图。
// layers 不在 dto.ImageRequest 的已定义字段里，只会落在 Extra，数字与数字字符串都要认。
func TestLayeredOutputCount(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want int // LayeredOutputCount
		lays int // Layers
	}{
		{"数字 4", `4`, 5, 4},
		{"数字字符串 2", `"2"`, 3, 2},
		{"1 层不分层", `1`, 0, 1},
		{"0 视为未指定", `0`, 0, 0},
		{"非法字符串", `"abc"`, 0, 0},
		{"含空白的字符串", `" 3 "`, 4, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := &dto.ImageRequest{Extra: map[string]json.RawMessage{"layers": json.RawMessage(c.raw)}}
			if got := Layers(req); got != c.lays {
				t.Fatalf("Layers = %d, want %d", got, c.lays)
			}
			if got := LayeredOutputCount(req); got != c.want {
				t.Fatalf("LayeredOutputCount = %d, want %d", got, c.want)
			}
			// 默认口径（任务 API，一任务一产物）不把 layers 算进去：
			// 异步链路上按 N+1 预扣会让余额只够 1 张的请求被闸门误拒。
			if got := EstimatedOutputCount(&dto.ImageRequest{Extra: req.Extra}); got != 1 {
				t.Fatalf("EstimatedOutputCount 默认口径应保持 1，得到 %d", got)
			}
		})
	}
}

// WithOutputCount 换掉产出张数时必须重算总价，否则「预扣按 N+1 张、金额还是 1 张」。
func TestEstimateWithOutputCount(t *testing.T) {
	cfg := &ratio_setting.PerImagePricing{
		Tiers: []ratio_setting.PerImageTier{{MaxPixels: 4096 * 4096, Price: 0.3}},
	}
	req := &dto.ImageRequest{Size: "1024x1024", Extra: map[string]json.RawMessage{"layers": json.RawMessage(`4`)}}
	est := EstimatePerImage(cfg, req)
	if est.OutputCount != 1 {
		t.Fatalf("默认口径 OutputCount = %d, want 1", est.OutputCount)
	}
	got := est.WithOutputCount(LayeredOutputCount(req))
	if got.OutputCount != 5 {
		t.Fatalf("OutputCount = %d, want 5", got.OutputCount)
	}
	if math.Abs(got.Total-5*0.3) > 1e-9 {
		t.Fatalf("Total = %v, want %v", got.Total, 5*0.3)
	}
	// n <= 0 视为不需要覆盖
	if same := est.WithOutputCount(0); same != est {
		t.Fatalf("WithOutputCount(0) 不应改变估算")
	}
}
