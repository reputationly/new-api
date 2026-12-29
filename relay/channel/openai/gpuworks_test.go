package openai

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func gpuWorksTestContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	c.Request.Header.Set("Content-Type", "application/json")
	return c
}

func TestGPUWorksAdaptorURLAndBearerHeader(t *testing.T) {
	info := &relaycommon.RelayInfo{
		RelayMode:      relayconstant.RelayModeChatCompletions,
		RequestURLPath: "/v1/chat/completions",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeGPUWorks,
			ChannelBaseUrl: "http://gpuworks.example.test",
			ApiKey:         "test-key",
		},
	}
	a := &Adaptor{}
	a.Init(info)

	gotURL, err := a.GetRequestURL(info)
	require.NoError(t, err)
	require.Equal(t, "http://gpuworks.example.test/v1/chat/completions", gotURL)

	header := http.Header{}
	require.NoError(t, a.SetupRequestHeader(gpuWorksTestContext(), &header, info))
	require.Equal(t, "Bearer test-key", header.Get("Authorization"))
}

func TestGPUWorksStreamOptionsPreserved(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:          constant.ChannelTypeGPUWorks,
			SupportStreamOptions: true,
		},
	}
	a := &Adaptor{}
	a.Init(info)
	req := &dto.GeneralOpenAIRequest{
		StreamOptions: &dto.StreamOptions{IncludeUsage: true},
	}

	converted, err := a.ConvertOpenAIRequest(nil, info, req)
	require.NoError(t, err)
	out, ok := converted.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.NotNil(t, out.StreamOptions)
	require.True(t, out.StreamOptions.IncludeUsage)
}

func TestNonStreamOptionsChannelStillClearsStreamOptions(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeXinference,
		},
	}
	a := &Adaptor{}
	a.Init(info)
	req := &dto.GeneralOpenAIRequest{
		StreamOptions: &dto.StreamOptions{IncludeUsage: true},
	}

	converted, err := a.ConvertOpenAIRequest(nil, info, req)
	require.NoError(t, err)
	out, ok := converted.(*dto.GeneralOpenAIRequest)
	require.True(t, ok)
	require.Nil(t, out.StreamOptions)
}

func TestGPUWorksAdaptorModelListAndChannelName(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeGPUWorks,
		},
	}
	a := &Adaptor{}
	a.Init(info)

	require.Equal(t, []string{
		"qwen3.8-flash-fp8",
		"ling-3.3-flash",
		"glm-5.4-w4a8",
		"deepseek-v4-1-flash",
	}, a.GetModelList())
	require.Equal(t, "gpuworks", a.GetChannelName())
}

func TestGPUWorksSetupRequestHeaderForwardsRequestId(t *testing.T) {
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeChatCompletions,
		RequestId: "gpuworks-request-id-123",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeGPUWorks,
			ApiKey:      "test-key",
		},
	}
	a := &Adaptor{}
	a.Init(info)

	header := http.Header{}
	require.NoError(t, a.SetupRequestHeader(gpuWorksTestContext(), &header, info))
	require.Equal(t, "gpuworks-request-id-123", header.Get(common.RequestIdKey))
}

func TestGPUWorksSetupRequestHeaderOmitsEmptyRequestId(t *testing.T) {
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeChatCompletions,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeGPUWorks,
			ApiKey:      "test-key",
		},
	}
	a := &Adaptor{}
	a.Init(info)

	header := http.Header{}
	require.NoError(t, a.SetupRequestHeader(gpuWorksTestContext(), &header, info))
	require.Empty(t, header.Values(common.RequestIdKey))
}

func TestNonGPUWorksSetupRequestHeaderOmitsRequestId(t *testing.T) {
	info := &relaycommon.RelayInfo{
		RelayMode: relayconstant.RelayModeChatCompletions,
		RequestId: "non-gpuworks-request-id-123",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: constant.ChannelTypeOpenAI,
			ApiKey:      "test-key",
		},
	}
	a := &Adaptor{}
	a.Init(info)

	header := http.Header{}
	require.NoError(t, a.SetupRequestHeader(gpuWorksTestContext(), &header, info))
	require.Empty(t, header.Values(common.RequestIdKey))
}
