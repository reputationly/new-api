package controller

import (
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// 素材库网页接口（规格 §12 用户侧）。全部走项目统一的 {success,message,data} 约定。

func arkSelfPrincipal(c *gin.Context) arkassetlib.Principal {
	userId := c.GetInt("id")
	ownerId, readOnly, err := arkassetlib.EffectiveOwnerId(userId)
	if err != nil {
		ownerId = userId
	}
	p := arkassetlib.Principal{UserId: userId, OwnerId: ownerId, ReadOnly: readOnly}
	if uc, err := model.GetUserCache(ownerId); err == nil {
		p.Group = uc.Group
	}
	return p
}

func arkSelfEnv(c *gin.Context) (*arkassetlib.ActionEnv, *arkassetlib.ActionError) {
	return arkassetlib.PrepareEnv(c, arkSelfPrincipal(c))
}

func arkFail(c *gin.Context, ae *arkassetlib.ActionError) {
	c.JSON(http.StatusOK, gin.H{"success": false, "message": ae.Code + ": " + ae.Message})
}

func arkOK(c *gin.Context, data any) {
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "", "data": data})
}

// ArkAssetSelfStatus GET /api/ark-asset/self/status
func ArkAssetSelfStatus(c *gin.Context) {
	settings := system_setting.GetArkAssetLibrarySettings()
	eli := arkassetlib.Eligibility(c.GetInt("id"))
	quota := arkassetlib.ResolveQuota(eli.OwnerId, func() string {
		if uc, err := model.GetUserCache(eli.OwnerId); err == nil {
			return uc.Group
		}
		return ""
	}())
	hostingReady := false
	if settings.HostingChannelId != 0 {
		if ch, err := model.GetChannelById(settings.HostingChannelId, true); err == nil {
			hostingReady = arkassetlib.HostingRequirementsOK(ch)
		}
	}
	groupRatio := 0.0
	if uc, err := model.GetUserCache(eli.OwnerId); err == nil {
		groupRatio = groupRatioOf(uc.Group)
	}
	arkOK(c, gin.H{
		"enabled":           eli.Enabled,
		"eligible":          eli.Eligible,
		"source":            eli.Source,
		"kyc_status":        eli.KycStatus,
		"enterprise_status": eli.EnterpriseStatus,
		"frozen":            eli.Frozen,
		"grant_expired":     eli.GrantExpired,
		"grant_expires_at":  eli.GrantExpiresAt,
		"read_only":         eli.ReadOnly,
		"quota": gin.H{
			"max_groups":        quota.MaxGroups,
			"max_assets":        quota.MaxAssets,
			"create_per_minute": quota.CreatePerMinute,
			"liveness_per_day":  quota.LivenessPerDay,
		},
		"usage": gin.H{
			"groups":         arkassetlib.GroupUsage(eli.OwnerId),
			"assets":         arkassetlib.AssetUsage(eli.OwnerId),
			"liveness_today": arkassetlib.LivenessTodayUsage(eli.OwnerId),
		},
		"platform_tight":   arkassetlib.PlatformTight(),
		"platform_full":    arkassetlib.PlatformFull(),
		"has_library":      arkSelfHasLibrary(eli.OwnerId),
		"hosting_ready":    hostingReady,
		"liveness_enabled": settings.LivenessEnabled,
		"prices": gin.H{
			"create_asset": settings.CreateAssetPrice,
			"liveness":     settings.LivenessPrice,
			"group_ratio":  groupRatio,
		},
		"endpoint":      system_setting.ServerAddress,
		"upload_limits": arkassetlib.UploadLimitsMB(),
	})
}

func groupRatioOf(group string) float64 {
	return ratio_setting.GetGroupRatio(group)
}

