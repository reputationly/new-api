package arkassetlib

import (
	"strconv"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// §15-6 自动素材 GC：超期未用 → 上游删除 + 本地软删；未超期的保留。
func TestGCAutoAssets(t *testing.T) {
	fx := setupActionTest(t)
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.AutoAssetRetentionDays = 7

	env := fx.env(t, fx.userA)
	cutoff := time.Now().Unix() - 8*86400 // 8 天前，超期
	recent := time.Now().Unix() - 86400   // 1 天前，未超期

	// 伪造三条自动素材：超期、未超期、手动入库（source=api，不参与 GC）。
	old := model.ArkAsset{
		UserId: fx.userA, ScopeHash: env.ScopeHash, UpstreamAssetId: "gc-old",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusActive,
		Source: model.ArkAssetSourceAuto, LastUsedAt: cutoff, CacheKey: "cache-key-old",
	}
	fresh := old
	fresh.UpstreamAssetId = "gc-fresh"
	fresh.LastUsedAt = recent
	manual := old
	manual.UpstreamAssetId = "gc-manual"
	manual.Source = model.ArkAssetSourceApi
	for _, r := range []model.ArkAsset{old, fresh, manual} {
		row := r
		if err := fx.db.Create(&row).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	// 上游也有这三个素材（GC 要删上游）。
	fx.fake.mu.Lock()
	for _, id := range []string{"gc-old", "gc-fresh", "gc-manual"} {
		fx.fake.assets[id] = map[string]any{"Id": id, "GroupId": "g", "Status": "Active"}
	}
	fx.fake.mu.Unlock()

	gcAutoAssets()

	// 超期的：本地软删 + 上游删除。
	var count int64
	fx.db.Unscoped().Model(&model.ArkAsset{}).Where("upstream_asset_id = ? AND deleted_at IS NULL", "gc-old").Count(&count)
	// sqlite 的 datetime 软删：用 Unscoped 查总数与软删标记。
	var total, softDeleted int64
	fx.db.Unscoped().Model(&model.ArkAsset{}).Where("upstream_asset_id = ?", "gc-old").Count(&total)
	fx.db.Unscoped().Model(&model.ArkAsset{}).Where("upstream_asset_id = ? AND deleted_at IS NOT NULL", "gc-old").Count(&softDeleted)
	if total == 0 || softDeleted == 0 {
		t.Fatalf("gc-old should be soft-deleted locally (total=%d soft=%d)", total, softDeleted)
	}
	fx.fake.mu.Lock()
	_, upstreamStillThere := fx.fake.assets["gc-old"]
	fx.fake.mu.Unlock()
	if upstreamStillThere {
		t.Fatal("gc-old should be deleted upstream")
	}

	// 未超期的：上游与本地都保留。
	fx.fake.mu.Lock()
	_, freshThere := fx.fake.assets["gc-fresh"]
	fx.fake.mu.Unlock()
	if !freshThere {
		t.Fatal("gc-fresh must survive upstream")
	}
	fx.db.Model(&model.ArkAsset{}).Where("upstream_asset_id = ?", "gc-fresh").Count(&count)
	if count != 1 {
		t.Fatal("gc-fresh must survive locally")
	}

	// 手动素材不参与 GC。
	fx.fake.mu.Lock()
	_, manualThere := fx.fake.assets["gc-manual"]
	fx.fake.mu.Unlock()
	if !manualThere {
		t.Fatal("manual asset must never be GC'd")
	}
}

// 修复项 2：GC 不受总开关门控（自动入库与总开关无关，素材会一直累积）；
// 分批循环每轮最多 10 批、每批 200。
func TestGCAutoAssetsRunsWhenLibraryDisabled(t *testing.T) {
	fx := setupActionTest(t)
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	settings.AutoAssetRetentionDays = 7
	settings.Enabled = false // 关键：总开关关闭 GC 照跑
	defer func() { *settings = snap }()

	scopeHash, err := HostingScopeHash()
	if err != nil {
		t.Fatalf("scope hash: %v", err)
	}
	cutoff := time.Now().Unix() - 8*86400
	row := model.ArkAsset{
		UserId: fx.userA, ScopeHash: scopeHash, UpstreamAssetId: "gc-disabled",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusActive,
		Source: model.ArkAssetSourceAuto, LastUsedAt: cutoff,
	}
	if err := fx.db.Create(&row).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	fx.fake.mu.Lock()
	fx.fake.assets["gc-disabled"] = map[string]any{"Id": "gc-disabled", "GroupId": "g", "Status": "Active"}
	fx.fake.mu.Unlock()

	gcAutoAssets()

	var count int64
	fx.db.Unscoped().Model(&model.ArkAsset{}).Where("upstream_asset_id = ? AND deleted_at IS NOT NULL", "gc-disabled").Count(&count)
	if count != 1 {
		t.Fatal("GC must run even when the library switch is off")
	}
}

func TestGCAutoAssetsBatchesBeyond200(t *testing.T) {
	fx := setupActionTest(t)
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	settings.AutoAssetRetentionDays = 7
	defer func() { *settings = snap }()

	env := fx.env(t, fx.userA)
	cutoff := time.Now().Unix() - 8*86400
	// 205 条超期素材：第一批 200 删不完，必须循环到第二批。
	for i := 0; i < 205; i++ {
		id := "gc-batch-" + strconv.Itoa(i)
		row := model.ArkAsset{
			UserId: fx.userA, ScopeHash: env.ScopeHash, UpstreamAssetId: id,
			UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusActive,
			Source: model.ArkAssetSourceAuto, LastUsedAt: cutoff,
		}
		if err := fx.db.Create(&row).Error; err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
	fx.fake.mu.Lock()
	for i := 0; i < 205; i++ {
		id := "gc-batch-" + strconv.Itoa(i)
		fx.fake.assets[id] = map[string]any{"Id": id, "GroupId": "g", "Status": "Active"}
	}
	fx.fake.mu.Unlock()

	gcAutoAssets()

	var remaining int64
	fx.db.Model(&model.ArkAsset{}).Where("upstream_asset_id LIKE 'gc-batch-%'").Count(&remaining)
	if remaining != 0 {
		t.Fatalf("batch loop must clear all 205 rows, remaining=%d", remaining)
	}
}
