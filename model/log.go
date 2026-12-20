package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/types"

	"github.com/gin-gonic/gin"

	"gorm.io/gorm"
)

type Log struct {
	Id               int    `json:"id" gorm:"index:idx_created_at_id,priority:1;index:idx_user_id_id,priority:2"`
	UserId           int    `json:"user_id" gorm:"index;index:idx_user_id_id,priority:1"`
	CreatedAt        int64  `json:"created_at" gorm:"bigint;index:idx_created_at_id,priority:2;index:idx_created_at_type"`
	Type             int    `json:"type" gorm:"index:idx_created_at_type"`
	Content          string `json:"content"`
	Username         string `json:"username" gorm:"index;index:index_username_model_name,priority:2;default:''"`
	TokenName        string `json:"token_name" gorm:"index;default:''"`
	ModelName        string `json:"model_name" gorm:"index;index:index_username_model_name,priority:1;default:''"`
	Quota            int    `json:"quota" gorm:"default:0"`
	PointsConsumed   int    `json:"points_consumed" gorm:"default:0"` // 本次消费中积分抵扣的 quota unit（0=纯余额）
	CreditConsumed   int    `json:"credit_consumed" gorm:"default:0"` // 本次消费中由授信承担的 quota unit（0=未动用授信）
	PromptTokens     int    `json:"prompt_tokens" gorm:"default:0"`
	CompletionTokens int    `json:"completion_tokens" gorm:"default:0"`
	UseTime          int    `json:"use_time" gorm:"default:0"`
	IsStream         bool   `json:"is_stream"`
	ChannelId        int    `json:"channel" gorm:"index"`
	ChannelName      string `json:"channel_name" gorm:"->"`
	TokenId          int    `json:"token_id" gorm:"default:0;index"`
	Group            string `json:"group" gorm:"index"`
	Ip               string `json:"ip,omitempty" gorm:"index;default:''"`
	// UserAgent 客户端请求头里自报的 User-Agent（可伪造，只作参考），与 IP 一样只给管理员看。
	UserAgent string `json:"user_agent,omitempty" gorm:"type:varchar(512);default:''"`
	RequestId string `json:"request_id,omitempty" gorm:"type:varchar(64);index:idx_logs_request_id;default:''"`
	Other     string `json:"other"`
}

// don't use iota, avoid change log type value
const (
	LogTypeUnknown = 0
	LogTypeTopup   = 1
	LogTypeConsume = 2
	LogTypeManage  = 3
	LogTypeSystem  = 4
	LogTypeError   = 5
	LogTypeRefund  = 6
)

func formatUserLogs(logs []*Log, startIdx int) {
	for i := range logs {
		logs[i].ChannelName = ""
		// IP 只给管理员看（GetAllLogs / ExportAllLogs 不走本函数）。
		logs[i].Ip = ""
		logs[i].UserAgent = ""
		var otherMap map[string]interface{}
		otherMap, _ = common.StrToMap(logs[i].Other)
		if otherMap != nil {
			// Remove admin-only debug fields.
			delete(otherMap, "admin_info")
			// delete(otherMap, "reject_reason")
			delete(otherMap, "stream_status")
			// 模型映射的结果属于内部路由信息，与上面剥掉 ChannelName 是同一个理由：
			// 不让终端用户看出这次请求实际落到了谁家、上游那边这个模型叫什么。
			// 渠道一旦配了 model mapping（把对外的 X 映射成上游的 Y），
			// upstream_model_name 就直接把供应商侧的真实模型名摆出来了。
			//
			// 两个字段都要删：只删名字的话 is_model_mapped:true 仍留在 JSON 里，
			// 等于照样告诉用户「这里发生了映射」。
			//
			// 只影响返回给用户的那份副本，DB 里的 Other 原样保留 —— 管理员日志
			// （GetAllLogs 不走本函数）与对账（reconcile_helpers 直接读库）都照常。
			delete(otherMap, "upstream_model_name")
			delete(otherMap, "is_model_mapped")
		}
		logs[i].Other = common.MapToJsonStr(otherMap)
		logs[i].Id = startIdx + i + 1
	}
}

func GetLogByTokenId(tokenId int) (logs []*Log, err error) {
	err = LOG_DB.Model(&Log{}).Where("token_id = ?", tokenId).Order("id desc").Limit(common.MaxRecentItems).Find(&logs).Error
	formatUserLogs(logs, 0)
	return logs, err
}

// logUserAgentMaxLen 与 Log.UserAgent 的 varchar(512) 对齐（MySQL 严格模式下超长会直接写库失败）。
const logUserAgentMaxLen = 512

// TruncateUserAgent 按字符截断到列宽，不切坏多字节字符。
func TruncateUserAgent(ua string) string {
	// 请求头允许非 UTF-8 字节，PostgreSQL 会拒绝整行日志，先丢掉非法字节。
	ua = strings.ToValidUTF8(strings.TrimSpace(ua), "")
	if utf8.RuneCountInString(ua) <= logUserAgentMaxLen {
		return ua
	}
	return string([]rune(ua)[:logUserAgentMaxLen])
}

