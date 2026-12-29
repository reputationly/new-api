package model

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/QuantumNous/new-api/setting/performance_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

type Option struct {
	Key   string `json:"key" gorm:"primaryKey"`
	Value string `json:"value"`
}

const pricingWriteLockKey = "_internal.pricing_write_lock"

var pricingWriteMu sync.Mutex
var pricingApplyMu sync.RWMutex
var optionDefaults map[string]string

// isRetiredOption 判断配置键是否已下线。旧库里可能残留该键（例如历史上存过 0），
// 同步时跳过、保存时拒绝，避免已删除的功能被旧行或旧客户端重新写回来。
func isRetiredOption(key string) bool {
	return key == "QuotaForNewUser"
}

// LockPricingRead keeps a request's pricing inputs on one in-memory revision.
func LockPricingRead() func() {
	pricingApplyMu.RLock()
	return pricingApplyMu.RUnlock
}

func AllOption() ([]*Option, error) {
	var options []*Option
	var err error
	err = DB.Find(&options).Error
	return options, err
}

func InitOptionMap() {
	common.OptionMapRWMutex.Lock()
	common.OptionMap = make(map[string]string)

	// 添加原有的系统配置
	common.OptionMap["FileUploadPermission"] = strconv.Itoa(common.FileUploadPermission)
	common.OptionMap["FileDownloadPermission"] = strconv.Itoa(common.FileDownloadPermission)
	common.OptionMap["ImageUploadPermission"] = strconv.Itoa(common.ImageUploadPermission)
	common.OptionMap["ImageDownloadPermission"] = strconv.Itoa(common.ImageDownloadPermission)
	common.OptionMap["PasswordLoginEnabled"] = strconv.FormatBool(common.PasswordLoginEnabled)
	common.OptionMap["PasswordRegisterEnabled"] = strconv.FormatBool(common.PasswordRegisterEnabled)
	common.OptionMap["EmailVerificationEnabled"] = strconv.FormatBool(common.EmailVerificationEnabled)
	common.OptionMap["GitHubOAuthEnabled"] = strconv.FormatBool(common.GitHubOAuthEnabled)
	common.OptionMap["LinuxDOOAuthEnabled"] = strconv.FormatBool(common.LinuxDOOAuthEnabled)
	common.OptionMap["TelegramOAuthEnabled"] = strconv.FormatBool(common.TelegramOAuthEnabled)
	common.OptionMap["WeChatAuthEnabled"] = strconv.FormatBool(common.WeChatAuthEnabled)
	common.OptionMap["TurnstileCheckEnabled"] = strconv.FormatBool(common.TurnstileCheckEnabled)
	common.OptionMap["RegisterEnabled"] = strconv.FormatBool(common.RegisterEnabled)
	common.OptionMap["AutomaticDisableChannelEnabled"] = strconv.FormatBool(common.AutomaticDisableChannelEnabled)
	common.OptionMap["AutomaticEnableChannelEnabled"] = strconv.FormatBool(common.AutomaticEnableChannelEnabled)
	common.OptionMap["LogConsumeEnabled"] = strconv.FormatBool(common.LogConsumeEnabled)
	common.OptionMap["DisplayTokenStatEnabled"] = strconv.FormatBool(common.DisplayTokenStatEnabled)
	common.OptionMap["DrawingEnabled"] = strconv.FormatBool(common.DrawingEnabled)
	common.OptionMap["TaskEnabled"] = strconv.FormatBool(common.TaskEnabled)
	common.OptionMap["DataExportEnabled"] = strconv.FormatBool(common.DataExportEnabled)
	common.OptionMap["ChannelDisableThreshold"] = strconv.FormatFloat(common.ChannelDisableThreshold, 'f', -1, 64)
	common.OptionMap["EmailDomainRestrictionEnabled"] = strconv.FormatBool(common.EmailDomainRestrictionEnabled)
	common.OptionMap["EmailAliasRestrictionEnabled"] = strconv.FormatBool(common.EmailAliasRestrictionEnabled)
	common.OptionMap["EmailDomainWhitelist"] = strings.Join(common.EmailDomainWhitelist, ",")
	common.OptionMap["SMTPServer"] = ""
	common.OptionMap["SMTPFrom"] = ""
	common.OptionMap["SMTPPort"] = strconv.Itoa(common.SMTPPort)
	common.OptionMap["SMTPAccount"] = ""
	common.OptionMap["SMTPToken"] = ""
	common.OptionMap["SMTPSSLEnabled"] = strconv.FormatBool(common.SMTPSSLEnabled)
	common.OptionMap["SMTPForceAuthLogin"] = strconv.FormatBool(common.SMTPForceAuthLogin)
	common.OptionMap["Notice"] = ""
	common.OptionMap["About"] = ""
	common.OptionMap["HomePageContent"] = ""
	common.OptionMap["Footer"] = common.Footer
	common.OptionMap["SystemName"] = common.SystemName
	common.OptionMap["Logo"] = common.Logo
	common.OptionMap["ServerAddress"] = ""
	common.OptionMap["WorkerUrl"] = system_setting.WorkerUrl
	common.OptionMap["OutboundUserAgent"] = system_setting.GetOutboundUserAgent()
	common.OptionMap["WorkerValidKey"] = system_setting.WorkerValidKey
	common.OptionMap["WorkerAllowHttpImageRequestEnabled"] = strconv.FormatBool(system_setting.WorkerAllowHttpImageRequestEnabled)
	common.OptionMap["PayAddress"] = ""
	common.OptionMap["CustomCallbackAddress"] = ""
	common.OptionMap["EpayId"] = ""
	common.OptionMap["EpayKey"] = ""
	common.OptionMap["Price"] = strconv.FormatFloat(operation_setting.Price, 'f', -1, 64)
	common.OptionMap["MinTopUp"] = strconv.Itoa(operation_setting.MinTopUp)
	common.OptionMap["StripeMinTopUp"] = strconv.Itoa(setting.StripeMinTopUp)
	common.OptionMap["StripeApiSecret"] = setting.StripeApiSecret
	common.OptionMap["StripeWebhookSecret"] = setting.StripeWebhookSecret
	common.OptionMap["StripePriceId"] = setting.StripePriceId
	common.OptionMap["StripeUnitPrice"] = strconv.FormatFloat(setting.StripeUnitPrice, 'f', -1, 64)
	common.OptionMap["StripePromotionCodesEnabled"] = strconv.FormatBool(setting.StripePromotionCodesEnabled)
	common.OptionMap["CreemApiKey"] = setting.CreemApiKey
	common.OptionMap["CreemProducts"] = setting.CreemProducts
	common.OptionMap["CreemTestMode"] = strconv.FormatBool(setting.CreemTestMode)
	common.OptionMap["CreemWebhookSecret"] = setting.CreemWebhookSecret
	common.OptionMap["WaffoEnabled"] = strconv.FormatBool(setting.WaffoEnabled)
	common.OptionMap["WaffoApiKey"] = setting.WaffoApiKey
	common.OptionMap["WaffoPrivateKey"] = setting.WaffoPrivateKey
	common.OptionMap["WaffoPublicCert"] = setting.WaffoPublicCert
	common.OptionMap["WaffoSandboxPublicCert"] = setting.WaffoSandboxPublicCert
	common.OptionMap["WaffoSandboxApiKey"] = setting.WaffoSandboxApiKey
	common.OptionMap["WaffoSandboxPrivateKey"] = setting.WaffoSandboxPrivateKey
	common.OptionMap["WaffoSandbox"] = strconv.FormatBool(setting.WaffoSandbox)
	common.OptionMap["WaffoMerchantId"] = setting.WaffoMerchantId
	common.OptionMap["WaffoNotifyUrl"] = setting.WaffoNotifyUrl
	common.OptionMap["WaffoReturnUrl"] = setting.WaffoReturnUrl
	common.OptionMap["WaffoSubscriptionReturnUrl"] = setting.WaffoSubscriptionReturnUrl
	common.OptionMap["WaffoCurrency"] = setting.WaffoCurrency
	common.OptionMap["WaffoUnitPrice"] = strconv.FormatFloat(setting.WaffoUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoMinTopUp"] = strconv.Itoa(setting.WaffoMinTopUp)
	common.OptionMap["WaffoPayMethods"] = setting.WaffoPayMethods2JsonString()
	common.OptionMap["WaffoPancakeEnabled"] = strconv.FormatBool(setting.WaffoPancakeEnabled)
	common.OptionMap["WaffoPancakeSandbox"] = strconv.FormatBool(setting.WaffoPancakeSandbox)
	common.OptionMap["WaffoPancakeMerchantID"] = setting.WaffoPancakeMerchantID
	common.OptionMap["WaffoPancakePrivateKey"] = setting.WaffoPancakePrivateKey
	common.OptionMap["WaffoPancakeWebhookPublicKey"] = setting.WaffoPancakeWebhookPublicKey
	common.OptionMap["WaffoPancakeWebhookTestKey"] = setting.WaffoPancakeWebhookTestKey
	common.OptionMap["WaffoPancakeStoreID"] = setting.WaffoPancakeStoreID
	common.OptionMap["WaffoPancakeProductID"] = setting.WaffoPancakeProductID
	common.OptionMap["WaffoPancakeReturnURL"] = setting.WaffoPancakeReturnURL
	common.OptionMap["WaffoPancakeCurrency"] = setting.WaffoPancakeCurrency
	common.OptionMap["WaffoPancakeUnitPrice"] = strconv.FormatFloat(setting.WaffoPancakeUnitPrice, 'f', -1, 64)
	common.OptionMap["WaffoPancakeMinTopUp"] = strconv.Itoa(setting.WaffoPancakeMinTopUp)
	common.OptionMap["AlipayAppId"] = setting.AlipayAppId
	common.OptionMap["AlipayPrivateKey"] = setting.AlipayPrivateKey
	common.OptionMap["AlipayPublicKey"] = setting.AlipayPublicKey
	common.OptionMap["AlipayMinTopUp"] = strconv.Itoa(setting.AlipayMinTopUp)
	common.OptionMap["AlipaySandbox"] = strconv.FormatBool(setting.AlipaySandbox)
	common.OptionMap["WxpayAppId"] = setting.WxpayAppId
	common.OptionMap["WxpayMchId"] = setting.WxpayMchId
	common.OptionMap["WxpayPrivateKey"] = setting.WxpayPrivateKey
	common.OptionMap["WxpayApiV3Key"] = setting.WxpayApiV3Key
	common.OptionMap["WxpayCertSerial"] = setting.WxpayCertSerial
	common.OptionMap["WxpayPublicKey"] = setting.WxpayPublicKey
	common.OptionMap["WxpayPublicKeyId"] = setting.WxpayPublicKeyId
	common.OptionMap["WxpayMinTopUp"] = strconv.Itoa(setting.WxpayMinTopUp)
	common.OptionMap["TopupGroupRatio"] = common.TopupGroupRatio2JSONString()
	common.OptionMap["Chats"] = setting.Chats2JsonString()
	// MiniMax Design 客户端的模型目录。管理员改这里，客户端重启后生效。
	common.OptionMap["HiloCatalog"] = setting.HiloCatalog2JsonString()
	common.OptionMap["AutoGroups"] = setting.AutoGroups2JsonString()
	common.OptionMap["DefaultUseAutoGroup"] = strconv.FormatBool(setting.DefaultUseAutoGroup)
	common.OptionMap["PayMethods"] = operation_setting.PayMethods2JsonString()
	common.OptionMap["GitHubClientId"] = ""
	common.OptionMap["GitHubClientSecret"] = ""
	common.OptionMap["TelegramBotToken"] = ""
	common.OptionMap["TelegramBotName"] = ""
	common.OptionMap["WeChatServerAddress"] = ""
	common.OptionMap["WeChatServerToken"] = ""
	common.OptionMap["WeChatAccountQRCodeImageURL"] = ""
	common.OptionMap["TurnstileSiteKey"] = ""
	common.OptionMap["TurnstileSecretKey"] = ""
	common.OptionMap["QuotaForInviter"] = strconv.Itoa(common.QuotaForInviter)
	common.OptionMap["QuotaForInvitee"] = strconv.Itoa(common.QuotaForInvitee)
	common.OptionMap["QuotaRemindThreshold"] = strconv.Itoa(common.QuotaRemindThreshold)
	common.OptionMap["QuotaRemindEnabled"] = strconv.FormatBool(common.QuotaRemindEnabled)
	common.OptionMap["PlaygroundPipelineServerSide"] = strconv.FormatBool(common.PlaygroundPipelineServerSide)
	common.OptionMap["PreConsumedQuota"] = strconv.Itoa(common.PreConsumedQuota)
	common.OptionMap["ModelRequestRateLimitCount"] = strconv.Itoa(setting.ModelRequestRateLimitCount)
	common.OptionMap["ModelRequestRateLimitDurationMinutes"] = strconv.Itoa(setting.ModelRequestRateLimitDurationMinutes)
	common.OptionMap["ModelRequestRateLimitSuccessCount"] = strconv.Itoa(setting.ModelRequestRateLimitSuccessCount)
	common.OptionMap["ModelRequestRateLimitGroup"] = setting.ModelRequestRateLimitGroup2JSONString()
	common.OptionMap["ModelRatio"] = ratio_setting.ModelRatio2JSONString()
	common.OptionMap["ModelSourceRate"] = billing_setting.ModelSourceRate2JSONString()
	common.OptionMap["ModelPriceCurrency"] = "{}"
	common.OptionMap["ModelPrice"] = ratio_setting.ModelPrice2JSONString()
	common.OptionMap["CacheRatio"] = ratio_setting.CacheRatio2JSONString()
	common.OptionMap["CreateCacheRatio"] = ratio_setting.CreateCacheRatio2JSONString()
	common.OptionMap["GroupRatio"] = ratio_setting.GroupRatio2JSONString()
	common.OptionMap["GroupGroupRatio"] = ratio_setting.GroupGroupRatio2JSONString()
	common.OptionMap["GroupModelRatio"] = ratio_setting.GroupModelRatio2JSONString()
	common.OptionMap["UserGroupModelRatio"] = ratio_setting.UserGroupModelRatio2JSONString()
	common.OptionMap["GroupTimeRatio"] = ratio_setting.GroupTimeRatio2JSONString()
	common.OptionMap["UserUsableGroups"] = setting.UserUsableGroups2JSONString()
	common.OptionMap["GroupEnabled"] = setting.GroupEnabled2JSONString()
	common.OptionMap["GroupDescription"] = setting.GroupDescriptions2JSONString()
	common.OptionMap["CompletionRatio"] = ratio_setting.CompletionRatio2JSONString()
	common.OptionMap["ImageRatio"] = ratio_setting.ImageRatio2JSONString()
	common.OptionMap["AudioRatio"] = ratio_setting.AudioRatio2JSONString()
	common.OptionMap["AudioCompletionRatio"] = ratio_setting.AudioCompletionRatio2JSONString()
	common.OptionMap["VideoPricingConfig"] = ratio_setting.VideoPricing2JSONString()
	// 聚合(编排)模型的出厂配置:两条视频流水线(帧族 / 参考族),都不带提示词增强段。
	// 为什么是这两条、增强段为什么出厂关闭,见 common.DefaultAggregateModelConfig 的注释。
	// 管理员保存过之后以库里的为准。
	common.OptionMap["AggregateModelConfig"] = common.DefaultAggregateModelConfig
	common.OptionMap["TopUpLink"] = common.TopUpLink
	//common.OptionMap["ChatLink"] = common.ChatLink
	//common.OptionMap["ChatLink2"] = common.ChatLink2
	common.OptionMap["RetryTimes"] = strconv.Itoa(common.RetryTimes)
	common.OptionMap["KYCEnabled"] = strconv.FormatBool(common.KYCEnabled)
	common.OptionMap["KYCMaxSubmitCount"] = strconv.Itoa(common.KYCMaxSubmitCount)
	common.OptionMap["EnterpriseMaxSubmitCount"] = strconv.Itoa(common.EnterpriseMaxSubmitCount)
	common.OptionMap["ReconcileUploadMaxFileBytes"] = strconv.FormatInt(common.ReconcileUploadMaxFileBytes, 10)
	common.OptionMap["ReconcileUploadMaxLogRangeDays"] = strconv.Itoa(common.ReconcileUploadMaxLogRangeDays)
	common.OptionMap["ReconcileDriftOkPct"] = strconv.FormatFloat(common.ReconcileDriftOkPct, 'f', -1, 64)
	common.OptionMap["ReconcileDriftWarnPct"] = strconv.FormatFloat(common.ReconcileDriftWarnPct, 'f', -1, 64)
	common.OptionMap["ReconcileMaxBuckets"] = strconv.Itoa(common.ReconcileMaxBuckets)
	common.OptionMap["DataExportInterval"] = strconv.Itoa(common.DataExportInterval)
	common.OptionMap["DataExportDefaultTime"] = common.DataExportDefaultTime
	common.OptionMap["DefaultCollapseSidebar"] = strconv.FormatBool(common.DefaultCollapseSidebar)
	common.OptionMap["MjNotifyEnabled"] = strconv.FormatBool(setting.MjNotifyEnabled)
	common.OptionMap["MjAccountFilterEnabled"] = strconv.FormatBool(setting.MjAccountFilterEnabled)
	common.OptionMap["MjModeClearEnabled"] = strconv.FormatBool(setting.MjModeClearEnabled)
	common.OptionMap["MjForwardUrlEnabled"] = strconv.FormatBool(setting.MjForwardUrlEnabled)
	common.OptionMap["MjActionCheckSuccessEnabled"] = strconv.FormatBool(setting.MjActionCheckSuccessEnabled)
	common.OptionMap["CheckSensitiveEnabled"] = strconv.FormatBool(setting.CheckSensitiveEnabled)
	common.OptionMap["DemoSiteEnabled"] = strconv.FormatBool(operation_setting.DemoSiteEnabled)
	common.OptionMap["SelfUseModeEnabled"] = strconv.FormatBool(operation_setting.SelfUseModeEnabled)
	common.OptionMap["ModelRequestRateLimitEnabled"] = strconv.FormatBool(setting.ModelRequestRateLimitEnabled)
	common.OptionMap["CheckSensitiveOnPromptEnabled"] = strconv.FormatBool(setting.CheckSensitiveOnPromptEnabled)
	common.OptionMap["StopOnSensitiveEnabled"] = strconv.FormatBool(setting.StopOnSensitiveEnabled)
	common.OptionMap["SensitiveWords"] = setting.SensitiveWordsToString()
	common.OptionMap["SensitiveRefusalText"] = setting.SensitiveRefusalText
	common.OptionMap["StreamCacheQueueLength"] = strconv.Itoa(setting.StreamCacheQueueLength)
	common.OptionMap["AutomaticDisableKeywords"] = operation_setting.AutomaticDisableKeywordsToString()
	common.OptionMap["AutomaticDisableStatusCodes"] = operation_setting.AutomaticDisableStatusCodesToString()
	common.OptionMap["AutomaticRetryStatusCodes"] = operation_setting.AutomaticRetryStatusCodesToString()

	// 自动添加所有注册的模型配置
	modelConfigs := config.GlobalConfig.ExportAllConfigs()
	for k, v := range modelConfigs {
		if !IsFixedQuotaDisplayOption(k) {
			common.OptionMap[k] = v
		}
	}

	optionDefaults = maps.Clone(common.OptionMap)
	common.OptionMapRWMutex.Unlock()
	loadOptionsFromDatabase(true)
}

var legacyQuotaDisplayWarningLogged atomic.Bool

func loadOptionsFromDatabase(startup bool) {
	pricingWriteMu.Lock()
	defer pricingWriteMu.Unlock()
	options, _ := AllOption()
	pricingApplyMu.Lock()
	defer pricingApplyMu.Unlock()
	for _, option := range options {
		if startup && option.Key == "general_setting.quota_display_type" && option.Value != operation_setting.QuotaDisplayTypeCNY &&
			legacyQuotaDisplayWarningLogged.CompareAndSwap(false, true) {
			common.SysLog(fmt.Sprintf("WARNING: ignoring legacy general_setting.quota_display_type=%q; quota display is fixed to CNY", option.Value))
		}
		if option.Key == pricingWriteLockKey || option.Key == legacyModelSourceRateKey || isRetiredOption(option.Key) || isRetiredFXOption(option.Key) || option.Key == legacySiteFXBackupKey || IsFixedQuotaDisplayOption(option.Key) {
			continue
		}
		// 启动首次加载时 OptionMap 只是预填的占位值，不能据此断定运行时配置已生效：
		// 例如 ServerAddress 的运行时默认值非空，而占位值是空串。必须按数据库重放一次。
		// 之后的兜底重放每 60 秒跑一遍，绝大多数配置都没变；未变化时连 updateOptionMap
		// 都不要进入，否则会原地改写包级配置结构体，与无锁读取的热路径形成数据竞争。
		common.OptionMapRWMutex.RLock()
		current, known := common.OptionMap[option.Key]
		common.OptionMapRWMutex.RUnlock()
		if !startup && known && common.Interface2String(current) == option.Value {
			continue
		}
		err := updateOptionMap(option.Key, option.Value)
		if err != nil {
			common.SysLog("failed to update option map: " + err.Error())
		}
	}
	if OptionsReloadHook != nil {
		OptionsReloadHook()
	}
}

// SyncOptions 周期性全量重放 options 表，让多副本最终一致。
//
// 配了 Redis 时**跨副本通常 1～2 秒**就经 `cache_version:*` 生效（见 model/cache_version.go），
// 这个 60 秒轮询是兜底：Redis 故障、版本号 INCR 失败、启动窗口等情况才会用到它。
func SyncOptions(frequency int) {
	if frequency <= 0 {
		return
	}
	for {
		time.Sleep(time.Duration(frequency) * time.Second)
		syncOptionsOnce()
	}
}

func syncOptionsOnce() {
	common.SysLog("syncing options from database")
	loadOptionsFromDatabase(false)
	// 与版本 watcher 的 options 重载保持一致：Redis 关闭时靠这里的 60 秒兜底，
	// 不能只重放 OptionMap 而让本副本的定价缓存继续等自己的 TTL。
	InvalidatePricingCache()
}

// OptionsReloadHook 在 options 从数据库全量重放完成后调用（不用于单键 UpdateOption）。
// 依赖配置重放的进程内派生运行态可通过 init 注入；实现方必须自行比较指纹，
// 避免 60 秒兜底重放反复清理状态。
var OptionsReloadHook func()

// OptionValuesFromDatabase 返回一份「以数据库为准」的配置快照。
//
// # 为什么设置页不能读本副本内存里的那份
//
// 多副本部署下（现网是 1 master + 3 slave 挂在同一个 Service 后面），保存只更新了
// 处理这次 PUT 的**那一个**副本的内存；其余副本要等 SyncOptions 的下一拍
// （`SYNC_FREQUENCY`，默认 60 秒）才会从库里刷到新值。而 `GET /api/option/`
// 返回的正是内存里的值，于是：保存成功 → 刷新设置页 → 请求落到别的副本 →
// 显示旧值。表现就是「保存完过一会儿刷新又还原了」，而库里的值其实一直是对的。
//
// 这个接口是 root 专用、低频（打开设置页才读一次），代价只是多一条
// `SELECT key, value FROM options`。
//
// **只覆盖内存里已经有的键，不引入库里的孤儿行。** `common.OptionMap` 的键集
// 是这一版代码认的配置面；库里可能还留着旧版本写过、这个版本已经不认的键，
// 把它们塞进响应只会让设置页多出几个没人认识的字段。
func OptionValuesFromDatabase() map[string]string {
	values := make(map[string]string)
	common.OptionMapRWMutex.RLock()
	for k, v := range common.OptionMap {
		values[k] = common.Interface2String(v)
	}
	common.OptionMapRWMutex.RUnlock()

	options, err := AllOption()
	if err != nil {
		// 读不到库就退回内存那份，至少设置页还能打开；下一次刷新会重试。
		common.SysLog("failed to load option values from database: " + err.Error())
		return values
	}
	for _, option := range options {
		if _, known := values[option.Key]; known {
			values[option.Key] = option.Value
		}
	}
	return values
}

func UpdateOption(key string, value string) error {
	return updateOption(key, value, nil)
}

// UpdateOptionWithAudit 与 UpdateOption 行为一致，并在成功写入时记录管理员操作审计。
// 审计日志与配置写入在 LOG_DB == DB 时同一事务提交，否则按现有 OptionAudit 模式提交后补记。
func UpdateOptionWithAudit(key string, value string, audit *OptionAudit) error {
	return updateOption(key, value, audit)
}

func updateOption(key string, value string, audit *OptionAudit) error {
	if IsFixedQuotaDisplayOption(key) {
		return fmt.Errorf("额度展示固定为人民币，配置 %s 不可修改", key)
	}
	if isRetiredOption(key) {
		return fmt.Errorf("配置 %s 已停用", key)
	}
	if isRetiredFXOption(key) || key == legacySiteFXBackupKey {
		return fmt.Errorf("配置 %s 不可修改，请使用全局模型源汇率", key)
	}
	if key == "points_setting.register_rewards" {
		if err := operation_setting.CheckRegisterPointsRewards(value); err != nil {
			return err
		}
	}
	var auditLog *Log
	// Save to database first
	// 新键首次保存时 FirstOrCreate 与 Save 必须同事务：Save 失败要回滚掉刚插入的
	// 空值行，否则其他副本后续重放会把空配置当成真实值。写库失败必须报出去，
	// 不能更新内存并回 success；报错后 updateOptionMap 不执行，内存与库保持一致。
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if audit != nil {
			before, err := getOptionValues(tx, []string{key})
			if err != nil {
				return err
			}
			common.OptionMapRWMutex.RLock()
			if _, persisted := before[key]; !persisted {
				if defaultValue, ok := optionDefaults[key]; ok {
					before[key] = defaultValue
				} else if current, ok := common.OptionMap[key]; ok {
					before[key] = common.Interface2String(current)
				}
			}
			common.OptionMapRWMutex.RUnlock()
			auditLog, err = audit.log(before, map[string]string{key: value})
			if err != nil {
				return err
			}
		}
		option := Option{Key: key}
		if err := tx.FirstOrCreate(&option, Option{Key: key}).Error; err != nil {
			return err
		}
		option.Value = value
		if err := tx.Save(&option).Error; err != nil {
			return err
		}
		if auditLog != nil && LOG_DB == DB {
			return tx.Create(auditLog).Error
		}
		return nil
	}); err != nil {
		return err
	}
	if auditLog != nil && LOG_DB != DB {
		if LOG_DB == nil {
			common.SysError("配置已提交，但审计日志库未初始化")
		} else if err := LOG_DB.Create(auditLog).Error; err != nil {
			common.SysError("配置已提交，但审计写入失败: " + err.Error())
		}
	}
	// 库已写入：即使下面的内存应用失败，其他副本也必须能感知到这次改动。
	err := updateOptionMap(key, value)
	// 图片/视频模型配置里声明的「能力」会作为标签在模型广场展示；视频计费矩阵本身
	// 也直接进定价页。保存后失效本副本定价缓存，避免只在处理请求的副本上滞后。
	if err == nil && invalidatesMediaPricingCache(key) {
		InvalidatePricingCache()
	}
	NotifyCacheChanged(CacheDomainOptions)
	return err
}

