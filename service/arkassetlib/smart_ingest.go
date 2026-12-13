package arkassetlib

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/moderation"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/samber/hot"
)

// 智能入库决策动作。
const (
	IngestActionReuse       = "reuse"       // 本地已有同 URL / 同内容素材，直接引用
	IngestActionPassthrough = "passthrough" // 判定无人脸，原 URL 直传不入库
	IngestActionIngest      = "ingest"      // 入库
)

// PlanInput 一张待决策的参考图。ContentHex 已知时（如 data: 已落 OBS）跳过下载。
type PlanInput struct {
	URL        string
	ContentHex string
}

// IngestDecision 一张图的决策结果。
type IngestDecision struct {
	URL        string
	Type       string
	Action     string
	AssetID    string
	ContentHex string
	Reason     string
}

const maxFaceDetectImageBytes = 30 * 1024 * 1024

// smartDownload SSRF 防护下载（可替换打桩）。返回 nil error 时第二返回值为完整字节。
var smartDownload = func(ctx context.Context, url string) ([]byte, string, error) {
	resp, err := service.DoDownloadRequestWithContext(ctx, url, "ark_face_detect")
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("download status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxFaceDetectImageBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxFaceDetectImageBytes {
		return nil, "", fmt.Errorf("image too large")
	}
	mime := resp.Header.Get("Content-Type")
	return data, mime, nil
}

// faceDetectEndpoint 识别调用目标：自调用本站 chat completions。包级变量供测试替换。
var faceDetectEndpoint = func() string {
	base := strings.TrimRight(strings.TrimSpace(system_setting.ServerAddress), "/")
	if base == "" {
		return ""
	}
	return base + "/v1/chat/completions"
}

// faceDetectHTTPDo 识别请求的 HTTP 执行（可替换打桩）。
var faceDetectHTTPDo = func(req *http.Request) (*http.Response, error) {
	client := service.GetHttpClient()
	if client == nil {
		client = http.DefaultClient
	}
	return client.Do(req)
}

// faceDetectSystemPrompt 识别提示词：只判断“写实人脸”，不区分真人还是 AI 合成。
// 写实虚拟角色（看起来像照片的人像）要算有，卡通/动漫/风格化 3D 不算。
const faceDetectSystemPrompt = "你是图像审核助手，只判断图片里是否出现写实人脸。写实人脸指看起来像真实照片、AI 生成的写实人像、写实数字人的人脸，包括正脸、侧脸、部分遮挡、远景中仍可辨认的人脸。卡通、动漫、插画、风格化 3D 渲染角色、雕塑、玩偶、面具、只露出背影或身体其他部位都不算。只输出一行 JSON，不要任何解释：{\"real_face\": true} 或 {\"real_face\": false}。"

const faceDetectUserPrompt = "这张图片里有没有写实人脸？"

// buildFaceDetectPayload 构造识别请求体（规格 §5 形状）。
func buildFaceDetectPayload(modelName, imageURL string) ([]byte, error) {
	body := map[string]any{
		"model":       modelName,
		"temperature": 0,
		"max_tokens":  20,
		"stream":      false,
		// 必须关思考：deepseek-v4-1-flash 默认思考会把 20 个 token 全耗在推理上、正文为空，
		// 识别永远落到「失败→入库」，功能静默失效；qwen3.8-flash-fp8 虽能出结论但延迟翻三倍。
		// 实测两者都认 reasoning_effort=none（chat_template_kwargs 只有 qwen 认）。
		"reasoning_effort": "none",
		"messages": []any{
			map[string]any{"role": "system", "content": faceDetectSystemPrompt},
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "text", "text": faceDetectUserPrompt},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": imageURL}},
			}},
		},
	}
	return common.Marshal(body)
}

// FaceDetectConfigured 识别模型与平台内部令牌是否就绪。令牌必须属于管理员且启用。
func FaceDetectConfigured() bool {
	settings := system_setting.GetArkAssetLibrarySettings()
	if strings.TrimSpace(settings.FaceDetectModel) == "" || settings.FaceDetectTokenId <= 0 {
		return false
	}
	return faceDetectTokenKey(settings.FaceDetectTokenId) != ""
}

// FaceDetectTokenKeyForTest 取内部令牌的 key（管理端「测试识别」用）；令牌不存在、
// 未启用或属主非管理员时返回空。
func FaceDetectTokenKeyForTest(tokenId int) string {
	return faceDetectTokenKey(tokenId)
}

