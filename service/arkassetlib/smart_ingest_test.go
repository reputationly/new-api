package arkassetlib

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// setupSmartTestDB 在 setupTestDB 基础上加 Token 表（识别令牌校验用）。
func setupSmartTestDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db := setupTestDB(t, name)
	if err := db.AutoMigrate(&model.Token{}); err != nil {
		t.Fatalf("migrate token: %v", err)
	}
	return db
}

func makeToken(t *testing.T, db *gorm.DB, role int) int {
	t.Helper()
	uname := fmt.Sprintf("u%d-%d", role, time.Now().UnixNano())
	u := model.User{Username: uname, Password: "x", Role: role, Status: common.UserStatusEnabled, AffCode: uname}
	require.NoError(t, db.Create(&u).Error)
	tk := model.Token{UserId: u.Id, Key: "testkey-" + uname, Name: "internal", Status: common.TokenStatusEnabled}
	require.NoError(t, db.Create(&tk).Error)
	return tk.Id
}

func chatJSON(content string) string {
	escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n").Replace(content)
	return fmt.Sprintf(`{"choices":[{"message":{"content":"%s"}}]}`, escaped)
}

// faceDetectStub 假的本站 /v1/chat/completions。
type faceDetectStub struct {
	calls       atomic.Int32
	inflight    atomic.Int32
	maxInflight atomic.Int32
	lastBody    []byte
	respond     func() (int, string)
	block       chan struct{} // 非 nil 时等它关闭再响应（并发/超时测试）
}

func newFaceDetectStub(t *testing.T, respond func() (int, string)) (*faceDetectStub, func()) {
	t.Helper()
	f := &faceDetectStub{respond: respond}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		n := f.inflight.Add(1)
		for {
			cur := f.maxInflight.Load()
			if n <= cur || f.maxInflight.CompareAndSwap(cur, n) {
				break
			}
		}
		defer f.inflight.Add(-1)
		f.lastBody, _ = io.ReadAll(r.Body)
		if f.block != nil {
			select {
			case <-f.block:
			case <-r.Context().Done():
				return
			}
		}
		status, body := f.respond()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	orig := faceDetectEndpoint
	faceDetectEndpoint = func() string { return srv.URL }
	return f, func() { faceDetectEndpoint = orig; srv.Close() }
}

func stubSmartDownload(t *testing.T, data []byte, err error) *atomic.Int32 {
	t.Helper()
	calls := &atomic.Int32{}
	orig := smartDownload
	smartDownload = func(ctx context.Context, url string) ([]byte, string, error) {
		calls.Add(1)
		return data, "image/jpeg", err
	}
	t.Cleanup(func() { smartDownload = orig })
	return calls
}

type faceCacheStubEntry struct {
	v   string
	ttl time.Duration
}

type faceCacheStub struct {
	mu    sync.Mutex
	store map[string]faceCacheStubEntry
	gets  int
	sets  int
}

func (c *faceCacheStub) Get(key string) (string, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gets++
	e, ok := c.store[key]
	return e.v, ok, nil
}

func (c *faceCacheStub) SetWithTTL(key string, v string, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sets++
	c.store[key] = faceCacheStubEntry{v: v, ttl: ttl}
	return nil
}

func stubFaceCache(t *testing.T) *faceCacheStub {
	t.Helper()
	stub := &faceCacheStub{store: map[string]faceCacheStubEntry{}}
	orig := faceCacheFactory
	faceCacheFactory = func() faceCacheAPI { return stub }
	resetFaceCacheForTest()
	t.Cleanup(func() { faceCacheFactory = orig; resetFaceCacheForTest() })
	return stub
}

func seedAsset(t *testing.T, db *gorm.DB, ownerId int, scopeHash, urlDigest, contentDigest, source string) string {
	t.Helper()
	id := fmt.Sprintf("asset-seed-%d", time.Now().UnixNano())
	require.NoError(t, db.Create(&model.ArkAsset{
		UserId: ownerId, ScopeHash: scopeHash, UpstreamAssetId: id, UpstreamGroupId: "g",
		AssetType: "Image", Status: model.ArkAssetStatusActive, Source: source,
		Name: "x", UrlDigest: urlDigest, ContentDigest: contentDigest,
	}).Error)
	return id
}

func enableSmart(t *testing.T, tokenId int) {
	t.Helper()
	withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
		s.SmartIngestEnabled = true
		s.FaceDetectModel = "fake-vision-model"
		s.FaceDetectTokenId = tokenId
	})
}