// GetOptionValueFromDatabase 读取单个配置项的持久化值；不存在时 ok=false。
func GetOptionValueFromDatabase(key string) (value string, ok bool, err error) {
	values, err := getOptionValues(DB, []string{key})
	if err != nil {
		return "", false, err
	}
	value, ok = values[key]
	return value, ok, nil
}

// invalidatesMediaPricingCache 报告该配置键是否影响 /api/pricing 的媒体能力或视频计费矩阵。
// 统一放在 UpdateOption 出口，避免各控制器保存路径各自维护一份失效清单。
func invalidatesMediaPricingCache(key string) bool {
	switch key {
	case "ImageModelSizeConfig", "VideoModelConfig", "AudioModelConfig", "MusicModelConfig",
		"VideoPricingConfig":
		return true
	default:
		return false
	}
}

// UpdateOptions 在一个事务里写入多个 option，然后逐个应用到内存。
//
// 为什么需要：计费编辑器一次保存会同时改「计费模式 / 表达式 / 源货币汇率 / 六个价格表」，
// 这些值之间有依赖（表达式引用 fx 就必须有汇率；模式切到 tiered_expr 就必须有表达式）。
// 逐个 PUT 时任何一步失败都会留下半套配置，而"模式=表达式计费但没有表达式"会让整个
// 模型之后所有请求直接报错。这里保证要么全写、要么全不写。
func UpdateOptions(options map[string]string, stateKeys []string, validate func(map[string]string) error) error {
	return UpdateOptionsWithAudit(options, stateKeys, validate, nil, nil)
}

