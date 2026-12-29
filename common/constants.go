package common

import (
	"crypto/tls"
	//"os"
	//"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
)

var StartTime = time.Now().Unix() // unit: second
var Version = "v0.0.0"            // this hard coding will be replaced automatically when building, no need to manually change
var SystemName = "New API"
var Footer = ""
var Logo = ""
var TopUpLink = ""

var themeValue atomic.Value // stores string; safe for concurrent read/write

func init() {
	themeValue.Store("classic")
}

func GetTheme() string {
	return themeValue.Load().(string)
}

// SetTheme updates the frontend theme atomically.
// Only "classic" is accepted (the default theme has been removed); other values are silently ignored.
func SetTheme(t string) {
	if t == "classic" {
		themeValue.Store(t)
	}
}

// var ChatLink = ""
// var ChatLink2 = ""
// QuotaPerYuan 是「1 元人民币对应的 quota」：1 quota = ¥0.000000001（10⁻⁹ 元）。
//
// 计费路径（倍率、按次、视频矩阵、工具附加费、违规罚金、分段表达式）一律用
// 「人民币金额 × QuotaPerYuan」换算，既不读汇率也不读 QuotaPerUnit ——
// 定价配置本身就是人民币价（¥/百万 tokens、¥/次、¥/千次…）。
const QuotaPerYuan = 1_000_000_000

// QuotaPerMillionTokens 是「¥/百万 tokens」换算成 quota/token 的系数：
// QuotaPerYuan / 10⁶ = 1000，即倍率 1（¥1/百万 tokens）= 1000 quota/token。
const QuotaPerMillionTokens = QuotaPerYuan / 1_000_000

// PriceUnitCNY 是日志 other / 任务 billing_context 里标记「定价字段已是人民币口径」的值。
// 没有这个标记的历史数据按美元口径处理（前端 normalizeLogPricing）。
const PriceUnitCNY = "cny"

// RatioQuotaPerToken 把「¥/百万 tokens」的倍率换成 quota/token。
// 倍率路径统一走这里，不要在各处手写换算系数。
func RatioQuotaPerToken(ratio float64) float64 { return ratio * QuotaPerMillionTokens }

// QuotaPerUnit 是「1 美元对应的 quota」，只用于美元金额 ↔ quota 的换算：
// 美元支付（Stripe / Waffo 等）与 USD 展示模式。
//
// 与汇率之间仍应满足 QuotaPerUnit = 汇率 × QuotaPerYuan；但即使这个约束被破坏，
// 也只会影响美元支付与美元展示，不会影响任何计费结果。
var QuotaPerUnit = 7300 * 1000 * 1000.0 // 1 美元 = 7.3 元 = 7.3×10⁹ quota

var DisplayTokenStatEnabled = true
var DrawingEnabled = true
var TaskEnabled = true
var DataExportEnabled = true
var DataExportInterval = 5         // unit: minute
var DataExportDefaultTime = "hour" // unit: minute
var DefaultCollapseSidebar = false // default value of collapse sidebar

// Any options with "Secret", "Token" in its key won't be return by GetOptions

var SessionSecret = uuid.New().String()
var CryptoSecret = uuid.New().String()

// SessionMaxAgeSeconds 登录会话 cookie 的有效期。
//
// **是「登录后 N 秒」而不是「闲置 N 秒」**:session.Save() 只在登录/OAuth 回调/2FA/
// Passkey/安全验证这些地方调用,普通带鉴权的请求只读不写(见 middleware/auth.go 的
// authHelper),cookie 不会因为在用而续期。所以这个值就是一次登录能连续用多久。
//
// 取 6 天 23 小时(而不是整天):对每天同一时段开工、开工时才登录的人,整 7 天会让上周
// 登录的会话在本周同一时刻恰好还没过期,于是断在当天工作中途;差一小时让过期点落在下次
// 开工前。若是在一周中间或下午登录,过期点自然也会落在 6 天 23 小时后的同一时刻,
// 不保证在非工作时段。鉴权接口每次请求都会回库校验用户状态/角色/分组(见
// middleware/auth.go 的 authHelper 与 TokenOrUserAuth),会话变长不会让权限变更延迟生效;
// 改密码/2FA/Passkey 等安全变更会递增 users.session_version 吊销旧会话。
// 服务端还会以登录时写入的 session.login_at 校验绝对有效期，任意 session.Save()
// （例如 /api/oauth/state）只重签 cookie，不会延长它。
//
// 定义在 common 而不是各自写死:main.go 的 session store 与 router/mobile-router.go 的
// 「桌面版偏好」cookie 必须一致(偏好不该比登录态活得久),分开写迟早会漂。
const SessionMaxAgeSeconds = 7*24*3600 - 3600

