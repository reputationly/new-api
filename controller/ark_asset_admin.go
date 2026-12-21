package controller

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// 素材库管理接口（规格 §12 管理员侧）。

func maskKey(key string) string {
	if len(key) <= 8 {
		if key == "" {
			return ""
		}
		return "****"
	}
	return key[:4] + "****" + key[len(key)-4:]
}

// ArkAssetAdminHostingCandidates GET /hosting-candidates
func ArkAssetAdminHostingCandidates(c *gin.Context) {
	var channels []*model.Channel
	if err := model.DB.Where("type IN ?", []int{constant.ChannelTypeDoubaoVideo, constant.ChannelTypeVolcEngine}).
		Find(&channels).Error; err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeInternalServiceError, "查询失败", http.StatusBadGateway))
		return
	}
	items := make([]gin.H, 0)
	for _, ch := range channels {
		settings := ch.GetOtherSettings()
		// 只暴露真正开了「参考图/参考视频先入素材库」的渠道；否则托管选了也不会
		// 自动入库，用户还会以为素材库已生效。
		if !settings.ArkAssetEnabled {
			continue
		}
		backend := arkassetlib.ResolveBackend(settings, ch.GetBaseURL())
		if backend.Protocol != "ark-action" {
			continue
		}
		if !arkassetlib.HostingRequirementsOK(ch) {
			continue
		}
		project := strings.TrimSpace(settings.ArkAssetProjectName)
		if project == "" {
			project = "default"
		}
		items = append(items, gin.H{
			"id":           ch.Id,
			"name":         ch.Name,
			"type":         ch.Type,
			"status":       ch.Status,
			"key_masked":   maskKey(ch.Key),
			"access_key":   maskKey(settings.ArkAssetAccessKey),
			"project_name": project,
			"endpoint":     backend.Endpoint,
			"protocol":     backend.Protocol,
			"auth_mode":    arkassetlib.EffectiveAuthMode(settings),
		})
	}
	arkOK(c, gin.H{"items": items})
}