func UpdateOptionsWithAudit(options map[string]string, stateKeys []string, validate func(map[string]string) error, validateChange func(before, after map[string]string) error, audit *OptionAudit) error {
	if len(options) == 0 {
		return nil
	}
	keys := make([]string, 0, len(options))
	for key := range options {
		keys = append(keys, key)
	}
	sort.Strings(keys) // 固定顺序，便于排查与测试
	// **提交前**把每个 key 都解析一遍：真正应用发生在 commit 之后，若那时才报错，
	// 库里已经写进去了（返回 500 但数据生效，是最难排查的一类）。这里先失败先返回。
	values := make(map[string]string, len(options))
	for _, key := range keys {
		if err := ValidateOptionValueForBatch(key, options[key]); err != nil {
			return &OptionValidationError{err}
		}
		value := options[key]
		switch key {
		case "billing_setting.billing_mode", "billing_setting.billing_expr":
			if strings.TrimSpace(value) == "" {
				value = "{}"
			}
		}
		values[key] = value
	}

	pricingWriteMu.Lock()
	defer pricingWriteMu.Unlock()
	var final map[string]string
	var auditLog *Log
	err := DB.Transaction(func(tx *gorm.DB) error {
		// A write to one shared row comes first: it takes the row lock on
		// PostgreSQL/MySQL and the writer lock before any read on SQLite.
		lock := Option{Key: pricingWriteLockKey}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value"}),
		}).Create(&lock).Error; err != nil {
			return err
		}
		var err error
		final, err = getOptionValues(tx, stateKeys)
		if err != nil {
			return err
		}
		beforeState := final
		if validateChange != nil {
			final = maps.Clone(beforeState)
		}
		for key, value := range values {
			final[key] = value
		}
		if err := validate(final); err != nil {
			return &OptionValidationError{err}
		}
		if validateChange != nil {
			if err := validateChange(beforeState, final); err != nil {
				return &OptionValidationError{err}
			}
		}
		if audit != nil {
			before, err := getOptionValues(tx, keys)
			if err != nil {
				return err
			}
			common.OptionMapRWMutex.RLock()
			for _, key := range keys {
				if _, persisted := before[key]; !persisted {
					if value, ok := optionDefaults[key]; ok {
						before[key] = value
					}
				}
			}
			common.OptionMapRWMutex.RUnlock()
			auditLog, err = audit.log(before, values)
			if err != nil {
				return err
			}
		}
		for _, key := range keys {
			option := Option{Key: key}
			if err := tx.FirstOrCreate(&option, Option{Key: key}).Error; err != nil {
				return err
			}
			option.Value = values[key]
			if err := tx.Save(&option).Error; err != nil {
				return err
			}
		}
		if auditLog != nil && LOG_DB == DB {
			return tx.Create(auditLog).Error
		}
		return nil
	})
	if err != nil {
		return err
	}
	// 库已提交：后面的内存应用失败、审计写入失败都不影响"其他副本必须重建"这件事，
	// 所以用 defer 覆盖本函数的所有返回分支。
	defer NotifyCacheChanged(CacheDomainOptions)
	if auditLog != nil && LOG_DB != DB {
		if LOG_DB == nil {
			common.SysError("定价配置已提交，但审计日志库未初始化")
		} else if err := LOG_DB.Create(auditLog).Error; err != nil {
			common.SysError("定价配置已提交，但审计写入失败: " + err.Error())
		}
	}
	// 落库成功后逐个应用到内存；复用 updateOptionMap（它只做内存，不写库）。
	for _, key := range stateKeys {
		if _, submitted := values[key]; !submitted {
			if value, exists := final[key]; exists {
				if (key == "billing_setting.billing_mode" || key == "billing_setting.billing_expr") && strings.TrimSpace(value) == "" {
					value = "{}"
				}
				values[key] = value
				keys = append(keys, key)
			}
		}
	}
	pricingApplyMu.Lock()
	defer pricingApplyMu.Unlock()
	for _, key := range pricingOptionApplyOrder(keys) {
		if applyErr := updateOptionMap(key, values[key]); applyErr != nil {
			common.SysLog("failed to apply option to memory: " + key + ": " + applyErr.Error())
			return applyErr
		}
	}
	return nil
}

