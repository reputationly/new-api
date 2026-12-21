package arkassetlib

import (
	"context"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
)

type trackingUploaderAPI struct {
	*fakeUploaderAPI
	deleted []string
}

func (a *trackingUploaderAPI) DeleteAsset(_ context.Context, id string) error {
	a.deleted = append(a.deleted, id)
	return nil
}

func seedCapacityAsset(t *testing.T, ownerID int, scopeHash, upstreamID, source string, createdAt int64) *model.ArkAsset {
	t.Helper()
	row := &model.ArkAsset{
		UserId:          ownerID,
		ScopeHash:       scopeHash,
		UpstreamAssetId: upstreamID,
		Source:          source,
		Status:          model.ArkAssetStatusActive,
		AssetType:       "Image",
		CreatedAt:       createdAt,
		UpdatedAt:       createdAt,
	}
	require.NoError(t, model.DB.Create(row).Error)
	return row
}

func TestAssetUsageCountsAuto(t *testing.T) {
	setupTestDB(t, "arkusageauto")
	seedCapacityAsset(t, 7, "s", "api-1", model.ArkAssetSourceApi, 10)
	seedCapacityAsset(t, 7, "s", "upload-1", model.ArkAssetSourceUpload, 20)
	seedCapacityAsset(t, 7, "s", "auto-1", model.ArkAssetSourceAuto, 30)
	require.EqualValues(t, 3, AssetUsage(7), "auto 也必须计入用户总素材用量")
}

func TestPrepareAutoIngestCapacityEvictsOnlyOldestAuto(t *testing.T) {
	setupTestDB(t, "arkautocap")
	withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
		s.DefaultQuota.MaxAssets = 3
		s.GroupQuotas = nil
		s.PlatformMaxAssets = 0
	})

	// 手动素材创建得最早，也绝不能被淘汰。
	manual := seedCapacityAsset(t, 71, "scope-cap", "manual-old", model.ArkAssetSourceApi, 10)
	oldAuto := seedCapacityAsset(t, 71, "scope-cap", "auto-old", model.ArkAssetSourceAuto, 20)
	newAuto := seedCapacityAsset(t, 71, "scope-cap", "auto-new", model.ArkAssetSourceAuto, 30)
	api := &trackingUploaderAPI{fakeUploaderAPI: &fakeUploaderAPI{groupID: "g"}}

	allowed, evicted := PrepareAutoIngestCapacity(context.Background(), api, "scope-cap", 71, 1, nil)

	require.Equal(t, 1, allowed)
	require.Equal(t, 1, evicted)
	require.Equal(t, []string{"auto-old"}, api.deleted, "只能淘汰最早的 auto，不能碰手动素材")
	var rows []model.ArkAsset
	require.NoError(t, model.DB.Where("user_id = ?", 71).Order("id ASC").Find(&rows).Error)
	require.Len(t, rows, 2)
	require.Equal(t, manual.Id, rows[0].Id)
	require.Equal(t, newAuto.Id, rows[1].Id)
	require.NotEqual(t, oldAuto.Id, rows[0].Id)
}

func TestPrepareAutoIngestCapacityDoesNotDeleteManualWhenNoAuto(t *testing.T) {
	setupTestDB(t, "arkautocapmanual")
	withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
		s.DefaultQuota.MaxAssets = 1
		s.GroupQuotas = nil
		s.PlatformMaxAssets = 0
	})
	manual := seedCapacityAsset(t, 72, "scope-manual", "manual-1", model.ArkAssetSourceApi, 10)
	api := &trackingUploaderAPI{fakeUploaderAPI: &fakeUploaderAPI{groupID: "g"}}

	allowed, evicted := PrepareAutoIngestCapacity(context.Background(), api, "scope-manual", 72, 1, nil)

	require.Zero(t, allowed, "没有 auto 可淘汰时只能跳过入库")
	require.Zero(t, evicted)
	require.Empty(t, api.deleted)
	var got model.ArkAsset
	require.NoError(t, model.DB.First(&got, manual.Id).Error)
}