// SessionCookieSecure 登录会话与「桌面版偏好」cookie 是否带 Secure 属性(只经 HTTPS 发送)。
// 生产链路是 ELB 终止 TLS → WAF → BMS,浏览器侧始终走 HTTPS,所以默认开启;
// 本地 HTTP 调试或 HTTP e2e 可通过 SESSION_COOKIE_SECURE=false 关闭。
var SessionCookieSecure = true

var OptionMap map[string]string
var OptionMapRWMutex sync.RWMutex

var ItemsPerPage = 10
var MaxRecentItems = 1000

var PasswordLoginEnabled = true
var PasswordRegisterEnabled = true
var EmailVerificationEnabled = false
var GitHubOAuthEnabled = false
var LinuxDOOAuthEnabled = false
var WeChatAuthEnabled = false
var TelegramOAuthEnabled = false
var TurnstileCheckEnabled = false
var RegisterEnabled = true

var EmailDomainRestrictionEnabled = false // 是否启用邮箱域名限制
var EmailAliasRestrictionEnabled = false  // 是否启用邮箱别名限制
var EmailDomainWhitelist = []string{
	"gmail.com",
	"163.com",
	"126.com",
	"qq.com",
	"outlook.com",
	"hotmail.com",
	"icloud.com",
	"yahoo.com",
	"foxmail.com",
}
var EmailLoginAuthServerList = []string{
	"smtp.sendcloud.net",
	"smtp.azurecomm.net",
}

var DebugEnabled bool
var MemoryCacheEnabled bool

var LogConsumeEnabled = true

var TLSInsecureSkipVerify bool
var InsecureTLSConfig = &tls.Config{InsecureSkipVerify: true}

var SMTPServer = ""
var SMTPPort = 587
var SMTPSSLEnabled = false
var SMTPForceAuthLogin = false
var SMTPAccount = ""
var SMTPFrom = ""
var SMTPToken = ""

var GitHubClientId = ""
var GitHubClientSecret = ""
var LinuxDOClientId = ""
var LinuxDOClientSecret = ""
var LinuxDOMinimumTrustLevel = 0

var WeChatServerAddress = ""
var WeChatServerToken = ""
var WeChatAccountQRCodeImageURL = ""

var TurnstileSiteKey = ""
var TurnstileSecretKey = ""

var TelegramBotToken = ""
var TelegramBotName = ""

var QuotaForInviter = 0
var QuotaForInvitee = 0
var ChannelDisableThreshold = 5.0
var AutomaticDisableChannelEnabled = false
var AutomaticEnableChannelEnabled = false
var QuotaRemindThreshold = 1000

// QuotaRemindEnabled 额度提醒总开关（运营可关）。关掉后钱包与订阅两条
// 「额度即将用尽」通知都不再发送；单用户阈值保留，开关打开时才参与判断。
var QuotaRemindEnabled = true

// PlaygroundPipelineServerSide 体验区两段式流水线由**服务端**推进（默认关）。
//
// 关着的时候：浏览器自己提交第二段（超分/配音），关掉页面就停 —— 这是既有行为，
// 一个字节都不变，留作回退开关。
// 开着的时候：客户端在生成段请求里声明 metadata.post_stages，服务端落进任务、由
// 巡检推进，关页面也能跑完。上线顺序是先在内测分组开、观察两天再全量。
var PlaygroundPipelineServerSide = false

