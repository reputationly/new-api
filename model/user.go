package model

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/bytedance/gopkg/util/gopool"
	"gorm.io/gorm"
)

const UserNameMaxLength = 20

// User if you add sensitive fields, don't forget to clean them in setupLogin function.
// Otherwise, the sensitive information will be saved on local storage in plain text!
type User struct {
	Id               int     `json:"id"`
	Username         string  `json:"username" gorm:"unique;index" validate:"max=20"`
	Password         string  `json:"password" gorm:"not null;" validate:"min=8,max=20"`
	OriginalPassword string  `json:"original_password" gorm:"-:all"` // this field is only for Password change verification, don't save it to database!
	DisplayName      string  `json:"display_name" gorm:"index" validate:"max=20"`
	Role             int     `json:"role" gorm:"type:int;default:1"`                                       // admin, common
	Status           int     `json:"status" gorm:"type:int;default:1"`                                     // enabled, disabled
	KycStatus        int     `json:"kyc_status" gorm:"type:int;default:0;column:kyc_status"`               // 0=未认证 1=审核中 2=已通过 3=已拒绝
	EnterpriseStatus int     `json:"enterprise_status" gorm:"type:int;default:0;column:enterprise_status"` // 0=未认证 1=审核中 2=已通过 3=已拒绝
	ParentUserId     int     `json:"parent_user_id" gorm:"type:int;default:0;index;column:parent_user_id"` // >0 表示子账户，值为所属企业主账户 user_id；恒为只读视图，不参与计费
	ParentUsername   string  `json:"parent_username,omitempty" gorm:"-:all"`                               // 瞬态：子账户所属企业主账户的用户名，仅管理员列表按需填充展示归属，不入库
	Email            string  `json:"email" gorm:"index" validate:"max=50"`
	GitHubId         string  `json:"github_id" gorm:"column:github_id;index"`
	DiscordId        string  `json:"discord_id" gorm:"column:discord_id;index"`
	OidcId           string  `json:"oidc_id" gorm:"column:oidc_id;index"`
	WeChatId         string  `json:"wechat_id" gorm:"column:wechat_id;index"`
	TelegramId       string  `json:"telegram_id" gorm:"column:telegram_id;index"`
	VerificationCode string  `json:"verification_code" gorm:"-:all"`                                    // this field is only for Email verification, don't save it to database!
	AccessToken      *string `json:"access_token" gorm:"type:char(32);column:access_token;uniqueIndex"` // this token is for system management
	Quota            int     `json:"quota" gorm:"type:bigint;default:0"`                                // bigint：32 位列上限仅 ~$4294（¥3.1万），对公转账大额入账必溢出（PG 报错/MySQL 截断）
	UsedQuota        int     `json:"used_quota" gorm:"type:bigint;default:0;column:used_quota"`         // used quota，同 Quota 升为 bigint
	PointsBalance    int     `json:"points_balance" gorm:"type:bigint;default:0;column:points_balance"` // 积分余额(quota unit)，与 Quota 同单位；bigint 防溢出（积分内部放大约 68 倍）
	PointsUsed       int     `json:"points_used" gorm:"type:bigint;default:0;column:points_used"`       // 已用积分(quota unit)
	// 信用账户（先用后付）。与 Quota / PointsBalance 并列的第三个资金形态，但性质不同：
	// 消耗产生**应收账款**，不是成本也不是已实现收入。刻意不进 Quota——进了用户会看到
	// 虚高余额并能透支，风控与展示口径双双失真。单位同为 quota unit。
	CreditLimit      int64          `json:"credit_limit" gorm:"type:bigint;default:0;column:credit_limit"`     // 授信上限，0 = 未开授信
	CreditUsed       int64          `json:"credit_used" gorm:"type:bigint;default:0;column:credit_used"`       // 已用未结（应收余额）
	CreditSettled    int64          `json:"credit_settled" gorm:"type:bigint;default:0;column:credit_settled"` // 累计已回款核销
	KycPointsGranted bool           `json:"kyc_points_granted" gorm:"default:false;column:kyc_points_granted"` // 实名积分是否已发放(防 KYC reset 后重复领取)
	RequestCount     int            `json:"request_count" gorm:"type:int;default:0;"`                          // request number
	Group            string         `json:"group" gorm:"type:varchar(64);default:'default'"`
	AffCode          string         `json:"aff_code" gorm:"type:varchar(32);column:aff_code;uniqueIndex"`
	AffCount         int            `json:"aff_count" gorm:"type:int;default:0;column:aff_count"`
	AffQuota         int            `json:"aff_quota" gorm:"type:int;default:0;column:aff_quota"`                    // 邀请剩余额度
	AffHistoryQuota  int            `json:"aff_history_quota" gorm:"type:int;default:0;column:aff_history"`          // 邀请历史额度
	AffPointsEarned  int            `json:"aff_points_earned" gorm:"type:bigint;default:0;column:aff_points_earned"` // 累计通过邀请获得的积分(quota unit)，被邀请人实名后累加
	InviterId        int            `json:"inviter_id" gorm:"type:int;column:inviter_id;index"`
	DeletedAt        gorm.DeletedAt `gorm:"index"`
	LinuxDOId        string         `json:"linux_do_id" gorm:"column:linux_do_id;index"`
	Setting          string         `json:"setting" gorm:"type:text;column:setting"`
	Remark           string         `json:"remark,omitempty" gorm:"type:varchar(255)" validate:"max=255"`
	StripeCustomer   string         `json:"stripe_customer" gorm:"type:varchar(64);column:stripe_customer;index"`
	CreatedAt        int64          `json:"created_at" gorm:"autoCreateTime;column:created_at"`
	LastLoginAt      int64          `json:"last_login_at" gorm:"default:0;column:last_login_at"`

	// RegistrationMethod 本次新用户创建所使用的注册方式（password/github/discord/oidc/
	// linuxdo/wechat/custom:<provider_id>），只用于决定按方式的注册奖励，不落库。
	// 管理员创建与旧内部调用留空，不命中按方式奖励。
	RegistrationMethod string `json:"-" gorm:"-"`

	// 本次注册实际发放的积分数（不是 quota unit），由 InsertWithTx 写入、
	// FinalizeOAuthUserCreation 读出记日志。未导出 => GORM 不解析、JSON 不序列化，
	// 只在这两步之间传值。不从 PointsBalance 反算：反算走的是实时 quota_per_point，
	// 两步之间配置若被改，日志数字就和实际发放数对不上。
	newUserPointsGranted int
	// 命中的渠道备注，同样只在这两步之间传值；空串表示走的是默认注册赠分
	newUserPointsChannel string
	// 本次注册赠分的到期天数，同样只在这两步之间传值，用于 Finalize 日志与发放一致
	newUserPointsExpireDays int
}

func (user *User) ToBaseUser() *UserBase {
	cache := &UserBase{
		Id:               user.Id,
		Group:            user.Group,
		Quota:            user.Quota,
		PointsBalance:    user.PointsBalance,
		CreditLimit:      user.CreditLimit,
		CreditUsed:       user.CreditUsed,
		Status:           user.Status,
		Username:         user.Username,
		Setting:          user.Setting,
		Email:            user.Email,
		Role:             user.Role,
		KycStatus:        user.KycStatus,
		EnterpriseStatus: user.EnterpriseStatus,
		ParentUserId:     user.ParentUserId,
	}
	return cache
}

func (user *User) GetAccessToken() string {
	if user.AccessToken == nil {
		return ""
	}
	return *user.AccessToken
}

func (user *User) SetAccessToken(token string) {
	user.AccessToken = &token
}

func (user *User) GetSetting() dto.UserSetting {
	setting := dto.UserSetting{}
	if user.Setting != "" {
		err := json.Unmarshal([]byte(user.Setting), &setting)
		if err != nil {
			common.SysLog("failed to unmarshal setting: " + err.Error())
		}
	}
	return setting
}