var smartTestImageBytes = []byte{0xff, 0xd8, 0xff, 0xe0, 1, 2, 3, 4}

func smartHex() string {
	sum := sha256.Sum256(smartTestImageBytes)
	return hex.EncodeToString(sum[:])
}

// §8.1 开关关 / 模型未配置 / 令牌非管理员 → 全部 Ingest。
func TestPlanSmartIngestFallbacks(t *testing.T) {
	db := setupSmartTestDB(t, "smartfallback")
	tokenId := makeToken(t, db, common.RoleAdminUser)
	images := []PlanInput{{URL: "https://x/a.jpg"}}

	t.Run("开关关闭", func(t *testing.T) {
		withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
			s.SmartIngestEnabled = false
			s.FaceDetectModel = "m"
			s.FaceDetectTokenId = tokenId
		})
		ds := PlanSmartIngest(context.Background(), 1, "scope", images)
		require.Len(t, ds, 1)
		require.Equal(t, IngestActionIngest, ds[0].Action)
	})

	t.Run("模型未配置", func(t *testing.T) {
		withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
			s.SmartIngestEnabled = true
			s.FaceDetectModel = ""
			s.FaceDetectTokenId = tokenId
		})
		ds := PlanSmartIngest(context.Background(), 1, "scope", images)
		require.Equal(t, IngestActionIngest, ds[0].Action)
	})

	t.Run("令牌非管理员", func(t *testing.T) {
		normalToken := makeToken(t, db, common.RoleCommonUser)
		withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
			s.SmartIngestEnabled = true
			s.FaceDetectModel = "m"
			s.FaceDetectTokenId = normalToken
		})
		require.False(t, FaceDetectConfigured())
		ds := PlanSmartIngest(context.Background(), 1, "scope", images)
		require.Equal(t, IngestActionIngest, ds[0].Action)
	})

	t.Run("令牌禁用", func(t *testing.T) {
		db2 := setupSmartTestDB(t, "smartfallback2")
		uid := makeToken(t, db2, common.RoleAdminUser)
		db2.Model(&model.Token{}).Where("id = ?", uid).Update("status", common.TokenStatusDisabled)
		withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
			s.SmartIngestEnabled = true
			s.FaceDetectModel = "m"
			s.FaceDetectTokenId = uid
		})
		require.False(t, FaceDetectConfigured())
	})
}

// §8.2 URL 复用与内容复用。
func TestPlanSmartIngestReuse(t *testing.T) {
	db := setupSmartTestDB(t, "smartreuse")
	tokenId := makeToken(t, db, common.RoleAdminUser)
	enableSmart(t, tokenId)
	stubFaceCache(t)
	dl := stubSmartDownload(t, smartTestImageBytes, nil)
	owner := 88
	scope := "scope-x"

	t.Run("URL 复用命中不下载不识別", func(t *testing.T) {
		dl.Store(0)
		url := "https://x/reuse-me.jpg"
		want := seedAsset(t, db, owner, scope, urlDigestOf(url), "", model.ArkAssetSourceAuto)
		fds, cleanup := newFaceDetectStub(t, func() (int, string) { return 200, chatJSON(`{"real_face": true}`) })
		defer cleanup()
		ds := PlanSmartIngest(context.Background(), owner, scope, []PlanInput{{URL: url}})
		require.Equal(t, IngestActionReuse, ds[0].Action)
		require.Equal(t, want, ds[0].AssetID)
		require.Equal(t, int32(0), dl.Load(), "URL 复用命中不应下载")
		require.Equal(t, int32(0), fds.calls.Load(), "URL 复用命中不应调识别")
	})

	t.Run("内容复用命中（不同 URL 同字节，含手动上传）", func(t *testing.T) {
		hexv := smartHex()
		want := seedAsset(t, db, owner, scope, "", hexv, model.ArkAssetSourceUpload)
		fds, cleanup := newFaceDetectStub(t, func() (int, string) { return 200, chatJSON(`{"real_face": true}`) })
		defer cleanup()
		ds := PlanSmartIngest(context.Background(), owner, scope, []PlanInput{{URL: "https://x/other-url.jpg"}})
		require.Equal(t, IngestActionReuse, ds[0].Action)
		require.Equal(t, want, ds[0].AssetID)
		require.Equal(t, "content-reuse", ds[0].Reason)
		require.Equal(t, int32(0), fds.calls.Load(), "内容复用命中不应调识别")
	})
}