// ClientUserAgent 本次请求客户端自报的 User-Agent（已截断到列宽）。
func ClientUserAgent(c *gin.Context) string {
	if c == nil || c.Request == nil {
		return ""
	}
	return TruncateUserAgent(c.Request.UserAgent())
}

func RecordLog(userId int, logType int, content string) {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordLogWithAdminInfo 记录操作日志，并将管理员相关信息存入 Other.admin_info，
func RecordLogWithAdminInfo(userId int, logType int, content string, adminInfo map[string]interface{}) {
	if err := recordLogWithAdminInfo(userId, logType, content, adminInfo); err != nil {
		common.SysLog("failed to record log: " + err.Error())
	}
}

// RecordAuditLogWithAdminInfo 与 RecordLogWithAdminInfo 相同，但把写入失败暴露给调用方。
//
// 给「留痕失败就不该让操作继续」的场景用：日志库故障时，吞掉错误等于把
// 一次本该留痕的敏感操作变成无痕操作，而这类操作的全部约束就是那条痕。
func RecordAuditLogWithAdminInfo(userId int, logType int, content string, adminInfo map[string]interface{}) error {
	return recordLogWithAdminInfo(userId, logType, content, adminInfo)
}

func recordLogWithAdminInfo(userId int, logType int, content string, adminInfo map[string]interface{}) error {
	if logType == LogTypeConsume && !common.LogConsumeEnabled {
		return nil
	}
	username, _ := GetUsernameById(userId, false)
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      logType,
		Content:   content,
	}
	if len(adminInfo) > 0 {
		other := map[string]interface{}{
			"admin_info": adminInfo,
		}
		log.Other = common.MapToJsonStr(other)
	}
	return LOG_DB.Create(log).Error
}

func RecordTopupLog(userId int, content string, callerIp string, paymentMethod string, callbackPaymentMethod string) {
	username, _ := GetUsernameById(userId, false)
	adminInfo := map[string]interface{}{
		"server_ip":               common.GetIp(),
		"node_name":               common.NodeName,
		"caller_ip":               callerIp,
		"payment_method":          paymentMethod,
		"callback_payment_method": callbackPaymentMethod,
		"version":                 common.Version,
	}
	other := map[string]interface{}{
		"admin_info": adminInfo,
	}
	log := &Log{
		UserId:    userId,
		Username:  username,
		CreatedAt: common.GetTimestamp(),
		Type:      LogTypeTopup,
		Content:   content,
		Ip:        callerIp,
		Other:     common.MapToJsonStr(other),
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		common.SysLog("failed to record topup log: " + err.Error())
	}
}

func RecordErrorLog(c *gin.Context, userId int, channelId int, modelName string, tokenName string, content string, tokenId int, useTimeSeconds int,
	isStream bool, group string, other map[string]interface{}) {
	logger.LogInfo(c, fmt.Sprintf("record error log: userId=%d, channelId=%d, modelName=%s, tokenName=%s, content=%s", userId, channelId, modelName, tokenName, content))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	otherStr := common.MapToJsonStr(other)
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeError,
		Content:          content,
		PromptTokens:     0,
		CompletionTokens: 0,
		TokenName:        tokenName,
		ModelName:        modelName,
		Quota:            0,
		ChannelId:        channelId,
		TokenId:          tokenId,
		UseTime:          useTimeSeconds,
		IsStream:         isStream,
		Group:            group,
		Ip:               c.ClientIP(),
		UserAgent:        ClientUserAgent(c),
		RequestId:        requestId,
		Other:            otherStr,
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
}

type RecordConsumeLogParams struct {
	ChannelId        int                    `json:"channel_id"`
	PromptTokens     int                    `json:"prompt_tokens"`
	CompletionTokens int                    `json:"completion_tokens"`
	ModelName        string                 `json:"model_name"`
	TokenName        string                 `json:"token_name"`
	Quota            int                    `json:"quota"`
	PointsConsumed   int                    `json:"points_consumed"`
	CreditConsumed   int                    `json:"credit_consumed"`
	Content          string                 `json:"content"`
	TokenId          int                    `json:"token_id"`
	UseTimeSeconds   int                    `json:"use_time_seconds"`
	IsStream         bool                   `json:"is_stream"`
	Group            string                 `json:"group"`
	Other            map[string]interface{} `json:"other"`

	RequiredForReconciliation bool `json:"-"`
}

