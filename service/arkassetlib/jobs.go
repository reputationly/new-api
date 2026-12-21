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
	// 退款是资金操作：RefundAsset 瞬时失败会把 refunded 放回 false，必须有人重试。
	// 与素材库总开关无关（关掉功能也要把欠用户的钱退完）。
	go jobLoop(30*time.Second, retryFailedRefunds, false)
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
	// 24h 卡单兜底必须先于游标批次执行：游标查询带 7 天下界，当只剩 7 天以上的
	// Processing 行时它为空；若把兜底放在 "len(rows)==0 提前 return" 之后，这些
	// 行就永远等不到 ProcessingTimeout，用户的钱也永远退不回来。
	markProcessingTimeouts()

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
}

// stuckAssetStatus 查一张超时素材的上游状态（测试替换）。无法确认时必须保留
// Processing 下轮再试——把实际 Active 的素材标失败并退款，之后它又可能被
// ListAssets 刷新成 Active，等于白送一个素材。
var stuckAssetStatus = func(scopeHash, upstreamID string) (*arkasset.Asset, error) {
	api, _, err := APIForScope(scopeHash)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return api.GetAsset(ctx, upstreamID)
}

// markProcessingTimeouts 24h 卡单兜底：先向上游确认，再按确认结果落终态。
// 与游标分页独立，每轮都跑（只取 100 条，30s 一轮足够）。
func markProcessingTimeouts() {
	timeoutCutoff := time.Now().Unix() - 24*3600
	var stuck []model.ArkAsset
	model.DB.Where("status = ? AND source IN ? AND created_at < ?",
		model.ArkAssetStatusProcessing, []string{model.ArkAssetSourceApi, model.ArkAssetSourceUpload}, timeoutCutoff).
		Order("id asc").Limit(100).Find(&stuck)
	for i := range stuck {
		row := &stuck[i]
		asset, err := stuckAssetStatus(row.ScopeHash, row.UpstreamAssetId)
		if err != nil && !IsNotFoundErr(err) {
			common.SysLog("ark asset: timeout confirm failed for " + row.UpstreamAssetId + ": " + err.Error())
			continue
		}
		if err == nil && asset.Status == model.ArkAssetStatusActive {
			model.DB.Model(&model.ArkAsset{}).
				Where("id = ? AND status = ?", row.Id, model.ArkAssetStatusProcessing).
				Update("status", model.ArkAssetStatusActive)
			continue
		}
		failCode, failMessage := "ProcessingTimeout", "素材处理超时"
		if err == nil && asset.Status == model.ArkAssetStatusFailed {
			if asset.Error.Code != "" {
				failCode = truncateStr(asset.Error.Code, 255)
			}
			if asset.Error.Message != "" {
				failMessage = truncateStr(asset.Error.Message, 255)
			}
		}
		// 条件更新抢占：与 refreshOneAsset / 退款重试并发时只有一轮能落终态。
		res := model.DB.Model(&model.ArkAsset{}).
			Where("id = ? AND status = ?", row.Id, model.ArkAssetStatusProcessing).
			Updates(map[string]any{
				"status":       model.ArkAssetStatusFailed,
				"fail_code":    failCode,
				"fail_message": failMessage,
			})
		if res.Error != nil {
			common.SysLog("ark asset: mark processing-timeout failed: " + res.Error.Error())
			continue
		}
		if res.RowsAffected == 0 {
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

// retryFailedRefunds 每 30s 重试未完成的退款。RefundAsset 出错时会把
// refunded 放回 false 等下一轮；没有这轮扫描，这笔钱就再也不会退。
// Unscoped：上游 NotFound 的对账路径会先软删再退款，软删行同样要重试。
func retryFailedRefunds() {
	var rows []model.ArkAsset
	model.DB.Unscoped().
		Where("status = ? AND charged_quota > 0 AND refunded = ? AND source IN ?",
			model.ArkAssetStatusFailed, false, []string{model.ArkAssetSourceApi, model.ArkAssetSourceUpload}).
		Order("id asc").Limit(100).Find(&rows)
	for i := range rows {
		if _, err := RefundAsset(&rows[i]); err != nil {
			common.SysError(fmt.Sprintf("ark asset: retry failed refund for asset %d: %s", rows[i].Id, err.Error()))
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
			res := model.DB.Delete(&model.ArkAsset{}, row.Id)
			RecordLocalDelete(res.RowsAffected)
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

	var groupTotal, assetTotal int64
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

		// 官方 ListAssets 的 Filter.GroupType 必填，按类型分别统计后求和。
		var assetsOut struct {
			TotalCount int64 `json:"TotalCount"`
		}
		err = client.Call(ctx, "ListAssets", map[string]any{
			"Filter":      map[string]any{"GroupType": gt},
			"PageNumber":  1,
			"PageSize":    1,
			"ProjectName": client.ProjectName(),
		}, &assetsOut)
		if err != nil {
			SetPlatformTotals(0, 0, err.Error())
			return
		}
		assetTotal += assetsOut.TotalCount
	}
	SetPlatformTotals(assetTotal, groupTotal, "")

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
	res := model.DB.Delete(&model.ArkAsset{}, row.Id)
	if res.Error != nil || res.RowsAffected != 1 {
		if res.Error != nil {
			common.SysLog("ark asset: gc local delete failed for " + row.UpstreamAssetId + ": " + res.Error.Error())
		}
		return
	}
	RecordLocalDelete(1)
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
