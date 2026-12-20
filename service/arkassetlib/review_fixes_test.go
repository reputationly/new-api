package arkassetlib

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/service/mediastore"
	"github.com/QuantumNous/new-api/service/moderation"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// C12：truncateStr 按 rune 截断，多字节字符不断裂。
func TestTruncateStrRuneSafe(t *testing.T) {
	in := "一二三四五六七八九十"
	if got := truncateStr(in, 5); got != "一二三四五" {
		t.Fatalf("rune truncate: %q", got)
	}
	if truncateStr("abc", 10) != "abc" {
		t.Fatal("short string unchanged")
	}
	// 长 ASCII 串被截到 n 字节内结果仍合法。
	long := make([]byte, 0, 300)
	for i := 0; i < 300; i++ {
		long = append(long, 'x')
	}
	if got := truncateStr(string(long)+"啊", 255); len(got) > 255*4 || got == "" {
		t.Fatal("ascii truncate sanity")
	}
}

// C15：upsert 遇到他人（含软删）行返回冲突，不改写归属；legacy（user_id=0）可被接管。
func TestUpsertConflictOtherUser(t *testing.T) {
	fx := setupActionTest(t)
	mk := func(uid int, scope, gid, source, name string) *model.ArkAssetGroup {
		return &model.ArkAssetGroup{
			UserId: uid, ScopeHash: scope, UpstreamGroupId: gid,
			GroupType: model.ArkAssetGroupTypeAIGC, Source: source, Name: name,
		}
	}
	if err := upsertLocalGroup(mk(fx.userA, "scope-c15", "group-c15", model.ArkAssetSourceApi, "a")); err != nil {
		t.Fatalf("first insert: %v", err)
	}
	if err := upsertLocalGroup(mk(fx.userB, "scope-c15", "group-c15", model.ArkAssetSourceApi, "b")); err != ErrUpsertConflict {
		t.Fatalf("expected conflict, got %v", err)
	}
	// 归属未被改写。
	var row model.ArkAssetGroup
	fx.db.Where("scope_hash = ? AND upstream_group_id = ?", "scope-c15", "group-c15").First(&row)
	if row.UserId != fx.userA {
		t.Fatalf("ownership rewritten! user_id=%d", row.UserId)
	}
	if err := upsertLocalGroup(mk(fx.userA, "scope-c15", "group-c15", model.ArkAssetSourceApi, "a2")); err != nil {
		t.Fatalf("same-owner upsert: %v", err)
	}
	if err := upsertLocalGroup(mk(0, "scope-c15b", "group-c15b", model.ArkAssetSourceLegacy, "leg")); err != nil {
		t.Fatalf("legacy insert: %v", err)
	}
	if err := upsertLocalGroup(mk(fx.userA, "scope-c15b", "group-c15b", model.ArkAssetSourceApi, "took")); err != nil {
		t.Fatalf("legacy takeover should pass: %v", err)
	}

	// 素材行同样冲突。
	a1 := &model.ArkAsset{
		UserId: fx.userA, ScopeHash: "scope-c15", UpstreamAssetId: "asset-c15",
		UpstreamGroupId: "group-c15", AssetType: "Image", Status: model.ArkAssetStatusActive,
		Source: model.ArkAssetSourceApi, Name: "x",
	}
	if err := upsertLocalAssetRow(a1); err != nil {
		t.Fatalf("asset insert: %v", err)
	}
	a2 := &model.ArkAsset{
		UserId: fx.userB, ScopeHash: "scope-c15", UpstreamAssetId: "asset-c15",
		UpstreamGroupId: "group-c15", AssetType: "Image", Status: model.ArkAssetStatusActive,
		Source: model.ArkAssetSourceApi, Name: "y",
	}
	if err := upsertLocalAssetRow(a2); err != ErrUpsertConflict {
		t.Fatalf("asset conflict expected, got %v", err)
	}
}

// uploadStubs 打桩存储接缝并登记还原。
func uploadStubs(t *testing.T) (persistCalls *int, deleteCalls *int) {
	p, d := 0, 0
	oldPersist, oldSign, oldDelete, oldAvail := uploadPersist, uploadSign, uploadDelete, uploadAvailable
	uploadAvailable = func() bool { return true }
	uploadPersist = func(ctx context.Context, key string, data []byte) error { p++; return nil }
	uploadSign = func(ctx context.Context, key string, opts ...mediastore.SignOption) (string, error) {
		return "https://signed.example.com/x.png", nil
	}
	uploadDelete = func(key string) { d++ }
	t.Cleanup(func() {
		uploadPersist, uploadSign, uploadDelete, uploadAvailable = oldPersist, oldSign, oldDelete, oldAvail
	})
	return &p, &d
}

