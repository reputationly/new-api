package volcengine

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestArkImageResponseCapturedAndPassthroughFieldsPreserved(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/v1/images/generations", nil)
	body := `{"created":1,"data":[{"url":"https://example.com/1.png","size":"2048x2048"},{"url":"https://example.com/2.png","size":"1024x1024"}],"usage":{"generated_images":2,"input_images":1,"input_tokens":10,"output_tokens":20,"total_tokens":30}}`
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
	info := &relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeImagesGenerations,
		ChannelMeta: &relaycommon.ChannelMeta{},
		Request:     &dto.ImageRequest{Model: "doubao-seedream-5-5-261028"},
	}
	usageAny, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
	require.Nil(t, apiErr)
	require.NotNil(t, usageAny)
	require.True(t, info.ImageResponseDataCaptured)
	require.Len(t, info.ImageResponseData, 2)
	require.Equal(t, "2048x2048", info.ImageResponseData[0].Size)
	require.True(t, info.ImageResponseInputImagesSet)
	require.Equal(t, 1, info.ImageResponseInputImages)
	require.Equal(t, 2, info.ImageResponseGeneratedImages)

	clientBody := w.Body.String()
	require.Contains(t, clientBody, `"size":"2048x2048"`)
	require.Contains(t, clientBody, `"input_images":1`)
}

func TestConvertImageRequestMergesArkExtraFields(t *testing.T) {
	var req dto.ImageRequest
	require.NoError(t, common.Unmarshal([]byte(`{"model":"doubao-seedream-5-5-261028","prompt":"x","sequential_image_generation":"auto","sequential_image_generation_options":{"max_images":3},"layer_decomposition":true}`), &req))
	converted, err := (&Adaptor{}).ConvertImageRequest(nil, &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeImagesGenerations}, req)
	require.NoError(t, err)
	data, err := common.Marshal(converted)
	require.NoError(t, err)
	require.Contains(t, string(data), `"sequential_image_generation":"auto"`)
	require.Contains(t, string(data), `"max_images":3`)
	require.Contains(t, string(data), `"layer_decomposition":true`)
}

func TestArkImageUsageCapturedWhenDataCannotParse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/v1/images/generations", nil)
	body := `{"created":1,"data":{"unexpected":"shape"},"usage":{"generated_images":2,"input_images":1,"input_tokens":10,"output_tokens":20,"total_tokens":30}}`
	resp := &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
	info := &relaycommon.RelayInfo{
		RelayMode:   relayconstant.RelayModeImagesGenerations,
		ChannelMeta: &relaycommon.ChannelMeta{},
		Request:     &dto.ImageRequest{Model: "doubao-seedream-5-5-261028"},
	}
	_, apiErr := (&Adaptor{}).DoResponse(c, resp, info)
	require.Nil(t, apiErr)
	require.False(t, info.ImageResponseDataCaptured)
	require.True(t, info.ImageResponseInputImagesSet)
	require.Equal(t, 1, info.ImageResponseInputImages)
	require.Equal(t, 2, info.ImageResponseGeneratedImages)
}

func TestConvertImageRequestRejectsStreamAndDropsStreamFalse(t *testing.T) {
	info := &relaycommon.RelayInfo{RelayMode: relayconstant.RelayModeImagesGenerations}
	var streamTrue dto.ImageRequest
	require.NoError(t, common.Unmarshal([]byte(`{"model":"doubao-seedream-5-5-261028","prompt":"x","stream":true}`), &streamTrue))
	_, err := (&Adaptor{}).ConvertImageRequest(nil, info, streamTrue)
	require.Error(t, err)
	require.Contains(t, err.Error(), "图片流式输出暂不支持")

	var streamFalse dto.ImageRequest
	require.NoError(t, common.Unmarshal([]byte(`{"model":"doubao-seedream-5-5-261028","prompt":"x","stream":false,"sequential_image_generation":"auto"}`), &streamFalse))
	converted, err := (&Adaptor{}).ConvertImageRequest(nil, info, streamFalse)
	require.NoError(t, err)
	data, err := common.Marshal(converted)
	require.NoError(t, err)
	require.NotContains(t, string(data), `"stream"`)
	require.Contains(t, string(data), `"sequential_image_generation":"auto"`)
}
