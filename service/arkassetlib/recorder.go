package arkassetlib

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"

	"gorm.io/gorm"
)

// dbRecorder 自动入库的业务回调实现：查库复用、落库、最后使用时间。
// 一个实例绑定一个属主与一个 scope——同一渠道账号下不同用户的素材互不复用。
type dbRecorder struct {
	ownerId   int
	scopeHash string
}

// NewRecorder 自动入库回调。ownerId 为有效属主（子账号归主账号）。
func NewRecorder(ownerId int, scopeHash string) arkasset.Recorder {
	return &dbRecorder{ownerId: ownerId, scopeHash: scopeHash}
}

func (r *dbRecorder) Lookup(ctx context.Context, urlDigest, contentHex string) (string, bool) {
	var asset model.ArkAsset
	err := model.DB.Where("user_id = ? AND scope_hash = ? AND source = ? AND status = ?",
		r.ownerId, r.scopeHash, model.ArkAssetSourceAuto, model.ArkAssetStatusActive).
		Where("url_digest = ? OR (content_digest <> '' AND content_digest = ?)", urlDigest, contentHex).
		Order("id desc").First(&asset).Error
	if err != nil || asset.UpstreamAssetId == "" {
		return "", false
	}
	return asset.UpstreamAssetId, true
}

func (r *dbRecorder) GroupReady(ctx context.Context, groupID, name string) {
	var existing model.ArkAssetGroup
	err := model.DB.Where("scope_hash = ? AND source = ?", r.scopeHash, model.ArkAssetSourceShared).
		First(&existing).Error
	if err == nil {
		// 上游共享组被删后重建会拿到新 ID：更新登记并让缓存失效。
		if existing.UpstreamGroupId != groupID {
			if uerr := model.DB.Model(&model.ArkAssetGroup{}).Where("id = ?", existing.Id).
				Update("upstream_group_id", groupID).Error; uerr == nil {
				sharedGroupCache.Delete(r.scopeHash)
			} else {
				common.SysLog("ark asset: update shared group failed: " + uerr.Error())
			}
		}
		return
	}
	row := model.ArkAssetGroup{
		UserId:          0,
		ScopeHash:       r.scopeHash,
		UpstreamGroupId: groupID,
		GroupType:       model.ArkAssetGroupTypeAIGC,
		Source:          model.ArkAssetSourceShared,
		Name:            SharedGroupName,
	}
	if err := upsertLocalGroup(&row); err != nil && err != gorm.ErrDuplicatedKey {
		common.SysLog("ark asset: record shared group failed: " + err.Error())
	}
	sharedGroupCache.Delete(r.scopeHash)
}

func (r *dbRecorder) AssetCreated(ctx context.Context, it arkasset.Item, assetID, groupID, urlDigest, cacheKey string) {
	contentDigest := strings.TrimPrefix(it.Key, "sha256:")
	if contentDigest == it.Key {
		contentDigest = ""
	}
	row := model.ArkAsset{
		UserId:          r.ownerId,
		ScopeHash:       r.scopeHash,
		UpstreamAssetId: assetID,
		UpstreamGroupId: groupID,
		AssetType:       it.Type,
		Status:          model.ArkAssetStatusActive,
		Source:          model.ArkAssetSourceAuto,
		Name:            "newapi-" + cacheKey[:16],
		UrlDigest:       urlDigest,
		ContentDigest:   contentDigest,
		CacheKey:        cacheKey,
		LastUsedAt:      time.Now().Unix(),
	}
	if err := upsertLocalAssetRow(&row); err != nil {
		common.SysLog("ark asset: record auto asset failed: " + err.Error())
	}
	// auto 也占用平台素材总量，计入本地增量；删除时由 GC/配额淘汰对应回退。
	RecordLocalCreate()
}

// lastHitWrite 同一素材 1 小时内最多写一次 LastUsedAt。
var (
	hitMu        sync.Mutex
	lastHitWrite = map[string]int64{}
)

// WriteAssetHit 更新素材 LastUsedAt（按上游 asset id，1h 节流）。素材 GC 以它为存活依据，
// 每次引用都直写的话热路径上全是行锁。
func WriteAssetHit(assetID string) {
	WriteAssetHitThrottled(assetID, time.Hour)
}

func WriteAssetHitThrottled(assetID string, throttle time.Duration) {
	now := time.Now().Unix()
	hitMu.Lock()
	// 懒清理（同 checkReplay）：map 只增不减会在长跑节点上慢慢胀大。
	if len(lastHitWrite) > 50000 {
		window := int64(throttle.Seconds())
		for k, t := range lastHitWrite {
			if now-t >= window {
				delete(lastHitWrite, k)
			}
		}
	}
	if last, ok := lastHitWrite[assetID]; ok && now-last < int64(throttle.Seconds()) {
		hitMu.Unlock()
		return
	}
	lastHitWrite[assetID] = now
	hitMu.Unlock()
	model.DB.Model(&model.ArkAsset{}).Where("upstream_asset_id = ?", assetID).
		Update("last_used_at", now)
}

func (r *dbRecorder) AssetHit(ctx context.Context, assetID string) {
	WriteAssetHit(assetID)
}

// TouchAssetsByUpstreamIDs 批量刷新 LastUsedAt（Distribute 引用校验通过时）。
func TouchAssetsByUpstreamIDs(ids []string) {
	for _, id := range ids {
		WriteAssetHit(id)
	}
}

// ResetHitThrottle 测试用。
func ResetHitThrottle() {
	hitMu.Lock()
	lastHitWrite = map[string]int64{}
	hitMu.Unlock()
}
