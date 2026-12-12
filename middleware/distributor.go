package middleware

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"
)

type ModelRequest struct {
	Model string `json:"model"`
	Group string `json:"group,omitempty"`
}

func Distribute() func(c *gin.Context) {
	return func(c *gin.Context) {
		var channel *model.Channel
		channelId, ok := common.GetContextKey(c, constant.ContextKeyTokenSpecificChannelId)
		modelRequest, shouldSelectChannel, err := getModelRequest(c)
		if err != nil {
			abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorInvalidRequest, map[string]any{"Error": err.Error()}))
			return
		}
		// 素材库 asset:// 引用校验（规格：在选渠道之前）。只在 POST 的生成类路径、
		// 且原始请求体里确实出现 asset:// 时执行；白名单引用不加约束，本人引用把
		// 渠道过滤到同一素材库账号（scope）。
		if shouldSelectChannel {
			if storage, serr := common.GetBodyStorage(c); serr == nil {
				body, berr := storage.Bytes()
				if berr != nil {
					// 取 body 失败必须 fail-closed：静默跳过等于把 asset:// 校验整个关掉。
					abortWithOpenAiMessage(c, http.StatusBadRequest, "请求体读取失败", types.ErrorCodeInvalidRequest)
					return
				}
				if arkassetlib.ShouldValidateAssetRefs(c, body) {
					if vErr := arkassetlib.ValidateAssetRefs(c, c.GetInt("id"), body); vErr != nil {
						abortWithOpenAiMessage(c, vErr.Status, vErr.Message, types.ErrorCodeInvalidRequest)
						return
					}
				}
			}
		}
		// 模型别名的入口归一：客户端如果用的是**内部名**（别名的右侧），且该内部名
		// 所属渠道显式打开了"内部名仍可调用"，就在这里改写成对外名。
		//
		// 位置必须在令牌白名单与选渠道**之前**：改写之后 OriginModelName、计费、日志、
		// 权益匹配、响应体全部自动落在对外名上，不需要任何一条计费链路开分支。
		//
		// 没有打开该开关的内部名不在这里处理 —— 它不在任何渠道的「模型」列表里，
		// 自然也查不到 ability，最终与"模型不存在"完全同一条失败路径，不额外暴露
		// "这个名字存在但被隐藏了"。
		if modelRequest.Model != "" {
			if publicName, resolved := model.ResolveHiddenModelName(modelRequest.Model); resolved {
				common.SetContextKey(c, constant.ContextKeyAliasSourceModel, modelRequest.Model)
				modelRequest.Model = publicName
			}
		}

		if ok {
			id, err := strconv.Atoi(channelId.(string))
			if err != nil {
				abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorInvalidChannelId))
				return
			}
			channel, err = model.GetChannelById(id, true)
			if err != nil {
				abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorInvalidChannelId))
				return
			}
			if channel.Status != common.ChannelStatusEnabled {
				abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorChannelDisabled))
				return
			}
		} else {
			// Select a channel for the user
			// check token model mapping
			modelLimitEnable := common.GetContextKeyBool(c, constant.ContextKeyTokenModelLimitEnabled)
			if modelLimitEnable {
				s, ok := common.GetContextKey(c, constant.ContextKeyTokenModelLimit)
				if !ok {
					// token model limit is empty, all models are not allowed
					abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorTokenNoModelAccess))
					return
				}
				var tokenModelLimit map[string]bool
				tokenModelLimit, ok = s.(map[string]bool)
				if !ok {
					tokenModelLimit = map[string]bool{}
				}
				matchName := ratio_setting.FormatMatchingModelName(modelRequest.Model) // match gpts & thinking-*
				_, allowed := tokenModelLimit[matchName]
				if !allowed {
					// 白名单是保存时的快照。用内部名调用的请求在上一步刚被改写成对外名，
					// 而白名单里存的可能是客户端一直在用的内部名 —— 只比对对外名会把
					// 本来有权限的令牌判成无权访问。
					aliasSource := common.GetContextKeyString(c, constant.ContextKeyAliasSourceModel)
					if aliasSource != "" {
						_, allowed = tokenModelLimit[ratio_setting.FormatMatchingModelName(aliasSource)]
					}
				}
				if !allowed {
					abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorTokenModelForbidden, map[string]any{"Model": modelRequest.Model}))
					return
				}
			}

			// 聚合(编排)模型展开。位置是刻意的:必须在上面的令牌白名单校验**之后**
			// (白名单里存的是聚合模型名,展开早了会拿生成段模型去比对,配对的令牌反被拒),
			// 又必须在下面选渠道**之前**(选渠道要用真实模型名,聚合模型没有 ability)。
			// 详见 middleware/aggregate_expand.go。
			// 判据用 **UsingGroup**(令牌指向的路由分组),不是 UserGroup:
			// 令牌保存侧的校验(controller/token.go 的 groupAllowedForAggregateToken)
			// 比对的就是令牌的目标分组。两边取不同的值时,一个绑了 vip 分组的令牌、
			// 持有者却在 default 档,会出现"名字存得进白名单、调用却 404"—— 正是这两处
			// 注释都反复强调不能出现的那种分裂。
			//
			// 与紧邻的可见性拦截刻意不同:那条判的是**用户身份**能不能看见一个模型,
			// 而聚合模型的 groups 是**能力/路由**约束(哪个分组可以用这条流水线),
			// 与令牌指向哪儿走同一套。
			// 传两个分组:UsingGroup 是判据(与令牌保存侧同口径),UserGroup 只在
			// UsingGroup 为 "auto" 时用来展开出真实分组集合 —— 与保存侧
			// validateTokenModelLimits 对 auto 的处理保持一致。
			if realModel, aggCfg, aggErr := expandAggregateModel(modelRequest.Model,
				common.GetContextKeyString(c, constant.ContextKeyUsingGroup),
				common.GetContextKeyString(c, constant.ContextKeyUserGroup)); aggErr != nil {
				// 分组不允许时与可见性拦截同口径:报"模型不存在",不泄露隐藏能力的存在。
				abortWithOpenAiMessage(c, http.StatusNotFound,
					i18n.T(c, i18n.MsgDistributorNoAvailableChannel, map[string]any{
						"Group": common.GetContextKeyString(c, constant.ContextKeyUsingGroup),
						"Model": modelRequest.Model,
					}), types.ErrorCodeModelNotFound)
				return
			} else if realModel != "" {
				// 用上面已经解析好的那份配置,不再查第二次 —— 两次查找之间配置若被
				// 重新保存,第二次可能返回 nil,下游解引用即 panic。
				//
				// **必须用返回值,不是 realModel。** 聚合可以按玩法分派到不同的生成段
				// （`generate.task_models`：H3 的帧族与参考族是两个 checkpoint），而
				// 返回值才是这次请求真正要发的那个。早先这里用的是展开前的
				// `generate.model`：body 里写的是分派后的名字，选渠道、预扣、日志却
				// 按默认段来 —— 请求打到 A 部署，却按 B 的价目和渠道记录，且不报错。
				selected, aggExpandErr := applyAggregateExpansion(c, modelRequest.Model, realModel, aggCfg)
				if aggExpandErr != nil {
					abortWithOpenAiMessage(c, http.StatusBadRequest, aggExpandErr.Error())
					return
				}
				modelRequest.Model = selected
			}

			if shouldSelectChannel {
				if modelRequest.Model == "" {
					abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorModelNameRequired))
					return
				}

				// 模型可见性拦截（设计 §6bis.3）。
				//
				// 这里是唯一的安全边界：模型广场、令牌页、操练场的过滤都只是展示层，
				// 用户知道模型名就能直接调。只改展示不改这里，等于没做。
				//
				// 判据用 UserGroup 而非 UsingGroup：可见性绑的是**用户身份**，
				// 与令牌指向哪个路由分组无关；企业子账号用主账号令牌，
				// ContextKeyUserGroup 里已经是主账号的档（middleware/auth.go）。
				//
				// 返回「模型不存在」而非「无权访问」：对这个用户它确实不存在，
				// 且不泄露隐藏模型的存在。
				if !model.IsModelVisibleForGroup(modelRequest.Model, common.GetContextKeyString(c, constant.ContextKeyUserGroup)) {
					abortWithOpenAiMessage(c, http.StatusNotFound,
						i18n.T(c, i18n.MsgDistributorNoAvailableChannel, map[string]any{
							"Group": common.GetContextKeyString(c, constant.ContextKeyUsingGroup),
							"Model": modelRequest.Model,
						}), types.ErrorCodeModelNotFound)
					return
				}

				var selectGroup string
				usingGroup := common.GetContextKeyString(c, constant.ContextKeyUsingGroup)
				// playground 代理路由（/pg/chat/completions、/pg/images/generations 等）：
				// 统一让请求体里的 group 生效，否则图片生成会忽略用户选择的分组。
				if strings.HasPrefix(c.Request.URL.Path, "/pg/") {
					playgroundRequest := &dto.PlayGroundRequest{}
					err = common.UnmarshalBodyReusable(c, playgroundRequest)
					if err != nil {
						abortWithOpenAiMessage(c, http.StatusBadRequest, i18n.T(c, i18n.MsgDistributorInvalidPlayground, map[string]any{"Error": err.Error()}))
						return
					}
					if playgroundRequest.Group != "" {
						if !service.GroupInUserUsableGroups(usingGroup, playgroundRequest.Group) && playgroundRequest.Group != usingGroup {
							abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorGroupAccessDenied))
							return
						}
						usingGroup = playgroundRequest.Group
						common.SetContextKey(c, constant.ContextKeyUsingGroup, usingGroup)
					}
				}

				if preferredChannelID, found := service.GetPreferredChannelByAffinity(c, modelRequest.Model, usingGroup); found {
					preferred, err := model.CacheGetChannel(preferredChannelID)
					// 素材库过滤器存在时，亲和偏好渠道不在素材 scope 内就必须忽略——
					// 偏好是性能优化，不能因此把 asset:// 发到解析不了它的账号上。
					if filterVal, ok := common.GetContextKey(c, constant.ContextKeyArkAssetChannelFilter); ok && preferred != nil {
						if fn, ok := filterVal.(func(*model.Channel) bool); ok && !fn(preferred) {
							preferred = nil
						}
					}
					if err == nil && preferred != nil {
						if preferred.Status != common.ChannelStatusEnabled {
							if service.ShouldSkipRetryAfterChannelAffinityFailure(c) {
								abortWithOpenAiMessage(c, http.StatusForbidden, i18n.T(c, i18n.MsgDistributorAffinityChannelDisabled))
								return
							}
						} else if usingGroup == "auto" {
							userGroup := common.GetContextKeyString(c, constant.ContextKeyUserGroup)
							autoGroups := service.GetUserAutoGroup(userGroup)
							for _, g := range autoGroups {
								if model.IsChannelEnabledForGroupModel(g, modelRequest.Model, preferred.Id) {
									selectGroup = g
									common.SetContextKey(c, constant.ContextKeyAutoGroup, g)
									channel = preferred
									service.MarkChannelAffinityUsed(c, g, preferred.Id)
									break
								}
							}
						} else if model.IsChannelEnabledForGroupModel(usingGroup, modelRequest.Model, preferred.Id) {
							channel = preferred
							selectGroup = usingGroup
							service.MarkChannelAffinityUsed(c, usingGroup, preferred.Id)
						}
					}
				}

				if channel == nil {
					channel, selectGroup, err = service.CacheGetRandomSatisfiedChannel(&service.RetryParam{
						Ctx:        c,
						ModelName:  modelRequest.Model,
						TokenGroup: usingGroup,
						Retry:      common.GetPointer(0),
					})
					if err != nil {
						showGroup := usingGroup
						if usingGroup == "auto" {
							showGroup = fmt.Sprintf("auto(%s)", selectGroup)
						}
						params := map[string]any{"Group": showGroup, "Model": modelRequest.Model, "Error": err.Error()}
						msgKey := i18n.MsgDistributorGetChannelFailed
						if hint := availableGroupsHint(modelRequest.Model, usingGroup); hint != "" {
							params["AvailableGroups"] = hint
							msgKey = i18n.MsgDistributorGetChannelFailedWithHint
						}
						abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, msgKey, params), types.ErrorCodeModelNotFound)
						return
					}
					if channel == nil {
						if _, filtered := common.GetContextKey(c, constant.ContextKeyArkAssetChannelFilter); filtered {
							abortWithOpenAiMessage(c, http.StatusServiceUnavailable,
								fmt.Sprintf("素材所在账号暂无可用的 %s 渠道", modelRequest.Model), types.ErrorCodeModelNotFound)
							return
						}
						params := map[string]any{"Group": usingGroup, "Model": modelRequest.Model}
						msgKey := i18n.MsgDistributorNoAvailableChannel
						if hint := availableGroupsHint(modelRequest.Model, usingGroup); hint != "" {
							params["AvailableGroups"] = hint
							msgKey = i18n.MsgDistributorNoAvailableChannelHint
						}
						abortWithOpenAiMessage(c, http.StatusServiceUnavailable, i18n.T(c, msgKey, params), types.ErrorCodeModelNotFound)
						return
					}
				}
			}
		}
		common.SetContextKey(c, constant.ContextKeyRequestStartTime, time.Now())
		SetupContextForSelectedChannel(c, channel, modelRequest.Model)
		c.Next()
		if channel != nil && c.Writer != nil && c.Writer.Status() < http.StatusBadRequest {
			service.RecordChannelAffinity(c, channel.Id)
		}
	}
}

