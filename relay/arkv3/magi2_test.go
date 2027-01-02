package arkv3

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func withMagi2EngineConfig(t *testing.T) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	if common.OptionMap == nil {
		common.OptionMap = map[string]string{}
	}
	old, had := common.OptionMap["VideoModelConfig"]
	common.OptionMap["VideoModelConfig"] = `{"models":{"magi-2-lite":{"engine":"magi-2"}}}`
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		if had {
			common.OptionMap["VideoModelConfig"] = old
		} else {
			delete(common.OptionMap, "VideoModelConfig")
		}
		common.OptionMapRWMutex.Unlock()
	})
}

func magi2RefsContent(text string, images, videos, audios int) string {
	parts := make([]string, 0, 1+images+videos+audios)
	if text != "" {
		parts = append(parts, fmt.Sprintf(`{"type":"text","text":%q}`, text))
	}
	for i := 0; i < images; i++ {
		parts = append(parts, fmt.Sprintf(
			`{"type":"image_url","image_url":{"url":"https://example.test/i%d.jpg"},"role":"reference_image"}`, i))
	}
	for i := 0; i < videos; i++ {
		parts = append(parts, fmt.Sprintf(
			`{"type":"video_url","video_url":{"url":"https://example.test/v%d.mp4"},"role":"reference_video"}`, i))
	}
	for i := 0; i < audios; i++ {
		parts = append(parts, fmt.Sprintf(
			`{"type":"audio_url","audio_url":{"url":"https://example.test/a%d.mp3"},"role":"reference_audio"}`, i))
	}
	return `"content":[` + strings.Join(parts, ",") + `]`
}

func TestConvertMagi2Defaults(t *testing.T) {
	withMagi2EngineConfig(t)
	body, snap := convert(t, `{"model":"magi-2-lite","content":[{"type":"text","text":"a cat"}]}`)
	require.Equal(t, 5, body["duration"])
	require.Equal(t, "720P", body["size"])
	md := metadataOf(t, body)
	require.Equal(t, taskTypeT2V, md["task_type"])
	require.Equal(t, "720p", md["resolution"])
	require.Equal(t, "16:9", md["ratio"])
	require.Equal(t, 5, md["duration"])
	require.Equal(t, 5, snap.Duration)
	require.Equal(t, "720p", snap.Resolution)
	require.Equal(t, "16:9", snap.Ratio)
}

func TestConvertMagi2ExplicitSupportedRequest(t *testing.T) {
	withMagi2EngineConfig(t)
	body, snap := convert(t, `{
		"model":"magi-2-lite",
		"content":[{"type":"text","text":"a cat"}],
		"duration":10,
		"resolution":"720p",
		"ratio":"9:16",
		"seed":42,
		"generate_audio":true,
		"enhance_prompt":false,
		"watermark":false,
		"output_format":"mp4",
		"service_tier":"default"
	}`)
	md := metadataOf(t, body)
	require.Equal(t, 10, body["duration"])
	require.Equal(t, "720p", md["resolution"])
	require.Equal(t, "9:16", md["ratio"])
	require.Equal(t, 42, md["seed"])
	require.Equal(t, true, md["generate_audio"])
	require.Equal(t, false, md["enhance_prompt"])
	require.Equal(t, 10, snap.Duration)
	require.Equal(t, "9:16", snap.Ratio)
}

func TestConvertMagi2AllowsMediaOnlyRequests(t *testing.T) {
	withMagi2EngineConfig(t)
	t.Run("i2v first frame without prompt", func(t *testing.T) {
		body, snap := convert(t, `{"model":"magi-2-lite","content":[{"type":"image_url","image_url":{"url":"https://example.test/first.jpg"},"role":"first_frame"}]}`)
		md := metadataOf(t, body)
		require.Equal(t, taskTypeI2V, md["task_type"])
		require.Equal(t, []any{"https://example.test/first.jpg"}, body["images"])
		require.Equal(t, "", body["prompt"])
		require.Equal(t, 5, snap.Duration)
	})
	t.Run("pure audio reference without prompt", func(t *testing.T) {
		body, _ := convert(t, `{"model":"magi-2-lite","content":[{"type":"audio_url","audio_url":{"url":"https://example.test/a.mp3"},"role":"reference_audio"}]}`)
		md := metadataOf(t, body)
		require.Equal(t, taskTypeR2VA, md["task_type"])
		require.NotContains(t, body, "images")
		require.Equal(t, []any{"https://example.test/a.mp3"}, md["reference_audios"])
	})
}

