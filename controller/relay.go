package controller

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	perfmetrics "github.com/QuantumNous/new-api/pkg/perf_metrics"
	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/arkv3"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relay/minimaxv2"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/moderation"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/samber/lo"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func relayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	if gateErr := rejectArkWebSearchIfNeeded(c, info.Request); gateErr != nil {
		return gateErr
	}
	var err *types.NewAPIError
	switch info.RelayMode {
	case relayconstant.RelayModeImagesGenerations, relayconstant.RelayModeImagesEdits:
		err = relay.ImageHelper(c, info)
	case relayconstant.RelayModeAudioSpeech:
		fallthrough
	case relayconstant.RelayModeAudioTranslation:
		fallthrough
	case relayconstant.RelayModeAudioTranscription:
		err = relay.AudioHelper(c, info)
	case relayconstant.RelayModeRerank:
		err = relay.RerankHelper(c, info)
	case relayconstant.RelayModeEmbeddings:
		err = relay.EmbeddingHelper(c, info)
	case relayconstant.RelayModeResponses, relayconstant.RelayModeResponsesCompact:
		err = relay.ResponsesHelper(c, info)
	default:
		err = relay.TextHelper(c, info)
	}
	return err
}

func geminiRelayHandler(c *gin.Context, info *relaycommon.RelayInfo) *types.NewAPIError {
	var err *types.NewAPIError
	if strings.Contains(c.Request.URL.Path, "embed") {
		err = relay.GeminiEmbeddingHandler(c, info)
	} else {
		err = relay.GeminiHelper(c, info)
	}
	return err
}

func writeRelayError(c *gin.Context, relayFormat types.RelayFormat, ws *websocket.Conn, isStream bool, newAPIError *types.NewAPIError) {
	if relayFormat == types.RelayFormatOpenAIRealtime {
		helper.WssError(c, ws, newAPIError.ToOpenAIError())
		return
	}
	if helper.ResponseBodyStarted(c) {
		if !isStream {
			return
		}
		switch relayFormat {
		case types.RelayFormatClaude:
			helper.ClaudeData(c, dto.ClaudeResponse{Type: "error", Error: newAPIError.ToClaudeError()})
		case types.RelayFormatOpenAI:
			helper.ObjectData(c, gin.H{"error": newAPIError.ToOpenAIError()})
			helper.Done(c)
		default:
			helper.ObjectData(c, gin.H{"error": newAPIError.ToOpenAIError()})
		}
		return
	}
	switch relayFormat {
	case types.RelayFormatClaude:
		c.JSON(newAPIError.StatusCode, gin.H{
			"type":  "error",
			"error": newAPIError.ToClaudeError(),
		})
	default:
		c.JSON(newAPIError.StatusCode, gin.H{
			"error": newAPIError.ToOpenAIError(),
		})
	}
}

// moderationChannelIDForRequest 在 InitChannelMeta 之前安全地拿到首次选中的渠道。
// relayInfo.ChannelId 来自内嵌的 *ChannelMeta，此时可能为 nil；Distribute 已经把
// 当前渠道写进 gin context。审核在重试循环之前，所以这里冻结的就是首次渠道。
func moderationChannelIDForRequest(c *gin.Context, info *relaycommon.RelayInfo) int {
	if info != nil && info.ChannelMeta != nil && info.ChannelId != 0 {
		return info.ChannelId
	}
	if c == nil {
		return 0
	}
	return c.GetInt("channel_id")
}

