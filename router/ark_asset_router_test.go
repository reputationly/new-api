package router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// §15-9 路由形状：POST /?Action=... 进 Action 处理器；POST / 无 Action → MissingParameter；
// GET / 不受 POST 注册影响（不进 Action 处理器）。

func arkAssetTestEngine() *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetArkAssetRouter(engine)
	// 模拟生产上随后的 SPA 兜底：行为不同的关键就是「POST / 已被前面吃掉」。
	engine.NoRoute(func(c *gin.Context) {
		c.String(http.StatusOK, "spa-fallback")
	})
	return engine
}

func TestArkAssetActionRouteShape(t *testing.T) {
	engine := arkAssetTestEngine()

	// POST / 带 Action+Version：进处理器链。无鉴权头 → 401 火山信封
	// （证明走到的是 Action 鉴权链，而不是 SPA 兜底或 404）。
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/?Action=ListAssets&Version=2024-01-01", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("authed-chain status = %d, want 401 (volc envelope auth failure)", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, "ResponseMetadata") {
		t.Fatalf("response must be volc envelope, got %s", body)
	}
	if strings.Contains(body, "spa-fallback") {
		t.Fatal("POST / with Action fell through to SPA fallback")
	}

	// POST / 不带 Action → MissingParameter 400（形状校验在鉴权之前）。
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("no-Action status = %d, want 400", w.Code)
	}
	if !strings.Contains(w.Body.String(), "MissingParameter") {
		t.Fatalf("no-Action body = %s, want MissingParameter", w.Body.String())
	}

	// POST / 带 Action 但缺 Version → 也是 MissingParameter。
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/?Action=ListAssets", strings.NewReader(`{}`))
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "MissingParameter") {
		t.Fatalf("no-Version: %d %s", w.Code, w.Body.String())
	}

	// GET / 不进 Action 处理器：落到兜底（SPA 语义不变）。
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	engine.ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "spa-fallback") {
		t.Fatalf("GET / must stay SPA, got %d %s", w.Code, w.Body.String())
	}

	// /ark-asset/ 别名同样进 Action 链。
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/ark-asset/?Action=ListAssets&Version=2024-01-01", strings.NewReader(`{}`))
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("alias status = %d, want 401", w.Code)
	}
}
