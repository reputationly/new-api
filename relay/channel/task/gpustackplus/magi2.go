package gpustackplus

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel/gpustackplus/nfsinput"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

// buildMagi2RequestBody 是 GPUStackPlus 适配器的 MAGI-2 专用整形。
//
// 对客协议参考官方 MAGI-2（Ark 兼容协议）的形状；落 GPUStack / vLLM-Omni 时只发
// 引擎真正认识的字段：model / prompt / user_id / task_type / seconds / size / fps /
// seed / input_refs。平台内部的 8 步、12.5→25 fps、RIFE 全部由镜像自己完成，适配器
// 不写 num_inference_steps，也不写 wan 的 target_video_length。
func buildMagi2RequestBody(
	c *gin.Context,
	info *relaycommon.RelayInfo,
	req *relaycommon.TaskSubmitReq,
	taskType string,
	modelName string,
) (io.Reader, error) {
	displayName := firstNonEmpty(req.Model, info.OriginModelName, modelName)
	switch taskType {
	case "t2v", "i2v", "r2va":
	default:
		return nil, localBadRequest(fmt.Errorf(
			"model %s supports only t2v, i2v and r2va; task type %q is not supported (no last-frame/keyframe conditioning)",
			displayName, taskType))
	}
	if err := validateMagi2Metadata(req.Metadata); err != nil {
		return nil, localBadRequest(err)
	}

	duration, err := magi2Duration(req)
	if err != nil {
		return nil, localBadRequest(err)
	}
	size, err := resolveMagi2Size(req, taskType)
	if err != nil {
		return nil, localBadRequest(err)
	}
	refs, err := materializeMagi2Inputs(c, info, taskType, modelName, displayName, req)
	if err != nil {
		return nil, localBadRequest(err)
	}

	body := map[string]any{
		"model":     modelName,
		"prompt":    req.Prompt,
		"user_id":   strconv.Itoa(info.UserId),
		"task_type": taskType,
		"seconds":   strconv.Itoa(duration),
		// 对外是 25fps。显式下发让 GPUStack/引擎走 12.5 草稿 + 同请求内 RIFE 的快速路径，
		// 不依赖部署默认值；这不是对客参数，官方协议里也没有 fps 字段。
		"fps":  25,
		"size": size,
	}
	if len(refs) > 0 {
		body["input_refs"] = refs
	}
	if seed, ok, err := magi2MetadataInt(req.Metadata, "seed"); err != nil {
		return nil, localBadRequest(err)
	} else if ok {
		body["seed"] = seed
	}

	data, err := common.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("marshal magi2 request body: %w", err)
	}
	return bytes.NewReader(data), nil
}

func magi2Duration(req *relaycommon.TaskSubmitReq) (int, error) {
	if req.Duration > 0 {
		if err := common.ValidateMagi2Duration(req.Duration); err != nil {
			return 0, err
		}
		return req.Duration, nil
	}
	if req.Duration < 0 {
		return 0, fmt.Errorf("duration must be a positive integer")
	}
	if s := strings.TrimSpace(req.Seconds); s != "" {
		sec, err := strconv.Atoi(s)
		if err != nil {
			return 0, fmt.Errorf("seconds must be an integer: %q", req.Seconds)
		}
		if err := common.ValidateMagi2Duration(sec); err != nil {
			return 0, err
		}
		return sec, nil
	}
	return common.Magi2DefaultDurationSec, nil
}

func inferMagi2TaskType(req *relaycommon.TaskSubmitReq) (string, error) {
	if len(req.RefImages())+len(req.RefVideos())+len(req.RefAudios()) > 0 {
		return "r2va", nil
	}
	if len(req.Images) > 0 {
		if len(req.Images) == 1 {
			return "i2v", nil
		}
		return "", fmt.Errorf("MAGI-2 i2v accepts exactly one first-frame image; use metadata.task_type=r2va with metadata.src_ref_images for multiple reference images")
	}
	return "t2v", nil
}

