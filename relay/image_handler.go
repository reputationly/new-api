package relay

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/pkg/imagebilling"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

// applyImageNRatio 把 n（生成张数）作为价格倍率登记进 PriceData，返回 n。
//
// n is handled via OtherRatio so it is applied exactly once in quota
// calculation (both price-based and ratio-based paths).
// Adaptors may have already set a more accurate count from the
// upstream response; only set the default when they haven't.
//
// 抽出来是因为**成功与产物拦截两条路都要算这一乘数**，而它们在函数里隔着
// 一个 return。漏在拦截那条上的后果是：同一个请求，审核触发了就按 1 张收费、
// 没触发就按 n 张收费——钱随审核是否触发而变，正是「照常计费」要否定的。
func applyImageNRatio(info *relaycommon.RelayInfo, request *dto.ImageRequest) uint {
	imageN := uint(1)
	if request.N != nil {
		imageN = *request.N
	}
	if info.PriceData.UsePrice { // only price model use N ratio
		if _, hasN := info.PriceData.OtherRatios["n"]; !hasN {
			info.PriceData.AddOtherRatio("n", float64(imageN))
		}
	}
	return imageN
}

func perImageConfig(info *relaycommon.RelayInfo) (*ratio_setting.PerImagePricing, bool) {
	if info == nil {
		return nil, false
	}
	entry, ok := ratio_setting.GetVideoPricing(info.OriginModelName)
	if !ok || entry.Mode != ratio_setting.VideoPriceModePerImage || entry.PerImage == nil {
		return nil, false
	}
	effective := entry.ScalePrices(info.PriceData.ModelPriceFactor())
	return effective.PerImage, true
}

func applyPerImagePricing(c *gin.Context, info *relaycommon.RelayInfo, request *dto.ImageRequest) bool {
	cfg, ok := perImageConfig(info)
	if !ok || request == nil {
		return false
	}

	inputCount := imagebilling.ReferenceCount(request.Image)
	if info.ImageResponseInputImagesSet {
		inputCount = info.ImageResponseInputImages
	}
	fallbackPixels := imagebilling.Pixels(request.Size)
	topTier := cfg.Tiers[len(cfg.Tiers)-1]
	tierCounts := map[int]int{}
	outputTotal := 0.0
	successCount := 0
	determined := false

	if info.ImageResponseDataCaptured {
		determined = true
		for _, item := range info.ImageResponseData {
			if len(item.Error) > 0 || (item.Url == "" && item.B64Json == "") {
				continue
			}
			pixels := fallbackPixels
			if item.Size != "" {
				pixels = imagebilling.Pixels(item.Size)
			}
			tier, hit := cfg.PriceForPixels(pixels)
			if !hit {
				continue
			}
			if pixels > topTier.MaxPixels {
				logger.LogWarn(c, fmt.Sprintf("per_image 图片像素 %d 超过最高档 %d，按最高档计费", pixels, topTier.MaxPixels))
			}
			tierCounts[tier.MaxPixels]++
			outputTotal += tier.Price
			successCount++
		}
	} else if info.ImageResponseGeneratedImagesSet {
		determined = true
		successCount = info.ImageResponseGeneratedImages
		if info.ImageResponseGeneratedImages > 0 {
			if tier, hit := cfg.PriceForPixels(fallbackPixels); hit {
				tierCounts[tier.MaxPixels] = info.ImageResponseGeneratedImages
				outputTotal = float64(info.ImageResponseGeneratedImages) * tier.Price
			}
		}
	}

	if !determined {
		// 响应既没留下 data[]，usage.generated_images 也不可用。此时不能把订单静默结算成 0：
		// 保留预扣金额，并把反算失败显式打进系统日志。
		common.SysError("per_image settlement could not capture image data or generated_images; keeping pre-consumed quota, model=" + info.OriginModelName)
		keepQuota := info.FinalPreConsumedQuota
		if keepQuota == 0 {
			keepQuota = info.PriceData.QuotaToPreConsume
		}
		denominator := common.QuotaPerYuan * info.PriceData.GroupRatioInfo.GroupRatio *
			types.ScaleComponent("per_call", info.PriceData.GroupRatioInfo.TimeFactors)
		if denominator > 0 {
			info.PriceData.ModelPrice = float64(keepQuota) / denominator
		} else {
			info.PriceData.ModelPrice = imagebilling.EstimatePerImage(cfg, request).Total
		}
	} else {
		inputTotal := float64(inputCount) * cfg.InputImage
		if successCount == 0 {
			// 一张成功产物都没有时整单为 0：方舟官方口径是因审核等原因未成功输出的
			// 图片不计费。这里不同于我们自己的输出审核分支——那种情况下上游已经成功
			// 生成并计过费，不能因为本地拦截而把上游成本抹掉。参考图费用在零成功产物时
			// 是否仍被方舟收取尚未对账确认（待对账），当前按不单独保留处理。
			inputTotal = 0
		}
		info.PriceData.ModelPrice = outputTotal + inputTotal
	}

	counts := make([]relaycommon.ImagePerImageTierCount, 0, len(tierCounts))
	for _, tier := range cfg.Tiers {
		if count := tierCounts[tier.MaxPixels]; count > 0 {
			counts = append(counts, relaycommon.ImagePerImageTierCount{MaxPixels: tier.MaxPixels, Price: tier.Price, Count: count})
		}
	}
	info.ImagePerImageBilling = &relaycommon.ImagePerImageBilling{
		TierCounts: counts,
		InputCount: inputCount,
		InputPrice: cfg.InputImage,
	}
	info.PriceData.UsePrice = true
	delete(info.PriceData.OtherRatios, "n")
	return true
}