// arkSelfGroupDTO 自助列表的组响应。不回 scope_hash（内部隔离键，前端不需要）。
type arkSelfGroupDTO struct {
	Id              int    `json:"id"`
	UpstreamGroupId string `json:"upstream_group_id"`
	GroupType       string `json:"group_type"`
	Source          string `json:"source"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	AssetCount      int64  `json:"asset_count"`
	ProcessingCount int64  `json:"processing_count"`
	LastUsedAt      int64  `json:"last_used_at"`
	CreatedAt       int64  `json:"created_at"`
	UpdatedAt       int64  `json:"updated_at"`
}

// hostingScopeHashOrEmpty 托管 scope hash；托管未配置时返回空串。
func hostingScopeHashOrEmpty() string {
	hash, err := arkassetlib.HostingScopeHash()
	if err != nil {
		return ""
	}
	return hash
}

// arkSelfHasLibrary 托管 scope 下是否有任何本人素材组（含自动入库与真人认证）。
// 认证失效的用户据此仍能进入主界面查看/删除已有素材，而不是落到「去认证」空状态。
func arkSelfHasLibrary(ownerId int) bool {
	scopeHash := hostingScopeHashOrEmpty()
	if scopeHash == "" || ownerId <= 0 {
		return false
	}
	var n int64
	model.DB.Model(&model.ArkAssetGroup{}).Where("user_id = ? AND scope_hash = ?", ownerId, scopeHash).Limit(1).Count(&n)
	return n > 0
}

// ArkAssetSelfListGroups GET /groups?type=&source=&keyword=&p=&page_size=
// 只展示托管 scope 下的组（与 Action 接口可见范围一致）；托管未配置时返回空列表。
func ArkAssetSelfListGroups(c *gin.Context) {
	eli := arkassetlib.Eligibility(c.GetInt("id"))
	p, pageSize := pageParams(c)
	scopeHash := hostingScopeHashOrEmpty()
	if scopeHash == "" {
		arkOK(c, gin.H{"items": []arkSelfGroupDTO{}, "total": 0, "page": p, "page_size": pageSize})
		return
	}
	q := model.DB.Model(&model.ArkAssetGroup{}).Where("user_id = ? AND scope_hash = ?", eli.OwnerId, scopeHash)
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

	// 素材计数一次分组聚合（避免 N+1）。
	type cntRow struct {
		UpstreamGroupId string
		AssetCount      int64
		ProcessingCount int64
		LastUsedAt      int64
	}
	counts := map[string]cntRow{}
	if len(rows) > 0 {
		ids := make([]string, 0, len(rows))
		for _, r := range rows {
			ids = append(ids, r.UpstreamGroupId)
		}
		var cntRows []cntRow
		model.DB.Model(&model.ArkAsset{}).
			Select("upstream_group_id, COUNT(*) AS asset_count, SUM(CASE WHEN status = 'Processing' THEN 1 ELSE 0 END) AS processing_count, MAX(last_used_at) AS last_used_at").
			Where("user_id = ? AND scope_hash = ? AND upstream_group_id IN ?", eli.OwnerId, scopeHash, ids).
			Group("upstream_group_id").Scan(&cntRows)
		for _, cr := range cntRows {
			counts[cr.UpstreamGroupId] = cr
		}
	}
	items := make([]arkSelfGroupDTO, 0, len(rows))
	for _, r := range rows {
		cr := counts[r.UpstreamGroupId]
		items = append(items, arkSelfGroupDTO{
			Id:              r.Id,
			UpstreamGroupId: r.UpstreamGroupId,
			GroupType:       r.GroupType,
			Source:          r.Source,
			Name:            r.Name,
			Description:     r.Description,
			AssetCount:      cr.AssetCount,
			ProcessingCount: cr.ProcessingCount,
			LastUsedAt:      cr.LastUsedAt,
			CreatedAt:       r.CreatedAt,
			UpdatedAt:       r.UpdatedAt,
		})
	}
	arkOK(c, gin.H{"items": items, "total": total, "page": p, "page_size": pageSize})
}

// ArkAssetSelfCreateGroup POST /groups {name,description}
func ArkAssetSelfCreateGroup(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "请求体格式错误", http.StatusBadRequest))
		return
	}
	raw, ae := env.CreateAssetGroup(c.Request.Context(), c, map[string]any{
		"Name": req.Name, "Description": req.Description, "GroupType": model.ArkAssetGroupTypeAIGC,
	})
	if ae != nil {
		arkFail(c, ae)
		return
	}
	var result struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &result)
	arkOK(c, gin.H{"id": result.ID})
}

// arkLocalGroupOwnedOrErr 同上，但把「托管未配置」与「不存在」区分开。
func arkLocalGroupOwnedOrErr(c *gin.Context, upstreamID string) (*model.ArkAssetGroup, *arkassetlib.ActionError) {
	scopeHash := hostingScopeHashOrEmpty()
	if scopeHash == "" {
		return nil, arkassetlib.NewActionError(arkassetlib.CodeHostingNotConfigured, "素材库服务未配置", http.StatusServiceUnavailable)
	}
	eli := arkassetlib.Eligibility(c.GetInt("id"))
	var g model.ArkAssetGroup
	if err := model.DB.Where("user_id = ? AND scope_hash = ? AND upstream_group_id = ?", eli.OwnerId, scopeHash, upstreamID).First(&g).Error; err != nil {
		return nil, arkassetlib.NewActionError(arkassetlib.CodeNotFoundAssetGroup, "素材组不存在", http.StatusNotFound)
	}
	return &g, nil
}

// ArkAssetSelfUpdateGroup PUT /groups/:gid {name,description}
func ArkAssetSelfUpdateGroup(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	gid := c.Param("gid")
	if _, ae := arkLocalGroupOwnedOrErr(c, gid); ae != nil {
		arkFail(c, ae)
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "请求体格式错误", http.StatusBadRequest))
		return
	}
	_, ae = env.UpdateAssetGroup(c.Request.Context(), map[string]any{
		"Id": gid, "Name": req.Name, "Description": req.Description,
	})
	if ae != nil {
		arkFail(c, ae)
		return
	}
	arkOK(c, gin.H{"id": gid})
}

// ArkAssetSelfDeleteGroup DELETE /groups/:gid
func ArkAssetSelfDeleteGroup(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	gid := c.Param("gid")
	if _, ae := arkLocalGroupOwnedOrErr(c, gid); ae != nil {
		arkFail(c, ae)
		return
	}
	_, ae = env.DeleteAssetGroup(c.Request.Context(), map[string]any{"Id": gid})
	if ae != nil {
		arkFail(c, ae)
		return
	}
	arkOK(c, gin.H{"id": gid})
}

// ArkAssetSelfListGroupAssets GET /groups/:gid/assets?status=&p=&page_size=
// 上游 ListAssets（含临时 URL 供缩略图）。
func ArkAssetSelfListGroupAssets(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	gid := c.Param("gid")
	group, ae := arkLocalGroupOwnedOrErr(c, gid)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	p, pageSize := pageParams(c)
	// 官方 ListAssets 的 Filter.GroupType 必填；用本地登记的类型，legacy 组按 AIGC。
	groupType := group.GroupType
	if groupType == "" {
		groupType = model.ArkAssetGroupTypeAIGC
	}
	filter := map[string]any{"GroupIds": []any{gid}, "GroupType": groupType}
	if st := c.Query("status"); st != "" {
		filter["Statuses"] = []any{st}
	}
	raw, ae := env.ListAssets(c.Request.Context(), map[string]any{
		"Filter": filter, "PageNumber": p, "PageSize": pageSize,
	})
	if ae != nil {
		arkFail(c, ae)
		return
	}
	var result map[string]any
	_ = common.Unmarshal(raw, &result)
	arkOK(c, result)
}

// ArkAssetSelfCreateAssets POST /assets {group_id, urls[], name?}（逐个，返回每项结果）
func ArkAssetSelfCreateAssets(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	var req struct {
		GroupID   string   `json:"group_id"`
		URLs      []string `json:"urls"`
		Name      string   `json:"name"`
		AssetType string   `json:"asset_type"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.GroupID == "" || len(req.URLs) == 0 {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "group_id 与 urls 必填", http.StatusBadRequest))
		return
	}
	if req.AssetType != "" && !arkassetlib.ValidAssetType(req.AssetType) {
		arkFail(c, arkassetlib.NewActionError("InvalidParameter.AssetType", "asset_type 必须为 Image|Video|Audio", http.StatusBadRequest))
		return
	}
	type itemResult struct {
		URL     string `json:"url"`
		Id      string `json:"id,omitempty"`
		Code    string `json:"code,omitempty"`
		Message string `json:"message,omitempty"`
	}
	items := make([]itemResult, 0, len(req.URLs))
	for _, u := range req.URLs {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		// asset_type 显式传入时以它为准；不传按扩展名推断，认不出则报错（不默默当图片）。
		assetType := req.AssetType
		if assetType == "" {
			assetType = arkassetlib.GuessAssetTypeFromURL(u)
		}
		if assetType == "" {
			items = append(items, itemResult{URL: u, Code: "InvalidParameter.AssetType",
				Message: "无法从链接识别素材类型（" + arkassetlib.SupportedFormatsHint + "），请在请求中传 asset_type"})
			continue
		}
		id, _, ae := env.CreateAssetCore(c.Request.Context(), c, req.GroupID, u, assetType, req.Name, model.ArkAssetSourceApi, "", "")
		if ae != nil {
			items = append(items, itemResult{URL: u, Code: ae.Code, Message: ae.Message})
		} else {
			items = append(items, itemResult{URL: u, Id: id})
		}
	}
	arkOK(c, gin.H{"items": items})
}

