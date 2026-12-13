package doubao

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// arkAssetWaitTimeout 提交请求里同步等待素材入库的上限。图片实测约 5 秒 Active，视频更慢。
const arkAssetWaitTimeout = 2 * time.Minute

type sharedGroupProvider struct {
	api       arkasset.AssetAPI
	scopeHash string
}

func (p *sharedGroupProvider) SharedGroupID(ctx context.Context, refresh bool) (string, error) {
	if refresh {
		arkassetlib.InvalidateSharedGroup(p.scopeHash)
	}
	return arkassetlib.EnsureSharedGroup(ctx, p.api, p.scopeHash)
}

// resolveArkAssets 是入库的接缝，单测替换它以免真打素材库。
var resolveArkAssets = func(ctx context.Context, api arkasset.AssetAPI, scope, owner, groupName string, recorder arkasset.Recorder, items []arkasset.Item) (map[string]string, error) {
	provider := &sharedGroupProvider{api: api, scopeHash: arkassetlib.HashScope(scope)}
	return arkasset.NewUploaderWithOwnerAndProvider(api, scope, owner, groupName, provider, recorder).Resolve(ctx, items)
}

// assetEndpoint / resolveAssetBackend / buildAssetAPI / assetError 的实体已移到
// service/arkassetlib（volcengine 适配器与管理接口共用），这里只留薄壳保持本包
// 既有测试与调用点不动。
func assetEndpoint(settings dto.ChannelOtherSettings, baseURL string) string {
	// 与 arkassetlib 内部实现同一逻辑，保留它是协议无关的纯函数语义
	// （不像 ResolveBackend 会按 host 识别协议）。
	if ep := strings.TrimSpace(settings.ArkAssetEndpoint); ep != "" {
		return strings.TrimRight(ep, "/")
	}
	return arkassetlib.ResolveBackend(dto.ChannelOtherSettings{
		ArkAssetProtocol: arkasset.ProtocolArk,
		ArkAssetEndpoint: settings.ArkAssetEndpoint,
	}, baseURL).Endpoint
}

type assetBackend = arkassetlib.Backend

func resolveAssetBackend(settings dto.ChannelOtherSettings, baseURL string) assetBackend {
	return arkassetlib.ResolveBackend(settings, baseURL)
}

func buildAssetAPI(backend assetBackend, settings dto.ChannelOtherSettings, apiKey string, httpClient *http.Client) (arkasset.AssetAPI, string, error) {
	return arkassetlib.BuildAPI(backend, settings, apiKey, httpClient)
}

func assetError(err error) error {
	return arkassetlib.AssetError(err)
}

// collectAssetItems 挑出要入库的媒体：http(s) 的图片与视频。音频不涉及人脸不入库；
// data: 说明入站卸载没开或失败了，素材库只收公网 URL，只能原样直传；asset:// 已是素材。
func collectAssetItems(content []ContentItem) []arkasset.Item {
	var items []arkasset.Item
	for _, it := range content {
		if it.ImageURL != nil && isHTTPURL(it.ImageURL.URL) {
			items = append(items, arkasset.Item{URL: it.ImageURL.URL, Type: arkasset.AssetTypeImage})
		}
		if it.VideoURL != nil && isHTTPURL(it.VideoURL.URL) {
			items = append(items, arkasset.Item{URL: it.VideoURL.URL, Type: arkasset.AssetTypeVideo})
		}
	}
	return items
}

