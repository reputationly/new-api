package gemini

import (
	"context"
	"encoding/base64"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/moderation"

	"github.com/gin-gonic/gin"
)

// Gemini 的两种响应形态（原生 generateContent 与 OpenAI 兼容 chat）都把生成的图片以
// inlineData(base64) 塞在响应体里，而 RelayMode 里没有对应的图片模式，任务日志因此
// 查不到这类调用（见 relay/image_sync_task.go）。这里做两件事：
//
//  1. 非流式：只标记「产出了图片」，任务记录照写但没有 OBS 预览（不再为了日志另存）；
//  2. 流式：只标记「产出了图片」，任务记录照写但没有图——SSE 分片里的 base64 要跨块
//     拼接才能还原，留待后续。
//
// 客户端拿到的响应体一个字都不改。这里不写 OBS：既然 chat/native 的交付形态就是
// base64，审核无法改变「用户已经拿到」的事实，额外落一份 OBS 只会让记录说
// 「已拦截」而用户手里仍有图，并白白增加一次视觉审核延迟与一份 OBS 风险。
func captureGeminiInlineImages(c *gin.Context, _ *relaycommon.RelayInfo, candidates []dto.GeminiChatCandidate) {
	if c == nil || len(candidates) == 0 {
		return
	}
	part := firstInlineImagePart(candidates)
	if part == nil {
		return
	}
	relaycommon.MarkSyncImageProduced(c)
}

// persistGeminiInlineImages 逐张落盘响应里的内联图片，返回与「图片出现顺序」对齐的
// 签名 URL。**只有客户端明确要 url（也就是要 OBS 交付）时才调用**。
//
// 无 OBS 审核准入或落盘失败的项对应位置给空串，调用方逐张退回 b64；但**审核命中**
// 会返回 blocked，由调用方整单报错——不能把「OBS 拒绝」当成「落盘失败」继续发图，
// 否则审核记录写着 enforced=true 而用户仍拿到图片。
// 审核**不可用**（非内容问题）时删掉已落盘对象、返回 (nil, nil)，调用方退回 b64
// 原样交付——inlineData 本身就是不经过 OBS 的交付形态，犯不着为此拒单。
func persistGeminiInlineImages(c *gin.Context, info *relaycommon.RelayInfo, candidates []dto.GeminiChatCandidate) ([]string, *moderation.OutputModerationResult) {
	if c == nil || info == nil || len(candidates) == 0 {
		return nil, nil
	}
	if !moderation.OutputMediaActive(info.UsingGroup, info.OriginModelName, info.GetChannelId()) {
		return nil, nil
	}
	ctx := context.Background()
	if c.Request != nil {
		ctx = c.Request.Context()
	}
	modReq := &moderation.Request{
		UserId:    info.UserId,
		ChannelId: info.GetChannelId(),
		Username:  common.GetContextKeyString(c, constant.ContextKeyUserName),
		TokenId:   info.TokenId,
		Group:     info.UsingGroup,
		ModelName: info.OriginModelName,
		RequestId: info.RequestId,
		Stage:     moderation.StageOutput,
	}
	var urls []string
	var writtenKeys []string
	var passedKeys []string
	for i := range candidates {
		parts := candidates[i].Content.Parts
		for j := range parts {
			part := &parts[j]
			if !isInlineImagePart(part) {
				continue
			}
			relaycommon.MarkSyncImageProduced(c)
			raw, err := base64.StdEncoding.DecodeString(part.InlineData.Data)
			if err != nil {
				logger.LogError(c, "decode inline image for task log failed: "+err.Error())
				urls = append(urls, "")
				continue
			}
			signed, key, err := service.PersistInlineImageToOBS(
				ctx, info.UserId, info.UsingGroup, info.OriginModelName,
				raw, extFromImageMime(part.InlineData.MimeType),
			)
			if err != nil {
				logger.LogError(c, "persist inline image for task log failed: "+err.Error())
				urls = append(urls, "")
				continue
			}
			writtenKeys = append(writtenKeys, key)
			if mr := moderation.ModerateOBSImageOutput(ctx, modReq, key); mr.Unavailable {
				// 审核能力不可用：删掉已落盘的全部对象，返回 (nil, nil) 让调用方
				// 退回 b64 交付（本来就是非 OBS 形态），不拒单也不计费拦截。
				// 同批 review 图的异步取证还在跑，先等它读完源对象再删。
				moderation.WaitEvidenceUploads(info.RequestId)
				moderation.DeleteOBSOutputKeys(ctx, writtenKeys)
				logger.LogWarn(c, "output moderation unavailable ("+mr.Reason+"), falling back to b64 delivery")
				return nil, nil
			} else if mr.Blocked {
				// 整单失败，不交付任何一张；把前面已经审过并落盘的 OBS 也一起清掉，
				// 否则请求失败后它们成了没有引用、也没人赔的孤儿对象。
				moderation.WaitEvidenceUploads(info.RequestId)
				moderation.DeleteOBSOutputKeys(ctx, writtenKeys)
				return nil, &mr
			}
			passedKeys = append(passedKeys, key)
			urls = append(urls, signed)
		}
	}
	if len(passedKeys) > 0 {
		relaycommon.AppendSyncImageOBSKeys(c, passedKeys...)
	}
	return urls, nil
}

