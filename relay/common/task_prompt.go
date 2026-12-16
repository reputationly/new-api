package common

import (
	"strings"

	"github.com/QuantumNous/new-api/dto"
	"github.com/gin-gonic/gin"
)

// TaskPromptFromContext 返回异步任务提交时解析出的提示词。
//
// task_request 是校验阶段存进 context 的归一化请求（TaskSubmitReq）。Suno 存的是
// 自己的请求类型，这里一并兼容。提示词不是必填项（如超分、视频配音），取不到时
// 返回空串，由展示侧决定是否隐藏。
func TaskPromptFromContext(c *gin.Context) string {
	if c == nil {
		return ""
	}
	value, exists := c.Get("task_request")
	if !exists {
		return ""
	}
	switch req := value.(type) {
	case TaskSubmitReq:
		return req.Prompt
	case *TaskSubmitReq:
		if req != nil {
			return req.Prompt
		}
	case *dto.SunoSubmitReq:
		if req == nil {
			return ""
		}
		if req.Prompt != "" {
			return req.Prompt
		}
		return req.GptDescriptionPrompt
	}
	return ""
}

// TaskPromptFromRequest 返回同步图片任务请求里的提示词。
//
// 同步生图（/v1/images/generations|edits）不经 ValidateRequestAndSetAction，
// 也就没有 task_request；它的提示词在解析好的请求里。chat 内联出图没有单一的
// prompt 字段，取最后一条用户消息的文本作为生成提示词。
func TaskPromptFromRequest(req dto.Request) string {
	switch r := req.(type) {
	case *dto.ImageRequest:
		if r == nil {
			return ""
		}
		return r.Prompt
	case *dto.GeneralOpenAIRequest:
		if r == nil {
			return ""
		}
		for i := len(r.Messages) - 1; i >= 0; i-- {
			if strings.EqualFold(r.Messages[i].Role, "user") {
				if text := r.Messages[i].StringContent(); text != "" {
					return text
				}
			}
		}
	case *dto.GeminiChatRequest:
		if r == nil {
			return ""
		}
		for i := len(r.Contents) - 1; i >= 0; i-- {
			role := r.Contents[i].Role
			if role != "" && !strings.EqualFold(role, "user") {
				continue
			}
			var texts []string
			for _, part := range r.Contents[i].Parts {
				if part.Text != "" {
					texts = append(texts, part.Text)
				}
			}
			if text := strings.Join(texts, "\n"); text != "" {
				return text
			}
		}
	}
	return ""
}