// ArkAssetSelfUpload POST /assets/upload（multipart，同 §11.5）
func ArkAssetSelfUpload(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	if ae := uploadGate(env); ae != nil {
		arkFail(c, ae)
		return
	}
	if err := c.Request.ParseMultipartForm(32 << 20); err != nil {
		arkFail(c, arkassetlib.NewActionError("InvalidParameter.Multipart", "multipart parse failed", http.StatusBadRequest))
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	groupID := c.PostForm("group_id")
	if groupID == "" {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "group_id 必填", http.StatusBadRequest))
		return
	}
	name := c.PostForm("name")
	form := c.Request.MultipartForm
	if form == nil || len(form.File["file"]) == 0 {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "file 必填", http.StatusBadRequest))
		return
	}
	headers := form.File["file"]
	if len(headers) > 10 {
		arkFail(c, arkassetlib.NewActionError("InvalidParameter.File", "一次最多上传 10 个文件", http.StatusBadRequest))
		return
	}
	files := make([]arkassetlib.UploadedFile, 0, len(headers))
	for _, fh := range headers {
		f, err := fh.Open()
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, 201*1024*1024))
		f.Close()
		if err != nil {
			continue
		}
		files = append(files, arkassetlib.NewUploadedFile(fh.Filename, data))
	}
	results := arkassetlib.ProcessUpload(env, c.Request.Context(), c, groupID, name, files)
	arkOK(c, gin.H{"items": results})
}