var PreConsumedQuota = 500

var RetryTimes = 0

var KYCEnabled = false
var KYCMaxSubmitCount = 5

// EnterpriseMaxSubmitCount caps how many times a user may re-submit an
// enterprise certification on the same active record (anti retry-spam). There
// is no force/enable switch — the enterprise card is always shown.
var EnterpriseMaxSubmitCount = 5

//var RootUserEmail = ""

var IsMasterNode bool

// NodeName 节点名称，从 NODE_NAME 环境变量读取；
// 用于审计日志中标识节点身份，在容器/K8s 部署时比自动探测到的容器内网 IP 更具可读性。
var NodeName = ""

var requestInterval int
var RequestInterval time.Duration

var SyncFrequency int // unit is second

var CacheVersionPollInterval int // unit is second; 0 disables cross-pod cache version polling

var BatchUpdateEnabled = false
var BatchUpdateInterval int

var RelayTimeout int // unit is second

var RelayMaxIdleConns int
var RelayMaxIdleConnsPerHost int

var GeminiSafetySetting string

// https://docs.cohere.com/docs/safety-modes Type; NONE/CONTEXTUAL/STRICT
var CohereSafetySetting string

const (
	RequestIdKey = "X-Oneapi-Request-Id"
)

const (
	RoleGuestUser  = 0
	RoleCommonUser = 1
	RoleAdminUser  = 10
	RoleRootUser   = 100
)

func IsValidateRole(role int) bool {
	return role == RoleGuestUser || role == RoleCommonUser || role == RoleAdminUser || role == RoleRootUser
}

var (
	FileUploadPermission    = RoleGuestUser
	FileDownloadPermission  = RoleGuestUser
	ImageUploadPermission   = RoleGuestUser
	ImageDownloadPermission = RoleGuestUser
)

// All duration's unit is seconds
// Shouldn't larger then RateLimitKeyExpirationDuration
var (
	GlobalApiRateLimitEnable   bool
	GlobalApiRateLimitNum      int
	GlobalApiRateLimitDuration int64

	GlobalWebRateLimitEnable   bool
	GlobalWebRateLimitNum      int
	GlobalWebRateLimitDuration int64

	CriticalRateLimitEnable   bool
	CriticalRateLimitNum            = 20
	CriticalRateLimitDuration int64 = 20 * 60

	UploadRateLimitNum            = 10
	UploadRateLimitDuration int64 = 60

	DownloadRateLimitNum            = 10
	DownloadRateLimitDuration int64 = 60

	// Per-user search rate limit (applies after authentication, keyed by user ID)
	SearchRateLimitEnable         = true
	SearchRateLimitNum            = 10
	SearchRateLimitDuration int64 = 60
)

var RateLimitKeyExpirationDuration = 20 * time.Minute

const (
	UserStatusEnabled  = 1 // don't use 0, 0 is the default value!
	UserStatusDisabled = 2 // also don't use 0
)

const (
	TokenStatusEnabled   = 1 // don't use 0, 0 is the default value!
	TokenStatusDisabled  = 2 // also don't use 0
	TokenStatusExpired   = 3
	TokenStatusExhausted = 4
)

const (
	RedemptionCodeStatusEnabled  = 1 // don't use 0, 0 is the default value!
	RedemptionCodeStatusDisabled = 2 // also don't use 0
	RedemptionCodeStatusUsed     = 3 // also don't use 0
)

const (
	ChannelStatusUnknown          = 0
	ChannelStatusEnabled          = 1 // don't use 0, 0 is the default value!
	ChannelStatusManuallyDisabled = 2 // also don't use 0
	ChannelStatusAutoDisabled     = 3
)

const (
	TopUpStatusPending = "pending"
	TopUpStatusSuccess = "success"
	TopUpStatusFailed  = "failed"
	TopUpStatusExpired = "expired"
)