// §8.3 识别分支。
func TestPlanSmartIngestDetect(t *testing.T) {
	db := setupSmartTestDB(t, "smartdetect")
	tokenId := makeToken(t, db, common.RoleAdminUser)
	enableSmart(t, tokenId)
	cache := stubFaceCache(t)
	stubSmartDownload(t, smartTestImageBytes, nil)
	owner := 89

	cases := []struct {
		name       string
		status     int
		body       string
		wantAction string
		wantCache  string // "" 表示不写缓存
	}{
		{"识别有人脸入库", 200, chatJSON(`{"real_face": true}`), IngestActionIngest, "1"},
		{"识别无人脸直传", 200, chatJSON(`{"real_face": false}`), IngestActionPassthrough, "0"},
		{"HTTP500按直传不写缓存", 500, `server error`, IngestActionPassthrough, ""},
		{"输出非JSON按直传", 200, chatJSON(`我判断不了`), IngestActionPassthrough, ""},
		{"real_face非布尔按直传", 200, chatJSON(`{"real_face":"yes"}`), IngestActionPassthrough, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cache.mu.Lock()
			cache.store = map[string]faceCacheStubEntry{}
			cache.mu.Unlock()
			_, cleanup := newFaceDetectStub(t, func() (int, string) { return tc.status, tc.body })
			defer cleanup()
			url := fmt.Sprintf("https://x/%s.jpg", tc.name)
			ds := PlanSmartIngest(context.Background(), owner, "scope-detect", []PlanInput{{URL: url}})
			require.Equal(t, tc.wantAction, ds[0].Action)
			cache.mu.Lock()
			entry, ok := cache.store[smartHex()]
			cache.mu.Unlock()
			if tc.wantCache == "" {
				require.False(t, ok, "不应写缓存")
			} else {
				require.True(t, ok, "应写缓存")
				require.Equal(t, tc.wantCache, entry.v)
			}
		})
	}

	t.Run("markdown包裹的JSON也能解析", func(t *testing.T) {
		cache.mu.Lock()
		cache.store = map[string]faceCacheStubEntry{}
		cache.mu.Unlock()
		_, cleanup := newFaceDetectStub(t, func() (int, string) {
			return 200, chatJSON("```json\n{\"real_face\": false}\n```")
		})
		defer cleanup()
		ds := PlanSmartIngest(context.Background(), owner, "scope-detect", []PlanInput{{URL: "https://x/md.jpg"}})
		require.Equal(t, IngestActionPassthrough, ds[0].Action)
	})
}

// §8.4 缓存命中不调识别；TTL 配置生效。
func TestPlanSmartIngestCache(t *testing.T) {
	db := setupSmartTestDB(t, "smartcache")
	tokenId := makeToken(t, db, common.RoleAdminUser)
	enableSmart(t, tokenId)
	cache := stubFaceCache(t)
	stubSmartDownload(t, smartTestImageBytes, nil)

	for _, tc := range []struct {
		v    string
		want string
	}{
		{"0", IngestActionPassthrough},
		{"1", IngestActionIngest},
	} {
		t.Run("缓存"+tc.v, func(t *testing.T) {
			cache.mu.Lock()
			cache.store = map[string]faceCacheStubEntry{smartHex(): {v: tc.v, ttl: time.Hour}}
			cache.mu.Unlock()
			fds, cleanup := newFaceDetectStub(t, func() (int, string) { return 200, chatJSON(`{"real_face": true}`) })
			defer cleanup()
			ds := PlanSmartIngest(context.Background(), 91, "scope-c", []PlanInput{{URL: "https://x/cached.jpg"}})
			require.Equal(t, tc.want, ds[0].Action)
			require.Equal(t, int32(0), fds.calls.Load(), "缓存命中不应调识别")
		})
	}

	t.Run("TTL按缓存天数", func(t *testing.T) {
		withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
			s.FaceDetectCacheDays = 30
		})
		WriteFaceDetectCache("abcd", "1")
		cache.mu.Lock()
		entry := cache.store["abcd"]
		cache.mu.Unlock()
		require.Equal(t, 30*24*time.Hour, entry.ttl)
	})
}