func Relay(c *gin.Context, relayFormat types.RelayFormat) {

	requestId := c.GetString(common.RequestIdKey)
	//group := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
	//originalModel := common.GetContextKeyString(c, constant.ContextKeyOriginalModel)

	var (
		newAPIError *types.NewAPIError
		ws          *websocket.Conn
		relayInfo   *relaycommon.RelayInfo
	)

	if relayFormat == types.RelayFormatOpenAIRealtime {
		var err error
		ws, err = upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			helper.WssError(c, ws, types.NewError(err, types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry()).ToOpenAIError())
			return
		}
		// 登记到优雅退出的等待名单里：连接一旦被 hijack，http.Server.Shutdown 就不再管它，
		// 不记账的话滚动升级会把这些会话直接切断（见 relay/wsregistry.go）。
		// defer 是后进先出，所以这两行的书写顺序要**反着来**才是"先注销、再关闭"：
		// TrackWebSocket 在 defer 求值时立即执行并返回注销函数，因此注销函数在栈顶先跑，
		// ws.Close 后跑。这样连接真正关闭前就已在名单里消失，关闭流程不会多等一个
		// 正在关闭的连接。
		defer ws.Close()
		defer relay.TrackWebSocket(ws)()
	}

	defer func() {
		if newAPIError != nil {
			// 网关自造的用法指引不做路径改写:它里面的「/v1/...」是我们自己的公开端点,
			// 不是上游内部模型路径,替换只会把整段指引吃成模型名(见 IsSelfAuthoredGuidance)。
			if relayInfo != nil && relayInfo.OriginModelName != "" &&
				!newAPIError.IsSelfAuthoredGuidance() {
				// 上游的 400/404 往往直接把真实模型名写在 message 里（"The model `x`
				// does not exist"），而错误恰好是探测模型关系最省事的手段。先把它换回
				// 对外名，再做既有的路径改写 —— 两步都跑在同一个 message 上，
				// 响应体与错误日志（logging 下面那句）用的是同一份，所以只需改一次。
				message := relaycommon.RewriteUpstreamText(c, newAPIError.Error())
				newAPIError.RewriteMessage(service.ReplaceUpstreamModelPath(message, relayInfo.OriginModelName))
			}
			logger.LogError(c, fmt.Sprintf("relay error: %s", newAPIError.Error()))
			newAPIError.SetMessage(common.MessageWithRequestId(newAPIError.Error(), requestId))
			writeRelayError(c, relayFormat, ws, relayInfo != nil && relayInfo.IsStream, newAPIError)
		}
	}()

	request, err := helper.GetAndValidateRequest(c, relayFormat)
	if err != nil {
		// Map "request body too large" to 413 so clients can handle it correctly
		if common.IsRequestBodyTooLargeError(err) || errors.Is(err, common.ErrRequestBodyTooLarge) {
			newAPIError = types.NewErrorWithStatusCode(err, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
		} else {
			newAPIError = types.NewError(err, types.ErrorCodeInvalidRequest)
		}
		return
	}

	relayInfo, err = relaycommon.GenRelayInfo(c, relayFormat, request, ws)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeGenRelayInfoFailed)
		return
	}

	// 是否需要送审由 moderation 包自己回答，不能在这里拼条件。
	// 之前这里用的是 legacy 的 setting.ShouldCheckPromptSensitive()，结果运营把
	// 审核模式调成 blocking 之后，同步链路依然一条记录都不产生（legacy 开关关着），
	// 而任务链路照跑——两条路对同一份配置给出不同结果，且没有任何提示。
	// auto 令牌在选路时会把实际分组写进 ContextKeyAutoGroup；HandleGroupRatio 要到
	// 预扣费附近才回写 relayInfo.UsingGroup。审核发生在那之前，先取实际分组，
	// 否则所有 auto 令牌都会拿字面量 "auto" 去查分组策略。
	moderationGroup := relayInfo.UsingGroup
	if autoGroup := common.GetContextKeyString(c, constant.ContextKeyAutoGroup); autoGroup != "" {
		moderationGroup = autoGroup
	}
	moderationChannelID := moderationChannelIDForRequest(c, relayInfo)
	needModeration := moderation.Active(moderationGroup, relayInfo.OriginModelName, moderationChannelID)
	// 媒体审核单独问一次，不靠「文本要审所以顺带有 Files」这个推论。
	//
	// 那个推论目前成立（MediaActive 的条件是 Active 的子集），但它是隐式的：
	// fastTokenCountMetaForPricing 不填 Files，一旦哪天 Active 的定义变了，
	// 这里会静默退回快路径、meta.Files 恒为空、图片一张都不审——而且不会报任何错。
	needMediaModeration := moderation.MediaActive(moderationGroup, relayInfo.OriginModelName, moderationChannelID)
	needCountToken := constant.CountToken
	// Avoid building huge CombineText (strings.Join) when token counting and moderation are both disabled.
	var meta *types.TokenCountMeta
	if needModeration || needMediaModeration || needCountToken {
		meta = request.GetTokenCountMeta()
	} else {
		meta = fastTokenCountMetaForPricing(request)
	}

	// 内容审核。必须留在预扣费之前——这不是顺手，是「审核拒绝不扣款」的结构性保证（§9.1）。
	if needModeration && meta != nil {
		modResult := moderation.Moderate(c, &moderation.Request{
			Texts: []string{meta.CombineText},
			// 最新一轮用户输入单独给一份，供 L1 优先判定——长请求里违规内容几乎
			// 总在这一句，先判它能让绝大多数请求一段就出结论，不必扫完历史与工具返回。
			PriorityText: meta.LatestUserText,
			UserId:       relayInfo.UserId,
			TokenId:      relayInfo.TokenId,
			Username:     common.GetContextKeyString(c, constant.ContextKeyUserName),
			ChannelId:    moderationChannelID,
			Group:        moderationGroup,
			ModelName:    relayInfo.OriginModelName,
			RequestId:    relayInfo.RequestId,
			Stage:        moderation.StagePrompt,
		})
		if modResult.Blocked {
			logger.LogWarn(c, fmt.Sprintf("content moderation blocked: provider=%s categories=%s",
				modResult.Provider, strings.Join(modResult.Categories, ",")))
			// 审核没跑完导致的拒绝（fail-close）不能说成「你的内容违规」：
			// 那是我们的服务故障，用户既无从修改也无从申诉，而 503 才让客户端
			// 知道这是可重试的临时状态（§9.2.3 错误码分级）。
			if modResult.Action == moderation.ActionError {
				newAPIError = types.NewErrorWithStatusCode(
					errors.New(modResult.Reason),
					types.ErrorCodeModerationUnavailable,
					http.StatusServiceUnavailable,
					types.ErrOptionWithSkipRetry(),
				)
				return
			}
			if service.WriteSensitiveRefusal(c, relayFormat, relayInfo, request, modResult.Reason) {
				return
			}
			// fallback: unsupported format, return explicit 400 refusal
			newAPIError = types.NewErrorWithStatusCode(
				errors.New(service.SensitiveRefusalTextWithReason(modResult.Reason)),
				types.ErrorCodeSensitiveWordsDetected,
				http.StatusBadRequest,
				types.ErrOptionWithSkipRetry(),
			)
			return
		}
	}

	// 上传媒体审核（挂载点 C-3）。同样必须在预扣费之前。
	//
	// 排在文本审核之后：文本是进程内 L0 加一次文本模型调用，图片是逐张的视觉推理。
	// 一个 prompt 就违规的请求不该先花几百毫秒把图审完再拒。
	//
	// 直接吃 meta.Files——那份数据 dto 层在遍历 messages 时已经填好（OpenAI 与 Claude
	// 两条路都填），不必按格式各写一个提取器。
	if needMediaModeration {
		var files []*types.FileMeta
		if meta != nil {
			files = meta.Files
		}
		items := moderation.MediaItemsFromFiles(files)
		// /v1/images/edits 的上传原图不在 meta.Files 里（ImageRequest.GetTokenCountMeta
		// 只填 CombineText），单独提一次——那是最直接的高危面：拿违规图去 edit。
		items = append(items, imageEditMediaItems(c, request)...)
		if len(items) > 0 {
			mediaResult := moderation.ModerateMedia(c, &moderation.Request{
				UserId:    relayInfo.UserId,
				TokenId:   relayInfo.TokenId,
				Username:  common.GetContextKeyString(c, constant.ContextKeyUserName),
				ChannelId: moderationChannelID,
				Group:     moderationGroup,
				ModelName: relayInfo.OriginModelName,
				RequestId: relayInfo.RequestId,
				Stage:     moderation.StageInputMedia,
			}, items)
			if mediaResult.Blocked {
				logger.LogWarn(c, fmt.Sprintf("content moderation blocked media: provider=%s categories=%s item=%s",
					mediaResult.Provider, strings.Join(mediaResult.Categories, ","), mediaResult.BlockedItem))
				if mediaResult.Action == moderation.ActionError {
					newAPIError = types.NewErrorWithStatusCode(
						errors.New(mediaResult.Reason),
						types.ErrorCodeModerationUnavailable,
						http.StatusServiceUnavailable,
						types.ErrOptionWithSkipRetry(),
					)
					return
				}
				if service.WriteSensitiveRefusal(c, relayFormat, relayInfo, request, mediaResult.Reason) {
					return
				}
				newAPIError = types.NewErrorWithStatusCode(
					errors.New(service.SensitiveRefusalTextWithReason(mediaResult.Reason)),
					types.ErrorCodeSensitiveWordsDetected,
					http.StatusBadRequest,
					types.ErrOptionWithSkipRetry(),
				)
				return
			}
		}
	}

	tokens, err := service.EstimateRequestToken(c, meta, relayInfo)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeCountTokenFailed)
		return
	}

	relayInfo.SetEstimatePromptTokens(tokens)

	priceData, err := helper.ModelPriceHelper(c, relayInfo, tokens, meta)
	if err != nil {
		newAPIError = types.NewError(err, types.ErrorCodeModelPriceError, types.ErrOptionWithStatusCode(http.StatusBadRequest))
		return
	}

	// common.SetContextKey(c, constant.ContextKeyTokenCountMeta, meta)

	if relayFormat == types.RelayFormatOpenAIRealtime && relayInfo.TieredBillingSnapshot != nil {
		relayInfo.ForcePreConsume = true
	}

	if priceData.FreeModel {
		logger.LogInfo(c, fmt.Sprintf("模型 %s 免费，跳过预扣费", relayInfo.OriginModelName))
	} else {
		newAPIError = service.PreConsumeBilling(c, priceData.QuotaToPreConsume, relayInfo)
		if newAPIError != nil {
			return
		}
	}

	defer func() {
		// 上游判违规的唯一收口（§9.3）。
		//
		// 放这里而不是挂在 PostTextConsumeQuota 上：结算函数有 Text / Audio 多个变体，
		// handler 有十几个，而判违规后直接返回错误的路径（Gemini prompt blocked）
		// 一个结算函数都不经过。挂在其中任何一个上都等于漏掉其余全部。
		// 这个 defer 是所有 relay 路径成功与失败的共同必经点，函数内部幂等。
		service.RecordUpstreamRejection(c, relayInfo,
			common.GetContextKeyString(c, constant.ContextKeyAdminRejectReason))

		// Only return quota if downstream failed and quota was actually pre-consumed
		if newAPIError != nil {
			newAPIError = service.NormalizeViolationFeeError(newAPIError)
			if !service.ChargeViolationFeeIfNeeded(c, relayInfo, newAPIError) && relayInfo.Billing != nil {
				relayInfo.Billing.Refund(c)
			}
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:        c,
		TokenGroup: relayInfo.TokenGroup,
		ModelName:  relayInfo.OriginModelName,
		Retry:      common.GetPointer(0),
	}
	relayInfo.RetryIndex = 0
	relayInfo.LastError = nil

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		relayInfo.RetryIndex = retryParam.GetRetry()
		channel, channelErr := getChannel(c, relayInfo, retryParam)
		if channelErr != nil {
			logger.LogError(c, channelErr.Error())
			newAPIError = channelErr
			break
		}
		// 每次尝试都要调用：auto 分组跨组时 getChannel 可能把重试计数清零，
		// 不能据此判断是否重定资金；渠道积分资格未变时函数本身是空操作。
		if reconcileErr := service.ReconcileBillingForChannelRetry(c, relayInfo, channel.Id); reconcileErr != nil {
			logger.LogError(c, reconcileErr.Error())
			newAPIError = retryAPIErrorAfterReconcile(newAPIError, reconcileErr)
			break
		}

		addUsedChannel(c, channel.Id)
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			// Ensure consistent 413 for oversized bodies even when error occurs later (e.g., retry path)
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusRequestEntityTooLarge, types.ErrOptionWithSkipRetry())
			} else {
				newAPIError = types.NewErrorWithStatusCode(bodyErr, types.ErrorCodeReadRequestBodyFailed, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)

		switch relayFormat {
		case types.RelayFormatOpenAIRealtime:
			newAPIError = relay.WssHelper(c, relayInfo)
		case types.RelayFormatClaude:
			newAPIError = relay.ClaudeHelper(c, relayInfo)
		case types.RelayFormatGemini:
			newAPIError = geminiRelayHandler(c, relayInfo)
		default:
			newAPIError = relayHandler(c, relayInfo)
		}

		if newAPIError == nil {
			relayInfo.LastError = nil
			return
		}

		newAPIError = service.NormalizeViolationFeeError(newAPIError)
		relayInfo.LastError = newAPIError

		processChannelError(c, *types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey, common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()), newAPIError)

		if !shouldRetry(c, newAPIError, common.RetryTimes-retryParam.GetRetry()) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}
	if newAPIError != nil {
		gopool.Go(func() {
			perfmetrics.RecordRelaySample(relayInfo, false, 0)
		})
	}
}

