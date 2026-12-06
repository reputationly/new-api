package imagebilling

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

func Pixels(size string) int {
	s := strings.ToLower(strings.TrimSpace(size))
	if s == "" || s == "auto" {
		return 2048 * 2048
	}
	presets := map[string]int{
		"1k": 1024 * 1024, "1.5k": 1536 * 1536, "2k": 2048 * 2048,
		"3k": 3072 * 3072, "4k": 4096 * 4096,
	}
	if v, ok := presets[s]; ok {
		return v
	}
	sep := strings.IndexAny(s, "x*")
	if sep > 0 {
		w, err1 := strconv.Atoi(s[:sep])
		h, err2 := strconv.Atoi(s[sep+1:])
		if err1 == nil && err2 == nil && w > 0 && h > 0 {
			return w * h
		}
	}
	return math.MaxInt
}

func ReferenceCount(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var arr []any
	if err := common.Unmarshal(raw, &arr); err == nil {
		return len(arr)
	}
	return 1
}

func maxImages(raw json.RawMessage, def int) int {
	if len(raw) == 0 {
		return def
	}
	var v struct {
		MaxImages int `json:"max_images"`
	}
	if err := common.Unmarshal(raw, &v); err == nil && v.MaxImages > 0 {
		return v.MaxImages
	}
	return def
}

func extra(req *dto.ImageRequest, key string) json.RawMessage {
	if req == nil || req.Extra == nil {
		return nil
	}
	return req.Extra[key]
}

// extraFlagEnabled 判断客户端是否**启用了**某个布尔开关。
//
// 不能只看「键存在」：ImageRequest.UnmarshalJSON 把未声明字段整体塞进 Extra，
// 于是 {"layer_decomposition": false}（不少 SDK 固定发这个字段）与
// {"layer_decomposition": null} 都会被当成「传了」，进而按 31 张预扣——
// 一个显式关闭的请求被预扣 31 倍，余额不足的正常请求会被闸门直接拒掉。
func extraFlagEnabled(req *dto.ImageRequest, key string) bool {
	raw := extra(req, key)
	if len(raw) == 0 {
		return false
	}
	var flag bool
	if err := common.Unmarshal(raw, &flag); err == nil {
		return flag
	}
	var text string
	if err := common.Unmarshal(raw, &text); err == nil {
		return strings.EqualFold(strings.TrimSpace(text), "true")
	}
	return false
}

// LayersWithPresence 取请求里的拆层数（分层图像模型用），并告诉调用方字段是否存在。
//
// 数字与数字字符串两种写法都出现过，都要认，否则调用方传了 layers 却被当成
// 「未指定」，退化成默认层数而且不报错。
//
// 必须把「显式传 0」和「没传」分开：分层链路要把 0 原样送到引擎，由引擎回
// 400（合法区间 2~10）—— 混成「未指定」的话，用户填错的层数会被静默忽略。
func LayersWithPresence(req *dto.ImageRequest) (int, bool) {
	raw := extra(req, "layers")
	if len(raw) == 0 {
		return 0, false
	}
	var n int
	if err := common.Unmarshal(raw, &n); err == nil {
		return n, true
	}
	var text string
	if err := common.Unmarshal(raw, &text); err == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(text)); err == nil {
			return v, true
		}
	}
	return 0, false
}

// Layers 只要值，用于分不清「0」与「未传」也无所谓的场景（例如估算张数）。
func Layers(req *dto.ImageRequest) int {
	n, _ := LayersWithPresence(req)
	return n
}

// LayeredOutputCount 返回分层图像请求的产出张数：N 张层 + 1 张合成图；非分层返回 0。
//
// **只适用于同步生图链路**——只有它走引擎的 chat/completions（唯一返回真分层的入口）。
// 异步任务走任务 API，按 facade 契约一个任务只有一个产物，调用方不要把它算进去。
func LayeredOutputCount(req *dto.ImageRequest) int {
	n := Layers(req)
	if n < 2 {
		return 0
	}
	return n + 1
}

func EstimatedOutputCount(req *dto.ImageRequest) int {
	if req == nil {
		return 1
	}
	if extraFlagEnabled(req, "layer_decomposition") {
		return maxImages(extra(req, "layer_decomposition_options"), 30) + 1
	}
	var sequential string
	if raw := extra(req, "sequential_image_generation"); len(raw) > 0 {
		_ = common.Unmarshal(raw, &sequential)
	}
	if sequential == "auto" {
		return maxImages(extra(req, "sequential_image_generation_options"), 15)
	}
	if req.N != nil && *req.N > 0 {
		return int(*req.N)
	}
	return 1
}

type Estimate struct {
	OutputCount int
	InputCount  int
	OutputPrice float64
	InputPrice  float64
	Total       float64
}

// WithOutputCount 用已估出的单价重算总价，只替换产出张数。
// 给「张数已知、但默认口径算不出来」的场景用（例如分层请求的 N+1 张）。
// n <= 0 视为「不需要覆盖」，原样返回。
func (e Estimate) WithOutputCount(n int) Estimate {
	if n <= 0 || n == e.OutputCount {
		return e
	}
	e.OutputCount = n
	e.Total = float64(n)*e.OutputPrice + float64(e.InputCount)*e.InputPrice
	return e
}

func EstimatePerImage(cfg *ratio_setting.PerImagePricing, req *dto.ImageRequest) Estimate {
	out := Estimate{OutputCount: EstimatedOutputCount(req)}
	if req != nil {
		out.InputCount = ReferenceCount(req.Image)
	}
	if cfg == nil {
		return out
	}
	pixels := math.MaxInt
	if req != nil {
		pixels = Pixels(req.Size)
	}
	if tier, ok := cfg.PriceForPixels(pixels); ok {
		out.OutputPrice = tier.Price
	}
	out.InputPrice = cfg.InputImage
	out.Total = float64(out.OutputCount)*out.OutputPrice + float64(out.InputCount)*out.InputPrice
	return out
}
