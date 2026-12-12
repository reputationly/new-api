package doubao

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// privacyCacheStub 记录识别缓存写入。
type privacyCacheStub struct {
	mu    sync.Mutex
	store map[string]string
}

func (c *privacyCacheStub) Get(key string) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.store[key]
	return v, ok, nil
}

func (c *privacyCacheStub) SetWithTTL(key string, v string, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store[key] = v
	return nil
}

// privacyUpstream 第一次返回 400 人脸隐私拦截，之后 200。记录每次请求体。
type privacyUpstream struct {
	calls  atomic.Int32
	bodies [][]byte
	mu     sync.Mutex
	first  string
	second string
	server *httptest.Server
}

func newPrivacyUpstream(t *testing.T, firstStatus int, firstBody string) *privacyUpstream {
	t.Helper()
	u := &privacyUpstream{first: firstBody, second: `{"id":"task-retry-ok"}`}
	u.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := u.calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.bodies = append(u.bodies, body)
		u.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n == 1 {
			w.WriteHeader(firstStatus)
			_, _ = w.Write([]byte(firstBody))
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte(u.second))
	}))
	t.Cleanup(u.server.Close)
	return u
}

func setupPrivacyTest(t *testing.T, serverURL string) (*TaskAdaptor, *gin.Context, *relaycommon.RelayInfo, *assetCall) {
	t.Helper()
	service.InitHttpClient()
	call := stubAssets(t, nil)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/video/generations", bytes.NewReader([]byte(referenceRequest)))
	c.Request.Header.Set("Content-Type", "application/json")
	info := &relaycommon.RelayInfo{
		TaskRelayInfo: &relaycommon.TaskRelayInfo{},
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelId: 7, ChannelBaseUrl: serverURL, ApiKey: "sk-channel",
			ChannelOtherSettings: dto.ChannelOtherSettings{ArkAssetEnabled: true},
		},
	}
	a := &TaskAdaptor{}
	a.Init(info)
	require.Nil(t, a.ValidateRequestAndSetAction(c, info))
	return a, c, info, call
}

const privacyRejectBody = `{"error":{"code":"InputImageSensitiveContentDetected.PrivacyInformation","message":"face"}}`

// §8.6 Seedance 漏判兜底：第一次隐私拦截 → 直传图补入库，替换后同渠道重发一次，缓存改写 "1"。
func TestPrivacyRetrySeedance(t *testing.T) {
	up := newPrivacyUpstream(t, 400, privacyRejectBody)
	a, c, info, _ := setupPrivacyTest(t, up.server.URL)
	cache := &privacyCacheStub{store: map[string]string{}}
	restore := arkassetlib.SetFaceCacheFactoryForTest(func() arkassetlib.FaceCacheAPI { return cache })
	defer restore()

	// 走真实 BuildRequestBody：seed 识别缓存为 "0" 让参考图走直传。
	// 简化：直接构造 arkPrivacy（识别链路在 arkassetlib 包里已测）。
	reader, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	payload, err := io.ReadAll(reader)
	require.NoError(t, err)

	// 手动设定本次有无人脸直传的图（模拟 PlanSmartIngest 的 passthrough 决策）。
	a.arkPrivacy = &arkPrivacyRetry{
		body:      mustParsePayload(t, payload),
		api:       nil, // resolveArkAssets 已打桩，不会真用 api
		scope:     "s",
		owner:     "1",
		groupName: "g",
		passthrough: []arkassetlib.IngestDecision{
			{URL: "https://x/face.jpg", Action: arkassetlib.IngestActionPassthrough, ContentHex: "deadbeef"},
		},
	}

	withPrivacyRetry(t, true)
	resp, err := a.DoRequest(c, info, bytes.NewReader(payload))
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	require.Equal(t, int32(2), up.calls.Load(), "隐私拦截应重发一次")
	require.Contains(t, string(body), "task-retry-ok")
	up.mu.Lock()
	second := string(up.bodies[1])
	up.mu.Unlock()
	require.Contains(t, second, "asset://asset-a", "第二次请求体里直传图应已替换为 asset://")
	require.NotContains(t, second, "https://x/face.jpg")
	cache.mu.Lock()
	require.Equal(t, "1", cache.store["deadbeef"], "识别缓存应改写为有人脸")
	cache.mu.Unlock()
}

// 关掉开关时不重试。
func TestPrivacyRetryDisabled(t *testing.T) {
	up := newPrivacyUpstream(t, 400, privacyRejectBody)
	a, c, info, _ := setupPrivacyTest(t, up.server.URL)
	reader, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	payload, _ := io.ReadAll(reader)
	a.arkPrivacy = &arkPrivacyRetry{
		body: mustParsePayload(t, payload), scope: "s", owner: "1", groupName: "g",
		passthrough: []arkassetlib.IngestDecision{{URL: "https://x/face.jpg", ContentHex: "deadbeef"}},
	}
	withPrivacyRetry(t, false)
	resp, err := a.DoRequest(c, info, bytes.NewReader(payload))
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	require.Equal(t, int32(1), up.calls.Load(), "开关关闭不应重试")
	require.Contains(t, string(body), "PrivacyInformation", "不重试时第一次响应体要原样返回")
}

// 非隐私类 400 不重试。
func TestPrivacyRetryNonPrivacyError(t *testing.T) {
	up := newPrivacyUpstream(t, 400, `{"error":{"code":"InvalidParameter","message":"bad"}}`)
	a, c, info, _ := setupPrivacyTest(t, up.server.URL)
	reader, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	payload, _ := io.ReadAll(reader)
	a.arkPrivacy = &arkPrivacyRetry{
		body: mustParsePayload(t, payload), scope: "s", owner: "1", groupName: "g",
		passthrough: []arkassetlib.IngestDecision{{URL: "https://x/face.jpg", ContentHex: "deadbeef"}},
	}
	withPrivacyRetry(t, true)
	resp, err := a.DoRequest(c, info, bytes.NewReader(payload))
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, int32(1), up.calls.Load())
}

// 第一次就成功不重试。
func TestPrivacyRetrySuccessFirstTime(t *testing.T) {
	up := newPrivacyUpstream(t, 200, `{"id":"task-first-ok"}`)
	a, c, info, _ := setupPrivacyTest(t, up.server.URL)
	reader, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	payload, _ := io.ReadAll(reader)
	a.arkPrivacy = &arkPrivacyRetry{
		body: mustParsePayload(t, payload), scope: "s", owner: "1", groupName: "g",
		passthrough: []arkassetlib.IngestDecision{{URL: "https://x/face.jpg", ContentHex: "deadbeef"}},
	}
	withPrivacyRetry(t, true)
	resp, err := a.DoRequest(c, info, bytes.NewReader(payload))
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	require.Equal(t, int32(1), up.calls.Load())
	require.Contains(t, string(body), "task-first-ok")
}

func mustParsePayload(t *testing.T, payload []byte) *requestPayload {
	t.Helper()
	var p requestPayload
	require.NoError(t, common.Unmarshal(payload, &p))
	return &p
}

func withPrivacyRetry(t *testing.T, enabled bool) {
	t.Helper()
	settings := system_setting.GetArkAssetLibrarySettings()
	prev := settings.PrivacyRetryEnabled
	settings.PrivacyRetryEnabled = enabled
	t.Cleanup(func() { settings.PrivacyRetryEnabled = prev })
}
