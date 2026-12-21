package arkassetlib

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/moderation"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// ActionEnv 一次 Action 调用的执行环境：主体、资格、托管客户端与 scope。
type ActionEnv struct {
	Principal   Principal
	Eligibility EligibilityResult
	Client      *arkasset.Client
	Scope       string
	ScopeHash   string
	// SharedGroupID 该 scope 下唯一的共享 AIGC 组；读接口可能为空（尚未创建）。
	SharedGroupID string
	ProjectName   string // 托管渠道项目名（转发时强制）
}

// PrepareEnv 公共门槛：Enabled → 托管渠道 → 资格快照。不做 frozen/readOnly 判定
// （那是写类/读类各自的事）。gin 上下文仅用于日志与计费，可为 nil（后台任务）。
func PrepareEnv(c *gin.Context, p Principal) (*ActionEnv, *ActionError) {
	settings := system_setting.GetArkAssetLibrarySettings()
	if !settings.Enabled {
		return nil, NewActionError(CodeServiceDisabled, "素材库未开启", http.StatusForbidden)
	}
	client, scope, _, err := HostingAPI()
	if err != nil {
		return nil, NewActionError(CodeHostingNotConfigured, "素材库服务未配置", http.StatusServiceUnavailable)
	}
	eli := Eligibility(p.UserId)
	if !eli.GroupAllowed {
		return nil, NewActionError(CodeAccessDeniedGroup, "素材库未对当前账号分组开放", http.StatusForbidden)
	}
	if p.OwnerId == 0 {
		p.OwnerId = eli.OwnerId
	}
	if p.Group == "" {
		if uc, err := model.GetUserCache(p.OwnerId); err == nil {
			p.Group = uc.Group
		}
	}
	return &ActionEnv{
		Principal:     p,
		Eligibility:   eli,
		Client:        client,
		Scope:         scope,
		ScopeHash:     HashScope(scope),
		SharedGroupID: GetSharedGroupID(HashScope(scope)),
		ProjectName:   client.ProjectName(),
	}, nil
}

// gateWrite 写类操作门槛：eligible && !frozen && !readOnly。
func (env *ActionEnv) gateWrite() *ActionError {
	if !env.Eligibility.Eligible {
		return NewActionError(CodeCertificationRequired, "素材库需完成实名认证或企业认证；如需开通请联系管理员", http.StatusForbidden)
	}
	if env.Eligibility.Frozen {
		return NewActionError(CodeAccessDeniedFrozen, "素材库已被冻结", http.StatusForbidden)
	}
	if env.Eligibility.ReadOnly {
		return NewActionError(CodeAccessDeniedReadOnly, "子账号仅可查看主账号素材库", http.StatusForbidden)
	}
	return nil
}

// gateMutate 改/删类门槛：本人且 !readOnly（冻结仍可删除/查看）。
func (env *ActionEnv) gateMutate() *ActionError {
	if env.Eligibility.ReadOnly {
		return NewActionError(CodeAccessDeniedReadOnly, "子账号仅可查看主账号素材库", http.StatusForbidden)
	}
	return nil
}

// callUpstream 转发上游并做错误映射：4xx 业务错误原样透传，5xx/网络错误 → 502。
func (env *ActionEnv) callUpstream(ctx context.Context, action string, payload map[string]any, out any) *ActionError {
	// 请求里的 ProjectName 一律忽略，转发时强制用托管渠道项目名。
	if payload != nil {
		payload["ProjectName"] = env.ProjectName
	}
	err := env.Client.Call(ctx, action, payload, out)
	if err == nil {
		return nil
	}
	if apiErr, ok := asAPIError(err); ok {
		if apiErr.HTTPStatus >= 400 && apiErr.HTTPStatus < 500 && apiErr.Code != "" {
			// 上游 message 可能带厂商名/内部细节：客户端只给按 Code 映射的通用中文
			// 文案，原始 message 落服务端日志。
			common.SysLog("ark asset: upstream error " + apiErr.Code + ": " + apiErr.Message)
			return NewActionError(apiErr.Code, sanitizeUpstreamMessage(apiErr.Code), apiErr.HTTPStatus)
		}
	}
	return NewActionError(CodeInternalServiceError, "上游素材服务异常", http.StatusBadGateway)
}

func asAPIError(err error) (*arkasset.APIError, bool) {
	if err == nil {
		return nil, false
	}
	type causer interface{ Unwrap() error }
	for err != nil {
		if ae, ok := err.(*arkasset.APIError); ok {
			return ae, true
		}
		u, ok := err.(causer)
		if !ok {
			break
		}
		err = u.Unwrap()
	}
	return nil, false
}

// actionErrGroupNotFound 上游明确报组不存在（含 GroupId/NotFound），用于共享组重建重试。
func actionErrGroupNotFound(ae *ActionError) bool {
	if ae == nil {
		return false
	}
	if ae.Status == http.StatusNotFound {
		return true
	}
	c := strings.ToLower(ae.Code)
	return strings.Contains(c, "notfound") || strings.Contains(c, "groupid")
}

// RewriteProjectName 把 Result 里所有 ProjectName 字段值改写为 "default"。
func RewriteProjectName(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return raw
	}
	var v any
	if err := common.Unmarshal(raw, &v); err != nil {
		return raw
	}
	rewriteProjectNameValue(v)
	out, err := common.Marshal(v)
	if err != nil {
		return raw
	}
	return out
}

func rewriteProjectNameValue(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if k == "ProjectName" {
				if _, isStr := val.(string); isStr {
					t[k] = "default"
					continue
				}
			}
			rewriteProjectNameValue(val)
		}
	case []any:
		for _, item := range t {
			rewriteProjectNameValue(item)
		}
	}
}

// findLocalGroup 属主 + 上游组 ID 查本地组。
func (env *ActionEnv) findLocalGroup(upstreamGroupId string) (*model.ArkAssetGroup, error) {
	var g model.ArkAssetGroup
	err := model.DB.Where("user_id = ? AND scope_hash = ? AND upstream_group_id = ?",
		env.Principal.OwnerId, env.ScopeHash, upstreamGroupId).First(&g).Error
	if err != nil {
		return nil, err
	}
	return &g, nil
}

// findLocalAsset 属主 + 上游素材 ID 查本地素材。
func (env *ActionEnv) findLocalAsset(upstreamAssetId string) (*model.ArkAsset, error) {
	var a model.ArkAsset
	err := model.DB.Where("user_id = ? AND scope_hash = ? AND upstream_asset_id = ?",
		env.Principal.OwnerId, env.ScopeHash, upstreamAssetId).First(&a).Error
	if err != nil {
		return nil, err
	}
	return &a, nil
}