// wantsImageURL 决定 /v1/images/generations 回 url 还是 b64_json。
//
// **缺省回 b64**，只有客户端显式要 url 才转链接：这条 gemini 路径此前一直回
// base64，改成缺省 url 会让老客户端（按 b64_json 解析）直接拿不到图。
// 注意上游 Gemini 只给 inlineData（base64），没有 URL 可透传——这里的 url 一律是
// 我方 OBS 的签名链接（有效期取 SignedURLTTLHours，默认 7 天）。
func wantsImageURL(responseFormat string) bool {
	return strings.EqualFold(strings.TrimSpace(responseFormat), "url")
}

// imageResponseFormat 取客户端原始请求里的 response_format；拿不到时按缺省（url）处理。
func imageResponseFormat(info *relaycommon.RelayInfo) string {
	if info == nil || info.Request == nil {
		return ""
	}
	if req, ok := info.Request.(*dto.ImageRequest); ok && req != nil {
		return req.ResponseFormat
	}
	return ""
}

func isInlineImagePart(part *dto.GeminiPart) bool {
	if part == nil || part.InlineData == nil || part.InlineData.Data == "" {
		return false
	}
	return strings.HasPrefix(strings.ToLower(part.InlineData.MimeType), "image/")
}

// markIfGeminiChunkHasImage 流式路径在每个 SSE 分片里判定：只有真的读到非空
// image/* 分片才打「产出了图片」标记。
//
// 不能按模型能力预判——图片模型回纯文本（拒答、只返回说明文字）时也会被记成一条
// 成功的出图任务，任务日志里就是一堆没有图的记录。
func markIfGeminiChunkHasImage(c *gin.Context, chunk *dto.GeminiChatResponse) {
	if c == nil || chunk == nil || len(chunk.Candidates) == 0 {
		return
	}
	for i := range chunk.Candidates {
		parts := chunk.Candidates[i].Content.Parts
		for j := range parts {
			if isInlineImagePart(&parts[j]) {
				relaycommon.MarkSyncImageProduced(c)
				return
			}
		}
	}
}

func firstInlineImagePart(candidates []dto.GeminiChatCandidate) *dto.GeminiPart {
	for i := range candidates {
		parts := candidates[i].Content.Parts
		for j := range parts {
			if isInlineImagePart(&parts[j]) {
				return &parts[j]
			}
		}
	}
	return nil
}

func extFromImageMime(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/webp":
		return "webp"
	case "image/gif":
		return "gif"
	default:
		return "png"
	}
}
