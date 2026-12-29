package operation_setting

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// QuotaPerPointAuto 是 QuotaPerPoint 的「自动」取值：按当前 QPU 与汇率实时推算
// （common.DefaultQuotaPerPoint）。写成 0 而不是初始化期常量，是为了让换算率跟随
// 运行时配置变化（单位切换 / 汇率调整）。
const QuotaPerPointAuto = 0.0

// PointsSetting 积分系统配置。积分是独立于 Quota 余额的营销赠送钱包，
// 内部以 quota unit 记账（与 Quota 同单位），1 积分 = 1 分钱（初始值）。
type PointsSetting struct {
	Enabled       bool     `json:"enabled"`         // 积分系统总开关
	RequireKyc    bool     `json:"require_kyc"`     // 未实名用户不得参加积分活动（只卡发放：签到、邀请人赠分；不卡消费）
	QuotaPerPoint float64  `json:"quota_per_point"` // 1 积分对应 quota unit；0 = 自动（1 积分 = 1 分钱，即 QuotaPerYuan / 100）
	EnabledGroups []string `json:"enabled_groups"`  // 允许积分抵扣的分组白名单（空=所有分组只扣余额）
	// EnabledChannels 允许积分抵扣的渠道白名单，空 = 不按渠道限制。
	//
	// 为什么需要它：分组合并成同一个池子（docs §10.2）之后，EnabledGroups 就不再
	// 能区分「这次调用花的是谁的钱」——default 组下既有自建渠道也有外采渠道，一条
	// 分组白名单把两者一起放行，等于拿免费送出的积分去买并行科技的算力。
	//
	// 为什么是渠道而不是模型：积分该不该抵，取决于这次调用走了哪条供应链，那是渠道
	// 的属性。按模型配是用派生属性去近似它，且新上一个自建模型就要记得补一条，
	// 漏了没人知道（swiftvr / seedvr2 的折扣就是这么从上线漏到下线的）。
	//
	// 空 = 不限制：升级当天行为与升级前逐位一致，配置收紧是运营的独立动作。
	EnabledChannels   []int `json:"enabled_channels"`
	KycVerifiedPoints int   `json:"kyc_verified_points"` // 实名通过赠送积分数（本人），0=关闭
	KycInviterPoints  int   `json:"kyc_inviter_points"`  // 被邀请用户实名通过时邀请人赠送积分数，0=关闭
	NewUserPoints     int   `json:"new_user_points"`     // 新用户注册赠送积分数，0=关闭；不受 RequireKyc 约束

	// 有效期（天）。0 一律表示**永不过期**，不做「0 = 继承全局默认」的二义设计。
	// 改配置只影响之后的发放：已发批次的到期时刻在发放那一刻已固化。
	NewUserExpireDays     int `json:"new_user_expire_days"`     // 旧版全局注册赠分有效期（迁移与未配置显式规则时的回退）
	KycVerifiedExpireDays int `json:"kyc_verified_expire_days"` // 实名本人
	KycInviterExpireDays  int `json:"kyc_inviter_expire_days"`  // 邀请人

	// ChannelRewards 渠道积分奖励：按**邀请人**覆盖 NewUserPoints。
	// 用渠道商自己的邀请链接注册的新人拿这里的数，其他人拿 NewUserPoints。
	ChannelRewards []ChannelPointsReward `json:"channel_rewards"`

	// RegisterRewards 按注册方式配置的新用户奖励规则，覆盖 NewUserPoints。
	// 非空时完全取代旧的全局 NewUserPoints / NewUserExpireDays；某方式没有条目即不发放。
	RegisterRewards []RegisterPointsReward `json:"register_rewards"`
}

// 稳定的注册方式键。存进奖励规则里的必须是这些键（custom 用稳定的 provider id），
// 不能使用可变的 URL slug 或展示名。
const (
	RegisterMethodPassword     = "password"
	RegisterMethodGitHub       = "github"
	RegisterMethodDiscord      = "discord"
	RegisterMethodOIDC         = "oidc"
	RegisterMethodLinuxDO      = "linuxdo"
	RegisterMethodWeChat       = "wechat"
	RegisterMethodCustomPrefix = "custom:"
)