func perImageWanPixelsLabel(maxPixels int) string {
	return common.FormatCNYForLog(float64(maxPixels) / 10000)
}

func perImageLogPixelRangeLabel(info *relaycommon.RelayInfo, counts []relaycommon.ImagePerImageTierCount, index int) string {
	tier := counts[index]
	previousMax := 0
	isFirst := index == 0
	if cfg, ok := perImageConfig(info); ok {
		for i, configured := range cfg.Tiers {
			if configured.MaxPixels == tier.MaxPixels {
				isFirst = i == 0
				if i > 0 {
					previousMax = cfg.Tiers[i-1].MaxPixels
				}
				break
			}
		}
	} else if index > 0 {
		previousMax = counts[index-1].MaxPixels
	}
	upper := perImageWanPixelsLabel(tier.MaxPixels)
	if isFirst {
		return "≤" + upper + "万像素"
	}
	return ">" + perImageWanPixelsLabel(previousMax) + "万 ~ ≤" + upper + "万像素"
}

func appendPerImageLogContent(logContent []string, info *relaycommon.RelayInfo) []string {
	if info == nil || info.ImagePerImageBilling == nil {
		return logContent
	}
	counts := info.ImagePerImageBilling.TierCounts
	parts := make([]string, 0, len(counts))
	for i, tier := range counts {
		parts = append(parts, fmt.Sprintf("%s %d 张 × ¥%s", perImageLogPixelRangeLabel(info, counts, i), tier.Count, common.FormatCNYForLog(tier.Price)))
	}
	line := "按张计费"
	if len(parts) > 0 {
		line += "：" + strings.Join(parts, "，")
	}
	if info.ImagePerImageBilling.InputCount > 0 {
		line += fmt.Sprintf("，参考图 %d 张 × ¥%s", info.ImagePerImageBilling.InputCount, common.FormatCNYForLog(info.ImagePerImageBilling.InputPrice))
	}
	return append(logContent, line)
}