// §8.5 并发上限与整体超时。
func TestPlanSmartIngestConcurrencyAndTimeout(t *testing.T) {
	db := setupSmartTestDB(t, "smartconc")
	tokenId := makeToken(t, db, common.RoleAdminUser)
	enableSmart(t, tokenId)
	stubFaceCache(t)
	stubSmartDownload(t, smartTestImageBytes, nil)

	t.Run("并发上限生效", func(t *testing.T) {
		withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
			s.FaceDetectConcurrency = 2
			s.FaceDetectTimeoutSeconds = 15
		})
		fds, cleanup := newFaceDetectStub(t, func() (int, string) { return 200, chatJSON(`{"real_face": true}`) })
		defer cleanup()
		fds.block = make(chan struct{})
		go func() {
			time.Sleep(150 * time.Millisecond)
			close(fds.block)
		}()
		// 每张图字节必须不同才走识别（同字节会命中同一内容键的复用/缓存）。
		orig := smartDownload
		var n atomic.Int32
		smartDownload = func(ctx context.Context, url string) ([]byte, string, error) {
			i := n.Add(1)
			return []byte{byte(i), 1, 2, 3}, "image/jpeg", nil
		}
		defer func() { smartDownload = orig }()
		images := make([]PlanInput, 6)
		for i := range images {
			images[i] = PlanInput{URL: fmt.Sprintf("https://x/c%d.jpg", i)}
		}
		ds := PlanSmartIngest(context.Background(), 92, "scope-conc", images)
		require.Len(t, ds, 6)
		require.LessOrEqual(t, fds.maxInflight.Load(), int32(2), "同时在途识别数不能超过并发上限")
	})

	t.Run("整体超时后未完成按入库", func(t *testing.T) {
		withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
			s.FaceDetectConcurrency = 4
			s.FaceDetectTimeoutSeconds = 1
		})
		fds, cleanup := newFaceDetectStub(t, func() (int, string) { return 200, chatJSON(`{"real_face": true}`) })
		defer cleanup()
		fds.block = make(chan struct{}) // 永不关闭，靠 ctx 超时退出
		orig := smartDownload
		var n atomic.Int32
		smartDownload = func(ctx context.Context, url string) ([]byte, string, error) {
			i := n.Add(1)
			return []byte{byte(i + 100), 1, 2, 3}, "image/jpeg", nil
		}
		defer func() { smartDownload = orig }()
		images := make([]PlanInput, 3)
		for i := range images {
			images[i] = PlanInput{URL: fmt.Sprintf("https://x/t%d.jpg", i)}
		}
		start := time.Now()
		ds := PlanSmartIngest(context.Background(), 93, "scope-timeout", images)
		require.Less(t, time.Since(start), 10*time.Second)
		for _, d := range ds {
			require.Equal(t, IngestActionPassthrough, d.Action)
		}
	})
}