func (user *User) SetSetting(setting dto.UserSetting) {
	settingBytes, err := json.Marshal(setting)
	if err != nil {
		common.SysLog("failed to marshal setting: " + err.Error())
		return
	}
	user.Setting = string(settingBytes)
}

// MutateSetting 以存量设置为底，交给 mutate 改完后整体写回。
//
// users.setting 是同一个 JSON 列，却有好几个互不相干的写入方（通知配置、
// 边栏 / 语言、扣费偏好）。任何一方都不能从零值构造 dto.UserSetting 再覆盖：
// 本入口不认识的字段会连同 omitempty 一起从 JSON 里消失，用户保存一次通知配置
// 就把边栏定制、语言和扣费偏好清掉过一次。所有写入方统一走这里，
// 保证「只改自己那几个字段」。
func (user *User) MutateSetting(mutate func(*dto.UserSetting)) error {
	setting := user.GetSetting()
	mutate(&setting)
	user.SetSetting(setting)
	return user.Update(false)
}

// 根据用户角色生成默认的边栏配置
func generateDefaultSidebarConfigForRole(userRole int) string {
	defaultConfig := map[string]interface{}{}

	// 聊天区域 - 所有用户都可以访问
	defaultConfig["chat"] = map[string]interface{}{
		"enabled":    true,
		"playground": true,
		"chat":       true,
	}

	// 控制台区域 - 所有用户都可以访问
	defaultConfig["console"] = map[string]interface{}{
		"enabled":    true,
		"detail":     true,
		"token":      true,
		"log":        true,
		"midjourney": true,
		"task":       true,
	}

	// 个人中心区域 - 所有用户都可以访问
	defaultConfig["personal"] = map[string]interface{}{
		"enabled":  true,
		"topup":    true,
		"personal": true,
	}

	// 管理员区域 - 根据角色决定
	if userRole == common.RoleAdminUser {
		// 管理员可以访问管理员区域，但不能访问系统设置
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    false, // 管理员不能访问系统设置
		}
	} else if userRole == common.RoleRootUser {
		// 超级管理员可以访问所有功能
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    true,
		}
	}
	// 普通用户不包含admin区域

	// 转换为JSON字符串
	configBytes, err := json.Marshal(defaultConfig)
	if err != nil {
		common.SysLog("生成默认边栏配置失败: " + err.Error())
		return ""
	}

	return string(configBytes)
}

// CheckUserExistOrDeleted check if user exist or deleted, if not exist, return false, nil, if deleted or exist, return true, nil
func CheckUserExistOrDeleted(username string, email string) (bool, error) {
	var user User

	// err := DB.Unscoped().First(&user, "username = ? or email = ?", username, email).Error
	// check email if empty
	var err error
	if email == "" {
		err = DB.Unscoped().First(&user, "username = ?", username).Error
	} else {
		err = DB.Unscoped().First(&user, "username = ? or email = ?", username, email).Error
	}
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// not exist, return false, nil
			return false, nil
		}
		// other error, return false, err
		return false, err
	}
	// exist, return true, nil
	return true, nil
}

func GetMaxUserId() int {
	var user User
	DB.Unscoped().Last(&user)
	return user.Id
}

// FillParentUsernames 为子账户行（parent_user_id>0）批量填充其所属企业主账户的用户名，
// 供管理员用户列表展示归属关系。一次 IN 查询解决，避免逐行查导致 N+1。瞬态字段不入库。
func FillParentUsernames(users []*User) {
	parentIds := make([]int, 0)
	seen := make(map[int]struct{})
	for _, u := range users {
		if u != nil && u.ParentUserId > 0 {
			if _, ok := seen[u.ParentUserId]; !ok {
				seen[u.ParentUserId] = struct{}{}
				parentIds = append(parentIds, u.ParentUserId)
			}
		}
	}
	if len(parentIds) == 0 {
		return
	}
	type row struct {
		Id       int
		Username string
	}
	var rows []row
	// Unscoped：企业主账户可能已软删（但子账户尚未级联清理的边缘态），仍展示其名便于追溯。
	if err := DB.Unscoped().Model(&User{}).Select("id, username").
		Where("id IN ?", parentIds).Scan(&rows).Error; err != nil {
		common.SysLog("failed to fill parent usernames: " + err.Error())
		return
	}
	nameMap := make(map[int]string, len(rows))
	for _, r := range rows {
		nameMap[r.Id] = r.Username
	}
	for _, u := range users {
		if u != nil && u.ParentUserId > 0 {
			u.ParentUsername = nameMap[u.ParentUserId]
		}
	}
}

func GetAllUsers(pageInfo *common.PageInfo, kycStatus int, enterpriseStatus int) (users []*User, total int64, err error) {
	return GetAllUsersWithArkAssetFilter(pageInfo, kycStatus, enterpriseStatus, "")
}

// applyArkAssetUserFilter 素材库筛选（ark_asset=granted|frozen|has_assets），空串不加条件。
func applyArkAssetUserFilter(q *gorm.DB, arkAssetFilter string) *gorm.DB {
	switch arkAssetFilter {
	case "granted":
		return q.Where("id IN (SELECT user_id FROM ark_asset_user_overrides WHERE granted = ? AND (grant_expires_at = 0 OR grant_expires_at > ?))", true, common.GetTimestamp())
	case "frozen":
		return q.Where("id IN (SELECT user_id FROM ark_asset_user_overrides WHERE frozen = ?)", true)
	case "has_assets":
		return q.Where("id IN (SELECT user_id FROM ark_assets WHERE deleted_at IS NULL)")
	}
	return q
}

