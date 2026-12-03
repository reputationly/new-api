package controller

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func arkGateContext(channelType int, enabled bool) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyChannelType, channelType)
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, dto.ChannelOtherSettings{ArkWebSearchEnabled: enabled})
	return c
}

func TestArkWebSearchGateChatAndResponses(t *testing.T) {
	chat := &dto.GeneralOpenAIRequest{WebSearchOptions: &dto.WebSearchOptions{}}
	responses := &dto.OpenAIResponsesRequest{Tools: []byte(`[{"type":"web_search","sources":["search_engine"]}]`)}
	for name, req := range map[string]any{"chat": chat, "responses": responses} {
		t.Run(name+" blocked", func(t *testing.T) {
			err := rejectArkWebSearchIfNeeded(arkGateContext(constant.ChannelTypeVolcEngine, false), req)
			require.NotNil(t, err)
			require.Contains(t, err.Error(), "该渠道未开通方舟联网搜索")
		})
		t.Run(name+" enabled", func(t *testing.T) {
			require.Nil(t, rejectArkWebSearchIfNeeded(arkGateContext(constant.ChannelTypeVolcEngine, true), req))
		})
		t.Run(name+" non ark", func(t *testing.T) {
			require.Nil(t, rejectArkWebSearchIfNeeded(arkGateContext(constant.ChannelTypeOpenAI, false), req))
		})
	}
}

func TestArkWebSearchGateTaskMetadataAndTopLevelArkProtocol(t *testing.T) {
	metadata := map[string]any{"tools": []any{map[string]any{"type": "web_search"}}}
	require.NotNil(t, rejectTaskArkWebSearchIfNeeded(constant.ChannelTypeVolcEngine, dto.ChannelOtherSettings{}, metadata))
	require.Nil(t, rejectTaskArkWebSearchIfNeeded(constant.ChannelTypeVolcEngine, dto.ChannelOtherSettings{ArkWebSearchEnabled: true}, metadata))
	require.Nil(t, rejectTaskArkWebSearchIfNeeded(constant.ChannelTypeOpenAI, dto.ChannelOtherSettings{}, metadata))
	require.True(t, taskMetadataHasWebSearch(metadata))
}
