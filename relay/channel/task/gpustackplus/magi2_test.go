package gpustackplus

import (
	"io"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/arkv3"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

func withMagi2VideoConfig(t *testing.T) {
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

func magi2Info() *relaycommon.RelayInfo {
	info := &relaycommon.RelayInfo{
		UserId:        1,
		TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_magi2"},
		ChannelMeta:   &relaycommon.ChannelMeta{UpstreamModelName: "magi-2-w8a8"},
	}
	info.OriginModelName = "magi-2-lite"
	return info
}

func buildMagi2Body(t *testing.T, req relaycommon.TaskSubmitReq) map[string]any {
	t.Helper()
	withMagi2VideoConfig(t)
	c := newTestGinContext()
	c.Set("task_request", req)
	reader, err := (&TaskAdaptor{}).BuildRequestBody(c, magi2Info())
	require.NoError(t, err)
	raw, err := io.ReadAll(reader)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, common.Unmarshal(raw, &body))
	return body
}

func TestBuildMagi2T2VBody(t *testing.T) {
	body := buildMagi2Body(t, relaycommon.TaskSubmitReq{
		Model:    "magi-2-lite",
		Prompt:   "a cat on a windowsill",
		Duration: 5,
		Size:     "720P",
		Metadata: map[string]any{
			"task_type":  "t2v",
			"resolution": "720p",
			"ratio":      "16:9",
			"duration":   5,
			"seed":       42,
		},
	})
	require.Equal(t, "magi-2-w8a8", body["model"])
	require.Equal(t, "a cat on a windowsill", body["prompt"])
	require.Equal(t, "1", body["user_id"])
	require.Equal(t, "t2v", body["task_type"])
	require.Equal(t, "5", body["seconds"])
	require.Equal(t, "1280x720", body["size"])
	require.Equal(t, float64(25), body["fps"])
	require.Equal(t, float64(42), body["seed"])
	// 8 步与 12.5→25 fps/RIFE 完全由镜像内处理，适配器不暴露也不覆盖。
	for _, key := range []string{"target_video_length", "num_inference_steps", "duration", "ratio", "resolution", "extra_params"} {
		require.NotContains(t, body, key, "adapter must not forward %s to MAGI-2", key)
	}
}

// 官方协议请求 → 统一任务契约 → GPUStack 上游 body 的链路级拼装。
func TestMagi2OfficialConversionToUpstreamBody(t *testing.T) {
	withMagi2VideoConfig(t)
	converted, _, apiErr := arkv3.ConvertCreateRequest([]byte(`{
		"model":"magi-2-lite",
		"content":[{"type":"text","text":"a cat on a windowsill"}],
		"duration":5,
		"resolution":"720p",
		"ratio":"16:9",
		"seed":42,
		"generate_audio":true,
		"enhance_prompt":false
	}`))
	require.Nil(t, apiErr)
	raw, err := common.Marshal(converted)
	require.NoError(t, err)
	var req relaycommon.TaskSubmitReq
	require.NoError(t, common.Unmarshal(raw, &req))
	c := newTestGinContext()
	c.Set("task_request", req)
	reader, err := (&TaskAdaptor{}).BuildRequestBody(c, magi2Info())
	require.NoError(t, err)
	outRaw, err := io.ReadAll(reader)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, common.Unmarshal(outRaw, &body))
	require.Equal(t, "magi-2-w8a8", body["model"])
	require.Equal(t, "a cat on a windowsill", body["prompt"])
	require.Equal(t, "t2v", body["task_type"])
	require.Equal(t, "5", body["seconds"])
	require.Equal(t, "1280x720", body["size"])
	require.Equal(t, float64(25), body["fps"])
	require.Equal(t, float64(42), body["seed"])
	for _, key := range []string{"target_video_length", "num_inference_steps", "ratio", "resolution", "duration", "imported"} {
		require.NotContains(t, body, key)
	}
}

func TestBuildMagi2DropsWanFramesAndUsesOfficialDuration(t *testing.T) {
	body := buildMagi2Body(t, relaycommon.TaskSubmitReq{
		Model:    "magi-2-lite",
		Prompt:   "x",
		Seconds:  "10",
		Size:     "720x1280",
		Metadata: map[string]any{"task_type": "t2v", "resolution": "720p", "ratio": "9:16"},
	})
	require.Equal(t, "10", body["seconds"])
	require.Equal(t, "720x1280", body["size"])
	require.NotContains(t, body, "target_video_length")
}

func TestBuildMagi2RejectsUnsupportedTaskTypes(t *testing.T) {
	withMagi2VideoConfig(t)
	base := relaycommon.TaskSubmitReq{
		Model:    "magi-2-lite",
		Prompt:   "x",
		Duration: 5,
		Metadata: map[string]any{"task_type": "l2va", "resolution": "720p", "ratio": "16:9"},
	}
	c := newTestGinContext()
	info := magi2Info()
	for _, taskType := range []string{"l2va", "flf2v"} {
		_, err := buildMagi2RequestBody(c, info, &base, taskType, "magi-2-w8a8")
		require.Error(t, err)
		require.Contains(t, err.Error(), "supports only t2v, i2v and r2va")
	}
}

