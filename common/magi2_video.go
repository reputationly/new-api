package common

import (
	"fmt"
	"math"
	"strings"
)

// MAGI-2 的对外协议形状参考官方 MAGI-2（Ark 兼容协议）；能力以自建 vLLM-Omni
// Magi2VideoPipeline 为准。这里集中放协议层与 GPUStackPlus 适配器共用的能力表，
// 避免两处各写一份尺寸/时长白名单后漂移。
const (
	Magi2DefaultDurationSec = 5
	Magi2MinDurationSec     = 4
	Magi2MaxDurationSec     = 30

	// 官方 Ark 兼容 MAGI-2 的参考上限：10 图 / 5 视频 / 5 音频、内容项总数 21（含 text）。
	// 自建引擎内部可以承载更多，但对客协议按官方上限收口，避免“官方能过、自建拒绝”
	// 或反过来的行为差异。
	Magi2MaxReferenceImages = 10
	Magi2MaxReferenceVideos = 5
	Magi2MaxReferenceAudios = 5
	Magi2MaxReferenceMedia  = 20
	Magi2MaxContentItems    = 21

	Magi2DefaultResolution = "720p"
	Magi2DefaultRatio      = "16:9"
)

// Magi2SizesByResolution 是 vLLM-Omni Magi2VideoPipeline 实际接受的画布。
// 与镜像内 vllm_omni.diffusion.models.magi2.configuration.MAGI2_SIZES_BY_RESOLUTION 一致；
// 自建最高 720p，540p 是扩展档（官方档位词里没有）。
var magi2SizesByResolution = map[string]map[string]string{
	"540p": {
		"16:9": "896x512",
		"9:16": "512x896",
		"4:3":  "832x624",
		"3:4":  "624x832",
		"1:1":  "720x720",
		"21:9": "1120x480",
	},
	"720p": {
		"16:9": "1280x720",
		"9:16": "720x1280",
		"4:3":  "1120x832",
		"3:4":  "832x1120",
		"1:1":  "960x960",
		"21:9": "1472x640",
	},
}

var magi2ResolutionList = []string{"540p", "720p"}
var magi2RatioList = []string{"16:9", "9:16", "4:3", "3:4", "1:1", "21:9"}

var magi2RatioAspects = map[string]float64{
	"16:9": 16.0 / 9.0,
	"9:16": 9.0 / 16.0,
	"4:3":  4.0 / 3.0,
	"3:4":  3.0 / 4.0,
	"1:1":  1,
	"21:9": 21.0 / 9.0,
}

// Magi2SupportedResolutions 返回错误提示用的稳定顺序列表。
func Magi2SupportedResolutions() []string {
	return append([]string(nil), magi2ResolutionList...)
}

func Magi2SupportedRatios() []string {
	return append([]string(nil), magi2RatioList...)
}

// IsMagi2Engine 判断候选模型名中是否有声明为 MAGI-2 引擎族的模型。
func IsMagi2Engine(candidates ...string) bool {
	return VideoEngineFamilyForModel(candidates...) == VideoEngineMagi2
}

// NormalizeMagi2Resolution 归一化并校验分辨率档位词；空值不合法，由调用方先补默认值。
func NormalizeMagi2Resolution(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := magi2SizesByResolution[v]; ok {
		return v, true
	}
	return "", false
}

// NormalizeMagi2Ratio 归一化并校验官方六档宽高比；adaptive/auto 自建引擎不支持。
func NormalizeMagi2Ratio(raw string) (string, bool) {
	v := strings.ToLower(strings.TrimSpace(raw))
	if _, ok := magi2SizesByResolution[Magi2DefaultResolution][v]; ok {
		return v, true
	}
	return "", false
}

// Magi2NearestRatio 把输入图/视频的宽高比（width/height）吸附到引擎支持的六档比例。
// 用于体验区关键帧的「跟随上传素材」：前端把 source_aspect_ratio 下发到 metadata，
// 这里按对数距离选最接近的一档，避免竖图在无比例参数时被默认成 16:9。
func Magi2NearestRatio(sourceAspect float64) (string, bool) {
	if math.IsNaN(sourceAspect) || math.IsInf(sourceAspect, 0) || sourceAspect <= 0 {
		return "", false
	}
	best := ""
	bestDist := math.Inf(1)
	for _, ratio := range magi2RatioList {
		target := magi2RatioAspects[ratio]
		if target <= 0 {
			continue
		}
		dist := math.Abs(math.Log(sourceAspect / target))
		if dist < bestDist {
			best, bestDist = ratio, dist
		}
	}
	return best, best != ""
}

// Magi2SizeFor 把分辨率档位 + 宽高比换成引擎接受的精确像素。
func Magi2SizeFor(resolution, ratio string) (string, bool) {
	res, ok := NormalizeMagi2Resolution(resolution)
	if !ok {
		return "", false
	}
	ar, ok := NormalizeMagi2Ratio(ratio)
	if !ok {
		return "", false
	}
	size, ok := magi2SizesByResolution[res][ar]
	return size, ok
}

// Magi2ResolutionRatioForSize 把精确像素反解为档位词 + 宽高比。
func Magi2ResolutionRatioForSize(size string) (resolution, ratio string, ok bool) {
	v := strings.ToLower(strings.TrimSpace(size))
	v = strings.ReplaceAll(v, " ", "")
	v = strings.ReplaceAll(v, "×", "x")
	for res, ratios := range magi2SizesByResolution {
		for ar, candidate := range ratios {
			if candidate == v {
				return res, ar, true
			}
		}
	}
	return "", "", false
}

// ValidateMagi2Duration 校验自建引擎实际可用的整数秒范围。
func ValidateMagi2Duration(seconds int) error {
	if seconds < Magi2MinDurationSec || seconds > Magi2MaxDurationSec {
		return fmt.Errorf(
			"duration must be an integer between %d and %d seconds for magi-2, got %d",
			Magi2MinDurationSec, Magi2MaxDurationSec, seconds)
	}
	return nil
}