func TestPrepareAutoIngestCapacitySkipsWhenPlatformHardFull(t *testing.T) {
	setupTestDB(t, "arkautocapplatform")
	withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
		s.DefaultQuota.MaxAssets = 0
		s.GroupQuotas = nil
		s.PlatformMaxAssets = 2
	})
	platformTotals.Lock()
	origAssets, origBase, origReconciled := platformTotals.assets, platformTotals.localCreatesBase, platformTotals.reconciled
	platformTotals.assets, platformTotals.localCreatesBase, platformTotals.reconciled = 2, 0, true
	platformTotals.Unlock()
	t.Cleanup(func() {
		platformTotals.Lock()
		platformTotals.assets, platformTotals.localCreatesBase, platformTotals.reconciled = origAssets, origBase, origReconciled
		platformTotals.Unlock()
	})

	// 用户自己用完上限不算平台满；平台硬顶已满且没有可淘汰的 auto 时只能跳过。
	seedCapacityAsset(t, 73, "scope-platform", "manual-1", model.ArkAssetSourceApi, 10)
	api := &trackingUploaderAPI{fakeUploaderAPI: &fakeUploaderAPI{groupID: "g"}}
	allowed, evicted := PrepareAutoIngestCapacity(context.Background(), api, "scope-platform", 73, 1, nil)
	require.Zero(t, allowed)
	require.Zero(t, evicted)
	require.Empty(t, api.deleted)

	// 有用户自己的 auto 时，可以淘汰它把平台硬顶也一起让出一格。
	seedCapacityAsset(t, 73, "scope-platform", "auto-1", model.ArkAssetSourceAuto, 20)
	allowed, evicted = PrepareAutoIngestCapacity(context.Background(), api, "scope-platform", 73, 1, nil)
	require.Equal(t, 1, allowed)
	require.Equal(t, 1, evicted)
	require.Equal(t, []string{"auto-1"}, api.deleted)
}

func TestEvictOneAutoAssetOnlyWinnerCounts(t *testing.T) {
	setupTestDB(t, "arkevictwinner")
	row := seedCapacityAsset(t, 74, "scope-winner", "auto-winner", model.ArkAssetSourceAuto, 10)
	api := &trackingUploaderAPI{fakeUploaderAPI: &fakeUploaderAPI{groupID: "g"}}

	platformTotals.Lock()
	origBase := platformTotals.localCreatesBase
	platformTotals.localCreatesBase = 0
	platformTotals.Unlock()
	t.Cleanup(func() {
		platformTotals.Lock()
		platformTotals.localCreatesBase = origBase
		platformTotals.Unlock()
	})

	require.True(t, evictOneAutoAsset(context.Background(), api, "scope-winner", row))
	require.False(t, evictOneAutoAsset(context.Background(), api, "scope-winner", row), "同一行第二次删除必须是输家")
	require.Equal(t, int64(-1), platformTotals.localCreatesBase, "同一行只允许回退一次平台计数")
}

func TestPrepareAutoIngestCapacityEvictsLRUAndProtectsRecent(t *testing.T) {
	setupTestDB(t, "arklru")
	withSettings(t, func(s *system_setting.ArkAssetLibrarySettings) {
		s.DefaultQuota.MaxAssets = 3
		s.GroupQuotas = nil
		s.PlatformMaxAssets = 0
	})
	now := time.Now().Unix()

	// 创建最早，但刚刚用过：必须受保护。
	protected := seedCapacityAsset(t, 75, "scope-lru", "auto-protected", model.ArkAssetSourceAuto, 10)
	// 更晚创建，但最后使用更早：才是 LRU 要淘汰的对象。
	lru := seedCapacityAsset(t, 75, "scope-lru", "auto-lru", model.ArkAssetSourceAuto, 30)
	seedCapacityAsset(t, 75, "scope-lru", "manual-used", model.ArkAssetSourceApi, 20)
	require.NoError(t, model.DB.Model(&model.ArkAsset{}).Where("id = ?", protected.Id).Update("last_used_at", now-600).Error)
	require.NoError(t, model.DB.Model(&model.ArkAsset{}).Where("id = ?", lru.Id).Update("last_used_at", now-4*3600).Error)

	api := &trackingUploaderAPI{fakeUploaderAPI: &fakeUploaderAPI{groupID: "g"}}
	allowed, evicted := PrepareAutoIngestCapacity(context.Background(), api, "scope-lru", 75, 1, nil)

	require.Equal(t, 1, allowed)
	require.Equal(t, 1, evicted)
	require.Equal(t, []string{"auto-lru"}, api.deleted, "应按最后使用时间淘汰，不能用创建时间")
	var remaining int64
	require.NoError(t, model.DB.Model(&model.ArkAsset{}).Where("id = ?", protected.Id).Count(&remaining).Error)
	require.EqualValues(t, 1, remaining, "最近 2 小时内用过的 auto 不能被淘汰")
}

var _ arkasset.AssetAPI = (*trackingUploaderAPI)(nil)
