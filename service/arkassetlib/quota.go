package arkassetlib

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/common/limiter"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// ResolveQuota 配额解析：user override 的非空字段 → GroupQuotas[userGroup] → DefaultQuota，
// 每项独立回落。返回 (quota, 每项是否来自覆盖 的说明不需要——调用方只看值)。
func ResolveQuota(ownerId int, ownerGroup string) system_setting.ArkAssetQuota {
	settings := system_setting.GetArkAssetLibrarySettings()
	q := settings.DefaultQuota
	if gq, ok := settings.GroupQuotas[ownerGroup]; ok {
		q = mergeQuota(q, gq)
	}
	if ov, err := GetOverride(ownerId); err == nil && ov != nil {
		if ov.MaxGroups != nil {
			q.MaxGroups = *ov.MaxGroups
		}
		if ov.MaxAssets != nil {
			q.MaxAssets = *ov.MaxAssets
		}
		if ov.CreatePerMinute != nil {
			q.CreatePerMinute = *ov.CreatePerMinute
		}
		if ov.LivenessPerDay != nil {
			q.LivenessPerDay = *ov.LivenessPerDay
		}
	}
	return q
}

func mergeQuota(base, over system_setting.ArkAssetQuota) system_setting.ArkAssetQuota {
	// 每项独立回落：int 字段没有 nil 可言，非零即视为「配置了」。
	// 代价是分组行无法把某项刻意压到 0——要压 0 请用用户覆盖（指针字段）。
	out := base
	if over.MaxGroups != 0 {
		out.MaxGroups = over.MaxGroups
	}
	if over.MaxAssets != 0 {
		out.MaxAssets = over.MaxAssets
	}
	if over.CreatePerMinute != 0 {
		out.CreatePerMinute = over.CreatePerMinute
	}
	if over.LivenessPerDay != 0 {
		out.LivenessPerDay = over.LivenessPerDay
	}
	return out
}

// GroupUsage 素材组用量：属主、未删除、source IN (api, liveness)。
func GroupUsage(ownerId int) int64 {
	var n int64
	model.DB.Model(&model.ArkAssetGroup{}).
		Where("user_id = ? AND source IN ?", ownerId, []string{model.ArkAssetSourceApi, model.ArkAssetSourceLiveness}).
		Count(&n)
	return n
}

// AssetUsage 单用户总素材用量：属主、未删除、api/upload/auto、status != Failed。
// 智能入库的 auto 素材也占用户配额，否则用户可见素材数会超过 max_assets。
func AssetUsage(ownerId int) int64 {
	var n int64
	model.DB.Model(&model.ArkAsset{}).
		Where("user_id = ? AND source IN ? AND status != ?",
			ownerId, []string{model.ArkAssetSourceApi, model.ArkAssetSourceUpload, model.ArkAssetSourceAuto}, model.ArkAssetStatusFailed).
		Count(&n)
	return n
}

// LivenessTodayUsage 真人认证今日次数：本地自然日内创建的会话数。
func LivenessTodayUsage(userId int) int64 {
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).Unix()
	var n int64
	model.DB.Model(&model.ArkLivenessSession{}).
		Where("user_id = ? AND created_at >= ?", userId, start).
		Count(&n)
	return n
}

// ── 每分钟入库限流 ─────────────────────────────────────────────────────────

type slidingWindow struct {
	mu   sync.Mutex
	hits map[string][]int64
}

var localWindow = &slidingWindow{hits: make(map[string][]int64)}

func (w *slidingWindow) allow(key string, limit int, windowSeconds int) bool {
	if limit <= 0 {
		return true
	}
	now := time.Now().Unix()
	cutoff := now - int64(windowSeconds)
	w.mu.Lock()
	defer w.mu.Unlock()
	hits := w.hits[key]
	kept := hits[:0]
	for _, t := range hits {
		if t > cutoff {
			kept = append(kept, t)
		}
	}
	if len(kept) >= limit {
		w.hits[key] = kept
		return false
	}
	w.hits[key] = append(kept, now)
	return true
}

// AllowCreate 用户每分钟入库限流。Redis 开启走滑动窗口脚本，否则进程内滑动窗口。
func AllowCreate(ctx context.Context, ownerId int, perMinute int) bool {
	if perMinute <= 0 {
		return true
	}
	key := "ark_asset:create:u" + strconv.Itoa(ownerId)
	if common.RedisEnabled && common.RDB != nil {
		ok, err := limiter.AllowSlidingWindow(ctx, common.RDB, key, perMinute, 60)
		if err == nil {
			return ok
		}
		common.SysLog("ark asset: redis rate limit failed, fallback to local: " + err.Error())
	}
	return localWindow.allow(key, perMinute, 60)
}

// AllowPlatformCreate 平台每分钟入库（只限制用户主动入库）。
func AllowPlatformCreate(ctx context.Context) bool {
	settings := system_setting.GetArkAssetLibrarySettings()
	limit := settings.PlatformCreateQPM * (100 - settings.QPMReservePercent) / 100
	if limit <= 0 {
		return true
	}
	key := "ark_asset:create:platform"
	if common.RedisEnabled && common.RDB != nil {
		ok, err := limiter.AllowSlidingWindow(ctx, common.RDB, key, limit, 60)
		if err == nil {
			return ok
		}
		common.SysLog("ark asset: redis platform rate limit failed, fallback to local: " + err.Error())
	}
	return localWindow.allow(key, limit, 60)
}

