package service

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestAdminRequestParamsTextEffective(t *testing.T) {
	temperature := 0.7
	topP := 0.9
	maxTokens := uint(4096)
	seed := 123.0
	stream := true
	req := &dto.GeneralOpenAIRequest{
		Temperature:     &temperature,
		TopP:            &topP,
		MaxTokens:       &maxTokens,
		Seed:            &seed,
		Stream:          &stream,
		ReasoningEffort: "high",
		Reasoning:       json.RawMessage(`{"effort":"high"}`),
		EnableThinking:  json.RawMessage(`false`),
		Messages:        []dto.Message{{Role: "user", Content: "不能进日志的消息"}},
		Tools: []dto.ToolCallRequest{
			{Type: "function", Function: dto.FunctionRequest{Name: "get_weather"}},
		},
		Metadata:  json.RawMessage(`{"tenant":"不能进日志的元数据"}`),
		ExtraBody: json.RawMessage(`{"google":{"thinking_config":{"thinking_level":"low"}}}`),
	}
	params := AdminRequestParams(nil, &relaycommon.RelayInfo{Request: req})
	require.EqualValues(t, 0.7, params["temperature"])
	require.EqualValues(t, 0.9, params["top_p"])
	require.EqualValues(t, 4096, params["max_tokens"])
	require.EqualValues(t, 123, params["seed"])
	require.Equal(t, true, params["stream"])
	require.Equal(t, "high", params["reasoning_effort"])
	require.Equal(t, map[string]interface{}{"effort": "high"}, params["reasoning"])
	require.Equal(t, false, params["enable_thinking"])
	require.NotContains(t, params, "top_k", "没传的参数不应出现")
	require.NotContains(t, params, "model")
	require.NotContains(t, params, "messages")
	require.NotContains(t, params, "tools")
	require.NotContains(t, params, "metadata")
	require.NotContains(t, params, "prompt")
	extraBody := params["extra_body"].(map[string]interface{})
	google := extraBody["google"].(map[string]interface{})
	require.Contains(t, google, "thinking_config")

	zero := 0.0
	params = AdminRequestParams(nil, &relaycommon.RelayInfo{
		Request: &dto.GeneralOpenAIRequest{Temperature: &zero},
	})
	require.EqualValues(t, 0, params["temperature"], "显式传 0 仍需保留")
	require.NotContains(t, params, "top_p")
}

func TestAdminRequestParamsImageEffective(t *testing.T) {
	n := uint(2)
	watermark := false
	req := &dto.ImageRequest{
		Model:             "gpt-image-1",
		Prompt:            "不能进日志的提示词",
		Size:              "2048x2048",
		Quality:           "high",
		N:                 &n,
		ResponseFormat:    "b64_json",
		Background:        json.RawMessage(`"transparent"`),
		Moderation:        json.RawMessage(`"auto"`),
		OutputFormat:      json.RawMessage(`"webp"`),
		OutputCompression: json.RawMessage(`80`),
		PartialImages:     json.RawMessage(`1`),
		InputFidelity:     json.RawMessage(`"high"`),
		Watermark:         &watermark,
		Image:             json.RawMessage(`"data:image/png;base64,AAAA"`),
		User:              json.RawMessage(`"private-user"`),
		Extra: map[string]json.RawMessage{
			"seed":            json.RawMessage(`42`),
			"layers":          json.RawMessage(`2`),
			"aspect_ratio":    json.RawMessage(`"16:9"`),
			"prompt_extend":   json.RawMessage(`true`),
			"stream":          json.RawMessage(`false`),
			"guidance_scale":  json.RawMessage(`7.5`),
			"parameters":      json.RawMessage(`{"size":"1024*1024","n":3,"negative_prompt":"secret"}`),
			"negative_prompt": json.RawMessage(`"不能进日志的负向词"`),
			"prompt":          json.RawMessage(`"不能进日志的提示词"`),
		},
	}
	params := AdminRequestParams(nil, &relaycommon.RelayInfo{Request: req})
	require.Equal(t, "2048x2048", params["size"])
	require.Equal(t, "high", params["quality"])
	require.EqualValues(t, 2, params["n"])
	require.Equal(t, "transparent", params["background"])
	require.Equal(t, "webp", params["output_format"])
	require.EqualValues(t, 80, params["output_compression"])
	require.Equal(t, false, params["watermark"])
	require.EqualValues(t, 42, params["seed"])
	require.EqualValues(t, 2, params["layers"])
	require.Equal(t, false, params["stream"])
	require.EqualValues(t, 7.5, params["guidance_scale"])
	parameters := params["parameters"].(map[string]interface{})
	require.Equal(t, "1024*1024", parameters["size"])
	require.EqualValues(t, 3, parameters["n"])
	require.NotContains(t, parameters, "negative_prompt")
	require.NotContains(t, params, "model")
	require.NotContains(t, params, "prompt")
	require.NotContains(t, params, "image")
	require.NotContains(t, params, "user")
	require.NotContains(t, params, "negative_prompt")
}

