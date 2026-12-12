package arkasset

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type capturedRequest struct {
	action, version, auth, xDate, body string
}

func assetServer(t *testing.T, reply string, status int) (*httptest.Server, *capturedRequest) {
	t.Helper()
	got := &capturedRequest{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*got = capturedRequest{
			action: r.URL.Query().Get("Action"), version: r.URL.Query().Get("Version"),
			auth: r.Header.Get("Authorization"), xDate: r.Header.Get("X-Date"), body: string(b),
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

func TestClientUsesBearerWithoutAKSK(t *testing.T) {
	srv, got := assetServer(t, `{"ResponseMetadata":{},"Result":{"Id":"asset-1"}}`, 200)
	c := NewClient(Config{Endpoint: srv.URL, APIKey: "sk-channel"}, srv.Client())

	id, err := c.CreateAsset(context.Background(), "group-1", "https://x/a.jpg", AssetTypeImage, "n")
	require.NoError(t, err)
	require.Equal(t, "asset-1", id)
	require.Equal(t, "CreateAsset", got.action)
	require.Equal(t, "2024-01-01", got.version)
	require.Equal(t, "Bearer sk-channel", got.auth)
	require.Contains(t, got.body, `"ProjectName":"default"`)
}

func TestClientSignsWithAKSK(t *testing.T) {
	srv, got := assetServer(t, `{"ResponseMetadata":{},"Result":{"Id":"asset-1","Status":"Active"}}`, 200)
	c := NewClient(Config{Endpoint: srv.URL, AccessKey: "AK", SecretKey: "SK", APIKey: "sk-ignored"}, srv.Client())

	a, err := c.GetAsset(context.Background(), "asset-1")
	require.NoError(t, err)
	require.Equal(t, StatusActive, a.Status)
	require.True(t, strings.HasPrefix(got.auth, "HMAC-SHA256 Credential=AK/"), got.auth)
	require.NotEmpty(t, got.xDate)
}

// 业务错误可能伴随 HTTP 200，只看状态码会把失败当成功。
func TestClientReportsBusinessErrorOnHTTP200(t *testing.T) {
	srv, _ := assetServer(t, `{"ResponseMetadata":{"Error":{"Code":"InvalidParameter","Message":"C400999: 素材服务错误"}}}`, 200)
	c := NewClient(Config{Endpoint: srv.URL, APIKey: "k"}, srv.Client())

	_, err := c.CreateAsset(context.Background(), "g", "https://x/a.jpg", AssetTypeImage, "n")
	var apiErr *APIError
	require.True(t, errors.As(err, &apiErr))
	require.Equal(t, "InvalidParameter", apiErr.Code)
	require.Contains(t, apiErr.Message, "C400999")
}

func TestFindGroupRequiresExactName(t *testing.T) {
	srv, _ := assetServer(t, `{"ResponseMetadata":{},"Result":{"Items":[{"Id":"g-1","Name":"new-api-channel-10"},{"Id":"g-2","Name":"new-api-channel-1"}]}}`, 200)
	c := NewClient(Config{Endpoint: srv.URL, APIKey: "k"}, srv.Client())

	id, err := c.FindGroup(context.Background(), "new-api-channel-1")
	require.NoError(t, err)
	require.Equal(t, "g-2", id, "名称过滤是模糊匹配，必须取精确同名的组")
}

// 与移动云侧同样的规则：5xx 的错误页来自网关或代理，不是协议问题，不能报成「协议选错」。
func TestArkGatewayErrorPageIsNotProtocolMismatch(t *testing.T) {
	srv, _ := assetServer(t, `<html><body>504 Gateway Timeout</body></html>`, http.StatusGatewayTimeout)
	c := NewClient(Config{Endpoint: srv.URL, AccessKey: "AK", SecretKey: "SK"}, srv.Client())

	_, err := c.FindGroup(context.Background(), "g")
	var mismatch *ProtocolMismatchError
	require.False(t, errors.As(err, &mismatch), "5xx 不该被说成协议选错")
	var apiErr *APIError
	require.True(t, errors.As(err, &apiErr))
	require.Equal(t, http.StatusGatewayTimeout, apiErr.HTTPStatus)
}

// Call 的 ProjectName 缺省时由客户端补齐，且不修改调用方传入的 map；
// 显式传入的 ProjectName 不被覆盖。
func TestClientCallFillsProjectNameWithoutMutatingCaller(t *testing.T) {
	srv, got := assetServer(t, `{"ResponseMetadata":{},"Result":{}}`, 200)
	c := NewClient(Config{Endpoint: srv.URL, APIKey: "sk-x", ProjectName: "proj-a"}, srv.Client())

	in := map[string]any{"Id": "g-1"}
	require.NoError(t, c.Call(context.Background(), "GetAssetGroup", in, nil))
	require.Contains(t, got.body, `"ProjectName":"proj-a"`)
	_, mutated := in["ProjectName"]
	require.False(t, mutated, "caller's map must not be mutated")

	in2 := map[string]any{"Id": "g-1", "ProjectName": "proj-explicit"}
	require.NoError(t, c.Call(context.Background(), "GetAssetGroup", in2, nil))
	require.Contains(t, got.body, `"ProjectName":"proj-explicit"`)
	require.NotContains(t, got.body, "proj-a")

	// 客户端缺省项目名为 default。
	c2 := NewClient(Config{Endpoint: srv.URL, APIKey: "sk-x"}, srv.Client())
	require.NoError(t, c2.Call(context.Background(), "GetAssetGroup", map[string]any{"Id": "g-1"}, nil))
	require.Contains(t, got.body, `"ProjectName":"default"`)
}
