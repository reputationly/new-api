package arkassetlib

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// 共享组下列表必须按本地 user_id 过滤：A 看不到 B 的素材。
func TestSharedGroupListIsolatesUsers(t *testing.T) {
	fx := setupActionTest(t)
	ctx, gctx := testCtx()
	envA := fx.env(t, fx.userA)
	envB := fx.env(t, fx.userB)

	idA, _, ae := envA.CreateAssetCore(ctx, gctx, "", "https://example.com/a.png", "Image", "a", model.ArkAssetSourceApi, "", "")
	if ae != nil {
		t.Fatalf("A create: %s %s", ae.Code, ae.Message)
	}
	idB, _, ae := envB.CreateAssetCore(ctx, gctx, "", "https://example.com/b.png", "Image", "b", model.ArkAssetSourceApi, "", "")
	if ae != nil {
		t.Fatalf("B create: %s %s", ae.Code, ae.Message)
	}
	fx.db.Model(&model.ArkAsset{}).Where("user_id IN ?", []int{fx.userA, fx.userB}).Update("status", model.ArkAssetStatusActive)

	// 共享组只登记一行，user_id=0。
	var groupCount int64
	fx.db.Model(&model.ArkAssetGroup{}).Where("scope_hash = ? AND source = ?", envA.ScopeHash, model.ArkAssetSourceShared).Count(&groupCount)
	if groupCount != 1 {
		t.Fatalf("shared group rows = %d, want 1", groupCount)
	}

	raw, ae := envA.ListAssets(ctx, map[string]any{"PageNumber": 1, "PageSize": 20})
	if ae != nil {
		t.Fatalf("A list: %s", ae.Code)
	}
	var aRes struct {
		Items      []map[string]any `json:"Items"`
		TotalCount int              `json:"TotalCount"`
	}
	if err := common.Unmarshal(raw, &aRes); err != nil {
		t.Fatal(err)
	}
	if aRes.TotalCount != 1 || len(aRes.Items) != 1 || aRes.Items[0]["Id"] != idA {
		t.Fatalf("A list = %+v, want only %s", aRes, idA)
	}

	raw, ae = envB.ListAssets(ctx, map[string]any{"PageNumber": 1, "PageSize": 20})
	if ae != nil {
		t.Fatalf("B list: %s", ae.Code)
	}
	var bRes struct {
		Items      []map[string]any `json:"Items"`
		TotalCount int              `json:"TotalCount"`
	}
	if err := common.Unmarshal(raw, &bRes); err != nil {
		t.Fatal(err)
	}
	if bRes.TotalCount != 1 || len(bRes.Items) != 1 || bRes.Items[0]["Id"] != idB {
		t.Fatalf("B list = %+v, want only %s", bRes, idB)
	}
}