// RegisterMethodInfo 内置注册方式的方法键与展示名。
type RegisterMethodInfo struct {
	Method string
	Name   string
}

// 内置注册方式的稳定顺序。Telegram 不在其中：代码里没有 Telegram 新用户创建路径。
var builtinRegisterMethods = []RegisterMethodInfo{
	{Method: RegisterMethodPassword, Name: "邮箱 / 密码注册"},
	{Method: RegisterMethodGitHub, Name: "GitHub"},
	{Method: RegisterMethodDiscord, Name: "Discord"},
	{Method: RegisterMethodOIDC, Name: "OIDC"},
	{Method: RegisterMethodLinuxDO, Name: "LinuxDO"},
	{Method: RegisterMethodWeChat, Name: "微信"},
}

// BuiltinRegisterMethods 返回内置注册方式列表的副本，顺序稳定。
func BuiltinRegisterMethods() []RegisterMethodInfo {
	return append([]RegisterMethodInfo(nil), builtinRegisterMethods...)
}

// RegisterPointsReward 一条按注册方式的奖励规则。
type RegisterPointsReward struct {
	Method     string `json:"method"`
	Enabled    bool   `json:"enabled"`
	Points     int    `json:"points"`
	ExpireDays int    `json:"expire_days"`
}

// IsBuiltinRegisterMethod 判断是否为内置注册方式键。
func IsBuiltinRegisterMethod(method string) bool {
	for _, m := range builtinRegisterMethods {
		if m.Method == method {
			return true
		}
	}
	return false
}

// BuiltinRegisterMethodEnabled 返回内置注册方式自身的入口开关（不含全局 RegisterEnabled）。
func BuiltinRegisterMethodEnabled(method string) bool {
	switch method {
	case RegisterMethodPassword:
		return common.PasswordRegisterEnabled
	case RegisterMethodGitHub:
		return common.GitHubOAuthEnabled
	case RegisterMethodDiscord:
		return system_setting.GetDiscordSettings().Enabled
	case RegisterMethodOIDC:
		return system_setting.GetOIDCSettings().Enabled
	case RegisterMethodLinuxDO:
		return common.LinuxDOOAuthEnabled
	case RegisterMethodWeChat:
		return common.WeChatAuthEnabled
	default:
		return false
	}
}

// BuiltinRegisterMethodOpen 返回内置注册方式当前是否可注册新用户
// （全局注册开关与方式入口开关均开启）。
func BuiltinRegisterMethodOpen(method string) bool {
	return common.RegisterEnabled && BuiltinRegisterMethodEnabled(method)
}

// CustomRegisterMethod 用稳定的 custom OAuth provider id 生成注册方式键。
func CustomRegisterMethod(providerId int) string {
	return fmt.Sprintf("%s%d", RegisterMethodCustomPrefix, providerId)
}

// ParseCustomRegisterMethod 解析 custom:<provider_id>，只接受规范形式且 id 为正整数。
func ParseCustomRegisterMethod(method string) (int, bool) {
	if !strings.HasPrefix(method, RegisterMethodCustomPrefix) {
		return 0, false
	}
	idStr := strings.TrimPrefix(method, RegisterMethodCustomPrefix)
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		return 0, false
	}
	if CustomRegisterMethod(id) != method {
		return 0, false
	}
	return id, true
}

// IsKnownRegisterMethod 判断方法键格式是否为已知注册方式（内置或规范 custom:<id>）。
func IsKnownRegisterMethod(method string) bool {
	if IsBuiltinRegisterMethod(method) {
		return true
	}
	_, ok := ParseCustomRegisterMethod(method)
	return ok
}

// ValidateRegisterPointsReward 校验单条注册方式奖励规则。
func ValidateRegisterPointsReward(rule RegisterPointsReward) error {
	if strings.TrimSpace(rule.Method) == "" {
		return errors.New("注册奖励规则缺少注册方式")
	}
	if !IsKnownRegisterMethod(rule.Method) {
		return fmt.Errorf("未知的注册方式：%s", rule.Method)
	}
	if rule.Points < 0 {
		return fmt.Errorf("注册方式 %s 的奖励积分不能为负", rule.Method)
	}
	if rule.Enabled && rule.Points <= 0 {
		return fmt.Errorf("注册方式 %s 启用奖励时积分必须大于 0", rule.Method)
	}
	if rule.ExpireDays < 0 || rule.ExpireDays > MaxPointsExpireDays {
		return fmt.Errorf("注册方式 %s 的有效期需在 0~%d 天之间", rule.Method, MaxPointsExpireDays)
	}
	return nil
}