// SmartDownloadForTest SSRF 防护下载（管理端「测试识别」用）。
func SmartDownloadForTest(ctx context.Context, url string) ([]byte, string, error) {
	return smartDownload(ctx, url)
}

// faceDetectTokenKey 取内部令牌的 key；令牌不存在、未启用或属主非管理员时返回空。
func faceDetectTokenKey(tokenId int) string {
	var token model.Token
	if err := model.DB.Where("id = ?", tokenId).First(&token).Error; err != nil {
		return ""
	}
	if token.Status != common.TokenStatusEnabled {
		return ""
	}
	var user model.User
	if err := model.DB.Where("id = ?", token.UserId).First(&user).Error; err != nil {
		return ""
	}
	if user.Role < common.RoleAdminUser {
		return ""
	}
	return token.Key
}

// parseFaceDetectOutput 从模型输出里解析 real_face。必须是布尔值才算明确结论。
func parseFaceDetectOutput(content string) (bool, bool) {
	content = strings.TrimSpace(content)
	content = strings.TrimPrefix(content, "```json")
	content = strings.TrimPrefix(content, "```")
	content = strings.TrimSuffix(content, "```")
	start := strings.Index(content, "{")
	if start < 0 {
		return false, false
	}
	depth := 0
	end := -1
	for i := start; i < len(content); i++ {
		switch content[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				end = i
			}
		}
		if end >= 0 {
			break
		}
	}
	if end < 0 {
		return false, false
	}
	var parsed struct {
		RealFace bool `json:"real_face"`
	}
	if err := common.Unmarshal([]byte(content[start:end+1]), &parsed); err != nil {
		return false, false
	}
	// 布尔缺省 false 无法区分「没写」与「false」——只有键真实存在才算明确。
	var probe map[string]any
	if err := common.Unmarshal([]byte(content[start:end+1]), &probe); err != nil {
		return false, false
	}
	v, ok := probe["real_face"]
	if !ok {
		return false, false
	}
	if _, isBool := v.(bool); !isBool {
		return false, false
	}
	return parsed.RealFace, true
}