// GetAllUsersWithArkAssetFilter 追加素材库抽屉筛选（规格 §12 用户列表 ark_asset=granted|frozen|has_assets）。
// granted 需同时满足未过期（grant_expires_at = 0 表示长期授权）。
func GetAllUsersWithArkAssetFilter(pageInfo *common.PageInfo, kycStatus int, enterpriseStatus int, arkAssetFilter string) (users []*User, total int64, err error) {
	// Start transaction
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	baseQuery := tx.Unscoped().Model(&User{})
	if kycStatus != 0 {
		baseQuery = baseQuery.Where("kyc_status = ?", kycStatus)
	}
	// enterpriseStatus uses -1 as the "no filter" sentinel so an explicit 0
	// (未认证) can be queried; values >= 0 are real filters.
	if enterpriseStatus >= 0 {
		baseQuery = baseQuery.Where("enterprise_status = ?", enterpriseStatus)
	}
	baseQuery = applyArkAssetUserFilter(baseQuery, arkAssetFilter)

	// Get total count within transaction
	err = baseQuery.Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated users within same transaction
	err = baseQuery.Order("id desc").Limit(pageInfo.GetPageSize()).Offset(pageInfo.GetStartIdx()).Omit("password").Find(&users).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Commit transaction
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

func SearchUsers(keyword string, group string, startIdx int, num int, kycStatus int, enterpriseStatus int, arkAssetFilter ...string) ([]*User, int64, error) {
	var users []*User
	var total int64
	var err error

	// 开始事务
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// 构建基础查询
	query := tx.Unscoped().Model(&User{})

	// 构建搜索条件
	likeCondition := "username LIKE ? OR email LIKE ? OR display_name LIKE ?"

	// 尝试将关键字转换为整数ID
	keywordInt, err := strconv.Atoi(keyword)
	if err == nil {
		// 如果是数字，同时搜索ID和其他字段
		likeCondition = "id = ? OR " + likeCondition
		if group != "" {
			query = query.Where("("+likeCondition+") AND "+commonGroupCol+" = ?",
				keywordInt, "%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%", group)
		} else {
			query = query.Where(likeCondition,
				keywordInt, "%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%")
		}
	} else {
		// 非数字关键字，只搜索字符串字段
		if group != "" {
			query = query.Where("("+likeCondition+") AND "+commonGroupCol+" = ?",
				"%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%", group)
		} else {
			query = query.Where(likeCondition,
				"%"+keyword+"%", "%"+keyword+"%", "%"+keyword+"%")
		}
	}

	if kycStatus != 0 {
		query = query.Where("kyc_status = ?", kycStatus)
	}
	// -1 = no filter; >= 0 (including 0 = 未认证) is a real filter.
	if enterpriseStatus >= 0 {
		query = query.Where("enterprise_status = ?", enterpriseStatus)
	}
	if len(arkAssetFilter) > 0 {
		query = applyArkAssetUserFilter(query, arkAssetFilter[0])
	}

	// 获取总数
	err = query.Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 获取分页数据
	err = query.Omit("password").Order("id desc").Limit(num).Offset(startIdx).Find(&users).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 提交事务
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

func GetUserById(id int, selectAll bool) (*User, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	user := User{Id: id}
	var err error = nil
	if selectAll {
		err = DB.First(&user, "id = ?", id).Error
	} else {
		err = DB.Omit("password").First(&user, "id = ?", id).Error
	}
	return &user, err
}

// UserHasPassword reports whether the user already has a local password.
// Only the boolean is exposed to callers; the stored hash never leaves the model layer.
func UserHasPassword(id int) (bool, error) {
	if id == 0 {
		return false, errors.New("id 为空！")
	}
	if DB == nil {
		return false, errors.New("database is not initialized")
	}
	var user User
	if err := DB.Select("password").First(&user, "id = ?", id).Error; err != nil {
		return false, err
	}
	return user.Password != "", nil
}

func GetUserIdByAffCode(affCode string) (int, error) {
	if affCode == "" {
		return 0, errors.New("affCode 为空！")
	}
	var user User
	err := DB.Select("id").First(&user, "aff_code = ?", affCode).Error
	return user.Id, err
}

func DeleteUserById(id int) (err error) {
	if id == 0 {
		return errors.New("id 为空！")
	}
	user := User{Id: id}
	return user.Delete()
}

func HardDeleteUserById(id int) error {
	if id == 0 {
		return errors.New("id 为空！")
	}
	// Clean up KYC images first. Use Unscoped to also catch soft-deleted KYC
	// rows (case: user previously self-soft-deleted, admin then hard-deletes).
	var kycs []UserKYC
	DB.Unscoped().Where("user_id = ?", id).Find(&kycs)
	for _, kyc := range kycs {
		_ = DeleteKYCImagesByKYCId(kyc.Id)
	}
	DB.Unscoped().Where("user_id = ?", id).Delete(&UserKYC{})

	// Same hard-delete cascade for enterprise certification records + images.
	var enterprises []UserEnterprise
	DB.Unscoped().Where("user_id = ?", id).Find(&enterprises)
	for _, ent := range enterprises {
		_ = DeleteEnterpriseImagesByEnterpriseId(ent.Id)
	}
	DB.Unscoped().Where("user_id = ?", id).Delete(&UserEnterprise{})

	// 子账户跟随处理（与 User.Delete 的软删路径同语义）：该用户若是企业主，
	// 软删其全部子账户并清掉名下绑定；若其本身是子账户，清掉自己作为
	// sub_user 的绑定。绑定表无软删列，残留记录会因 token_id 唯一索引
	// 永久占用该令牌的绑定名额（无法再绑、删除保护拒删），必须随删号清理。
	// 级联清理与主体硬删包裹在单事务内：避免进程中途崩溃残留「绑定已删、主账户还在」的半状态。
	return DB.Transaction(func(tx *gorm.DB) error {
		cascadeDeleteSubAccountsForParent(tx, id)
		_ = tx.Where("sub_user_id = ?", id).Delete(&SubAccountTokenBinding{}).Error
		// 资金流水不删，改写一笔冲销：硬删后 users 行消失，该用户的余额从 balance 侧
		// 不见了，但他的期初/入账流水与**消费日志**都还在（日志可能在独立库，删不掉），
		// 自洽校验会凭空差出一截。冲掉「删除时的余额」后三者重新自洽：
		//   ledger(期初 + 入账 - 冲销) - consume(他的消费) == 0 == 他在 balance 里的贡献
		// 删流水只能抵消前半截、抵消不了消费日志，而且会丢掉审计记录。
		var snapshot User
		if err := tx.Unscoped().Select("quota", "points_balance").
			Where("id = ?", id).First(&snapshot).Error; err == nil {
			closeFundAccountTx(tx, id, snapshot.Quota, snapshot.PointsBalance)
		}
		// 批次随用户一起删：留着它们会让过期任务每天为这个已删用户开一个空事务，
		// 而且它们的余额（users 行）已经不存在，任何后续归属都没有意义。
		if err := tx.Where("user_id = ?", id).Delete(&PointsLot{}).Error; err != nil {
			return err
		}
		return tx.Unscoped().Delete(&User{}, "id = ?", id).Error
	})
}

// inviteUser 记录一次邀请关系：仅递增邀请人的邀请人数（aff_count）。
// 用原子表达式递增，并发安全、三库兼容；计数不再与任何额度奖励耦合。
func inviteUser(inviterId int) error {
	return DB.Model(&User{}).Where("id = ?", inviterId).
		Update("aff_count", gorm.Expr("aff_count + ?", 1)).Error
}

// InviteeInfo 「我邀请的用户列表」的行数据。
//
// 刻意不带余额与消耗：余额是被邀请人的私人财务信息；used_quota 按账单原价累计，
// 积分抵扣、套餐内调用、授信透支全混在里面，一个只靠赠送积分白嫖的用户看起来和
// 付费用户一样「活跃」；积分字段还会让邀请人反推出平台的赠送力度。邀请人真正关心
// 的只有「这个人给平台带来了多少真钱」，即 fund_entries 里计营收的那部分。
type InviteeInfo struct {
	Id          int    `json:"id"`
	Username    string `json:"username"`
	Verified    bool   `json:"verified"`      // 已实名/已认证：个人 KYC 或企业认证任一通过（与积分资格口径一致）
	CreatedAt   int64  `json:"created_at"`    // 注册时间(unix 秒)
	LastUsed    int64  `json:"last_used"`     // max(last_login_at, token 最近 accessed_time)
	CashPaidFen int64  `json:"cash_paid_fen"` // 累计实付人民币（分）：prepay + ar_settle 的 cash_fen，与收入对账报表同口径
}

// GetInviteesByInviter 分页返回某邀请人名下被邀请用户列表，按注册时间由近到远。
// last_used = max(last_login_at, 名下 token 最近 accessed_time)，覆盖「登录网站」与「用 key 调模型」两种活动。
// token 聚合仿 GetLastUsedTimesByParent：先按 user_id 分组取 MAX(accessed_time)，纯 GORM 三库通用（软删 token 自动排除）。
func GetInviteesByInviter(inviterId, page, pageSize int) (list []InviteeInfo, total int64, verifiedTotal int64, err error) {
	// 防御性钳制：page_size 为负时 GORM Limit(-1) 会取消分页上限、一次性返回全部，须收敛到合理范围。
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = common.ItemsPerPage
	} else if pageSize > 100 {
		pageSize = 100
	}
	if err = DB.Model(&User{}).Where("inviter_id = ?", inviterId).Count(&total).Error; err != nil {
		return nil, 0, 0, err
	}
	if total == 0 {
		return []InviteeInfo{}, 0, 0, nil
	}
	// 已实名/已认证被邀请人数：个人 KYC 或企业认证任一通过（与 GrantKycPoints 的资格口径一致）
	if err = DB.Model(&User{}).Where("inviter_id = ? AND (kyc_status = ? OR enterprise_status = ?)", inviterId, KYCStatusApproved, EnterpriseStatusApproved).Count(&verifiedTotal).Error; err != nil {
		return nil, 0, 0, err
	}
	offset := (page - 1) * pageSize
	if offset < 0 {
		offset = 0
	}
	type row struct {
		Id               int
		Username         string
		KycStatus        int
		EnterpriseStatus int
		CreatedAt        int64
		LastLoginAt      int64
	}
	var rows []row
	if err = DB.Model(&User{}).
		Select("id, username, kyc_status, enterprise_status, created_at, last_login_at").
		Where("inviter_id = ?", inviterId).
		Order("created_at DESC").
		Limit(pageSize).Offset(offset).
		Scan(&rows).Error; err != nil {
		return nil, 0, 0, err
	}

	userIds := make([]int, 0, len(rows))
	for _, r := range rows {
		userIds = append(userIds, r.Id)
	}
	lastTokenUsed := make(map[int]int64, len(userIds))
	if len(userIds) > 0 {
		type tokRow struct {
			UserId       int
			AccessedTime int64
		}
		var toks []tokRow
		if err = DB.Model(&Token{}).
			Select("user_id, MAX(accessed_time) as accessed_time").
			Where("user_id IN ?", userIds).
			Group("user_id").
			Scan(&toks).Error; err != nil {
			return nil, 0, 0, err
		}
		for _, t := range toks {
			lastTokenUsed[t.UserId] = t.AccessedTime
		}
	}

	// 累计实付：只认 prepay（充值/对公/管理员实收入账）与 ar_settle（授信回款），
	// 与 fund_report 的营收口径一致。gift / credit_grant / adjust 的 cash_fen 恒为 0，
	// 但这里仍按 kind 过滤而不是只看 cash_fen > 0：口径由记账铁律定义，不依赖写入方守约。
	cashPaid := make(map[int]int64, len(userIds))
	if len(userIds) > 0 {
		type cashRow struct {
			UserId  int
			CashFen int64
		}
		var cashRows []cashRow
		if err = DB.Model(&FundEntry{}).
			Select("user_id, COALESCE(SUM(cash_fen), 0) as cash_fen").
			Where("user_id IN ? AND kind IN ?", userIds, []string{FundKindPrepay, FundKindARSettle}).
			Group("user_id").
			Scan(&cashRows).Error; err != nil {
			return nil, 0, 0, err
		}
		for _, cr := range cashRows {
			cashPaid[cr.UserId] = cr.CashFen
		}
	}

	result := make([]InviteeInfo, 0, len(rows))
	for _, r := range rows {
		lastUsed := r.LastLoginAt
		if tu := lastTokenUsed[r.Id]; tu > lastUsed {
			lastUsed = tu
		}
		result = append(result, InviteeInfo{
			Id:          r.Id,
			Username:    r.Username,
			Verified:    r.KycStatus == KYCStatusApproved || r.EnterpriseStatus == EnterpriseStatusApproved,
			CreatedAt:   r.CreatedAt,
			LastUsed:    lastUsed,
			CashPaidFen: cashPaid[r.Id],
		})
	}
	return result, total, verifiedTotal, nil
}

func (user *User) TransferAffQuotaToQuota(quota int) error {
	// 检查quota是否小于最小额度
	if quota < common.MinAffiliateTransferQuota {
		return fmt.Errorf("转移额度最小为%s！", logger.LogQuota(common.MinAffiliateTransferQuota))
	}

	// 开始数据库事务
	tx := DB.Begin()
	if tx.Error != nil {
		return tx.Error
	}
	defer tx.Rollback() // 确保在函数退出时事务能回滚

	// 加锁查询用户以确保数据一致性
	err := tx.Set("gorm:query_option", "FOR UPDATE").First(&user, user.Id).Error
	if err != nil {
		return err
	}

	// 再次检查用户的AffQuota是否足够
	if user.AffQuota < quota {
		return errors.New("邀请额度不足！")
	}

	// 更新用户额度
	user.AffQuota -= quota
	user.Quota += quota

	// 保存用户状态。积分两列 Omit，理由同 User.Update：Save 会整行回写，
	// 把上面 First 读到的旧 points_balance 覆盖掉并发扣费/发放的结果。
	// 注：上面的 gorm:query_option "FOR UPDATE" 在 GORM v2 下不生效（v1 遗留机制），
	// 所以这里读到的值本来就不是加锁值，更不能回写积分列。
	if err := tx.Omit("points_balance", "points_used").Save(user).Error; err != nil {
		return err
	}

	// 提交事务
	return tx.Commit().Error
}

func (user *User) Insert(inviterId int) error {
	var err error
	if user.Password != "" {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}
	applyNewUserRegisterGrant(user)
	// 注册礼分两路配置（QuotaForNewUser 与积分设置），运营可只发其一、都发或都不发。
	// 积分系统启用时两者都落进积分池，且**必须走 GrantPointsTx 建批次**——
	// 随 Create 一起落库的话这笔余额没有批次，下次 sync 会被当成 surplus。
	newUserPoints, newUserPointsQuota, pointsChannel, pointsExpireDays := newUserPointsGrantWithExpiry(
		inviterId, user.RegistrationMethod)
	user.PointsBalance = 0
	//user.SetAccessToken(common.GetUUID())
	user.AffCode = common.GetRandomString(4)
	// 持久化邀请关系：邮箱注册由 controller 预设 InviterId，但 GitHub/LinuxDO 走本函数时未预设。
	// 在此统一落库，保证被邀请人 inviter_id 正确、进「我邀请的用户」并在实名后触发邀请积分。
	user.InviterId = inviterId

	// 初始化用户设置，包括默认的边栏配置
	if user.Setting == "" {
		defaultSetting := dto.UserSetting{}
		// 这里暂时不设置SidebarModules，因为需要在用户创建后根据角色设置
		user.SetSetting(defaultSetting)
	}

	// ⚠️ 事务闭包里**只能**有 Create 与注册礼发放。后面那串步骤全部走包级 DB / LOG_DB，
	// 其中 createdUser.Update(false) 还会写同一行 users——放进闭包就会与事务抢行锁：
	// 连接池 > 1 时注册接口挂到锁超时（MySQL 默认 50 秒）后失败，连接池 = 1 时永久阻塞。
	// 见 docs/points-expiry-design.md §4.3。
	if err := DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(user).Error; err != nil {
			return err
		}
		return grantRegisterPointsTx(tx, user.Id, newUserPoints, newUserPointsQuota, pointsChannel, pointsExpireDays)
	}); err != nil {
		return err
	}

	// ↑ 提交之后才执行以下步骤
	// 用户创建成功后，根据角色初始化边栏配置
	// 需要重新获取用户以确保有正确的ID和Role
	var createdUser User
	if err := DB.Where("username = ?", user.Username).First(&createdUser).Error; err == nil {
		// 生成基于角色的默认边栏配置
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, newUserRegisterGrantLogLine())
	}
	// 额度与积分各记一条：两者是两个钱包，合成一条反而看不出哪份进了哪边。
	// 渠道奖励额度通常远高于默认值，日志里必须带上是哪个渠道给的，否则对账时
	// 只看见一个偏大的数字，查不出该记到谁的推广账上。
	if newUserPoints > 0 {
		RecordLog(user.Id, LogTypeSystem, newUserPointsLog(newUserPoints, pointsChannel)+
			PointsExpiryLogSuffix(ExpireAtDays(common.GetTimestamp(), pointsExpireDays)))
	}
	// 积分池的入账流水已在事务内由 GrantPointsTx 写过，这里只补积分系统未启用时的现金池那条。
	recordNewUserCashGrantEntry(user.Id, common.QuotaForNewUser)
	// 只要存在邀请人就记录邀请关系（aff_count++），与奖励解耦。
	// 邀请奖励改为被邀请人实名后发放积分（service.GrantKycPoints），此处不再发放任何额度。
	if inviterId != 0 {
		_ = inviteUser(inviterId)
	}
	return nil
}