func isHTTPURL(s string) bool {
	l := strings.ToLower(s)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

func applyAssetIDs(content []ContentItem, ids map[string]string) {
	for i := range content {
		if m := content[i].ImageURL; m != nil {
			if id, ok := ids[m.URL]; ok {
				m.URL = "asset://" + id
			}
		}
		if m := content[i].VideoURL; m != nil {
			if id, ok := ids[m.URL]; ok {
				m.URL = "asset://" + id
			}
		}
	}
}

// autoGroupName 自动入库统一落到该素材库账号的共享组；用户隔离由本地
// ArkAsset.UserId 承担，不再按用户建组。
func autoGroupName() string {
	return arkassetlib.SharedGroupName
}

// useArkAssets 把 content 里的参考图 / 视频换成素材库引用。
func (a *TaskAdaptor) useArkAssets(c *gin.Context, info *relaycommon.RelayInfo, body *requestPayload) error {
	items := collectAssetItems(body.Content)
	if len(items) == 0 {
		return nil
	}
	// 用户分组不在素材库允许名单内：自动入库也不参与，原样透传。
	if !arkassetlib.UserGroupAllowed(info.UserId) {
		logger.LogInfo(c, "ark asset: 用户分组未开放素材库，自动入库跳过")
		return nil
	}

	// 认证门槛：开关打开且用户无资格（或已冻结）时跳过入库、原样透传——
	// 自动入库是生成链路的内部优化，不能因为它把本来能生成的请求挡掉。
	libSettings := system_setting.GetArkAssetLibrarySettings()
	if libSettings.AutoIngestRequireCertification {
		eli := arkassetlib.EligibilityForAutoIngest(info.UserId)
		if !eli.Eligible || eli.Frozen {
			logger.LogInfo(c, "ark asset: 用户未通过认证门槛，自动入库跳过，原样透传")
			return nil
		}
	}

	settings := info.ChannelOtherSettings
	backend := arkassetlib.ResolveBackend(settings, a.baseURL)
	httpClient := service.GetHttpClient()
	if proxy := info.ChannelSetting.Proxy; proxy != "" {
		pc, err := service.NewProxyHttpClient(proxy)
		if err != nil {
			return fmt.Errorf("new proxy http client failed: %w", err)
		}
		httpClient = pc
	}
	api, scope, err := arkassetlib.BuildAPI(backend, settings, a.apiKey, httpClient)
	if err != nil {
		return err
	}

	// 有效属主：子账号的素材归主账号。查不到（缓存/DB 异常）时退化为本人，
	// 宁可隔离过度也不可跨用户复用。
	ownerId := info.UserId
	if id, _, oerr := arkassetlib.EffectiveOwnerId(info.UserId); oerr == nil && id > 0 {
		ownerId = id
	}
	owner := strconv.Itoa(ownerId)
	recorder := arkassetlib.NewRecorder(ownerId, arkassetlib.HashScope(scope))

	ctx, cancel := context.WithTimeout(c.Request.Context(), arkAssetWaitTimeout)
	defer cancel()
	start := time.Now()

	// 智能入库：图片判断写实人脸；视频抽 3 帧判断。命中复用的直接引用，
	// 无人脸的直传并登记为 PrivacyInformation 兜底候选。
	scopeHash := arkassetlib.HashScope(scope)
	var imageInputs []arkassetlib.PlanInput
	var videoURLs []string
	for _, it := range items {
		switch it.Type {
		case arkasset.AssetTypeImage:
			imageInputs = append(imageInputs, arkassetlib.PlanInput{URL: it.URL})
		case arkasset.AssetTypeVideo:
			videoURLs = append(videoURLs, it.URL)
		}
	}
	decisions := arkassetlib.PlanSmartIngest(ctx, ownerId, scopeHash, imageInputs)
	decisions = append(decisions, arkassetlib.PlanSmartIngestVideos(ctx, ownerId, scopeHash, videoURLs)...)
	decisionOf := map[string]arkassetlib.IngestDecision{}
	for _, d := range decisions {
		decisionOf[d.URL] = d
	}
	ids := map[string]string{}
	ingestItems := make([]arkasset.Item, 0, len(items))
	var passthrough []arkassetlib.IngestDecision
	reuseCount, passCount, faceCount, errCount := 0, 0, 0, 0
	// 按原始 content 顺序组装，开关关闭时入库清单与改造前完全一致。
	for _, it := range items {
		d, ok := decisionOf[it.URL]
		if !ok {
			ingestItems = append(ingestItems, it)
			continue
		}
		switch d.Action {
		case arkassetlib.IngestActionReuse:
			ids[d.URL] = d.AssetID
			reuseCount++
		case arkassetlib.IngestActionPassthrough:
			passthrough = append(passthrough, d)
			passCount++
		default:
			key := ""
			if d.ContentHex != "" {
				key = "sha256:" + d.ContentHex
			}
			itemType := d.Type
			if itemType == "" {
				itemType = it.Type
			}
			ingestItems = append(ingestItems, arkasset.Item{URL: d.URL, Type: itemType, Key: key})
			switch d.Reason {
			case "detect-face", "cache-face":
				faceCount++
			case "detect-error", "timeout":
				errCount++
			}
		}
	}
	if len(ingestItems) > 0 {
		resolved, err := resolveArkAssets(ctx, api, scope, owner, autoGroupName(), recorder, ingestItems)
		if err != nil {
			logger.LogWarn(c, fmt.Sprintf("ark asset: 素材入库失败（协议=%s 地址=%s %d 个媒体，耗时 %s）：%s",
				backend.Protocol, backend.Endpoint, len(ingestItems), time.Since(start), err.Error()))
			return arkassetlib.AssetError(err)
		}
		for u, id := range resolved {
			ids[u] = id
		}
	}
	applyAssetIDs(body.Content, ids)
	if len(passthrough) > 0 {
		a.arkPrivacy = &arkPrivacyRetry{
			body:        body,
			api:         api,
			scope:       scope,
			owner:       owner,
			groupName:   autoGroupName(),
			recorder:    recorder,
			passthrough: passthrough,
		}
	}
	logger.LogInfo(c, fmt.Sprintf("ark asset 智能入库：图片 %d 张、视频 %d 个，复用 %d、无人脸直传 %d、有人脸入库 %d、识别失败 %d，耗时 %s",
		len(imageInputs), len(videoURLs), reuseCount, passCount, faceCount, errCount, time.Since(start)))
	return nil
}

// arkPrivacyRetry 漏判兜底重发所需的全部上下文（每请求一个适配器实例，存结构体安全）。
type arkPrivacyRetry struct {
	body        *requestPayload
	api         arkasset.AssetAPI
	scope       string
	owner       string
	groupName   string
	recorder    arkasset.Recorder
	passthrough []arkassetlib.IngestDecision
}
