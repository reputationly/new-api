package arkassetlib

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// §15-4 计费：单价 0.1、分组倍率 0.8、入库 3 张 → 每张 0.08 元等值 quota（共 0.24 元），
// 3 条消费日志；1 张 Failed → 退款恰好 1 次；单价 0 → 无日志无扣费；真人认证首绑扣费。
func TestBillingCreateAndRefund(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()

	// 日志写 LOG_DB。
	prevLog := model.LOG_DB
	model.LOG_DB = fx.db
	t.Cleanup(func() { model.LOG_DB = prevLog })
	if err := fx.db.AutoMigrate(&model.Log{}); err != nil {
		t.Fatalf("migrate log: %v", err)
	}

	// 分组倍率 0.8。
	ratio_setting.GetGroupRatioSetting().GroupRatio.Set("default", 0.8)
	t.Cleanup(func() { ratio_setting.GetGroupRatioSetting().GroupRatio.Set("default", 1) })

	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.CreateAssetPrice = 0.1
	settings.LivenessPrice = 0
	settings.DefaultQuota.MaxGroups = 100
	settings.DefaultQuota.MaxAssets = 100
	settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}

	// 用户钱包充足。
	fx.db.Model(&model.User{}).Where("id = ?", fx.userA).Update("quota", 10_000_000_000)

	// 每张：round(0.1 × 1e9 × 0.8) = 80,000,000 quota。
	const perAsset = 80_000_000

	env := fx.env(t, fx.userA)
	raw, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "bill", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)

	assetIDs := make([]string, 0, 3)
	for i, name := range []string{"b1", "b2", "b3"} {
		_ = i
		id, _, ae := env.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/"+name+".png", "Image", name, model.ArkAssetSourceApi, "", "")
		if ae != nil {
			t.Fatalf("create %s: %s %s", name, ae.Code, ae.Message)
		}
		assetIDs = append(assetIDs, id)
	}

	// 钱包扣了 3 × 80M。
	var user model.User
	fx.db.First(&user, fx.userA)
	if want := int64(10_000_000_000 - 3*perAsset); user.Quota != int(want) {
		t.Fatalf("wallet quota = %d, want %d (charged 3×%d)", user.Quota, want, perAsset)
	}
	// 3 条消费日志。
	var consumeCount int64
	fx.db.Model(&model.Log{}).Where("user_id = ? AND model_name = ? AND type = ?", fx.userA, "ark-asset-create", model.LogTypeConsume).Count(&consumeCount)
	if consumeCount != 3 {
		t.Fatalf("consume logs = %d, want 3", consumeCount)
	}

	// 一张 Failed → 退款恰好一次（重复刷新不重复退）。
	failID := assetIDs[0]
	fx.fake.mu.Lock()
	fx.fake.assets[failID]["Status"] = model.ArkAssetStatusFailed
	fx.fake.mu.Unlock()
	if _, ae := env.GetAsset(ctx, map[string]any{"Id": failID}); ae != nil {
		t.Fatalf("get asset: %s", ae.Code)
	}
	// 再刷两次（模拟对账重复扫描）。
	env.GetAsset(ctx, map[string]any{"Id": failID})
	var row model.ArkAsset
	fx.db.Where("upstream_asset_id = ?", failID).First(&row)
	if done, err := RefundAsset(&row); err != nil || done {
		t.Fatalf("second refund should be no-op, done=%v err=%v", done, err)
	}

	var refundCount int64
	fx.db.Model(&model.Log{}).Where("user_id = ? AND type = ? AND model_name = ?", fx.userA, model.LogTypeRefund, "ark-asset-create").Count(&refundCount)
	if refundCount != 1 {
		t.Fatalf("refund logs = %d, want exactly 1", refundCount)
	}
	// 净扣 2 张的钱。
	fx.db.First(&user, fx.userA)
	if want := int64(10_000_000_000 - 2*perAsset); user.Quota != int(want) {
		t.Fatalf("wallet after refund = %d, want %d", user.Quota, want)
	}
}