var upgrader = websocket.Upgrader{
	Subprotocols: []string{"realtime"}, // WS 握手支持的协议，如果有使用 Sec-WebSocket-Protocol，则必须在此声明对应的 Protocol TODO add other protocol
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许跨域
	},
}

func addUsedChannel(c *gin.Context, channelId int) {
	useChannel := c.GetStringSlice("use_channel")
	useChannel = append(useChannel, fmt.Sprintf("%d", channelId))
	c.Set("use_channel", useChannel)
}

func fastTokenCountMetaForPricing(request dto.Request) *types.TokenCountMeta {
	if request == nil {
		return &types.TokenCountMeta{}
	}
	meta := &types.TokenCountMeta{
		TokenType: types.TokenTypeTokenizer,
	}
	switch r := request.(type) {
	case *dto.GeneralOpenAIRequest:
		maxCompletionTokens := lo.FromPtrOr(r.MaxCompletionTokens, uint(0))
		maxTokens := lo.FromPtrOr(r.MaxTokens, uint(0))
		if maxCompletionTokens > maxTokens {
			meta.MaxTokens = int(maxCompletionTokens)
		} else {
			meta.MaxTokens = int(maxTokens)
		}
	case *dto.OpenAIResponsesRequest:
		meta.MaxTokens = int(lo.FromPtrOr(r.MaxOutputTokens, uint(0)))
	case *dto.ClaudeRequest:
		meta.MaxTokens = int(lo.FromPtr(r.MaxTokens))
	case *dto.ImageRequest:
		// Pricing for image requests depends on ImagePriceRatio; safe to compute even when CountToken is disabled.
		return r.GetTokenCountMeta()
	default:
		// Best-effort: leave CombineText empty to avoid large allocations.
	}
	return meta
}