func TestAdminRequestParamsImageMultipart(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
	ctx.Request.PostForm = url.Values{
		"seed":            {"42"},
		"layers":          {"2"},
		"aspect_ratio":    {"16:9"},
		"prompt":          {"不能进日志的提示词"},
		"negative_prompt": {"不能进日志的负向词"},
		"model":           {"minimax-h3-image"},
	}
	params := AdminRequestParams(ctx, &relaycommon.RelayInfo{
		Request: &dto.ImageRequest{Model: "minimax-h3-image", Prompt: "不能进日志的提示词"},
	})
	require.EqualValues(t, 42, params["seed"])
	require.EqualValues(t, 2, params["layers"])
	require.Equal(t, "16:9", params["aspect_ratio"])
	require.NotContains(t, params, "prompt")
	require.NotContains(t, params, "negative_prompt")
	require.NotContains(t, params, "model")
}

func TestAdminRequestParamsAudioAndGeminiAndClaude(t *testing.T) {
	t.Run("AudioRequest", func(t *testing.T) {
		speed := 1.2
		params := AdminRequestParams(nil, &relaycommon.RelayInfo{
			Request: &dto.AudioRequest{
				Model:          "tts-1",
				Input:          "不能进日志的输入",
				Voice:          "alloy",
				ResponseFormat: "mp3",
				Speed:          &speed,
				Instructions:   "不能进日志的指令",
				Language:       json.RawMessage(`"zh"`),
				Seed:           json.RawMessage(`42`),
				RefAudio:       json.RawMessage(`"data:audio/wav;base64,AAAA"`),
				RefText:        json.RawMessage(`"不能进日志的参考文本"`),
				ExtraParams:    json.RawMessage(`{"guidance_scale":3}`),
			},
		})
		require.Equal(t, "alloy", params["voice"])
		require.Equal(t, "mp3", params["response_format"])
		require.EqualValues(t, 1.2, params["speed"])
		require.Equal(t, "zh", params["language"])
		require.EqualValues(t, 42, params["seed"])
		extraParams := params["extra_params"].(map[string]interface{})
		require.EqualValues(t, 3, extraParams["guidance_scale"])
		require.NotContains(t, params, "model")
		require.NotContains(t, params, "input")
		require.NotContains(t, params, "instructions")
		require.NotContains(t, params, "ref_audio")
		require.NotContains(t, params, "ref_text")
	})

	t.Run("Gemini generationConfig", func(t *testing.T) {
		temperature := 0.7
		topP := 0.9
		params := AdminRequestParams(nil, &relaycommon.RelayInfo{
			Request: &dto.GeminiChatRequest{
				Contents: []dto.GeminiChatContent{{Role: "user", Parts: []dto.GeminiPart{{Text: "不能进日志的内容"}}}},
				GenerationConfig: dto.GeminiChatGenerationConfig{
					Temperature:        &temperature,
					TopP:               &topP,
					ThinkingConfig:     &dto.GeminiThinkingConfig{ThinkingLevel: "low"},
					ImageConfig:        json.RawMessage(`{"aspectRatio":"16:9","imageSize":"2K"}`),
					ResponseModalities: []string{"TEXT", "IMAGE"},
				},
			},
		})
		require.NotContains(t, params, "contents")
		generationConfig := params["generationConfig"].(map[string]interface{})
		require.EqualValues(t, 0.7, generationConfig["temperature"])
		require.EqualValues(t, 0.9, generationConfig["topP"])
		thinking := generationConfig["thinkingConfig"].(map[string]interface{})
		require.Equal(t, "low", thinking["thinkingLevel"])
		require.Equal(t, []interface{}{"TEXT", "IMAGE"}, generationConfig["responseModalities"])
	})

	t.Run("ClaudeRequest", func(t *testing.T) {
		temperature := 0.5
		maxTokens := uint(2048)
		params := AdminRequestParams(nil, &relaycommon.RelayInfo{
			Request: &dto.ClaudeRequest{
				Temperature: &temperature,
				MaxTokens:   &maxTokens,
				Messages:    []dto.ClaudeMessage{{Role: "user", Content: "不能进日志的消息"}},
				System:      "不能进日志的系统提示",
				Thinking:    &dto.Thinking{Type: "enabled", BudgetTokens: &[]int{4096}[0]},
			},
		})
		require.EqualValues(t, 0.5, params["temperature"])
		require.EqualValues(t, 2048, params["max_tokens"])
		require.NotContains(t, params, "messages")
		require.NotContains(t, params, "system")
		thinking := params["thinking"].(map[string]interface{})
		require.Equal(t, "enabled", thinking["type"])
	})
}