// InsertWithTx inserts a new user within an existing transaction.
// This is used for OAuth registration where user creation and binding need to be atomic.
// Post-creation tasks (sidebar config, logs, inviter rewards) are handled after the transaction commits.
func (user *User) InsertWithTx(tx *gorm.DB, inviterId int) error {
	var err error
	if user.Password != "" {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}
	applyNewUserRegisterGrant(user)
	// 注册礼见 Insert 处注释；OAuth 路径同样在调用方事务内走 GrantPointsTx 建批次，
	// 积分数带给提交后的 FinalizeOAuthUserCreation 记日志
	newUserPoints, newUserPointsQuota, pointsChannel, pointsExpireDays := newUserPointsGrantWithExpiry(
		inviterId, user.RegistrationMethod)
	user.PointsBalance = 0
	user.newUserPointsGranted = newUserPoints
	user.newUserPointsChannel = pointsChannel
	user.newUserPointsExpireDays = pointsExpireDays
	user.AffCode = common.GetRandomString(4)
	// 持久化邀请关系：OAuth 注册路径构造 user 时未设 InviterId，须在此落库，
	// 否则被邀请人 inviter_id=0，既不出现在「我邀请的用户」，邀请人也拿不到实名后的邀请积分。
	user.InviterId = inviterId

	// 初始化用户设置
	if user.Setting == "" {
		defaultSetting := dto.UserSetting{}
		user.SetSetting(defaultSetting)
	}

	if err := tx.Create(user).Error; err != nil {
		return err
	}

	return grantRegisterPointsTx(tx, user.Id, newUserPoints, newUserPointsQuota, pointsChannel, pointsExpireDays)
}