// ── CreateAssetGroup ───────────────────────────────────────────────────────

func (env *ActionEnv) CreateAssetGroup(ctx context.Context, c *gin.Context, in map[string]any) (json.RawMessage, *ActionError) {
	if ae := env.gateWrite(); ae != nil {
		return nil, ae
	}
	groupType, _ := in["GroupType"].(string)
	if groupType != model.ArkAssetGroupTypeAIGC {
		return nil, NewActionError("InvalidParameter.GroupType", "GroupType 必须为 AIGC", http.StatusBadRequest)
	}
	name, _ := in["Name"].(string)
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, NewActionError(CodeMissingParameter, "Name 必填", http.StatusBadRequest)
	}
	if len([]rune(name)) > 64 {
		return nil, NewActionError("InvalidParameter.Name", "Name 长度不能超过 64", http.StatusBadRequest)
	}
	description, _ := in["Description"].(string)
	description = truncateStr(description, 255)

	quota := ResolveQuota(env.Principal.OwnerId, env.Principal.Group)
	if quota.MaxGroups > 0 && GroupUsage(env.Principal.OwnerId) >= int64(quota.MaxGroups) {
		return nil, NewActionError(CodeQuotaExceededAssetGroup, "素材组数量已达上限", http.StatusForbidden)
	}
	if PlatformFull() {
		return nil, NewActionError(CodeQuotaExceededPlatform, "平台素材容量已满，暂停新增", http.StatusForbidden)
	}

	var raw json.RawMessage
	payload := map[string]any{
		"Name":        name,
		"Description": description,
		"GroupType":   groupType,
	}
	if ae := env.callUpstream(ctx, "CreateAssetGroup", payload, &raw); ae != nil {
		return nil, ae
	}
	var result struct {
		ID string `json:"Id"`
	}
	_ = common.Unmarshal(raw, &result)
	if result.ID != "" {
		row := model.ArkAssetGroup{
			UserId:          env.Principal.OwnerId,
			ScopeHash:       env.ScopeHash,
			UpstreamGroupId: result.ID,
			GroupType:       groupType,
			Source:          model.ArkAssetSourceApi,
			Name:            name,
			Description:     description,
		}
		if err := upsertLocalGroup(&row); err != nil {
			common.SysLog("ark asset: record group failed: " + err.Error())
		}
		RecordLocalCreate()
	}
	return raw, nil
}

// ── ListAssetGroups（本地分页 + 上游详情合并） ─────────────────────────────

func (env *ActionEnv) ListAssetGroups(ctx context.Context, in map[string]any) (json.RawMessage, *ActionError) {
	filter, _ := in["Filter"].(map[string]any)
	groupType, _ := filter["GroupType"].(string)
	if groupType != model.ArkAssetGroupTypeAIGC && groupType != model.ArkAssetGroupTypeLivenessFace {
		return nil, NewActionError("InvalidParameter.GroupType", "Filter.GroupType 必填（AIGC|LivenessFace）", http.StatusBadRequest)
	}
	pageNumber := intFromMap(in, "PageNumber", 1)
	pageSize := intFromMap(in, "PageSize", 20)
	if pageNumber < 1 {
		pageNumber = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		return nil, NewActionError("InvalidParameter.PageSize", "PageSize 不能超过 100", http.StatusBadRequest)
	}

	q := model.DB.Model(&model.ArkAssetGroup{}).
		Where("user_id = ? AND scope_hash = ? AND group_type = ?", env.Principal.OwnerId, env.ScopeHash, groupType)
	if name, ok := filter["Name"].(string); ok && name != "" {
		q = q.Where("name LIKE ? ESCAPE '!'", "%"+EscapeLike(name)+"%")
	}
	if ids := stringSliceFromMap(filter, "GroupIds"); len(ids) > 0 {
		q = q.Where("upstream_group_id IN ?", ids)
	}
	var total int64
	q.Count(&total)

	sortBy, _ := in["SortBy"].(string)
	sortOrder, _ := in["SortOrder"].(string)
	col := "created_at"
	if strings.EqualFold(sortBy, "UpdateTime") {
		col = "updated_at"
	}
	dir := "desc"
	if strings.EqualFold(sortOrder, "asc") || strings.EqualFold(sortOrder, "ascend") {
		dir = "asc"
	}
	var rows []model.ArkAssetGroup
	q.Order(col + " " + dir).Offset((pageNumber - 1) * pageSize).Limit(pageSize).Find(&rows)

	if len(rows) == 0 {
		out, _ := common.Marshal(map[string]any{"Items": []any{}, "TotalCount": total, "PageNumber": pageNumber, "PageSize": pageSize})
		return out, nil
	}
	pageIDs := make([]string, 0, len(rows))
	for _, r := range rows {
		pageIDs = append(pageIDs, r.UpstreamGroupId)
	}
	var raw json.RawMessage
	ae := env.callUpstream(ctx, "ListAssetGroups", map[string]any{
		"Filter":     map[string]any{"GroupType": groupType, "GroupIds": pageIDs},
		"PageNumber": 1,
		"PageSize":   len(pageIDs),
	}, &raw)
	if ae != nil {
		return nil, ae
	}
	var upstream struct {
		Items []map[string]any `json:"Items"`
	}
	_ = common.Unmarshal(raw, &upstream)
	byID := make(map[string]map[string]any, len(upstream.Items))
	for _, it := range upstream.Items {
		if id, ok := it["Id"].(string); ok {
			byID[id] = it
		}
	}
	// 上游批量列表的结果只当作"可能命中"的增强数据——界云等兼容网关会忽略
	// Filter.GroupIds 直接返回全量（甚至分页口径不同）。页内未命中的组逐个
	// GetAssetGroup 探详情（并发上限 8）：拿到详情就用它；仅 NotFound 类错误才
	// 本地软删；其它错误用本地行字段兜底组装，保证用户的组在列表里不丢。
	missing := make([]model.ArkAssetGroup, 0, len(rows))
	for _, r := range rows {
		if _, ok := byID[r.UpstreamGroupId]; !ok {
			missing = append(missing, r)
		}
	}
	probed := probeGroupsConcurrent(ctx, env, missing, 8)

	items := make([]any, 0, len(rows))
	for _, r := range rows {
		if it, ok := byID[r.UpstreamGroupId]; ok {
			items = append(items, it)
			continue
		}
		pr := probed[r.UpstreamGroupId]
		if pr.gone {
			evictGroupAssetCaches(env.Principal.OwnerId, env.ScopeHash, r.UpstreamGroupId)
			model.DB.Delete(&model.ArkAssetGroup{}, r.Id)
			res := model.DB.Where("user_id = ? AND scope_hash = ? AND upstream_group_id = ?",
				env.Principal.OwnerId, env.ScopeHash, r.UpstreamGroupId).Delete(&model.ArkAsset{})
			RecordLocalDelete(res.RowsAffected)
			continue
		}
		if pr.detail != nil {
			items = append(items, pr.detail)
			continue
		}
		// 其它错误（网络/5xx/限流）：本地行兜底，用户的组不丢。
		items = append(items, map[string]any{
			"Id":          r.UpstreamGroupId,
			"Name":        r.Name,
			"Description": r.Description,
			"GroupType":   r.GroupType,
			"ProjectName": "default",
			"CreateTime":  r.CreatedAt,
			"UpdateTime":  r.UpdatedAt,
		})
	}
	out, err := common.Marshal(map[string]any{
		"Items":      items,
		"TotalCount": total,
		"PageNumber": pageNumber,
		"PageSize":   pageSize,
	})
	if err != nil {
		return nil, NewActionError(CodeInternalServiceError, "序列化失败", http.StatusBadGateway)
	}
	return out, nil
}