// appendUpstreamCost 把本次请求的上游成本写进日志 other。
//
// 为什么在这里算、而不是在各个计费路径里：文本 / 图像 / 音频 / 视频 / MJ / Task /
// 分段计费全都乘同一个 `PriceData.GroupRatioInfo.GroupRatio`
// （docs/group-management-redesign.md §5.2 已验证这个性质），且全都汇到
// RecordConsumeLog 这一个出口。在出口算一次，等于免费覆盖全部计费模式；在入口
// 逐个算，七条路径漏一条就是一段对不上账的日志，而且不会报错。
//
//	quota = base × groupRatio        计费链已经算完
//	cost  = base × costRatio
//	     => cost = quota × costRatio / groupRatio
//
// groupRatio <= 0（免费体验区 free=0）时 base 无法反推，**不写 cost 字段**——
// 对账端会回退到既有的 `quota ÷ group_ratio` 逻辑，行为与改造前一致。这不是遗漏：
// 免费区走的是自建算力，不参与供应商对账。
//
// 成本未配置时同样不写：`service/reconcile_helpers.go` 需要区分「成本是 0」与
// 「没配过成本」，把后者显示成零差异会让运营以为账已经对上了（§5.5）。
func appendUpstreamCost(other map[string]interface{}, quota int, channelId int, modelName string) {
	if other == nil || quota == 0 || channelId == 0 {
		return
	}
	costRatio, ok := GetChannelModelCostRatio(channelId, modelName)
	if !ok {
		return
	}
	groupRatio, _ := other["group_ratio"].(float64)
	if groupRatio <= 0 {
		return
	}
	other["cost_quota"] = float64(quota) * costRatio / groupRatio
	other["cost_ratio"] = costRatio
}

func RecordConsumeLog(c *gin.Context, userId int, params RecordConsumeLogParams) {
	if !common.LogConsumeEnabled && !params.RequiredForReconciliation {
		return
	}
	logger.LogInfo(c, fmt.Sprintf("record consume log: userId=%d, params=%s", userId, common.GetJsonString(params)))
	username := c.GetString("username")
	requestId := c.GetString(common.RequestIdKey)
	appendUpstreamCost(params.Other, params.Quota, params.ChannelId, params.ModelName)
	// 聚合流水线的归类标签(只展示)。异步任务在 service/task_billing 里合并,
	// 而**同步生图**的消费日志走这里 —— 不合并的话,图片聚合的日志只有一个内部
	// 模型名,看不到它属于哪条流水线、是哪一段。
	// 不从 service 调 PipelineLogLabels:model 被 service 依赖,反向引用会成环。
	if labels := aggregateLabelsForLog(c); len(labels) > 0 {
		// Other 是导出字段,调用方可能传 nil(现状都非 nil,但这类 panic 不值得留)。
		if params.Other == nil {
			params.Other = make(map[string]interface{}, len(labels))
		}
		for k, val := range labels {
			params.Other[k] = val
		}
	}
	otherStr := common.MapToJsonStr(params.Other)
	log := &Log{
		UserId:           userId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             LogTypeConsume,
		Content:          params.Content,
		PromptTokens:     params.PromptTokens,
		CompletionTokens: params.CompletionTokens,
		TokenName:        params.TokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		PointsConsumed:   params.PointsConsumed,
		CreditConsumed:   params.CreditConsumed,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		UseTime:          params.UseTimeSeconds,
		IsStream:         params.IsStream,
		Group:            params.Group,
		Ip:               c.ClientIP(),
		UserAgent:        ClientUserAgent(c),
		RequestId:        requestId,
		Other:            otherStr,
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		logger.LogError(c, "failed to record log: "+err.Error())
	}
	if common.DataExportEnabled {
		// GoCritical：看板增量是进程内累积的，收尾会刷一次 CacheQuotaData；
		// 这个 goroutine 若晚于那次刷库，这笔增量就只留在内存里随进程消失。
		common.GoCritical(func() {
			LogQuotaData(userId, username, params.ModelName, params.Quota, common.GetTimestamp(), params.PromptTokens+params.CompletionTokens)
		})
	}
}