// DetectRealFace 执行一次识别调用。返回 (real_face, 明确结论, 原始输出, error)。
// imageData 非空时用 data URL，否则用 imageURL 原值。测试接口与本模块共用此函数。
func DetectRealFace(ctx context.Context, tokenKey, modelName, imageURL string, imageData []byte, mime string) (bool, bool, string, error) {
	endpoint := faceDetectEndpoint()
	if endpoint == "" {
		return false, false, "", fmt.Errorf("站点未配置服务器地址(ServerAddress)")
	}
	effectiveURL := imageURL
	if len(imageData) > 0 {
		if mime == "" || !strings.HasPrefix(mime, "image/") {
			mime = http.DetectContentType(imageData)
		}
		effectiveURL = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(imageData)
	}
	payload, err := buildFaceDetectPayload(modelName, effectiveURL)
	if err != nil {
		return false, false, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return false, false, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer sk-"+tokenKey)
	req.Header.Set("User-Agent", "new-api-ark-face-detect")
	resp, err := faceDetectHTTPDo(req)
	if err != nil {
		return false, false, "", err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false, false, "", err
	}
	if resp.StatusCode != http.StatusOK {
		return false, false, string(respBody), fmt.Errorf("face detect upstream status %d", resp.StatusCode)
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := common.Unmarshal(respBody, &parsed); err != nil || len(parsed.Choices) == 0 {
		return false, false, string(respBody), fmt.Errorf("face detect response malformed")
	}
	content := parsed.Choices[0].Message.Content
	face, ok := parseFaceDetectOutput(content)
	if !ok {
		return false, false, content, fmt.Errorf("face detect output unparsable")
	}
	return face, true, content, nil
}

// ── 识别结果缓存（hybrid：Redis 开启时走 Redis，否则内存 LRU）──

type faceCacheAPI interface {
	Get(key string) (string, bool, error)
	SetWithTTL(key string, v string, ttl time.Duration) error
}

var (
	faceCacheOnce sync.Once
	faceCacheInst faceCacheAPI
	// faceCacheFactory 可替换打桩（测试断言 TTL）。
	faceCacheFactory = func() faceCacheAPI {
		return cachex.NewHybridCache[string](cachex.HybridCacheConfig[string]{
			Namespace:    cachex.Namespace("ark_face_detect"),
			Redis:        common.RDB,
			RedisEnabled: func() bool { return common.RedisEnabled && common.RDB != nil },
			RedisCodec:   cachex.StringCodec{},
			Memory: func() *hot.HotCache[string, string] {
				days := system_setting.GetArkAssetLibrarySettings().FaceDetectCacheDays
				if days <= 0 {
					days = 30
				}
				return hot.NewHotCache[string, string](hot.LRU, 50_000).
					WithTTL(time.Duration(days) * 24 * time.Hour).
					WithJanitor().
					Build()
			},
		})
	}
)

func faceCache() faceCacheAPI {
	faceCacheOnce.Do(func() {
		faceCacheInst = faceCacheFactory()
	})
	return faceCacheInst
}

// resetFaceCacheForTest 测试用：重置单例以便替换 factory。
func resetFaceCacheForTest() {
	faceCacheOnce = sync.Once{}
	faceCacheInst = nil
}

// FaceCacheAPI 识别缓存接口（导出供跨包测试替换）。
type FaceCacheAPI = faceCacheAPI

// SetFaceCacheFactoryForTest 替换识别缓存工厂，返回恢复函数（跨包测试用）。
func SetFaceCacheFactoryForTest(f func() FaceCacheAPI) func() {
	orig := faceCacheFactory
	faceCacheFactory = f
	resetFaceCacheForTest()
	return func() { faceCacheFactory = orig; resetFaceCacheForTest() }
}

// WriteFaceDetectCache 把内容摘要标记为「有人脸」（漏判兜底回写也用它）。
func WriteFaceDetectCache(contentHex, value string) {
	days := system_setting.GetArkAssetLibrarySettings().FaceDetectCacheDays
	if days <= 0 {
		days = 30
	}
	if err := faceCache().SetWithTTL(contentHex, value, time.Duration(days)*24*time.Hour); err != nil {
		common.SysLog("ark asset: face detect cache write failed: " + err.Error())
	}
}

// faceDetectMisconfigLog 未配置警告每 10 分钟最多一条。
var (
	misconfigMu  sync.Mutex
	misconfigLog time.Time
)

func logFaceDetectMisconfig() {
	misconfigMu.Lock()
	defer misconfigMu.Unlock()
	if time.Since(misconfigLog) < 10*time.Minute {
		return
	}
	misconfigLog = time.Now()
	common.SysLog("ark asset: 智能入库已开启但识别模型或平台内部令牌未配置，所有图片按现状全部入库")
}

type reuseLookupResult struct {
	assetID string
	ok      bool
}

// lookupReuseByURL / lookupReuseByContent 本地素材复用查询（任意 source、Active、未删除）。
func lookupReuseByURL(ownerId int, scopeHash, urlDigest string) (string, bool) {
	var asset model.ArkAsset
	err := model.DB.Where("user_id = ? AND scope_hash = ? AND url_digest = ? AND status = ?",
		ownerId, scopeHash, urlDigest, model.ArkAssetStatusActive).
		Order("id desc").First(&asset).Error
	if err != nil || asset.UpstreamAssetId == "" {
		return "", false
	}
	return asset.UpstreamAssetId, true
}

func lookupReuseByContent(ownerId int, scopeHash, contentHex string) (string, bool) {
	var asset model.ArkAsset
	err := model.DB.Where("user_id = ? AND scope_hash = ? AND content_digest = ? AND status = ?",
		ownerId, scopeHash, contentHex, model.ArkAssetStatusActive).
		Order("id desc").First(&asset).Error
	if err != nil || asset.UpstreamAssetId == "" {
		return "", false
	}
	return asset.UpstreamAssetId, true
}

func urlDigestOf(url string) string {
	sum := sha256.Sum256([]byte(url))
	return hex.EncodeToString(sum[:])
}

// PlanSmartIngest 对每张参考图决策：复用 / 无人脸直传 / 入库。开关关闭或未配置时
// 全部返回 Ingest（与现状逐字节一致的语义由调用方保证——Ingest 即交给现有 Uploader）。
func PlanSmartIngest(ctx context.Context, ownerId int, scopeHash string, images []PlanInput) []IngestDecision {
	decisions := make([]IngestDecision, len(images))
	for i, img := range images {
		decisions[i] = IngestDecision{URL: img.URL, Type: arkasset.AssetTypeImage, Action: IngestActionIngest, ContentHex: img.ContentHex, Reason: "default"}
	}
	settings := system_setting.GetArkAssetLibrarySettings()
	if !settings.SmartIngestEnabled || len(images) == 0 {
		return decisions
	}
	if !FaceDetectConfigured() {
		logFaceDetectMisconfig()
		return decisions
	}

	concurrency := settings.FaceDetectConcurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	timeout := settings.FaceDetectTimeoutSeconds
	if timeout <= 0 {
		timeout = 15
	}
	pctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()

	tokenKey := faceDetectTokenKey(settings.FaceDetectTokenId)
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, img := range images {
		wg.Add(1)
		go func(i int, img PlanInput) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			decisions[i] = planOneImage(pctx, ownerId, scopeHash, img, tokenKey, settings.FaceDetectModel)
		}(i, img)
	}
	wg.Wait()
	for i := range decisions {
		if decisions[i].Reason == "default" {
			decisions[i].Reason = "timeout"
		}
	}
	return decisions
}

// PlanSmartIngestVideo 视频参考的入库决策：复用 → 抽 3 帧判断写实人脸 → 入库/直传。
// 抽帧复用审核链路的 ExtractVideoFrames（HTTP 不落盘；data-url 临时文件 defer 删除）。
func PlanSmartIngestVideo(ctx context.Context, ownerId int, scopeHash, videoURL string) IngestDecision {
	ds := PlanSmartIngestVideos(ctx, ownerId, scopeHash, []string{videoURL})
	if len(ds) == 0 {
		return IngestDecision{URL: videoURL, Type: arkasset.AssetTypeVideo, Action: IngestActionIngest}
	}
	return ds[0]
}

// PlanSmartIngestVideos 多个参考视频并发判断，共用一个整体预算（与图片一致）。
func PlanSmartIngestVideos(ctx context.Context, ownerId int, scopeHash string, urls []string) []IngestDecision {
	decisions := make([]IngestDecision, len(urls))
	for i, u := range urls {
		decisions[i] = IngestDecision{URL: u, Type: arkasset.AssetTypeVideo, Action: IngestActionIngest, Reason: "default"}
	}
	settings := system_setting.GetArkAssetLibrarySettings()
	if !settings.SmartIngestEnabled || len(urls) == 0 {
		return decisions
	}
	if !FaceDetectConfigured() {
		logFaceDetectMisconfig()
		return decisions
	}
	concurrency := settings.FaceDetectConcurrency
	if concurrency <= 0 {
		concurrency = 4
	}
	timeout := settings.FaceDetectTimeoutSeconds
	if timeout <= 0 {
		timeout = 15
	}
	vctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	tokenKey := faceDetectTokenKey(settings.FaceDetectTokenId)
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Add(1)
		go func(i int, u string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			decisions[i] = planOneVideo(vctx, ownerId, scopeHash, u, tokenKey, settings)
		}(i, u)
	}
	wg.Wait()
	for i := range decisions {
		if decisions[i].Reason == "default" {
			decisions[i].Reason = "timeout"
		}
	}
	return decisions
}