// probeGroup 单个 GetAssetGroup 探测：detail 命中 / gone 确认删除（NotFound 类）/
// 两者皆非表示其它错误（调用方走本地兜底）。一次请求三态返回，不多花请求。
func (env *ActionEnv) probeGroup(ctx context.Context, upstreamGroupId string) (detail map[string]any, gone bool) {
	var raw json.RawMessage
	err := env.Client.Call(ctx, "GetAssetGroup", map[string]any{
		"Id":          upstreamGroupId,
		"ProjectName": env.ProjectName,
	}, &raw)
	if err != nil {
		return nil, IsNotFoundErr(err)
	}
	var m map[string]any
	if uerr := common.Unmarshal(raw, &m); uerr != nil || m == nil {
		return nil, false
	}
	return m, false
}

// groupProbe 单个组的探测结果。
type groupProbe struct {
	detail map[string]any
	gone   bool
}

// probeGroupsConcurrent 并发探测缺失组（上限 concurrency），key = upstream group id。
func probeGroupsConcurrent(ctx context.Context, env *ActionEnv, missing []model.ArkAssetGroup, concurrency int) map[string]groupProbe {
	out := make(map[string]groupProbe, len(missing))
	if len(missing) == 0 {
		return out
	}
	sem := make(chan struct{}, concurrency)
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, r := range missing {
		wg.Add(1)
		sem <- struct{}{}
		go func(row model.ArkAssetGroup) {
			defer wg.Done()
			defer func() { <-sem }()
			detail, gone := env.probeGroup(ctx, row.UpstreamGroupId)
			mu.Lock()
			out[row.UpstreamGroupId] = groupProbe{detail: detail, gone: gone}
			mu.Unlock()
		}(r)
	}
	wg.Wait()
	return out
}

// EscapeLike 用户输入的 LIKE 转义。统一用 '!' 作转义符并显式 ESCAPE '!'：
// SQLite 没有默认转义符，`\_` 会按字面匹配，三库行为不一致。
func EscapeLike(s string) string {
	s = strings.ReplaceAll(s, `!`, `!!`)
	s = strings.ReplaceAll(s, `%`, `!%`)
	s = strings.ReplaceAll(s, `_`, `!_`)
	return s
}

// ── Get/Update/DeleteAssetGroup ────────────────────────────────────────────

func (env *ActionEnv) GetAssetGroup(ctx context.Context, in map[string]any) (json.RawMessage, *ActionError) {
	id, _ := in["Id"].(string)
	if id == "" {
		return nil, NewActionError(CodeMissingParameter, "Id 必填", http.StatusBadRequest)
	}
	if _, err := env.findLocalGroup(id); err != nil {
		return nil, NewActionError(CodeNotFoundAssetGroup, "素材组不存在", http.StatusNotFound)
	}
	var raw json.RawMessage
	if ae := env.callUpstream(ctx, "GetAssetGroup", map[string]any{"Id": id}, &raw); ae != nil {
		return nil, ae
	}
	return raw, nil
}

func (env *ActionEnv) UpdateAssetGroup(ctx context.Context, in map[string]any) (json.RawMessage, *ActionError) {
	if ae := env.gateMutate(); ae != nil {
		return nil, ae
	}
	id, _ := in["Id"].(string)
	if id == "" {
		return nil, NewActionError(CodeMissingParameter, "Id 必填", http.StatusBadRequest)
	}
	local, err := env.findLocalGroup(id)
	if err != nil {
		return nil, NewActionError(CodeNotFoundAssetGroup, "素材组不存在", http.StatusNotFound)
	}
	// 只下发请求里实际出现的字段——缺省字段序列化成 null 会把上游字段清空。
	payload := map[string]any{"Id": id}
	if v, ok := in["Name"]; ok {
		if s, isStr := v.(string); isStr {
			v = truncateStr(s, 64)
		}
		payload["Name"] = v
	}
	if v, ok := in["Description"]; ok {
		if s, isStr := v.(string); isStr {
			v = truncateStr(s, 255)
		}
		payload["Description"] = v
	}
	var raw json.RawMessage
	if ae := env.callUpstream(ctx, "UpdateAssetGroup", payload, &raw); ae != nil {
		return nil, ae
	}
	updates := map[string]any{}
	if name, ok := in["Name"].(string); ok && name != "" {
		updates["name"] = truncateStr(name, 64)
	}
	if desc, ok := in["Description"].(string); ok {
		updates["description"] = truncateStr(desc, 255)
	}
	if len(updates) > 0 {
		model.DB.Model(&model.ArkAssetGroup{}).Where("id = ?", local.Id).Updates(updates)
	}
	return raw, nil
}

func (env *ActionEnv) DeleteAssetGroup(ctx context.Context, in map[string]any) (json.RawMessage, *ActionError) {
	if ae := env.gateMutate(); ae != nil {
		return nil, ae
	}
	id, _ := in["Id"].(string)
	if id == "" {
		return nil, NewActionError(CodeMissingParameter, "Id 必填", http.StatusBadRequest)
	}
	local, err := env.findLocalGroup(id)
	if err != nil {
		return nil, NewActionError(CodeNotFoundAssetGroup, "素材组不存在", http.StatusNotFound)
	}
	var raw json.RawMessage
	if ae := env.callUpstream(ctx, "DeleteAssetGroup", map[string]any{"Id": id}, &raw); ae != nil {
		// 上游已不存在的视为成功（本地一致性优先）。
		if !actionErrNotFound(ae) {
			return nil, ae
		}
	}
	evictGroupAssetCaches(env.Principal.OwnerId, env.ScopeHash, id)
	model.DB.Delete(&model.ArkAssetGroup{}, local.Id)
	res := model.DB.Where("user_id = ? AND scope_hash = ? AND upstream_group_id = ?",
		env.Principal.OwnerId, env.ScopeHash, id).Delete(&model.ArkAsset{})
	RecordLocalDelete(res.RowsAffected)
	return raw, nil
}

