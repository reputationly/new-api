package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestValidateChannelRequiresGPUWorksBaseURL(t *testing.T) {
	setupModelListControllerTestDB(t)

	validBaseURL := "https://gpuworks.example.com:8443"
	channel := &model.Channel{
		Type:    constant.ChannelTypeGPUWorks,
		Key:     "sk-gpuworks-test",
		BaseURL: &validBaseURL,
		Models:  "qwen3.8-flash-fp8",
		Group:   "default",
	}
	require.NoError(t, validateChannel(channel, true))

	emptyBaseURL := "   "
	channel.BaseURL = &emptyBaseURL
	err := validateChannel(channel, true)
	require.ErrorContains(t, err, "GPUWorks 渠道必须填写 API 地址")
}

func TestValidateChannelGPUWorksPartialUpdate(t *testing.T) {
	db := setupModelListControllerTestDB(t)
	storedBaseURL := "https://gpuworks.example.com:8443"
	stored := &model.Channel{
		Id:      9401,
		Type:    constant.ChannelTypeGPUWorks,
		Key:     "sk-gpuworks-test",
		BaseURL: &storedBaseURL,
		Models:  "qwen3.8-flash-fp8",
		Group:   "default",
	}
	require.NoError(t, db.Create(stored).Error)

	// 模拟直接调更新接口：带 type 但不带 base_url，应沿用库中已有地址。
	withType := &model.Channel{
		Id:     9401,
		Type:   constant.ChannelTypeGPUWorks,
		Key:    "sk-gpuworks-test",
		Models: "qwen3.8-flash-fp8",
		Group:  "default",
	}
	require.NoError(t, validateChannel(withType, false))

	// 启停、改优先级这类请求通常只带 id/status 等字段，不应被地址校验误拦。
	require.NoError(t, validateChannel(&model.Channel{Id: 9401}, false))

	emptyBaseURL := "   "
	cleared := &model.Channel{
		Id:      9401,
		Type:    constant.ChannelTypeGPUWorks,
		BaseURL: &emptyBaseURL,
	}
	require.ErrorContains(t, validateChannel(cleared, false),
		"GPUWorks 渠道必须填写 API 地址")

	openAIBaseURL := "https://api.openai.com"
	otherType := &model.Channel{
		Id:      9402,
		Type:    1,
		Key:     "sk-openai-test",
		BaseURL: &openAIBaseURL,
		Models:  "gpt-4o",
		Group:   "default",
	}
	require.NoError(t, db.Create(otherType).Error)
	changedType := &model.Channel{Id: 9402, Type: constant.ChannelTypeGPUWorks}
	require.ErrorContains(t, validateChannel(changedType, false),
		"GPUWorks 渠道必须填写 API 地址")
}
