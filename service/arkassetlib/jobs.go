package arkassetlib

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// StartJobs 启动素材库后台任务。只在 master 节点调用；除 gcAutoAssets 外每轮先判断
// Enabled——自动入库与总开关无关（渠道入库开关是渠道级配置），素材会一直累积，
// GC 必须照跑。
func StartJobs() {
	go jobLoop(30*time.Second, refreshProcessingAssets)
	go jobLoop(time.Hour, gcAutoAssets, false)
	go jobLoop(24*time.Hour, cleanExpiredLivenessSessions)
	go jobLoop(5*time.Minute, registerLegacyGroups)
}

// StartNodeJobs 每个节点都要跑的任务。平台总量是进程内状态，只在 master 对账会让
// 从节点的总闸永远放行、/usage 显示 0。
func StartNodeJobs() {
	go jobLoop(5*time.Minute, ReconcilePlatformTotals)
}

func jobLoop(interval time.Duration, fn func(), gateEnabled ...bool) {
	gate := true
	if len(gateEnabled) > 0 {
		gate = gateEnabled[0]
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for range ticker.C {
		if gate && !system_setting.GetArkAssetLibrarySettings().Enabled {
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					common.SysError(fmt.Sprintf("ark asset job panic: %v", r))
				}
			}()
			fn()
		}()
	}
}

// refreshProcessingAssets 每 30s：Processing 且创建 7 天内的素材（source api/upload）
// 按 scope 找客户端刷新状态；Failed 触发退款；终态且带 ObsKey 的清理对象。
// id 升序游标分页：Limit(200) 固定取前 200 会在积压超过 200 时永远扫同一批
// （前 200 里没刷完的堵死后面的），进程内记住上次最大 id，扫完一轮归零。
// 创建超过 24 小时仍是 Processing 的标记 Failed（ProcessingTimeout）并走退款——
// 上游偶发会把素材永远挂在处理中，不能让用户的钱永远压着。
var processingCursor int64

func refreshProcessingAssets() {
	cutoff := time.Now().Unix() - 7*86400
	var rows []model.ArkAsset
	model.DB.Where("status = ? AND source IN ? AND created_at > ? AND id > ?",
		model.ArkAssetStatusProcessing, []string{model.ArkAssetSourceApi, model.ArkAssetSourceUpload}, cutoff, processingCursor).
		Order("id asc").Limit(200).Find(&rows)
	if len(rows) == 0 {
		processingCursor = 0
		return
	}
	for i := range rows {
		refreshOneAsset(&rows[i])
	}
	processingCursor = int64(rows[len(rows)-1].Id)

	// 24h 卡单兜底：与游标分页独立，全表扫一遍超时行（行数小，30s 一轮可接受）。
	timeoutCutoff := time.Now().Unix() - 24*3600
	var stuck []model.ArkAsset
	model.DB.Where("status = ? AND source IN ? AND created_at < ?",
		model.ArkAssetStatusProcessing, []string{model.ArkAssetSourceApi, model.ArkAssetSourceUpload}, timeoutCutoff).
		Limit(100).Find(&stuck)
	for i := range stuck {
		row := &stuck[i]
		uerr := model.DB.Model(&model.ArkAsset{}).Where("id = ?", row.Id).Updates(map[string]any{
			"status":       model.ArkAssetStatusFailed,
			"fail_code":    "ProcessingTimeout",
			"fail_message": "素材处理超时",
		}).Error
		if uerr != nil {
			common.SysLog("ark asset: mark processing-timeout failed: " + uerr.Error())
			continue
		}
		row.Status = model.ArkAssetStatusFailed
		if _, rerr := RefundAsset(row); rerr != nil {
			common.SysError("ark asset: refund on processing-timeout failed: " + rerr.Error())
		}
		if row.ObsKey != "" {
			deleteObsKey(row.ObsKey)
			model.DB.Model(&model.ArkAsset{}).Where("id = ?", row.Id).Update("obs_key", "")
		}
	}
}

