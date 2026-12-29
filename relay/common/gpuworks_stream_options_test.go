package common

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"

	"github.com/stretchr/testify/require"
)

func TestGPUWorksSupportsStreamOptions(t *testing.T) {
	require.True(t, streamSupportedChannels[constant.ChannelTypeGPUWorks])
}
