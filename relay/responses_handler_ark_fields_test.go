package relay

import (
	"encoding/json"
	"testing"

	appconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

func TestStripNonArkResponsesOnlyFields(t *testing.T) {
	newRequest := func() *dto.OpenAIResponsesRequest {
		return &dto.OpenAIResponsesRequest{
			Thinking: json.RawMessage(`{"type":"enabled"}`),
			Caching:  json.RawMessage(`{"type":"enabled"}`),
			ExpireAt: json.RawMessage(`1799999999`),
		}
	}

	nonArk := newRequest()
	stripNonArkResponsesOnlyFields(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: appconstant.ChannelTypeOpenAI}}, nonArk)
	require.Empty(t, nonArk.Thinking)
	require.Empty(t, nonArk.Caching)
	require.Empty(t, nonArk.ExpireAt)

	ark := newRequest()
	stripNonArkResponsesOnlyFields(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ChannelType: appconstant.ChannelTypeVolcEngine}}, ark)
	require.JSONEq(t, `{"type":"enabled"}`, string(ark.Thinking))
	require.JSONEq(t, `{"type":"enabled"}`, string(ark.Caching))
	require.JSONEq(t, `1799999999`, string(ark.ExpireAt))
}