// resolveMagi2Size 按 MAGI-2 引擎的尺寸契约算出精确像素。
//
// 对客官方协议用 resolution + ratio；OpenAI 风格 /v1/videos 也可直接给精确像素或
// 档位词。引擎只接受 540p/720p × 六档比例对应的固定画布，不能把 720P 这样的档位词
// 或官方 1080p 原样发给引擎。
func resolveMagi2Size(req *relaycommon.TaskSubmitReq, taskType string) (string, error) {
	resolutionStr := strings.TrimSpace(metadataString(req.Metadata, "resolution"))
	ratioStr := strings.TrimSpace(metadataString(req.Metadata, "ratio"))
	if ratioStr == "" {
		ratioStr = strings.TrimSpace(metadataString(req.Metadata, "aspect_ratio"))
	}
	// 体验区关键帧（task_type=i2v）的“跟随上传素材”：前端会下发输入图的
	// source_aspect_ratio；这里吸附到引擎支持的六档比例，避免竖图被缺省成 16:9。
	// 显式选了比例时前端会下发 metadata.ratio，上面的分支已经拿到，不会走这里。
	if ratioStr == "" && taskType == "i2v" {
		if aspect, ok := magi2MetadataFloat(req.Metadata, "source_aspect_ratio"); ok {
			if ratio, ok := common.Magi2NearestRatio(aspect); ok {
				ratioStr = ratio
			}
		}
	}
	sizeStr := strings.TrimSpace(req.Size)

	// 官方协议路径（或显式给了 resolution/ratio 的调用）：严格以档位词 + 比例为准。
	if resolutionStr != "" || ratioStr != "" {
		if resolutionStr == "" {
			resolutionStr = common.Magi2DefaultResolution
		}
		resolution, ok := common.NormalizeMagi2Resolution(resolutionStr)
		if !ok {
			return "", fmt.Errorf(
				"resolution=%q is not supported by self-hosted MAGI-2; choose %s (1080p is not available)",
				resolutionStr, strings.Join(common.Magi2SupportedResolutions(), " / "))
		}
		if ratioStr == "" {
			ratioStr = common.Magi2DefaultRatio
		}
		ratio, ok := common.NormalizeMagi2Ratio(ratioStr)
		if !ok {
			return "", fmt.Errorf(
				"ratio=%q is not supported by self-hosted MAGI-2; choose %s (adaptive is not supported)",
				ratioStr, strings.Join(common.Magi2SupportedRatios(), " / "))
		}
		size, ok := common.Magi2SizeFor(resolution, ratio)
		if !ok {
			return "", fmt.Errorf("unsupported MAGI-2 resolution/ratio combination: %s + %s", resolution, ratio)
		}
		return size, nil
	}

	// /v1/videos 直接给精确像素：必须是引擎放行的那 12 个画布之一。
	if sizeStr != "" {
		if resolution, ratio, ok := common.Magi2ResolutionRatioForSize(sizeStr); ok {
			size, ok := common.Magi2SizeFor(resolution, ratio)
			if !ok {
				return "", fmt.Errorf("unsupported MAGI-2 size %q", sizeStr)
			}
			return size, nil
		}
		// 档位词（720P）或官方比例（16:9）。
		if resolution, ok := common.NormalizeMagi2Resolution(sizeStr); ok {
			size, _ := common.Magi2SizeFor(resolution, common.Magi2DefaultRatio)
			return size, nil
		}
		if ratio, ok := common.NormalizeMagi2Ratio(sizeStr); ok {
			size, _ := common.Magi2SizeFor(common.Magi2DefaultResolution, ratio)
			return size, nil
		}
		return "", fmt.Errorf(
			"size=%q is not supported by self-hosted MAGI-2; use 1280x720 / 720x1280 / 960x960 or another supported 540p/720p canvas, or pass resolution + ratio",
			sizeStr)
	}

	size, _ := common.Magi2SizeFor(common.Magi2DefaultResolution, common.Magi2DefaultRatio)
	return size, nil
}