// getModelFromRequest 从请求中读取模型信息
// 根据 Content-Type 自动处理：
// - application/json
// - application/x-www-form-urlencoded
// - multipart/form-data
func getModelFromRequest(c *gin.Context) (*ModelRequest, error) {
	var modelRequest ModelRequest
	err := common.UnmarshalBodyReusable(c, &modelRequest)
	if err != nil {
		return nil, errors.New(i18n.T(c, i18n.MsgDistributorInvalidRequest, map[string]any{"Error": err.Error()}))
	}
	return &modelRequest, nil
}

func getModelRequest(c *gin.Context) (*ModelRequest, bool, error) {
	var modelRequest ModelRequest
	shouldSelectChannel := true
	var err error
	// 异步图片的查询 / 取消：只读本地任务表，没有模型可分发，也不该占渠道。
	// 必须先于下面所有分支判断，且用带尾斜杠的前缀 —— 提交端点是
	// /v1/images/generations（无尾斜杠），漏掉尾斜杠会把提交也误判成查询。
	// 见 docs/image-async-task-design.md §5.2。
	if strings.Contains(c.Request.URL.Path, "/v1/images/generations/") ||
		strings.Contains(c.Request.URL.Path, "/pg/images/generations/") {
		c.Set("relay_mode", relayconstant.RelayModeImageFetchByID)
		return &modelRequest, false, nil
	}
	if strings.Contains(c.Request.URL.Path, "/mj/") {
		relayMode := relayconstant.Path2RelayModeMidjourney(c.Request.URL.Path)
		if relayMode == relayconstant.RelayModeMidjourneyTaskFetch ||
			relayMode == relayconstant.RelayModeMidjourneyTaskFetchByCondition ||
			relayMode == relayconstant.RelayModeMidjourneyNotify ||
			relayMode == relayconstant.RelayModeMidjourneyTaskImageSeed {
			shouldSelectChannel = false
		} else {
			midjourneyRequest := dto.MidjourneyRequest{}
			err = common.UnmarshalBodyReusable(c, &midjourneyRequest)
			if err != nil {
				return nil, false, errors.New(i18n.T(c, i18n.MsgDistributorInvalidMidjourney, map[string]any{"Error": err.Error()}))
			}
			midjourneyModel, mjErr, success := service.GetMjRequestModel(relayMode, &midjourneyRequest)
			if mjErr != nil {
				return nil, false, fmt.Errorf("%s", mjErr.Description)
			}
			if midjourneyModel == "" {
				if !success {
					return nil, false, fmt.Errorf("%s", i18n.T(c, i18n.MsgDistributorInvalidParseModel))
				} else {
					// task fetch, task fetch by condition, notify
					shouldSelectChannel = false
				}
			}
			modelRequest.Model = midjourneyModel
		}
		c.Set("relay_mode", relayMode)
	} else if strings.Contains(c.Request.URL.Path, "/suno/") {
		relayMode := relayconstant.Path2RelaySuno(c.Request.Method, c.Request.URL.Path)
		if relayMode == relayconstant.RelayModeSunoFetch ||
			relayMode == relayconstant.RelayModeSunoFetchByID {
			shouldSelectChannel = false
		} else {
			modelName := service.CoverTaskActionToModelName(constant.TaskPlatformSuno, c.Param("action"))
			modelRequest.Model = modelName
		}
		c.Set("platform", string(constant.TaskPlatformSuno))
		c.Set("relay_mode", relayMode)
	} else if strings.Contains(c.Request.URL.Path, "/v1/videos/") && strings.HasSuffix(c.Request.URL.Path, "/remix") {
		relayMode := relayconstant.RelayModeVideoSubmit
		c.Set("relay_mode", relayMode)
		shouldSelectChannel = false
	} else if strings.Contains(c.Request.URL.Path, "/v1/videos") || strings.Contains(c.Request.URL.Path, "/pg/videos") {
		//curl https://api.openai.com/v1/videos \
		//  -H "Authorization: Bearer $OPENAI_API_KEY" \
		//  -F "model=sora-2" \
		//  -F "prompt=A calico cat playing a piano on stage"
		//	-F input_reference="@image.jpg"
		relayMode := relayconstant.RelayModeUnknown
		if c.Request.Method == http.MethodPost {
			relayMode = relayconstant.RelayModeVideoSubmit
			req, err := getModelFromRequest(c)
			if err != nil {
				return nil, false, err
			}
			if req != nil {
				modelRequest.Model = req.Model
			}
		} else if c.Request.Method == http.MethodGet {
			relayMode = relayconstant.RelayModeVideoFetchByID
			shouldSelectChannel = false
		} else if c.Request.Method == http.MethodDelete {
			// 取消（DELETE /v1/videos/{task_id}）只操作本地任务表：没有模型可分发，
			// 也不该占渠道。漏掉这一支的话 shouldSelectChannel 保持 true，而 DELETE
			// 根本没有请求体、解析不出 model —— 请求会停在「模型名不能为空」的 400 上，
			// 永远到不了 handler。
			shouldSelectChannel = false
		}
		c.Set("relay_mode", relayMode)
	} else if strings.Contains(c.Request.URL.Path, "/v1/video/generations") {
		relayMode := relayconstant.RelayModeUnknown
		if c.Request.Method == http.MethodPost {
			req, err := getModelFromRequest(c)
			if err != nil {
				return nil, false, err
			}
			modelRequest.Model = req.Model
			relayMode = relayconstant.RelayModeVideoSubmit
		} else if c.Request.Method == http.MethodGet {
			relayMode = relayconstant.RelayModeVideoFetchByID
			shouldSelectChannel = false
		}
		if _, ok := c.Get("relay_mode"); !ok {
			c.Set("relay_mode", relayMode)
		}
	} else if strings.HasPrefix(c.Request.URL.Path, "/v1beta/models/") || strings.HasPrefix(c.Request.URL.Path, "/v1/models/") {
		// Gemini API 路径处理: /v1beta/models/gemini-2.0-flash:generateContent
		relayMode := relayconstant.RelayModeGemini
		modelName := extractModelNameFromGeminiPath(c.Request.URL.Path)
		if modelName != "" {
			modelRequest.Model = modelName
		}
		c.Set("relay_mode", relayMode)
	} else if !strings.HasPrefix(c.Request.URL.Path, "/v1/audio/transcriptions") && !strings.Contains(c.Request.Header.Get("Content-Type"), "multipart/form-data") {
		req, err := getModelFromRequest(c)
		if err != nil {
			return nil, false, err
		}
		modelRequest.Model = req.Model
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/realtime") {
		//wss://api.openai.com/v1/realtime?model=gpt-4o-realtime-preview-2024-10-01
		modelRequest.Model = c.Query("model")
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/moderations") {
		if modelRequest.Model == "" {
			modelRequest.Model = "text-moderation-stable"
		}
	}
	if strings.HasSuffix(c.Request.URL.Path, "embeddings") {
		if modelRequest.Model == "" {
			modelRequest.Model = c.Param("model")
		}
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/images/generations") {
		modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "dall-e")
	} else if strings.HasPrefix(c.Request.URL.Path, "/v1/images/edits") || strings.HasPrefix(c.Request.URL.Path, "/pg/images/edits") {
		//modelRequest.Model = common.GetStringIfEmpty(c.PostForm("model"), "gpt-image-1")
		contentType := c.ContentType()
		if slices.Contains([]string{gin.MIMEPOSTForm, gin.MIMEMultipartPOSTForm}, contentType) {
			req, err := getModelFromRequest(c)
			if err == nil && req.Model != "" {
				modelRequest.Model = req.Model
			}
		}
	}
	if strings.HasPrefix(c.Request.URL.Path, "/v1/audio") || strings.HasPrefix(c.Request.URL.Path, "/pg/audio") {
		relayMode := relayconstant.RelayModeAudioSpeech
		if strings.HasPrefix(c.Request.URL.Path, "/v1/audio/speech") || strings.HasPrefix(c.Request.URL.Path, "/pg/audio/speech") {

			modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "tts-1")
		} else if strings.HasPrefix(c.Request.URL.Path, "/v1/audio/translations") {
			// 先尝试从请求读取
			if req, err := getModelFromRequest(c); err == nil && req.Model != "" {
				modelRequest.Model = req.Model
			}
			modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "whisper-1")
			relayMode = relayconstant.RelayModeAudioTranslation
		} else if strings.HasPrefix(c.Request.URL.Path, "/v1/audio/transcriptions") {
			// 先尝试从请求读取
			if req, err := getModelFromRequest(c); err == nil && req.Model != "" {
				modelRequest.Model = req.Model
			}
			modelRequest.Model = common.GetStringIfEmpty(modelRequest.Model, "whisper-1")
			relayMode = relayconstant.RelayModeAudioTranscription
		}
		c.Set("relay_mode", relayMode)
	}
	if strings.HasPrefix(c.Request.URL.Path, "/pg/chat/completions") {
		// playground chat completions
		req, err := getModelFromRequest(c)
		if err != nil {
			return nil, false, err
		}
		modelRequest.Model = req.Model
		modelRequest.Group = req.Group
		common.SetContextKey(c, constant.ContextKeyTokenGroup, modelRequest.Group)
	}

	if strings.HasPrefix(c.Request.URL.Path, "/v1/responses/compact") && modelRequest.Model != "" {
		modelRequest.Model = ratio_setting.WithCompactModelSuffix(modelRequest.Model)
	}
	return &modelRequest, shouldSelectChannel, nil
}

