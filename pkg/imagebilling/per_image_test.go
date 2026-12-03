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