// materializeMagi2Inputs 校验 MAGI-2 能力上限并物化输入到共享 NFS。
//
// 官方协议里帧角色与参考角色互斥、不支持尾帧；这里再按 task_type 把媒体口径收紧，
// 同时防御不经过官方兼容层、直接打 /v1/videos 的调用方。
func materializeMagi2Inputs(
	c *gin.Context,
	info *relaycommon.RelayInfo,
	taskType, modelName, displayName string,
	req *relaycommon.TaskSubmitReq,
) (map[string][]string, error) {
	refImages := req.RefImages()
	refVideos := req.RefVideos()
	refAudios := req.RefAudios()
	hasRefs := len(refImages)+len(refVideos)+len(refAudios) > 0

	switch taskType {
	case "t2v":
		if req.HasImage() || hasRefs {
			return nil, fmt.Errorf("model %s task_type=t2v accepts text only; no media input", displayName)
		}
		return nil, nil
	case "i2v":
		if len(req.Images) != 1 {
			return nil, fmt.Errorf("model %s task_type=i2v requires exactly one image as the first frame, got %d", displayName, len(req.Images))
		}
		if hasRefs {
			return nil, fmt.Errorf("model %s task_type=i2v accepts only the first-frame image; other reference media is not supported", displayName)
		}
		m := newVideoMaterializer(info, taskType, modelName, *req)
		ctx := c.Request.Context()
		if err := m.AddString(ctx, nfsinput.FieldImage, 0, false, req.Images[0]); err != nil {
			m.Cleanup()
			return nil, err
		}
		return m.Refs(), nil
	case "r2va":
		// 官方协议：first_frame/last_frame 与 reference_* 互斥；自建引擎的混合首帧+参考
		// 属于内部额外能力，不通过“官方兼容层”入口暴露。
		if req.HasImage() {
			return nil, fmt.Errorf("model %s task_type=r2va accepts reference images through metadata.src_ref_images, not top-level first-frame images", displayName)
		}
		if len(refImages) > common.Magi2MaxReferenceImages {
			return nil, fmt.Errorf("model %s r2va allows at most %d reference images, got %d", displayName, common.Magi2MaxReferenceImages, len(refImages))
		}
		if len(refVideos) > common.Magi2MaxReferenceVideos {
			return nil, fmt.Errorf("model %s r2va allows at most %d reference videos, got %d", displayName, common.Magi2MaxReferenceVideos, len(refVideos))
		}
		if len(refAudios) > common.Magi2MaxReferenceAudios {
			return nil, fmt.Errorf("model %s r2va allows at most %d reference audios, got %d", displayName, common.Magi2MaxReferenceAudios, len(refAudios))
		}
		if total := len(refImages) + len(refVideos) + len(refAudios); total > common.Magi2MaxReferenceMedia {
			return nil, fmt.Errorf("model %s r2va allows at most %d reference media items in total, got %d", displayName, common.Magi2MaxReferenceMedia, total)
		}
		if !hasRefs {
			return nil, fmt.Errorf("model %s task_type=r2va requires at least one reference image, video or audio", displayName)
		}
		m := newVideoMaterializer(info, taskType, modelName, *req)
		ctx := c.Request.Context()
		for i, img := range refImages {
			if err := m.AddString(ctx, nfsinput.FieldImage, i, true, img); err != nil {
				m.Cleanup()
				return nil, err
			}
		}
		for i, video := range refVideos {
			if err := m.AddString(ctx, nfsinput.FieldVideo, i, true, video); err != nil {
				m.Cleanup()
				return nil, err
			}
		}
		for i, audio := range refAudios {
			if err := m.AddString(ctx, nfsinput.FieldAudio, i, true, audio); err != nil {
				m.Cleanup()
				return nil, err
			}
		}
		return m.Refs(), nil
	default:
		return nil, fmt.Errorf("model %s task_type=%q is not supported by MAGI-2", displayName, taskType)
	}
}

