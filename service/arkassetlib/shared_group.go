package arkassetlib

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"

	"golang.org/x/sync/singleflight"
)

// SharedGroupName 一个素材库账号（scope）下唯一的虚拟人像素材组。
// 所有用户的素材都放这个组里，归属由本地 ArkAsset.UserId 记录。
const SharedGroupName = "newapi-face-shared"

type sharedGroupEntry struct {
	id string
	at time.Time
}

var (
	sharedGroupCache  sync.Map // scopeHash -> sharedGroupEntry
	sharedGroupFlight singleflight.Group
)

// GetSharedGroupID 只读本地登记，不创建上游组。列表/读接口用它，避免只读请求
// 在火山侧凭空建组。
func GetSharedGroupID(scopeHash string) string {
	if v, ok := sharedGroupCache.Load(scopeHash); ok {
		if e, ok := v.(sharedGroupEntry); ok && time.Since(e.at) < time.Hour {
			return e.id
		}
	}
	var row model.ArkAssetGroup
	if err := model.DB.Where("scope_hash = ? AND source = ?", scopeHash, model.ArkAssetSourceShared).
		First(&row).Error; err == nil && row.UpstreamGroupId != "" {
		sharedGroupCache.Store(scopeHash, sharedGroupEntry{id: row.UpstreamGroupId, at: time.Now()})
		return row.UpstreamGroupId
	}
	return ""
}

// EnsureSharedGroup 取共享组，不存在就创建。多节点用 Redis SETNX 抢占创建权；
// 没有 Redis 时只靠进程内 singleflight，极端并发下可能建出同名组（官方允许同名，
// 后续 FindGroup 会稳定命中其中一个），不影响单测与本地使用。
func EnsureSharedGroup(ctx context.Context, api *arkasset.Client, scopeHash string) (string, error) {
	if id := GetSharedGroupID(scopeHash); id != "" {
		return id, nil
	}
	v, err, _ := sharedGroupFlight.Do(scopeHash, func() (any, error) {
		if id := GetSharedGroupID(scopeHash); id != "" {
			return id, nil
		}
		lockKey := "ark_asset:shared_group:" + scopeHash
		locked := false
		if common.RedisEnabled && common.RDB != nil {
			ok, lerr := common.RDB.SetNX(ctx, lockKey, 1, 30*time.Second).Result()
			if lerr == nil && ok {
				locked = true
				defer common.RDB.Del(context.Background(), lockKey)
			} else if lerr == nil {
				// 另一个节点在建，等它把本地登记写出来。
				for i := 0; i < 20; i++ {
					time.Sleep(250 * time.Millisecond)
					if id := GetSharedGroupID(scopeHash); id != "" {
						return id, nil
					}
				}
			} else {
				common.SysLog("ark asset: shared group redis lock failed, fallback local: " + lerr.Error())
			}
		}
		_ = locked

		id, ferr := api.FindGroup(ctx, SharedGroupName)
		if ferr != nil {
			return "", ferr
		}
		if id == "" {
			id, ferr = api.CreateGroup(ctx, SharedGroupName, "new-api 共享虚拟人像素材组")
			if ferr != nil {
				return "", ferr
			}
		}
		if id == "" {
			return "", fmt.Errorf("ark asset: empty shared group id")
		}
		row := model.ArkAssetGroup{
			UserId:          0,
			ScopeHash:       scopeHash,
			UpstreamGroupId: id,
			GroupType:       model.ArkAssetGroupTypeAIGC,
			Source:          model.ArkAssetSourceShared,
			Name:            SharedGroupName,
		}
		if uerr := upsertLocalGroup(&row); uerr != nil {
			if other := GetSharedGroupID(scopeHash); other != "" {
				return other, nil
			}
			return "", uerr
		}
		sharedGroupCache.Store(scopeHash, sharedGroupEntry{id: id, at: time.Now()})
		return id, nil
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

// InvalidateSharedGroup 上游组被删/重建时清掉本地登记与缓存，下一次写入重新建组。
func InvalidateSharedGroup(scopeHash string) {
	sharedGroupCache.Delete(scopeHash)
	model.DB.Unscoped().Where("scope_hash = ? AND source = ?", scopeHash, model.ArkAssetSourceShared).
		Delete(&model.ArkAssetGroup{})
}