// ArkAssetAdminVerify POST /verify {channel_id}
func ArkAssetAdminVerify(c *gin.Context) {
	var req struct {
		ChannelId int `json:"channel_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.ChannelId == 0 {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "channel_id 必填", http.StatusBadRequest))
		return
	}
	ch, err := model.GetChannelById(req.ChannelId, true)
	if err != nil {
		arkFail(c, arkassetlib.NewActionError("NotFound.Channel", "渠道不存在", http.StatusNotFound))
		return
	}
	settings := ch.GetOtherSettings()
	backend := arkassetlib.ResolveBackend(settings, ch.GetBaseURL())
	httpClient := service.GetHttpClient()
	if proxy := ch.GetSetting().Proxy; proxy != "" {
		if pc, perr := service.NewProxyHttpClient(proxy); perr == nil {
			httpClient = pc
		}
	}
	api, _, err := arkassetlib.BuildAPI(backend, settings, ch.Key, httpClient)
	if err != nil {
		arkOK(c, gin.H{"ok": false, "error": err.Error()})
		return
	}
	client, ok := api.(interface {
		Call(ctx context.Context, action string, in, out any) error
	})
	if !ok {
		arkOK(c, gin.H{"ok": false, "error": "该渠道不是方舟 Action 协议"})
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	project := strings.TrimSpace(settings.ArkAssetProjectName)
	if project == "" {
		project = "default"
	}
	countGroups := func(gt string) (int64, error) {
		var out struct {
			TotalCount int64 `json:"TotalCount"`
		}
		err := client.Call(ctx, "ListAssetGroups", map[string]any{
			"Filter":      map[string]any{"GroupType": gt},
			"PageNumber":  1,
			"PageSize":    1,
			"ProjectName": project,
		}, &out)
		return out.TotalCount, err
	}
	aigc, err := countGroups(model.ArkAssetGroupTypeAIGC)
	if err != nil {
		arkOK(c, gin.H{"ok": false, "error": err.Error()})
		return
	}
	liveness, err := countGroups(model.ArkAssetGroupTypeLivenessFace)
	if err != nil {
		arkOK(c, gin.H{"ok": false, "error": err.Error()})
		return
	}
	// 火山官方 ListAssets 的 Filter.GroupType 是必填项（Jieyun 等兼容网关不校验），
	// 必须按两种组类型分别统计再求和。
	var assetsTotal int64
	for _, gt := range []string{model.ArkAssetGroupTypeAIGC, model.ArkAssetGroupTypeLivenessFace} {
		var assetsOut struct {
			TotalCount int64 `json:"TotalCount"`
		}
		err = client.Call(ctx, "ListAssets", map[string]any{
			"Filter":      map[string]any{"GroupType": gt},
			"PageNumber":  1,
			"PageSize":    1,
			"ProjectName": project,
		}, &assetsOut)
		if err != nil {
			arkOK(c, gin.H{"ok": false, "error": err.Error()})
			return
		}
		assetsTotal += assetsOut.TotalCount
	}
	arkOK(c, gin.H{
		"ok":              true,
		"aigc_groups":     aigc,
		"liveness_groups": liveness,
		"assets":          assetsTotal,
	})
}

// ArkAssetAdminUsage GET /usage
func ArkAssetAdminUsage(c *gin.Context) {
	arkOK(c, arkassetlib.GetPlatformTotalsSnapshot())
}

// ArkAssetAdminReconcile POST /reconcile（立即对账）
func ArkAssetAdminReconcile(c *gin.Context) {
	arkassetlib.ReconcilePlatformTotals()
	arkOK(c, arkassetlib.GetPlatformTotalsSnapshot())
}

// ArkAssetAdminFaceDetectTest POST /face-detect-test（智能入库「测试识别」）。
// 复用识别链路的同一函数，不读也不写识别缓存。
func ArkAssetAdminFaceDetectTest(c *gin.Context) {
	var req struct {
		URL string `json:"url"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.URL) == "" {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "url 必填", http.StatusBadRequest))
		return
	}
	settings := system_setting.GetArkAssetLibrarySettings()
	if strings.TrimSpace(settings.FaceDetectModel) == "" || settings.FaceDetectTokenId <= 0 {
		arkFail(c, arkassetlib.NewActionError("InvalidParameter.FaceDetect", "识别模型或平台内部令牌未配置", http.StatusBadRequest))
		return
	}
	tokenKey := arkassetlib.FaceDetectTokenKeyForTest(settings.FaceDetectTokenId)
	if tokenKey == "" {
		arkFail(c, arkassetlib.NewActionError("InvalidParameter.FaceDetect", "平台内部令牌不存在、未启用或不属于管理员账号", http.StatusBadRequest))
		return
	}
	timeout := settings.FaceDetectTimeoutSeconds
	if timeout <= 0 {
		timeout = 15
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Duration(timeout)*time.Second)
	defer cancel()
	start := time.Now()
	data, mime, dlErr := arkassetlib.SmartDownloadForTest(ctx, req.URL)
	var imageData []byte
	if dlErr == nil {
		imageData = data
	}
	face, definite, raw, err := arkassetlib.DetectRealFace(ctx, tokenKey, settings.FaceDetectModel, req.URL, imageData, mime)
	elapsed := time.Since(start).Seconds()
	if len(raw) > 500 {
		raw = raw[:500]
	}
	out := gin.H{
		"elapsed_seconds": elapsed,
		"raw_output":      raw,
		"cache_hit":       false,
	}
	if dlErr != nil {
		out["download_error"] = dlErr.Error()
	}
	if err != nil {
		out["error"] = err.Error()
	} else if definite {
		out["real_face"] = face
	}
	arkOK(c, out)
}

// ArkAssetAdminGetUserPermission GET /users/:id/permission
func ArkAssetAdminGetUserPermission(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	eli := arkassetlib.Eligibility(id)
	override, _ := arkassetlib.GetOverride(eli.OwnerId)
	quota := arkassetlib.ResolveQuota(eli.OwnerId, func() string {
		if uc, err := model.GetUserCache(eli.OwnerId); err == nil {
			return uc.Group
		}
		return ""
	}())
	var audits []model.ArkAssetAuditLog
	model.DB.Where("target_user_id = ?", eli.OwnerId).Order("id desc").Limit(50).Find(&audits)
	arkOK(c, gin.H{
		"eligibility": gin.H{
			"enabled":           eli.Enabled,
			"eligible":          eli.Eligible,
			"source":            eli.Source,
			"kyc_status":        eli.KycStatus,
			"enterprise_status": eli.EnterpriseStatus,
			"frozen":            eli.Frozen,
			"grant_expired":     eli.GrantExpired,
			"grant_expires_at":  eli.GrantExpiresAt,
			"read_only":         eli.ReadOnly,
		},
		"override": override,
		"quota":    quota,
		"usage": gin.H{
			"groups":         arkassetlib.GroupUsage(eli.OwnerId),
			"assets":         arkassetlib.AssetUsage(eli.OwnerId),
			"liveness_today": arkassetlib.LivenessTodayUsage(eli.OwnerId),
		},
		"audits": audits,
	})
}

