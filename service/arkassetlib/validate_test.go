package arkassetlib

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// §15-5 Distribute 引用校验：本人/他人/白名单/冻结/多 scope。
func TestValidateAssetRefs(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)

	raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "vg", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)
	assetA1, _, ae := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/v1.png", "Image", "v1", model.ArkAssetSourceApi, "", "")
	if ae != nil {
		t.Fatalf("create asset: %s", ae.Code)
	}
	assetA2, _, _ := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/v2.png", "Image", "v2", model.ArkAssetSourceApi, "", "")

	// C11：仅 Active 素材可用于生成——测试夹具统一激活。
	fx.db.Model(&model.ArkAsset{}).Where("user_id = ?", fx.userA).Update("status", model.ArkAssetStatusActive)

	// 另一个 scope 的素材行（直接落库模拟别的托管账号）。
	fx.db.Create(&model.ArkAsset{
		UserId: fx.userA, ScopeHash: "other-scope-hash", UpstreamAssetId: "asset-other-scope",
		UpstreamGroupId: "x", AssetType: "Image", Status: model.ArkAssetStatusActive, Source: model.ArkAssetSourceApi,
	})

	newCtx := func() *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v3/contents/generations/tasks", nil)
		return c
	}
	body := func(ids ...string) []byte {
		s := `{"image":"` + ids[0] + `"`
		for _, id := range ids[1:] {
			s += `,"extra":"` + id + `"`
		}
		return []byte(s + `}`)
	}

	t.Run("本人素材通过且写过滤器", func(t *testing.T) {
		c := newCtx()
		err := ValidateAssetRefs(c, fx.userA, body("asset://"+assetA1))
		if err != nil {
			t.Fatalf("own asset should pass: %v", err)
		}
		v, ok := common.GetContextKey(c, constant.ContextKeyArkAssetChannelFilter)
		if !ok {
			t.Fatal("filter not set in context")
		}
		fn, ok := v.(func(*model.Channel) bool)
		if !ok {
			t.Fatal("filter type wrong")
		}
		// 过滤器只放行同 scope 渠道。构造两个渠道测 ChannelScopeHash 语义：
		// 非 45/54 类型直接 false。
		if fn(&model.Channel{Id: 1, Type: 1}) {
			t.Fatal("non-volc channel passed filter")
		}
		_ = fn
	})

	t.Run("他人素材 400", func(t *testing.T) {
		c := newCtx()
		err := ValidateAssetRefs(c, fx.userB, body("asset://"+assetA1))
		if err == nil || err.Status != http.StatusBadRequest {
			t.Fatalf("other's asset: %v", err)
		}
		if err.Message == "" || !contains(err.Message, assetA1) {
			t.Fatalf("message should name the asset: %q", err.Message)
		}
	})

	t.Run("白名单跳过且不加约束", func(t *testing.T) {
		settings := system_setting.GetArkAssetLibrarySettings()
		snap := *settings
		defer func() { *settings = snap }()
		settings.Whitelist = []string{"public-asset-1"}
		c := newCtx()
		err := ValidateAssetRefs(c, fx.userB, body("asset://public-asset-1"))
		if err != nil {
			t.Fatalf("whitelisted should pass: %v", err)
		}
		if _, ok := common.GetContextKey(c, constant.ContextKeyArkAssetChannelFilter); ok {
			t.Fatal("whitelist must not add filter")
		}
	})

	t.Run("属主冻结 403", func(t *testing.T) {
		// 冻结 userA。
		fx.db.Model(&model.ArkAssetUserOverride{}).Where("user_id = ?", fx.userA)
		var cnt int64
		fx.db.Model(&model.ArkAssetUserOverride{}).Where("user_id = ?", fx.userA).Count(&cnt)
		if cnt == 0 {
			fx.db.Create(&model.ArkAssetUserOverride{UserId: fx.userA, Frozen: true, Remark: "r"})
		} else {
			fx.db.Model(&model.ArkAssetUserOverride{}).Where("user_id = ?", fx.userA).Update("frozen", true)
		}
		defer fx.db.Model(&model.ArkAssetUserOverride{}).Where("user_id = ?", fx.userA).Update("frozen", false)
		c := newCtx()
		err := ValidateAssetRefs(c, fx.userA, body("asset://"+assetA1))
		if err == nil || err.Status != http.StatusForbidden {
			t.Fatalf("frozen: %v", err)
		}
	})

	t.Run("多 scope 400", func(t *testing.T) {
		c := newCtx()
		err := ValidateAssetRefs(c, fx.userA, body("asset://"+assetA2, "asset://asset-other-scope"))
		if err == nil || err.Status != http.StatusBadRequest {
			t.Fatalf("multi-scope: %v", err)
		}
		if !contains(err.Message, "同一素材库账号") {
			t.Fatalf("multi-scope message: %q", err.Message)
		}
	})

	t.Run("同一素材重复引用去重后仍单 scope 通过", func(t *testing.T) {
		c := newCtx()
		err := ValidateAssetRefs(c, fx.userA, body("asset://"+assetA1, "asset://"+assetA1))
		if err != nil {
			t.Fatalf("dup refs: %v", err)
		}
	})

	t.Run("路径门控：非目标路径不校验", func(t *testing.T) {
		c := newCtx()
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		if ShouldValidateAssetRefs(c, body("asset://"+assetA1)) {
			t.Fatal("chat path should not validate")
		}
		c.Request = httptest.NewRequest(http.MethodGet, "/v1/images/generations", nil)
		if ShouldValidateAssetRefs(c, body("asset://"+assetA1)) {
			t.Fatal("GET should not validate")
		}
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
		if !ShouldValidateAssetRefs(c, body("asset://"+assetA1)) {
			t.Fatal("image generations POST should validate")
		}
	})
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// 修复项 1：总开关关闭时完全不介入——他人/未知 asset:// 不拦，也不写渠道过滤器
// （上线不改变现网行为：asset:// 按存量语义原样透传给上游）。
func TestValidateAssetRefsDisabledPassthrough(t *testing.T) {
	fx := setupActionTest(t)
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.Enabled = false

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)

	body := []byte(`{"image":"asset://never-existed-anywhere"}`)
	if err := ValidateAssetRefs(c, fx.userA, body); err != nil {
		t.Fatalf("disabled library must not block unknown asset refs: %v", err)
	}
	if _, ok := common.GetContextKey(c, constant.ContextKeyArkAssetChannelFilter); ok {
		t.Fatal("disabled library must not install a channel filter")
	}
}

