package common

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"

	"github.com/stretchr/testify/require"
)

func TestGPUWorksChannelMapsToOpenAIAPI(t *testing.T) {
	apiType, ok := ChannelType2APIType(constant.ChannelTypeGPUWorks)
	require.True(t, ok)
	require.Equal(t, constant.APITypeOpenAI, apiType)
}

func TestGPUWorksChannelEndpointTypesAreOpenAI(t *testing.T) {
	models := []string{
		"qwen3.8-flash-fp8",
		"ling-3.3-flash",
		"glm-5.4-w4a8",
		"deepseek-v4-1-flash",
	}
	for _, model := range models {
		got := GetEndpointTypesByChannelType(constant.ChannelTypeGPUWorks, model)
		require.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAI}, got, model)
	}
}