// evictGroupAssetCaches 删除组内所有素材的 hybrid 缓存键——不删的话复用方会拿到
// 一个上游已不存在的 asset://。
func evictGroupAssetCaches(ownerId int, scopeHash, upstreamGroupId string) {
	var keys []string
	model.DB.Model(&model.ArkAsset{}).
		Where("user_id = ? AND scope_hash = ? AND upstream_group_id = ? AND cache_key != ''", ownerId, scopeHash, upstreamGroupId).
		Pluck("cache_key", &keys)
	for _, k := range keys {
		deleteAssetIDCache(k)
	}
}

// EvictGroupAssetCachesByScope 管理员路径按 scope 清组内素材缓存（不区分属主）。
func EvictGroupAssetCachesByScope(scopeHash, upstreamGroupId string) {
	var keys []string
	model.DB.Model(&model.ArkAsset{}).
		Where("scope_hash = ? AND upstream_group_id = ? AND cache_key != ''", scopeHash, upstreamGroupId).
		Pluck("cache_key", &keys)
	for _, k := range keys {
		deleteAssetIDCache(k)
	}
}

// EvictAssetCache 单个素材缓存键清理（管理员删除路径）。
func EvictAssetCache(cacheKey string) {
	if cacheKey != "" {
		deleteAssetIDCache(cacheKey)
	}
}

// ── CreateAsset ────────────────────────────────────────────────────────────

var validAssetTypes = map[string]bool{"Image": true, "Video": true, "Audio": true}

// CreateAssetCore URL 入库核心。Action API（source=api）与文件上传（source=upload）共用。
// 返回 (上游素材ID, 本地行, 错误)。
// precheckCreate CreateAssetCore 前置检查中不依赖 URL 的部分（写门槛/组归属/类型/
// 配额/平台总量/余额预检）。文件上传在落盘前先用它预检，避免必失败请求产生
// 孤儿对象；限流（每分钟）不在这里——预检不消耗限流额度。
func (env *ActionEnv) precheckCreate(ctx context.Context, c *gin.Context, groupID, assetType string) *ActionError {
	if ae := env.gateWrite(); ae != nil {
		return ae
	}
	if !validAssetTypes[assetType] {
		return NewActionError("InvalidParameter.AssetType", "AssetType 必须为 Image|Video|Audio", http.StatusBadRequest)
	}
	quota := ResolveQuota(env.Principal.OwnerId, env.Principal.Group)
	if quota.MaxAssets > 0 && AssetUsage(env.Principal.OwnerId) >= int64(quota.MaxAssets) {
		return NewActionError(CodeQuotaExceededAsset, "素材数量已达上限", http.StatusForbidden)
	}
	if PlatformFull() {
		return NewActionError(CodeQuotaExceededPlatform, "平台素材容量已满，暂停新增", http.StatusForbidden)
	}
	settings := system_setting.GetArkAssetLibrarySettings()
	feeQuota := FeeQuota(settings.CreateAssetPrice, env.Principal.Group)
	return PrecheckBalance(env.Principal, feeQuota)
}

func (env *ActionEnv) CreateAssetCore(ctx context.Context, c *gin.Context, groupID, url, assetType, name, source, obsKey, contentDigest string) (string, *model.ArkAsset, *ActionError) {
	if ae := env.precheckCreate(ctx, c, groupID, assetType); ae != nil {
		return "", nil, ae
	}
	// 上游 Name 上限 64，本地列 varchar(128)：超长名会让本地落库失败（row.Id=0），
	// 而上游素材已创建，形成无本地记录的孤儿。入口统一按 rune 截断。
	name = truncateStr(name, 64)
	lower := strings.ToLower(url)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return "", nil, NewActionError("InvalidParameter.URL", "URL 必须为公网 http(s) 链接；本地文件请改用 /ark-asset/upload 上传", http.StatusBadRequest)
	}

	quota := ResolveQuota(env.Principal.OwnerId, env.Principal.Group)
	if !AllowCreate(ctx, env.Principal.OwnerId, quota.CreatePerMinute) {
		return "", nil, NewActionError(CodeRequestLimitExceeded, "入库请求过于频繁，请稍后再试", http.StatusTooManyRequests)
	}
	if !AllowPlatformCreate(ctx) {
		return "", nil, NewActionError(CodeRequestLimitExceeded, "平台入库请求过于频繁，请稍后再试", http.StatusTooManyRequests)
	}

	settings := system_setting.GetArkAssetLibrarySettings()
	feeQuota := FeeQuota(settings.CreateAssetPrice, env.Principal.Group)

	// 用户主动入库过平台内容审核（自动入库不走这里——原图在任务提交时已过输入
	// 审核）。固定伪模型名 ark-asset-library：mediaActiveFor 的 ModelFilter 默认
	// 放行全部模型，若运营配置了模型过滤需要把这个名字纳入才会生效。
	if ae := env.moderateCreateMedia(ctx, c, url, assetType); ae != nil {
		return "", nil, ae
	}

	// 兼容旧调用（Action 协议里仍可能带 GroupId）：带 GroupId 时仍按旧组校验；
	// 新用户/新接口一律不传 GroupId，落到共享组。
	useSharedGroup := strings.TrimSpace(groupID) == ""
	if !useSharedGroup {
		if _, gerr := env.findLocalGroup(groupID); gerr != nil {
			return "", nil, NewActionError(CodeNotFoundAssetGroup, "素材组不存在", http.StatusNotFound)
		}
	}
	if useSharedGroup {
		gid, gerr := EnsureSharedGroup(ctx, env.Client, env.ScopeHash)
		if gerr != nil {
			common.SysError("ark asset: ensure shared group failed: " + gerr.Error())
			return "", nil, NewActionError(CodeInternalServiceError, "素材库分组不可用", http.StatusBadGateway)
		}
		groupID = gid
		env.SharedGroupID = gid
	}

	var raw struct {
		ID string `json:"Id"`
	}
	create := func() *ActionError {
		return env.callUpstream(ctx, "CreateAsset", map[string]any{
			"GroupId":   groupID,
			"URL":       url,
			"Name":      name,
			"AssetType": assetType,
		}, &raw)
	}
	ae := create()
	if ae != nil && actionErrGroupNotFound(ae) && useSharedGroup {
		// 共享组可能被控制台删了：清登记、重建一次再重试。
		common.SysLog("ark asset: shared group missing upstream, recreate and retry")
		InvalidateSharedGroup(env.ScopeHash)
		if gid, rerr := EnsureSharedGroup(ctx, env.Client, env.ScopeHash); rerr == nil {
			groupID = gid
			env.SharedGroupID = gid
			raw = struct {
				ID string `json:"Id"`
			}{}
			ae = create()
		}
	}
	if ae != nil {
		return "", nil, ae
	}
	if raw.ID == "" {
		return "", nil, NewActionError(CodeInternalServiceError, "上游未返回素材 ID", http.StatusBadGateway)
	}

	row := model.ArkAsset{
		UserId:          env.Principal.OwnerId,
		ScopeHash:       env.ScopeHash,
		UpstreamAssetId: raw.ID,
		UpstreamGroupId: groupID,
		AssetType:       assetType,
		Status:          model.ArkAssetStatusProcessing,
		Source:          source,
		Name:            name,
		ObsKey:          obsKey,
		ContentDigest:   contentDigest,
	}
	if source == model.ArkAssetSourceApi || source == model.ArkAssetSourceUpload {
		row.UrlDigest = ""
	}
	if err := upsertLocalAssetRow(&row); err != nil {
		common.SysError("ark asset: record asset failed: " + err.Error())
	}
	RecordLocalCreate()

	// 扣费：上游受理成功后立即扣。失败退款由对账任务在终态 Failed 时执行。
	// 本地行落库失败（row.Id==0）时不扣费——扣了也记不上 charged_*，退款永远找不到。
	if feeQuota > 0 && row.Id != 0 {
		credit, err := Charge(c, env.Principal, feeQuota, "ark-asset-create", "素材入库", raw.ID, settings.CreateAssetPrice)
		if err != nil {
			common.SysError(fmt.Sprintf("ark asset: charge failed for asset %s: %s", raw.ID, err.Error()))
		} else {
			// charged_token_id 只在实际扣了令牌时记录（退款据此回退令牌额度）。
			chargedTokenId := 0
			if env.Principal.ViaToken && !env.Principal.TokenUnlimited && env.Principal.TokenId > 0 {
				chargedTokenId = env.Principal.TokenId
			}
			uerr := model.DB.Model(&model.ArkAsset{}).Where("id = ?", row.Id).Updates(map[string]any{
				"charged_quota":    feeQuota,
				"charged_credit":   credit,
				"charged_token_id": chargedTokenId,
			}).Error
			if uerr != nil {
				// 扣费成功但记账失败：立即原路退回，避免退款依据丢失造成的净扣费。
				common.SysError("ark asset: persist charge fields failed for asset " + raw.ID + ": " + uerr.Error())
				if _, rerr := service.RefundWalletQuotaWithCredit(env.Principal.OwnerId, feeQuota, credit); rerr != nil {
					common.SysError("ark asset: rollback wallet after charge-record failure failed: " + rerr.Error())
				}
				if chargedTokenId > 0 {
					if token, terr := model.GetTokenById(chargedTokenId); terr == nil && token != nil {
						if rerr := model.IncreaseTokenQuota(chargedTokenId, token.Key, feeQuota); rerr != nil {
							common.SysError("ark asset: rollback token after charge-record failure failed: " + rerr.Error())
						}
					}
				}
			} else {
				row.ChargedQuota = feeQuota
				row.ChargedCredit = credit
				row.ChargedTokenId = chargedTokenId
			}
		}
	}
	return raw.ID, &row, nil
}

