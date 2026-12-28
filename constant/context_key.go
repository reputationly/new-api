package constant

type ContextKey string

const (
	ContextKeyTokenCountMeta  ContextKey = "token_count_meta"
	ContextKeyPromptTokens    ContextKey = "prompt_tokens"
	ContextKeyEstimatedTokens ContextKey = "estimated_tokens"

	ContextKeyOriginalModel ContextKey = "original_model"
	// ContextKeyAggregateTaskInfo 聚合展开结果转成"随任务持久化"的形态。
	// 异步任务(视频/音乐)在 controller 里自己组装,同步生图在 relay 里没有 middleware
	// 的类型,所以由展开点先算好放这里,两条落库路径读同一份。
	ContextKeyAggregateTaskInfo ContextKey = "aggregate_task_info"
	ContextKeyRequestStartTime  ContextKey = "request_start_time"
	// ContextKeyAggregateExpansion 聚合模型展开结果。model 字段在 distributor 里已被
	// 改写成生成段的真实模型,这里留着客户原本调用的那个聚合模型名与其流水线配置。
	ContextKeyAggregateExpansion ContextKey = "aggregate_expansion"
	// ContextKeyAggregateLabels 聚合生成段的使用日志标签(展示归类用,不参与计费)。
	// 由展开阶段写入,提交日志与任务私有数据各取一次。
	ContextKeyAggregateLabels ContextKey = "aggregate_labels"

	/* token related keys */
	ContextKeyTokenUnlimited         ContextKey = "token_unlimited_quota"
	ContextKeyTokenKey               ContextKey = "token_key"
	ContextKeyTokenId                ContextKey = "token_id"
	ContextKeyTokenGroup             ContextKey = "token_group"
	ContextKeyTokenSpecificChannelId ContextKey = "specific_channel_id"
	ContextKeyTokenModelLimitEnabled ContextKey = "token_model_limit_enabled"
	ContextKeyTokenModelLimit        ContextKey = "token_model_limit"
	ContextKeyTokenCrossGroupRetry   ContextKey = "token_cross_group_retry"

	/* channel related keys */
	ContextKeyChannelId             ContextKey = "channel_id"
	ContextKeyChannelName           ContextKey = "channel_name"
	ContextKeyChannelCreateTime     ContextKey = "channel_create_time"
	ContextKeyChannelBaseUrl        ContextKey = "base_url"
	ContextKeyChannelType           ContextKey = "channel_type"
	ContextKeyChannelSetting        ContextKey = "channel_setting"
	ContextKeyChannelOtherSetting   ContextKey = "channel_other_setting"
	ContextKeyChannelParamOverride  ContextKey = "param_override"
	ContextKeyChannelHeaderOverride ContextKey = "header_override"
	ContextKeyChannelOrganization   ContextKey = "channel_organization"
	ContextKeyChannelAutoBan        ContextKey = "auto_ban"
	ContextKeyChannelModelMapping   ContextKey = "model_mapping"
	ContextKeyChannelModelAlias     ContextKey = "model_alias"
	// ContextKeyPublicModelName 是本次请求"对外"的模型名（模型别名左侧）。
	// 只有发生了模型改写（mapping 或 alias）时才会被设置：响应体、错误文本、响应头
	// 的改写全部以它是否存在为开关，没配改写的渠道走零成本的原始路径。
	ContextKeyPublicModelName ContextKey = "public_model_name"
	// ContextKeyUpstreamModelName 是本次请求最终发往上游的模型名（改名时才有值），
	// 用于把响应头/错误文本里回显的上游名换回对外名。
	ContextKeyUpstreamModelName ContextKey = "upstream_model_name"
	// ContextKeyAliasSourceModel 记录"客户端实际发来的是内部名"，仅落管理员日志的
	// admin_info，用于统计还有多少存量调用在用内部名（决定何时下线）。
	ContextKeyAliasSourceModel         ContextKey = "alias_source_model"
	ContextKeyChannelStatusCodeMapping ContextKey = "status_code_mapping"
	// ContextKeyArkAssetChannelFilter 素材库引用校验通过后写下的渠道过滤器：
	// 只保留与素材同一素材库账号（scope）的渠道。值类型 func(*model.Channel) bool。
	// service 包只读不写（避免 import 环），由 service/arkassetlib 在 Distribute 里写入。
	ContextKeyArkAssetChannelFilter ContextKey = "ark_asset_channel_filter"
	ContextKeyChannelIsMultiKey     ContextKey = "channel_is_multi_key"
	ContextKeyChannelMultiKeyIndex  ContextKey = "channel_multi_key_index"
	ContextKeyChannelKey            ContextKey = "channel_key"

	ContextKeyAutoGroup           ContextKey = "auto_group"
	ContextKeyAutoGroupIndex      ContextKey = "auto_group_index"
	ContextKeyAutoGroupRetryIndex ContextKey = "auto_group_retry_index"

	/* user related keys */
	ContextKeyUserId      ContextKey = "id"
	ContextKeyUserSetting ContextKey = "user_setting"
	ContextKeyUserQuota   ContextKey = "user_quota"
	ContextKeyUserPoints  ContextKey = "user_points"
	ContextKeyUserStatus  ContextKey = "user_status"
	ContextKeyUserEmail   ContextKey = "user_email"
	ContextKeyUserGroup   ContextKey = "user_group"
	ContextKeyUsingGroup  ContextKey = "group"
	ContextKeyUserName    ContextKey = "username"

	ContextKeyLocalCountTokens ContextKey = "local_count_tokens"

	ContextKeySystemPromptOverride ContextKey = "system_prompt_override"

	// ContextKeyFileSourcesToCleanup stores file sources that need cleanup when request ends
	ContextKeyFileSourcesToCleanup ContextKey = "file_sources_to_cleanup"

	// ContextKeyAdminRejectReason stores an admin-only reject/block reason extracted from upstream responses.
	// It is not returned to end users, but can be persisted into consume/error logs for debugging.
	ContextKeyAdminRejectReason ContextKey = "admin_reject_reason"

	// ContextKeyLanguage stores the user's language preference for i18n
	ContextKeyLanguage ContextKey = "language"
	ContextKeyIsStream ContextKey = "is_stream"

	// KYC related keys — written by TokenAuth → userCache.WriteContext (relay chain only)
	ContextKeyUserRole      ContextKey = "user_role"
	ContextKeyUserKYCStatus ContextKey = "user_kyc_status"

	// Enterprise certification status — written alongside the KYC keys by
	// userCache.WriteContext (relay chain). Used by KYCRequired to exempt
	// enterprise-certified users from the forced KYC gate.
	ContextKeyUserEnterpriseStatus ContextKey = "user_enterprise_status"

	// Sub-account parent id — written alongside the KYC keys by
	// userCache.WriteContext (relay chain). >0 表示当前用户是某企业主账户的只读子账户。
	ContextKeyUserParentId ContextKey = "user_parent_id"

	// ContextKeySyncImageOBSKeys 同步生图链路把成品落进 OBS 后留下的对象 key 列表。
	// 由各渠道的图片响应处理写入（自建走 gpustackplus 适配器，第三方走
	// OpenaiHandlerWithUsage），ImageHelper 在结算后读它给任务记录填结果引用。
	// 签名 URL 不能存库（有有效期），存的是 key，查询时实时签发。
	ContextKeySyncImageOBSKeys ContextKey = "sync_image_obs_keys"

	// ContextKeySyncImageProduced 本次请求产出了图片（但成品塞在响应体里、没有走
	// images 端点）。chat 与 Gemini 原生这两条入口用它给任务日志补记录：
	// RelayMode 里没有对应的图片模式，只能靠这个标记判断该不该写一条任务。
	ContextKeySyncImageProduced ContextKey = "sync_image_produced"

	// ContextKeySyncConsumedQuota PostTextConsumeQuota 实际结算掉的额度。
	// 同步生图的任务记录要在结算之后才知道扣了多少，而结算函数本身不返回值。
	ContextKeySyncConsumedQuota ContextKey = "sync_consumed_quota"

	// ContextKeyGPUStackInstanceBaseURL GPUStack 实例亲和算出的直连 base URL，
	// 形如 ``http://10.0.0.7:40006``。在三条文本入口里算（TextHelper /
	// ClaudeHelper / ResponsesHelper 的 chat 转换分支），在 DoApiRequest 里用它
	// 改写目标 URL（那里才拿得到上游请求）——两处之间靠它传递。
	// 空值表示本次不做亲和，照常走渠道的 Base URL（网关）。
	ContextKeyGPUStackInstanceBaseURL ContextKey = "gpustack_instance_base_url"

	// ContextKeyGPUStackAffinityDone 亲和选中实例后挂在 context 上的收尾函数
	// （释放在飞计数）。三条文本入口请求结束时各调一次；DoApiRequest 放弃直连
	// 改走网关时提前调一次——那次失败不该给实例记在飞账。
	ContextKeyGPUStackAffinityDone ContextKey = "gpustack_affinity_done"

	// ContextKeyGPUStackAffinityPrefillDone 长首次计算标记的清除函数。
	// 首个响应 chunk、请求结束、错误与直连回退都可能触发它；实现必须幂等。
	ContextKeyGPUStackAffinityPrefillDone ContextKey = "gpustack_affinity_prefill_done"

	// ContextKeyContinuationSnapshot 续写(video-extension)的预处理结果。
	//
	// 中间件在提交阶段算完(源片时长、生成段秒数、总时长)后挂在这里,任务落库时由
	// controller 搬进 task.Properties.Continuation —— 轮询发生在几百秒之后,那时既
	// 没有请求体也没有 ffprobe 结果,回显与对账都只能靠这份快照。
	ContextKeyContinuationSnapshot ContextKey = "continuation_snapshot"

	// ContextKeyPreferPointsChannel 缓存本次请求积分优先选路的判定结果。
	ContextKeyPreferPointsChannel ContextKey = "prefer_points_channel"
)

// 聚合流水线的自调用归类头。
//
// 放在 constant 而不是 service:同步调用(提示词增强走 /v1/chat/completions)的消费
// 日志由 model.RecordConsumeLog 写,而 model 不能 import service(会成环)。头是自调用
// 与日志之间唯一的带外通道,两侧都要读得到,所以下沉到这里。仅用于日志展示归类。
const (
	AggregateParentTaskHeader  = "X-Aggregate-Parent-Task"
	AggregatePublicModelHeader = "X-Aggregate-Public-Model"
	AggregateStageHeader       = "X-Aggregate-Stage"
)
