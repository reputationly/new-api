package openai

import (
	"github.com/QuantumNous/new-api/constant"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func testGinContext() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/v1/test", nil)
	return c, w
}

func TestOpenaiHandlerCapturesServiceTier(t *testing.T) {
	c, _ := testGinContext()
	body := `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"m","service_tier":"default","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2,"tool_usage":{"web_search":1},"tool_usage_details":{"web_search":{"doubao":1}}}}`
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, ServiceTier: "flex"}
	_, apiErr := OpenaiHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Equal(t, "default", info.ServiceTier)
}

func TestOpenaiHandlerKeepsServiceTierWhenEchoEmpty(t *testing.T) {
	c, _ := testGinContext()
	body := `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2,"tool_usage":{"web_search":1},"tool_usage_details":{"web_search":{"doubao":1}}}}`
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}, ServiceTier: "flex"}
	_, apiErr := OpenaiHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Equal(t, "flex", info.ServiceTier)
}

func TestOaiStreamHandlerCapturesServiceTier(t *testing.T) {
	c, _ := testGinContext()
	body := "data: {\"id\":\"c1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"service_tier\":\"flex\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"2\"}}]}\n\n" +
		"data: {\"id\":\"c2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\n" +
		"data: [DONE]\n\n"
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeVolcEngine}}
	info.UpstreamModelName = "m"
	_, apiErr := OaiStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Equal(t, "flex", info.ServiceTier)
	require.Equal(t, "c1", info.UpstreamRequestID)
}

func TestOaiResponsesHandlerCapturesArkBillingFields(t *testing.T) {
	c, _ := testGinContext()
	body := `{"id":"r1","object":"response","created_at":1796000000,"expire_at":1796003600,"service_tier":"flex","caching":{"type":"enabled"},"status":"completed","output":[],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2,"tool_usage":{"web_search":1},"tool_usage_details":{"web_search":{"doubao":1}}}}`
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
	usage, apiErr := OaiResponsesHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Equal(t, "flex", info.ServiceTier)
	require.True(t, info.ArkCachingResponseEnabled)
	require.Equal(t, float64(1796000000), info.ArkCachingResponseCreatedAt)
	require.Equal(t, float64(1796003600), info.ArkCachingResponseExpireAt)
	require.Equal(t, 1, usage.ToolUsage["web_search"])
	require.Equal(t, 1, usage.ToolUsageDetails["web_search"]["doubao"])
}

func TestOaiResponsesStreamHandlerCapturesArkBillingFields(t *testing.T) {
	c, _ := testGinContext()
	body := "data: {\"type\":\"response.created\",\"response\":{\"id\":\"r1\",\"object\":\"response\",\"created_at\":1796000000,\"expire_at\":1796003600,\"service_tier\":\"flex\",\"caching\":{\"type\":\"enabled\"}}}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"object\":\"response\",\"created_at\":1796000000,\"expire_at\":1796003600,\"service_tier\":\"flex\",\"caching\":{\"type\":\"enabled\"},\"usage\":{\"input_tokens\":1,\"output_tokens\":1,\"total_tokens\":2,\"tool_usage\":{\"web_search\":1},\"tool_usage_details\":{\"web_search\":{\"doubao\":1}}}}}\n\n" +
		"data: [DONE]\n\n"
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{}}
	usage, apiErr := OaiResponsesStreamHandler(c, info, resp)
	require.Nil(t, apiErr)
	require.Equal(t, "flex", info.ServiceTier)
	require.True(t, info.ArkCachingResponseEnabled)
	require.Equal(t, float64(1796000000), info.ArkCachingResponseCreatedAt)
	require.Equal(t, float64(1796003600), info.ArkCachingResponseExpireAt)
	require.Equal(t, 1, usage.ToolUsage["web_search"])
	require.Equal(t, 1, usage.ToolUsageDetails["web_search"]["doubao"])
}

func TestCaptureUpstreamRequestIDOnlyForArkChannels(t *testing.T) {
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeVolcEngine}}
	captureUpstreamRequestID(info, "resp_test")
	require.Equal(t, "resp_test", info.UpstreamRequestID)

	info = &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI}}
	captureUpstreamRequestID(info, "resp_test")
	require.Empty(t, info.UpstreamRequestID)
}