func TestAdminRequestParamsTaskRequests(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("视频/图片等统一任务请求", func(t *testing.T) {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set("task_request", relaycommon.TaskSubmitReq{
			Model:    "m",
			Prompt:   "不能进日志的提示词",
			Mode:     "i2v",
			Size:     "720p",
			Duration: 5,
			Layers:   2,
			Images:   []string{"data:image/png;base64,AAAA"},
			Metadata: map[string]interface{}{
				"resolution": "720p",
				"seed":       float64(42),
				"prompt":     "不能进日志的提示词",
				"images":     []interface{}{"data:image/png;base64,AAAA"},
				"nested":     map[string]interface{}{"keep": float64(1), "prompt": "secret"},
			},
		})
		params := TaskAdminRequestParams(ctx)
		require.Equal(t, "i2v", params["mode"])
		require.Equal(t, "720p", params["size"])
		require.EqualValues(t, 5, params["duration"])
		require.EqualValues(t, 2, params["layers"])
		require.NotContains(t, params, "model")
		require.NotContains(t, params, "prompt")
		require.NotContains(t, params, "images")
		metadata := params["metadata"].(map[string]interface{})
		require.Equal(t, "720p", metadata["resolution"])
		require.EqualValues(t, 42, metadata["seed"])
		require.NotContains(t, metadata, "prompt")
		require.NotContains(t, metadata, "images")
		require.NotContains(t, metadata, "nested", "未知嵌套对象不在 metadata 白名单内")
	})

	t.Run("Suno 音乐任务", func(t *testing.T) {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set("task_request", &dto.SunoSubmitReq{
			GptDescriptionPrompt: "不能进日志的描述",
			Prompt:               "不能进日志的歌词",
			Mv:                   "chirp-v3",
			Title:                "测试歌曲",
			Tags:                 "pop",
			ContinueAt:           12.5,
			MakeInstrumental:     true,
		})
		params := TaskAdminRequestParams(ctx)
		require.Equal(t, "chirp-v3", params["mv"])
		require.Equal(t, "测试歌曲", params["title"])
		require.Equal(t, "pop", params["tags"])
		require.Equal(t, true, params["make_instrumental"])
		require.EqualValues(t, 12.5, params["continue_at"])
		require.NotContains(t, params, "prompt")
		require.NotContains(t, params, "gpt_description_prompt")
	})

	t.Run("没有任务请求返回空", func(t *testing.T) {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		require.Nil(t, TaskAdminRequestParams(ctx))
	})
}

func TestTaskBillingOtherCarriesAdminRequestParams(t *testing.T) {
	task := &model.Task{}
	task.PrivateData.RequestParams = map[string]interface{}{
		"size":  "1024x1024",
		"voice": "alloy",
	}
	other := taskBillingOther(task)
	adminInfo, ok := other["admin_info"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, task.PrivateData.RequestParams, adminInfo["request_params"])
}