func SetupContextForSelectedChannel(c *gin.Context, channel *model.Channel, modelName string) *types.NewAPIError {
	c.Set("original_model", modelName) // for retry
	if channel == nil {
		return types.NewError(errors.New("channel is nil"), types.ErrorCodeGetChannelFailed, types.ErrOptionWithSkipRetry())
	}
	common.SetContextKey(c, constant.ContextKeyChannelId, channel.Id)
	common.SetContextKey(c, constant.ContextKeyChannelName, channel.Name)
	common.SetContextKey(c, constant.ContextKeyChannelType, channel.Type)
	common.SetContextKey(c, constant.ContextKeyChannelCreateTime, channel.CreatedTime)
	common.SetContextKey(c, constant.ContextKeyChannelSetting, channel.GetSetting())
	common.SetContextKey(c, constant.ContextKeyChannelOtherSetting, channel.GetOtherSettings())
	paramOverride := channel.GetParamOverride()
	headerOverride := channel.GetHeaderOverride()
	if mergedParam, applied := service.ApplyChannelAffinityOverrideTemplate(c, paramOverride); applied {
		paramOverride = mergedParam
	}
	common.SetContextKey(c, constant.ContextKeyChannelParamOverride, paramOverride)
	common.SetContextKey(c, constant.ContextKeyChannelHeaderOverride, headerOverride)
	if nil != channel.OpenAIOrganization && *channel.OpenAIOrganization != "" {
		common.SetContextKey(c, constant.ContextKeyChannelOrganization, *channel.OpenAIOrganization)
	}
	common.SetContextKey(c, constant.ContextKeyChannelAutoBan, channel.GetAutoBan())
	common.SetContextKey(c, constant.ContextKeyChannelModelMapping, channel.GetModelMapping())
	common.SetContextKey(c, constant.ContextKeyChannelModelAlias, channel.GetModelAlias())
	common.SetContextKey(c, constant.ContextKeyChannelStatusCodeMapping, channel.GetStatusCodeMapping())

	key, index, newAPIError := channel.GetNextEnabledKey()
	if newAPIError != nil {
		return newAPIError
	}
	if channel.ChannelInfo.IsMultiKey {
		common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, true)
		common.SetContextKey(c, constant.ContextKeyChannelMultiKeyIndex, index)
	} else {
		// 必须设置为 false，否则在重试到单个 key 的时候会导致日志显示错误
		common.SetContextKey(c, constant.ContextKeyChannelIsMultiKey, false)
	}
	// c.Request.Header.Set("Authorization", fmt.Sprintf("Bearer %s", key))
	common.SetContextKey(c, constant.ContextKeyChannelKey, key)
	common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, channel.GetBaseURL())

	common.SetContextKey(c, constant.ContextKeySystemPromptOverride, false)

	// 重试循环复用同一个 gin.Context，所以每次换渠道都要清掉上一次算出的
	// GPUStack 实例直连地址。不清的话，第一次尝试算出的实例地址会被用去改写重试
	// 选中的另一个渠道的目标 URL——等于把请求打到一个根本不属于该渠道的地址上，
	// 重试直接失效，而且对第三方上游是泄漏内部拓扑。三条文本入口都会在各自
	// handler 里重算它，这里仍然无条件清一次，作为换渠道时的兜底。
	common.SetContextKey(c, constant.ContextKeyGPUStackInstanceBaseURL, "")

	// TODO: api_version统一
	switch channel.Type {
	case constant.ChannelTypeAzure:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeVertexAi:
		c.Set("region", channel.Other)
	case constant.ChannelTypeXunfei:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeGemini:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeAli:
		c.Set("plugin", channel.Other)
	case constant.ChannelCloudflare:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeMokaAI:
		c.Set("api_version", channel.Other)
	case constant.ChannelTypeCoze:
		c.Set("bot_id", channel.Other)
	}
	return nil
}