func getChannel(c *gin.Context, info *relaycommon.RelayInfo, retryParam *service.RetryParam) (*model.Channel, *types.NewAPIError) {
	if info.ChannelMeta == nil {
		autoBan := c.GetBool("auto_ban")
		autoBanInt := 1
		if !autoBan {
			autoBanInt = 0
		}
		return &model.Channel{
			Id:      c.GetInt("channel_id"),
			Type:    c.GetInt("channel_type"),
			Name:    c.GetString("channel_name"),
			AutoBan: &autoBanInt,
		}, nil
	}
	channel, selectGroup, err := service.CacheGetRandomSatisfiedChannel(retryParam)

	info.PriceData.GroupRatioInfo = helper.HandleGroupRatio(c, info)

	if err != nil {
		return nil, types.NewError(fmt.Errorf("获取分组 %s 下模型 %s 的可用渠道失败（retry）: %s", selectGroup, info.OriginModelName, err.Error()), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	if channel == nil {
		return nil, types.NewError(fmt.Errorf("分组 %s 下模型 %s 的可用渠道不存在（retry）", selectGroup, info.OriginModelName), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}

	newAPIError := middleware.SetupContextForSelectedChannel(c, channel, info.OriginModelName)
	if newAPIError != nil {
		return nil, newAPIError
	}
	return channel, nil
}

func shouldRetry(c *gin.Context, openaiErr *types.NewAPIError, retryTimes int) bool {
	if openaiErr == nil {
		return false
	}
	if helper.ResponseBodyStarted(c) {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if types.IsChannelError(openaiErr) {
		return true
	}
	if types.IsSkipRetryError(openaiErr) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	code := openaiErr.StatusCode
	if code >= 200 && code < 300 {
		return false
	}
	if code < 100 || code > 599 {
		return true
	}
	if operation_setting.IsAlwaysSkipRetryCode(openaiErr.GetErrorCode()) {
		return false
	}
	return operation_setting.ShouldRetryByStatusCode(code)
}

func processChannelError(c *gin.Context, channelError types.ChannelError, err *types.NewAPIError) {
	logger.LogError(c, fmt.Sprintf("channel error (channel #%d, status code: %d): %s", channelError.ChannelId, err.StatusCode, err.Error()))
	// 不要使用context获取渠道信息，异步处理时可能会出现渠道信息不一致的情况
	// do not use context to get channel info, there may be inconsistent channel info when processing asynchronously
	if service.ShouldDisableChannel(err) && channelError.AutoBan {
		gopool.Go(func() {
			service.DisableChannel(channelError, err.ErrorWithStatusCode())
		})
	}

	if constant.ErrorLogEnabled && types.IsRecordErrorLog(err) {
		// 保存错误日志到mysql中
		userId := c.GetInt("id")
		tokenName := c.GetString("token_name")
		modelName := c.GetString("original_model")
		tokenId := c.GetInt("token_id")
		userGroup := c.GetString("group")
		channelId := c.GetInt("channel_id")
		other := make(map[string]interface{})
		if c.Request != nil && c.Request.URL != nil {
			other["request_path"] = c.Request.URL.Path
		}
		other["error_type"] = err.GetErrorType()
		other["error_code"] = err.GetErrorCode()
		other["status_code"] = err.StatusCode
		other["channel_id"] = channelId
		other["channel_name"] = c.GetString("channel_name")
		other["channel_type"] = c.GetInt("channel_type")
		adminInfo := make(map[string]interface{})
		adminInfo["use_channel"] = c.GetStringSlice("use_channel")
		isMultiKey := common.GetContextKeyBool(c, constant.ContextKeyChannelIsMultiKey)
		if isMultiKey {
			adminInfo["is_multi_key"] = true
			adminInfo["multi_key_index"] = common.GetContextKeyInt(c, constant.ContextKeyChannelMultiKeyIndex)
		}
		service.AppendChannelAffinityAdminInfo(c, adminInfo)
		other["admin_info"] = adminInfo
		startTime := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
		if startTime.IsZero() {
			startTime = time.Now()
		}
		useTimeSeconds := int(time.Since(startTime).Seconds())
		// 错误日志的 content 会原样展示给用户（用户能在自己的日志里看到），而上游的
		// 报错文本经常直接写着真实模型名。这里的 err 是**本次尝试**的错误，不一定等于
		// 最终那个（见 Relay 里 defer 的改写），所以必须在这里单独改写一次。
		errorContent := relaycommon.RewriteUpstreamText(c, err.MaskSensitiveErrorWithStatusCode())
		model.RecordErrorLog(c, userId, channelId, modelName, tokenName, errorContent, tokenId, useTimeSeconds, common.GetContextKeyBool(c, constant.ContextKeyIsStream), userGroup, other)
	}

}

func RelayMidjourney(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatMjProxy, nil, nil)

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"description": fmt.Sprintf("failed to generate relay info: %s", err.Error()),
			"type":        "upstream_error",
			"code":        4,
		})
		return
	}

	var mjErr *dto.MidjourneyResponse
	switch relayInfo.RelayMode {
	case relayconstant.RelayModeMidjourneyNotify:
		mjErr = relay.RelayMidjourneyNotify(c)
	case relayconstant.RelayModeMidjourneyTaskFetch, relayconstant.RelayModeMidjourneyTaskFetchByCondition:
		mjErr = relay.RelayMidjourneyTask(c, relayInfo.RelayMode)
	case relayconstant.RelayModeMidjourneyTaskImageSeed:
		mjErr = relay.RelayMidjourneyTaskImageSeed(c)
	case relayconstant.RelayModeSwapFace:
		mjErr = relay.RelaySwapFace(c, relayInfo)
	default:
		mjErr = relay.RelayMidjourneySubmit(c, relayInfo)
	}
	//err = relayMidjourneySubmit(c, relayMode)
	log.Println(mjErr)
	if mjErr != nil {
		statusCode := http.StatusBadRequest
		if mjErr.Code == 30 {
			mjErr.Result = "当前分组负载已饱和，请稍后再试，或升级账户以提升服务质量。"
			statusCode = http.StatusTooManyRequests
		}
		c.JSON(statusCode, gin.H{
			"description": fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result),
			"type":        "upstream_error",
			"code":        mjErr.Code,
		})
		channelId := c.GetInt("channel_id")
		logger.LogError(c, fmt.Sprintf("relay error (channel #%d, status code %d): %s", channelId, statusCode, fmt.Sprintf("%s %s", mjErr.Description, mjErr.Result)))
	}
}

