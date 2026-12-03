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

func EstimatedOutputCount(req *dto.ImageRequest) int {
	if req == nil {
		return 1
	}
	if len(extra(req, "layer_decomposition")) > 0 {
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