// Seedream 生图不支持素材库：Enabled 时生图路径 asset:// 一律 400（不论属主/白名单），
// 视频路径照旧走属主校验；Enabled=false 生图路径不拦。
func TestValidateAssetRefsImagePathsRejected(t *testing.T) {
	fx := setupActionTest(t)
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.Enabled = true

	imagePaths := []string{
		"/v1/images/generations",
		"/v1/images/edits",
		"/api/v3/images/generations",
		"/pg/images/generations",
		"/pg/images/edits",
	}
	body := []byte(`{"image":"asset://asset-whatever"}`)
	for _, p := range imagePaths {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, p, nil)
		err := ValidateAssetRefs(c, fx.userA, body)
		if err == nil || err.Status != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %+v", p, err)
		}
		if !strings.Contains(err.Message, "Seedream 生图不支持素材引用") {
			t.Fatalf("%s: unexpected message %q", p, err.Message)
		}
	}

	// Enabled=false：生图路径不拦（保持现状透传）。
	settings.Enabled = false
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", nil)
	if err := ValidateAssetRefs(c, fx.userA, body); err != nil {
		t.Fatalf("disabled library must not block image path: %v", err)
	}
}

// A3 回归：JSON 转义不能绕过 asset:// 校验。asset:\/\/x、asset:x、
// asset://x、ASSET://x 解码后都是 asset://x，必须按归属规则处理。
func TestValidateAssetRefsEscapeVariants(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)

	raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "eg", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)
	assetID, _, ae := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/e.png", "Image", "e", model.ArkAssetSourceApi, "", "")
	if ae != nil {
		t.Fatalf("create asset: %s", ae.Code)
	}
	fx.db.Model(&model.ArkAsset{}).Where("user_id = ?", fx.userA).Update("status", model.ArkAssetStatusActive)

	newCtx := func() *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v3/contents/generations/tasks", nil)
		return c
	}

	// 四种转义/大小写变体，本人应通过、他人（userB）必须 400。
	variants := map[string]string{
		"backslash-slash": `{"image":"asset:\/\/` + assetID + `"}`,
		"unicode-slash":   `{"image":"asset:\u002f\u002f` + assetID + `"}`,
		"unicode-a":       `{"image":"\u0061sset://` + assetID + `"}`,
		"uppercase":       `{"image":"ASSET://` + assetID + `"}`,
	}
	for name, body := range variants {
		t.Run("本人-"+name, func(t *testing.T) {
			if err := ValidateAssetRefs(newCtx(), fx.userA, []byte(body)); err != nil {
				t.Fatalf("own asset via %s should pass: %v", name, err)
			}
		})
		t.Run("他人-"+name, func(t *testing.T) {
			err := ValidateAssetRefs(newCtx(), fx.userB, []byte(body))
			if err == nil || err.Status != http.StatusBadRequest {
				t.Fatalf("other's asset via %s must be 400, got %+v", name, err)
			}
		})
	}

	t.Run("非法引用-空ID", func(t *testing.T) {
		err := ValidateAssetRefs(newCtx(), fx.userA, []byte(`{"image":"asset://"}`))
		if err == nil || err.Status != http.StatusBadRequest || !strings.Contains(err.Message, "非法素材引用") {
			t.Fatalf("empty id: %+v", err)
		}
	})
	t.Run("非法JSON-400", func(t *testing.T) {
		err := ValidateAssetRefs(newCtx(), fx.userA, []byte(`{"image":"asset://`+assetID+`"`))
		if err == nil || err.Status != http.StatusBadRequest {
			t.Fatalf("broken json must be 400: %+v", err)
		}
	})
	t.Run("无引用JSON不受影响", func(t *testing.T) {
		if err := ValidateAssetRefs(newCtx(), fx.userA, []byte(`{"prompt":"a cat"}`)); err != nil {
			t.Fatalf("no-ref body: %v", err)
		}
	})
}