func RelayNotImplemented(c *gin.Context) {
	err := types.OpenAIError{
		Message: "API not implemented",
		Type:    "new_api_error",
		Param:   "",
		Code:    "api_not_implemented",
	}
	c.JSON(http.StatusNotImplemented, gin.H{
		"error": err,
	})
}

func RelayNotFound(c *gin.Context) {
	err := types.OpenAIError{
		Message: fmt.Sprintf("Invalid URL (%s %s)", c.Request.Method, c.Request.URL.Path),
		Type:    "invalid_request_error",
		Param:   "",
		Code:    "",
	}
	c.JSON(http.StatusNotFound, gin.H{
		"error": err,
	})
}

func RelayTaskFetch(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &dto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}
	if taskErr := relay.RelayTaskFetch(c, relayInfo.RelayMode); taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

func RelayTask(c *gin.Context) {
	relayInfo, err := relaycommon.GenRelayInfo(c, types.RelayFormatTask, nil, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, &dto.TaskError{
			Code:       "gen_relay_info_failed",
			Message:    err.Error(),
			StatusCode: http.StatusInternalServerError,
		})
		return
	}

	if taskErr := relay.ResolveOriginTask(c, relayInfo); taskErr != nil {
		respondTaskError(c, taskErr)
		return
	}

	var result *relay.TaskSubmitResult
	var taskErr *dto.TaskError
	defer func() {
		if taskErr != nil && relayInfo.Billing != nil {
			relayInfo.Billing.Refund(c)
		}
	}()

	retryParam := &service.RetryParam{
		Ctx:        c,
		TokenGroup: relayInfo.TokenGroup,
		ModelName:  relayInfo.OriginModelName,
		Retry:      common.GetPointer(0),
	}

	for ; retryParam.GetRetry() <= common.RetryTimes; retryParam.IncreaseRetry() {
		var channel *model.Channel

		if lockedCh, ok := relayInfo.LockedChannel.(*model.Channel); ok && lockedCh != nil {
			channel = lockedCh
			if retryParam.GetRetry() > 0 {
				if setupErr := middleware.SetupContextForSelectedChannel(c, channel, relayInfo.OriginModelName); setupErr != nil {
					taskErr = service.TaskErrorWrapperLocal(setupErr.Err, "setup_locked_channel_failed", http.StatusInternalServerError)
					break
				}
			}
		} else {
			var channelErr *types.NewAPIError
			channel, channelErr = getChannel(c, relayInfo, retryParam)
			if channelErr != nil {
				logger.LogError(c, channelErr.Error())
				taskErr = service.TaskErrorWrapperLocal(channelErr.Err, "get_channel_failed", http.StatusInternalServerError)
				break
			}
		}
		// 同上：auto 分组可能已把 retry 清零，这里必须无条件重定一次。
		if reconcileErr := service.ReconcileBillingForChannelRetry(c, relayInfo, channel.Id); reconcileErr != nil {
			logger.LogError(c, reconcileErr.Error())
			taskErr = retryTaskErrorAfterReconcile(taskErr, reconcileErr)
			break
		}

		addUsedChannel(c, channel.Id)
		bodyStorage, bodyErr := common.GetBodyStorage(c)
		if bodyErr != nil {
			if common.IsRequestBodyTooLargeError(bodyErr) || errors.Is(bodyErr, common.ErrRequestBodyTooLarge) {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusRequestEntityTooLarge)
			} else {
				taskErr = service.TaskErrorWrapperLocal(bodyErr, "read_request_body_failed", http.StatusBadRequest)
			}
			break
		}
		c.Request.Body = io.NopCloser(bodyStorage)
		var taskBody struct {
			Metadata map[string]any   `json:"metadata"`
			Tools    []map[string]any `json:"tools"`
		}
		if bodyBytes, readErr := bodyStorage.Bytes(); readErr == nil {
			_ = common.Unmarshal(bodyBytes, &taskBody)
		}
		_, _ = bodyStorage.Seek(0, io.SeekStart)
		c.Request.Body = io.NopCloser(bodyStorage)
		if len(taskBody.Tools) > 0 {
			if taskBody.Metadata == nil {
				taskBody.Metadata = map[string]any{}
			}
			if taskBody.Metadata["tools"] == nil {
				taskBody.Metadata["tools"] = taskBody.Tools
			}
		}
		if gateErr := rejectTaskArkWebSearchIfNeeded(channel.Type, channel.GetOtherSettings(), taskBody.Metadata); gateErr != nil {
			taskErr = &dto.TaskError{Code: string(types.ErrorCodeInvalidRequest), Message: gateErr.Error(), StatusCode: gateErr.StatusCode, LocalError: true, Error: gateErr.Err}
			break
		}

		result, taskErr = relay.RelayTaskSubmit(c, relayInfo)
		if taskErr == nil {
			break
		}

		if !taskErr.LocalError {
			processChannelError(c,
				*types.NewChannelError(channel.Id, channel.Type, channel.Name, channel.ChannelInfo.IsMultiKey,
					common.GetContextKeyString(c, constant.ContextKeyChannelKey), channel.GetAutoBan()),
				types.NewOpenAIError(taskErr.Error, types.ErrorCodeBadResponseStatusCode, taskErr.StatusCode))
		}

		if !shouldRetryTaskRelay(c, channel.Id, taskErr, common.RetryTimes-retryParam.GetRetry()) {
			break
		}
	}

	useChannel := c.GetStringSlice("use_channel")
	if len(useChannel) > 1 {
		retryLogStr := fmt.Sprintf("重试：%s", strings.Trim(strings.Join(strings.Fields(fmt.Sprint(useChannel)), "->"), "[]"))
		logger.LogInfo(c, retryLogStr)
	}

	// ── 成功：结算 + 日志 + 插入任务 ──
	if taskErr == nil {
		if settleErr := service.SettleBilling(c, relayInfo, result.Quota); settleErr != nil {
			common.SysError("settle task billing error: " + settleErr.Error())
		}
		// 「上游返回用量计费」的任务在提交时不记账，等完成拿到真实用量再记一条终值，
		// 避免使用日志出现「大额预扣 + 大额退款」这种要做减法才看得懂的组合。
		// 预扣本身照常发生（余额闸门），改的只是记账时机。见 service.IsDeferredUsageBilling。
		if !service.IsDeferredUsageBilling(relayInfo) {
			service.LogTaskConsumption(c, relayInfo)
		}

		task := model.InitTask(result.Platform, relayInfo)
		// 任务日志详情要能回查生成提示词。聚合模型在这一步之前已经把请求体里的 prompt
		// 改写成增强后的版本，所以这里拿到的是实际下发给生成段的那份（用户原文仍在
		// PrivateData.Aggregate.OriginalPrompt 里）。
		task.Properties.Prompt = relaycommon.TaskPromptFromContext(c)
		// H3 时长快照:请求秒数 → 交付秒数(17n+5 帧栅格)。响应回显与对账都靠它,
		// 只在 H3 引擎族上写,非 H3 是 no-op。
		relay.ApplyH3DurationSnapshot(c, relayInfo, task)
		// 续写快照：源片时长 / 生成段秒数 / 客户要的总时长。轮询期没有请求体，
		// 回显与对账只能靠这份冻结值。非续写请求是 nil。
		if snap := middleware.GetContinuationSnapshot(c); snap != nil {
			task.Properties.Continuation = snap
		}
		// MiniMax v2 兼容层的回显 / 用量快照。这些值只存在于提交请求里，而查询发生在
		// 几百秒后的轮询之后，那时请求体早已不在。非 v2 端点提交的任务是 no-op。
		minimaxv2.ApplyTaskSnapshot(c, task)
		// 火山方舟 v3 兼容层同理：resolution / ratio / duration 等回显字段只存在于提交
		// 请求里，而调用方提交完立刻查询是常规用法，那时任务还没被轮询过。
		arkv3.ApplyTaskSnapshot(c, task)
		// 异步图片：图片与视频共用同一个 platform（渠道类型数字），任务列表要区分
		// 二者只能靠这个带索引的真列。见 docs/image-async-task-design.md §7。
		if relay.IsAsyncImageSubmit(relayInfo) {
			task.APIProtocol = model.TaskAPIProtocolImage
		}
		// 延迟记账的任务（异步图片 / token 模式的视频矩阵）提交时不写消费日志，
		// 结算发生在轮询期、没有 gin context，请求路径只能在这里冻结。
		task.Properties.RequestPath = c.Request.URL.Path
		task.PrivateData.UpstreamTaskID = result.UpstreamTaskID
		task.PrivateData.BillingSource = relayInfo.BillingSource
		task.PrivateData.SubscriptionId = relayInfo.SubscriptionId
		// 混扣任务持久化积分拆分（SettleBilling 已完成，syncPointsConsumed 已写入）；
		// 轮询期失败退款/重算凭此按原路调整，否则积分实付会被退进钱包（套利通道）
		task.PrivateData.PointsConsumed = relayInfo.PointsConsumed
		// 授信拆分同理持久化。不记的话任务失败退款会把走信用的那部分退进钱包，
		// 而 credit_used 里的欠款纹丝不动——0 余额的授信客户凭空多出一笔真钱、
		// 欠款照欠，与上面积分那条是完全同构的套利通道。
		task.PrivateData.CreditConsumed = relayInfo.CreditConsumed
		// 权益任务的拆分同理持久化。不记的话轮询期退款会落到钱包分支，
		// 退还一笔从未从钱包扣过的钱，而消耗掉的算力点批次纹丝不动。
		if bs, ok := relayInfo.Billing.(*service.BillingSession); ok {
			counterId, discount, spent := bs.EntitlementSpend()
			task.PrivateData.EntitlementCounterId = counterId
			task.PrivateData.EntitlementDiscount = discount
			task.PrivateData.EntitlementSpent = spent
		}
		task.PrivateData.TokenId = relayInfo.TokenId
		task.PrivateData.TokenName = c.GetString("token_name")
		// 轮询阶段没有请求上下文，结算/退款日志的 IP 只能靠这里冻结。
		task.PrivateData.ClientIp = c.ClientIP()
		task.PrivateData.ClientUserAgent = model.ClientUserAgent(c)
		// 管理员日志的请求参数同样只在提交时存在；延迟记账的终值日志在轮询期生成。
		if requestParams := service.TaskAdminRequestParams(c); len(requestParams) > 0 {
			task.PrivateData.RequestParams = requestParams
		}
		task.PrivateData.BillingContext = &model.TaskBillingContext{
			PricingCurrency: relayInfo.PriceData.PricingCurrency,
			ModelSourceRate: relayInfo.PriceData.ModelSourceRate,
			ModelPrice:      relayInfo.PriceData.ModelPrice,
			GroupRatio:      relayInfo.PriceData.GroupRatioInfo.GroupRatio,
			ModelRatio:      relayInfo.PriceData.ModelRatio,
			// 分量倍率要冻结：按量计费的异步图片任务结算时按输入/输出/图片分量折价，
			// 结算发生在几分钟后，重查会拿到**结算时刻**的价。与 count_billing 同源。
			CompletionRatio: relayInfo.PriceData.CompletionRatio,
			ImageRatio:      relayInfo.PriceData.ImageRatio,
			OtherRatios:     relayInfo.PriceData.OtherRatios,
			OriginModelName: relayInfo.OriginModelName,
			// 与消费日志的 count_billing 同源，见 service.IsTaskPerCallBilling
			PriceUnit:              common.PriceUnitCNY,
			PerCallBilling:         service.IsTaskPerCallBilling(relayInfo),
			DeferredUsage:          service.IsDeferredUsageBilling(relayInfo),
			VideoBilling:           freezeVideoBilling(relayInfo),
			ArkVideoWebSearchPrice: freezeArkVideoWebSearchPrice(relayInfo),
			TimeRule:               relayInfo.PriceData.GroupRatioInfo.TimeRuleLog(),
		}
		// 聚合模型:把流水线状态与增强记录随任务持久化。任务本身记的是展开后的生成段
		// 模型(计费/日志按它走),对外那个聚合模型名只存在这里 —— 响应回显与排障都靠它。
		if exp := middleware.GetAggregateExpansion(c); exp != nil {
			task.PrivateData.Aggregate = buildTaskAggregateInfo(c, exp)
			// 「少跑一段」是个会被客户追问的决定(「我买的是 2K 流水线,怎么只出 768P」),
			// 而它在任务记录里没有任何痕迹 —— 记一行,带上任务 id。
			if exp.UpscaleSkipped {
				common.SysLog(fmt.Sprintf("聚合流水线 %s:任务 %s %s",
					exp.PublicName, task.TaskID, exp.UpscaleSkipReason))
			}
		}
		// 体验区的声明式后置段：把"这段跑完还要做什么"随任务落库。
		//
		// 这一行是整套改动的支点：声明一落库，推进权就从浏览器转到巡检
		// （service.TryAdvanceAggregatePipeline），用户关掉页面也能跑完。
		// 与聚合那条互斥（聚合声明的是 Upscale*，体验区声明的是 PostStages），
		// 走不到同一条任务上。
		if stages := middleware.PostStagesFromContext(c); len(stages) > 0 {
			task.PrivateData.Aggregate = &model.TaskAggregateInfo{
				Source:     model.TaskPipelineSourcePlayground,
				Stage:      1,
				PostStages: stages,
			}
		}
		// 使用日志的段标签:结算与退款日志在任务落库之后才写,标签要存进私有数据随任务走。
		// 与提交日志取的是同一个函数、同一份输入,两边不会分叉。
		if relayInfo.TaskRelayInfo != nil {
			if labels := service.PipelineLogLabels(c, relayInfo.TaskRelayInfo.PublicTaskID); labels != nil {
				task.PrivateData.PipelineLabels = labels
			}
		}
		task.Quota = result.Quota
		task.Data = result.TaskData
		task.Action = relayInfo.Action
		if insertErr := task.Insert(); insertErr != nil {
			common.SysError("insert task error: " + insertErr.Error())
		}
	}

	if taskErr != nil {
		respondTaskError(c, taskErr)
	}
}