func planOneVideo(ctx context.Context, ownerId int, scopeHash, videoURL, tokenKey string, settings *system_setting.ArkAssetLibrarySettings) IngestDecision {
	dec := IngestDecision{URL: videoURL, Type: arkasset.AssetTypeVideo, Action: IngestActionIngest, Reason: "default"}
	if id, ok := lookupReuseByURL(ownerId, scopeHash, urlDigestOf(videoURL)); ok {
		WriteAssetHit(id)
		dec.Action = IngestActionReuse
		dec.AssetID = id
		dec.Reason = "url-reuse"
		return dec
	}
	frames, err := moderation.ExtractVideoFrames(ctx, videoURL)
	if err != nil || len(frames) == 0 {
		if !settings.PrivacyRetryEnabled {
			dec.Action = IngestActionIngest
			dec.Reason = "frame-error-ingest"
			return dec
		}
		dec.Action = IngestActionPassthrough
		dec.Reason = "frame-error"
		return dec
	}
	definite, anyFace, anyError := false, false, false
	for _, frame := range frames {
		face, ok, _, derr := DetectRealFace(ctx, tokenKey, settings.FaceDetectModel, frame, nil, "")
		if derr != nil || !ok {
			anyError = true
			continue
		}
		definite = true
		if face {
			anyFace = true
			break
		}
	}
	if anyFace {
		dec.Reason = "detect-face"
		return dec
	}
	if definite {
		dec.Action = IngestActionPassthrough
		dec.Reason = "detect-noface"
		return dec
	}
	if !settings.PrivacyRetryEnabled {
		dec.Action = IngestActionIngest
		dec.Reason = "detect-error-ingest"
		if !anyError {
			dec.Reason = "frame-error-ingest"
		}
		return dec
	}
	dec.Action = IngestActionPassthrough
	dec.Reason = "detect-error"
	if !anyError {
		dec.Reason = "frame-error"
	}
	return dec
}