// B8：配额满时 precheck 拦截——persist 桩不被调用。
func TestUploadPrecheckSkipsPersist(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.DefaultQuota.MaxGroups = 100
	settings.DefaultQuota.MaxAssets = 1
	settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}

	persistCalls, _ := uploadStubs(t)

	envA := fx.env(t, fx.userA)
	raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "upg", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)
	// 先占满配额：URL 入库 1 个（source=api 计入用量）。
	if _, _, ae := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/fill.png", "Image", "fill", model.ArkAssetSourceApi, "", ""); ae != nil {
		t.Fatalf("fill quota: %s %s", ae.Code, ae.Message)
	}
	// 配额已满：上传必须在落盘前被拦。
	res := envA.processOneUpload(ctx, gctx, gres.ID, "", NewUploadedFile("a.png", tinyPNG()))
	if res.Code != CodeQuotaExceededAsset {
		t.Fatalf("expected quota error, got %s %s", res.Code, res.Message)
	}
	if *persistCalls != 0 {
		t.Fatalf("persist must not be called when precheck fails, got %d", *persistCalls)
	}
}

// B8：入库失败（上游 CreateAsset 报错）→ delete 桩被调用，对象不孤儿。
func TestUploadCleanupOnCreateFailure(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.DefaultQuota.MaxGroups = 100
	settings.DefaultQuota.MaxAssets = 100
	settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}

	persistCalls, deleteCalls := uploadStubs(t)

	envA := fx.env(t, fx.userA)
	raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "upg2", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)
	// CreateAsset 注入错误。
	fx.fake.mu.Lock()
	if fx.fake.injectErr == nil {
		fx.fake.injectErr = map[string]struct {
			code   string
			status int
			remain int
		}{}
	}
	fx.fake.injectErr["CreateAsset"] = struct {
		code   string
		status int
		remain int
	}{code: "InternalServiceError", status: 500, remain: 5}
	fx.fake.mu.Unlock()

	res := envA.processOneUpload(ctx, gctx, gres.ID, "", NewUploadedFile("b.png", tinyPNG()))
	if res.Code == "" {
		t.Fatal("expected failure")
	}
	if *persistCalls != 1 {
		t.Fatalf("persist should run once, got %d", *persistCalls)
	}
	if *deleteCalls != 1 {
		t.Fatalf("delete must run once after create failure, got %d", *deleteCalls)
	}
}

// tinyPNG 合法小 png（300x300 纯黑），满足尺寸校验。
func tinyPNG() []byte {
	// 用 image/png 现编码一张 300x300——避免内嵌 base64 难审计。
	return encodeTestPNG(300, 300)
}

// 审核（lead 补充项）：MediaActive 假 → 不调用审核；拦截 → 不调上游、不扣费、上传清对象；通过 → 正常入库。
func TestCreateModeration(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.DefaultQuota.MaxGroups = 100
	settings.DefaultQuota.MaxAssets = 100
	settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}

	oldActive, oldMod := assetMediaActiveFn, assetModerateMediaFn
	defer func() { assetMediaActiveFn, assetModerateMediaFn = oldActive, oldMod }()

	envA := fx.env(t, fx.userA)
	raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "modg", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)

	// 1) inactive：审核函数不应被调用。
	called := 0
	assetMediaActiveFn = func(group, modelName string, _ ...int) bool { return false }
	assetModerateMediaFn = func(ctx context.Context, req *moderation.Request, items []moderation.MediaItem) *moderation.MediaResult {
		called++
		return &moderation.MediaResult{}
	}
	if _, _, ae := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/m1.png", "Image", "m1", model.ArkAssetSourceApi, "", ""); ae != nil {
		t.Fatalf("inactive create: %s %s", ae.Code, ae.Message)
	}
	if called != 0 {
		t.Fatalf("moderation must not run when inactive, called %d", called)
	}

	// 2) 拦截：不调上游、返回 ContentModerationBlocked。
	assetMediaActiveFn = func(group, modelName string, _ ...int) bool { return true }
	assetModerateMediaFn = func(ctx context.Context, req *moderation.Request, items []moderation.MediaItem) *moderation.MediaResult {
		called++
		return &moderation.MediaResult{
			Result:      moderation.Result{Action: moderation.ActionBlock, Blocked: true},
			BlockedItem: "URL",
		}
	}
	before := len(fx.fake.upstreamBodies())
	_, _, ae = envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/bad.png", "Image", "bad", model.ArkAssetSourceApi, "", "")
	if ae == nil || ae.Code != "ContentModerationBlocked" || ae.Status != 400 {
		t.Fatalf("blocked create: %+v", ae)
	}
	after := len(fx.fake.upstreamBodies())
	if after != before {
		t.Fatalf("upstream must not be called when blocked (%d → %d)", before, after)
	}

	// 3) 上传路径：审核拦截 → OBS 对象被删除。
	persistCalls, deleteCalls := uploadStubs(t)
	res := envA.processOneUpload(ctx, gctx, gres.ID, "", NewUploadedFile("c.png", tinyPNG()))
	if res.Code != "ContentModerationBlocked" {
		t.Fatalf("upload blocked: %s %s", res.Code, res.Message)
	}
	if *persistCalls != 1 || *deleteCalls != 1 {
		t.Fatalf("persist=%d delete=%d, want 1/1", *persistCalls, *deleteCalls)
	}

	// 4) 通过：正常入库。
	assetModerateMediaFn = func(ctx context.Context, req *moderation.Request, items []moderation.MediaItem) *moderation.MediaResult {
		return &moderation.MediaResult{Result: moderation.Result{Action: moderation.ActionPass}}
	}
	if _, _, ae := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/ok.png", "Image", "ok", model.ArkAssetSourceApi, "", ""); ae != nil {
		t.Fatalf("pass create: %s %s", ae.Code, ae.Message)
	}

	// 5) 音频不送审：ModerateMedia 没有音频判定链，送进去会被当图片解码失败，
	// blocking 下变成 fail-close。与 relay 输入审核的 MediaItemsFromFiles 同口径。
	audioCalled := 0
	assetModerateMediaFn = func(ctx context.Context, req *moderation.Request, items []moderation.MediaItem) *moderation.MediaResult {
		audioCalled++
		return &moderation.MediaResult{Result: moderation.Result{Action: moderation.ActionPass}}
	}
	if _, _, ae := envA.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/a.mp3", "Audio", "a", model.ArkAssetSourceApi, "", ""); ae != nil {
		t.Fatalf("audio create: %s %s", ae.Code, ae.Message)
	}
	if audioCalled != 0 {
		t.Fatalf("audio must not be sent to image moderation, called %d", audioCalled)
	}
}