// freezeArkVideoWebSearchPrice 在 Seedance 任务提交时冻结联网搜索单价（¥/千次）。
// 任务可能几分钟后才结算，期间运营改价不能让在途订单换价；找不到配置时保持 nil，
// 结算侧按 0 收费并 SysError，而不是临时重读一个可能已经变过的价格。
func freezeArkVideoWebSearchPrice(relayInfo *relaycommon.RelayInfo) *float64 {
	if relayInfo == nil || relayInfo.TaskRelayInfo == nil || relayInfo.ChannelMeta == nil {
		return nil
	}
	if relayInfo.ChannelType != constant.ChannelTypeVolcEngine && relayInfo.ChannelType != constant.ChannelTypeDoubaoVideo {
		return nil
	}
	rate, hasRate := billing_setting.GetModelSourceRate()
	price, _, found, err := operation_setting.ResolveToolPriceCNYLookup("ark_video_web_search", relayInfo.OriginModelName, rate, hasRate)
	if err != nil {
		common.SysError("freeze ark_video_web_search price failed: " + err.Error())
		return nil
	}
	if !found {
		return nil
	}
	v := price
	return &v
}

// freezeVideoBilling 把提交时算出的视频计费维度与单价落进任务记录，
// 供几百秒后的异步轮询结算使用（那时请求体已不在，无从重新解析）。
// 未命中矩阵时返回 nil，轮询阶段照旧走 ModelRatio × OtherRatios。
func freezeVideoBilling(relayInfo *relaycommon.RelayInfo) *model.TaskVideoBilling {
	if relayInfo.TaskRelayInfo == nil || relayInfo.VideoBilling == nil {
		return nil
	}
	v := relayInfo.VideoBilling
	return &model.TaskVideoBilling{
		TokenPrices:         v.TokenPrices,
		Mode:                v.Mode,
		UnitPrice:           v.UnitPrice,
		Resolution:          v.Resolution,
		Seconds:             v.Seconds,
		HasVideoInput:       v.HasVideoInput,
		DeliveredSeconds:    v.DeliveredSeconds,
		PreconsumeTokensEst: v.PreconsumeTokensEst,
	}
}

