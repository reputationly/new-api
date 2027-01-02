package arkv3

import (
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

// applyMagi2CreateRules 是官方兼容层对自建 MAGI-2 模型（如 magi-2-lite）的协议整形与
// 能力门。只有 VideoModelConfig 中声明 engine=magi-2 的公开模型名会进入这里；官方渠道
// 的 magi-2 和其他 Ark 模型保持原有的官方规则。
//
// 原则：官方协议形状照搬，自建做不到的显式拒绝，不静默降级。自建 Magi2VideoPipeline
// 只支持 t2v / i2v（仅首帧）/ r2va，4–30 秒、540p/720p、六档比例，始终带音轨；不提供
// 尾帧/首尾帧、提示词增强、关闭音轨、1080p。提示词增强等由最外层聚合编排负责。
func applyMagi2CreateRules(req *CreateRequest, taskType string) *APIError {
	switch taskType {
	case taskTypeT2V, taskTypeI2V, taskTypeR2VA:
	default:
		return badRequest(fmt.Sprintf(
			"MAGI-2 self-hosted deployment supports only t2v, i2v and r2va; task type %q is not supported (no last-frame/keyframe conditioning)",
			taskType))
	}

	// frames 是 Ark/Seedance 的帧数入口；自建模型使用 duration 秒，不做猜测换算。
	if req.Frames != nil {
		return badRequest("frames is not supported for MAGI-2; use integer duration in seconds")
	}
	if req.Duration == nil {
		d := arkInt(common.Magi2DefaultDurationSec)
		req.Duration = &d
	}
	if err := common.ValidateMagi2Duration(int(*req.Duration)); err != nil {
		return badRequest(err.Error())
	}

	// 分辨率：自建最高 720p（540p 是网关扩展档）；官方 1080p 不静默降级。
	resolution := strings.TrimSpace(req.Resolution)
	if resolution == "" {
		resolution = common.Magi2DefaultResolution
	}
	normalizedResolution, ok := common.NormalizeMagi2Resolution(resolution)
	if !ok {
		return badRequest(fmt.Sprintf(
			"resolution=%q is not supported by self-hosted MAGI-2; choose 540p or 720p (1080p is not available)",
			req.Resolution))
	}
	req.Resolution = normalizedResolution

	ratio := strings.TrimSpace(req.Ratio)
	if ratio == "" {
		ratio = common.Magi2DefaultRatio
	}
	normalizedRatio, ok := common.NormalizeMagi2Ratio(ratio)
	if !ok {
		return badRequest(fmt.Sprintf(
			"ratio=%q is not supported by self-hosted MAGI-2; choose %s (adaptive is not supported)",
			req.Ratio, strings.Join(common.Magi2SupportedRatios(), " / ")))
	}
	req.Ratio = normalizedRatio

	// 自建引擎始终输出音轨；显式关闭不支持。
	if req.GenerateAudio != nil && !*req.GenerateAudio {
		return badRequest("generate_audio=false is not supported by self-hosted MAGI-2; generated videos include the native audio track")
	}
	// 提示词增强由最外层聚合编排负责；本层显式 true 时拒绝，避免误以为已增强。
	if req.EnhancePrompt != nil && *req.EnhancePrompt {
		return badRequest("enhance_prompt=true is not supported by self-hosted MAGI-2; prompt enhancement must be provided by the outer orchestration layer")
	}
	if req.Watermark != nil && *req.Watermark {
		return badRequest("watermark=true is not supported by self-hosted MAGI-2")
	}
	if req.ReturnLastFrame != nil && *req.ReturnLastFrame {
		return badRequest("return_last_frame=true is not supported by self-hosted MAGI-2")
	}
	if req.Draft != nil && *req.Draft {
		return badRequest("draft=true is not supported by self-hosted MAGI-2")
	}
	if req.CameraFixed != nil && *req.CameraFixed {
		return badRequest("camera_fixed=true is not supported by self-hosted MAGI-2")
	}
	if len(req.Tools) > 0 {
		return badRequest("tools are not supported by self-hosted MAGI-2")
	}
	if req.Priority != nil && int(*req.Priority) != 0 {
		return badRequest("priority is not supported by self-hosted MAGI-2")
	}
	if tier := strings.ToLower(strings.TrimSpace(req.ServiceTier)); tier != "" && tier != ServiceTierDefault {
		return badRequest(fmt.Sprintf("service_tier=%q is not supported by self-hosted MAGI-2", req.ServiceTier))
	}
	if req.ExecutionExpiresAfter != nil {
		return badRequest("execution_expires_after is not supported by self-hosted MAGI-2")
	}
	if strings.TrimSpace(req.OmniReferenceTaskType) != "" {
		return badRequest("omni_reference_task_type is not supported by self-hosted MAGI-2")
	}
	if format := strings.ToLower(strings.TrimSpace(req.OutputFormat)); format != "" && format != "mp4" {
		return badRequest(fmt.Sprintf("output_format=%q is not supported by self-hosted MAGI-2 (only mp4)", req.OutputFormat))
	}
	return nil
}
