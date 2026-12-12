package relay

import (
	"encoding/base64"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/pkg/imagebilling"
	"github.com/QuantumNous/new-api/relay/arkv3"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func json2raw(s string) []byte { return []byte(s) }

var errFake = errFakeT{}

type errFakeT struct{}

func (errFakeT) Error() string { return "fake persist error" }

func imageOffloadInfo(channelType int) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:    7,
		RelayMode: relayconstant.RelayModeImagesGenerations,
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType: channelType,
		},
	}
}

func imageOffloadCtx() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/images/generations", nil)
	return c
}

func smallDataURL() string {
	data := make([]byte, 512)
	copy(data, testPNG)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
}

func TestImageOffloadReplacesDataURL(t *testing.T) {
	fake := installFakeUploader(t)
	c := imageOffloadCtx()
	info := imageOffloadInfo(constant.ChannelTypeVolcEngine)
	dv := smallDataURL()

	t.Run("单值形状保持", func(t *testing.T) {
		req := &dto.ImageRequest{Image: json2raw(`"` + dv + `"`)}
		offloadImageDataURLs(c, info, req)
		var got string
		require.NoError(t, common.Unmarshal(req.Image, &got))
		require.Contains(t, got, "https://obs.example.com/", "data: 应替换为签名 URL")
		require.NotContains(t, got, "base64")
	})

	t.Run("数组形状保持且 http 原样", func(t *testing.T) {
		body, _ := common.Marshal([]string{"https://x/keep.jpg", dv})
		req := &dto.ImageRequest{Image: body}
		offloadImageDataURLs(c, info, req)
		var arr []string
		require.NoError(t, common.Unmarshal(req.Image, &arr))
		require.Len(t, arr, 2, "数组形状不变")
		require.Equal(t, "https://x/keep.jpg", arr[0], "http 值原样")
		require.Contains(t, arr[1], "https://obs.example.com/")
	})

	t.Run("images 字段同样处理", func(t *testing.T) {
		body, _ := common.Marshal([]string{dv})
		req := &dto.ImageRequest{Images: body}
		offloadImageDataURLs(c, info, req)
		var arr []string
		require.NoError(t, common.Unmarshal(req.Images, &arr))
		require.Contains(t, arr[0], "https://obs.example.com/")
	})

	t.Run("参考图计数不变", func(t *testing.T) {
		body, _ := common.Marshal([]string{dv, dv, "https://x/keep.jpg"})
		req := &dto.ImageRequest{Image: body}
		before := imagebilling.ReferenceCount(req.Image)
		offloadImageDataURLs(c, info, req)
		require.Equal(t, before, imagebilling.ReferenceCount(req.Image))
		require.Equal(t, 3, before)
	})
	require.Greater(t, fake.count(), 0, "fake uploader 应被调用")
}

func TestImageOffloadGates(t *testing.T) {
	dv := smallDataURL()
	mkReq := func() *dto.ImageRequest { return &dto.ImageRequest{Image: json2raw(`"` + dv + `"`)} }

	assertUntouched := func(t *testing.T, info *relaycommon.RelayInfo) {
		req := mkReq()
		offloadImageDataURLs(imageOffloadCtx(), info, req)
		var got string
		require.NoError(t, common.Unmarshal(req.Image, &got))
		require.Equal(t, dv, got, "门控关闭时原样不动")
	}

	t.Run("非 VolcEngine 渠道不转换", func(t *testing.T) {
		installFakeUploader(t)
		assertUntouched(t, imageOffloadInfo(constant.ChannelTypeDoubaoVideo))
	})

	t.Run("OBS 未开启不转换", func(t *testing.T) {
		installFakeUploader(t)
		s := system_setting.GetMediaStorageSettings()
		orig := s.Enabled
		s.Enabled = false
		defer func() { s.Enabled = orig }()
		assertUntouched(t, imageOffloadInfo(constant.ChannelTypeVolcEngine))
	})

	t.Run("入站卸载开关关闭不转换", func(t *testing.T) {
		installFakeUploader(t)
		s := system_setting.GetMediaStorageSettings()
		orig := s.IngestClientUpload
		s.IngestClientUpload = false
		defer func() { s.IngestClientUpload = orig }()
		assertUntouched(t, imageOffloadInfo(constant.ChannelTypeVolcEngine))
	})

	t.Run("非生图 RelayMode 不转换", func(t *testing.T) {
		installFakeUploader(t)
		info := imageOffloadInfo(constant.ChannelTypeVolcEngine)
		info.RelayMode = relayconstant.RelayModeChatCompletions
		assertUntouched(t, info)
	})
}

func TestImageOffloadFailureKeepsBase64(t *testing.T) {
	fake := installFakeUploader(t)
	fake.persistErr = errFake
	dv := smallDataURL()
	req := &dto.ImageRequest{Image: json2raw(`"` + dv + `"`)}
	offloadImageDataURLs(imageOffloadCtx(), imageOffloadInfo(constant.ChannelTypeVolcEngine), req)
	var got string
	require.NoError(t, common.Unmarshal(req.Image, &got))
	require.Equal(t, dv, got, "转存失败保留原 Base64")
}

// /api/v3/images/generations（arkv3 兼容层）最终走 ImageHelper：其转换产物
// 就是 dto.ImageRequest 的 image 字段，offload 对它同样生效。
func TestImageOffloadCoversArkv3ConvertedRequest(t *testing.T) {
	installFakeUploader(t)
	dv := smallDataURL()
	arkBody := []byte(`{"model":"doubao-seedream-5-5-261028","prompt":"x","image":["` + dv + `"]}`)
	converted, apiErr := arkv3.ConvertImageRequest(arkBody)
	require.Nil(t, apiErr)
	raw, err := common.Marshal(converted)
	require.NoError(t, err)
	var req dto.ImageRequest
	require.NoError(t, common.Unmarshal(raw, &req))
	require.NotEmpty(t, req.Image, "arkv3 转换应带 image 字段")

	offloadImageDataURLs(imageOffloadCtx(), imageOffloadInfo(constant.ChannelTypeVolcEngine), &req)
	data, err := common.Marshal(req.Image)
	require.NoError(t, err)
	require.NotContains(t, string(data), "base64", "arkv3 路径的 data: 也应被替换")
	require.Contains(t, string(data), "https://obs.example.com/")
}