func TestAdminRequestParamsLeakGuards(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("Rerank 与补全内容不记录", func(t *testing.T) {
		topN := 5
		params := AdminRequestParams(nil, &relaycommon.RelayInfo{
			Request: &dto.RerankRequest{
				Query:           "SENTINEL_QUERY",
				Documents:       []any{"SENTINEL_DOCUMENT"},
				TopN:            &topN,
				ReturnDocuments: ptrBool(true),
			},
		})
		require.EqualValues(t, 5, params["top_n"])
		require.Equal(t, true, params["return_documents"])
		require.NotContains(t, params, "query")
		require.NotContains(t, params, "documents")

		params = AdminRequestParams(nil, &relaycommon.RelayInfo{
			Request: &dto.GeneralOpenAIRequest{
				Prefix: "SENTINEL_PREFIX",
				Suffix: "SENTINEL_SUFFIX",
			},
		})
		require.Nil(t, params)
	})

	t.Run("任务 metadata 的媒体链接与敏感字段", func(t *testing.T) {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Set("task_request", relaycommon.TaskSubmitReq{
			Prompt: "SENTINEL_PROMPT",
			Metadata: map[string]interface{}{
				"resolution":                          "720p",
				"seed":                                float64(42),
				"video_url":                           "https://obs.example/video.mp4?sign=SENTINEL",
				"audio_url":                           "https://obs.example/audio.mp3?sign=SENTINEL",
				"first_frame":                         "https://obs.example/frame.png?sign=SENTINEL",
				"image_tail":                          "https://obs.example/tail.png?sign=SENTINEL",
				"text":                                "SENTINEL_TEXT",
				"access_key":                          "SENTINEL_AK",
				"token":                               "SENTINEL_TOKEN",
				"api-key":                             "SENTINEL_API_KEY",
				"x-token":                             "SENTINEL_X_TOKEN",
				"headers":                             map[string]interface{}{"Authorization": "Bearer SENTINEL"},
				"callback_url":                        "https://callback.example/hook?secret=SENTINEL",
				"notifyHook":                          "opaque-notify-secret",
				"url_like":                            "https://obs.example/signed",
				"source_text":                         "SENTINEL_SOURCE",
				"sample_query":                        "SENTINEL_MUSIC_QUERY",
				"caption":                             "SENTINEL_CAPTION",
				"dialogue":                            "SENTINEL_DIALOGUE",
				"shots":                               []interface{}{map[string]interface{}{"desc": "SENTINEL_SHOT"}},
				"video":                               "SENTINEL_SHORT_BASE64",
				"voice":                               "/srv/voice/SENTINEL.wav",
				"safe_numeric":                        float64(7),
				"safe_bool":                           true,
				"quality":                             "high",
				"aspect_ratio":                        "16:9",
				"ratio":                               "16:9",
				"durationSeconds":                     float64(4),
				"fps":                                 float64(24),
				"style":                               map[string]interface{}{"detail": "SENTINEL_STYLE"},
				"action":                              []interface{}{"SENTINEL_ACTION"},
				"sequential_image_generation_options": map[string]interface{}{"max_images": float64(3)},
				"nested": map[string]interface{}{
					"keep": "ok",
					"link": "https://obs.example/nested?sign=SENTINEL",
					"data": "data:image/png;base64,SENTINEL",
				},
			},
		})
		params := TaskAdminRequestParams(ctx)
		metadata := params["metadata"].(map[string]interface{})
		require.Equal(t, "720p", metadata["resolution"])
		require.EqualValues(t, 42, metadata["seed"])
		for _, key := range []string{
			"video_url", "audio_url", "first_frame", "image_tail", "text",
			"access_key", "token", "api-key", "x-token", "headers", "callback_url",
			"notifyHook", "url_like", "source_text", "sample_query", "caption",
			"dialogue", "shots", "video", "voice", "nested", "style", "action",
		} {
			require.NotContains(t, metadata, key)
		}
		require.EqualValues(t, 7, metadata["safe_numeric"], "数字默认保留")
		require.Equal(t, true, metadata["safe_bool"], "布尔默认保留")
		require.Equal(t, "high", metadata["quality"])
		require.Equal(t, "16:9", metadata["aspect_ratio"])
		require.Equal(t, "16:9", metadata["ratio"])
		require.EqualValues(t, 4, metadata["durationSeconds"])
		require.EqualValues(t, 24, metadata["fps"])
		require.Equal(t, map[string]interface{}{"max_images": int64(3)}, metadata["sequential_image_generation_options"])
		require.NotContains(t, params, "prompt")
	})

	t.Run("multipart 表单", func(t *testing.T) {
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
		ctx.Request.PostForm = url.Values{
			"seed":         {"42"},
			"layers":       {"2"},
			"image[]":      {"SENTINEL_IMAGE"},
			"image_urls":   {"https://obs.example/upload?sign=SENTINEL"},
			"text":         {"SENTINEL_TEXT"},
			"callback_url": {"https://callback.example/hook"},
			"url_like":     {"https://obs.example/signed"},
			"nested_url":   {"https://obs.example/signed"},
			"aspect_ratio": {"16:9"},
		}
		params := AdminRequestParams(ctx, &relaycommon.RelayInfo{
			Request: &dto.ImageRequest{Model: "minimax-h3-image"},
		})
		require.EqualValues(t, 42, params["seed"])
		require.EqualValues(t, 2, params["layers"])
		require.Equal(t, "16:9", params["aspect_ratio"])
		for _, key := range []string{
			"image[]", "image_urls", "text", "callback_url", "url_like", "nested_url",
		} {
			require.NotContains(t, params, key)
		}
	})

	t.Run("text 仅 Responses 输出配置允许", func(t *testing.T) {
		configParams := AdminRequestParams(nil, &relaycommon.RelayInfo{
			Request: &dto.OpenAIResponsesRequest{
				Text: json.RawMessage(`{"format":{"type":"json_object"}}`),
			},
		})
		require.Contains(t, configParams, "text")
		require.Equal(t, map[string]interface{}{
			"format": map[string]interface{}{"type": "json_object"},
		}, configParams["text"])

		stringParams := AdminRequestParams(nil, &relaycommon.RelayInfo{
			Request: &dto.OpenAIResponsesRequest{Text: json.RawMessage(`"SENTINEL_TEXT"`)},
		})
		require.Nil(t, stringParams)
	})

	t.Run("Midjourney 回调地址与零值", func(t *testing.T) {
		params := AdminRequestParamsFromValue(&dto.MidjourneyRequest{
			Prompt:     "SENTINEL_PROMPT",
			Action:     "IMAGINE",
			NotifyHook: "https://callback.example/hook?secret=SENTINEL",
		})
		require.Equal(t, "IMAGINE", params["action"])
		require.NotContains(t, params, "notifyHook")
		require.NotContains(t, params, "prompt")
		require.NotContains(t, params, "index")

		params = AdminRequestParamsFromValue(&dto.MidjourneyRequest{
			Action:     "IMAGINE",
			NotifyHook: "opaque-notify-secret",
		})
		require.NotContains(t, params, "notifyHook")

		params = AdminRequestParamsFromValue(&dto.MidjourneyRequest{
			Action: "IMAGINE",
			Index:  2,
		})
		require.EqualValues(t, 2, params["index"])
	})
}

