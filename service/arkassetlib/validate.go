package arkassetlib

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// assetRefPattern asset://<id> 引用。id 字符集与上游一致（字母数字开头，后随字母数字 _-.）。
var assetRefPattern = regexp.MustCompile(`asset://([A-Za-z0-9][A-Za-z0-9_\-\.]{0,127})`)

// imageGenPaths 生图类路径。Seedream 生图不支持素材库（image 只收 URL/Base64），
// 素材库 Enabled 时这些路径里的 asset:// 一律 400，不走属主/白名单逻辑。
var imageGenPaths = map[string]bool{
	"/v1/images/generations":     true,
	"/v1/images/edits":           true,
	"/api/v3/images/generations": true,
	"/pg/images/generations":     true,
	"/pg/images/edits":           true,
}

// assetPaths 需要执行 asset:// 引用校验的路径（POST）。
var assetPaths = map[string]bool{
	"/v1/videos":                         true,
	"/v1/video/generations":              true,
	"/api/v3/contents/generations/tasks": true,
	"/api/v3/images/generations":         true,
	"/v1/images/generations":             true,
	"/v1/images/edits":                   true,
	"/pg/videos":                         true,
	"/pg/images/generations":             true,
	"/pg/images/edits":                   true,
}

// ExtractAssetRefs 提取 body 里全部的 asset:// 引用并去重。
func ExtractAssetRefs(body []byte) []string {
	matches := assetRefPattern.FindAllSubmatch(body, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		id := string(m[1])
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ShouldValidateAssetRefs 该请求是否需要执行 asset:// 引用校验。
func ShouldValidateAssetRefs(c *gin.Context, body []byte) bool {
	if c.Request.Method != http.MethodPost {
		return false
	}
	if !assetPaths[c.Request.URL.Path] {
		return false
	}
	return strings.Contains(string(body), "asset://")
}

// AssetValidationError 校验失败，由 Distribute 按状态码/文案回给调用方。skip-retry 语义：
// 输入本身的问题（不存在/多账号）换渠道重试也是同一个结果。
type AssetValidationError struct {
	Status  int
	Message string
}

func (e *AssetValidationError) Error() string { return e.Message }

// ValidateAssetRefs 规格 §7 的引用校验。userId 为认证用户。通过时把渠道过滤器写进
// gin context（ContextKeyArkAssetChannelFilter），并异步刷新素材 LastUsedAt。
// 返回 nil 表示通过（或无引用需要校验）。
func ValidateAssetRefs(c *gin.Context, userId int, body []byte) *AssetValidationError {
	settings := system_setting.GetArkAssetLibrarySettings()
	// 总开关关闭时完全不介入：asset:// 按存量语义原样透传给上游，上线不改变现网行为。
	if !settings.Enabled {
		return nil
	}
	refs := ExtractAssetRefs(body)
	if len(refs) == 0 {
		return nil
	}

	// 生图类路径不支持素材引用：不论素材是否属于本人、不论白名单。
	if imageGenPaths[c.Request.URL.Path] {
		return &AssetValidationError{
			Status:  http.StatusBadRequest,
			Message: "Seedream 生图不支持素材引用，请使用图片 URL 或 Base64",
		}
	}

	// 白名单精确匹配的跳过且不加约束。
	whitelisted := make(map[string]bool, len(settings.Whitelist))
	for _, w := range settings.Whitelist {
		whitelisted[w] = true
	}
	var owned []string
	for _, id := range refs {
		if !whitelisted[id] {
			owned = append(owned, id)
		}
	}
	if len(owned) == 0 {
		return nil
	}

	ownerId, _, err := EffectiveOwnerId(userId)
	if err != nil {
		return &AssetValidationError{Status: http.StatusInternalServerError, Message: "素材库查询失败"}
	}

	scopes := make(map[string]bool)
	var hitIDs []string
	for _, id := range owned {
		var asset model.ArkAsset
		err := model.DB.Where("user_id = ? AND upstream_asset_id = ?", ownerId, id).First(&asset).Error
		if err != nil {
			return &AssetValidationError{
				Status:  http.StatusBadRequest,
				Message: "素材 " + id + " 不存在或无权使用",
			}
		}
		scopes[asset.ScopeHash] = true
		hitIDs = append(hitIDs, id)
	}

	// 属主冻结 → asset:// 不可用于生成（可查看/删除）。
	if ov, err := GetOverride(ownerId); err == nil && ov.Frozen {
		return &AssetValidationError{
			Status:  http.StatusForbidden,
			Message: "素材库已被冻结，素材暂停用于生成",
		}
	}

	if len(scopes) > 1 {
		return &AssetValidationError{
			Status:  http.StatusBadRequest,
			Message: "同一请求中的素材必须来自同一素材库账号",
		}
	}

	// 单账号（或全部白名单除外后的同一 scope）：过滤渠道到同一素材库账号。
	var scopeHash string
	for s := range scopes {
		scopeHash = s
	}
	if scopeHash != "" {
		scopeHashCopy := scopeHash
		common.SetContextKey(c, constant.ContextKeyArkAssetChannelFilter, func(ch *model.Channel) bool {
			hash, ok := ChannelScopeHash(ch)
			return ok && hash == scopeHashCopy
		})
	}
	// 异步刷新 LastUsedAt（1h 节流在 WriteAssetHit 里）。用 gopool 同款后台语义即可，
	// 这里直接起 goroutine——写入失败不影响请求。
	go TouchAssetsByUpstreamIDs(hitIDs)
	return nil
}
