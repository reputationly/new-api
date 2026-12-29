package constant

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGPUWorksChannelConstants(t *testing.T) {
	require.Equal(t, 61, ChannelTypeGPUWorks)
	require.Equal(t, 62, ChannelTypeDummy)
	require.Len(t, ChannelBaseURLs, ChannelTypeDummy)
	require.Empty(t, ChannelBaseURLs[ChannelTypeGPUWorks])
	require.Equal(t, "GPUWorks", ChannelTypeNames[ChannelTypeGPUWorks])
	require.Equal(t, "GPUWorks", GetChannelTypeName(ChannelTypeGPUWorks))
}
