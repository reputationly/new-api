package openai

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"

	"github.com/stretchr/testify/require"
)

func runClaudeConversion(t *testing.T, frames []string) (string, *dto.Usage) {
	t.Helper()
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	c, recorder := testGinContext()
	var upstream strings.Builder
	for _, frame := range frames {
		upstream.WriteString("data: ")
		upstream.WriteString(frame)
		upstream.WriteString("\n\n")
	}
	upstream.WriteString("data: [DONE]\n\n")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(upstream.String())),
		Header:     http.Header{},
	}
	info := &relaycommon.RelayInfo{
		RelayFormat: types.RelayFormatClaude,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "m",
		},
		ClaudeConvertInfo: &relaycommon.ClaudeConvertInfo{
			LastMessagesType: relaycommon.LastMessageTypeNone,
		},
	}
	usage, apiErr := OaiStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	return recorder.Body.String(), usage
}

func parseClaudeEvents(t *testing.T, body string) []dto.ClaudeResponse {
	t.Helper()
	events := make([]dto.ClaudeResponse, 0)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event dto.ClaudeResponse
		require.NoError(t, common.UnmarshalJsonStr(strings.TrimPrefix(line, "data: "), &event))
		events = append(events, event)
	}
	return events
}

func validateClaudeStream(body string) error {
	started := false
	messageStop := false
	hasStopReason := false
	blocks := make(map[int]bool)
	closed := make(map[int]bool)

	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event dto.ClaudeResponse
		if err := common.UnmarshalJsonStr(strings.TrimPrefix(line, "data: "), &event); err != nil {
			return fmt.Errorf("invalid SSE data line %q: %w", line, err)
		}
		switch event.Type {
		case "message_start":
			if started {
				return errors.New("DeepSeek Messages stream: duplicate message_start")
			}
			started = true
		case "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop":
			if !started {
				return errors.New("DeepSeek Messages stream: event precedes message_start")
			}
		default:
			continue
		}

		switch event.Type {
		case "content_block_start":
			index := event.GetIndex()
			if blocks[index] || hasStopReason {
				return errors.New("DeepSeek Messages stream: block starts after settlement or repeats an index")
			}
			if event.ContentBlock != nil && event.ContentBlock.Type == "tool_use" && (event.ContentBlock.Id == "" || event.ContentBlock.Name == "") {
				return errors.New("DeepSeek Messages stream: empty tool identity")
			}
			if index != len(blocks) {
				return fmt.Errorf("content_block_start index %d is not the next block index %d", index, len(blocks))
			}
			blocks[index] = true
		case "content_block_delta", "content_block_stop":
			index := event.GetIndex()
			if !blocks[index] || closed[index] {
				return errors.New("DeepSeek Messages stream: delta/stop without an open block")
			}
			if event.Type == "content_block_stop" {
				closed[index] = true
			}
		case "message_delta":
			if event.Delta != nil && event.Delta.StopReason != nil && *event.Delta.StopReason != "" {
				hasStopReason = true
			}
		case "message_stop":
			messageStop = true
			if !hasStopReason {
				return errors.New("DeepSeek Messages stream: message_stop without settled blocks and stop reason")
			}
			for index := range blocks {
				if !closed[index] {
					return errors.New("DeepSeek Messages stream: message_stop without settled blocks and stop reason")
				}
			}
		}
	}
	if !messageStop {
		return errors.New("DeepSeek Messages stream ended before message_stop")
	}
	return nil
}

func countEvent(events []dto.ClaudeResponse, eventType string) int {
	count := 0
	for _, event := range events {
		if event.Type == eventType {
			count++
		}
	}
	return count
}

func toolBlockStarts(events []dto.ClaudeResponse) []dto.ClaudeResponse {
	blocks := make([]dto.ClaudeResponse, 0)
	for _, event := range events {
		if event.Type == "content_block_start" && event.ContentBlock != nil && event.ContentBlock.Type == "tool_use" {
			blocks = append(blocks, event)
		}
	}
	return blocks
}

func partialJSONByIndex(events []dto.ClaudeResponse) map[int]string {
	result := make(map[int]string)
	for _, event := range events {
		if event.Type == "content_block_delta" && event.Delta != nil && event.Delta.Type == "input_json_delta" && event.Delta.PartialJson != nil {
			result[event.GetIndex()] += *event.Delta.PartialJson
		}
	}
	return result
}

func messageStopReason(events []dto.ClaudeResponse) string {
	for _, event := range events {
		if event.Type == "message_delta" && event.Delta != nil && event.Delta.StopReason != nil {
			return *event.Delta.StopReason
		}
	}
	return ""
}

func messageOutputTokens(events []dto.ClaudeResponse) int {
	for _, event := range events {
		if event.Type == "message_delta" && event.Usage != nil {
			return event.Usage.OutputTokens
		}
	}
	return 0
}

