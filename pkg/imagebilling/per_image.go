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
