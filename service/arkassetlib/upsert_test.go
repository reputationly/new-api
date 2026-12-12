package arkassetlib

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// 修复项 3：软删行不占组合唯一索引——删除后同 (scope, upstream id) 再登记能恢复；
// 他人软删行在真人认证绑定里仍算冲突 409。

func TestUpsertLocalGroupRestoresSoftDeleted(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	env := fx.env(t, fx.userA)

	raw, ae := env.CreateAssetGroup(ctx, gctx, map[string]any{"Name": "ups", "GroupType": model.ArkAssetGroupTypeAIGC})
	if ae != nil {
		t.Fatalf("create group: %s", ae.Code)
	}
	var res struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &res)

	// 软删本地行（模拟用户删除），再同 ID 登记——必须恢复而不是撞唯一键。
	var row model.ArkAssetGroup
	if err := fx.db.Where("upstream_group_id = ?", res.ID).First(&row).Error; err != nil {
		t.Fatalf("local row: %v", err)
	}
	fx.db.Delete(&model.ArkAssetGroup{}, row.Id)

	restore := model.ArkAssetGroup{
		UserId: fx.userA, ScopeHash: env.ScopeHash, UpstreamGroupId: res.ID,
		GroupType: model.ArkAssetGroupTypeAIGC, Source: model.ArkAssetSourceAuto, Name: "ups-restored",
	}
	if err := upsertLocalGroup(&restore); err != nil {
		t.Fatalf("upsert should restore, got: %v", err)
	}
	var got model.ArkAssetGroup
	if err := fx.db.Where("upstream_group_id = ?", res.ID).First(&got).Error; err != nil {
		t.Fatalf("restored row must be visible without Unscoped: %v", err)
	}
	if got.Name != "ups-restored" || got.Source != model.ArkAssetSourceAuto {
		t.Fatalf("restored row must carry new fields, got %+v", got)
	}
	var count int64
	fx.db.Unscoped().Model(&model.ArkAssetGroup{}).Where("upstream_group_id = ?", res.ID).Count(&count)
	if count != 1 {
		t.Fatalf("must not duplicate rows, count=%d", count)
	}
}

func TestUpsertLocalAssetRestoresSoftDeleted(t *testing.T) {
	fx := setupActionTest(t)
	env := fx.env(t, fx.userA)
	row := model.ArkAsset{
		UserId: fx.userA, ScopeHash: env.ScopeHash, UpstreamAssetId: "up-a1",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusActive,
		Source: model.ArkAssetSourceApi, Name: "orig", ChargedQuota: 100, Refunded: true,
	}
	if err := fx.db.Create(&row).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	fx.db.Delete(&model.ArkAsset{}, row.Id)

	restore := model.ArkAsset{
		UserId: fx.userA, ScopeHash: env.ScopeHash, UpstreamAssetId: "up-a1",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusProcessing,
		Source: model.ArkAssetSourceUpload, Name: "re-ingested",
	}
	if err := upsertLocalAssetRow(&restore); err != nil {
		t.Fatalf("upsert asset should restore: %v", err)
	}
	var count int64
	fx.db.Model(&model.ArkAsset{}).Where("upstream_asset_id = ? AND name = ?", "up-a1", "re-ingested").Count(&count)
	if count != 1 {
		t.Fatalf("restored asset not visible, count=%d", count)
	}
	// 恢复路径必须回填主键：调用方随后按 row.Id 写扣费字段，Id 为 0 会让那次写入落空、
	// 失败时退不了款。旧行残留的扣费也不能带进新行。
	if restore.Id != row.Id {
		t.Fatalf("restored row id must be backfilled, got %d want %d", restore.Id, row.Id)
	}
	var got model.ArkAsset
	fx.db.First(&got, row.Id)
	if got.ChargedQuota != 0 || got.Refunded {
		t.Fatalf("stale billing fields must be reset, got charged=%d refunded=%v", got.ChargedQuota, got.Refunded)
	}
}

// 真人认证绑定：软删行属于他人时仍 409；属于本人软删行则恢复绑定。
func TestLivenessBindingSoftDeletedConflictAndRestore(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)

	// userB 的软删行占着 grp-liveness-x。
	fx.db.Create(&model.ArkAssetGroup{
		UserId: fx.userB, ScopeHash: envA.ScopeHash, UpstreamGroupId: "grp-liveness-x",
		GroupType: model.ArkAssetGroupTypeLivenessFace, Source: model.ArkAssetSourceLiveness, Name: "b 的认证组",
	})
	var brow model.ArkAssetGroup
	fx.db.Where("upstream_group_id = ?", "grp-liveness-x").First(&brow)
	fx.db.Delete(&model.ArkAssetGroup{}, brow.Id)

	// userA 的会话 + 上游返回同一 GroupId → 必须 409（他人软删行仍冲突）。
	fx.db.Create(&model.ArkLivenessSession{
		UserId: fx.userA, TokenDigest: livenessTokenDigest("tok-a"), TokenEnc: "x",
		ExpiresAt: common.GetTimestamp() + 1800, Status: model.ArkLivenessStatusPending,
	})
	fx.fake.mu.Lock()
	fx.fake.livenessResult = map[string]any{"Status": "Success", "GroupId": "grp-liveness-x"}
	fx.fake.mu.Unlock()

	_, ae := envA.GetVisualValidateResult(ctx, gctx, map[string]any{"BytedToken": "tok-a"})
	if ae == nil || ae.Code != CodeConflictAssetGroup {
		t.Fatalf("other user's soft-deleted row must still conflict, got %v", ae)
	}

	// userA 自己的软删行 → 恢复绑定（不 409）。
	fx.db.Unscoped().Model(&model.ArkAssetGroup{}).Where("upstream_group_id = ?", "grp-liveness-x").
		Update("user_id", fx.userA)
	_, ae = envA.GetVisualValidateResult(ctx, gctx, map[string]any{"BytedToken": "tok-a"})
	if ae != nil {
		t.Fatalf("own soft-deleted row must restore, got %s %s", ae.Code, ae.Message)
	}
	var count int64
	fx.db.Model(&model.ArkAssetGroup{}).Where("upstream_group_id = ? AND user_id = ?", "grp-liveness-x", fx.userA).Count(&count)
	if count != 1 {
		t.Fatalf("restored liveness group must be visible, count=%d", count)
	}
}