// ArkAssetSelfGetAsset GET /assets/:aid
func ArkAssetSelfGetAsset(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	raw, ae := env.GetAsset(c.Request.Context(), map[string]any{"Id": c.Param("aid")})
	if ae != nil {
		arkFail(c, ae)
		return
	}
	var result map[string]any
	_ = common.Unmarshal(raw, &result)
	arkOK(c, result)
}

// ArkAssetSelfUpdateAsset PUT /assets/:aid {name}
func ArkAssetSelfUpdateAsset(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeMissingParameter, "请求体格式错误", http.StatusBadRequest))
		return
	}
	_, ae = env.UpdateAsset(c.Request.Context(), map[string]any{"Id": c.Param("aid"), "Name": req.Name})
	if ae != nil {
		arkFail(c, ae)
		return
	}
	arkOK(c, gin.H{"id": c.Param("aid")})
}

// ArkAssetSelfDeleteAsset DELETE /assets/:aid
func ArkAssetSelfDeleteAsset(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	_, ae = env.DeleteAsset(c.Request.Context(), map[string]any{"Id": c.Param("aid")})
	if ae != nil {
		arkFail(c, ae)
		return
	}
	arkOK(c, gin.H{"id": c.Param("aid")})
}

func pageParams(c *gin.Context) (int, int) {
	p, _ := strconv.Atoi(c.DefaultQuery("p", "1"))
	if p < 1 {
		p = 1
	}
	pageSize, _ := strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return p, pageSize
}