// ArkAssetAdminUpdateUserPermission PUT /users/:id/permission（备注必填，写审计）
func ArkAssetAdminUpdateUserPermission(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	var req struct {
		Granted         bool   `json:"granted"`
		GrantExpiresAt  int64  `json:"grant_expires_at"`
		Frozen          bool   `json:"frozen"`
		MaxGroups       *int   `json:"max_groups"`
		MaxAssets       *int   `json:"max_assets"`
		CreatePerMinute *int   `json:"create_per_minute"`
		LivenessPerDay  *int   `json:"liveness_per_day"`
		Remark          string `json:"remark"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "请求体格式错误", http.StatusBadRequest))
		return
	}
	if strings.TrimSpace(req.Remark) == "" {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "备注必填", http.StatusBadRequest))
		return
	}
	target, err := model.GetUserCache(id)
	if err != nil {
		arkFail(c, arkassetlib.NewActionError("NotFound.User", "用户不存在", http.StatusNotFound))
		return
	}
	// 子账号跟随主账号的素材库权限：给它写覆盖行没有意义（资格判定用的本来就是
	// 主账号的覆盖），放过去只会让管理员以为配置生效了。
	if target.ParentUserId > 0 {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeInvalidParameterPrefix+".User",
			fmt.Sprintf("子账号跟随主账号的素材库权限，请修改主账号 #%d", target.ParentUserId), http.StatusBadRequest))
		return
	}
	for _, q := range []*int{req.MaxGroups, req.MaxAssets, req.CreatePerMinute, req.LivenessPerDay} {
		if q != nil && *q < 0 {
			arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeInvalidParameterPrefix+".Quota", "配额不能为负数", http.StatusBadRequest))
			return
		}
	}
	before, _ := arkassetlib.GetOverride(id)
	beforeJSON, _ := common.Marshal(before)

	row := model.ArkAssetUserOverride{
		UserId:          id,
		Granted:         req.Granted,
		GrantExpiresAt:  req.GrantExpiresAt,
		Frozen:          req.Frozen,
		MaxGroups:       req.MaxGroups,
		MaxAssets:       req.MaxAssets,
		CreatePerMinute: req.CreatePerMinute,
		LivenessPerDay:  req.LivenessPerDay,
		Remark:          truncateStrLen(req.Remark, 255),
		OperatorId:      c.GetInt("id"),
	}
	var existing model.ArkAssetUserOverride
	err = model.DB.Where("user_id = ?", id).First(&existing).Error
	if err != nil {
		err = model.DB.Create(&row).Error
	} else {
		row.Id = existing.Id
		err = model.DB.Model(&model.ArkAssetUserOverride{}).Where("id = ?", existing.Id).Updates(map[string]any{
			"granted":           row.Granted,
			"grant_expires_at":  row.GrantExpiresAt,
			"frozen":            row.Frozen,
			"max_groups":        row.MaxGroups,
			"max_assets":        row.MaxAssets,
			"create_per_minute": row.CreatePerMinute,
			"liveness_per_day":  row.LivenessPerDay,
			"remark":            row.Remark,
			"operator_id":       row.OperatorId,
		}).Error
	}
	if err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeInternalServiceError, "保存失败: "+err.Error(), http.StatusBadGateway))
		return
	}
	after, _ := arkassetlib.GetOverride(id)
	afterJSON, _ := common.Marshal(after)
	model.DB.Create(&model.ArkAssetAuditLog{
		OperatorId:   c.GetInt("id"),
		TargetUserId: id,
		Action:       "update_permission",
		Before:       string(beforeJSON),
		After:        string(afterJSON),
		Remark:       truncateStrLen(req.Remark, 255),
	})
	arkOK(c, gin.H{"id": id})
}

// ArkAssetAdminListGroups GET /groups（筛选 user_id、type、source、status、keyword，分页）
func ArkAssetAdminListGroups(c *gin.Context) {
	p, pageSize := pageParams(c)
	q := model.DB.Model(&model.ArkAssetGroup{})
	if uid := c.Query("user_id"); uid != "" {
		if n, err := strconv.Atoi(uid); err == nil {
			q = q.Where("user_id = ?", n)
		}
	}
	if t := c.Query("type"); t != "" {
		q = q.Where("group_type = ?", t)
	}
	if s := c.Query("source"); s != "" {
		q = q.Where("source = ?", s)
	}
	if kw := strings.TrimSpace(c.Query("keyword")); kw != "" {
		q = q.Where("name LIKE ? ESCAPE '!'", "%"+arkassetlib.EscapeLike(kw)+"%")
	}
	var total int64
	q.Count(&total)
	var rows []model.ArkAssetGroup
	q.Order("id desc").Offset((p - 1) * pageSize).Limit(pageSize).Find(&rows)
	arkOK(c, gin.H{"items": rows, "total": total, "page": p, "page_size": pageSize})
}

// ArkAssetAdminListAssets GET /assets
func ArkAssetAdminListAssets(c *gin.Context) {
	p, pageSize := pageParams(c)
	q := model.DB.Model(&model.ArkAsset{})
	if uid := c.Query("user_id"); uid != "" {
		if n, err := strconv.Atoi(uid); err == nil {
			q = q.Where("user_id = ?", n)
		}
	}
	if t := c.Query("type"); t != "" {
		q = q.Where("asset_type = ?", t)
	}
	if s := c.Query("source"); s != "" {
		q = q.Where("source = ?", s)
	}
	if st := c.Query("status"); st != "" {
		q = q.Where("status = ?", st)
	}
	if kw := strings.TrimSpace(c.Query("keyword")); kw != "" {
		q = q.Where("name LIKE ? ESCAPE '!'", "%"+arkassetlib.EscapeLike(kw)+"%")
	}
	var total int64
	q.Count(&total)
	var rows []model.ArkAsset
	q.Order("id desc").Offset((p - 1) * pageSize).Limit(pageSize).Find(&rows)
	arkOK(c, gin.H{"items": rows, "total": total, "page": p, "page_size": pageSize})
}

// ArkAssetAdminDeleteGroup DELETE /groups/:id（转发上游删除，NotFound 视为成功）
func ArkAssetAdminDeleteGroup(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	var row model.ArkAssetGroup
	if err := model.DB.First(&row, id).Error; err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeNotFoundAssetGroup, "素材组不存在", http.StatusNotFound))
		return
	}
	deleteUpstreamRows(c, row.ScopeHash, row.UpstreamGroupId, true)
	arkassetlib.EvictGroupAssetCachesByScope(row.ScopeHash, row.UpstreamGroupId)
	model.DB.Delete(&model.ArkAssetGroup{}, row.Id)
	res := model.DB.Where("scope_hash = ? AND upstream_group_id = ?", row.ScopeHash, row.UpstreamGroupId).Delete(&model.ArkAsset{})
	arkassetlib.RecordLocalDelete(res.RowsAffected)
	arkOK(c, gin.H{"id": id})
}

// ArkAssetAdminDeleteAsset DELETE /assets/:id
func ArkAssetAdminDeleteAsset(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	var row model.ArkAsset
	if err := model.DB.First(&row, id).Error; err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeNotFoundAsset, "素材不存在", http.StatusNotFound))
		return
	}
	deleteUpstreamRows(c, row.ScopeHash, row.UpstreamAssetId, false)
	arkassetlib.EvictAssetCache(row.CacheKey)
	res := model.DB.Delete(&model.ArkAsset{}, row.Id)
	arkassetlib.RecordLocalDelete(res.RowsAffected)
	arkOK(c, gin.H{"id": id})
}

// deleteUpstreamRows 尽力转发上游删除：NotFound 视为成功，其它错误只记日志
// （管理员删除的语义是先清本地，上游残留由对账/GC 兜底）。
func deleteUpstreamRows(c *gin.Context, scopeHash, upstreamID string, isGroup bool) {
	api, _, err := arkassetlib.APIForScope(scopeHash)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	var upErr error
	if isGroup {
		if client, ok := api.(interface {
			Call(ctx context.Context, action string, in, out any) error
		}); ok {
			upErr = client.Call(ctx, "DeleteAssetGroup", map[string]any{"Id": upstreamID}, nil)
		}
	} else {
		upErr = api.DeleteAsset(ctx, upstreamID)
	}
	// NotFound 类（上游已删）属正常收尾，静默；其它错误记日志便于排查上游残留。
	if upErr != nil && !arkassetlib.IsNotFoundErr(upErr) {
		common.SysLog("ark asset admin: upstream delete failed for " + upstreamID + ": " + upErr.Error())
	}
}