func refreshOneAsset(row *model.ArkAsset) {
	api, _, err := APIForScope(row.ScopeHash)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	asset, err := api.GetAsset(ctx, row.UpstreamAssetId)
	if err != nil {
		if IsNotFoundErr(err) {
			// 上游 NotFound → 本地软删并按 Failed 退款。
			model.DB.Delete(&model.ArkAsset{}, row.Id)
			row.Status = model.ArkAssetStatusFailed
			if _, rerr := RefundAsset(row); rerr != nil {
				common.SysLog("ark asset: refund on upstream-notfound failed: " + rerr.Error())
			}
		}
		return
	}
	if asset.Status == row.Status {
		return
	}
	updates := map[string]any{"status": asset.Status}
	if asset.Error.Code != "" || asset.Error.Message != "" {
		updates["fail_code"] = truncateStr(asset.Error.Code, 255)
		updates["fail_message"] = truncateStr(asset.Error.Message, 255)
	}
	model.DB.Model(&model.ArkAsset{}).Where("id = ?", row.Id).Updates(updates)
	row.Status = asset.Status
	if asset.Status == model.ArkAssetStatusFailed {
		if _, rerr := RefundAsset(row); rerr != nil {
			common.SysLog("ark asset: refund failed: " + rerr.Error())
		}
	}
	if asset.Status == model.ArkAssetStatusActive || asset.Status == model.ArkAssetStatusFailed {
		if row.ObsKey != "" {
			deleteObsKey(row.ObsKey)
			model.DB.Model(&model.ArkAsset{}).Where("id = ?", row.Id).Update("obs_key", "")
		}
	}
}

