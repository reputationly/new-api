package common

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/gin-gonic/gin"
)

func taskPromptContext(value any) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	if value != nil {
		c.Set("task_request", value)
	}
	return c
}

func TestTaskPromptFromContext(t *testing.T) {
	cases := []struct {
		name  string
		value any
		want  string
	}{
		{"TaskSubmitReq 值", TaskSubmitReq{Prompt: "一只猫"}, "一只猫"},
		{"TaskSubmitReq 指针", &TaskSubmitReq{Prompt: "一只狗"}, "一只狗"},
		{"Suno prompt", &dto.SunoSubmitReq{Prompt: "轻快的钢琴"}, "轻快的钢琴"},
		{
			"Suno 无 prompt 时取描述提示词",
			&dto.SunoSubmitReq{GptDescriptionPrompt: "雨夜爵士"},
			"雨夜爵士",
		},
		{"未写入 task_request", nil, ""},
		{"不认识的任务请求类型", struct{}{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TaskPromptFromContext(taskPromptContext(tc.value)); got != tc.want {
				t.Errorf("TaskPromptFromContext() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTaskPromptFromContextNilContext(t *testing.T) {
	if got := TaskPromptFromContext(nil); got != "" {
		t.Errorf("TaskPromptFromContext(nil) = %q, want empty", got)
	}
}

func TestTaskPromptFromRequest(t *testing.T) {
	if got := TaskPromptFromRequest(&dto.ImageRequest{Prompt: "一只橘猫"}); got != "一只橘猫" {
		t.Errorf("TaskPromptFromRequest(ImageRequest) = %q, want 一只橘猫", got)
	}
	if got := TaskPromptFromRequest(&dto.ImageRequest{Prompt: "  一只橘猫\n第二行  "}); got != "  一只橘猫\n第二行  " {
		t.Errorf("提示词被改坏了: %q", got)
	}
	if got := TaskPromptFromRequest(nil); got != "" {
		t.Errorf("TaskPromptFromRequest(nil) = %q, want empty", got)
	}
	if got := TaskPromptFromRequest(&dto.GeneralOpenAIRequest{}); got != "" {
		t.Errorf("没有消息的请求应返回空: %q", got)
	}
}

func TestTaskPromptFromChatRequest(t *testing.T) {
	openAIReq := &dto.GeneralOpenAIRequest{
		Messages: []dto.Message{
			{Role: "user", Content: "先画一只猫"},
			{Role: "assistant", Content: "好的"},
			{Role: "user", Content: "给它戴顶帽子"},
			{Role: "user", Content: []any{
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://cdn.example/cat.png"}},
			}},
		},
	}
	if got, want := TaskPromptFromRequest(openAIReq), "给它戴顶帽子"; got != want {
		t.Errorf("OpenAI chat 提示词 = %q, want %q", got, want)
	}

	geminiReq := &dto.GeminiChatRequest{
		Contents: []dto.GeminiChatContent{
			{Role: "user", Parts: []dto.GeminiPart{{Text: "先画一只猫"}}},
			{Role: "model", Parts: []dto.GeminiPart{{Text: "好的"}}},
			{Role: "user", Parts: []dto.GeminiPart{{Text: "给它戴顶帽子"}, {Text: "背景是晴天"}}},
		},
	}
	if got, want := TaskPromptFromRequest(geminiReq), "给它戴顶帽子\n背景是晴天"; got != want {
		t.Errorf("Gemini chat 提示词 = %q, want %q", got, want)
	}
}