// aggregateLabelsForLog 这条消费日志该带的聚合流水线归类标签。
//
// 两个来源,顺序不能反:
//
//  1. context key:聚合展开时写入,覆盖异步任务与同步生图(生成段);
//  2. 自调用请求头:提示词增强走 /v1/chat/completions,那是一次普通同步 chat,
//     请求里没有聚合展开,context key 必然是空的 —— 只读 context 的话,增强那次
//     调用在日志里就是一条没有任何标签的孤立记录,而它恰恰是该被归因的那一条。
//
// 头只有两个读者:service.PipelineLogLabels(异步任务路径)与这里。这里只做合并,
// 不做归因取舍,所以不存在父子归因被覆写的问题。
func aggregateLabelsForLog(c *gin.Context) map[string]string {
	if c == nil {
		return nil
	}
	out := map[string]string{}
	if v, ok := common.GetContextKey(c, constant.ContextKeyAggregateLabels); ok {
		if labels, ok := v.(map[string]string); ok {
			for k, val := range labels {
				out[k] = val
			}
		}
	}
	if out["aggregate_model"] == "" {
		publicModel := c.GetHeader(constant.AggregatePublicModelHeader)
		stage := c.GetHeader(constant.AggregateStageHeader)
		if publicModel != "" && stage != "" {
			out["aggregate_model"] = publicModel
			out["pipeline_stage"] = stage
			if parent := c.GetHeader(constant.AggregateParentTaskHeader); parent != "" {
				out["aggregate_task_id"] = parent
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type RecordTaskBillingLogParams struct {
	UserId    int
	LogType   int
	Content   string
	ChannelId int
	ModelName string
	Quota     int
	TokenId   int
	Group     string
	Other     map[string]interface{}
	// RequiredForReconciliation 允许补写与退款配对的消费行，不受消费日志开关影响。
	RequiredForReconciliation bool
	// CompletionTokens 上游返回的用量。按 token 计费的异步任务（如视频计费矩阵）
	// 必须记，否则日志的「输出」列恒为 0，前端也拼不出「tokens × 单价 = 金额」
	// 这条算式——对账时只能拿一个孤零零的金额去和供应商明细比。
	CompletionTokens int
	// PromptTokens 同上，对应日志的「输入」列。按量计费的图片模型（如
	// minimax-h3-image）输入侧是真实计费分量，不记的话日志里输入恒为 0。
	PromptTokens int
	// TokenName 提交时冻结的令牌名。给了就用它，不再按 TokenId 回查——体验区的临时令牌
	// 没有库里的行（见 TaskPrivateData.TokenName）。留空才退回回查，兼容存量任务。
	TokenName string
	// PointsConsumed 这一单里积分抵扣掉的 quota。「上游返回用量计费」的任务提交时
	// 不写消费日志，结算这一条是唯一的记录——不填的话前端（按 points_consumed>0 显示
	// 「积分抵扣」标签）会把混扣的单一律显示成纯余额扣费。
	// 只在记录整单终值时填；差额日志的 Quota 是增量，填整单积分会对不上。
	PointsConsumed int
	// CreditConsumed 这一单里由授信承担的 quota。异步任务的结算同样会触发透支结转，
	// 不记的话资金对账在信用侧减不掉这笔消耗。语义与 PointsConsumed 一致：
	// 整单终值那条填整单，差额日志填增量。
	CreditConsumed int
	// Ip 提交时冻结在 TaskPrivateData.ClientIp 的客户端 IP。轮询阶段没有请求上下文，
	// 结算/退款只能从这里取；存量任务没有这个字段，留空即不记。
	Ip string
	// UserAgent 同 Ip，提交时冻结在 TaskPrivateData.ClientUserAgent。
	UserAgent string
}

func RecordTaskBillingLog(params RecordTaskBillingLogParams) {
	if params.LogType == LogTypeConsume && !common.LogConsumeEnabled && !params.RequiredForReconciliation {
		return
	}
	// 异步任务的退款与差额结算走这里而不是 RecordConsumeLog——appendUpstreamCost 注释
	// 里说的「只有一个出口」其实有两个。漏掉的后果：提交时那条按真实成本比记了
	// cost_quota，失败退款这条却没有，对账端退回 quota ÷ group_ratio（相当于成本比 = 1）
	// 去冲销——成本比 < 1 时冲多了，本地成本被系统性低估。两条必须同一个口径。
	appendUpstreamCost(params.Other, params.Quota, params.ChannelId, params.ModelName)
	username, _ := GetUsernameById(params.UserId, false)
	tokenName := params.TokenName
	if tokenName == "" && params.TokenId > 0 {
		if token, err := GetTokenById(params.TokenId); err == nil {
			tokenName = token.Name
		}
	}
	log := &Log{
		UserId:           params.UserId,
		Username:         username,
		CreatedAt:        common.GetTimestamp(),
		Type:             params.LogType,
		Content:          params.Content,
		TokenName:        tokenName,
		ModelName:        params.ModelName,
		Quota:            params.Quota,
		ChannelId:        params.ChannelId,
		TokenId:          params.TokenId,
		Group:            params.Group,
		CompletionTokens: params.CompletionTokens,
		PromptTokens:     params.PromptTokens,
		PointsConsumed:   params.PointsConsumed,
		CreditConsumed:   params.CreditConsumed,
		Ip:               params.Ip,
		UserAgent:        TruncateUserAgent(params.UserAgent),
		Other:            common.MapToJsonStr(params.Other),
	}
	err := LOG_DB.Create(log).Error
	if err != nil {
		common.SysLog("failed to record task billing log: " + err.Error())
	}
}

// sanitizeLogChannelIds drops non-positive ids and de-duplicates while
// preserving the caller-supplied order, mirroring the reconcile helper.
func sanitizeLogChannelIds(ids []int) []int {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func GetAllLogs(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, startIdx int, num int, channelIds []int, group string, requestId string, billing string) (logs []*Log, total int64, err error) {
	if err := requireStartForBillingFilter(billing, startTimestamp); err != nil {
		return nil, 0, err
	}
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB
	} else {
		tx = LOG_DB.Where("logs.type = ?", logType)
	}

	if modelName != "" {
		tx = tx.Where("logs.model_name like ?", modelName)
	}
	if username != "" {
		tx = tx.Where("logs.username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	tx = applyLogBillingFilter(tx, billing)
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if filtered := sanitizeLogChannelIds(channelIds); len(filtered) > 0 {
		tx = tx.Where("logs.channel_id IN ?", filtered)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Count(&total).Error
	if err != nil {
		return nil, 0, err
	}
	err = tx.Order("logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		return nil, 0, err
	}

	resultChannelIds := types.NewSet[int]()
	for _, log := range logs {
		if log.ChannelId != 0 {
			resultChannelIds.Add(log.ChannelId)
		}
	}

	if resultChannelIds.Len() > 0 {
		var channels []struct {
			Id   int    `gorm:"column:id"`
			Name string `gorm:"column:name"`
		}
		if common.MemoryCacheEnabled {
			// Cache get channel
			for _, channelId := range resultChannelIds.Items() {
				if cacheChannel, err := CacheGetChannel(channelId); err == nil {
					channels = append(channels, struct {
						Id   int    `gorm:"column:id"`
						Name string `gorm:"column:name"`
					}{
						Id:   channelId,
						Name: cacheChannel.Name,
					})
				}
			}
		} else {
			// Bulk query channels from DB
			if err = DB.Table("channels").Select("id, name").Where("id IN ?", resultChannelIds.Items()).Find(&channels).Error; err != nil {
				return logs, total, err
			}
		}
		channelMap := make(map[int]string, len(channels))
		for _, channel := range channels {
			channelMap[channel.Id] = channel.Name
		}
		for i := range logs {
			logs[i].ChannelName = channelMap[logs[i].ChannelId]
		}
	}

	if logs == nil {
		logs = make([]*Log, 0)
	}
	return logs, total, err
}

const logSearchCountLimit = 10000

// GetUserLogs 普通用户视角查询日志。tokenIds 非空时额外限定 token_id ∈ 集合，
// 供企业子账户「仅看绑定 key」的只读视图使用（设计 §4.5）；普通用户传 nil 即不过滤。
func GetUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, startIdx int, num int, group string, requestId string, tokenIds []int, billing string) (logs []*Log, total int64, err error) {
	var tx *gorm.DB
	if logType == LogTypeUnknown {
		tx = LOG_DB.Where("logs.user_id = ?", userId)
	} else {
		tx = LOG_DB.Where("logs.user_id = ? and logs.type = ?", userId, logType)
	}
	if len(tokenIds) > 0 {
		tx = tx.Where("logs.token_id IN ?", tokenIds)
	}

	if modelName != "" {
		modelNamePattern, err := sanitizeLikePattern(modelName)
		if err != nil {
			return nil, 0, err
		}
		tx = tx.Where("logs.model_name LIKE ? ESCAPE '!'", modelNamePattern)
	}
	if tokenName != "" {
		tx = tx.Where("logs.token_name = ?", tokenName)
	}
	if requestId != "" {
		tx = tx.Where("logs.request_id = ?", requestId)
	}
	tx = applyLogBillingFilter(tx, billing)
	if startTimestamp != 0 {
		tx = tx.Where("logs.created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("logs.created_at <= ?", endTimestamp)
	}
	if group != "" {
		tx = tx.Where("logs."+logGroupCol+" = ?", group)
	}
	err = tx.Model(&Log{}).Limit(logSearchCountLimit).Count(&total).Error
	if err != nil {
		common.SysError("failed to count user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}
	err = tx.Order("logs.id desc").Limit(num).Offset(startIdx).Find(&logs).Error
	if err != nil {
		common.SysError("failed to search user logs: " + err.Error())
		return nil, 0, errors.New("查询日志失败")
	}

	formatUserLogs(logs, startIdx)
	if logs == nil {
		logs = make([]*Log, 0)
	}
	return logs, total, err
}

// loadChannelNameMap 一次性把渠道 id → name 读出来，供导出时回填 ChannelName。
// 走内存缓存优先，未启用缓存时回退到一次 IN 查询，避免按 batch 反复查表。
func loadChannelNameMap(channelIds []int) (map[int]string, error) {
	if len(channelIds) == 0 {
		return map[int]string{}, nil
	}
	result := make(map[int]string, len(channelIds))
	if common.MemoryCacheEnabled {
		missing := make([]int, 0)
		for _, id := range channelIds {
			if ch, err := CacheGetChannel(id); err == nil {
				result[id] = ch.Name
			} else {
				missing = append(missing, id)
			}
		}
		if len(missing) == 0 {
			return result, nil
		}
		channelIds = missing
	}
	var rows []struct {
		Id   int    `gorm:"column:id"`
		Name string `gorm:"column:name"`
	}
	if err := DB.Table("channels").Select("id, name").Where("id IN ?", channelIds).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		result[r.Id] = r.Name
	}
	return result, nil
}

// streamLogsByCursor 用 ORDER BY id DESC + WHERE id < lastID 的手动游标分页遍历。
// 不用 FindInBatches —— v1.25 的 FindInBatches 内部用 id > lastID 推进游标，
// 与倒序遍历冲突，会出现重复或漏行。手动游标天然兼容并发新插入的日志（新行 id 更大，
// 不会落进 id < lastID 的窗口里），保证导出快照稳定。
//
// applyFilters 在每次循环内被调用，用于在干净的 *gorm.DB 上重新拼出 WHERE 条件，
// 避免跨迭代复用 tx 时把 LIMIT/WHERE 残留状态带过去。
func streamLogsByCursor(applyFilters func(*gorm.DB) *gorm.DB, batchSize int, perBatch func(logs []*Log) error) error {
	if batchSize <= 0 {
		batchSize = 1000
	}
	var lastID int = 0
	for {
		var batch []*Log
		q := applyFilters(LOG_DB.Model(&Log{})).Order("logs.id desc").Limit(batchSize)
		if lastID > 0 {
			q = q.Where("logs.id < ?", lastID)
		}
		if err := q.Find(&batch).Error; err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		// batch 已按 id desc 排序，最后一行就是本批最小 id，作为下一轮游标。
		// 必须在 perBatch 之前取：perBatch 可能改写 batch 里的 Id（如 formatUserLogs 会重排为序号）。
		lastID = batch[len(batch)-1].Id
		if err := perBatch(batch); err != nil {
			return err
		}
		if len(batch) < batchSize {
			return nil
		}
		if lastID <= 0 {
			// 兜底：理论不会发生（主键从 1 起算），但避免任何异常导致死循环。
			return nil
		}
	}
}

// allLogExportFilter 构造管理员导出的筛选条件。导出与计数共用，保证两边口径一致。
func allLogExportFilter(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channelIds []int, group string, requestId string, billing string) (func(*gorm.DB) *gorm.DB, error) {
	if err := requireStartForBillingFilter(billing, startTimestamp); err != nil {
		return nil, err
	}
	return func(tx *gorm.DB) *gorm.DB {
		if logType != LogTypeUnknown {
			tx = tx.Where("logs.type = ?", logType)
		}
		if modelName != "" {
			tx = tx.Where("logs.model_name like ?", modelName)
		}
		if username != "" {
			tx = tx.Where("logs.username = ?", username)
		}
		if tokenName != "" {
			tx = tx.Where("logs.token_name = ?", tokenName)
		}
		if requestId != "" {
			tx = tx.Where("logs.request_id = ?", requestId)
		}
		tx = applyLogBillingFilter(tx, billing)
		if startTimestamp != 0 {
			tx = tx.Where("logs.created_at >= ?", startTimestamp)
		}
		if endTimestamp != 0 {
			tx = tx.Where("logs.created_at <= ?", endTimestamp)
		}
		if filtered := sanitizeLogChannelIds(channelIds); len(filtered) > 0 {
			tx = tx.Where("logs.channel_id IN ?", filtered)
		}
		if group != "" {
			tx = tx.Where("logs."+logGroupCol+" = ?", group)
		}
		return tx
	}, nil
}

// ExportAllLogs 按管理员视角流式遍历匹配的日志，使用手动游标分页保证不重不漏。
// callback 收到的 logs 切片仅在本次调用内有效，回调返回 error 会中止遍历。
func ExportAllLogs(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channelIds []int, group string, requestId string, billing string, batchSize int, callback func(logs []*Log) error) error {
	applyFilters, err := allLogExportFilter(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channelIds, group, requestId, billing)
	if err != nil {
		return err
	}
	return streamLogsByCursor(applyFilters, batchSize, func(batch []*Log) error {
		ids := types.NewSet[int]()
		for _, l := range batch {
			if l.ChannelId != 0 {
				ids.Add(l.ChannelId)
			}
		}
		if ids.Len() > 0 {
			nameMap, err := loadChannelNameMap(ids.Items())
			if err != nil {
				return err
			}
			for i := range batch {
				batch[i].ChannelName = nameMap[batch[i].ChannelId]
			}
		}
		return callback(batch)
	})
}

// userLogExportFilter 构造普通用户导出的筛选条件。导出与计数共用，保证两边口径一致。
func userLogExportFilter(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, group string, requestId string, tokenIds []int, billing string) (func(*gorm.DB) *gorm.DB, error) {
	var modelLikePattern string
	if modelName != "" {
		pattern, err := sanitizeLikePattern(modelName)
		if err != nil {
			return nil, err
		}
		modelLikePattern = pattern
	}

	return func(tx *gorm.DB) *gorm.DB {
		tx = tx.Where("logs.user_id = ?", userId)
		if len(tokenIds) > 0 {
			tx = tx.Where("logs.token_id IN ?", tokenIds)
		}
		if logType != LogTypeUnknown {
			tx = tx.Where("logs.type = ?", logType)
		}
		if modelLikePattern != "" {
			tx = tx.Where("logs.model_name LIKE ? ESCAPE '!'", modelLikePattern)
		}
		if tokenName != "" {
			tx = tx.Where("logs.token_name = ?", tokenName)
		}
		if requestId != "" {
			tx = tx.Where("logs.request_id = ?", requestId)
		}
		tx = applyLogBillingFilter(tx, billing)
		if startTimestamp != 0 {
			tx = tx.Where("logs.created_at >= ?", startTimestamp)
		}
		if endTimestamp != 0 {
			tx = tx.Where("logs.created_at <= ?", endTimestamp)
		}
		if group != "" {
			tx = tx.Where("logs."+logGroupCol+" = ?", group)
		}
		return tx
	}, nil
}

// ExportUserLogs 按普通用户视角流式遍历自己的日志，使用手动游标分页保证不重不漏。
// 与 GetUserLogs 一致：不回填 ChannelName、对 model_name 做 LIKE escape。
func ExportUserLogs(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, group string, requestId string, tokenIds []int, billing string, batchSize int, callback func(logs []*Log) error) error {
	applyFilters, err := userLogExportFilter(userId, logType, startTimestamp, endTimestamp, modelName, tokenName, group, requestId, tokenIds, billing)
	if err != nil {
		return err
	}
	return streamLogsByCursor(applyFilters, batchSize, func(batch []*Log) error {
		// 复用 formatUserLogs 的清洗：剥离 ChannelName + admin_info 等
		formatUserLogs(batch, 0)
		return callback(batch)
	})
}

// countLogsUpTo 在带 LIMIT 的子查询上计数，最多只读取 limit 行，不做全表计数。
func countLogsUpTo(applyFilters func(*gorm.DB) *gorm.DB, limit int) (int64, error) {
	sub := applyFilters(LOG_DB.Model(&Log{})).Select("logs.id").Limit(limit)
	var n int64
	err := LOG_DB.Table("(?) AS export_rows", sub).Count(&n).Error
	return n, err
}

// CountUserLogsForExport 数出普通用户导出会命中的行数，最多数到 limit，用于导出前判断是否超过上限。
func CountUserLogsForExport(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, group string, requestId string, tokenIds []int, billing string, limit int) (int64, error) {
	applyFilters, err := userLogExportFilter(userId, logType, startTimestamp, endTimestamp, modelName, tokenName, group, requestId, tokenIds, billing)
	if err != nil {
		return 0, err
	}
	return countLogsUpTo(applyFilters, limit)
}

// CountAllLogsForExport 数出管理员导出会命中的行数，最多数到 limit，用于导出前判断是否超过上限。
func CountAllLogsForExport(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channelIds []int, group string, requestId string, billing string, limit int) (int64, error) {
	applyFilters, err := allLogExportFilter(logType, startTimestamp, endTimestamp, modelName, username, tokenName, channelIds, group, requestId, billing)
	if err != nil {
		return 0, err
	}
	return countLogsUpTo(applyFilters, limit)
}

type Stat struct {
	Quota int `json:"quota"`
	Rpm   int `json:"rpm"`
	Tpm   int `json:"tpm"`
}

// logQuotaExpr 消耗额度的汇总口径：消费计正、退款计负，其它类型不计费。
// 与导出表格「费用(CNY)」列同一口径，保证页面消耗额度等于表格合计。
const logQuotaExpr = "COALESCE(SUM(CASE WHEN logs.type = 2 THEN logs.quota WHEN logs.type = 6 THEN -logs.quota ELSE 0 END), 0) AS quota"

// logStatFilterBuilder 按给定的类型与时间范围构造筛选条件。统计与导出共用同一套筛选口径。
type logStatFilterBuilder func(logType int, startTimestamp int64, endTimestamp int64) (func(*gorm.DB) *gorm.DB, error)

// sumLogStat 汇总消耗额度（当前筛选条件下的费用合计）；RPM/TPM 只统计最近 60 秒的消费。
func sumLogStat(build logStatFilterBuilder, logType int, startTimestamp int64, endTimestamp int64) (Stat, error) {
	var stat Stat

	applyFilters, err := build(logType, startTimestamp, endTimestamp)
	if err != nil {
		return stat, err
	}
	var quota struct {
		Quota int
	}
	if err := applyFilters(LOG_DB.Model(&Log{})).Select(logQuotaExpr).Scan(&quota).Error; err != nil {
		common.SysError("failed to query log quota stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	stat.Quota = quota.Quota

	recentFilters, err := build(LogTypeConsume, time.Now().Add(-60*time.Second).Unix(), 0)
	if err != nil {
		return stat, err
	}
	var rpmTpm struct {
		Rpm int
		Tpm int
	}
	if err := recentFilters(LOG_DB.Model(&Log{})).Select("COUNT(*) AS rpm, COALESCE(SUM(logs.prompt_tokens + logs.completion_tokens), 0) AS tpm").Scan(&rpmTpm).Error; err != nil {
		common.SysError("failed to query rpm/tpm stat: " + err.Error())
		return stat, errors.New("查询统计数据失败")
	}
	stat.Rpm = rpmTpm.Rpm
	stat.Tpm = rpmTpm.Tpm
	return stat, nil
}

// SumUserLogStat 普通用户的统计（消耗额度、RPM、TPM）。筛选条件与该用户的导出完全一致；
// tokenIds 非空时只统计这些令牌（企业子账户的「仅绑定 key」视图）。
func SumUserLogStat(userId int, logType int, startTimestamp int64, endTimestamp int64, modelName string, tokenName string, group string, requestId string, tokenIds []int, billing string) (Stat, error) {
	return sumLogStat(func(lt int, start int64, end int64) (func(*gorm.DB) *gorm.DB, error) {
		return userLogExportFilter(userId, lt, start, end, modelName, tokenName, group, requestId, tokenIds, billing)
	}, logType, startTimestamp, endTimestamp)
}

// SumAllLogStat 管理员的统计（消耗额度、RPM、TPM）。筛选条件与管理员导出完全一致。
func SumAllLogStat(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string, channelIds []int, group string, requestId string, billing string) (Stat, error) {
	return sumLogStat(func(lt int, start int64, end int64) (func(*gorm.DB) *gorm.DB, error) {
		return allLogExportFilter(lt, start, end, modelName, username, tokenName, channelIds, group, requestId, billing)
	}, logType, startTimestamp, endTimestamp)
}

func SumUsedToken(logType int, startTimestamp int64, endTimestamp int64, modelName string, username string, tokenName string) (token int) {
	tx := LOG_DB.Table("logs").Select("ifnull(sum(prompt_tokens),0) + ifnull(sum(completion_tokens),0)")
	if username != "" {
		tx = tx.Where("username = ?", username)
	}
	if tokenName != "" {
		tx = tx.Where("token_name = ?", tokenName)
	}
	if startTimestamp != 0 {
		tx = tx.Where("created_at >= ?", startTimestamp)
	}
	if endTimestamp != 0 {
		tx = tx.Where("created_at <= ?", endTimestamp)
	}
	if modelName != "" {
		tx = tx.Where("model_name = ?", modelName)
	}
	tx.Where("type = ?", LogTypeConsume).Scan(&token)
	return token
}

func DeleteOldLog(ctx context.Context, targetTimestamp int64, audit OptionAudit) (int64, error) {
	var total int64
	err := LOG_DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for {
			var ids []int
			if err := tx.Model(&Log{}).Where("created_at < ? AND type <> ?", targetTimestamp, LogTypeManage).
				Order("id").Limit(100).Pluck("id", &ids).Error; err != nil {
				return err
			}
			if len(ids) == 0 {
				break
			}
			result := tx.Where("id IN ? AND type <> ?", ids, LogTypeManage).Delete(&Log{})
			if result.Error != nil {
				return result.Error
			}
			total += result.RowsAffected
		}
		other, err := common.Marshal(map[string]any{"admin_info": map[string]any{
			"action": "history_logs_delete", "admin_id": audit.ActorID, "admin_username": audit.Username,
			"admin_role": audit.Role, "operator_ip": audit.IP,
			"target_timestamp": targetTimestamp, "deleted_count": total,
		}})
		if err != nil {
			return err
		}
		return tx.Create(&Log{UserId: audit.ActorID, Username: audit.Username, CreatedAt: common.GetTimestamp(),
			Type: LogTypeManage, Content: fmt.Sprintf("清理历史日志（截止时间 %s，删除 %d 条）",
				time.Unix(targetTimestamp, 0).UTC().Format(time.RFC3339), total),
			Other: string(other), Ip: audit.IP, RequestId: audit.RequestID}).Error
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}

// 日志的「计费来源」筛选（设计文档 §8.4）。
const (
	// LogBillingEntitlement 套餐内：走了套餐权益（扣次数 / 算力点）
	LogBillingEntitlement = "entitlement"
	// LogBillingOverage 超额：模型被套餐覆盖，却因次数用尽或算力点不足按余额计费。
	// 用户投诉「买了套餐怎么还扣钱」时，让他自己筛这一项看。
	LogBillingOverage = "overage"
	// LogBillingSubscription 老式订阅额度（不动钱包）。
	LogBillingSubscription = "subscription"

	// other 里的匹配串。筛选与履约率报表共用：各写一份的话一边改了另一边就漏数。
	logOtherEntitlementPattern = `%"billing_source":"entitlement"%`
	logOtherOveragePattern     = `%"entitlement_fallback":%`
	// 老式订阅额度的消耗：履约率报表要算它——老式套餐的履约成本就是这部分
	logOtherSubscriptionPattern = `%"billing_source":"subscription"%`
)

// applyLogBillingFilter 按计费来源筛选。
//
// 这两项存在 other（JSON 文本）里，没有独立列，只能 LIKE——与资金报表排除权益日志
// 同一个做法（fund_report.go）。LIKE 用不上索引，代价取决于它之前的条件把行收窄到
// 多少：用户侧先被 user_id 索引收窄；管理端没有 user_id，只能靠 created_at 索引，
// 所以管理端强制要求起始时间（requireStartForBillingFilter），否则就是全表扫描。
// other 由 common.Marshal 生成：键无空格、值紧跟冒号，匹配串是稳定的。
// 未知取值直接忽略，不报错也不筛空。
func applyLogBillingFilter(tx *gorm.DB, billing string) *gorm.DB {
	switch billing {
	case LogBillingEntitlement:
		return tx.Where("logs.other LIKE ?", logOtherEntitlementPattern)
	case LogBillingOverage:
		return tx.Where("logs.other LIKE ?", logOtherOveragePattern)
	default:
		return tx
	}
}

// requireStartForBillingFilter 管理端按计费来源筛选时必须带起始时间。
//
// 页面上清空日期框会回退到「今天零点」，所以正常操作走不到这里；拦的是直接调接口
// 不带时间参数的情况——那会对整张日志表逐行做 LIKE。未知的 billing 取值本来就不筛，
// 不必拦。
func requireStartForBillingFilter(billing string, startTimestamp int64) error {
	switch billing {
	case LogBillingEntitlement, LogBillingOverage:
		if startTimestamp <= 0 {
			return errors.New("按计费来源筛选需要指定起始时间")
		}
	}
	return nil
}