func planOneImage(ctx context.Context, ownerId int, scopeHash string, img PlanInput, tokenKey, modelName string) IngestDecision {
	dec := IngestDecision{URL: img.URL, Type: arkasset.AssetTypeImage, Action: IngestActionIngest, ContentHex: img.ContentHex}

	// 1. URL 复用
	if id, ok := lookupReuseByURL(ownerId, scopeHash, urlDigestOf(img.URL)); ok {
		WriteAssetHit(id)
		dec.Action = IngestActionReuse
		dec.AssetID = id
		dec.Reason = "url-reuse"
		return dec
	}

	// 2. 取字节算内容摘要；下载失败跳过内容复用与缓存，直接用 URL 识别。
	// 下载单独加子超时 min(5s, 剩余预算/2)：慢源站不能把整体预算耗光，得给识别留时间。
	var data []byte
	var mime string
	contentHex := img.ContentHex
	if contentHex == "" {
		dlCtx := ctx
		dlTimeout := 5 * time.Second
		if deadline, ok := ctx.Deadline(); ok {
			if half := time.Until(deadline) / 2; half < dlTimeout {
				dlTimeout = half
			}
		}
		if dlTimeout > 0 {
			var cancel context.CancelFunc
			dlCtx, cancel = context.WithTimeout(ctx, dlTimeout)
			defer cancel()
		}
		if d, m, err := smartDownload(dlCtx, img.URL); err == nil {
			data = d
			mime = m
			sum := sha256.Sum256(d)
			contentHex = hex.EncodeToString(sum[:])
			dec.ContentHex = contentHex
		}
	}

	// 3. 内容复用（含用户手动上传的素材）
	if contentHex != "" {
		if id, ok := lookupReuseByContent(ownerId, scopeHash, contentHex); ok {
			WriteAssetHit(id)
			dec.Action = IngestActionReuse
			dec.AssetID = id
			dec.Reason = "content-reuse"
			return dec
		}
	}

	// 4. 识别缓存
	if contentHex != "" {
		if v, ok, err := faceCache().Get(contentHex); err == nil && ok {
			if v == "1" {
				dec.Reason = "cache-face"
				return dec
			}
			if v == "0" {
				dec.Action = IngestActionPassthrough
				dec.Reason = "cache-noface"
				return dec
			}
		}
	}

	// 5. 识别调用：明确 false → 直传；识别失败也先直传（由上游拒绝后的
	// PrivacyInformation 兜底再补入库），避免一次模型抖动把 50 个额度塞满。
	face, definite, _, err := DetectRealFace(ctx, tokenKey, modelName, img.URL, data, mime)
	if err == nil && definite {
		if face {
			if contentHex != "" {
				WriteFaceDetectCache(contentHex, "1")
			}
			dec.Reason = "detect-face"
			return dec
		}
		if contentHex != "" {
			WriteFaceDetectCache(contentHex, "0")
		}
		dec.Action = IngestActionPassthrough
		dec.Reason = "detect-noface"
		return dec
	}
	// 识别失败：默认直传，等上游 PrivacyInformation 兜底补入库；若运营关闭了
	// 漏判重试，则回到“失败按入库”，避免带人脸请求直接失败。
	if !system_setting.GetArkAssetLibrarySettings().PrivacyRetryEnabled {
		dec.Action = IngestActionIngest
		dec.Reason = "detect-error-ingest"
		return dec
	}
	dec.Action = IngestActionPassthrough
	dec.Reason = "detect-error"
	return dec
}