// FinalizeOAuthUserCreation performs post-transaction tasks for OAuth user creation.
// This should be called after the transaction commits successfully.
func (user *User) FinalizeOAuthUserCreation(inviterId int) {
	// 用户创建成功后，根据角色初始化边栏配置
	var createdUser User
	if err := DB.Where("id = ?", user.Id).First(&createdUser).Error; err == nil {
		defaultSidebarConfig := generateDefaultSidebarConfigForRole(createdUser.Role)
		if defaultSidebarConfig != "" {
			currentSetting := createdUser.GetSetting()
			currentSetting.SidebarModules = defaultSidebarConfig
			createdUser.SetSetting(currentSetting)
			createdUser.Update(false)
			common.SysLog(fmt.Sprintf("为新用户 %s (角色: %d) 初始化边栏配置", createdUser.Username, createdUser.Role))
		}
	}

	if common.QuotaForNewUser > 0 {
		RecordLog(user.Id, LogTypeSystem, newUserRegisterGrantLogLine())
	}
	// 用 InsertWithTx 带过来的发放数（user 就是写库时那个实例），与 Insert 路径同源
	if user.newUserPointsGranted > 0 {
		RecordLog(user.Id, LogTypeSystem, newUserPointsLog(
			user.newUserPointsGranted, user.newUserPointsChannel)+
			PointsExpiryLogSuffix(ExpireAtDays(common.GetTimestamp(), user.newUserPointsExpireDays)))
	}
	// 同 Insert 路径：积分池的入账流水已在事务内由 GrantPointsTx 写过，
	// 这里只补积分系统未启用时的现金池那条。
	recordNewUserCashGrantEntry(user.Id, common.QuotaForNewUser)
	// 只要存在邀请人就记录邀请关系（aff_count++），与奖励解耦。
	// 邀请奖励改为被邀请人实名后发放积分（service.GrantKycPoints），此处不再发放任何额度。
	if inviterId != 0 {
		_ = inviteUser(inviterId)
	}
}

func (user *User) Update(updatePassword bool) error {
	var err error
	if updatePassword {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}
	newUser := *user
	DB.First(&user, user.Id)
	// 积分两列必须 Omit：newUser 是**调用方手里的旧快照**，整行 Updates 会把读取时的
	// points_balance / points_used 原样写回，覆盖掉这期间并发的扣费与发放（丢失更新）。
	// 积分列由积分批次机制事务内维护，任何整行回写都会绕过它：旧值偏高会在下次批次归属
	// 时表现为 surplus（用户凭空多分），旧值偏低会被归属成一笔消耗（用户少分，且余额与
	// 流水不符）。points_used 同理，由 AddUserPointsUsed 独占累加。
	// 全仓除注册路径外没有任何地方给这两个字段赋值，Omit 不会吞掉合法写入。
	// （quota / aff_points_earned 有同类问题，不在本次范围，见 docs/points-expiry-design.md §2.6）
	if err = DB.Model(user).Omit("points_balance", "points_used").Updates(newUser).Error; err != nil {
		return err
	}

	// Update cache
	return updateUserCache(*user)
}

func (user *User) Edit(updatePassword bool) error {
	var err error
	if updatePassword {
		user.Password, err = common.Password2Hash(user.Password)
		if err != nil {
			return err
		}
	}

	newUser := *user
	updates := map[string]interface{}{
		"username":     newUser.Username,
		"display_name": newUser.DisplayName,
		"group":        newUser.Group,
		"remark":       newUser.Remark,
	}
	if updatePassword {
		updates["password"] = newUser.Password
	}

	DB.First(&user, user.Id)
	if err = DB.Model(user).Updates(updates).Error; err != nil {
		return err
	}

	// Update cache
	return updateUserCache(*user)
}

func (user *User) ClearBinding(bindingType string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}

	bindingColumnMap := map[string]string{
		"email":    "email",
		"github":   "github_id",
		"discord":  "discord_id",
		"oidc":     "oidc_id",
		"wechat":   "wechat_id",
		"telegram": "telegram_id",
		"linuxdo":  "linux_do_id",
	}

	column, ok := bindingColumnMap[bindingType]
	if !ok {
		return errors.New("invalid binding type")
	}

	if err := DB.Model(&User{}).Where("id = ?", user.Id).Update(column, "").Error; err != nil {
		return err
	}

	if err := DB.Where("id = ?", user.Id).First(user).Error; err != nil {
		return err
	}

	return updateUserCache(*user)
}

func (user *User) Delete() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	// Cascade KYC soft-delete to keep the account-deletion lifecycle consistent:
	// user soft-deleted → user_kycs and user_kyc_images both soft-deleted.
	// Errors are non-fatal (audit data) — only log via the returned error from
	// the DB.Delete call below.
	if kyc, err := GetKYCByUserId(user.Id); err == nil {
		_ = SoftDeleteKYCImagesByKYCId(kyc.Id)
	}
	_ = DB.Where("user_id = ?", user.Id).Delete(&UserKYC{}).Error
	// Same soft-delete cascade for enterprise certification.
	if ent, err := GetEnterpriseByUserId(user.Id); err == nil {
		_ = SoftDeleteEnterpriseImagesByEnterpriseId(ent.Id)
	}
	_ = DB.Where("user_id = ?", user.Id).Delete(&UserEnterprise{}).Error
	// 企业主账户删除跟随处理：软删其全部子账户、硬删名下绑定记录（设计 §4.3 异常路径，逃生通道）。
	// 级联清理与主体软删包裹在单事务内：避免进程中途崩溃残留「绑定已删、主账户还在」的半状态。
	// 该用户若本身是子账户，一并硬删其作为 sub_user 的绑定，避免悬空绑定。
	if err := DB.Transaction(func(tx *gorm.DB) error {
		cascadeDeleteSubAccountsForParent(tx, user.Id)
		_ = tx.Where("sub_user_id = ?", user.Id).Delete(&SubAccountTokenBinding{}).Error
		return tx.Delete(user).Error
	}); err != nil {
		return err
	}

	// 清除缓存
	return invalidateUserCache(user.Id)
}