// ReconcilePlatformTotals 每 5min（及管理员手动触发）：托管 scope 下查上游总数并缓存。
func ReconcilePlatformTotals() {
	client, _, _, err := HostingAPI()
	if err != nil {
		SetPlatformTotals(0, 0, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	var groupTotal int64
	for _, gt := range []string{model.ArkAssetGroupTypeAIGC, model.ArkAssetGroupTypeLivenessFace} {
		var out struct {
			TotalCount int64 `json:"TotalCount"`
		}
		err := client.Call(ctx, "ListAssetGroups", map[string]any{
			"Filter":      map[string]any{"GroupType": gt},
			"PageNumber":  1,
			"PageSize":    1,
			"ProjectName": client.ProjectName(),
		}, &out)
		if err != nil {
			SetPlatformTotals(0, 0, err.Error())
			return
		}
		groupTotal += out.TotalCount
	}
	var assetsOut struct {
		TotalCount int64 `json:"TotalCount"`
	}
	err = client.Call(ctx, "ListAssets", map[string]any{
		"PageNumber":  1,
		"PageSize":    1,
		"ProjectName": client.ProjectName(),
	}, &assetsOut)
	if err != nil {
		SetPlatformTotals(0, 0, err.Error())
		return
	}
	SetPlatformTotals(assetsOut.TotalCount, groupTotal, "")

	// 预警：>= WarnPercent 时每小时最多一条告警。
	settings := system_setting.GetArkAssetLibrarySettings()
	if settings.PlatformMaxAssets > 0 {
		snap := GetPlatformTotalsSnapshot()
		if snap.PlatformAssets >= int64(settings.PlatformMaxAssets)*int64(settings.WarnPercent)/100 {
			warnMu.Lock()
			if time.Now().Unix()-lastWarnAt >= 3600 {
				lastWarnAt = time.Now().Unix()
				common.SysError(fmt.Sprintf("ark asset: 平台素材容量已达 %d%%（%d/%d）",
					settings.WarnPercent, snap.PlatformAssets, settings.PlatformMaxAssets))
			}
			warnMu.Unlock()
		}
	}
}

var (
	warnMu     sync.Mutex
	lastWarnAt int64
)

// gcAutoAssets 每 1h：source=auto 且超过保留天数未使用 → 上游删除 + 本地软删 + 清缓存键。
// 每轮循环取批（每批 200），直到不足一批或累计 10 批——积压多时一轮清完大头，
// 不至于每次只啃 200 条永远追不上。
func gcAutoAssets() {
	settings := system_setting.GetArkAssetLibrarySettings()
	days := settings.AutoAssetRetentionDays
	if days <= 0 {
		days = 7
	}
	cutoff := time.Now().Unix() - int64(days)*86400
	for batch := 0; batch < 10; batch++ {
		var rows []model.ArkAsset
		// LastUsedAt 为 0 用 CreatedAt：在 SQL 里用 COALESCE 三库兼容。
		model.DB.Where("source = ? AND COALESCE(NULLIF(last_used_at, 0), created_at) < ?",
			model.ArkAssetSourceAuto, cutoff).Limit(200).Find(&rows)
		for i := range rows {
			gcOneAutoAsset(&rows[i])
		}
		if len(rows) < 200 {
			break
		}
	}
}

func gcOneAutoAsset(row *model.ArkAsset) {
	api, _, err := APIForScope(row.ScopeHash)
	if err != nil {
		// 找不到 scope 客户端（渠道已删/凭据轮换）：跳过并保留本地行——删了本地行
		// 上游对象就成永久泄漏；行留着，渠道恢复后下一轮还能清。
		common.SysLog("ark asset: gc skip " + row.UpstreamAssetId + ": scope client unavailable: " + err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	derr := api.DeleteAsset(ctx, row.UpstreamAssetId)
	cancel()
	if derr != nil && !IsNotFoundErr(derr) {
		common.SysLog("ark asset: gc delete upstream failed for " + row.UpstreamAssetId + ": " + derr.Error())
		return
	}
	model.DB.Delete(&model.ArkAsset{}, row.Id)
	if row.CacheKey != "" {
		deleteAssetIDCache(row.CacheKey)
	}
}

// cleanExpiredLivenessSessions 每 1d：清理过期 7 天以上的会话（TokenEnc 置空）。
func cleanExpiredLivenessSessions() {
	cutoff := time.Now().Unix() - 7*86400
	model.DB.Model(&model.ArkLivenessSession{}).
		Where("expires_at < ? AND token_enc != ''", cutoff).
		Updates(map[string]any{"token_enc": "", "status": model.ArkLivenessStatusExpired})
}

// registerLegacyGroups 每 5min：托管 scope 下发现 new-api-channel- 前缀的旧版渠道组，
// 幂等登记为 user_id=0、source=legacy（只读展示，不计配额，不删除不迁移）。
func registerLegacyGroups() {
	client, scope, _, err := HostingAPI()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out struct {
		Items []struct {
			ID   string `json:"Id"`
			Name string `json:"Name"`
		} `json:"Items"`
	}
	err = client.Call(ctx, "ListAssetGroups", map[string]any{
		"Filter":      map[string]any{"GroupType": model.ArkAssetGroupTypeAIGC, "Name": "new-api-channel-"},
		"PageNumber":  1,
		"PageSize":    100,
		"ProjectName": client.ProjectName(),
	}, &out)
	if err != nil {
		return
	}
	scopeHash := HashScope(scope)
	for _, it := range out.Items {
		if !strings.HasPrefix(it.Name, "new-api-channel-") {
			continue
		}
		var existing model.ArkAssetGroup
		err := model.DB.Where("scope_hash = ? AND upstream_group_id = ?", scopeHash, it.ID).First(&existing).Error
		if err == nil {
			continue
		}
		row := model.ArkAssetGroup{
			UserId:          0,
			ScopeHash:       scopeHash,
			UpstreamGroupId: it.ID,
			GroupType:       model.ArkAssetGroupTypeAIGC,
			Source:          model.ArkAssetSourceLegacy,
			Name:            it.Name,
		}
		if err := upsertLocalGroup(&row); err != nil {
			common.SysLog("ark asset: register legacy group failed: " + err.Error())
		}
	}
}

// deleteAssetIDCache 删除自动入库的 hybrid 缓存键。缓存命名空间在 arkasset 包内部，
// 这里只能尽力而为：key 是 digest 值，进程内缓存条目随 TTL 自然过期也可接受，
// 但 Redis 条目要活 24h——已删素材被复用会得到上游 NotFound 而失败，必须删。
func deleteAssetIDCache(cacheKey string) {
	arkasset.DeleteCachedAssetID(cacheKey)
}
