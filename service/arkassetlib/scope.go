package arkassetlib

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// ChannelScopeHash 渠道素材库账号的隔离键。仅视频/火山两类渠道有素材库可言；
// 用与入库同一管线（ResolveBackend + BuildAPI）得出 scope 再取 sha256，
// 保证与落库的 ScopeHash 是同一函数产出。bearer 模式用渠道 key 作身份。
func ChannelScopeHash(ch *model.Channel) (string, bool) {
	if ch.Type != constant.ChannelTypeDoubaoVideo && ch.Type != constant.ChannelTypeVolcEngine {
		return "", false
	}
	settings := ch.GetOtherSettings()
	backend := ResolveBackend(settings, ch.GetBaseURL())
	scope := ScopeString(backend, settings, ch.Key)
	if scope == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(scope))
	return hex.EncodeToString(sum[:]), true
}

// ScopeString 与 BuildAPI 同口径地算出 scope 明文（不构造客户端、不做协议必填校验——
// scope 只用于隔离键，缺 AK/SK 的移动云渠道按 bearer 身份算，反正入库也入不进去）。
func ScopeString(backend Backend, settings dto.ChannelOtherSettings, apiKey string) string {
	accessKey := strings.TrimSpace(settings.ArkAssetAccessKey)
	secretKey := strings.TrimSpace(settings.ArkAssetSecretKey)
	if backend.Protocol == arkasset.ProtocolEcloud {
		cfg := arkasset.EcloudConfig{Endpoint: backend.Endpoint, AccessKey: accessKey, SecretKey: secretKey}
		return arkasset.EcloudScope(cfg)
	}
	return arkasset.Scope(arkConfig(backend, settings, apiKey))
}

// HashScope 与 ChannelScopeHash 相同的散列，供入库侧使用。
func HashScope(scope string) string {
	sum := sha256.Sum256([]byte(scope))
	return hex.EncodeToString(sum[:])
}

// ── 托管渠道 ───────────────────────────────────────────────────────────────

// HostingRequirementsOK 托管渠道要求：类型 45/54、协议解析为 ark；鉴权为 Bearer 时须单 Key 且 Key 非空，否则 AK 与 SK 均非空。
func HostingRequirementsOK(ch *model.Channel) bool {
	if ch.Type != constant.ChannelTypeDoubaoVideo && ch.Type != constant.ChannelTypeVolcEngine {
		return false
	}
	settings := ch.GetOtherSettings()
	backend := ResolveBackend(settings, ch.GetBaseURL())
	if backend.Protocol != arkasset.ProtocolArk {
		return false
	}
	if EffectiveAuthMode(settings) == AuthBearer {
		// Bearer 模式下素材空间按 API Key 隔离：多 Key 渠道各把 Key 各是一个素材空间，
		// 生成的 key 与入库的 key 不保证同一把，素材会不可见，故多 Key 不可托管。
		return !ch.ChannelInfo.IsMultiKey && strings.TrimSpace(ch.Key) != ""
	}
	return strings.TrimSpace(settings.ArkAssetAccessKey) != "" && strings.TrimSpace(settings.ArkAssetSecretKey) != ""
}

// HostingChannel 取托管渠道（必须满足 HostingRequirementsOK）。
func HostingChannel() (*model.Channel, error) {
	settings := system_setting.GetArkAssetLibrarySettings()
	if settings.HostingChannelId == 0 {
		return nil, errHostingNotConfigured()
	}
	ch, err := model.GetChannelById(settings.HostingChannelId, true)
	if err != nil {
		return nil, errHostingNotConfigured()
	}
	if !HostingRequirementsOK(ch) {
		return nil, errHostingNotConfigured()
	}
	return ch, nil
}

// HostingAPI 托管渠道的素材客户端 + scope。调用方负责已确认 Enabled 与资格。
func HostingAPI() (*arkasset.Client, string, *model.Channel, error) {
	ch, err := HostingChannel()
	if err != nil {
		return nil, "", nil, err
	}
	settings := ch.GetOtherSettings()
	backend := ResolveBackend(settings, ch.GetBaseURL())
	httpClient := service.GetHttpClient()
	if proxy := ch.GetSetting().Proxy; proxy != "" {
		if pc, perr := service.NewProxyHttpClient(proxy); perr == nil {
			httpClient = pc
		}
	}
	api, scope, err := BuildAPI(backend, settings, ch.Key, httpClient)
	if err != nil {
		return nil, "", nil, errHostingNotConfigured()
	}
	client, ok := api.(*arkasset.Client)
	if !ok {
		return nil, "", nil, errHostingNotConfigured()
	}
	return client, scope, ch, nil
}