func pricingOptionApplyOrder(keys []string) []string {
	const mode = "billing_setting.billing_mode"
	if i := slices.Index(keys, mode); i >= 0 {
		// 切换计费模式前，先应用表达式、汇率等依赖。
		copy(keys[i:], keys[i+1:])
		keys[len(keys)-1] = mode
	}
	return keys
}

type OptionValidationError struct{ error }

func (e *OptionValidationError) Unwrap() error { return e.error }

// ValidateOptionValueForBatch 只解析/校验批量保存允许的 key，不写库也不动内存。
func ValidateOptionValueForBatch(key, value string) error {
	if IsFixedQuotaDisplayOption(key) {
		return fmt.Errorf("额度展示固定为人民币，配置 %s 不可修改", key)
	}
	if isRetiredOption(key) {
		return fmt.Errorf("配置 %s 已停用", key)
	}
	if isRetiredFXOption(key) || key == legacySiteFXBackupKey {
		return fmt.Errorf("配置 %s 不可修改，请使用全局模型源汇率", key)
	}
	trimmed := strings.TrimSpace(value)
	switch key {
	case "ModelPrice", "ModelRatio", "CompletionRatio", "CacheRatio",
		"CreateCacheRatio", "ImageRatio", "AudioRatio", "AudioCompletionRatio":
		if trimmed == "" || trimmed == "null" {
			return nil
		}
		parsed := map[string]float64{}
		if err := common.UnmarshalJsonStr(value, &parsed); err != nil {
			return fmt.Errorf("%s 不是合法的 JSON 数值表: %w", key, err)
		}
		return nil
	case "ModelSourceRate":
		_, err := billing_setting.ParseGlobalModelSourceRate(value)
		return err
	case "ModelPriceCurrency":
		_, err := billing_setting.ParseModelPriceCurrencies(value)
		return err
	case "tool_price_setting.currencies":
		_, err := operation_setting.ParseToolPriceCurrencies(value)
		return err
	case "billing_setting.billing_mode", "billing_setting.billing_expr":
		if trimmed == "" || trimmed == "null" {
			return nil
		}
		parsed := map[string]string{}
		if err := common.UnmarshalJsonStr(value, &parsed); err != nil {
			return fmt.Errorf("%s 不是合法的 JSON 字符串表: %w", key, err)
		}
		return nil
	case "VideoPricingConfig":
		return ratio_setting.CheckVideoPricingByJSONString(value)
	case "GroupTimeRatio":
		return ratio_setting.CheckGroupTimeRatio(value)
	default:
		return validateGroupOrToolOption(key, value)
	}
}