// 审核接缝：单测替换。
var (
	assetMediaActiveFn    = moderation.MediaActive
	assetModerateMediaFn  = moderation.ModerateMedia
	assetModerationPseudo = "ark-asset-library"
)

// moderateCreateMedia 入库内容审核。MediaActive 为假时零开销跳过；拦截 → 400
// ContentModerationBlocked；审核服务异常沿用 ModerateMedia 的判定（ActionError →
// 503，与 relay 任务路径同一映射）。
func (env *ActionEnv) moderateCreateMedia(ctx context.Context, c *gin.Context, url, assetType string) *ActionError {
	group := env.Principal.UsingGroup
	if group == "" {
		group = env.Principal.Group
	}
	if !assetMediaActiveFn(group, assetModerationPseudo) {
		return nil
	}
	var ft types.FileType
	switch assetType {
	case "Image":
		ft = types.FileTypeImage
	case "Video":
		ft = types.FileTypeVideo
	case "Audio":
		// 音频不送审：ModerateMedia 只有图片/视频两条判定链，音频会被当成图片
		// 送进视觉模型，解码失败后在 blocking 下 fail-close（正常素材被拒）。
		// 与 relay 输入审核的 MediaItemsFromFiles 同口径。
		return nil
	default:
		return nil
	}
	result := assetModerateMediaFn(ctx, &moderation.Request{
		UserId:    env.Principal.OwnerId,
		TokenId:   env.Principal.TokenId,
		Username:  "",
		Group:     group,
		ModelName: assetModerationPseudo,
		Stage:     moderation.StageInputMedia,
	}, []moderation.MediaItem{{URL: url, Type: ft, Field: "URL"}})
	if !result.Blocked {
		return nil
	}
	if result.Action == moderation.ActionError {
		return NewActionError("ContentModerationUnavailable", "内容审核服务暂时不可用", http.StatusServiceUnavailable)
	}
	return NewActionError("ContentModerationBlocked", "素材未通过内容审核", http.StatusBadRequest)
}

func (env *ActionEnv) CreateAsset(ctx context.Context, c *gin.Context, in map[string]any) (json.RawMessage, *ActionError) {
	groupID, _ := in["GroupId"].(string)
	url, _ := in["URL"].(string)
	if strings.TrimSpace(url) == "" {
		return nil, NewActionError(CodeMissingParameter, "URL 必填", http.StatusBadRequest)
	}
	assetType, _ := in["AssetType"].(string)
	name, _ := in["Name"].(string)
	if len([]rune(name)) > 64 {
		return nil, NewActionError("InvalidParameter.Name", "Name 长度不能超过 64", http.StatusBadRequest)
	}
	// GroupId 可省略：不传时统一落到该素材库账号的共享组；旧客户端传了仍按旧组校验。
	id, _, ae := env.CreateAssetCore(ctx, c, groupID, url, assetType, name, model.ArkAssetSourceApi, "", "")
	if ae != nil {
		return nil, ae
	}
	out, _ := common.Marshal(map[string]any{"Id": id})
	return out, nil
}

// ── ListAssets / GetAsset / UpdateAsset / DeleteAsset ─────────────────────

func (env *ActionEnv) ownedGroupIDs() []string {
	var ids []string
	model.DB.Model(&model.ArkAssetGroup{}).
		Where("user_id = ? AND scope_hash = ?", env.Principal.OwnerId, env.ScopeHash).
		Pluck("upstream_group_id", &ids)
	return ids
}