// B7：创建超过 24h 的 Processing 素材被标记 ProcessingTimeout 并退款。
func TestProcessingTimeoutRefund(t *testing.T) {
	fx := setupActionTest(t)
	prevLog := model.LOG_DB
	model.LOG_DB = fx.db
	t.Cleanup(func() { model.LOG_DB = prevLog })
	if err := fx.db.AutoMigrate(&model.Log{}); err != nil {
		t.Fatalf("migrate log: %v", err)
	}
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.CreateAssetPrice = 0.1
	fx.db.Model(&model.User{}).Where("id = ?", fx.userA).Update("quota", 10_000_000_000)

	// 直接落一行：25h 前创建、Processing、已扣费。
	row := model.ArkAsset{
		UserId: fx.userA, ScopeHash: "scope-tt", UpstreamAssetId: "asset-stuck",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusProcessing,
		Source: model.ArkAssetSourceApi, Name: "stuck",
		ChargedQuota: 100, ChargedCredit: 0, ChargedTokenId: 0,
	}
	if err := fx.db.Create(&row).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	past := timeNowUnix() - 25*3600
	fx.db.Model(&model.ArkAsset{}).Where("id = ?", row.Id).Update("created_at", past)

	oldStuck := stuckAssetStatus
	stuckAssetStatus = func(scopeHash, upstreamID string) (*arkasset.Asset, error) {
		return &arkasset.Asset{Status: model.ArkAssetStatusProcessing}, nil
	}
	t.Cleanup(func() { stuckAssetStatus = oldStuck })

	refreshProcessingAssets()

	var after model.ArkAsset
	fx.db.Where("id = ?", row.Id).First(&after)
	if after.Status != model.ArkAssetStatusFailed || after.FailCode != "ProcessingTimeout" {
		t.Fatalf("status=%s fail_code=%s", after.Status, after.FailCode)
	}
	if !after.Refunded {
		t.Fatal("refund flag expected")
	}
}

// 超时兜底必须先向上游确认：上游已 Active 的素材不能被标失败并退款，
// 否则之后被 ListAssets 刷新回 Active 就变成免费素材。
func TestProcessingTimeoutKeepsActive(t *testing.T) {
	fx := setupActionTest(t)
	prevLog := model.LOG_DB
	model.LOG_DB = fx.db
	t.Cleanup(func() { model.LOG_DB = prevLog })
	if err := fx.db.AutoMigrate(&model.Log{}); err != nil {
		t.Fatalf("migrate log: %v", err)
	}
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.CreateAssetPrice = 0.1
	fx.db.Model(&model.User{}).Where("id = ?", fx.userA).Update("quota", 10_000_000_000)

	row := model.ArkAsset{
		UserId: fx.userA, ScopeHash: "scope-active", UpstreamAssetId: "asset-active",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusProcessing,
		Source: model.ArkAssetSourceApi, Name: "active",
		ChargedQuota: 100,
	}
	if err := fx.db.Create(&row).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}
	fx.db.Model(&model.ArkAsset{}).Where("id = ?", row.Id).Update("created_at", timeNowUnix()-25*3600)

	oldStuck := stuckAssetStatus
	stuckAssetStatus = func(scopeHash, upstreamID string) (*arkasset.Asset, error) {
		return &arkasset.Asset{Status: model.ArkAssetStatusActive}, nil
	}
	t.Cleanup(func() { stuckAssetStatus = oldStuck })

	refreshProcessingAssets()

	var after model.ArkAsset
	fx.db.Where("id = ?", row.Id).First(&after)
	if after.Status != model.ArkAssetStatusActive || after.Refunded {
		t.Fatalf("active asset must not be failed/refunded: status=%s refunded=%v", after.Status, after.Refunded)
	}
}

