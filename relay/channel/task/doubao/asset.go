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
	"github.com/QuantumNous/new-api/types"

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

// prepareAutoIngestCapacity 同为单测接缝：验证请求内 asset:// 会进入淘汰排除集。
var prepareAutoIngestCapacity = arkassetlib.PrepareAutoIngestCapacity
var planSmartIngest = arkassetlib.PlanSmartIngest
var planSmartIngestVideos = arkassetlib.PlanSmartIngestVideos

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

// currentAssetRefIDs 收集请求体里已经替换成 asset:// 的 ID，供配额腾位时排除，
// 避免删掉当前请求马上要复用的素材。
func currentAssetRefIDs(body *requestPayload) map[string]bool {
	out := map[string]bool{}
	if body == nil {
		return out
	}
	for i := range body.Content {
		if m := body.Content[i].ImageURL; m != nil && strings.HasPrefix(m.URL, "asset://") {
			out[strings.TrimPrefix(m.URL, "asset://")] = true
		}
		if m := body.Content[i].VideoURL; m != nil && strings.HasPrefix(m.URL, "asset://") {
			out[strings.TrimPrefix(m.URL, "asset://")] = true
		}
		if m := body.Content[i].AudioURL; m != nil && strings.HasPrefix(m.URL, "asset://") {
			out[strings.TrimPrefix(m.URL, "asset://")] = true
		}
	}
	return out
}

// autoGroupName 自动入库统一落到该素材库账号的共享组；用户隔离由本地
// ArkAsset.UserId 承担，不再按用户建组。
func autoGroupName() string {
	return arkassetlib.SharedGroupName
}

// autoIngestQuotaExceededError 人脸必需素材放不下时返回的明确业务错误；
// 不把这类请求原样透传给上游，否则用户只会看到难以理解的隐私拦截失败。
func autoIngestQuotaExceededError() error {
	return types.NewErrorWithStatusCode(
		fmt.Errorf("素材库配额已满，带人脸参考图无法入库；请删除素材或提高配额后重试"),
		types.ErrorCode("ark_asset_quota_exceeded"),
		http.StatusForbidden,
		types.ErrOptionWithSkipRetry(),
	)
}

// useArkAssets 把 content 里的参考图 / 视频换成素材库引用。
func (a *TaskAdaptor) useArkAssets(c *gin.Context, info *relaycommon.RelayInfo, body *requestPayload) error {
	items := collectAssetItems(body.Content)
	if len(items) == 0 {
		return nil
	}
	// 认证门槛：开关打开且用户无资格（或已冻结）时跳过入库、原样透传——
	// 自动入库是生成链路的内部优化，不能因为它把本来能生成的请求挡掉。
	libSettings := system_setting.GetArkAssetLibrarySettings()
	eli := arkassetlib.EligibilityForAutoIngest(info.UserId)
	// 冻结是硬门禁，不依赖「自动入库需要认证」开关：冻结后连后台自动入库也要停。
	if eli.Frozen {
		logger.LogInfo(c, "ark asset: 用户素材库已冻结，自动入库跳过")
		return nil
	}
	if libSettings.AutoIngestRequireCertification && !eli.Eligible {
		logger.LogInfo(c, "ark asset: 用户未通过认证门槛，自动入库跳过，原样透传")
		return nil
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
	decisions := planSmartIngest(ctx, ownerId, scopeHash, imageInputs)
	decisions = append(decisions, planSmartIngestVideos(ctx, ownerId, scopeHash, videoURLs)...)
	decisionOf := map[string]arkassetlib.IngestDecision{}
	for _, d := range decisions {
		decisionOf[d.URL] = d
	}
	ids := map[string]string{}
	reusedIDs := map[string]bool{}
	ingestItems := make([]arkasset.Item, 0, len(items))
	ingestRequired := make([]bool, 0, len(items))
	var passthrough []arkassetlib.IngestDecision
	reuseCount, passCount, faceCount, errCount := 0, 0, 0, 0
	quotaSkipped := 0
	// 按原始 content 顺序组装，开关关闭时入库清单与改造前完全一致。
	for _, it := range items {
		d, ok := decisionOf[it.URL]
		if !ok {
			ingestItems = append(ingestItems, it)
			ingestRequired = append(ingestRequired, false)
			continue
		}
		switch d.Action {
		case arkassetlib.IngestActionReuse:
			ids[d.URL] = d.AssetID
			reusedIDs[d.AssetID] = true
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
			ingestRequired = append(ingestRequired, d.Reason == "detect-face" || d.Reason == "cache-face")
			switch d.Reason {
			case "detect-face", "cache-face":
				faceCount++
			case "detect-error", "timeout":
				errCount++
			}
		}
	}
	if len(ingestItems) > 0 {
		excludeIDs := currentAssetRefIDs(body)
		for id := range reusedIDs {
			excludeIDs[id] = true
		}
		allowed, evicted := prepareAutoIngestCapacity(
			ctx, api, scopeHash, ownerId, len(ingestItems), excludeIDs,
		)
		if evicted > 0 {
			logger.LogInfo(c, fmt.Sprintf("ark asset: 智能入库配额不足，已淘汰 %d 个最久未用的自动入库素材腾位（不影响手动上传素材）", evicted))
		}
		if allowed < len(ingestItems) {
			requiredCount := 0
			for _, required := range ingestRequired {
				if required {
					requiredCount++
				}
			}
			if allowed < requiredCount {
				logger.LogWarn(c, fmt.Sprintf("ark asset: 智能入库配额不足，%d 个人脸必需素材无法入库，返回配额错误", requiredCount))
				return autoIngestQuotaExceededError()
			}
			quotaSkipped = len(ingestItems) - allowed
			// 人脸必需项优先；识别失败/无结论等可退让项放后面，放不下就保留原 URL。
			selected := make([]arkasset.Item, 0, allowed)
			for i, it := range ingestItems {
				if ingestRequired[i] && len(selected) < allowed {
					selected = append(selected, it)
				}
			}
			for i, it := range ingestItems {
				if !ingestRequired[i] && len(selected) < allowed {
					selected = append(selected, it)
				}
			}
			logger.LogWarn(c, fmt.Sprintf("ark asset: 智能入库配额不足，%d 个可退让素材无法入库，保留原始 URL 透传", quotaSkipped))
			ingestItems = selected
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
	logger.LogInfo(c, fmt.Sprintf("ark asset 智能入库：图片 %d 张、视频 %d 个，复用 %d、无人脸直传 %d、有人脸候选 %d、识别失败 %d、配额跳过 %d，耗时 %s",
		len(imageInputs), len(videoURLs), reuseCount, passCount, faceCount, errCount, quotaSkipped, time.Since(start)))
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