// CheckRegisterPointsRewards 保存前校验注册方式奖励配置。
func CheckRegisterPointsRewards(jsonStr string) error {
	if strings.TrimSpace(jsonStr) == "" {
		return errors.New("注册奖励配置不能为空，必须是 JSON 数组")
	}
	var rules []RegisterPointsReward
	if err := common.Unmarshal([]byte(jsonStr), &rules); err != nil {
		return err
	}
	seen := make(map[string]bool, len(rules))
	for _, rule := range rules {
		if err := ValidateRegisterPointsReward(rule); err != nil {
			return err
		}
		if seen[rule.Method] {
			return fmt.Errorf("注册方式 %s 配置了多条奖励规则", rule.Method)
		}
		seen[rule.Method] = true
	}
	return nil
}

// GetRegisterPointsReward 查询某个注册方式已存储的奖励规则（包含停用规则）。
//
// 命中停用规则也算「存在」：调用方据此不发奖，而不是回落旧全局配置。
func GetRegisterPointsReward(method string) (*RegisterPointsReward, bool) {
	if method == "" {
		return nil, false
	}
	settings := GetPointsSetting()
	for i := range settings.RegisterRewards {
		r := &settings.RegisterRewards[i]
		if r.Method == method {
			return r, true
		}
	}
	return nil, false
}

// ChannelPointsReward 一条渠道奖励规则。
//
// 存邀请人的用户 ID 而不是 aff_code：aff_code 在 controller/user.go:380 为空时会被
// 重新生成，拿它当主键会让规则在某次访问后静默失配；ID 是稳定的。
type ChannelPointsReward struct {
	InviterId int    `json:"inviter_id"` // 渠道商的用户 ID，唯一，权威字段
	Username  string `json:"username"`   // 冗余，仅列表回显；判定一律以 InviterId 为准
	Points    int    `json:"points"`     // 覆盖后的注册赠分；0 = 该渠道不送（彻底覆盖，不回落默认值）
	Remark    string `json:"remark"`     // 渠道名 / 合作方，运营自用
	Enabled   bool   `json:"enabled"`    // 活动结束关掉即可，不必删除配置

	// AffCode 冗余存渠道商的邀请码，配置页据此直接拼出邀请链接给运营复制。
	// 后端不读它——发放判定只认 InviterId。
	//
	// 必须在结构体里声明而不是只躺在前端发来的 JSON 里：OptionMap 当前是「先
	// ExportAllConfigs 写一遍、再被 loadOptionsFromDatabase 用 DB 原文覆盖」，
	// 未声明的字段能活下来纯属这个顺序的副产物。一旦有人调 SaveToDB（现在无调用点）
	// 或在后端做一次读出改回写，这个字段就会被静默抹掉，表现是所有邀请链接列变空。
	AffCode string `json:"aff_code"`

	// ExpireDays 该渠道注册礼积分的有效期（天），0 = 永不过期。
	// 只影响 NewUserPoints 那一笔。
	ExpireDays int `json:"expire_days"`
}

// CheckChannelPointsRewards 保存前校验渠道奖励配置。
//
// 一个邀请人只允许一条规则：GetChannelPointsReward 取首个命中就返回，配了两条时
// 生效的是哪条取决于数组顺序——运营看着两行不同的积分数，猜不出发出去的是哪个。
// 与其在查找时做兜底，不如在写入时就堵死。
func CheckChannelPointsRewards(jsonStr string) error {
	if strings.TrimSpace(jsonStr) == "" {
		return nil
	}
	var rules []ChannelPointsReward
	if err := common.Unmarshal([]byte(jsonStr), &rules); err != nil {
		return err
	}
	seen := make(map[int]bool, len(rules))
	for _, r := range rules {
		if r.InviterId <= 0 {
			return errors.New("渠道奖励存在未选择用户的规则")
		}
		if seen[r.InviterId] {
			return fmt.Errorf("用户 %s(ID %d) 配置了多条渠道奖励，每个用户只能配一条",
				r.Username, r.InviterId)
		}
		seen[r.InviterId] = true
		if r.Points < 0 {
			return fmt.Errorf("用户 %s(ID %d) 的奖励积分不能为负", r.Username, r.InviterId)
		}
		if r.ExpireDays < 0 || r.ExpireDays > MaxPointsExpireDays {
			return fmt.Errorf("用户 %s(ID %d) 的有效期需在 0~%d 天之间", r.Username, r.InviterId, MaxPointsExpireDays)
		}
	}
	return nil
}

