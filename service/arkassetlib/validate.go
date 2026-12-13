package arkassetlib

import (
	"bytes"
	"net/http"
	"net/url"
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

// assetIDFirst 引用 ID 的首字符必须字母数字。
func assetIDFirst(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func assetIDChar(c byte) bool {
	return assetIDFirst(c) || c == '_' || c == '-' || c == '.'
}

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

// errIllegalAssetRef 引用形态非法（asset:// 后跟的不是合法 ID）。
type errIllegalAssetRef struct{}

func (errIllegalAssetRef) Error() string { return "illegal asset ref" }

// extractRefsFromString 在字符串 s 里大小写不敏感地找 asset:// 并提取 ID。
// asset:// 后首字符不是合法 ID 字符 → errIllegalAssetRef。
func extractRefsFromString(s string, seen map[string]bool, out *[]string) error {
	lower := strings.ToLower(s)
	for pos := 0; ; {
		idx := strings.Index(lower[pos:], "asset://")
		if idx < 0 {
			return nil
		}
		start := pos + idx + len("asset://")
		if start >= len(s) || !assetIDFirst(s[start]) {
			return errIllegalAssetRef{}
		}
		end := start
		for end < len(s) && assetIDChar(s[end]) && end-start < 128 {
			end++
		}
		id := s[start:end]
		if !seen[id] {
			seen[id] = true
			*out = append(*out, id)
		}
		pos = end
	}
}

// walkJSONStrings 递归遍历 JSON 解码结果里的所有字符串值。
func walkJSONStrings(v any, fn func(s string) error) error {
	switch t := v.(type) {
	case string:
		return fn(t)
	case map[string]any:
		for _, val := range t {
			if err := walkJSONStrings(val, fn); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range t {
			if err := walkJSONStrings(item, fn); err != nil {
				return err
			}
		}
	}
	return nil
}

// ExtractAssetRefs 提取 body 里全部的 asset:// 引用并去重。
// JSON body（去空白后以 {/[ 开头）先解析再递归扫描字符串值——编码层统一由
// common.Unmarshal 处理，asset:\/\/x、asset:\u002f\u002fx、\u0061sset://x
// 解码后都是 asset://x，不可能靠转义绕过。解析失败返回错误（调用方 400，不放行）。
// 非 JSON（multipart/form）扫原始字节并对 url-decode 结果再扫一次。
func ExtractAssetRefs(body []byte) ([]string, error) {
	seen := make(map[string]bool)
	out := []string{}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		var v any
		if err := common.Unmarshal(trimmed, &v); err != nil {
			return nil, err
		}
		if err := walkJSONStrings(v, func(s string) error {
			return extractRefsFromString(s, seen, &out)
		}); err != nil {
			return nil, err
		}
		return out, nil
	}
	for _, candidate := range [][]byte{body} {
		if err := scanRawBytes(candidate, seen, &out); err != nil {
			return nil, err
		}
	}
	if decoded, err := url.QueryUnescape(string(body)); err == nil && decoded != string(body) {
		if err := scanRawBytes([]byte(decoded), seen, &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// scanRawBytes 非 JSON 路径：大小写不敏感的字节扫描（url 解码后 content 里
// 字母可能保持大小写混合，统一 lowercase 扫描 + 原串取 ID 会错位，直接用小写副本即可——
// ID 字符集不含大小写敏感语义之外的字符，上游 ID 本身是大小写敏感的，因此用原串切片）。
func scanRawBytes(b []byte, seen map[string]bool, out *[]string) error {
	lower := bytes.ToLower(b)
	for pos := 0; ; {
		idx := bytes.Index(lower[pos:], []byte("asset://"))
		if idx < 0 {
			return nil
		}
		start := pos + idx + len("asset://")
		if start >= len(b) || !assetIDFirst(b[start]) {
			return errIllegalAssetRef{}
		}
		end := start
		for end < len(b) && assetIDChar(b[end]) && end-start < 128 {
			end++
		}
		id := string(b[start:end])
		if !seen[id] {
			seen[id] = true
			*out = append(*out, id)
		}
		pos = end
	}
}

// ShouldValidateAssetRefs 该请求是否需要执行 asset:// 引用校验。
// 触发条件：路径命中且 body（大小写不敏感）含 asset:，或含 \/ 转义序列
// （\u 检查意义不大——合法 JSON 里大量出现，但作为提取前的快速门，多扫无害）。
func ShouldValidateAssetRefs(c *gin.Context, body []byte) bool {
	if c.Request.Method != http.MethodPost {
		return false
	}
	if !assetPaths[c.Request.URL.Path] {
		return false
	}
	// 总开关关闭时 ValidateAssetRefs 本来就不介入；在这里先短路，免得每个视频/生图
	// POST 都整包复制一份转小写（body 可能带几十 MB 的 base64）。
	if !system_setting.GetArkAssetLibrarySettings().Enabled {
		return false
	}
	// 用不分配内存的 ASCII 折叠匹配，避免大 multipart 每请求都复制一整份 body。
	if containsFoldASCII(body, []byte("asset:")) ||
		containsFoldASCII(body, []byte(`asset:\/`)) ||
		containsFoldASCII(body, []byte(`\u0061sset:`)) {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	isJSON := len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
	if !isJSON {
		// 二进制 multipart 里出现 \/、\u 是常态；为它们走整包 URL 解码没有收益，
		// 反而会把几十 MB 的图片/视频复制好几遍。
		return false
	}
	return bytes.Contains(body, []byte(`\/`)) || bytes.Contains(body, []byte(`\u`))
}

// containsFoldASCII 在 b 中查找 needle（needle 必须是小写 ASCII），大小写不敏感。
func containsFoldASCII(b, needle []byte) bool {
	if len(needle) == 0 {
		return true
	}
	for i := 0; i+len(needle) <= len(b); i++ {
		matched := true
		for j := 0; j < len(needle); j++ {
			c := b[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != needle[j] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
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
	refs, err := ExtractAssetRefs(body)
	if err != nil {
		if _, ok := err.(errIllegalAssetRef); ok {
			return &AssetValidationError{Status: http.StatusBadRequest, Message: "非法素材引用"}
		}
		return &AssetValidationError{Status: http.StatusBadRequest, Message: "请求体不是合法的 JSON"}
	}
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
	// 用户分组不在允许名单内：本人/他人素材都拒绝；纯白名单引用仍然放行。
	usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	if !AssetRefsGroupAllowed(userId, usingGroup) {
		return &AssetValidationError{Status: http.StatusForbidden, Message: "素材库未对当前账号分组开放"}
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
		// 终态检查：处理中/失败的素材不能用于生成（白名单引用不走这里，不受影响）。
		switch asset.Status {
		case model.ArkAssetStatusProcessing:
			return &AssetValidationError{
				Status:  http.StatusBadRequest,
				Message: "素材 " + id + " 仍在处理中",
			}
		case model.ArkAssetStatusFailed:
			return &AssetValidationError{
				Status:  http.StatusBadRequest,
				Message: "素材 " + id + " 处理失败，不能使用",
			}
		}
		scopes[asset.ScopeHash] = true
		hitIDs = append(hitIDs, id)
	}

	// 属主冻结 → asset:// 不可用于生成（可查看/删除）。覆盖表查询出错视为不可用：
	// 不能 fail-open 放过冻结用户。
	ov, err := GetOverride(ownerId)
	if err != nil {
		return &AssetValidationError{Status: http.StatusServiceUnavailable, Message: "素材库暂时不可用"}
	}
	if ov.Frozen {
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