// §8.7 识别请求体逐字断言。
func TestFaceDetectRequestBody(t *testing.T) {
	db := setupSmartTestDB(t, "smartbody")
	tokenId := makeToken(t, db, common.RoleAdminUser)
	enableSmart(t, tokenId)
	stubFaceCache(t)
	stubSmartDownload(t, smartTestImageBytes, nil)
	fds, cleanup := newFaceDetectStub(t, func() (int, string) { return 200, chatJSON(`{"real_face": true}`) })
	defer cleanup()

	PlanSmartIngest(context.Background(), 94, "scope-body", []PlanInput{{URL: "https://x/body.jpg"}})
	body := fds.lastBody
	require.NotEmpty(t, body)
	var parsed struct {
		Model       string  `json:"model"`
		Temperature float64 `json:"temperature"`
		MaxTokens   int     `json:"max_tokens"`
		Stream      bool    `json:"stream"`
		Reasoning   string  `json:"reasoning_effort"`
		Messages    []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	require.NoError(t, common.Unmarshal(body, &parsed))
	require.Equal(t, "fake-vision-model", parsed.Model)
	require.Equal(t, float64(0), parsed.Temperature)
	require.Equal(t, 20, parsed.MaxTokens)
	require.False(t, parsed.Stream)
	// 思考必须关掉：开着时 deepseek-v4-1-flash 的 20 token 全耗在推理上、正文为空。
	require.Equal(t, "none", parsed.Reasoning)
	require.Len(t, parsed.Messages, 2)
	require.Equal(t, faceDetectSystemPrompt, parsed.Messages[0].Content)
	// 有字节时必须用 data URL。
	userParts, ok := parsed.Messages[1].Content.([]any)
	require.True(t, ok)
	imgPart := userParts[1].(map[string]any)
	imgURL := imgPart["image_url"].(map[string]any)["url"].(string)
	require.True(t, strings.HasPrefix(imgURL, "data:"), "有字节时应使用 data URL，实际: %s", imgURL[:30])
}

// §8.7 补充：system 提示词逐字。
func TestFaceDetectPromptVerbatim(t *testing.T) {
	require.Contains(t, faceDetectSystemPrompt, "写实人脸")
	require.Contains(t, faceDetectSystemPrompt, "AI 生成的写实人像")
	require.Contains(t, faceDetectSystemPrompt, "卡通、动漫、插画")
	require.NotContains(t, faceDetectSystemPrompt, "真实人物")
}

func structItemWithKey(key string) arkasset.Item {
	return arkasset.Item{URL: "https://x/i.jpg", Type: arkasset.AssetTypeImage, Key: key}
}

// §8.8 ContentDigest：recorder 写入、迁移加列。
func TestContentDigestColumns(t *testing.T) {
	t.Run("迁移加列成功", func(t *testing.T) {
		db := setupTestDB(t, "smartmig")
		require.True(t, db.Migrator().HasColumn(&model.ArkAsset{}, "content_digest"))
	})

	t.Run("recorder写入sha256前缀key", func(t *testing.T) {
		db := setupTestDB(t, "smartrecorder")
		rec := NewRecorder(7, "scoper")
		rec.AssetCreated(context.Background(), structItemWithKey("sha256:deadbeef"), "asset-1", "grp", "ud", "0123456789abcdef0123")
		var row model.ArkAsset
		require.NoError(t, db.Where("upstream_asset_id = ?", "asset-1").First(&row).Error)
		require.Equal(t, "deadbeef", row.ContentDigest)
	})

	t.Run("recorder无key不写digest", func(t *testing.T) {
		db := setupTestDB(t, "smartrecorder2")
		rec := NewRecorder(7, "scoper2")
		rec.AssetCreated(context.Background(), structItemWithKey(""), "asset-2", "grp", "ud", "0123456789abcdef0123")
		var row model.ArkAsset
		require.NoError(t, db.Where("upstream_asset_id = ?", "asset-2").First(&row).Error)
		require.Empty(t, row.ContentDigest)
	})
}

// §8.8 补充：CreateAssetCore 落 content_digest（文件上传路径把字节摘要经同一入口写入）。
func TestCreateAssetCoreWritesContentDigest(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)

	raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "dg", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)
	id, _, ae := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/up.png", "Image", "up", model.ArkAssetSourceUpload, "obs-key", "cafebeef")
	if ae != nil {
		t.Fatalf("create asset: %s", ae.Code)
	}
	var row model.ArkAsset
	if err := fx.db.Where("upstream_asset_id = ?", id).First(&row).Error; err != nil {
		t.Fatalf("query: %v", err)
	}
	if row.ContentDigest != "cafebeef" {
		t.Fatalf("content digest not written: got %q", row.ContentDigest)
	}
}

// TestDefaultFaceCacheFactoryBuilds 默认工厂的 memory cache 必须能 Build
// 且不 panic（janitor 需要正 TTL，回归：hot.NewTicker(0) panic）。
func TestDefaultFaceCacheFactoryBuilds(t *testing.T) {
	c := faceCacheFactory()
	if c == nil {
		t.Fatal("factory returned nil")
	}
	if err := c.SetWithTTL("k", "1", time.Minute); err != nil {
		t.Fatalf("set: %v", err)
	}
	v, ok, err := c.Get("k")
	if err != nil || !ok || v != "1" {
		t.Fatalf("get: v=%q ok=%v err=%v", v, ok, err)
	}
}

// fakeUploaderAPI 最小 AssetAPI 假实现（供 url_digest 口径集成测试）。
type fakeUploaderAPI struct {
	groupID string
	nextID  int
}

func (f *fakeUploaderAPI) FindGroup(context.Context, string) (string, error) { return f.groupID, nil }
func (f *fakeUploaderAPI) CreateGroup(context.Context, string, string) (string, error) {
	return f.groupID, nil
}
func (f *fakeUploaderAPI) CreateAsset(_ context.Context, _, _, _, _ string) (string, error) {
	f.nextID++
	return fmt.Sprintf("asset-fake-%d", f.nextID), nil
}
func (f *fakeUploaderAPI) GetAsset(_ context.Context, id string) (*arkasset.Asset, error) {
	return &arkasset.Asset{ID: id, Status: arkasset.StatusActive}, nil
}
func (f *fakeUploaderAPI) DeleteAsset(context.Context, string) error { return nil }

