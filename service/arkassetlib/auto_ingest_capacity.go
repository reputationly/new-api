package arkassetlib

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"gorm.io/gorm"
)

const autoIngestUnlimited = int64(1 << 62)

// autoEvictProtectWindow 最近被用过的 auto 素材不参与淘汰。
// 1 小时覆盖 WriteAssetHit 的节流误差，再加 1 小时留给排队/提交窗口。
// 这是暂定值：火山方舟文档只说明 LastInferenceTime 是“提交任务时间”，
// 尚未实际验证已提交任务是否还会读取素材；若实测会，需要按最长任务时间调大。
const autoEvictProtectWindow = 2 * time.Hour

func autoIngestOwnerGroup(ownerID int) string {
	user, err := model.GetUserCache(ownerID)
	if err != nil {
		return ""
	}
	return user.Group
}

// PrepareAutoIngestCapacity 计算本次自动入库最多能新占多少素材名额，并在需要时
// 淘汰该用户最久未用的 source=auto 素材腾位（带最近使用保护窗）。手动上传/API
// 的素材（api/upload）永不删除。
//
// 用户 max_assets 与平台硬上限（100%，可使用 auto_reserve_percent 预留）同时检查；
// 返回 (可继续入库张数, 实际淘汰张数)。出现删除失败或仍无空位时不报错，
// 由调用方决定：人脸必需项直接返回配额错误，可退让项按原 URL 透传。
// 并发下这是软上限：检查名额到实际上传之间没有持锁，同一用户的并发请求可能
// 短暂超出，下一次入库淘汰或 GC 会按最新用量收回。
func PrepareAutoIngestCapacity(ctx context.Context, currentAPI arkasset.AssetAPI, currentScopeHash string, ownerID, need int, excludeUpstreamIDs map[string]bool) (allowed int, evicted int) {
	if need <= 0 {
		return 0, 0
	}
	// 旧单测/无登录上下文的内部调用没有可用的素材属主或数据库：保持引入配额前的行为。
	if ownerID <= 0 || model.DB == nil {
		return need, 0
	}

	free := autoIngestUnlimited
	capped := false
	quota := ResolveQuota(ownerID, autoIngestOwnerGroup(ownerID))
	if quota.MaxAssets > 0 {
		free = int64(quota.MaxAssets) - AssetUsage(ownerID)
		capped = true
	}
	if remaining, ok := PlatformHardRemaining(); ok {
		if remaining < free {
			free = remaining
		}
		capped = true
	}
	if !capped || free >= int64(need) {
		return need, 0
	}

	excludeList := make([]string, 0, len(excludeUpstreamIDs))
	for id := range excludeUpstreamIDs {
		if id != "" {
			excludeList = append(excludeList, id)
		}
	}
	cutoff := time.Now().Add(-autoEvictProtectWindow).Unix()
	var autoCount int64
	if err := evictableAutoAssets(ownerID, excludeList, cutoff).Count(&autoCount).Error; err != nil {
		common.SysLog("ark asset: count auto assets for capacity failed: " + err.Error())
		if free < 0 {
			return 0, 0
		}
		if free > int64(need) {
			free = int64(need)
		}
		return int(free), 0
	}

	possible := free + autoCount
	if possible <= 0 {
		return 0, 0
	}
	if possible > int64(need) {
		possible = int64(need)
	}
	evictNeed := possible - free
	if evictNeed <= 0 {
		return int(possible), 0
	}
	if evictNeed > autoCount {
		evictNeed = autoCount
	}

	evicted = evictOldestAutoAssets(ctx, currentAPI, currentScopeHash, ownerID, int(evictNeed), excludeList, cutoff)
	allowed64 := free + int64(evicted)
	if allowed64 < 0 {
		allowed64 = 0
	}
	if allowed64 > int64(need) {
		allowed64 = int64(need)
	}
	return int(allowed64), evicted
}

// evictableAutoAssets 是“可淘汰 auto 素材”的唯一筛选条件：统计数量和挑选对象
// 必须共用它，否则统计出的可腾名额会大于实际能删掉的数量。
func evictableAutoAssets(ownerID int, excludeList []string, cutoff int64) *gorm.DB {
	q := model.DB.Model(&model.ArkAsset{}).
		Where("user_id = ? AND source = ? AND status != ?",
			ownerID, model.ArkAssetSourceAuto, model.ArkAssetStatusFailed).
		Where("COALESCE(NULLIF(last_used_at, 0), created_at) < ?", cutoff)
	if len(excludeList) > 0 {
		q = q.Where("upstream_asset_id NOT IN ?", excludeList)
	}
	return q
}

func evictOldestAutoAssets(ctx context.Context, currentAPI arkasset.AssetAPI, currentScopeHash string, ownerID, want int, excludeList []string, cutoff int64) int {
	if want <= 0 {
		return 0
	}
	// 多取一些候选：某个对象已不存在或所属 scope 的客户端不可用时，继续尝试更晚的候选。
	var rows []model.ArkAsset
	if err := evictableAutoAssets(ownerID, excludeList, cutoff).
		Order("COALESCE(NULLIF(last_used_at, 0), created_at) ASC, id ASC").
		Limit(want + 8).Find(&rows).Error; err != nil {
		common.SysLog("ark asset: list oldest auto assets failed: " + err.Error())
		return 0
	}
	evicted := 0
	for i := range rows {
		if evicted >= want {
			break
		}
		if ctx.Err() != nil {
			break
		}
		if evictOneAutoAsset(ctx, currentAPI, currentScopeHash, &rows[i]) {
			evicted++
		}
	}
	return evicted
}

func evictOneAutoAsset(ctx context.Context, currentAPI arkasset.AssetAPI, currentScopeHash string, row *model.ArkAsset) bool {
	api := currentAPI
	if api == nil || row.ScopeHash != currentScopeHash {
		var err error
		api, _, err = APIForScope(row.ScopeHash)
		if err != nil {
			common.SysLog("ark asset: evict auto asset " + row.UpstreamAssetId + " skipped, scope client unavailable: " + err.Error())
			return false
		}
	}
	if err := api.DeleteAsset(ctx, row.UpstreamAssetId); err != nil && !IsNotFoundErr(err) {
		common.SysLog("ark asset: evict auto asset " + row.UpstreamAssetId + " failed upstream: " + err.Error())
		return false
	}
	res := model.DB.Delete(&model.ArkAsset{}, row.Id)
	if res.Error != nil {
		common.SysLog("ark asset: evict auto asset " + row.UpstreamAssetId + " failed local delete: " + res.Error.Error())
		return false
	}
	if res.RowsAffected != 1 {
		// 已被另一个请求或 GC 删除：这次不算腾出了名额，也不能再次回退平台计数。
		return false
	}
	if row.CacheKey != "" {
		deleteAssetIDCache(row.CacheKey)
	}
	RecordLocalDelete(1)
	return true
}
