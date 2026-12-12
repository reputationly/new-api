package arkassetlib

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// 界云差异：不存在的资源返回 HTTP 404 + ResourceNotFound（非 NotFound.* 前缀）。
// 删除/对账/GC 都必须把它当作「已删除」而不是失败。

func TestDeleteAssetGroupToleratesResourceNotFound(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	env := fx.env(t, fx.userA)

	raw, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "rnf-g", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var res struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &res)

	// 上游先删掉，随后用户的删除请求会吃到 404 ResourceNotFound。
	fx.fake.mu.Lock()
	delete(fx.fake.groups, res.ID)
	fx.fake.notFoundCode = "ResourceNotFound"
	fx.fake.mu.Unlock()

	_, ae = env.DeleteAssetGroup(ctx, map[string]any{"Id": res.ID})
	if ae != nil {
		t.Fatalf("delete with upstream ResourceNotFound must succeed, got %s: %s", ae.Code, ae.Message)
	}
	var count int64
	fx.db.Model(&model.ArkAssetGroup{}).Where("upstream_group_id = ?", res.ID).Count(&count)
	if count != 0 {
		t.Fatal("local row must be soft-deleted")
	}
}

func TestDeleteAssetToleratesResourceNotFound(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	env := fx.env(t, fx.userA)

	raw, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "rnf-g2", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var gres struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &gres)
	craw, ae := env.CreateAsset(ctx, gctx, map[string]any{
		"GroupId": gres.ID, "URL": "https://example.com/a.png", "Name": "a", "AssetType": "Image",
	})
	if ae != nil {
		t.Fatalf("create asset: %s", ae.Code)
	}
	var ares struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(craw, &ares)

	fx.fake.mu.Lock()
	delete(fx.fake.assets, ares.ID)
	fx.fake.notFoundCode = "ResourceNotFound"
	fx.fake.mu.Unlock()

	_, ae = env.DeleteAsset(ctx, map[string]any{"Id": ares.ID})
	if ae != nil {
		t.Fatalf("delete asset with upstream ResourceNotFound must succeed, got %s", ae.Code)
	}
	var count int64
	fx.db.Model(&model.ArkAsset{}).Where("upstream_asset_id = ?", ares.ID).Count(&count)
	if count != 0 {
		t.Fatal("local asset row must be soft-deleted")
	}
}

// 对账（refreshOneAsset）：上游 404 ResourceNotFound → 本地软删 + 按 Failed 退款。
func TestRefreshOneAssetRefundsOnResourceNotFound(t *testing.T) {
	fx := setupActionTest(t)
	// 退款路径写退款日志到 LOG_DB。
	prevLog := model.LOG_DB
	model.LOG_DB = fx.db
	t.Cleanup(func() { model.LOG_DB = prevLog })
	if err := fx.db.AutoMigrate(&model.Log{}); err != nil {
		t.Fatalf("migrate log: %v", err)
	}
	fx.db.Model(&model.User{}).Where("id = ?", fx.userA).Update("quota", 10_000_000_000-80_000_000) // 模拟已扣 80M 待退
	env := fx.env(t, fx.userA)

	row := model.ArkAsset{
		UserId: fx.userA, ScopeHash: env.ScopeHash, UpstreamAssetId: "rnf-refresh",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusProcessing,
		Source: model.ArkAssetSourceApi, ChargedQuota: 80_000_000,
	}
	if err := fx.db.Create(&row).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	// 上游没有这个素材 + 界云风格错误码。
	fx.fake.mu.Lock()
	fx.fake.notFoundCode = "ResourceNotFound"
	fx.fake.mu.Unlock()

	refreshOneAsset(&row)

	var soft, refunded int64
	fx.db.Unscoped().Model(&model.ArkAsset{}).Where("upstream_asset_id = ? AND deleted_at IS NOT NULL", "rnf-refresh").Count(&soft)
	if soft != 1 {
		t.Fatal("upstream-NotFound processing asset must be soft-deleted")
	}
	fx.db.Model(&model.ArkAsset{}).Unscoped().Where("upstream_asset_id = ? AND refunded = ?", "rnf-refresh", true).Count(&refunded)
	if refunded != 1 {
		t.Fatal("must be refunded once")
	}
	var user model.User
	fx.db.First(&user, fx.userA)
	if user.Quota != 10_000_000_000 {
		t.Fatalf("refund must restore wallet quota, got %d", user.Quota)
	}
}

// GC：上游删除返回 ResourceNotFound 时本地照常清理（不视为失败）。
func TestGCAutoAssetToleratesResourceNotFound(t *testing.T) {
	fx := setupActionTest(t)
	env := fx.env(t, fx.userA)
	row := model.ArkAsset{
		UserId: fx.userA, ScopeHash: env.ScopeHash, UpstreamAssetId: "rnf-gc",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusActive,
		Source: model.ArkAssetSourceAuto, LastUsedAt: 1,
	}
	if err := fx.db.Create(&row).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	// 上游素材存在，但删除接口回 404 ResourceNotFound（界云对重复删除/已删资源的口径）。
	fx.fake.mu.Lock()
	fx.fake.assets["rnf-gc"] = map[string]any{"Id": "rnf-gc", "GroupId": "g", "Status": "Active"}
	fx.fake.failActions["DeleteAsset"] = 1
	fx.fake.notFoundCode = "ResourceNotFound"
	fx.fake.mu.Unlock()

	gcOneAutoAsset(&row)

	var count int64
	fx.db.Model(&model.ArkAsset{}).Where("upstream_asset_id = ?", "rnf-gc").Count(&count)
	if count != 0 {
		t.Fatal("GC must clean up locally when upstream delete returns ResourceNotFound")
	}
}