// 退款失败后必须有扫描重试：否则 RefundAsset 把 refunded 放回 false 后无人再碰这笔钱。
func TestRetryFailedRefunds(t *testing.T) {
	fx := setupActionTest(t)
	prevLog := model.LOG_DB
	model.LOG_DB = fx.db
	t.Cleanup(func() { model.LOG_DB = prevLog })
	if err := fx.db.AutoMigrate(&model.Log{}); err != nil {
		t.Fatalf("migrate log: %v", err)
	}
	fx.db.Model(&model.User{}).Where("id = ?", fx.userA).Update("quota", 0)

	row := model.ArkAsset{
		UserId: fx.userA, ScopeHash: "scope-refund", UpstreamAssetId: "asset-refund",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusFailed,
		Source: model.ArkAssetSourceApi, Name: "refund",
		ChargedQuota: 100,
	}
	if err := fx.db.Create(&row).Error; err != nil {
		t.Fatalf("insert: %v", err)
	}

	retryFailedRefunds()

	var after model.ArkAsset
	fx.db.Where("id = ?", row.Id).First(&after)
	if !after.Refunded {
		t.Fatal("refund flag expected after retry")
	}
	var user model.User
	fx.db.Where("id = ?", fx.userA).First(&user)
	if user.Quota != 100 {
		t.Fatalf("user quota = %d, want 100 (refunded)", user.Quota)
	}

	// 第二轮不能再退一次。
	retryFailedRefunds()
	fx.db.Where("id = ?", fx.userA).First(&user)
	if user.Quota != 100 {
		t.Fatalf("double refund: user quota = %d, want 100", user.Quota)
	}
}

func timeNowUnix() int64 { return common.GetTimestamp() }

// B6：真人认证并发绑定只扣一次费。
func TestLivenessConcurrentChargeOnce(t *testing.T) {
	fx := setupActionTest(t)
	prevLog := model.LOG_DB
	model.LOG_DB = fx.db
	t.Cleanup(func() { model.LOG_DB = prevLog })
	if err := fx.db.AutoMigrate(&model.Log{}); err != nil {
		t.Fatalf("migrate log: %v", err)
	}
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.LivenessEnabled = true
	settings.LivenessPrice = 0.5
	settings.DefaultQuota.MaxGroups = 100
	settings.DefaultQuota.LivenessPerDay = 100
	settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}
	fx.db.Model(&model.User{}).Where("id = ?", fx.userA).Update("quota", 10_000_000_000)

	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)
	// 建会话。
	raw, ae := envA.CreateVisualValidateSession(ctx, map[string]any{})
	if ae != nil {
		t.Fatalf("create session: %s %s", ae.Code, ae.Message)
	}
	var sres struct {
		BytedToken string `json:"BytedToken"`
	}
	_ = common.Unmarshal(raw, &sres)
	if sres.BytedToken == "" {
		t.Fatal("no token")
	}
	// 伪造认证通过：GetVisualValidateResult 返回 GroupId。
	fx.fake.mu.Lock()
	fx.fake.livenessResult = map[string]any{"GroupId": "liveness-grp-1", "Status": "Success"}
	fx.fake.mu.Unlock()

	// 两个 goroutine 同时绑定。
	var wg sync.WaitGroup
	errs := make([]*ActionError, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = envA.GetVisualValidateResult(ctx, gctx, map[string]any{"BytedToken": sres.BytedToken})
		}(i)
	}
	wg.Wait()
	// 至少一个成功；两条消费日志里的扣费只能出现一次。
	var chargeCount int64
	fx.db.Model(&model.Log{}).Where("user_id = ? AND model_name = ? AND type = ?", fx.userA, "ark-liveness", model.LogTypeConsume).Count(&chargeCount)
	if chargeCount != 1 {
		t.Fatalf("liveness charge logs = %d, want exactly 1 (errs: %v %v)", chargeCount, errs[0], errs[1])
	}
}

// encodeTestPNG 生成 w×h 的黑色 PNG。
func encodeTestPNG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}
