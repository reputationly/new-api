package arkassetlib

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"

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