// ── 平台总量 ───────────────────────────────────────────────────────────────

var platformTotals struct {
	sync.RWMutex
	assets           int64
	groups           int64
	reconciled       bool
	reconcileAt      int64
	reconcileErr     string
	localCreatesBase int64 // 对账时刻已计入的本地新建数基线
	todayCreates     int64
	todayDate        string
}

// RecordLocalCreate 手动/自动入库或真人认证建组成功后计数（平台总量 = 上游总数 + 本地新建）。
func RecordLocalCreate() {
	platformTotals.Lock()
	defer platformTotals.Unlock()
	platformTotals.localCreatesBase++
	day := time.Now().Format("2006-01-02")
	if platformTotals.todayDate != day {
		platformTotals.todayDate = day
		platformTotals.todayCreates = 0
	}
	platformTotals.todayCreates++
}

// RecordLocalDelete 删除本地已计入的素材后回退本地增量基线。
// 允许为负：对账后删掉一条在对账快照里的素材，也应从当前总量里减掉。
func RecordLocalDelete(n int64) {
	if n <= 0 {
		return
	}
	platformTotals.Lock()
	platformTotals.localCreatesBase -= n
	platformTotals.Unlock()
}

// SetPlatformTotals 对账任务写入上游总数。写入时把本地新建基线清零——上游总数已含它们。
func SetPlatformTotals(assets, groups int64, reconcileErr string) {
	platformTotals.Lock()
	defer platformTotals.Unlock()
	platformTotals.assets = assets
	platformTotals.groups = groups
	platformTotals.reconciled = reconcileErr == ""
	platformTotals.reconcileAt = time.Now().Unix()
	platformTotals.reconcileErr = reconcileErr
	if reconcileErr == "" {
		platformTotals.localCreatesBase = 0
	}
}

// PlatformTotalsSnapshot 管理接口 /usage 的读取面。
type PlatformTotalsSnapshot struct {
	PlatformAssets     int64  `json:"platform_assets"`
	PlatformGroups     int64  `json:"platform_groups"`
	MaxAssets          int    `json:"max_assets"`
	MaxGroups          int    `json:"max_groups"`
	QPM                int    `json:"qpm"`
	TodayCreates       int64  `json:"today_creates"`
	LastReconcileAt    int64  `json:"last_reconcile_at"`
	LastReconcileError string `json:"last_reconcile_error"`
}

func GetPlatformTotalsSnapshot() PlatformTotalsSnapshot {
	settings := system_setting.GetArkAssetLibrarySettings()
	platformTotals.RLock()
	defer platformTotals.RUnlock()
	return PlatformTotalsSnapshot{
		PlatformAssets:     platformTotals.assets + platformTotals.localCreatesBase,
		PlatformGroups:     platformTotals.groups,
		MaxAssets:          settings.PlatformMaxAssets,
		MaxGroups:          settings.PlatformMaxGroups,
		QPM:                settings.PlatformCreateQPM,
		TodayCreates:       platformTotals.todayCreates,
		LastReconcileAt:    platformTotals.reconcileAt,
		LastReconcileError: platformTotals.reconcileErr,
	}
}

// PlatformFull 平台总量是否触顶。缓存未知（尚未对账成功）时放行。
// PlatformMaxAssets=0 统一解释为「不限」（与 QPM=0 一致）。
func PlatformFull() bool {
	settings := system_setting.GetArkAssetLibrarySettings()
	if settings.PlatformMaxAssets <= 0 {
		return false
	}
	platformTotals.RLock()
	defer platformTotals.RUnlock()
	if !platformTotals.reconciled {
		return false
	}
	limit := int64(settings.PlatformMaxAssets) * int64(100-settings.AutoReservePercent) / 100
	return platformTotals.assets+platformTotals.localCreatesBase >= limit
}

// PlatformHardRemaining 平台素材硬上限的剩余额度（100%，不含手动预留）。
// 自动入库可以使用预留的 AutoReservePercent，但不能超过平台硬顶。
// 第二个返回值为 false 表示未启用平台上限或尚未对账成功（按既有口径放行）。
func PlatformHardRemaining() (int64, bool) {
	settings := system_setting.GetArkAssetLibrarySettings()
	if settings.PlatformMaxAssets <= 0 {
		return 0, false
	}
	platformTotals.RLock()
	defer platformTotals.RUnlock()
	if !platformTotals.reconciled {
		return 0, false
	}
	return int64(settings.PlatformMaxAssets) - (platformTotals.assets + platformTotals.localCreatesBase), true
}

// PlatformTight 平台容量是否进入预警水位（self/status 展示用）。
func PlatformTight() bool {
	settings := system_setting.GetArkAssetLibrarySettings()
	platformTotals.RLock()
	defer platformTotals.RUnlock()
	if settings.PlatformMaxAssets <= 0 {
		return false
	}
	if !platformTotals.reconciled {
		return false
	}
	limit := int64(settings.PlatformMaxAssets) * int64(settings.WarnPercent) / 100
	return platformTotals.assets+platformTotals.localCreatesBase >= limit
}