// §15-4 续：单价 0 → 无日志无扣费。
func TestBillingZeroPrice(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	prevLog := model.LOG_DB
	model.LOG_DB = fx.db
	t.Cleanup(func() { model.LOG_DB = prevLog })
	fx.db.AutoMigrate(&model.Log{})

	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.CreateAssetPrice = 0
	settings.DefaultQuota.MaxGroups = 100
	settings.DefaultQuota.MaxAssets = 100
	settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}

	fx.db.Model(&model.User{}).Where("id = ?", fx.userA).Update("quota", 1_000_000_000)

	env := fx.env(t, fx.userA)
	raw, _ := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "free", "GroupType": model.ArkAssetGroupTypeAIGC})
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)
	if _, _, ae := env.CreateAssetCore(ctx, gctx, gres.ID, "https://example.com/f.png", "Image", "f", model.ArkAssetSourceApi, "", ""); ae != nil {
		t.Fatalf("create: %s", ae.Code)
	}
	var user model.User
	fx.db.First(&user, fx.userA)
	if user.Quota != 1_000_000_000 {
		t.Fatalf("zero price must not charge, quota = %d", user.Quota)
	}
	var count int64
	fx.db.Model(&model.Log{}).Where("user_id = ? AND model_name = ?", fx.userA, "ark-asset-create").Count(&count)
	if count != 0 {
		t.Fatalf("zero price must not log, got %d", count)
	}
}

// §15-4 续：真人认证首次绑定扣费、重复查询不重复扣。
func TestBillingLivenessFirstBind(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	prevLog := model.LOG_DB
	model.LOG_DB = fx.db
	t.Cleanup(func() { model.LOG_DB = prevLog })
	fx.db.AutoMigrate(&model.Log{})

	ratio_setting.GetGroupRatioSetting().GroupRatio.Set("default", 0.8)
	t.Cleanup(func() { ratio_setting.GetGroupRatioSetting().GroupRatio.Set("default", 1) })

	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.CreateAssetPrice = 0
	settings.LivenessPrice = 0.2
	settings.DefaultQuota.MaxGroups = 100
	settings.DefaultQuota.LivenessPerDay = 10
	settings.GroupQuotas = map[string]system_setting.ArkAssetQuota{}

	fx.db.Model(&model.User{}).Where("id = ?", fx.userA).Update("quota", 1_000_000_000)

	// 上游认证结果返回绑定组。
	fx.fake.livenessResult = map[string]any{"Status": "Success", "GroupId": "liveness-grp-1"}

	env := fx.env(t, fx.userA)
	raw, ae := env.CreateVisualValidateSession(ctx, map[string]any{})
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

	// 每次：round(0.2 × 1e9 × 0.8) = 160,000,000 quota。
	const livenessFee = 160_000_000

	if _, ae := env.GetVisualValidateResult(ctx, gctx, map[string]any{"BytedToken": sres.BytedToken}); ae != nil {
		t.Fatalf("first bind: %s %s", ae.Code, ae.Message)
	}
	var user model.User
	fx.db.First(&user, fx.userA)
	if want := 1_000_000_000 - livenessFee; user.Quota != want {
		t.Fatalf("after first bind quota = %d, want %d", user.Quota, want)
	}
	// 重复查询不重复扣。
	if _, ae := env.GetVisualValidateResult(ctx, gctx, map[string]any{"BytedToken": sres.BytedToken}); ae != nil {
		t.Fatalf("second query: %s", ae.Code)
	}
	fx.db.First(&user, fx.userA)
	if want := 1_000_000_000 - livenessFee; user.Quota != want {
		t.Fatalf("repeat query charged again, quota = %d", user.Quota)
	}
	var count int64
	fx.db.Model(&model.Log{}).Where("user_id = ? AND model_name = ?", fx.userA, "ark-liveness").Count(&count)
	if count != 1 {
		t.Fatalf("liveness logs = %d, want 1", count)
	}
}