func TestConvertMagi2ReferenceCaps(t *testing.T) {
	withMagi2EngineConfig(t)
	// 10 图 + 5 视频 + 5 音频 + 1 段文字 = 官方上限 21 项。
	body, _ := convert(t, `{"model":"magi-2-lite",`+magi2RefsContent("cap", 10, 5, 5)+`}`)
	md := metadataOf(t, body)
	require.Len(t, md["src_ref_images"], 10)
	require.Len(t, md["reference_videos"], 5)
	require.Len(t, md["reference_audios"], 5)

	for name, content := range map[string]string{
		"11 images": magi2RefsContent("cap", 11, 0, 0),
		"6 videos":  magi2RefsContent("cap", 0, 6, 0),
		"6 audios":  magi2RefsContent("cap", 0, 0, 6),
	} {
		t.Run(name, func(t *testing.T) {
			apiErr := convertErr(t, `{"model":"magi-2-lite",`+content+`}`)
			require.NotNil(t, apiErr)
		})
	}
}

func TestConvertMagi2RejectsUnsupportedOfficialFeatures(t *testing.T) {
	withMagi2EngineConfig(t)
	base := `{"model":"magi-2-lite","content":[{"type":"text","text":"a cat"}]%s}`
	cases := []string{
		`,"duration":3`,
		`,"duration":31`,
		`,"frames":100`,
		`,"resolution":"1080p"`,
		`,"ratio":"adaptive"`,
		`,"enhance_prompt":true`,
		`,"generate_audio":false`,
		`,"watermark":true`,
		`,"return_last_frame":true`,
		`,"draft":true`,
		`,"camera_fixed":true`,
		`,"output_format":"mov"`,
		`,"service_tier":"flex"`,
		`,"priority":1`,
		`,"execution_expires_after":3600`,
		`,"tools":[{"type":"web_search"}]`,
		`,"omni_reference_task_type":"auto"`,
	}
	for _, suffix := range cases {
		t.Run(suffix, func(t *testing.T) {
			apiErr := convertErr(t, fmt.Sprintf(base, suffix))
			require.NotNil(t, apiErr, "unsupported field must be rejected: %s", suffix)
		})
	}
	t.Run("last frame mode", func(t *testing.T) {
		apiErr := convertErr(t, `{"model":"magi-2-lite","content":[{"type":"text","text":"x"},{"type":"image_url","image_url":{"url":"https://example.test/last.jpg"},"role":"last_frame"}]}`)
		require.NotNil(t, apiErr)
	})
	t.Run("mixed frames and references", func(t *testing.T) {
		apiErr := convertErr(t, `{"model":"magi-2-lite","content":[
			{"type":"text","text":"x"},
			{"type":"image_url","image_url":{"url":"https://example.test/first.jpg"},"role":"first_frame"},
			{"type":"image_url","image_url":{"url":"https://example.test/ref.jpg"},"role":"reference_image"}
		]}`)
		require.NotNil(t, apiErr)
	})
}

func TestConvertMagi2EngineGateDoesNotAffectOtherModels(t *testing.T) {
	withMagi2EngineConfig(t)
	body, _ := convert(t, `{"model":"other-video-model","content":[{"type":"text","text":"a cat"}],"ratio":"adaptive"}`)
	require.NotContains(t, body, "duration", "non-MAGI models keep the original no-default behavior")
	require.Equal(t, "adaptive", metadataOf(t, body)["ratio"])
}