// respondTaskError 统一输出 Task 错误响应（含 429 限流提示改写）
func respondTaskError(c *gin.Context, taskErr *dto.TaskError) {
	if taskErr.StatusCode == http.StatusTooManyRequests {
		taskErr.Message = "当前分组上游负载已饱和，请稍后再试"
	}
	c.JSON(taskErr.StatusCode, taskErr)
}

func shouldRetryTaskRelay(c *gin.Context, channelId int, taskErr *dto.TaskError, retryTimes int) bool {
	if taskErr == nil {
		return false
	}
	if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
		return false
	}
	if retryTimes <= 0 {
		return false
	}
	if _, ok := c.Get("specific_channel_id"); ok {
		return false
	}
	// LocalError 语义是"就地失败,别跨渠道重试"——必须先于状态码分支判断,否则
	// 一个被显式标为 Local 的 429(如 GPUStackPlus 门面反压)会被下面的 429→retry
	// 分支重试,放大反压。
	if taskErr.LocalError {
		return false
	}
	if taskErr.StatusCode == http.StatusTooManyRequests {
		return true
	}
	if taskErr.StatusCode == 307 {
		return true
	}
	if taskErr.StatusCode/100 == 5 {
		// 超时不重试
		if operation_setting.IsAlwaysSkipRetryStatusCode(taskErr.StatusCode) {
			return false
		}
		return true
	}
	if taskErr.StatusCode == http.StatusBadRequest {
		return false
	}
	if taskErr.StatusCode == 408 {
		// azure处理超时不重试
		return false
	}
	if taskErr.StatusCode/100 == 2 {
		return false
	}
	return true
}