func getOptionValues(tx *gorm.DB, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	if len(keys) == 0 {
		return out, nil
	}
	rows := make([]Option, 0, len(keys))
	if err := tx.Find(&rows, keys).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.Key] = row.Value
	}
	return out, nil
}

func updateOptionMap(key string, value string) (err error) {
	common.OptionMapRWMutex.Lock()
	defer common.OptionMapRWMutex.Unlock()
	if common.OptionMap == nil {
		common.OptionMap = make(map[string]string)
	}
	common.OptionMap[key] = value

	// 检查是否是模型配置 - 使用更规范的方式处理
	if handleConfigUpdate(key, value) {
		return nil // 已由配置系统处理
	}

	// 处理传统配置项...
	if strings.HasSuffix(key, "Permission") {
		intValue, _ := strconv.Atoi(value)
		switch key {
		case "FileUploadPermission":
			common.FileUploadPermission = intValue
		case "FileDownloadPermission":
			common.FileDownloadPermission = intValue
		case "ImageUploadPermission":
			common.ImageUploadPermission = intValue
		case "ImageDownloadPermission":
			common.ImageDownloadPermission = intValue
		}
	}
	if strings.HasSuffix(key, "Enabled") || key == "DefaultCollapseSidebar" || key == "DefaultUseAutoGroup" || key == "SMTPForceAuthLogin" {
		boolValue := value == "true"
		switch key {
		case "PasswordRegisterEnabled":
			common.PasswordRegisterEnabled = boolValue
		case "PasswordLoginEnabled":
			common.PasswordLoginEnabled = boolValue
		case "EmailVerificationEnabled":
			common.EmailVerificationEnabled = boolValue
		case "GitHubOAuthEnabled":
			common.GitHubOAuthEnabled = boolValue
		case "LinuxDOOAuthEnabled":
			common.LinuxDOOAuthEnabled = boolValue
		case "WeChatAuthEnabled":
			common.WeChatAuthEnabled = boolValue
		case "TelegramOAuthEnabled":
			common.TelegramOAuthEnabled = boolValue
		case "TurnstileCheckEnabled":
			common.TurnstileCheckEnabled = boolValue
		case "RegisterEnabled":
			common.RegisterEnabled = boolValue
		case "EmailDomainRestrictionEnabled":
			common.EmailDomainRestrictionEnabled = boolValue
		case "EmailAliasRestrictionEnabled":
			common.EmailAliasRestrictionEnabled = boolValue
		case "AutomaticDisableChannelEnabled":
			common.AutomaticDisableChannelEnabled = boolValue
		case "AutomaticEnableChannelEnabled":
			common.AutomaticEnableChannelEnabled = boolValue
		case "QuotaRemindEnabled":
			common.QuotaRemindEnabled = boolValue
		case "PlaygroundPipelineServerSide":
			common.PlaygroundPipelineServerSide = boolValue
		case "LogConsumeEnabled":
			common.LogConsumeEnabled = boolValue
		case "DisplayTokenStatEnabled":
			common.DisplayTokenStatEnabled = boolValue
		case "DrawingEnabled":
			common.DrawingEnabled = boolValue
		case "TaskEnabled":
			common.TaskEnabled = boolValue
		case "DataExportEnabled":
			common.DataExportEnabled = boolValue
		case "DefaultCollapseSidebar":
			common.DefaultCollapseSidebar = boolValue
		case "MjNotifyEnabled":
			setting.MjNotifyEnabled = boolValue
		case "MjAccountFilterEnabled":
			setting.MjAccountFilterEnabled = boolValue
		case "MjModeClearEnabled":
			setting.MjModeClearEnabled = boolValue
		case "MjForwardUrlEnabled":
			setting.MjForwardUrlEnabled = boolValue
		case "MjActionCheckSuccessEnabled":
			setting.MjActionCheckSuccessEnabled = boolValue
		case "CheckSensitiveEnabled":
			setting.CheckSensitiveEnabled = boolValue
		case "DemoSiteEnabled":
			operation_setting.DemoSiteEnabled = boolValue
		case "SelfUseModeEnabled":
			operation_setting.SelfUseModeEnabled = boolValue
		case "CheckSensitiveOnPromptEnabled":
			setting.CheckSensitiveOnPromptEnabled = boolValue
		case "ModelRequestRateLimitEnabled":
			setting.ModelRequestRateLimitEnabled = boolValue
		case "StopOnSensitiveEnabled":
			setting.StopOnSensitiveEnabled = boolValue
		case "SMTPSSLEnabled":
			common.SMTPSSLEnabled = boolValue
		case "SMTPForceAuthLogin":
			common.SMTPForceAuthLogin = boolValue
		case "WorkerAllowHttpImageRequestEnabled":
			system_setting.WorkerAllowHttpImageRequestEnabled = boolValue
		case "DefaultUseAutoGroup":
			setting.DefaultUseAutoGroup = boolValue
		case "KYCEnabled":
			common.KYCEnabled = boolValue
		}
	}
	switch key {
	case "EmailDomainWhitelist":
		common.EmailDomainWhitelist = strings.Split(value, ",")
	case "SMTPServer":
		common.SMTPServer = value
	case "SMTPPort":
		intValue, _ := strconv.Atoi(value)
		common.SMTPPort = intValue
	case "SMTPAccount":
		common.SMTPAccount = value
	case "SMTPFrom":
		common.SMTPFrom = value
	case "SMTPToken":
		common.SMTPToken = value
	case "ServerAddress":
		system_setting.ServerAddress = value
	case "WorkerUrl":
		system_setting.WorkerUrl = value
	case "OutboundUserAgent":
		system_setting.SetOutboundUserAgent(strings.TrimSpace(value))
	case "WorkerValidKey":
		system_setting.WorkerValidKey = value
	case "PayAddress":
		operation_setting.PayAddress = value
	case "Chats":
		err = setting.UpdateChatsByJsonString(value)
	case "HiloCatalog":
		err = setting.UpdateHiloCatalogByJsonString(value)
	case "AutoGroups":
		err = setting.UpdateAutoGroupsByJsonString(value)
	case "CustomCallbackAddress":
		operation_setting.CustomCallbackAddress = value
	case "EpayId":
		operation_setting.EpayId = value
	case "EpayKey":
		operation_setting.EpayKey = value
	case "Price":
		operation_setting.Price, _ = strconv.ParseFloat(value, 64)
	case "MinTopUp":
		operation_setting.MinTopUp, _ = strconv.Atoi(value)
	case "StripeApiSecret":
		setting.StripeApiSecret = value
	case "StripeWebhookSecret":
		setting.StripeWebhookSecret = value
	case "StripePriceId":
		setting.StripePriceId = value
	case "StripeUnitPrice":
		setting.StripeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "StripeMinTopUp":
		setting.StripeMinTopUp, _ = strconv.Atoi(value)
	case "StripePromotionCodesEnabled":
		setting.StripePromotionCodesEnabled = value == "true"
	case "CreemApiKey":
		setting.CreemApiKey = value
	case "CreemProducts":
		setting.CreemProducts = value
	case "CreemTestMode":
		setting.CreemTestMode = value == "true"
	case "CreemWebhookSecret":
		setting.CreemWebhookSecret = value
	case "WaffoEnabled":
		setting.WaffoEnabled = value == "true"
	case "WaffoApiKey":
		setting.WaffoApiKey = value
	case "WaffoPrivateKey":
		setting.WaffoPrivateKey = value
	case "WaffoPublicCert":
		setting.WaffoPublicCert = value
	case "WaffoSandboxPublicCert":
		setting.WaffoSandboxPublicCert = value
	case "WaffoSandboxApiKey":
		setting.WaffoSandboxApiKey = value
	case "WaffoSandboxPrivateKey":
		setting.WaffoSandboxPrivateKey = value
	case "WaffoSandbox":
		setting.WaffoSandbox = value == "true"
	case "WaffoMerchantId":
		setting.WaffoMerchantId = value
	case "WaffoNotifyUrl":
		setting.WaffoNotifyUrl = value
	case "WaffoReturnUrl":
		setting.WaffoReturnUrl = value
	case "WaffoSubscriptionReturnUrl":
		setting.WaffoSubscriptionReturnUrl = value
	case "WaffoCurrency":
		setting.WaffoCurrency = value
	case "WaffoUnitPrice":
		setting.WaffoUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoMinTopUp":
		setting.WaffoMinTopUp, _ = strconv.Atoi(value)
	case "WaffoPancakeEnabled":
		setting.WaffoPancakeEnabled = value == "true"
	case "WaffoPancakeSandbox":
		setting.WaffoPancakeSandbox = value == "true"
	case "WaffoPancakeMerchantID":
		setting.WaffoPancakeMerchantID = value
	case "WaffoPancakePrivateKey":
		setting.WaffoPancakePrivateKey = value
	case "WaffoPancakeWebhookPublicKey":
		setting.WaffoPancakeWebhookPublicKey = value
	case "WaffoPancakeWebhookTestKey":
		setting.WaffoPancakeWebhookTestKey = value
	case "WaffoPancakeStoreID":
		setting.WaffoPancakeStoreID = value
	case "WaffoPancakeProductID":
		setting.WaffoPancakeProductID = value
	case "WaffoPancakeReturnURL":
		setting.WaffoPancakeReturnURL = value
	case "WaffoPancakeCurrency":
		setting.WaffoPancakeCurrency = value
	case "WaffoPancakeUnitPrice":
		setting.WaffoPancakeUnitPrice, _ = strconv.ParseFloat(value, 64)
	case "WaffoPancakeMinTopUp":
		setting.WaffoPancakeMinTopUp, _ = strconv.Atoi(value)
	case "AlipayAppId":
		updatePaymentSettingString(&setting.AlipayAppId, value, AlipayClientResetHook)
	case "AlipayPrivateKey":
		updatePaymentSettingString(&setting.AlipayPrivateKey, value, AlipayClientResetHook)
	case "AlipayPublicKey":
		updatePaymentSettingString(&setting.AlipayPublicKey, value, AlipayClientResetHook)
	case "AlipayMinTopUp":
		setting.AlipayMinTopUp, _ = strconv.Atoi(value)
	case "AlipaySandbox":
		sandbox, _ := strconv.ParseBool(value)
		if setting.AlipaySandbox != sandbox {
			setting.AlipaySandbox = sandbox
			if AlipayClientResetHook != nil {
				AlipayClientResetHook()
			}
		}
	case "WxpayAppId":
		updatePaymentSettingString(&setting.WxpayAppId, value, WxpayClientResetHook)
	case "WxpayMchId":
		updatePaymentSettingString(&setting.WxpayMchId, value, WxpayClientResetHook)
	case "WxpayPrivateKey":
		updatePaymentSettingString(&setting.WxpayPrivateKey, value, WxpayClientResetHook)
	case "WxpayApiV3Key":
		updatePaymentSettingString(&setting.WxpayApiV3Key, value, WxpayClientResetHook)
	case "WxpayCertSerial":
		updatePaymentSettingString(&setting.WxpayCertSerial, value, WxpayClientResetHook)
	case "WxpayPublicKey":
		updatePaymentSettingString(&setting.WxpayPublicKey, value, WxpayClientResetHook)
	case "WxpayPublicKeyId":
		updatePaymentSettingString(&setting.WxpayPublicKeyId, value, WxpayClientResetHook)
	case "WxpayMinTopUp":
		setting.WxpayMinTopUp, _ = strconv.Atoi(value)
	case "TopupGroupRatio":
		err = common.UpdateTopupGroupRatioByJSONString(value)
	case "GitHubClientId":
		common.GitHubClientId = value
	case "GitHubClientSecret":
		common.GitHubClientSecret = value
	case "LinuxDOClientId":
		common.LinuxDOClientId = value
	case "LinuxDOClientSecret":
		common.LinuxDOClientSecret = value
	case "LinuxDOMinimumTrustLevel":
		common.LinuxDOMinimumTrustLevel, _ = strconv.Atoi(value)
	case "Footer":
		common.Footer = value
	case "SystemName":
		common.SystemName = value
	case "Logo":
		common.Logo = value
	case "WeChatServerAddress":
		common.WeChatServerAddress = value
	case "WeChatServerToken":
		common.WeChatServerToken = value
	case "WeChatAccountQRCodeImageURL":
		common.WeChatAccountQRCodeImageURL = value
	case "TelegramBotToken":
		common.TelegramBotToken = value
	case "TelegramBotName":
		common.TelegramBotName = value
	case "TurnstileSiteKey":
		common.TurnstileSiteKey = value
	case "TurnstileSecretKey":
		common.TurnstileSecretKey = value
	case "QuotaForInviter":
		common.QuotaForInviter, _ = strconv.Atoi(value)
	case "QuotaForInvitee":
		common.QuotaForInvitee, _ = strconv.Atoi(value)
	case "QuotaRemindThreshold":
		common.QuotaRemindThreshold, _ = strconv.Atoi(value)
	case "PreConsumedQuota":
		common.PreConsumedQuota, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitCount":
		setting.ModelRequestRateLimitCount, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitDurationMinutes":
		setting.ModelRequestRateLimitDurationMinutes, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitSuccessCount":
		setting.ModelRequestRateLimitSuccessCount, _ = strconv.Atoi(value)
	case "ModelRequestRateLimitGroup":
		err = setting.UpdateModelRequestRateLimitGroupByJSONString(value)
	case "KYCMaxSubmitCount":
		common.KYCMaxSubmitCount, _ = strconv.Atoi(value)
	case "EnterpriseMaxSubmitCount":
		common.EnterpriseMaxSubmitCount, _ = strconv.Atoi(value)
	case "ReconcileUploadMaxFileBytes":
		common.ReconcileUploadMaxFileBytes, _ = strconv.ParseInt(value, 10, 64)
	case "ReconcileUploadMaxLogRangeDays":
		common.ReconcileUploadMaxLogRangeDays, _ = strconv.Atoi(value)
	case "ReconcileDriftOkPct":
		common.ReconcileDriftOkPct, _ = strconv.ParseFloat(value, 64)
	case "ReconcileDriftWarnPct":
		common.ReconcileDriftWarnPct, _ = strconv.ParseFloat(value, 64)
	case "ReconcileMaxBuckets":
		common.ReconcileMaxBuckets, _ = strconv.Atoi(value)
	case "RetryTimes":
		common.RetryTimes, _ = strconv.Atoi(value)
	case "DataExportInterval":
		common.DataExportInterval, _ = strconv.Atoi(value)
	case "DataExportDefaultTime":
		common.DataExportDefaultTime = value
	case "ModelSourceRate":
		err = billing_setting.UpdateModelSourceRateByJSONString(value)
		if err == nil {
			InvalidatePricingCache()
		}
	case "ModelPriceCurrency":
		err = billing_setting.UpdateModelPriceCurrencies(value)
		if err == nil {
			InvalidatePricingCache()
		}
	case "ModelRatio":
		err = ratio_setting.UpdateModelRatioByJSONString(value)
	case "GroupRatio":
		err = ratio_setting.UpdateGroupRatioByJSONString(value)
	case "GroupGroupRatio":
		err = ratio_setting.UpdateGroupGroupRatioByJSONString(value)
	case "GroupModelRatio":
		err = ratio_setting.UpdateGroupModelRatioByJSONString(value)
	case "UserGroupModelRatio":
		err = ratio_setting.UpdateUserGroupModelRatioByJSONString(value)
	case "GroupTimeRatio":
		err = ratio_setting.UpdateGroupTimeRatioByJSONString(value)
	case "UserUsableGroups":
		err = setting.UpdateUserUsableGroupsByJSONString(value)
	case "GroupEnabled":
		err = setting.UpdateGroupEnabledByJSONString(value)
	case "GroupDescription":
		err = setting.UpdateGroupDescriptionsByJSONString(value)
	case "CompletionRatio":
		err = ratio_setting.UpdateCompletionRatioByJSONString(value)
	case "ModelPrice":
		err = ratio_setting.UpdateModelPriceByJSONString(value)
	case "CacheRatio":
		err = ratio_setting.UpdateCacheRatioByJSONString(value)
	case "CreateCacheRatio":
		err = ratio_setting.UpdateCreateCacheRatioByJSONString(value)
	case "ImageRatio":
		err = ratio_setting.UpdateImageRatioByJSONString(value)
	case "AudioRatio":
		err = ratio_setting.UpdateAudioRatioByJSONString(value)
	case "AudioCompletionRatio":
		err = ratio_setting.UpdateAudioCompletionRatioByJSONString(value)
	case "VideoPricingConfig":
		err = ratio_setting.UpdateVideoPricingByJSONString(value)
	case "TopUpLink":
		common.TopUpLink = value
	//case "ChatLink":
	//	common.ChatLink = value
	//case "ChatLink2":
	//	common.ChatLink2 = value
	case "ChannelDisableThreshold":
		common.ChannelDisableThreshold, _ = strconv.ParseFloat(value, 64)
	case "SensitiveWords":
		setting.SensitiveWordsFromString(value)
	case "SensitiveRefusalText":
		setting.SensitiveRefusalText = value
	case "AutomaticDisableKeywords":
		operation_setting.AutomaticDisableKeywordsFromString(value)
	case "AutomaticDisableStatusCodes":
		err = operation_setting.AutomaticDisableStatusCodesFromString(value)
	case "AutomaticRetryStatusCodes":
		err = operation_setting.AutomaticRetryStatusCodesFromString(value)
	case "StreamCacheQueueLength":
		setting.StreamCacheQueueLength, _ = strconv.Atoi(value)
	case "PayMethods":
		err = operation_setting.UpdatePayMethodsByJsonString(value)
	case "WaffoPayMethods":
		// WaffoPayMethods is read directly from OptionMap via setting.GetWaffoPayMethods().
		// The value is already stored in OptionMap at the top of this function (line: common.OptionMap[key] = value).
		// No additional in-memory variable to update.
	}
	return err
}

