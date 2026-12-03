package dto

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestResponsesRequestPreservesArkFields(t *testing.T) {
	body := `{"model":"doubao","input":[],"thinking":{"type":"disabled"},"caching":{"type":"enabled"},"expire_at":1796000000}`
	var req OpenAIResponsesRequest
	require.NoError(t, common.UnmarshalJsonStr(body, &req))
	out, err := common.Marshal(req)
	require.NoError(t, err)
	s := string(out)
	require.Contains(t, s, `"thinking":{"type":"disabled"}`)
	require.Contains(t, s, `"caching":{"type":"enabled"}`)
	require.Contains(t, s, `"expire_at":1796000000`)
}

func TestResponsesResponseCreatedAtMarshalsIntegralWithoutExponent(t *testing.T) {
	body := `{"id":"r","object":"response","created_at":1796000000,"expire_at":1796003600.0,"service_tier":"flex","caching":{"type":"enabled"}}`
	var resp OpenAIResponsesResponse
	require.NoError(t, common.UnmarshalJsonStr(body, &resp))
	out, err := common.Marshal(resp)
	require.NoError(t, err)
	s := string(out)
	require.Contains(t, s, `"created_at":1796000000`)
	require.Contains(t, s, `"expire_at":1796003600`)
	require.NotContains(t, s, "e+09")
	require.NotContains(t, strings.ToLower(s), "e+09")
}

func TestUsageToolUsageRoundTrip(t *testing.T) {
	var usage Usage
	require.NoError(t, common.UnmarshalJsonStr(`{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3,"tool_usage":{"web_search":2},"tool_usage_details":{"web_search":{"doubao":1,"search_engine":1}}}`, &usage))
	require.Equal(t, 2, usage.ToolUsage["web_search"])
	require.Equal(t, 1, usage.ToolUsageDetails["web_search"]["doubao"])
	out, err := common.Marshal(usage)
	require.NoError(t, err)
	require.Contains(t, string(out), `"tool_usage":{"web_search":2}`)
	require.Contains(t, string(out), `"doubao":1`)
}

func TestChatCompletionsStreamResponseCopyPreservesServiceTier(t *testing.T) {
	original := &ChatCompletionsStreamResponse{Id: "c1", Model: "m", ServiceTier: "flex"}
	copied := original.Copy()
	require.Equal(t, "flex", copied.ServiceTier)
}
