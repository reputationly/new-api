package middleware

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/service/arkassetlib"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// §15-1f / §11.2 中间件层：HMAC 全链验签通过、篡改拒绝、重放拒绝、Bearer 令牌复用。

func setupAuthDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:arkauth-"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.UserAccessKey{}, &model.Token{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	prev := model.DB
	model.DB = db
	prevRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { model.DB = prev; common.RedisEnabled = prevRedis })

	u := &model.User{Username: "authuser", Password: "x", Status: common.UserStatusEnabled, AffCode: "aff-auth"}
	if err := db.Create(u).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	ak, sk, err := arkassetlib.GenerateAccessKeyPair()
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	enc, err := common.EncryptArkAssetSecret(sk)
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	if err := db.Create(&model.UserAccessKey{
		UserId: u.Id, Name: "k", AccessKey: ak, SecretEnc: enc, Status: model.UserAccessKeyStatusEnabled,
	}).Error; err != nil {
		t.Fatalf("create access key: %v", err)
	}
	t.Setenv("TEST_AK", ak)
	t.Setenv("TEST_SK", sk)
}

// signReq 客户端侧签名（复刻 signRequest，用导出原语——服务端包的 signRequest 不导出）。
func signReq(req *http.Request, body []byte, ak, sk string, now time.Time) {
	xDate := now.UTC().Format("20060102T150405Z")
	shortDate := xDate[:8]
	payloadHash := arkasset.Sha256Hex(body)
	contentType := "application/json"
	canonicalHeaders := "content-type:" + contentType + "\n" +
		"host:" + req.URL.Host + "\n" +
		"x-content-sha256:" + payloadHash + "\n" +
		"x-date:" + xDate + "\n"
	signedHeaders := "content-type;host;x-content-sha256;x-date"
	canonical := arkasset.CanonicalRequest(req.Method, req.URL.EscapedPath(),
		arkasset.CanonicalQueryString(req.URL.Query()), canonicalHeaders, signedHeaders, payloadHash)
	credentialScope := fmt.Sprintf("%s/%s/%s/request", shortDate, arkasset.SignRegion, arkasset.SignService)
	sig := arkasset.Signature(sk, xDate, credentialScope, canonical)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Date", xDate)
	req.Header.Set("X-Content-Sha256", payloadHash)
	req.Header.Set("Authorization", fmt.Sprintf("HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		ak, credentialScope, signedHeaders, sig))
}

func authTestEngine() (*gin.Engine, *bool) {
	gin.SetMode(gin.TestMode)
	reached := false
	engine := gin.New()
	engine.POST("/", ArkAssetAuth(), func(c *gin.Context) {
		reached = true
		p, ok := c.Get(ContextKeyArkAssetPrincipal)
		if !ok {
			c.JSON(500, gin.H{"error": "no principal"})
			return
		}
		principal := p.(*arkassetlib.Principal)
		c.JSON(200, gin.H{"owner": principal.OwnerId})
	})
	return engine, &reached
}

func signedRequest(t *testing.T, ak, sk, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://example.com/?Action=ListAssets&Version=2024-01-01", strings.NewReader(body))
	signReq(req, []byte(body), ak, sk, time.Now())
	return req
}

func TestArkAssetAuthHMACRoundTrip(t *testing.T) {
	setupAuthDB(t)
	ak, sk := commonGetEnv(t, "TEST_AK"), commonGetEnv(t, "TEST_SK")
	engine, reached := authTestEngine()

	w := httptest.NewRecorder()
	engine.ServeHTTP(w, signedRequest(t, ak, sk, `{"x":1}`))
	if w.Code != 200 {
		t.Fatalf("valid HMAC should pass, got %d %s", w.Code, w.Body.String())
	}
	if !*reached {
		t.Fatal("handler not reached")
	}
}

func TestArkAssetAuthReplay(t *testing.T) {
	setupAuthDB(t)
	ak, sk := commonGetEnv(t, "TEST_AK"), commonGetEnv(t, "TEST_SK")
	engine, _ := authTestEngine()

	// 两次完全相同的签名请求：第二次必须 Replay。
	// 注意进程内 replay map 是共享的，用唯一 body 防与其它用例撞签名。
	body := `{"replay-test":"` + t.Name() + `"}`
	makeReq := func() *http.Request { return signedRequest(t, ak, sk, body) }

	// 第一次的请求对象在 ServeHTTP 后 body 已读，重新构造同签名请求：
	// 签名由固定时间决定——时间戳不同签名不同，所以这里用同一个签名重放：
	// 构造一次，记下头，再原样重放。
	r1 := makeReq()
	authHeader := r1.Header.Get("Authorization")
	xDate := r1.Header.Get("X-Date")
	hash := r1.Header.Get("X-Content-Sha256")

	clone := func() *http.Request {
		r := httptest.NewRequest(http.MethodPost, "http://example.com/?Action=ListAssets&Version=2024-01-01", strings.NewReader(body))
		r.Header.Set("Authorization", authHeader)
		r.Header.Set("X-Date", xDate)
		r.Header.Set("X-Content-Sha256", hash)
		r.Header.Set("Content-Type", "application/json")
		return r
	}

	w := httptest.NewRecorder()
	engine.ServeHTTP(w, clone())
	if w.Code != 200 {
		t.Fatalf("first use should pass, got %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	engine.ServeHTTP(w, clone())
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "Replay") {
		t.Fatalf("replayed signature must be rejected as Replay, got %d %s", w.Code, w.Body.String())
	}
}

func TestArkAssetAuthTamperedBodyRejected(t *testing.T) {
	setupAuthDB(t)
	ak, sk := commonGetEnv(t, "TEST_AK"), commonGetEnv(t, "TEST_SK")
	engine, _ := authTestEngine()

	r := signedRequest(t, ak, sk, `{"orig":true}`)
	// 保持签名头不变，换掉 body。
	r2 := httptest.NewRequest(http.MethodPost, "http://example.com/?Action=ListAssets&Version=2024-01-01", strings.NewReader(`{"evil":true}`))
	for _, h := range []string{"Authorization", "X-Date", "X-Content-Sha256", "Content-Type"} {
		r2.Header.Set(h, r.Header.Get(h))
	}
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, r2)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("tampered body must be 401, got %d", w.Code)
	}
}

func TestArkAssetAuthMissingHeader(t *testing.T) {
	setupAuthDB(t)
	engine, _ := authTestEngine()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/?Action=ListAssets&Version=2024-01-01", strings.NewReader(`{}`))
	engine.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth = %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "MissingAuthentication") {
		t.Fatalf("body = %s", w.Body.String())
	}
}

func commonGetEnv(t *testing.T, k string) string {
	t.Helper()
	v := os.Getenv(k)
	if v == "" {
		t.Fatalf("missing test env %s", k)
	}
	return v
}