func TestAdminRequestParamsMetadataPartialPreserved(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	largeNested := make(map[string]interface{}, 80)
	for i := 0; i < 80; i++ {
		largeNested[fmt.Sprintf("k%02d", i)] = strings.Repeat("x", 64)
	}
	ctx.Set("task_request", relaycommon.TaskSubmitReq{
		Metadata: map[string]interface{}{
			"resolution": "720p",
			"seed":       float64(42),
			"long_text":  strings.Repeat("y", 4000),
			"big":        largeNested,
			"text":       "SENTINEL_TEXT",
		},
	})
	params := TaskAdminRequestParams(ctx)
	metadata, ok := params["metadata"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "720p", metadata["resolution"])
	require.EqualValues(t, 42, metadata["seed"])
	require.NotContains(t, metadata, "text")
	require.NotContains(t, metadata, "long_text")
	require.NotContains(t, metadata, "big")
}

func TestAdminRequestParamsLargeIntegerPrecision(t *testing.T) {
	gin.SetMode(gin.TestMode)

	params := AdminRequestParams(nil, &relaycommon.RelayInfo{
		Request: &dto.ImageRequest{Extra: map[string]json.RawMessage{
			"seed": json.RawMessage(`9007199254740993`),
		}},
	})
	require.Equal(t, "9007199254740993", params["seed"])

	audioParams := AdminRequestParams(nil, &relaycommon.RelayInfo{
		Request: &dto.AudioRequest{Seed: json.RawMessage(`9007199254740993`)},
	})
	require.Equal(t, "9007199254740993", audioParams["seed"])

	var taskReq relaycommon.TaskSubmitReq
	require.NoError(t, common.Unmarshal([]byte(`{"prompt":"x","metadata":{"seed":9007199254740993,"resolution":"720p"}}`), &taskReq))
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("task_request", taskReq)
	taskParams := TaskAdminRequestParams(ctx)
	metadata := taskParams["metadata"].(map[string]interface{})
	require.Equal(t, "9007199254740992", metadata["seed"], "任务 metadata 沿用请求解析的 float64 精度，日志与实际上游值一致")
	require.Equal(t, "720p", metadata["resolution"])
}

func TestAdminRequestParamsTotalSizeLimit(t *testing.T) {
	extra := make(map[string]json.RawMessage, 2000)
	for i := 0; i < 2000; i++ {
		extra[fmt.Sprintf("field_%04d", i)] = json.RawMessage(`123456`)
	}
	params := AdminRequestParams(nil, &relaycommon.RelayInfo{
		Request: &dto.ImageRequest{Extra: extra},
	})
	require.Equal(t, true, params["_truncated"])
	require.Less(t, len(params), 2000)
	require.Contains(t, params, "field_0000", "按稳定的键序保留靠前字段")
	data, err := common.Marshal(params)
	require.NoError(t, err)
	require.LessOrEqual(t, len(data), adminParamTotalLimit)
}

func TestAdminRequestParamsZeroDefaultsOmitted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Set("task_request", &dto.SunoSubmitReq{Mv: "chirp-v3"})
	params := TaskAdminRequestParams(ctx)
	require.Equal(t, "chirp-v3", params["mv"])
	require.NotContains(t, params, "make_instrumental")
}

// 自由字段散落在顶层自定义字段、extra_fields / extra_body 与阿里的 parameters 里，
// 走真实 JSON 解析逐个位置确认：正文与素材不落日志，已知参数保留。
func TestImageAdminRequestParamsJSONFreeForm(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const fields = `"source_text":"SENTINEL","caption":"SENTINEL","dialogue":[{"line":"SENTINEL"}],` +
		`"video":"SENTINEL","voice":"SENTINEL","tags":["SENTINEL"],"firstFrame":"SENTINEL","api-key":"SENTINEL",` +
		`"style":{"detail":"SENTINEL"},"resolution":"1080p","seed":42,"strength":0.7,"prompt_extend":false`
	for _, container := range []string{"", "extra_fields", "extra_body", "parameters"} {
		t.Run("位置:"+container, func(t *testing.T) {
			body := `{"model":"m","prompt":"SENTINEL","size":"1024x1024",` + fields + `}`
			if container != "" {
				body = `{"model":"m","prompt":"SENTINEL","size":"1024x1024","` + container + `":{` + fields + `}}`
			}
			var req dto.ImageRequest
			require.NoError(t, common.Unmarshal([]byte(body), &req))
			params := AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &req})
			data, err := common.Marshal(params)
			require.NoError(t, err)
			require.NotContains(t, string(data), "SENTINEL")
			require.Equal(t, "1024x1024", params["size"])

			got := params
			if container != "" {
				got = params[container].(map[string]interface{})
			}
			require.Equal(t, "1080p", got["resolution"])
			require.EqualValues(t, 42, got["seed"])
			require.EqualValues(t, 0.7, got["strength"])
			require.Equal(t, false, got["prompt_extend"])
		})
	}
}