// HostingScopeHash 托管 scope 的散列。
func HostingScopeHash() (string, error) {
	_, scope, _, err := HostingAPI()
	if err != nil {
		return "", err
	}
	return HashScope(scope), nil
}

// ── 按 scope 找客户端（后台任务用） ─────────────────────────────────────────

type scopeCacheEntry struct {
	api      arkasset.AssetAPI
	scope    string
	cachedAt time.Time
}

var scopeAPIs sync.Map // scopeHash -> scopeCacheEntry

const scopeAPICacheTTL = 5 * time.Minute

// APIForScope 遍历 45/54 渠道找到 ChannelScopeHash 相同的那个，构造客户端（带缓存）。
func APIForScope(scopeHash string) (arkasset.AssetAPI, string, error) {
	if v, ok := scopeAPIs.Load(scopeHash); ok {
		entry := v.(scopeCacheEntry)
		if time.Since(entry.cachedAt) < scopeAPICacheTTL {
			return entry.api, entry.scope, nil
		}
	}
	var channels []*model.Channel
	if err := model.DB.Where("type IN ?", []int{constant.ChannelTypeDoubaoVideo, constant.ChannelTypeVolcEngine}).Find(&channels).Error; err != nil {
		return nil, "", err
	}
	for _, ch := range channels {
		hash, ok := ChannelScopeHash(ch)
		if !ok || hash != scopeHash {
			continue
		}
		settings := ch.GetOtherSettings()
		backend := ResolveBackend(settings, ch.GetBaseURL())
		httpClient := service.GetHttpClient()
		if proxy := ch.GetSetting().Proxy; proxy != "" {
			if pc, perr := service.NewProxyHttpClient(proxy); perr == nil {
				httpClient = pc
			}
		}
		api, scope, err := BuildAPI(backend, settings, ch.Key, httpClient)
		if err != nil {
			return nil, "", err
		}
		scopeAPIs.Store(scopeHash, scopeCacheEntry{api: api, scope: scope, cachedAt: time.Now()})
		return api, scope, nil
	}
	return nil, "", errScopeNotFound()
}

// ResetScopeCache 测试用：清掉 scope 客户端缓存。
func ResetScopeCache() {
	scopeAPIs = sync.Map{}
}

// ── 允许使用素材库的用户分组 ─────────────────────────────────────────────────

// groupGateEnabled 生产恒为 true；单测里跨包调用 DisableGroupGateForTest 关闭分组门禁，
// 避免每个包都去铺一套渠道/分组数据。
var groupGateEnabled atomic.Bool

func init() { groupGateEnabled.Store(true) }

// DisableGroupGateForTest 单测用：关闭分组门禁，返回恢复函数。
func DisableGroupGateForTest() func() {
	groupGateEnabled.Store(false)
	return func() { groupGateEnabled.Store(true) }
}

type allowedGroupsEntry struct {
	at     time.Time
	groups map[string]bool
}

var (
	allowedGroupsMu    sync.Mutex
	allowedGroupsCache allowedGroupsEntry
)

// AllowedUserGroups 允许使用素材库的用户分组：
// 与托管渠道同 scope、且开启了「参考图/参考视频先入素材库」的 Seedance 渠道 group 并集。
// 这样 org/dev 这种多渠道线路都能覆盖，又不会把不同素材库账号的分组混进来。
func AllowedUserGroups() map[string]bool {
	allowedGroupsMu.Lock()
	defer allowedGroupsMu.Unlock()
	if time.Since(allowedGroupsCache.at) < 30*time.Second && allowedGroupsCache.groups != nil {
		out := make(map[string]bool, len(allowedGroupsCache.groups))
		for k, v := range allowedGroupsCache.groups {
			out[k] = v
		}
		return out
	}
	groups := map[string]bool{}
	settings := system_setting.GetArkAssetLibrarySettings()
	if settings.HostingChannelId != 0 {
		if hosting, err := model.GetChannelById(settings.HostingChannelId, true); err == nil {
			if hostingHash, ok := ChannelScopeHash(hosting); ok {
				var channels []*model.Channel
				if err := model.DB.Where("type IN ? AND status = ?",
					[]int{constant.ChannelTypeDoubaoVideo, constant.ChannelTypeVolcEngine},
					common.ChannelStatusEnabled).Find(&channels).Error; err == nil {
					for _, ch := range channels {
						if !ch.GetOtherSettings().ArkAssetEnabled {
							continue
						}
						hash, ok := ChannelScopeHash(ch)
						if !ok || hash != hostingHash {
							continue
						}
						for _, g := range strings.Split(ch.Group, ",") {
							if g = strings.TrimSpace(g); g != "" {
								groups[g] = true
							}
						}
					}
				}
			}
		}
	}
	if len(groups) > 0 {
		// auto 分组的用户可以被路由到任意分组；只要存在可用渠道就允许。
		groups["auto"] = true
	}
	allowedGroupsCache = allowedGroupsEntry{at: time.Now(), groups: groups}
	out := make(map[string]bool, len(groups))
	for k, v := range groups {
		out[k] = v
	}
	return out
}

