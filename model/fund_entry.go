package model

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// FundEntry 资金入账流水——收入对账的唯一事实来源。
//
// 所有让余额增加的动作、以及信用回款，统一在这里落一条。此前现金流水散在三处
// （topups 表、bank_transfer_orders 表、logs 表的纯文本），口径、金额单位、状态机
// 各不相同，无法一次查全「真实入账多少」。
//
// 记账铁律：**CashFen > 0 才计入营收**，且只出现在 KindPrepay（预付充值）与
// KindARSettle（信用回款）两种 Kind 上。赠送（KindGift）与授信开额（KindCreditGrant）
// 恒为 0——前者是市场成本，后者只是给了额度、钱还没收到。
type FundEntry struct {
	Id        int   `json:"id"`
	UserId    int   `json:"user_id" gorm:"index"`
	CreatedAt int64 `json:"created_at" gorm:"bigint;index"`

	Account string `json:"account" gorm:"type:varchar(16);index"` // cash | points | credit
	Kind    string `json:"kind" gorm:"type:varchar(24);index"`

	// QuotaDelta 入账的 quota unit，可为负（冲正/扣减）。积分账户同样以 quota unit 记账，
	// 与 User.PointsBalance 同单位（见 docs/points-design.md §三）。
	QuotaDelta int64 `json:"quota_delta" gorm:"bigint"`
	// CashFen 实收人民币（分）。用「分」存整数避免浮点累加误差——报表要对到分。
	CashFen int64 `json:"cash_fen" gorm:"bigint"`

	Source string `json:"source" gorm:"type:varchar(32);index"`

	// (RefType, RefId) 复合唯一索引 = 幂等键。支付补单、审批重试、赠品补发都靠它防重复记账。
	// 两者都必须非空：空串在三库中都不等价于 NULL，多条空 ref 会互相撞唯一索引。
	RefType string `json:"ref_type" gorm:"type:varchar(24);not null;uniqueIndex:idx_fund_entry_ref,priority:1"`
	RefId   string `json:"ref_id" gorm:"type:varchar(64);not null;uniqueIndex:idx_fund_entry_ref,priority:2"`

	OperatorId int    `json:"operator_id" gorm:"index"` // 管理员 id；0 = 系统或用户自助
	Remark     string `json:"remark" gorm:"type:varchar(255)"`
}

// Account —— 资金归属的账户。三者语义彻底分离，不可互转。
const (
	FundAccountCash   = "cash"   // User.Quota，预收账款（负债），真金白银
	FundAccountPoints = "points" // User.PointsBalance，营销赠送，市场成本
	FundAccountCredit = "credit" // 信用额度，应收账款
	// FundAccountSubscription 套餐/订阅账户。客户付的钱没进 User.Quota，而是变成
	// 订阅额度（UserSubscription.AmountTotal）——它是**未履约的服务义务**，与预收账款
	// 同性质但不同池子。计入营收（CashFen > 0），但必须排除在现金自洽校验之外，
	// 否则会出现「收了钱而 users.quota 没涨」的假不平。
	FundAccountSubscription = "subscription"
)

// Kind —— 这笔钱的性质。决定它计不计营收。
const (
	FundKindPrepay      = "prepay"       // 预付充值（在线支付/对公/线下手工），计营收
	FundKindGift        = "gift"         // 赠送发放，市场成本，CashFen 恒 0
	FundKindCreditGrant = "credit_grant" // 授信开额，只是额度，CashFen 恒 0
	FundKindARSettle    = "ar_settle"    // 信用回款核销，计营收
	FundKindRefund      = "refund"       // 退款，QuotaDelta 为负
	FundKindAdjust      = "adjust"       // 差错调整/管理员扣减，报表单列做异常监控
	// FundKindOpening 期初余额快照，对账基线。
	//
	// 流水表是后加的，历史余额没有对应流水，直接做「流水累加 == 当前余额」的校验必然
	// 不平——而那个告警本该用来发现「有代码绕过流水表」，开局就淹在历史噪声里就废了。
	// 故在启用对账时把每个用户的当时余额记成一条 opening 流水，之后的校验以此为基线。
	// CashFen 恒为 0：期初余额是历史沉淀，不是本期收入。
	FundKindOpening = "opening"
	// FundKindClosed 账户硬删除冲销。
	//
	// 硬删后 users 行不复存在，该用户的余额从 balance 侧消失，但他的期初、入账流水与
	// 消费日志都还在，自洽校验会凭空差出一截。冲销一笔「删除时的余额」即可让三者重新
	// 自洽：ledger(期初+入账-冲销) - consume(他的消费) == 0 == 他在 balance 里的贡献。
	// 比直接删流水好：审计记录完整保留，还能看出这个账户注销时带走了多少余额。
	FundKindClosed = "closed"
	// FundKindExpire 积分批次到期作废。QuotaDelta 为负。
	//
	// 它是「赠送积分」自洽校验里减号的那一项：期初 + 发放 − 消耗 − 过期 == 当前
	// points_balance。不落这条流水，过期归零会让校验从此每天都报不平，而那个告警
	// 本来是用来发现「有代码绕过流水表」的。
	// 报表上单列（决策 9）：消耗是买了服务，过期是白发了，两者性质不同。
	FundKindExpire = "expire"
)