func TestAdminRequestParamsTextAndAudioFreeForm(t *testing.T) {
	params := AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &dto.GeneralOpenAIRequest{
		ExtraBody:        json.RawMessage(`{"note":"SENTINEL","google":{"thinking_config":{"thinking_level":"low","thinking_budget":128},"image_config":{"aspect_ratio":"16:9"}}}`),
		WebSearchOptions: &dto.WebSearchOptions{SearchContextSize: "low", UserLocation: json.RawMessage(`{"city":"SENTINEL"}`)},
	}})
	require.Equal(t, map[string]interface{}{
		"google": map[string]interface{}{
			"thinking_config": map[string]interface{}{"thinking_level": "low", "thinking_budget": int64(128)},
			"image_config":    map[string]interface{}{"aspect_ratio": "16:9"},
		},
	}, params["extra_body"])
	require.Equal(t, map[string]interface{}{"search_context_size": "low"}, params["web_search_options"])

	params = AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &dto.AudioRequest{
		Voice:       strings.Repeat("QUJD", 100),
		ExtraParams: json.RawMessage(`{"guidance_scale":3,"note":"SENTINEL"}`),
	}})
	require.NotContains(t, params, "voice", "裸 base64 参考音不能当音色名记录")
	require.Equal(t, map[string]interface{}{"guidance_scale": int64(3)}, params["extra_params"])
}

// 扫描所有同步请求 DTO：凡是能装任意 JSON 的字段（RawMessage / any），对象里的未知
// 字符串都不得进入快照。新增这类字段会自动纳入检查。
func TestAdminRequestParamsFreeFormFieldsDropUnknownStrings(t *testing.T) {
	const payload = `{"unknown_note":"SENTINEL","list":["SENTINEL"],"items":[{"line":"SENTINEL"}],"nested":{"deep":{"note":"SENTINEL"}},"enabled":true}`
	var paths func(typ reflect.Type, wrap func(string) string, depth int) []string
	paths = func(typ reflect.Type, wrap func(string) string, depth int) []string {
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		switch {
		case depth > 4:
			return nil
		case typ == rawMessageType || typ.Kind() == reflect.Interface:
			return []string{wrap(payload), wrap(`[` + payload + `]`)}
		case typ.Kind() == reflect.Slice:
			return paths(typ.Elem(), func(v string) string { return wrap(`[` + v + `]`) }, depth+1)
		case typ.Kind() != reflect.Struct:
			return nil
		}
		var out []string
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			name := adminJSONField(field)
			if field.PkgPath != "" || name == "" {
				continue
			}
			out = append(out, paths(field.Type, func(v string) string { return wrap(`{"` + name + `":` + v + `}`) }, depth+1)...)
		}
		return out
	}
	for name, newRequest := range map[string]func() dto.Request{
		"chat":      func() dto.Request { return &dto.GeneralOpenAIRequest{} },
		"responses": func() dto.Request { return &dto.OpenAIResponsesRequest{} },
		"compact":   func() dto.Request { return &dto.OpenAIResponsesCompactionRequest{} },
		"claude":    func() dto.Request { return &dto.ClaudeRequest{} },
		"gemini":    func() dto.Request { return &dto.GeminiChatRequest{} },
		"image":     func() dto.Request { return &dto.ImageRequest{} },
		"audio":     func() dto.Request { return &dto.AudioRequest{} },
		"embedding": func() dto.Request { return &dto.EmbeddingRequest{} },
		"rerank":    func() dto.Request { return &dto.RerankRequest{} },
	} {
		t.Run(name, func(t *testing.T) {
			bodies := paths(reflect.TypeOf(newRequest()), func(v string) string { return v }, 0)
			require.NotEmpty(t, bodies)
			parsed := 0
			for _, body := range bodies {
				req := newRequest()
				if common.Unmarshal([]byte(body), req) != nil {
					continue
				}
				parsed++
				data, err := common.Marshal(AdminRequestParams(nil, &relaycommon.RelayInfo{Request: req}))
				require.NoError(t, err)
				require.NotContains(t, string(data), "SENTINEL", body)
			}
			require.NotZero(t, parsed)
		})
	}
}