// 带 Key 入库后 url_digest 仍按 digest(URL) 落库，同一 URL 第二次走 url-reuse（不下载）。
func TestSmartIngestURLReuseAfterKeyedIngest(t *testing.T) {
	db := setupSmartTestDB(t, "smartkeyedreuse")
	tokenId := makeToken(t, db, common.RoleAdminUser)
	enableSmart(t, tokenId)
	stubFaceCache(t)
	dl := stubSmartDownload(t, smartTestImageBytes, nil)
	owner := 91
	scope := "scope-keyed"
	scopeHash := fmt.Sprintf("scopehash-%d", owner)

	// 第一次：经真实 Uploader + dbRecorder 入库（带 Key），素材行落库。
	url := "https://x/keyed-ingest.jpg"
	rec := NewRecorder(owner, scopeHash)
	up := arkasset.NewUploaderWithOwner(&fakeUploaderAPI{groupID: "g1"}, scope, fmt.Sprintf("%d", owner), "g", rec)
	contentHex := "abcd1234"
	ids, err := up.Resolve(context.Background(), []arkasset.Item{{URL: url, Type: arkasset.AssetTypeImage, Key: "sha256:" + contentHex}})
	require.NoError(t, err)
	assetID := ids[url]
	require.NotEmpty(t, assetID)

	// 校验落库口径：url_digest = digest(URL) 而不是 digest(Key)。
	var row model.ArkAsset
	require.NoError(t, db.Where("upstream_asset_id = ?", assetID).First(&row).Error)
	require.Equal(t, urlDigestOf(url), row.UrlDigest, "url_digest 必须按 URL 算")
	require.Equal(t, contentHex, row.ContentDigest)

	// 第二次：PlanSmartIngest 同 URL → url-reuse，不触发下载、不调识别。
	dl.Store(0)
	fds, cleanup := newFaceDetectStub(t, func() (int, string) { return 200, chatJSON(`{"real_face": true}`) })
	defer cleanup()
	ds := PlanSmartIngest(context.Background(), owner, scopeHash, []PlanInput{{URL: url}})
	require.Equal(t, IngestActionReuse, ds[0].Action)
	require.Equal(t, "url-reuse", ds[0].Reason)
	require.Equal(t, assetID, ds[0].AssetID)
	require.Equal(t, int32(0), dl.Load(), "url-reuse 不应触发下载")
	require.Equal(t, int32(0), fds.calls.Load(), "url-reuse 不应调识别")
}

// 下载桩阻塞时：下载在子超时内放弃，识别（URL 路径）仍在整体预算内被调用并返回。
func TestSmartIngestDownloadBudget(t *testing.T) {
	db := setupSmartTestDB(t, "smartdlbudget")
	tokenId := makeToken(t, db, common.RoleAdminUser)
	enableSmart(t, tokenId)
	stubFaceCache(t)
	withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
		s.SmartIngestEnabled = true
		s.FaceDetectModel = "m"
		s.FaceDetectTokenId = tokenId
		s.FaceDetectTimeoutSeconds = 4
	})
	// 下载桩阻塞到 ctx 取消。
	orig := smartDownload
	smartDownload = func(ctx context.Context, url string) ([]byte, string, error) {
		<-ctx.Done()
		return nil, "", ctx.Err()
	}
	defer func() { smartDownload = orig }()
	fds, cleanup := newFaceDetectStub(t, func() (int, string) { return 200, chatJSON(`{"real_face": false}`) })
	defer cleanup()

	start := time.Now()
	ds := PlanSmartIngest(context.Background(), 92, "scope-dl", []PlanInput{{URL: "https://x/slow.jpg"}})
	elapsed := time.Since(start)
	require.Equal(t, int32(1), fds.calls.Load(), "下载阻塞时识别仍应被调用（URL 路径）")
	require.Equal(t, IngestActionPassthrough, ds[0].Action)
	require.Less(t, elapsed, 4*time.Second+500*time.Millisecond, "必须在整体预算内返回")
	// 下载子超时 min(5s, 4s/2)=2s：识别应在大约 2s 后就开始，总耗时明显小于 4s。
	require.Less(t, elapsed, 3500*time.Millisecond, "下载不应耗尽整体预算")
}