func TestMagi2SizeResolution(t *testing.T) {
	cases := []struct {
		name     string
		req      relaycommon.TaskSubmitReq
		taskType string
		want     string
		err      bool
	}{
		{"default", relaycommon.TaskSubmitReq{}, "", "1280x720", false},
		{"720p 9:16", relaycommon.TaskSubmitReq{Metadata: map[string]any{"resolution": "720p", "ratio": "9:16"}}, "", "720x1280", false},
		{"540p 21:9", relaycommon.TaskSubmitReq{Metadata: map[string]any{"resolution": "540p", "ratio": "21:9"}}, "", "1120x480", false},
		{"exact size", relaycommon.TaskSubmitReq{Size: "960x960"}, "", "960x960", false},
		{"tier token + ratio", relaycommon.TaskSubmitReq{Size: "720P", Metadata: map[string]any{"ratio": "1:1"}}, "", "960x960", false},
		{"i2v source aspect portrait", relaycommon.TaskSubmitReq{Size: "720P", Metadata: map[string]any{"source_aspect_ratio": 720.0 / 1280.0}}, "i2v", "720x1280", false},
		{"i2v source aspect square", relaycommon.TaskSubmitReq{Size: "720P", Metadata: map[string]any{"source_aspect_ratio": 1.02}}, "i2v", "960x960", false},
		{"i2v source aspect ignored for non-i2v", relaycommon.TaskSubmitReq{Size: "720P", Metadata: map[string]any{"source_aspect_ratio": 720.0 / 1280.0}}, "t2v", "1280x720", false},
		{"resolution 1080p", relaycommon.TaskSubmitReq{Metadata: map[string]any{"resolution": "1080p"}}, "", "", true},
		{"ratio adaptive", relaycommon.TaskSubmitReq{Metadata: map[string]any{"ratio": "adaptive"}}, "", "", true},
		{"size 1920x1080", relaycommon.TaskSubmitReq{Size: "1920x1080"}, "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveMagi2Size(&tc.req, tc.taskType)
			if tc.err {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestMagi2Duration(t *testing.T) {
	cases := []struct {
		name string
		req  relaycommon.TaskSubmitReq
		want int
		err  bool
	}{
		{"default", relaycommon.TaskSubmitReq{}, 5, false},
		{"duration wins", relaycommon.TaskSubmitReq{Duration: 10, Seconds: "5"}, 10, false},
		{"seconds fallback", relaycommon.TaskSubmitReq{Seconds: "7"}, 7, false},
		{"too short", relaycommon.TaskSubmitReq{Duration: 3}, 0, true},
		{"too long", relaycommon.TaskSubmitReq{Duration: 31}, 0, true},
		{"bad seconds", relaycommon.TaskSubmitReq{Seconds: "five"}, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := magi2Duration(&tc.req)
			if tc.err {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestMagi2TaskTypeInference(t *testing.T) {
	withMagi2VideoConfig(t)
	cases := []struct {
		name string
		req  relaycommon.TaskSubmitReq
		want string
		err  bool
	}{
		{"text only", relaycommon.TaskSubmitReq{}, "t2v", false},
		{"one image", relaycommon.TaskSubmitReq{Images: []string{"img"}}, "i2v", false},
		{"reference media", relaycommon.TaskSubmitReq{Metadata: map[string]any{"reference_audios": []any{"a"}}}, "r2va", false},
		{"two images", relaycommon.TaskSubmitReq{Images: []string{"a", "b"}}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := taskTypeOfRequest(&tc.req, "magi-2-w8a8", "magi-2-lite")
			if tc.err {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestValidateMagi2MetadataRejectsUnsupportedOfficialFeatures(t *testing.T) {
	bad := []map[string]any{
		{"enhance_prompt": true},
		{"generate_audio": false},
		{"watermark": true},
		{"return_last_frame": true},
		{"draft": true},
		{"camera_fixed": true},
		{"frames": 100},
		{"tools": []any{map[string]any{"type": "web_search"}}},
		{"priority": 1},
		{"execution_expires_after": 3600},
		{"service_tier": "flex"},
		{"output_format": "mov"},
		{"omni_reference_task_type": "auto"},
	}
	for _, md := range bad {
		require.Error(t, validateMagi2Metadata(md), "metadata %+v must be rejected", md)
	}
	// 与自建能力一致或没有语义的可选项不应被误拒。
	ok := map[string]any{
		"enhance_prompt":    false,
		"generate_audio":    true,
		"watermark":         false,
		"return_last_frame": false,
		"draft":             false,
		"camera_fixed":      false,
		"priority":          0,
		"service_tier":      "default",
		"output_format":     "mp4",
		"safety_identifier": "abc",
		"resolution":        "720p",
		"ratio":             "16:9",
		"task_type":         "t2v",
		"duration":          5,
	}
	require.NoError(t, validateMagi2Metadata(ok))
}

func TestBuildMagi2CapsRejectedBeforeMaterialization(t *testing.T) {
	withMagi2VideoConfig(t)
	info := magi2Info()
	c := newTestGinContext()
	refs := make([]string, common.Magi2MaxReferenceImages+1)
	for i := range refs {
		refs[i] = "https://example.test/i.jpg"
	}
	req := relaycommon.TaskSubmitReq{
		Model:    "magi-2-lite",
		Prompt:   "x",
		Duration: 5,
		Metadata: map[string]any{
			"task_type":      "r2va",
			"resolution":     "720p",
			"ratio":          "16:9",
			"src_ref_images": refs,
		},
	}
	_, err := buildMagi2RequestBody(c, info, &req, "r2va", "magi-2-w8a8")
	require.Error(t, err)
	require.Contains(t, err.Error(), "at most 10 reference images")
}

func TestBuildMagi2T2VRejectsMedia(t *testing.T) {
	withMagi2VideoConfig(t)
	req := relaycommon.TaskSubmitReq{
		Model:    "magi-2-lite",
		Prompt:   "x",
		Duration: 5,
		Images:   []string{"https://example.test/first.jpg"},
		Metadata: map[string]any{"task_type": "t2v", "resolution": "720p", "ratio": "16:9"},
	}
	c := newTestGinContext()
	_, err := buildMagi2RequestBody(c, magi2Info(), &req, "t2v", "magi-2-w8a8")
	require.Error(t, err)
}