func TestAdminRequestParamsKeepsKnownNestedConfig(t *testing.T) {
	var chat dto.GeneralOpenAIRequest
	require.NoError(t, common.Unmarshal([]byte(`{
		"service_tier":"auto","verbosity":"low","modalities":["text","audio"],"stop":["END"],
		"thinking":{"type":"enabled","budget_tokens":128},"reasoning":{"effort":"high"},
		"chat_template_kwargs":{"enable_thinking":false,"reasoning_effort":"high","policy":"SENTINEL","document":"SENTINEL"},
		"response_format":{"type":"json_schema","json_schema":{"name":"SENTINEL","strict":true,"schema":{"type":"object","description":"SENTINEL"}}}
	}`), &chat))
	params := AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &chat})
	require.Equal(t, map[string]interface{}{
		"service_tier":         "auto",
		"verbosity":            "low",
		"modalities":           []interface{}{"text", "audio"},
		"stop":                 []interface{}{"END"},
		"thinking":             map[string]interface{}{"type": "enabled", "budget_tokens": int64(128)},
		"reasoning":            map[string]interface{}{"effort": "high"},
		"chat_template_kwargs": map[string]interface{}{"enable_thinking": false, "reasoning_effort": "high"},
		"response_format": map[string]interface{}{
			"type": "json_schema", "json_schema": map[string]interface{}{"strict": true},
		},
	}, params)

	require.NoError(t, common.Unmarshal([]byte(`{"chat_template_kwargs":"SENTINEL"}`), &chat))
	require.NotContains(t, AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &chat}), "chat_template_kwargs")

	var gemini dto.GeminiChatRequest
	require.NoError(t, common.Unmarshal([]byte(`{"generationConfig":{
		"imageConfig":{"aspectRatio":"16:9","imageSize":"2K","unknown_note":"SENTINEL"},
		"speechConfig":{"voiceConfig":{"prebuiltVoiceConfig":{"voiceName":"Kore"}},"languageCode":"zh-CN"}
	}}`), &gemini))
	params = AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &gemini})
	require.Equal(t, map[string]interface{}{
		"imageConfig": map[string]interface{}{"aspectRatio": "16:9", "imageSize": "2K"},
		"speechConfig": map[string]interface{}{
			"voiceConfig":  map[string]interface{}{"prebuiltVoiceConfig": map[string]interface{}{"voiceName": "Kore"}},
			"languageCode": "zh-CN",
		},
	}, params["generationConfig"])
}

// 日志的计费来源筛选对 other 做文本 LIKE，其中 _ 匹配任意字符；请求参数不得伪造命中。
func TestAdminRequestParamsCannotSpoofBillingFilter(t *testing.T) {
	var req dto.ImageRequest
	require.NoError(t, common.Unmarshal([]byte(`{"prompt":"p","size":"1x1","billing_source":"entitlement",
		"entitlement_fallback":1,"entitlement.fallback":1,"x\"entitlement_fallback":1,
		"extra_body":{"entitlementFallback":true,"billing_source":"entitlement","seed":42}}`), &req))
	require.Equal(t, map[string]interface{}{
		"size":       "1x1",
		"extra_body": map[string]interface{}{"seed": int64(42)},
	}, AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &req}))
}

func TestAdminRequestParamsWorkLimit(t *testing.T) {
	huge := json.RawMessage(`[` + strings.Repeat("1,", adminParamWorkLimit) + `1]`)
	temperature := 0.7
	params := AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &dto.GeneralOpenAIRequest{
		Temperature: &temperature, ExtraBody: huge, EnableThinking: json.RawMessage(`true`),
	}})
	require.Equal(t, map[string]interface{}{
		"temperature": 0.7, "enable_thinking": true, "_truncated": true,
	}, params, "超大字段只丢自己，并标记截断")

	// 已解析进 any 字段的数组、自定义字段、表单、任务 metadata 元素过多时整体跳过，已声明字段保留。
	const tooMany = adminParamMaxItems + 1
	items := make([]interface{}, tooMany)
	extra := make(map[string]json.RawMessage, tooMany)
	form := make(url.Values, tooMany)
	metadata := make(map[string]interface{}, tooMany)
	for i := 0; i < tooMany; i++ {
		key := fmt.Sprintf("field_%06d", i)
		items[i] = float64(1)
		extra[key] = json.RawMessage(`1`)
		form.Set(key, "1")
		metadata[key] = float64(1)
	}
	require.Equal(t, map[string]interface{}{"temperature": 0.7, "_truncated": true},
		AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &dto.GeneralOpenAIRequest{Temperature: &temperature, Stop: items}}))

	sizeOnly := map[string]interface{}{"size": "1024x1024", "_truncated": true}
	require.Equal(t, sizeOnly, AdminRequestParams(nil, &relaycommon.RelayInfo{Request: &dto.ImageRequest{Size: "1024x1024", Extra: extra}}))

	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/images/edits", nil)
	ctx.Request.PostForm = form
	require.Equal(t, sizeOnly, AdminRequestParams(ctx, &relaycommon.RelayInfo{Request: &dto.ImageRequest{Size: "1024x1024"}}))

	ctx.Set("task_request", relaycommon.TaskSubmitReq{Size: "1024x1024", Metadata: metadata})
	require.Equal(t, sizeOnly, TaskAdminRequestParams(ctx))
}

func TestTaskAdminRequestParamsKeepsAudioPlaygroundConfig(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	want := map[string]interface{}{
		"lang": "zh", "language": "zh", "speaker": "alloy", "task_type": "tts",
		"vocal_language": "zh", "key_scale": "C major", "repaint_mode": "balanced",
	}
	metadata := map[string]interface{}{"emo_text": "SENTINEL", "instructions": "SENTINEL", "voice": "SENTINEL"}
	for key, value := range want {
		metadata[key] = value
	}
	ctx.Set("task_request", relaycommon.TaskSubmitReq{Metadata: metadata})
	require.Equal(t, map[string]interface{}{"metadata": want}, TaskAdminRequestParams(ctx))
}