type anyAssetGroupsEntry struct {
	at     time.Time
	groups map[string]bool
}

var (
	anyAssetGroupsMu    sync.Mutex
	anyAssetGroupsCache anyAssetGroupsEntry
)

// AssetGroupsWithLibrary 所有开启素材库的 Seedance 渠道 group 并集（不要求同 scope）。
// 用于 asset:// 校验：请求实际走哪个分组，就按那个分组有没有素材库渠道判断。
func AssetGroupsWithLibrary() map[string]bool {
	anyAssetGroupsMu.Lock()
	defer anyAssetGroupsMu.Unlock()
	if time.Since(anyAssetGroupsCache.at) < 30*time.Second && anyAssetGroupsCache.groups != nil {
		out := make(map[string]bool, len(anyAssetGroupsCache.groups))
		for k, v := range anyAssetGroupsCache.groups {
			out[k] = v
		}
		return out
	}
	groups := map[string]bool{}
	var channels []*model.Channel
	if err := model.DB.Where("type IN ? AND status = ?",
		[]int{constant.ChannelTypeDoubaoVideo, constant.ChannelTypeVolcEngine},
		common.ChannelStatusEnabled).Find(&channels).Error; err == nil {
		for _, ch := range channels {
			if !ch.GetOtherSettings().ArkAssetEnabled {
				continue
			}
			for _, g := range strings.Split(ch.Group, ",") {
				if g = strings.TrimSpace(g); g != "" {
					groups[g] = true
				}
			}
		}
	}
	anyAssetGroupsCache = anyAssetGroupsEntry{at: time.Now(), groups: groups}
	out := make(map[string]bool, len(groups))
	for k, v := range groups {
		out[k] = v
	}
	return out
}

// AssetRefsGroupAllowed asset:// 引用校验的分组口径：优先看请求实际使用的分组，
// auto/空时回落到用户分组；管理员豁免。
func AssetRefsGroupAllowed(userId int, usingGroup string) bool {
	if !groupGateEnabled.Load() {
		return true
	}
	if userId <= 0 {
		return false
	}
	uc, err := model.GetUserCache(userId)
	if err != nil {
		return false
	}
	if uc.Role >= common.RoleAdminUser {
		return true
	}
	if usingGroup != "" && usingGroup != "auto" {
		return AssetGroupsWithLibrary()[usingGroup]
	}
	return UserGroupAllowed(userId)
}

// resetAllowedGroupsCacheForTest 清空允许分组缓存（测试用）。// resetAllowedGroupsCacheForTest 清空允许分组缓存（测试用）。
func resetAllowedGroupsCacheForTest() {
	allowedGroupsMu.Lock()
	allowedGroupsCache = allowedGroupsEntry{}
	allowedGroupsMu.Unlock()
	anyAssetGroupsMu.Lock()
	anyAssetGroupsCache = anyAssetGroupsEntry{}
	anyAssetGroupsMu.Unlock()
}

// UserGroupAllowed 用户（含子账号按主账号）是否在允许分组内；管理员豁免。
func UserGroupAllowed(userId int) bool {
	if !groupGateEnabled.Load() {
		return true
	}
	// 总开关关闭时门禁短路：自动入库等存量能力不受分组白名单影响。
	if !system_setting.GetArkAssetLibrarySettings().Enabled {
		return true
	}
	if userId <= 0 {
		return false
	}
	uc, err := model.GetUserCache(userId)
	if err != nil {
		return false
	}
	if uc.Role >= common.RoleAdminUser {
		return true
	}
	ownerId, _ := effectiveOwnerFromCache(uc)
	owner := uc
	if ownerId != uc.Id {
		if oc, err := model.GetUserCache(ownerId); err == nil {
			owner = oc
		}
	}
	if owner.Group == "" {
		return false
	}
	return AllowedUserGroups()[owner.Group]
}