func (env *ActionEnv) ListAssets(ctx context.Context, in map[string]any) (json.RawMessage, *ActionError) {
	filter, _ := in["Filter"].(map[string]any)
	if filter == nil {
		filter = map[string]any{}
	}
	empty := func() json.RawMessage {
		out, _ := common.Marshal(map[string]any{"Items": []any{}, "TotalCount": 0})
		return out
	}
	// 兼容旧调用：带 GroupIds 的列表沿用旧的按组逻辑（新 UI 不会传）。
	if ids := stringSliceFromMap(filter, "GroupIds"); len(ids) > 0 {
		return env.listAssetsLegacy(ctx, in, filter, ids)
	}

	pageNo := intFromMap(in, "PageNumber", 1)
	pageSize := intFromMap(in, "PageSize", 20)
	if pageNo < 1 {
		pageNo = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}

	query := model.DB.Model(&model.ArkAsset{}).
		Where("user_id = ? AND scope_hash = ?", env.Principal.OwnerId, env.ScopeHash)
	if statuses := stringSliceFromMap(filter, "Statuses"); len(statuses) > 0 {
		query = query.Where("status IN ?", statuses)
	}
	if name, _ := filter["Name"].(string); strings.TrimSpace(name) != "" {
		query = query.Where("name LIKE ?", "%"+strings.TrimSpace(name)+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, NewActionError(CodeInternalServiceError, "素材列表查询失败", http.StatusInternalServerError)
	}
	var rows []model.ArkAsset
	if err := query.Order("created_at DESC").Offset((pageNo - 1) * pageSize).Limit(pageSize).Find(&rows).Error; err != nil {
		return nil, NewActionError(CodeInternalServiceError, "素材列表查询失败", http.StatusInternalServerError)
	}
	if len(rows) == 0 {
		return empty(), nil
	}

	// 本地库负责归属与分页；只对当前页的素材查上游详情拿状态和 12h 预签名 URL。
	items := make([]map[string]any, len(rows))
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range rows {
		wg.Add(1)
		go func(i int, row model.ArkAsset) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			status := row.Status
			name := row.Name
			assetType := row.AssetType
			url, groupID := "", row.UpstreamGroupId
			failCode, failMessage := row.FailCode, row.FailMessage
			var detail json.RawMessage
			if ae := env.callUpstream(ctx, "GetAsset", map[string]any{"Id": row.UpstreamAssetId}, &detail); ae == nil {
				var d struct {
					Name      string `json:"Name"`
					URL       string `json:"URL"`
					AssetType string `json:"AssetType"`
					Status    string `json:"Status"`
					GroupID   string `json:"GroupId"`
					Error     *struct {
						Code    string `json:"Code"`
						Message string `json:"Message"`
					} `json:"Error"`
				}
				if err := common.Unmarshal(detail, &d); err == nil {
					if d.Status != "" && d.Status != row.Status {
						env.refreshLocalAsset(row.UpstreamAssetId, d.Status, d.Error)
						status = d.Status
					}
					if d.Name != "" {
						name = d.Name
					}
					if d.AssetType != "" {
						assetType = d.AssetType
					}
					if d.GroupID != "" {
						groupID = d.GroupID
					}
					url = d.URL
					if d.Error != nil {
						failCode, failMessage = d.Error.Code, d.Error.Message
					}
				}
			}
			item := map[string]any{
				"Id":         row.UpstreamAssetId,
				"Name":       name,
				"AssetType":  assetType,
				"Status":     status,
				"URL":        url,
				"GroupId":    groupID,
				"CreateTime": time.Unix(row.CreatedAt, 0).UTC().Format(time.RFC3339),
			}
			if failCode != "" || failMessage != "" {
				item["Error"] = map[string]any{"Code": failCode, "Message": failMessage}
			}
			items[i] = item
		}(i, rows[i])
	}
	wg.Wait()
	out, _ := common.Marshal(map[string]any{"Items": items, "TotalCount": total})
	return out, nil
}

// listAssetsLegacy 旧的按组列表路径，仅供带 GroupIds 的兼容调用。
func (env *ActionEnv) listAssetsLegacy(ctx context.Context, in map[string]any, filter map[string]any, ids []string) (json.RawMessage, *ActionError) {
	owned := env.ownedGroupIDs()
	ownedSet := make(map[string]bool, len(owned))
	for _, id := range owned {
		ownedSet[id] = true
	}
	groupIDs := make([]string, 0, len(ids))
	for _, id := range ids {
		if ownedSet[id] {
			groupIDs = append(groupIDs, id)
		}
	}
	if len(groupIDs) == 0 {
		out, _ := common.Marshal(map[string]any{"Items": []any{}, "TotalCount": 0})
		return out, nil
	}
	filter["GroupIds"] = groupIDs
	payload := map[string]any{
		"Filter":     filter,
		"PageNumber": intFromMap(in, "PageNumber", 1),
		"PageSize":   intFromMap(in, "PageSize", 20),
	}
	if sb, ok := in["SortBy"]; ok {
		payload["SortBy"] = sb
	}
	if so, ok := in["SortOrder"]; ok {
		payload["SortOrder"] = so
	}
	var raw json.RawMessage
	if ae := env.callUpstream(ctx, "ListAssets", payload, &raw); ae != nil {
		return nil, ae
	}
	env.refreshAssetsFromList(raw)
	return raw, nil
}

// refreshAssetsFromList 用上游返回顺带刷新本地状态；Failed 触发退款。
func (env *ActionEnv) refreshAssetsFromList(raw json.RawMessage) {
	var result struct {
		Items []struct {
			ID     string `json:"Id"`
			Status string `json:"Status"`
			Error  *struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
		} `json:"Items"`
	}
	if err := common.Unmarshal(raw, &result); err != nil {
		return
	}
	for _, it := range result.Items {
		env.refreshLocalAsset(it.ID, it.Status, it.Error)
	}
}

func (env *ActionEnv) refreshLocalAsset(upstreamID, status string, apiErr *struct {
	Code    string `json:"Code"`
	Message string `json:"Message"`
}) {
	if upstreamID == "" || status == "" {
		return
	}
	updates := map[string]any{"status": status}
	if apiErr != nil {
		updates["fail_code"] = truncateStr(apiErr.Code, 255)
		updates["fail_message"] = truncateStr(apiErr.Message, 255)
	}
	model.DB.Model(&model.ArkAsset{}).
		Where("user_id = ? AND scope_hash = ? AND upstream_asset_id = ?", env.Principal.OwnerId, env.ScopeHash, upstreamID).
		Updates(updates)
	if status == model.ArkAssetStatusFailed {
		var row model.ArkAsset
		if err := model.DB.Where("user_id = ? AND scope_hash = ? AND upstream_asset_id = ?",
			env.Principal.OwnerId, env.ScopeHash, upstreamID).First(&row).Error; err == nil {
			if _, err := RefundAsset(&row); err != nil {
				common.SysLog("ark asset: refund failed: " + err.Error())
			}
		}
	}
}

