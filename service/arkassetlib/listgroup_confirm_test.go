package arkassetlib

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// 修复项 5：ListAssetGroups 上游列表缺失的组先 GetAssetGroup 确认——NotFound 才软删
// （连同组内素材），其他情况保留本地行。

func TestListAssetGroupsMissingKeepsRowWhenGetSucceeds(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	env := fx.env(t, fx.userA)

	raw, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "confirm-g", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var res struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &res)

	// 上游列表里把它藏起来（GetAssetGroup 仍能查到）→ 本地行必须保留。
	fx.fake.mu.Lock()
	fx.fake.dropGroupsFromList = map[string]bool{res.ID: true}
	fx.fake.mu.Unlock()

	out, ae := env.ListAssetGroups(ctx, map[string]any{
		"Filter": map[string]any{"GroupType": model.ArkAssetGroupTypeAIGC}, "PageNumber": 1, "PageSize": 20,
	})
	if ae != nil {
		t.Fatalf("list: %s", ae.Code)
	}
	// 新行为：批量列表未命中时逐个 GetAssetGroup 补详情——拿到就用它，
	// 组必须出现在本页结果里，而不是被跳过。
	var parsed struct {
		Items []any `json:"Items"`
	}
	_ = common.Unmarshal(out, &parsed)
	found := false
	for _, it := range parsed.Items {
		if m, ok := it.(map[string]any); ok && m["Id"] == res.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("group missing from batch list must be backfilled via GetAssetGroup")
	}
	var count int64
	fx.db.Model(&model.ArkAssetGroup{}).Where("upstream_group_id = ?", res.ID).Count(&count)
	if count != 1 {
		t.Fatal("group row must be kept when GetAssetGroup still finds it upstream")
	}
}

func TestListAssetGroupsMissingSoftDeletesOnNotFound(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	env := fx.env(t, fx.userA)

	raw, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "gone-g", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var res struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &res)
	// 组内一个素材（带缓存键，软删组必须连带清理）。
	fx.db.Create(&model.ArkAsset{
		UserId: fx.userA, ScopeHash: env.ScopeHash, UpstreamAssetId: "gone-a1",
		UpstreamGroupId: res.ID, AssetType: "Image", Status: model.ArkAssetStatusActive,
		Source: model.ArkAssetSourceAuto, CacheKey: "ck-gone",
	})

	// 上游彻底删掉该组（GetAssetGroup 也 NotFound）。
	fx.fake.mu.Lock()
	delete(fx.fake.groups, res.ID)
	fx.fake.mu.Unlock()

	_, ae = env.ListAssetGroups(ctx, map[string]any{
		"Filter": map[string]any{"GroupType": model.ArkAssetGroupTypeAIGC}, "PageNumber": 1, "PageSize": 20,
	})
	if ae != nil {
		t.Fatalf("list: %s", ae.Code)
	}
	var gcount, acount int64
	fx.db.Model(&model.ArkAssetGroup{}).Where("upstream_group_id = ?", res.ID).Count(&gcount)
	fx.db.Model(&model.ArkAsset{}).Where("upstream_asset_id = ?", "gone-a1").Count(&acount)
	if gcount != 0 {
		t.Fatal("NotFound-confirmed group must be soft-deleted")
	}
	if acount != 0 {
		t.Fatal("group's assets must be soft-deleted with it")
	}
	// 软删行还在（Unscoped 可见）——是真软删不是硬删。
	fx.db.Unscoped().Model(&model.ArkAssetGroup{}).Where("upstream_group_id = ? AND deleted_at IS NOT NULL", res.ID).Count(&gcount)
	if gcount != 1 {
		t.Fatal("group must be soft-deleted, not hard-deleted")
	}
}
