package magi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newAdaptor(t *testing.T, baseURL string) *TaskAdaptor {
	t.Helper()
	var a TaskAdaptor
	a.Init(&relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{
		ChannelType:    constant.ChannelTypeMagiVideo,
		ChannelBaseUrl: baseURL,
	}})
	return &a
}

func TestBuildRequestURLUsesDoubaoDirectPath(t *testing.T) {
	a := newAdaptor(t, "https://api.example.com/v2/llm/doubao/")

	got, err := a.BuildRequestURL(nil)
	require.NoError(t, err)
	require.Equal(t, "https://api.example.com/v2/llm/doubao/contents/generations/tasks", got)
}

func TestBuildRequestBodyPassesThroughMagiFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := relaycommon.TaskSubmitReq{
		Model:    "magi-2",
		Prompt:   "一只橘猫从窗台跳下",
		Duration: 5,
		Metadata: map[string]any{
			"ratio":          "16:9",
			"resolution":     "1080p",
			"enhance_prompt": true,
			"generate_audio": false,
		},
	}
	c.Set("task_request", req)

	a := newAdaptor(t, "https://api.example.com/v2/llm/doubao")
	info := &relaycommon.RelayInfo{
		OriginModelName: "magi-2",
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:    constant.ChannelTypeMagiVideo,
			ChannelBaseUrl: "https://api.example.com/v2/llm/doubao",
		},
	}
	body, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	raw, err := io.ReadAll(body)
	require.NoError(t, err)

	var payload map[string]any
	require.NoError(t, common.Unmarshal(raw, &payload))
	require.Equal(t, "magi-2", payload["model"])
	require.Equal(t, "16:9", payload["ratio"])
	require.Equal(t, "1080p", payload["resolution"])
	require.Equal(t, float64(5), payload["duration"])
	require.Equal(t, true, payload["enhance_prompt"])
	require.Equal(t, false, payload["generate_audio"])

	content, ok := payload["content"].([]any)
	require.True(t, ok)
	require.Len(t, content, 1)
	item := content[0].(map[string]any)
	require.Equal(t, "text", item["type"])
	require.Equal(t, "一只橘猫从窗台跳下", item["text"])
}

func TestFetchTaskUsesDoubaoDirectPath(t *testing.T) {
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"up1","status":"running"}`))
	}))
	defer srv.Close()
	service.SetHttpClientForTest(srv.Client())
	t.Cleanup(func() { service.SetHttpClientForTest(nil) })

	a := newAdaptor(t, srv.URL+"/v2/llm/doubao")
	resp, err := a.FetchTask(srv.URL+"/v2/llm/doubao", "sk-test", map[string]any{"task_id": "up1"}, "")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, "/v2/llm/doubao/contents/generations/tasks/up1", gotPath)
	require.Equal(t, "Bearer sk-test", gotAuth)
}

func TestModelListAndChannelName(t *testing.T) {
	a := newAdaptor(t, "https://api.example.com")
	require.Equal(t, []string{"magi-2"}, a.GetModelList())
	require.Equal(t, "magi-video", a.GetChannelName())
}