// buildTaskAggregateInfo 把一次聚合展开的结果转成随任务持久化的形态。
//
// 只在这里做一次转换,不让 model 包认识 middleware 的类型(那会造成包依赖倒置)。
//
// **超分段不是配了就一定跑**:客户要的最终档不高于生成段的起步档时跳过
// (判据与理由见 middleware 的 upscaleSkipReason)。跳过的表达方式是**不填**
// UpscaleModel —— `TaskAggregateInfo.HasUpscale()` 就是它的判据,轮询侧
// `TryAdvanceAggregatePipeline` 据此根本不会提交第二段,不需要再加一个开关。
func buildTaskAggregateInfo(c *gin.Context, exp *middleware.AggregateExpansion) *model.TaskAggregateInfo {
	// **唯一实现放在 middleware**(AggregateExpansion.ToTaskAggregateInfo)。
	//
	// 这里曾经是第二份手抄的转换代码:2026-11-21 加 enhance_fell_back 时只改了
	// middleware 那份、忘了这份 —— 而异步任务(视频/音乐)走的恰恰是这份,于是
	// 出现"回落了、fallback_reason 有值、fell_back 却是 false"。两份实现只要还在,
	// 这种漏改就一定会再发生,所以留这一个入口,只做委托。
	return exp.ToTaskAggregateInfo(c)
}