// validateMagi2Metadata 拦截官方协议里自建没有的能力，避免 /v1/videos 路径（以及
// 适配器的双重防线）静默忽略后让调用方误以为能力生效。
func validateMagi2Metadata(md map[string]any) error {
	if v, ok, err := magi2MetadataBool(md, "enhance_prompt"); err != nil {
		return err
	} else if ok && v {
		return fmt.Errorf("enhance_prompt=true is not supported by self-hosted MAGI-2; prompt enhancement must be provided by the outer orchestration layer")
	}
	if v, ok, err := magi2MetadataBool(md, "generate_audio"); err != nil {
		return err
	} else if ok && !v {
		return fmt.Errorf("generate_audio=false is not supported by self-hosted MAGI-2; generated videos include the native audio track")
	}
	for _, key := range []string{"watermark", "return_last_frame", "draft", "camera_fixed"} {
		if v, ok, err := magi2MetadataBool(md, key); err != nil {
			return err
		} else if ok && v {
			return fmt.Errorf("%s=true is not supported by self-hosted MAGI-2", key)
		}
	}
	if v, ok := md["frames"]; ok && v != nil {
		return fmt.Errorf("frames is not supported for MAGI-2; use integer duration in seconds")
	}
	if v, ok := md["tools"]; ok && magi2NonEmpty(v) {
		return fmt.Errorf("tools are not supported by self-hosted MAGI-2")
	}
	if v, ok, err := magi2MetadataInt(md, "priority"); err != nil {
		return err
	} else if ok && v != 0 {
		return fmt.Errorf("priority is not supported by self-hosted MAGI-2")
	}
	if v, ok, err := magi2MetadataInt(md, "execution_expires_after"); err != nil {
		return err
	} else if ok && v != 0 {
		return fmt.Errorf("execution_expires_after is not supported by self-hosted MAGI-2")
	}
	if tier := strings.ToLower(strings.TrimSpace(metadataString(md, "service_tier"))); tier != "" && tier != "default" {
		return fmt.Errorf("service_tier=%q is not supported by self-hosted MAGI-2", tier)
	}
	if v := strings.TrimSpace(metadataString(md, "omni_reference_task_type")); v != "" {
		return fmt.Errorf("omni_reference_task_type is not supported by self-hosted MAGI-2")
	}
	if format := strings.ToLower(strings.TrimSpace(metadataString(md, "output_format"))); format != "" && format != "mp4" {
		return fmt.Errorf("output_format=%q is not supported by self-hosted MAGI-2 (only mp4)", format)
	}
	return nil
}

func magi2MetadataBool(md map[string]any, key string) (value, present bool, err error) {
	v, ok := md[key]
	if !ok || v == nil {
		return false, false, nil
	}
	switch b := v.(type) {
	case bool:
		return b, true, nil
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(b))
		if err != nil {
			return false, true, fmt.Errorf("%s must be a boolean", key)
		}
		return parsed, true, nil
	default:
		return false, true, fmt.Errorf("%s must be a boolean", key)
	}
}

func magi2MetadataInt(md map[string]any, key string) (value int64, present bool, err error) {
	v, ok := md[key]
	if !ok || v == nil {
		return 0, false, nil
	}
	switch n := v.(type) {
	case int:
		return int64(n), true, nil
	case int64:
		return n, true, nil
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return 0, true, fmt.Errorf("%s must be an integer", key)
		}
		return int64(n), true, nil
	case string:
		parsed, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		if err != nil {
			return 0, true, fmt.Errorf("%s must be an integer", key)
		}
		return parsed, true, nil
	default:
		return 0, true, fmt.Errorf("%s must be an integer", key)
	}
}

// magi2MetadataFloat 读取浮点 metadata。source_aspect_ratio 由体验区前端按图片
// 真实宽高比计算后下发（number），兼容字符串形态，避免 JSON 解码类型差异导致丢失。
func magi2MetadataFloat(md map[string]any, key string) (float64, bool) {
	if md == nil {
		return 0, false
	}
	switch v := md[key].(type) {
	case float64:
		return v, true
	case float32:
		return float64(v), true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err == nil {
			return f, true
		}
	}
	return 0, false
}

func magi2NonEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(x) != ""
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	default:
		return true
	}
}