func ImageHelper(c *gin.Context, info *relaycommon.RelayInfo) (newAPIError *types.NewAPIError) {
	info.InitChannelMeta(c)
	// 本函数每次 relay 尝试被调用一次，这里即「尝试开始」。清掉上一次尝试落盘留下的
	// OBS key，否则同步任务记录会指向上一次尝试（可能是另一个渠道）的图。
	relaycommon.ResetSyncImageOBSKeys(c)

	imageReq, ok := info.Request.(*dto.ImageRequest)
	if !ok {
		return types.NewErrorWithStatusCode(fmt.Errorf("invalid request type, expected dto.ImageRequest, got %T", info.Request), types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}

	request, err := common.DeepCopy(imageReq)
	if err != nil {
		return types.NewError(fmt.Errorf("failed to copy request to ImageRequest: %w", err), types.ErrorCodeInvalidRequest, types.ErrOptionWithSkipRetry())
	}

	err = helper.ModelMappedHelper(c, info, request)
	if err != nil {
		return types.NewError(err, types.ErrorCodeChannelModelMappedError, types.ErrOptionWithSkipRetry())
	}

	// Admission: models that bill by token only accept the engine's billed size tiers.
	// Rejecting here (before the request reaches a GPU replica) keeps a client mistake a
	// clean 400 with the allowed size list instead of a downstream engine error.
	policyModel := info.UpstreamModelName
	if strings.TrimSpace(policyModel) == "" {
		policyModel = info.OriginModelName
	}
	if isSizePolicyModel(policyModel) {
		normalizedSize, sizeErr := normalizeBilledImageSize(request.Size)
		if sizeErr != nil {
			return types.NewErrorWithStatusCode(sizeErr, types.ErrorCodeInvalidRequest,
				http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		request.Size = normalizedSize
	}

	adaptor := GetAdaptor(info.ApiType)
	if adaptor == nil {
		return types.NewError(fmt.Errorf("invalid api type: %d", info.ApiType), types.ErrorCodeInvalidApiType, types.ErrOptionWithSkipRetry())
	}
	adaptor.Init(info)

	var requestBody io.Reader

	if model_setting.GetGlobalSettings().PassThroughRequestEnabled || info.ChannelSetting.PassThroughBodyEnabled {
		storage, err := common.GetBodyStorage(c)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		requestBody = common.ReaderOnly(storage)
	} else {
		// 同步生图的 data-url 卸载（仅 VolcEngine 生图、开关开、OBS 可用）：把 Base64
		// 落 OBS 换签名链接，绕开兼容网关的请求体上限。透传模式不做——原样透传 body
		// 的语义优先，转换本身也不会发生。
		offloadImageDataURLs(c, info, request)
		convertedRequest, err := adaptor.ConvertImageRequest(c, info, *request)
		if err != nil {
			return types.NewError(err, types.ErrorCodeConvertRequestFailed)
		}
		relaycommon.AppendRequestConversionFromRequest(info, convertedRequest)

		switch convertedRequest.(type) {
		case *bytes.Buffer:
			requestBody = convertedRequest.(io.Reader)
		default:
			jsonData, err := common.Marshal(convertedRequest)
			if err != nil {
				return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
			}

			// apply param override
			if len(info.ParamOverride) > 0 {
				jsonData, err = relaycommon.ApplyParamOverrideWithRelayInfo(jsonData, info)
				if err != nil {
					return newAPIErrorFromParamOverride(err)
				}
			}

			if common.DebugEnabled {
				logger.LogDebug(c, fmt.Sprintf("image request body: %s", string(jsonData)))
			}
			requestBody = bytes.NewBuffer(jsonData)
		}
	}

	statusCodeMappingStr := c.GetString("status_code_mapping")

	resp, err := adaptor.DoRequest(c, info, requestBody)
	if err != nil {
		return types.NewOpenAIError(err, types.ErrorCodeDoRequestFailed, http.StatusInternalServerError)
	}
	var httpResp *http.Response
	if resp != nil {
		httpResp = resp.(*http.Response)
		info.IsStream = info.IsStream || strings.HasPrefix(httpResp.Header.Get("Content-Type"), "text/event-stream")
		if httpResp.StatusCode != http.StatusOK {
			if httpResp.StatusCode == http.StatusCreated && info.ApiType == constant.APITypeReplicate {
				// replicate channel returns 201 Created when using Prefer: wait, treat it as success.
				httpResp.StatusCode = http.StatusOK
			} else {
				newAPIError = service.RelayErrorHandler(c.Request.Context(), httpResp, false)
				// reset status code 重置状态码
				service.ResetStatusCode(newAPIError, statusCodeMappingStr)
				return newAPIError
			}
		}
	}

	usage, newAPIError := adaptor.DoResponse(c, httpResp, info)
	if newAPIError != nil {
		// 产物审核拦截(挂载点 D-2):**照常计费,不退款**,与异步任务同口径——
		// 图已经生成、算力已经花掉,拦的是交付不是生产(§12.4.5)。
		//
		// 必须在这里显式结算:适配器只能返回错误,而标准错误路径会把预扣费退还,
		// 于是「不退款」这个决定会被框架默认行为悄悄推翻。
		if relaycommon.IsOutputModerationBlocked(c) {
			if u, ok := usage.(*dto.Usage); ok && u != nil {
				blockedN := applyImageNRatio(info, request)
				extra := []string{"产物未通过内容安全检查", fmt.Sprintf("生成数量 %d", blockedN)}
				if applyPerImagePricing(c, info, request) {
					extra = appendPerImageLogContent(extra, info)
				}
				service.PostTextConsumeQuota(c, info, u, extra)
			}
		}
		// reset status code 重置状态码
		service.ResetStatusCode(newAPIError, statusCodeMappingStr)
		return newAPIError
	}

	imageN := applyImageNRatio(info, request)

	// Engines that report measured usage (usage_source=engine) must not be padded: a
	// zero prompt side is legitimate (image-only request) and the old 0->1 fallback
	// would silently change a measured bill by one token per request.
	if measured := usage.(*dto.Usage); measured.UsageSource != "engine" {
		if measured.TotalTokens == 0 {
			measured.TotalTokens = 1
		}
		if measured.PromptTokens == 0 {
			measured.PromptTokens = 1
		}
	}

	quality := request.Quality
	if quality == "" {
		quality = "standard"
	}

	var logContent []string

	if len(request.Size) > 0 {
		logContent = append(logContent, fmt.Sprintf("大小 %s", request.Size))
	}
	if len(quality) > 0 {
		logContent = append(logContent, fmt.Sprintf("品质 %s", quality))
	}
	if imageN > 0 {
		logContent = append(logContent, fmt.Sprintf("生成数量 %d", imageN))
	}

	if applyPerImagePricing(c, info, request) {
		logContent = appendPerImageLogContent(logContent, info)
	}
	service.PostTextConsumeQuota(c, info, usage.(*dto.Usage), logContent)
	// 同步生图也进任务日志（见 image_sync_task.go）。必须在结算之后：任务记录的 quota
	// 由 PostTextConsumeQuota 算出并留在 context 里。
	recordSyncImageTask(c, info)
	return nil
}