// Source —— 入账渠道，用于报表下钻。
const (
	FundSourceOnlinePay    = "online_pay"    // 在线支付（支付宝/微信/Stripe/Creem/易支付）
	FundSourceBankTransfer = "bank_transfer" // 对公转账审批入账
	FundSourceSubscription = "subscription"  // 套餐/订阅售卖
	FundSourceAdminCash    = "admin_cash"    // 管理员线下手工入账
	FundSourceAdminGift    = "admin_gift"    // 管理员赠送
	FundSourceAdminCredit  = "admin_credit"  // 管理员调整授信
	FundSourceAdminAdjust  = "admin_adjust"  // 管理员差错调整
	FundSourceRedemption   = "redemption"    // 兑换码
	FundSourceCheckin      = "checkin"       // 签到
	FundSourceKyc          = "kyc"           // 实名奖励
	FundSourceInvite       = "invite"        // 邀请奖励
	FundSourceRegister     = "register"      // 注册礼
	FundSourcePackageBonus = "package_bonus" // 充值套餐赠品
)

// RefType —— 幂等键的业务对象类型。
const (
	FundRefTopUp             = "topup"              // topups.trade_no
	FundRefSubscriptionOrder = "subscription_order" // subscription_orders.trade_no
	FundRefBankTransfer      = "bank_transfer"      // bank_transfer_orders.trade_no
	FundRefRedemption        = "redemption"         // redemptions.id
	FundRefCheckin           = "checkin"            // userId:date
	FundRefUser              = "user"               // userId（注册礼、实名奖励等一次性发放）
	FundRefAdminOp           = "admin_op"           // 管理员操作，单号在写入时生成
	// FundRefPointsLot 积分批次到期作废，RefId 为批次 id。作废重跑时靠它幂等。
	FundRefPointsLot = "points_lot"
)

var ErrFundEntryRefEmpty = errors.New("fund entry ref_type/ref_id 不能为空")

// NewAdminOpRefId 生成管理员操作的幂等单号。管理员每次操作都是独立事件，没有天然
// 业务单号可挂，但幂等键又必须非空且唯一（否则多条空 ref 互撞索引），故在此生成。
// 格式与 bank_transfer 的 TradeNo 一致，便于运营在流水里肉眼区分来源。
func NewAdminOpRefId() string {
	return fmt.Sprintf("AD%s%d", common.GetRandomString(6), time.Now().Unix())
}

// CheckinRefId 构造签到的幂等键。同一用户同一天只能签到一次，天然唯一。
func CheckinRefId(userId int, date string) string {
	return fmt.Sprintf("%d:%s", userId, date)
}

// YuanToFen 把「元」换算成「分」。订单金额在库里是 float64（元），而流水以分存整数——
// 报表要对到分，浮点累加会飘。用 decimal 而非 int64(yuan*100)：后者在 19.99 这类
// 值上会因二进制表示误差截成 1998。
func YuanToFen(yuan float64) int64 {
	return decimal.NewFromFloat(yuan).Mul(decimal.NewFromInt(100)).Round(0).IntPart()
}