// MaxPointsExpireDays 有效期天数上限（10 年）。防误填把批次推到遥远的未来，
// 也避免前端输入框溢出。0 仍表示永不过期。
const MaxPointsExpireDays = 3650

// GetChannelPointsReward 查某个邀请人是否配了渠道奖励。
//
// 只认**直接邀请人**，不向上递归：A 邀 B、B 邀 C 时 C 认 B 的规则。多级分佣是另一件事，
// 掺进来会让「这个新人为什么拿到 X 积分」变得无法从一条记录解释。
//
// 命中停用的规则等同未命中——停用就该完全退回默认行为。
func GetChannelPointsReward(inviterId int) (*ChannelPointsReward, bool) {
	if inviterId <= 0 {
		return nil, false
	}
	settings := GetPointsSetting()
	for i := range settings.ChannelRewards {
		r := &settings.ChannelRewards[i]
		if r.Enabled && r.InviterId == inviterId {
			return r, true
		}
	}
	return nil, false
}

// 默认配置：总开关关闭、要求实名（fail-safe 防薅羊毛）、白名单空（采购分组零配置即安全）。
var pointsSetting = PointsSetting{
	Enabled:           false,
	RequireKyc:        true,
	QuotaPerPoint:     QuotaPerPointAuto, // 0 = 自动：QuotaPerYuan / 100（1 积分 = 1 分钱，与汇率无关）
	EnabledGroups:     []string{},
	EnabledChannels:   []int{},
	KycVerifiedPoints: 0,
	KycInviterPoints:  0,
	NewUserPoints:     0,
	ChannelRewards:    []ChannelPointsReward{},
	RegisterRewards:   []RegisterPointsReward{},
}

func init() {
	// 注册到全局配置管理器（option 表持久化，key 形如 points_setting.enabled）
	config.GlobalConfig.Register("points_setting", &pointsSetting)
	config.GlobalConfig.RegisterSnapshot("points_setting")
	// 依赖倒置：把实时 QuotaPerPoint 注入 common 换算层（common 不能 import 本包）
	common.QuotaPerPointFunc = func() float64 { return GetPointsSetting().QuotaPerPoint }
}

// GetPointsSetting 获取积分配置
func GetPointsSetting() *PointsSetting {
	return config.GetSnapshot[PointsSetting]("points_setting")
}

// IsPointsEnabledForGroup 判断某分组是否允许积分抵扣（白名单）。
// 总开关关闭或分组不在白名单 → false（采购分组 fail-safe 只扣余额）。
func IsPointsEnabledForGroup(group string) bool {
	settings := GetPointsSetting()
	if !settings.Enabled {
		return false
	}
	for _, g := range settings.EnabledGroups {
		if g == group {
			return true
		}
	}
	return false
}

// IsPointsEnabledForChannel 判断某渠道的消费是否允许积分抵扣。
//
// 空白名单 = 不限制：这个字段是后加的，空值必须等价于「没有这层过滤」，
// 否则升级那一刻所有人的积分会集体失效。
//
// 与 IsPointsEnabledForGroup 是 AND 关系：分组管「谁能用积分」，渠道管
// 「积分能买什么」。两层都过才允许混扣。
func IsPointsEnabledForChannel(channelId int) bool {
	settings := GetPointsSetting()
	if len(settings.EnabledChannels) == 0 {
		return true
	}
	for _, id := range settings.EnabledChannels {
		if id == channelId {
			return true
		}
	}
	return false
}

// MaxPointsExpireWeeks 签到有效期周数上限（一年）。与 MaxPointsExpireDays 分开，
// 因为签到用的是「第 N 周的周日」语义，填 3650 周没有意义。
const MaxPointsExpireWeeks = 52
