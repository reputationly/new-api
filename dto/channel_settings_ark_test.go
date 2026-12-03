package dto

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestChannelOtherSettingsArkWebSearchRoundTrip(t *testing.T) {
	settings := ChannelOtherSettings{AllowServiceTier: true, ArkWebSearchEnabled: true}
	data, err := common.Marshal(settings)
	require.NoError(t, err)
	require.Contains(t, string(data), `"ark_web_search_enabled":true`)

	var decoded ChannelOtherSettings
	require.NoError(t, common.Unmarshal(data, &decoded))
	require.True(t, decoded.ArkWebSearchEnabled)
	require.True(t, decoded.AllowServiceTier)

	data, err = common.Marshal(ChannelOtherSettings{})
	require.NoError(t, err)
	require.NotContains(t, string(data), "ark_web_search_enabled")
}