// ApplyCashInflowTx 先核销授信欠款，再入钱包。订单状态、账户变更和流水必须同事务提交。
// entry 的 QuotaDelta 表示拆分前的入账额度；调用方在提交后失效用户缓存。
//
// ⚠️ CashFen 必须是**人民币分**。现网启用的渠道（支付宝/微信直连、易支付、对公转账）
// 的 TopUp.Money 都是人民币，故直接换算。
// 但 Stripe 的 Money 是**美元**（GetChargedAmount 不乘汇率，见 ManualCompleteTopUp 内
// 「Money 代表…美元数量」的注释），Creem / Waffo 的币种则取决于运营在对应平台配置的
// 产品价，代码无法静态判定。这三家现网确定不会启用；**若日后启用，必须先在调用处把
// 金额折成人民币**，否则营收会按 1:1 记账（Stripe 约少记 7.3 倍）。
func ApplyCashInflowTx(tx *gorm.DB, entry FundEntry, userUpdates map[string]interface{}) (int64, error) {
	if entry.QuotaDelta <= 0 {
		return 0, errors.New("无效的充值额度")
	}
	// 行锁：MySQL/PG 靠 FOR UPDATE 排队；SQLite 驱动会**静默丢掉**这个子句，必须先按
	// 项目约定用空操作 UPDATE 取得库级写锁（见 creditUserForUpdate 的注释）。后台预存入账
	// 这条路径的事务以本函数开头，没有它就是一个「先读后写」的事务——SQLite 下有锁升级
	// 冲突，两个回调并发时还可能读到同一份欠款而重复抵扣。
	lockedUser, err := creditUserForUpdate(tx, entry.UserId)
	if err != nil {
		return 0, err
	}
	var user User
	if err := lockedUser.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("credit_used").Take(&user).Error; err != nil {
		return 0, err
	}
	// 夹 0：欠款为负（历史脏数据/手工改库）时不能当成可核销额度，否则 settled 变负数，
	// prepay.QuotaDelta = Q - settled 反而**放大**入账额度，AR 流水也会变成负数冲销。
	settled := min(entry.QuotaDelta, max(user.CreditUsed, 0))
	settledFen := decimal.NewFromInt(entry.CashFen).Mul(decimal.NewFromInt(settled)).
		DivRound(decimal.NewFromInt(entry.QuotaDelta), 0).IntPart()
	prepay := entry
	prepay.Account, prepay.Kind = FundAccountCash, FundKindPrepay
	prepay.QuotaDelta -= settled
	prepay.CashFen -= settledFen
	inserted, err := insertFundEntryTx(tx, &prepay)
	if err != nil || !inserted {
		return 0, err
	}
	if settled > 0 {
		entry.Account, entry.Kind = FundAccountCredit, FundKindARSettle
		entry.QuotaDelta, entry.CashFen = -settled, settledFen
		if utf8.RuneCountInString(entry.RefId) > 61 {
			digest := sha256.Sum256([]byte(entry.RefId))
			entry.RefId = fmt.Sprintf("%x", digest[:30])
		}
		entry.RefId += ":ar"
		inserted, err := insertFundEntryTx(tx, &entry)
		if err != nil {
			return 0, err
		}
		if !inserted {
			return 0, fmt.Errorf("重复的授信核销流水 %s/%s", entry.RefType, entry.RefId)
		}
	}
	updates := make(map[string]interface{}, len(userUpdates)+3)
	for key, value := range userUpdates {
		updates[key] = value
	}
	updates["quota"] = gorm.Expr("quota + ?", prepay.QuotaDelta)
	updates["credit_used"] = gorm.Expr("credit_used - ?", settled)
	updates["credit_settled"] = gorm.Expr("credit_settled + ?", settled)
	// 核销那一侧带条件，与 SettleUserCredit 同口径：欠款不允许被核销成负数。
	update := tx.Model(&User{}).Where("id = ?", entry.UserId)
	if settled > 0 {
		update = tx.Model(&User{}).Where("id = ? AND credit_used >= ?", entry.UserId, settled)
	}
	res := update.Updates(updates)
	if res.Error != nil {
		return 0, res.Error
	}
	if settled > 0 && res.RowsAffected == 0 {
		// 锁虽然拿到了，但欠款在同一事务里已被别处核销掉。整笔回滚，让调用方按幂等键重试，
		// 而不是把流水记成「核销了 X」实际一分没核销。
		return 0, ErrCreditSettleExceeds
	}
	return settled, nil
}