func (env *ActionEnv) GetAsset(ctx context.Context, in map[string]any) (json.RawMessage, *ActionError) {
	id, _ := in["Id"].(string)
	if id == "" {
		return nil, NewActionError(CodeMissingParameter, "Id 必填", http.StatusBadRequest)
	}
	if _, err := env.findLocalAsset(id); err != nil {
		return nil, NewActionError(CodeNotFoundAsset, "素材不存在", http.StatusNotFound)
	}
	var raw json.RawMessage
	if ae := env.callUpstream(ctx, "GetAsset", map[string]any{"Id": id}, &raw); ae != nil {
		return nil, ae
	}
	var result struct {
		Status string `json:"Status"`
		Error  *struct {
			Code    string `json:"Code"`
			Message string `json:"Message"`
		} `json:"Error"`
	}
	if err := common.Unmarshal(raw, &result); err == nil && result.Status != "" {
		env.refreshLocalAsset(id, result.Status, result.Error)
	}
	return raw, nil
}

func (env *ActionEnv) UpdateAsset(ctx context.Context, in map[string]any) (json.RawMessage, *ActionError) {
	if ae := env.gateMutate(); ae != nil {
		return nil, ae
	}
	id, _ := in["Id"].(string)
	if id == "" {
		return nil, NewActionError(CodeMissingParameter, "Id 必填", http.StatusBadRequest)
	}
	local, err := env.findLocalAsset(id)
	if err != nil {
		return nil, NewActionError(CodeNotFoundAsset, "素材不存在", http.StatusNotFound)
	}
	payload := map[string]any{"Id": id}
	if v, ok := in["Name"]; ok {
		payload["Name"] = v
	}
	var raw json.RawMessage
	if ae := env.callUpstream(ctx, "UpdateAsset", payload, &raw); ae != nil {
		return nil, ae
	}
	if name, ok := in["Name"].(string); ok && name != "" {
		model.DB.Model(&model.ArkAsset{}).Where("id = ?", local.Id).Update("name", name)
	}
	return raw, nil
}

func (env *ActionEnv) DeleteAsset(ctx context.Context, in map[string]any) (json.RawMessage, *ActionError) {
	if ae := env.gateMutate(); ae != nil {
		return nil, ae
	}
	id, _ := in["Id"].(string)
	if id == "" {
		return nil, NewActionError(CodeMissingParameter, "Id 必填", http.StatusBadRequest)
	}
	local, err := env.findLocalAsset(id)
	if err != nil {
		return nil, NewActionError(CodeNotFoundAsset, "素材不存在", http.StatusNotFound)
	}
	var raw json.RawMessage
	if ae := env.callUpstream(ctx, "DeleteAsset", map[string]any{"Id": id}, &raw); ae != nil {
		if !actionErrNotFound(ae) {
			return nil, ae
		}
	}
	res := model.DB.Delete(&model.ArkAsset{}, local.Id)
	RecordLocalDelete(res.RowsAffected)
	if local.CacheKey != "" {
		deleteAssetIDCache(local.CacheKey)
	}
	if local.ObsKey != "" {
		deleteObsKey(local.ObsKey)
	}
	return raw, nil
}

// ── 真人认证 ───────────────────────────────────────────────────────────────

func livenessTokenDigest(token string) string {
	return LivenessDigest(token)
}

func (env *ActionEnv) CreateVisualValidateSession(ctx context.Context, in map[string]any) (json.RawMessage, *ActionError) {
	if ae := env.gateWrite(); ae != nil {
		return nil, ae
	}
	if !system_setting.GetArkAssetLibrarySettings().LivenessEnabled {
		return nil, NewActionError(CodeLivenessDisabled, "真人认证未开放", http.StatusForbidden)
	}
	quota := ResolveQuota(env.Principal.OwnerId, env.Principal.Group)
	if quota.LivenessPerDay > 0 && LivenessTodayUsage(env.Principal.OwnerId) >= int64(quota.LivenessPerDay) {
		return nil, NewActionError(CodeQuotaExceededLiveness, "今日真人认证次数已达上限", http.StatusForbidden)
	}
	if quota.MaxGroups > 0 && GroupUsage(env.Principal.OwnerId)+1 > int64(quota.MaxGroups) {
		return nil, NewActionError(CodeQuotaExceededAssetGroup, "素材组数量已达上限，无法创建真人认证组", http.StatusForbidden)
	}
	if PlatformFull() {
		return nil, NewActionError(CodeQuotaExceededPlatform, "平台素材容量已满，暂停新增", http.StatusForbidden)
	}

	settings := system_setting.GetArkAssetLibrarySettings()
	callbackURL, _ := in["CallbackURL"].(string)
	if callbackURL == "" {
		callbackURL = settings.LivenessCallbackURL
	}
	if callbackURL == "" {
		callbackURL = strings.TrimRight(system_setting.ServerAddress, "/") + "/ark-liveness/done"
	}

	payload := map[string]any{"CallbackURL": callbackURL}
	for k, v := range in {
		if k == "CallbackURL" || k == "ProjectName" {
			continue
		}
		payload[k] = v
	}
	var raw json.RawMessage
	if ae := env.callUpstream(ctx, "CreateVisualValidateSession", payload, &raw); ae != nil {
		return nil, ae
	}
	// 存会话：TokenDigest 做归属校验，TokenEnc 供服务端代查。
	var result struct {
		BytedToken string `json:"BytedToken"`
	}
	if err := common.Unmarshal(raw, &result); err == nil && result.BytedToken != "" {
		enc, err := common.EncryptArkAssetSecret(result.BytedToken)
		if err != nil {
			return nil, NewActionError(CodeInternalServiceError, "会话保存失败", http.StatusBadGateway)
		}
		row := model.ArkLivenessSession{
			UserId:      env.Principal.OwnerId,
			TokenDigest: livenessTokenDigest(result.BytedToken),
			TokenEnc:    enc,
			ExpiresAt:   common.GetTimestamp() + 1800,
			Status:      model.ArkLivenessStatusPending,
		}
		if err := model.DB.Create(&row).Error; err != nil {
			common.SysLog("ark asset: record liveness session failed: " + err.Error())
		}
	}
	return raw, nil
}