func TestAdminRequestParamsLargeStringDroppedWithinWorkLimit(t *testing.T) {
	huge := strings.Repeat("A", adminParamWorkLimit+1)
	params := AdminRequestParams(nil, &relaycommon.RelayInfo{
		Request: &dto.ImageRequest{Size: huge},
	})
	require.Equal(t, map[string]interface{}{"_truncated": true}, params,
		"超过工作量上限的字符串应直接丢弃，不能进入大小写转换或 rune 截断")
}

func TestAdminRequestParamsStringTruncationCountsRunes(t *testing.T) {
	value := strings.Repeat("界", adminParamStringLimit+1)
	params := AdminRequestParams(nil, &relaycommon.RelayInfo{
		Request: &dto.ImageRequest{Size: value},
	})
	truncated := params["size"].(string)
	require.Equal(t, strings.Repeat("界", adminParamStringLimit)+"…", truncated)
	require.True(t, strings.HasSuffix(truncated, "…"))
	require.Equal(t, adminParamStringLimit+1, utf8.RuneCountInString(truncated))
}

func TestNormalizeAdminFormScalar(t *testing.T) {
	for raw, want := range map[string]interface{}{
		"42": json.Number("42"), "0.7": json.Number("0.7"), "false": false, "True": true, "16:9": "16:9", "": "",
	} {
		require.Equal(t, want, normalizeAdminFormScalar(raw))
	}
	longNumber := strings.Repeat("9", adminParamFormNumberLimit+1)
	require.Equal(t, longNumber, normalizeAdminFormScalar(longNumber),
		"超长数字字符串不按数字解析")
}

func ptrBool(value bool) *bool {
	return &value
}

func setMultipartRequest(t *testing.T, ctx *gin.Context, path string, fields map[string]string) {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range fields {
		require.NoError(t, writer.WriteField(key, value))
	}
	require.NoError(t, writer.Close())
	raw := body.Bytes()
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", writer.FormDataContentType())
	ctx.Request = req
	ctx.Set(common.KeyRequestBody, raw)
}

func TestTaskAdminRequestParamsMultipartWhitelist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	setMultipartRequest(t, ctx, "/v1/videos", map[string]string{
		"prompt":       "正文",
		"model":        "m",
		"resolution":   "1080p",
		"seconds":      "4",
		"seed":         "42",
		"source_text":  "正文内容",
		"sample_query": "音乐描述",
		"caption":      "画面描述",
		"dialogue":     `[{"line":"台词"}]`,
		"video":        "AAAABBBB",
		"voice":        "obs/key/path.wav",
		"api-key":      "SENTINEL_API_KEY",
		"x-token":      "SENTINEL_X_TOKEN",
	})
	info := &relaycommon.RelayInfo{TaskRelayInfo: &relaycommon.TaskRelayInfo{}}
	require.Nil(t, relaycommon.ValidateBasicTaskRequest(ctx, info, constant.TaskActionGenerate))

	params := TaskAdminRequestParams(ctx)
	metadata, ok := params["metadata"].(map[string]interface{})
	require.True(t, ok)
	require.Equal(t, "1080p", metadata["resolution"])
	require.EqualValues(t, 42, metadata["seed"])
	require.EqualValues(t, 4, metadata["seconds"])
	for _, key := range []string{
		"source_text", "sample_query", "caption", "dialogue", "video", "voice", "api-key", "x-token",
	} {
		require.NotContains(t, params, key, "表单外层不应再塞入额外字段")
		require.NotContains(t, metadata, key, "metadata 白名单应拦住该字段")
	}
	require.NotContains(t, params, "prompt")
	require.NotContains(t, params, "model")
}

func TestImageAdminRequestParamsMultipartWhitelist(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	setMultipartRequest(t, ctx, "/v1/images/edits", map[string]string{
		"prompt":       "正文",
		"model":        "m",
		"seed":         "42",
		"layers":       "2",
		"aspect_ratio": "16:9",
		"strength":     "0.7",
		"watermark":    "false",
		"source_text":  "正文内容",
		"text":         "SENTINEL_TEXT",
		"image_urls":   "https://obs.example/upload?sign=SENTINEL",
		"api-key":      "SENTINEL_API_KEY",
	})
	_, err := ctx.MultipartForm()
	require.NoError(t, err)

	params := AdminRequestParams(ctx, &relaycommon.RelayInfo{
		Request: &dto.ImageRequest{Model: "m"},
	})
	require.EqualValues(t, 42, params["seed"])
	require.EqualValues(t, 2, params["layers"])
	require.Equal(t, "16:9", params["aspect_ratio"])
	require.EqualValues(t, 0.7, params["strength"])
	require.Equal(t, false, params["watermark"])
	for _, key := range []string{"source_text", "text", "image_urls", "api-key"} {
		require.NotContains(t, params, key)
	}
}