// insertFundEntryTx 在给定事务内写入一条流水，(RefType, RefId) 冲突时静默跳过。
//
// 必须在与余额变更同一个事务内调用，否则余额改了流水没落（或反之）会让自洽校验
// 长期不平，而那个告警本来是用来发现「有代码绕过流水表」的——噪声会淹掉真信号。
//
// 返回 inserted 表示是否真的写入。false 说明这笔已记过账（支付补单、审批重试等
// 重复触发），调用方通常无需处理，但余额变更那一侧也必须同样具备幂等，
// 否则会出现「钱加了两次、流水只有一条」。
func insertFundEntryTx(tx *gorm.DB, entry *FundEntry) (inserted bool, err error) {
	if entry == nil {
		return false, errors.New("fund entry is nil")
	}
	if entry.RefType == "" || entry.RefId == "" {
		return false, ErrFundEntryRefEmpty
	}
	if entry.CreatedAt == 0 {
		entry.CreatedAt = common.GetTimestamp()
	}
	// OnConflict DoNothing 由 GORM 翻译成各方言的等价写法（PG/SQLite 的
	// ON CONFLICT DO NOTHING、MySQL 的 INSERT IGNORE），三库通吃。
	res := tx.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "ref_type"}, {Name: "ref_id"}},
		DoNothing: true,
	}).Create(entry)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// InsertFundEntry 非事务入口，用于余额变更不在事务内的调用点（如管理员操作走的是
// IncreaseUserQuota 这类独立函数）。语义同 insertFundEntryTx。
func InsertFundEntry(entry *FundEntry) (inserted bool, err error) {
	return insertFundEntryTx(DB, entry)
}

// RecordFundEntry 是 InsertFundEntry 的 best-effort 包装：失败只记日志不阻断主流程。
//
// 用在「余额已经变更完成、再补记流水」的位置——此时主流程（用户的钱已经到账）
// 不该因为记账失败而回滚或报错给用户。代价是流水可能漏记，由每日自洽校验兜底发现。
//
// 凡是能放进同一事务的调用点，一律用 insertFundEntryTx，不要用这个。
func RecordFundEntry(entry *FundEntry) {
	if _, err := InsertFundEntry(entry); err != nil {
		common.SysLog(fmt.Sprintf("failed to record fund entry (ref=%s/%s): %s",
			entry.RefType, entry.RefId, err.Error()))
	}
}

// FundEntryExists 判断某业务对象是否已记过账，供发放侧做幂等闸门。
//
// 流水表的唯一索引只保证「不会重复记账」，保证不了「不会重复发钱」。若发放侧不设防，
// 重复调用就会出现「钱加了两次、流水只有一条」——流水侧的幂等反而给了假安全感。
func FundEntryExists(refType, refId string) bool {
	if refType == "" || refId == "" {
		return false
	}
	var n int64
	if err := DB.Model(&FundEntry{}).
		Where("ref_type = ? AND ref_id = ?", refType, refId).Count(&n).Error; err != nil {
		// 查询失败时保守放行：漏发可人工补，误挡则用户永远拿不到该得的赠品
		common.SysLog("failed to check fund entry existence: " + err.Error())
		return false
	}
	return n > 0
}

// fundEntryExistsTx 在给定事务内查幂等键是否已存在。
//
// 必须用 tx 而不是包级 DB：注册的发放就发生在调用方已开好的事务里，池=1 时再用另一条
// 连接发查询会自锁（见 docs/points-expiry-design.md §2.5 的同一个坑）。
func fundEntryExistsTx(tx *gorm.DB, refType, refId string) bool {
	if refType == "" || refId == "" {
		return false
	}
	var n int64
	if err := tx.Model(&FundEntry{}).
		Where("ref_type = ? AND ref_id = ?", refType, refId).Count(&n).Error; err != nil {
		common.SysLog("failed to check fund entry existence (tx): " + err.Error())
		return false
	}
	return n > 0
}

// PointsUserRefId 构造只用 userId 做幂等键的赠送流水单号（register-* / kyc / invite）。
//
// 用户 id 会被复用：`users.id` 是 `integer PRIMARY KEY`（无 AUTOINCREMENT），硬删后
// 自增会回落；MySQL 上失败的插入不回滚自增值（下一个用户拿 id+1，偶发一次即可恢复），
// SQLite 上回滚后下一次插入会拿**同一个** id，于是同一个键永久相撞。
//
// 历史流水不能删（审计与对账要用），所以撞键时改用带发放时刻的键：正常路径的键保持
// 不变（不影响报表口径），只有真的复用 id 时才换一个必然唯一的键。
func PointsUserRefId(prefix string, userId int, now int64, tx *gorm.DB) string {
	base := fmt.Sprintf("%s:%d", prefix, userId)
	if tx != nil {
		if !fundEntryExistsTx(tx, FundRefUser, base) {
			return base
		}
	} else if !FundEntryExists(FundRefUser, base) {
		return base
	}
	common.SysLog(fmt.Sprintf(
		"points grant ref %q already used (user id reused after hard delete); falling back to a timestamped ref", base))
	return fmt.Sprintf("%s:%d#%d", prefix, userId, now)
}
