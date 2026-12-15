package service

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func channelAffinityMessageBodyContext(t *testing.T, path string, body []byte) *gin.Context {
	t.Helper()
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", path, bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c
}

func channelAffinityMessageBody(t *testing.T, payload map[string]interface{}) []byte {
	t.Helper()
	body, err := common.Marshal(payload)
	require.NoError(t, err)
	return body
}

func channelAffinityMessageTextMessage(role, content string) map[string]interface{} {
	return map[string]interface{}{"role": role, "content": content}
}

func extractMessageContentAffinityForTest(t *testing.T, body []byte) string {
	t.Helper()
	c := channelAffinityMessageBodyContext(t, "/v1/chat/completions", body)
	return extractChannelAffinityValue(c, operation_setting.ChannelAffinityKeySource{Type: "message_content"})
}

func TestChannelAffinityMessageContentStableAcrossTurns(t *testing.T) {
	sharedSystem := strings.Repeat("s", 400*1024)
	turn1 := []map[string]interface{}{
		channelAffinityMessageTextMessage("system", sharedSystem),
		channelAffinityMessageTextMessage("user", "任务A：修复会话 affinity"),
	}
	turn2 := append(append([]map[string]interface{}{}, turn1...),
		channelAffinityMessageTextMessage("assistant", "第一轮回答"),
		channelAffinityMessageTextMessage("user", "继续"),
	)

	body1 := channelAffinityMessageBody(t, map[string]interface{}{"model": "deepseek-v4-1-flash-1017", "messages": turn1})
	body2 := channelAffinityMessageBody(t, map[string]interface{}{"model": "deepseek-v4-1-flash-1017", "messages": turn2})
	v1 := extractMessageContentAffinityForTest(t, body1)
	v2 := extractMessageContentAffinityForTest(t, body2)
	require.NotEmpty(t, v1)
	require.True(t, strings.HasPrefix(v1, "mc:"))
	require.Equal(t, v1, v2)
}

func TestChannelAffinityMessageContentDifferentiatesFirstUserMessage(t *testing.T) {
	sharedSystem := strings.Repeat("s", 400*1024)
	bodyForUser := func(userText string) []byte {
		return channelAffinityMessageBody(t, map[string]interface{}{
			"model": "deepseek-v4-1-flash-1017",
			"messages": []map[string]interface{}{
				channelAffinityMessageTextMessage("system", sharedSystem),
				channelAffinityMessageTextMessage("user", userText),
			},
		})
	}
	va := extractMessageContentAffinityForTest(t, bodyForUser("任务A"))
	vb := extractMessageContentAffinityForTest(t, bodyForUser("任务B"))
	require.NotEmpty(t, va)
	require.NotEmpty(t, vb)
	require.NotEqual(t, va, vb)
}

func TestChannelAffinityMessageContentMultipartTextIgnoresImage(t *testing.T) {
	multipart := func(withImage bool) []map[string]interface{} {
		parts := []map[string]interface{}{
			{"type": "text", "text": "第一段文本。"},
		}
		if withImage {
			parts = append(parts, map[string]interface{}{
				"type":      "image_url",
				"image_url": map[string]interface{}{"url": "data:image/png;base64," + strings.Repeat("a", 1024)},
			})
		}
		parts = append(parts, map[string]interface{}{"type": "text", "text": "第二段文本。"})
		return []map[string]interface{}{{"role": "user", "content": parts}}
	}
	withoutImage := extractMessageContentAffinityForTest(t, channelAffinityMessageBody(t, map[string]interface{}{"messages": multipart(false)}))
	withImage := extractMessageContentAffinityForTest(t, channelAffinityMessageBody(t, map[string]interface{}{"messages": multipart(true)}))
	require.NotEmpty(t, withoutImage)
	require.Equal(t, withoutImage, withImage)
}

func TestChannelAffinityMessageContentMissingOrNonArrayMessages(t *testing.T) {
	for name, payload := range map[string]map[string]interface{}{
		"没有 messages":  {"model": "m"},
		"messages 非数组": {"messages": map[string]interface{}{"role": "user", "content": "x"}},
		"messages 空数组": {"messages": []map[string]interface{}{}},
	} {
		t.Run(name, func(t *testing.T) {
			body := channelAffinityMessageBody(t, payload)
			require.Empty(t, extractMessageContentAffinityForTest(t, body))
		})
	}
}

// 首轮只有一条 user 消息（没有 system）：第二轮重发历史多了 assistant，
// 会话标识仍必须与首轮一致。
func TestChannelAffinityMessageContentStableWithoutSystemFromFirstTurn(t *testing.T) {
	turn1 := []map[string]interface{}{
		channelAffinityMessageTextMessage("user", "任务A"),
	}
	turn2 := append(append([]map[string]interface{}{}, turn1...),
		channelAffinityMessageTextMessage("assistant", "第一轮回答"),
		channelAffinityMessageTextMessage("user", "继续"),
	)
	payload := func(messages []map[string]interface{}) []byte {
		return channelAffinityMessageBody(t, map[string]interface{}{
			"model":    "deepseek-v4-1-flash-1017",
			"messages": messages,
		})
	}
	v1 := extractMessageContentAffinityForTest(t, payload(turn1))
	v2 := extractMessageContentAffinityForTest(t, payload(turn2))
	require.NotEmpty(t, v1)
	require.Equal(t, v1, v2)
}