func (env *ActionEnv) GetVisualValidateResult(ctx context.Context, c *gin.Context, in map[string]any) (json.RawMessage, *ActionError) {
	token, _ := in["BytedToken"].(string)
	if token == "" {
		return nil, NewActionError(CodeMissingParameter, "BytedToken 必填", http.StatusBadRequest)
	}
	// 摘要必须是本人会话（不属于本人一律 404）。
	var session model.ArkLivenessSession
	err := model.DB.Where("user_id = ? AND token_digest = ?", env.Principal.OwnerId, livenessTokenDigest(token)).First(&session).Error
	if err != nil {
		return nil, NewActionError(CodeNotFoundSession, "认证会话不存在", http.StatusNotFound)
	}
	var raw json.RawMessage
	if ae := env.callUpstream(ctx, "GetVisualValidateResult", map[string]any{"BytedToken": token}, &raw); ae != nil {
		return nil, ae
	}
	var result struct {
		GroupID string `json:"GroupId"`
		Status  string `json:"Status"`
	}
	_ = common.Unmarshal(raw, &result)
	if result.GroupID == "" {
		return raw, nil
	}
	// 该 (scope,group) 已属其他用户 → 409；属本人 → 幂等返回。软删行也算数：
	// 他人删过的绑定不能被我抢占（否则我能看到对方的认证组）。
	var existing model.ArkAssetGroup
	err = model.DB.Unscoped().Where("scope_hash = ? AND upstream_group_id = ?", env.ScopeHash, result.GroupID).First(&existing).Error
	if err == nil {
		if existing.UserId != env.Principal.OwnerId {
			return nil, NewActionError(CodeConflictAssetGroup, "该认证结果已绑定其他账号", http.StatusConflict)
		}
		if !existing.DeletedAt.Valid {
			return raw, nil
		}
		// 本人删过的同名绑定：恢复后继续走绑定流程（计费 Charged 防重依然有效）。
	}
	if err != nil && err != gorm.ErrRecordNotFound {
		common.SysLog("ark asset: query liveness group failed: " + err.Error())
	}

	row := model.ArkAssetGroup{
		UserId:          env.Principal.OwnerId,
		ScopeHash:       env.ScopeHash,
		UpstreamGroupId: result.GroupID,
		GroupType:       model.ArkAssetGroupTypeLivenessFace,
		Source:          model.ArkAssetSourceLiveness,
		Name:            "真人认证素材",
	}
	if err := upsertLocalGroup(&row); err != nil {
		common.SysLog("ark asset: record liveness group failed: " + err.Error())
	}
	RecordLocalCreate()

	// 首次绑定成功扣真人认证费。条件更新抢占：并发两个 goroutine 同时绑定时
	// 只有 RowsAffected==1 的那个真正扣费——读 session.Charged 再扣的写法有竞态。
	if !session.Charged {
		settings := system_setting.GetArkAssetLibrarySettings()
		feeQuota := FeeQuota(settings.LivenessPrice, env.Principal.Group)
		claim := model.DB.Model(&model.ArkLivenessSession{}).
			Where("id = ? AND charged = ?", session.Id, false).
			Update("charged", true)
		if claim.Error != nil {
			common.SysError("ark asset: claim liveness charge failed: " + claim.Error.Error())
		} else if claim.RowsAffected == 1 {
			if feeQuota > 0 {
				credit, err := Charge(c, env.Principal, feeQuota, "ark-liveness", "真人认证", result.GroupID, settings.LivenessPrice)
				if err != nil {
					common.SysError(fmt.Sprintf("ark asset: liveness charge failed: %s", err.Error()))
					// 扣费失败把 charged 置回 false，允许重试（否则用户被永久免费或永久无法重试）。
					model.DB.Model(&model.ArkLivenessSession{}).Where("id = ?", session.Id).Update("charged", false)
				} else {
					chargedTokenId := 0
					if env.Principal.ViaToken && !env.Principal.TokenUnlimited && env.Principal.TokenId > 0 {
						chargedTokenId = env.Principal.TokenId
					}
					if uerr := model.DB.Model(&model.ArkLivenessSession{}).Where("id = ?", session.Id).Updates(map[string]any{
						"charged_quota":    feeQuota,
						"charged_credit":   credit,
						"charged_token_id": chargedTokenId,
					}).Error; uerr != nil {
						common.SysError("ark asset: persist liveness charge fields failed: " + uerr.Error())
						if _, rerr := service.RefundWalletQuotaWithCredit(env.Principal.OwnerId, feeQuota, credit); rerr != nil {
							common.SysError("ark asset: rollback liveness wallet failed: " + rerr.Error())
						}
						if chargedTokenId > 0 {
							if token, terr := model.GetTokenById(chargedTokenId); terr == nil && token != nil {
								_ = model.IncreaseTokenQuota(chargedTokenId, token.Key, feeQuota)
							}
						}
						model.DB.Model(&model.ArkLivenessSession{}).Where("id = ?", session.Id).Update("charged", false)
					}
				}
			}
		}
	}
	model.DB.Model(&model.ArkLivenessSession{}).Where("id = ?", session.Id).Updates(map[string]any{
		"status":            model.ArkLivenessStatusSuccess,
		"upstream_group_id": result.GroupID,
	})
	return raw, nil
}

// ── 分发 ───────────────────────────────────────────────────────────────────

// DispatchAction 按 Action 名分发。返回 (result, actionErr)。未知 Action → 400。
func DispatchAction(env *ActionEnv, ctx context.Context, c *gin.Context, action string, in map[string]any) (json.RawMessage, *ActionError) {
	switch action {
	case "CreateAsset":
		return env.CreateAsset(ctx, c, in)
	case "ListAssets":
		return env.ListAssets(ctx, in)
	case "GetAsset":
		return env.GetAsset(ctx, in)
	case "UpdateAsset":
		return env.UpdateAsset(ctx, in)
	case "DeleteAsset":
		return env.DeleteAsset(ctx, in)
	}
	return nil, NewActionError("InvalidParameter.Action", "未知 Action: "+action, http.StatusBadRequest)
}

// ── 小工具 ─────────────────────────────────────────────────────────────────

func intFromMap(m map[string]any, key string, def int) int {
	if v, ok := m[key]; ok {
		switch t := v.(type) {
		case float64:
			return int(t)
		case int:
			return t
		case json.Number:
			if n, err := t.Int64(); err == nil {
				return int(n)
			}
		}
	}
	return def
}

func stringSliceFromMap(m map[string]any, key string) []string {
	v, ok := m[key]
	if !ok {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// truncateStr 按 rune 截断，保证结果是合法 UTF-8（按字节截可能切断多字节
// 字符，PG 会拒绝非法 UTF-8 导致整个 Updates 失败）。
func truncateStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