func (user *User) HardDelete() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	err := DB.Unscoped().Delete(user).Error
	return err
}

// ValidateAndFill check password & user status
func (user *User) ValidateAndFill() (err error) {
	// When querying with struct, GORM will only query with non-zero fields,
	// that means if your field's value is 0, '', false or other zero values,
	// it won't be used to build query conditions
	password := user.Password
	username := strings.TrimSpace(user.Username)
	if username == "" || password == "" {
		return ErrUserEmptyCredentials
	}
	// find by username or email
	err = DB.Where("username = ? OR email = ?", username, username).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrInvalidCredentials
		}
		return fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	okay := common.ValidatePasswordAndHash(password, user.Password)
	if !okay || user.Status != common.UserStatusEnabled {
		return ErrInvalidCredentials
	}
	return nil
}

func (user *User) FillUserById() error {
	if user.Id == 0 {
		return errors.New("id 为空！")
	}
	DB.Where(User{Id: user.Id}).First(user)
	return nil
}

func (user *User) FillUserByEmail() error {
	if user.Email == "" {
		return errors.New("email 为空！")
	}
	DB.Where(User{Email: user.Email}).First(user)
	return nil
}

func (user *User) FillUserByGitHubId() error {
	if user.GitHubId == "" {
		return errors.New("GitHub id 为空！")
	}
	DB.Where(User{GitHubId: user.GitHubId}).First(user)
	return nil
}

// UpdateGitHubId updates the user's GitHub ID (used for migration from login to numeric ID)
func (user *User) UpdateGitHubId(newGitHubId string) error {
	if user.Id == 0 {
		return errors.New("user id is empty")
	}
	return DB.Model(user).Update("github_id", newGitHubId).Error
}

func (user *User) FillUserByDiscordId() error {
	if user.DiscordId == "" {
		return errors.New("discord id 为空！")
	}
	DB.Where(User{DiscordId: user.DiscordId}).First(user)
	return nil
}

func (user *User) FillUserByOidcId() error {
	if user.OidcId == "" {
		return errors.New("oidc id 为空！")
	}
	DB.Where(User{OidcId: user.OidcId}).First(user)
	return nil
}

func (user *User) FillUserByWeChatId() error {
	if user.WeChatId == "" {
		return errors.New("WeChat id 为空！")
	}
	DB.Where(User{WeChatId: user.WeChatId}).First(user)
	return nil
}

func (user *User) FillUserByTelegramId() error {
	if user.TelegramId == "" {
		return errors.New("Telegram id 为空！")
	}
	err := DB.Where(User{TelegramId: user.TelegramId}).First(user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return errors.New("该 Telegram 账户未绑定")
	}
	return nil
}

func IsEmailAlreadyTaken(email string) bool {
	return DB.Unscoped().Where("email = ?", email).Find(&User{}).RowsAffected == 1
}

func IsWeChatIdAlreadyTaken(wechatId string) bool {
	return DB.Unscoped().Where("wechat_id = ?", wechatId).Find(&User{}).RowsAffected == 1
}

func IsGitHubIdAlreadyTaken(githubId string) bool {
	return DB.Unscoped().Where("github_id = ?", githubId).Find(&User{}).RowsAffected == 1
}

func IsDiscordIdAlreadyTaken(discordId string) bool {
	return DB.Unscoped().Where("discord_id = ?", discordId).Find(&User{}).RowsAffected == 1
}

func IsOidcIdAlreadyTaken(oidcId string) bool {
	return DB.Where("oidc_id = ?", oidcId).Find(&User{}).RowsAffected == 1
}

func IsTelegramIdAlreadyTaken(telegramId string) bool {
	return DB.Unscoped().Where("telegram_id = ?", telegramId).Find(&User{}).RowsAffected == 1
}

func ResetUserPasswordByEmail(email string, password string) error {
	if email == "" || password == "" {
		return errors.New("邮箱地址或密码为空！")
	}
	hashedPassword, err := common.Password2Hash(password)
	if err != nil {
		return err
	}
	err = DB.Model(&User{}).Where("email = ?", email).Update("password", hashedPassword).Error
	return err
}

func IsAdmin(userId int) bool {
	if userId == 0 {
		return false
	}
	var user User
	err := DB.Where("id = ?", userId).Select("role").Find(&user).Error
	if err != nil {
		common.SysLog("no such user " + err.Error())
		return false
	}
	return user.Role >= common.RoleAdminUser
}

//// IsUserEnabled checks user status from Redis first, falls back to DB if needed
//func IsUserEnabled(id int, fromDB bool) (status bool, err error) {
//	defer func() {
//		// Update Redis cache asynchronously on successful DB read
//		if shouldUpdateRedis(fromDB, err) {
//			gopool.Go(func() {
//				if err := updateUserStatusCache(id, status); err != nil {
//					common.SysError("failed to update user status cache: " + err.Error())
//				}
//			})
//		}
//	}()
//	if !fromDB && common.RedisEnabled {
//		// Try Redis first
//		status, err := getUserStatusCache(id)
//		if err == nil {
//			return status == common.UserStatusEnabled, nil
//		}
//		// Don't return error - fall through to DB
//	}
//	fromDB = true
//	var user User
//	err = DB.Where("id = ?", id).Select("status").Find(&user).Error
//	if err != nil {
//		return false, err
//	}
//
//	return user.Status == common.UserStatusEnabled, nil
//}

func ValidateAccessToken(token string) (*User, error) {
	if token == "" {
		return nil, nil
	}
	token = strings.Replace(token, "Bearer ", "", 1)
	user := &User{}
	err := DB.Where("access_token = ?", token).First(user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %v", ErrDatabase, err)
	}
	return user, nil
}