func TestClaudeStreamProtocol(t *testing.T) {
	frameA1 := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`
	frameA2 := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	frameUsage := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`
	frameB1 := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"Bash","arguments":"{\"cmd\":\"ls\"}"}}]},"finish_reason":"tool_calls"}]}`
	frameC1 := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}`
	frameC2 := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"Bash","arguments":"{}"}}]}}]}`
	frameC3 := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`
	frameD := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`
	frameE1 := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"Bash","arguments":"{\"cmd\":\"ls\"}"}},{"index":1,"id":"t2","type":"function","function":{"name":"Read","arguments":"{\"path\":\"a\"}"}}]}}]}`
	frameF1 := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"Bash","arguments":"{\"cmd\":"}}]}}]}`
	frameF2 := `{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"Bash","arguments":"\"ls\"}"}}]}}]}`

	tests := []struct {
		name   string
		frames []string
		extra  func(t *testing.T, body string, events []dto.ClaudeResponse)
	}{
		{
			name:   "A content then finish-only chunk",
			frames: []string{frameA1, frameA2},
		},
		{
			name:   "B tool call finish chunk then usage-only chunk",
			frames: []string{frameB1, frameUsage},
			extra: func(t *testing.T, body string, events []dto.ClaudeResponse) {
				require.Equal(t, "tool_use", messageStopReason(events))
				require.Equal(t, 5, messageOutputTokens(events))
			},
		},
		{
			name:   "C four-chunk control",
			frames: []string{frameC1, frameC2, frameC3, frameUsage},
		},
		{
			name:   "D single content finish usage chunk",
			frames: []string{frameD},
			extra: func(t *testing.T, body string, events []dto.ClaudeResponse) {
				require.NotEmpty(t, events)
				require.Equal(t, "message_start", events[0].Type)
			},
		},
		{
			name:   "E parallel tool calls in one delta",
			frames: []string{frameE1, frameC3, frameUsage},
			extra: func(t *testing.T, body string, events []dto.ClaudeResponse) {
				blocks := toolBlockStarts(events)
				require.Len(t, blocks, 2)
				require.Equal(t, 0, blocks[0].GetIndex())
				require.Equal(t, 1, blocks[1].GetIndex())
				partials := partialJSONByIndex(events)
				require.Equal(t, `{"cmd":"ls"}`, partials[0])
				require.Equal(t, `{"path":"a"}`, partials[1])
			},
		},
		{
			name:   "F repeated tool identity across chunks",
			frames: []string{frameF1, frameF2, frameC3, frameUsage},
			extra: func(t *testing.T, body string, events []dto.ClaudeResponse) {
				require.Len(t, toolBlockStarts(events), 1)
				require.Equal(t, `{"cmd":"ls"}`, partialJSONByIndex(events)[0])
			},
		},
		{
			name: "G thinking text then tool call",
			frames: []string{
				`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"think-1"}}]}`,
				`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"reasoning_content":"think-2"}}]}`,
				`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"text-1"}}]}`,
				`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"text-2"}}]}`,
				`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"Bash","arguments":"{}"}}]}}]}`,
				frameC3,
				frameUsage,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body, _ := runClaudeConversion(t, test.frames)
			events := parseClaudeEvents(t, body)
			require.NoError(t, validateClaudeStream(body), fmt.Sprintf("body:\n%s", body))
			require.Equal(t, 1, countEvent(events, "message_start"), "body:\n%s", body)
			if test.extra != nil {
				test.extra(t, body, events)
			}
		})
	}
}

func TestClaudeStreamLocalUsageCounting(t *testing.T) {
	frames := []string{
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`,
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	}
	_, usage := runClaudeConversion(t, frames)
	require.NotNil(t, usage)
	require.Greater(t, usage.CompletionTokens, 0)
}

func TestClaudeStreamArgumentsOnlyToolCallIsNotStartedWithoutIdentity(t *testing.T) {
	frames := []string{
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"type":"function","function":{"arguments":"{\"cmd\":"}}]}}]}`,
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"ls\"}"}}]}}]}`,
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
	}
	body, _ := runClaudeConversion(t, frames)
	events := parseClaudeEvents(t, body)
	require.Empty(t, toolBlockStarts(events))
	require.ErrorContains(t, validateClaudeStream(body), "delta/stop without an open block")
}

func TestClaudeStreamToolCallIndexNotFromZeroIsKnownLimitation(t *testing.T) {
	frames := []string{
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":2,"id":"t3","type":"function","function":{"name":"Bash","arguments":"{\"cmd\":\"ls\"}"}}]}}]}`,
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
	}
	body, _ := runClaudeConversion(t, frames)
	events := parseClaudeEvents(t, body)
	stopIndexes := make([]int, 0)
	for _, event := range events {
		if event.Type == "content_block_stop" {
			stopIndexes = append(stopIndexes, event.GetIndex())
		}
	}
	require.NotContains(t, stopIndexes, 0, "body:\n%s", body)
	require.NotContains(t, stopIndexes, 1, "body:\n%s", body)
	blocks := toolBlockStarts(events)
	require.Len(t, blocks, 1)
	require.Equal(t, 2, blocks[0].GetIndex())
	require.ErrorContains(t, validateClaudeStream(body), "is not the next block index")
}