// 界云差异：ListAssetGroups 忽略 Filter.GroupIds 返回全量（且分页口径不同）。
// 用户的组必须全部出现（批量命中或逐个补详情），顺序按本地分页，不误删、不混入非本人组。
func TestListAssetGroupsUpstreamIgnoresGroupIds(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)

	ids := []string{}
	for _, name := range []string{"ig-1", "ig-2", "ig-3"} {
		raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{"Name": name, "GroupType": model.ArkAssetGroupTypeAIGC})
		if ae != nil {
			t.Fatalf("create %s: %s", name, ae.Code)
		}
		var res struct {
			ID string `json:"Id"`
		}
		_ = common.Unmarshal(raw, &res)
		ids = append(ids, res.ID)
	}
	// 上游还有一个不属于 alice 的组（同一账号下别的用户/存量）。
	fx.fake.mu.Lock()
	fx.fake.groups["foreign-grp"] = map[string]any{"Id": "foreign-grp", "Name": "not-alice", "GroupType": model.ArkAssetGroupTypeAIGC}
	// 界云模式：忽略 GroupIds + 每次只回第一个。
	fx.fake.ignoreGroupIdsFilter = true
	fx.fake.listGroupsCap = 1
	fx.fake.mu.Unlock()

	out, ae := envA.ListAssetGroups(ctx, map[string]any{
		"Filter": map[string]any{"GroupType": model.ArkAssetGroupTypeAIGC}, "PageNumber": 1, "PageSize": 20,
	})
	if ae != nil {
		t.Fatalf("list: %s", ae.Code)
	}
	var parsed struct {
		Items []map[string]any `json:"Items"`
	}
	_ = common.Unmarshal(out, &parsed)
	got := []string{}
	for _, it := range parsed.Items {
		id, _ := it["Id"].(string)
		got = append(got, id)
		if id == "foreign-grp" {
			t.Fatal("foreign group must never appear in user's list")
		}
	}
	if len(got) != 3 {
		t.Fatalf("all 3 alice groups must appear (backfilled), got %v", got)
	}
	// 顺序按本地分页（created 顺序 ig-1/2/3 对应 ids 顺序）。
	for i, id := range ids {
		if got[i] != id {
			t.Fatalf("order must follow local pagination: got %v want prefix %v", got, ids)
		}
	}
	// 不得误删：本地行都还在。
	var count int64
	fx.db.Model(&model.ArkAssetGroup{}).Where("user_id = ?", fx.userA).Count(&count)
	if count != 3 {
		t.Fatalf("no group may be soft-deleted, count=%d", count)
	}
}

// 其它错误（非 NotFound，如限流/5xx）时：组用本地行字段兜底出现在列表里，且不软删。
func TestListAssetGroupsProbeErrorFallsBackToLocalRow(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)

	raw, ae := envA.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "fallback-g", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create: %s", ae.Code)
	}
	var res struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &res)

	// 批量列表藏掉 + GetAssetGroup 注入限流错误（非 NotFound）。
	fx.fake.mu.Lock()
	fx.fake.dropGroupsFromList = map[string]bool{res.ID: true}
	fx.fake.injectErr = map[string]struct {
		code   string
		status int
		remain int
	}{"GetAssetGroup": {"RequestLimitExceeded", 429, 99}}
	fx.fake.mu.Unlock()

	out, ae := envA.ListAssetGroups(ctx, map[string]any{
		"Filter": map[string]any{"GroupType": model.ArkAssetGroupTypeAIGC}, "PageNumber": 1, "PageSize": 20,
	})
	if ae != nil {
		t.Fatalf("list: %s", ae.Code)
	}
	var parsed struct {
		Items []map[string]any `json:"Items"`
	}
	_ = common.Unmarshal(out, &parsed)
	found := false
	for _, it := range parsed.Items {
		if it["Id"] == res.ID {
			found = true
			if it["Name"] != "fallback-g" {
				t.Fatalf("fallback item must use local row fields, got name %v", it["Name"])
			}
			if it["ProjectName"] != "default" {
				t.Fatalf("fallback ProjectName must be default, got %v", it["ProjectName"])
			}
		}
	}
	if !found {
		t.Fatal("group must appear via local-row fallback when probe hits non-NotFound error")
	}
	var count int64
	fx.db.Model(&model.ArkAssetGroup{}).Where("upstream_group_id = ?", res.ID).Count(&count)
	if count != 1 {
		t.Fatal("non-NotFound probe error must never soft-delete")
	}
}