// /v1/messages 的 system 在顶层、不在 messages 里：首轮只有一条 user 时，
// 第二轮带 assistant 历史也不能让会话标识漂移。
func TestChannelAffinityMessageContentStableForClaudeTopLevelSystem(t *testing.T) {
	turn1 := []map[string]interface{}{
		channelAffinityMessageTextMessage("user", "任务A"),
	}
	turn2 := append(append([]map[string]interface{}{}, turn1...),
		channelAffinityMessageTextMessage("assistant", "第一轮回答"),
		channelAffinityMessageTextMessage("user", "继续"),
	)
	bodyFor := func(messages []map[string]interface{}) []byte {
		return channelAffinityMessageBody(t, map[string]interface{}{
			"model":    "deepseek-v4-1-flash-1017",
			"system":   []map[string]interface{}{{"type": "text", "text": "共享系统提示"}},
			"messages": messages,
		})
	}
	src := operation_setting.ChannelAffinityKeySource{Type: "message_content"}
	c1 := channelAffinityMessageBodyContext(t, "/v1/messages", bodyFor(turn1))
	c2 := channelAffinityMessageBodyContext(t, "/v1/messages", bodyFor(turn2))
	v1 := extractChannelAffinityValue(c1, src)
	v2 := extractChannelAffinityValue(c2, src)
	require.NotEmpty(t, v1)
	require.Equal(t, v1, v2)
}

// system 仍参与成键：同一首条 user、不同 system 必须是不同会话。
func TestChannelAffinityMessageContentIncludesLeadingSystem(t *testing.T) {
	bodyFor := func(system string) []byte {
		return channelAffinityMessageBody(t, map[string]interface{}{
			"model": "deepseek-v4-1-flash-1017",
			"messages": []map[string]interface{}{
				channelAffinityMessageTextMessage("system", system),
				channelAffinityMessageTextMessage("user", "任务A"),
			},
		})
	}
	va := extractMessageContentAffinityForTest(t, bodyFor("系统提示 A"))
	vb := extractMessageContentAffinityForTest(t, bodyFor("系统提示 B"))
	require.NotEmpty(t, va)
	require.NotEmpty(t, vb)
	require.NotEqual(t, va, vb)
}

func TestChannelAffinityMessageContentEndToEnd(t *testing.T) {
	setting := operation_setting.GetChannelAffinitySetting()
	require.NotNil(t, setting)
	oldSetting := *setting
	oldRules := append([]operation_setting.ChannelAffinityRule(nil), setting.Rules...)
	t.Cleanup(func() {
		setting.Enabled = oldSetting.Enabled
		setting.SwitchOnSuccess = oldSetting.SwitchOnSuccess
		setting.MaxEntries = oldSetting.MaxEntries
		setting.DefaultTTLSeconds = oldSetting.DefaultTTLSeconds
		setting.Rules = oldRules
	})

	prevRDB, prevEnabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = nil, false
	t.Cleanup(func() { common.RDB, common.RedisEnabled = prevRDB, prevEnabled })

	ruleName := fmt.Sprintf("message-content-test-%d", time.Now().UnixNano())
	setting.Enabled = true
	setting.SwitchOnSuccess = false
	setting.DefaultTTLSeconds = 3600
	setting.Rules = []operation_setting.ChannelAffinityRule{{
		Name:              ruleName,
		ModelRegex:        []string{"^deepseek-v4-1-flash.*$"},
		PathRegex:         []string{"/v1/chat/completions", "/v1/messages"},
		KeySources:        []operation_setting.ChannelAffinityKeySource{{Type: "gjson", Path: "prompt_cache_key"}, {Type: "message_content"}},
		ValueRegex:        "",
		TTLSeconds:        3600,
		IncludeUsingGroup: true,
		IncludeModelName:  true,
		IncludeRuleName:   true,
	}}

	sharedSystem := strings.Repeat("s", 400*1024)
	turn1Messages := []map[string]interface{}{
		channelAffinityMessageTextMessage("system", sharedSystem),
		channelAffinityMessageTextMessage("user", "端到端任务A"),
	}
	turn1Body := channelAffinityMessageBody(t, map[string]interface{}{"model": "deepseek-v4-1-flash-1017", "messages": turn1Messages})
	turn1Ctx := channelAffinityMessageBodyContext(t, "/v1/chat/completions", turn1Body)
	channelID, found := GetPreferredChannelByAffinity(turn1Ctx, "deepseek-v4-1-flash-1017", "default")
	require.False(t, found)
	require.Zero(t, channelID)
	RecordChannelAffinity(turn1Ctx, 77)

	turn2Messages := append(append([]map[string]interface{}{}, turn1Messages...),
		channelAffinityMessageTextMessage("assistant", "回答"),
		channelAffinityMessageTextMessage("user", "继续"),
	)
	turn2Body := channelAffinityMessageBody(t, map[string]interface{}{"model": "deepseek-v4-1-flash-1017", "messages": turn2Messages})
	turn2Ctx := channelAffinityMessageBodyContext(t, "/v1/chat/completions", turn2Body)
	channelID, found = GetPreferredChannelByAffinity(turn2Ctx, "deepseek-v4-1-flash-1017", "default")
	require.True(t, found)
	require.Equal(t, 77, channelID)

	explicitBody := channelAffinityMessageBody(t, map[string]interface{}{
		"model":            "deepseek-v4-1-flash-1017",
		"prompt_cache_key": "pk",
		"messages": []map[string]interface{}{
			channelAffinityMessageTextMessage("system", "完全不同的内容"),
			channelAffinityMessageTextMessage("user", "显式键请求"),
		},
	})
	explicitCtx := channelAffinityMessageBodyContext(t, "/v1/chat/completions", explicitBody)
	_, _ = GetPreferredChannelByAffinity(explicitCtx, "deepseek-v4-1-flash-1017", "default")
	meta, ok := getChannelAffinityMeta(explicitCtx)
	require.True(t, ok)
	require.Equal(t, "gjson", meta.KeySourceType)
	require.Equal(t, "prompt_cache_key", meta.KeySourcePath)
	require.Equal(t, "pk", meta.KeyHint)
}