// C11：Processing / Failed 素材不能用于生成。
func TestValidateAssetRefsStatusGate(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)
	raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "sg", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)
	procID, _, _ := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/p.png", "Image", "p", model.ArkAssetSourceApi, "", "")
	failID, _, _ := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/f.png", "Image", "f", model.ArkAssetSourceApi, "", "")
	// procID 保持 Processing（新建默认），failID 置 Failed。
	fx.db.Model(&model.ArkAsset{}).Where("upstream_asset_id = ?", failID).Update("status", model.ArkAssetStatusFailed)

	newCtx := func() *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v3/contents/generations/tasks", nil)
		return c
	}
	err := ValidateAssetRefs(newCtx(), fx.userA, []byte(`{"image":"asset://`+procID+`"}`))
	if err == nil || err.Status != http.StatusBadRequest || !strings.Contains(err.Message, "仍在处理中") {
		t.Fatalf("processing: %+v", err)
	}
	err = ValidateAssetRefs(newCtx(), fx.userA, []byte(`{"image":"asset://`+failID+`"}`))
	if err == nil || err.Status != http.StatusBadRequest || !strings.Contains(err.Message, "处理失败") {
		t.Fatalf("failed: %+v", err)
	}
}

// 二进制 multipart 里的 \/、\u 不应触发整包扫描；真正的 asset 引用无论
// 以字面量还是 JSON 转义出现都必须触发。
func TestShouldValidateAssetRefsTrigger(t *testing.T) {
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.Enabled = true

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", nil)

	if ShouldValidateAssetRefs(c, []byte("--b\r\ncontent \\/ \\u binary\r\n")) {
		t.Fatal("binary \\/ \\u must not trigger full-body scan")
	}
	if !ShouldValidateAssetRefs(c, []byte(`{"url":"asset://abc"}`)) {
		t.Fatal("literal asset ref must trigger")
	}
	if !ShouldValidateAssetRefs(c, []byte(`{"url":"asset:\/\/abc"}`)) {
		t.Fatal("escaped asset ref must trigger")
	}
	if !ShouldValidateAssetRefs(c, []byte(`{"url":"ASSET://abc"}`)) {
		t.Fatal("uppercase asset ref must trigger")
	}
	if !ShouldValidateAssetRefs(c, []byte(`{"url":"\u0061sset://abc"}`)) {
		t.Fatal("unicode-escaped scheme must trigger")
	}
}