// GetUserQuota gets quota from Redis first, falls back to DB if needed
func GetUserQuota(id int, fromDB bool) (quota int, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := updateUserQuotaCache(id, quota); err != nil {
					common.SysLog("failed to update user quota cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		quota, err := getUserQuotaCache(id)
		if err == nil {
			return quota, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select("quota").Find(&quota).Error
	if err != nil {
		return 0, err
	}

	return quota, nil
}

func GetUserUsedQuota(id int) (quota int, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("used_quota").Find(&quota).Error
	return quota, err
}

func GetUserEmail(id int) (email string, err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Select("email").Find(&email).Error
	return email, err
}

// GetUserGroup gets group from Redis first, falls back to DB if needed
func GetUserGroup(id int, fromDB bool) (group string, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := updateUserGroupCache(id, group); err != nil {
					common.SysLog("failed to update user group cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		group, err := getUserGroupCache(id)
		if err == nil {
			return group, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select(commonGroupCol).Find(&group).Error
	if err != nil {
		return "", err
	}

	return group, nil
}

// GetUserSetting gets setting from Redis first, falls back to DB if needed
func GetUserSetting(id int, fromDB bool) (settingMap dto.UserSetting, err error) {
	var setting string
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := updateUserSettingCache(id, setting); err != nil {
					common.SysLog("failed to update user setting cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		setting, err := getUserSettingCache(id)
		if err == nil {
			return setting, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	// can be nil setting
	var safeSetting sql.NullString
	err = DB.Model(&User{}).Where("id = ?", id).Select("setting").Find(&safeSetting).Error
	if err != nil {
		return settingMap, err
	}
	if safeSetting.Valid {
		setting = safeSetting.String
	} else {
		setting = ""
	}
	userBase := &UserBase{
		Setting: setting,
	}
	return userBase.GetSetting(), nil
}

func IncreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	gopool.Go(func() {
		err := cacheIncrUserQuota(id, int64(quota))
		if err != nil {
			common.SysLog("failed to increase user quota: " + err.Error())
		}
	})
	if !db && common.BatchUpdateEnabled && !hasCreditLine(id) {
		addNewRecord(BatchUpdateTypeUserQuota, id, quota)
		return nil
	}
	return increaseUserQuota(id, quota)
}

// hasCreditLine 授信用户的 quota 写入不走批量队列。
//
// SettleOverdraftToCredit 读 DB 里的 quota 决定结转多少；队列里还没落库的补扣/退款
// 会让它读到旧值——生产上同一刷新周期内两笔结算，后一笔读到 0、整笔漏结转，
// 透支永久停在负 quota 里、credit_used 少记。直写只对授信用户开，普通用户写库量不变。
//
// 只读 credit_limit 一个字段、且不回填缓存：这里在每次批量写入前都会调用，
// 走 GetUserCache 会在未命中时读整行并整行回填（回填的 quota 是尚未刷新的旧值）。
// 读不到时按授信处理：多一次直写无害，漏结转有害。
func hasCreditLine(id int) bool {
	if common.RedisEnabled {
		if v, err := common.RedisHGetField(getUserCacheKey(id), "CreditLimit"); err == nil {
			if limit, perr := strconv.ParseInt(v, 10, 64); perr == nil {
				return limit > 0
			}
		}
	}
	var limit int64
	if err := DB.Model(&User{}).Where("id = ?", id).Select("credit_limit").Scan(&limit).Error; err != nil {
		return true
	}
	return limit > 0
}

func increaseUserQuota(id int, quota int) (err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Update("quota", gorm.Expr("quota + ?", quota)).Error
	if err != nil {
		return err
	}
	return err
}

func DecreaseUserQuota(id int, quota int, db bool) (err error) {
	if quota < 0 {
		return errors.New("quota 不能为负数！")
	}
	gopool.Go(func() {
		err := cacheDecrUserQuota(id, int64(quota))
		if err != nil {
			common.SysLog("failed to decrease user quota: " + err.Error())
		}
	})
	if !db && common.BatchUpdateEnabled && !hasCreditLine(id) {
		addNewRecord(BatchUpdateTypeUserQuota, id, -quota)
		return nil
	}
	return decreaseUserQuota(id, quota)
}

func decreaseUserQuota(id int, quota int) (err error) {
	err = DB.Model(&User{}).Where("id = ?", id).Update("quota", gorm.Expr("quota - ?", quota)).Error
	if err != nil {
		return err
	}
	return err
}

// TryDecreaseUserQuota 条件扣减钱包：仅当余额充足才扣（WHERE quota >= ?），
// RowsAffected==1 视为成功。直击 DB 权威值（不走批量队列），成功后异步同步缓存，
// 镜像 TryDecreaseUserPoints。供混扣预扣用——积分被并发抢光后钱包只承担自身
// 余额内的部分，不为积分的承诺透支；纯钱包路径与结算补扣保持原有无条件语义。
func TryDecreaseUserQuota(id int, quota int) (ok bool, err error) {
	if quota <= 0 {
		return true, nil
	}
	result := DB.Model(&User{}).
		Where("id = ? AND quota >= ?", id, quota).
		Update("quota", gorm.Expr("quota - ?", quota))
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, nil
	}
	gopool.Go(func() {
		if err := cacheDecrUserQuota(id, int64(quota)); err != nil {
			common.SysLog("failed to sync user quota cache after TryDecrease: " + err.Error())
		}
	})
	return true, nil
}

func DeltaUpdateUserQuota(id int, delta int) (err error) {
	if delta == 0 {
		return nil
	}
	if delta > 0 {
		return IncreaseUserQuota(id, delta, false)
	} else {
		return DecreaseUserQuota(id, -delta, false)
	}
}

//func GetRootUserEmail() (email string) {
//	DB.Model(&User{}).Where("role = ?", common.RoleRootUser).Select("email").Find(&email)
//	return email
//}

func GetRootUser() (user *User) {
	DB.Where("role = ?", common.RoleRootUser).First(&user)
	return user
}

func UpdateUserLastLoginAt(id int) {
	if err := DB.Model(&User{}).Where("id = ?", id).Update("last_login_at", common.GetTimestamp()).Error; err != nil {
		common.SysLog("failed to update user last_login_at: " + err.Error())
	}
}

func UpdateUserUsedQuotaAndRequestCount(id int, quota int) {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		addNewRecord(BatchUpdateTypeRequestCount, id, 1)
		return
	}
	updateUserUsedQuotaAndRequestCount(id, quota, 1)
}

func updateUserUsedQuotaAndRequestCount(id int, quota int, count int) {
	err := DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"used_quota":    gorm.Expr("used_quota + ?", quota),
			"request_count": gorm.Expr("request_count + ?", count),
		},
	).Error
	if err != nil {
		common.SysLog("failed to update user used quota and request count: " + err.Error())
		return
	}

	//// 更新缓存
	//if err := invalidateUserCache(id); err != nil {
	//	common.SysError("failed to invalidate user cache: " + err.Error())
	//}
}

// UpdateUserUsedQuotaOnly 只调整已用额度，不动请求次数。
//
// 用于异步任务的差额回冲：提交时按**预扣额**记过一次 used_quota + request_count，
// 完成时实收若低于预扣，必须把多记的部分冲回去，但那一次请求已经计过数、不能重复计。
// 传负数即回冲。
func UpdateUserUsedQuotaOnly(id int, quota int) {
	if common.BatchUpdateEnabled {
		addNewRecord(BatchUpdateTypeUsedQuota, id, quota)
		return
	}
	updateUserUsedQuota(id, quota)
}

func updateUserUsedQuota(id int, quota int) {
	err := DB.Model(&User{}).Where("id = ?", id).Updates(
		map[string]interface{}{
			"used_quota": gorm.Expr("used_quota + ?", quota),
		},
	).Error
	if err != nil {
		common.SysLog("failed to update user used quota: " + err.Error())
	}
}

func updateUserRequestCount(id int, count int) {
	err := DB.Model(&User{}).Where("id = ?", id).Update("request_count", gorm.Expr("request_count + ?", count)).Error
	if err != nil {
		common.SysLog("failed to update user request count: " + err.Error())
	}
}

// GetUsernameById gets username from Redis first, falls back to DB if needed
func GetUsernameById(id int, fromDB bool) (username string, err error) {
	defer func() {
		// Update Redis cache asynchronously on successful DB read
		if shouldUpdateRedis(fromDB, err) {
			gopool.Go(func() {
				if err := updateUserNameCache(id, username); err != nil {
					common.SysLog("failed to update user name cache: " + err.Error())
				}
			})
		}
	}()
	if !fromDB && common.RedisEnabled {
		username, err := getUserNameCache(id)
		if err == nil {
			return username, nil
		}
		// Don't return error - fall through to DB
	}
	fromDB = true
	err = DB.Model(&User{}).Where("id = ?", id).Select("username").Find(&username).Error
	if err != nil {
		return "", err
	}

	return username, nil
}

func IsLinuxDOIdAlreadyTaken(linuxDOId string) bool {
	var user User
	err := DB.Unscoped().Where("linux_do_id = ?", linuxDOId).First(&user).Error
	return !errors.Is(err, gorm.ErrRecordNotFound)
}

func (user *User) FillUserByLinuxDOId() error {
	if user.LinuxDOId == "" {
		return errors.New("linux do id is empty")
	}
	err := DB.Where("linux_do_id = ?", user.LinuxDOId).First(user).Error
	return err
}

func RootUserExists() bool {
	var user User
	err := DB.Where("role = ?", common.RoleRootUser).First(&user).Error
	if err != nil {
		return false
	}
	return true
}

// recordNewUserGrantEntries 为注册礼补记流水（注册额度 + 注册赠分）。
//
// 两份都是赠送（CashFen=0，不计营收）。幂等键用 userId——一个用户只注册一次。
// 额度与积分分两条：它们进的是两个钱包，合成一条就看不出哪份落在哪边，
// 而「现金池里混了多少赠送」正是资金对账要回答的问题。
//
// recordNewUserCashGrantEntry 注册礼里**现金池**那一条流水。
//
// 积分池的两条（register-quota / register-points）已在注册事务内由 GrantPointsTx
// 与余额、批次一起写入，这里再写一次会撞唯一键（也因此不能写成 best-effort）。
// 积分系统未启用时注册礼仍进现金池（applyNewUserRegisterGrant），那条保持提交后补记。
func recordNewUserCashGrantEntry(userId int, quotaGranted int) {
	if quotaGranted <= 0 {
		return
	}
	account := newUserRegisterGrantAccount()
	if account != FundAccountCash {
		return
	}
	RecordFundEntry(&FundEntry{
		UserId:     userId,
		Account:    account,
		Kind:       FundKindGift,
		QuotaDelta: int64(quotaGranted),
		CashFen:    0,
		Source:     FundSourceRegister,
		RefType:    FundRefUser,
		RefId:      fmt.Sprintf("register-quota:%d", userId),
	})
}

// newUserPointsGrantWithExpiry 返回注册赠分及其到期天数。
//
// 命中渠道规则或按注册方式规则时用该规则自己的 ExpireDays（0 就是永不过期，
// 不回落默认值——0 一律表示永不过期，这是全局无二义约定），旧全局兜底用
// NewUserExpireDays。
func newUserPointsGrantWithExpiry(inviterId int, method string) (points, quota int, channel string, expireDays int) {
	return NewUserPointsGrantForMethod(inviterId, method)
}

// grantRegisterPointsTx 在注册事务内发放注册礼的两笔积分。
//
// 两笔分别对应历史口径的两条流水：QuotaForNewUser 折入的部分（register-quota）
// 与注册赠分（register-points，命中渠道规则或按注册方式规则时改用规则额度）。它们进的是
// 同一个积分池，所以各自建一条批次、各自一条流水——合成一笔就看不出哪份钱是哪个
// 活动发的，而「渠道奖励发出去多少」正是运营要看的。
func grantRegisterPointsTx(tx *gorm.DB, userId int, points int, pointsQuota int, channel string, expireDays int) error {
	ps := operation_setting.GetPointsSetting()
	if !ps.Enabled {
		return nil
	}
	now := common.GetTimestamp()

	if common.QuotaForNewUser > 0 {
		// 幂等键可能已被「上一个用过同一个 id 的、已被硬删的用户」占着（id 复用）。
		// PointsUserRefId 会退化成带发放时刻的键，而不是让整个注册失败。
		refId := PointsUserRefId("register-quota", userId, now, tx)
		if _, err := GrantPointsTx(tx, PointsGrant{
			UserId:    userId,
			Quota:     int64(common.QuotaForNewUser),
			Source:    FundSourceRegister,
			RefId:     refId,
			ExpiresAt: ExpireAtDays(now, ps.NewUserExpireDays),
			Now:       now,
			Fund: FundEntry{
				Kind: FundKindGift, Source: FundSourceRegister,
				RefType: FundRefUser, RefId: refId,
			},
		}); err != nil {
			return err
		}
	}

	if points > 0 && pointsQuota > 0 {
		refId := PointsUserRefId("register-points", userId, now, tx)
		if _, err := GrantPointsTx(tx, PointsGrant{
			UserId:    userId,
			Quota:     int64(pointsQuota),
			Source:    FundSourceRegister,
			RefId:     refId,
			ExpiresAt: ExpireAtDays(now, expireDays),
			Now:       now,
			Fund: FundEntry{
				Kind: FundKindGift, Source: FundSourceRegister,
				RefType: FundRefUser, RefId: refId, Remark: channel,
			},
		}); err != nil {
			return err
		}
	}
	return nil
}

// applyNewUserRegisterGrant 决定注册礼落到哪个钱包。
//
// 赠送一律走积分池：发进 User.Quota（现金池）会让资金对账的「真实入账」虚高，
// 与签到、兑换码已收敛的口径一致。
//
// 积分系统未启用时保持原样发额度——那种部署里整个赠送体系不存在，
// 收敛过去等于把注册礼作废（积分不可用），与签到/兑换码的降级逻辑同理。
//
// 积分系统启用时这里**只**做「不发额度」的决定：积分那部分必须由 grantRegisterPointsTx
// 走 GrantPointsTx 建批次。随 Create 一起落库会让这笔余额没有批次，下次 sync 直接
// 表现为 surplus（用户凭空多分）。
func applyNewUserRegisterGrant(user *User) {
	if common.QuotaForNewUser <= 0 {
		return
	}
	if operation_setting.GetPointsSetting().Enabled {
		return
	}
	user.Quota = common.QuotaForNewUser
}

// newUserRegisterGrantAccount 注册礼额度实际落到的账户，供流水记账取用。
func newUserRegisterGrantAccount() string {
	if operation_setting.GetPointsSetting().Enabled {
		return FundAccountPoints
	}
	return FundAccountCash
}

// newUserRegisterGrantLogLine 注册礼的日志文案（含有效期后缀），两条注册路径共用。
//
// 有效期只在**积分系统启用时**才该出现：关闭时这笔进的是现金余额
// （applyNewUserRegisterGrant），根本不会过期，写上「有效期至 MM-DD」会让人
// 误以为它也会作废。
func newUserRegisterGrantLogLine() string {
	line := newUserRegisterGrantLog()
	ps := operation_setting.GetPointsSetting()
	if !ps.Enabled {
		return line
	}
	return line + PointsExpiryLogSuffix(ExpireAtDays(common.GetTimestamp(), ps.NewUserExpireDays))
}

// newUserRegisterGrantLog 注册礼的日志文案，口径跟随实际落点：
// 进积分池就按积分数展示，进现金池才按额度展示。两者数字量级差约 685 倍，
// 用错口径会让运营在日志里看到一个完全对不上的数。
func newUserRegisterGrantLog() string {
	if operation_setting.GetPointsSetting().Enabled {
		return fmt.Sprintf("新用户注册赠送 %d 积分", common.QuotaToPoints(common.QuotaForNewUser))
	}
	return fmt.Sprintf("新用户注册赠送 %s", logger.LogQuota(common.QuotaForNewUser))
}

// closeFundAccountTx 账户硬删除时冲销其余额，保持资金对账自洽（见 FundKindClosed）。
// 失败只吞不阻断：删号是管理员的显式操作，不该因记账失败而中断；漏冲的后果是
// 自洽校验报一次不平，有告警可查。
func closeFundAccountTx(tx *gorm.DB, userId, quota, points int) {
	if quota != 0 {
		_, _ = insertFundEntryTx(tx, &FundEntry{
			UserId: userId, Account: FundAccountCash, Kind: FundKindClosed,
			QuotaDelta: -int64(quota), CashFen: 0,
			Source:  FundSourceAdminAdjust,
			RefType: FundRefUser, RefId: fmt.Sprintf("closed-cash:%d", userId),
			Remark: "账户硬删除冲销",
		})
	}
	if points != 0 {
		_, _ = insertFundEntryTx(tx, &FundEntry{
			UserId: userId, Account: FundAccountPoints, Kind: FundKindClosed,
			QuotaDelta: -int64(points), CashFen: 0,
			Source:  FundSourceAdminAdjust,
			RefType: FundRefUser, RefId: fmt.Sprintf("closed-points:%d", userId),
			Remark: "账户硬删除冲销",
		})
	}
}
