package reasonmap

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIFinishReasonToClaudeStopReason(t *testing.T) {
	tests := []struct {
		name         string
		finishReason string
		want         string
	}{
		{name: "stop", finishReason: "stop", want: "end_turn"},
		{name: "stop sequence", finishReason: "stop_sequence", want: "stop_sequence"},
		{name: "length", finishReason: "length", want: "max_tokens"},
		{name: "max tokens", finishReason: "max_tokens", want: "max_tokens"},
		{name: "content filter", finishReason: "content_filter", want: "refusal"},
		{name: "tool calls", finishReason: "tool_calls", want: "tool_use"},
		{name: "insufficient system resource", finishReason: "insufficient_system_resource", want: "max_tokens"},
		{name: "function call", finishReason: "function_call", want: "tool_use"},
		{name: "sensitive", finishReason: "sensitive", want: "refusal"},
		{name: "mixed case insufficient system resource", finishReason: "Insufficient_System_Resource", want: "max_tokens"},
		{name: "empty", finishReason: "", want: ""},
		{name: "unknown", finishReason: "weird_reason", want: "end_turn"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, test.want, OpenAIFinishReasonToClaudeStopReason(test.finishReason))
		})
	}
}