// availableGroupsHint 返回该模型实际可用的分组列表（排除当前正在尝试的分组），
// 用于在"无可用渠道"类错误中告诉用户应该改用哪个分组的令牌。
// 没有其他可用分组时返回空字符串，上游会退回到不带 hint 的旧文案。
func availableGroupsHint(modelName, currentGroup string) string {
	groups := model.GetModelEnableGroups(modelName)
	if len(groups) == 0 {
		return ""
	}
	filtered := make([]string, 0, len(groups))
	for _, g := range groups {
		if g == currentGroup {
			continue
		}
		filtered = append(filtered, g)
	}
	if len(filtered) == 0 {
		return ""
	}
	return strings.Join(filtered, ", ")
}

// extractModelNameFromGeminiPath 从 Gemini API URL 路径中提取模型名
// 输入格式: /v1beta/models/gemini-2.0-flash:generateContent
// 输出: gemini-2.0-flash
func extractModelNameFromGeminiPath(path string) string {
	// 查找 "/models/" 的位置
	modelsPrefix := "/models/"
	modelsIndex := strings.Index(path, modelsPrefix)
	if modelsIndex == -1 {
		return ""
	}

	// 从 "/models/" 之后开始提取
	startIndex := modelsIndex + len(modelsPrefix)
	if startIndex >= len(path) {
		return ""
	}

	// 查找 ":" 的位置，模型名在 ":" 之前
	colonIndex := strings.Index(path[startIndex:], ":")
	if colonIndex == -1 {
		// 如果没有找到 ":"，返回从 "/models/" 到路径结尾的部分
		return path[startIndex:]
	}

	// 返回模型名部分
	return path[startIndex : startIndex+colonIndex]
}