// updatePaymentSettingString 只在配置值真的变化时更新并通知支付客户端重建。
// options 每 60 秒全量重放，值没变也必须跳过，避免反复销毁正在使用的客户端。
func updatePaymentSettingString(target *string, value string, reset func()) {
	if *target == value {
		return
	}
	*target = value
	if reset != nil {
		reset()
	}
}

// handleConfigUpdate 处理分层配置更新，返回是否已处理
func handleConfigUpdate(key, value string) bool {
	parts := strings.SplitN(key, ".", 2)
	if len(parts) != 2 {
		return false // 不是分层配置
	}

	configName := parts[0]
	configKey := parts[1]

	// 更新配置
	configMap := map[string]string{
		configKey: value,
	}
	found, updateErr := config.GlobalConfig.UpdateFromMap(configName, configMap)
	if !found {
		return false // 未注册的配置
	}
	if updateErr != nil {
		common.SysError("failed to update config " + configName + ": " + updateErr.Error())
	}

	// 特定配置的后处理
	if configName == "performance_setting" {
		performance_setting.UpdateAndSync()
	} else if configName == "tool_price_setting" {
		operation_setting.RebuildToolPriceIndex()
	} else if configName == "billing_setting" {
		InvalidatePricingCache()
		ratio_setting.InvalidateExposedDataCache()
	} else if configName == "theme" {
		system_setting.UpdateAndSyncTheme()
	}

	return true // 已处理
}
