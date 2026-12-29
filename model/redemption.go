package model

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"gorm.io/gorm"
)

// 兑换码奖励类型
const (
	RedemptionRewardQuota  = "quota"  // 充额度（默认，向后兼容）
	RedemptionRewardPoints = "points" // 充积分
)

type Redemption struct {
	Id           int            `json:"id"`
	UserId       int            `json:"user_id"`
	Key          string         `json:"key" gorm:"type:char(32);uniqueIndex"`
	Status       int            `json:"status" gorm:"default:1"`
	Name         string         `json:"name" gorm:"index"`
	Quota        int            `json:"quota" gorm:"default:100"`                            // 面值(quota unit)，积分码也存 quota unit
	RewardType   string         `json:"reward_type" gorm:"type:varchar(20);default:'quota'"` // 奖励类型，历史码默认按额度
	CreatedTime  int64          `json:"created_time" gorm:"bigint"`
	RedeemedTime int64          `json:"redeemed_time" gorm:"bigint"`
	Count        int            `json:"count" gorm:"-:all"` // only for api request
	UsedUserId   int            `json:"used_user_id"`
	UsedUsername string         `json:"used_username" gorm:"-"`
	UsedEmail    string         `json:"used_email" gorm:"-"`
	DeletedAt    gorm.DeletedAt `gorm:"index"`
	ExpiredTime  int64          `json:"expired_time" gorm:"bigint"` // 兑换码本身的过期时间，0 表示不过期
	// PointsExpireDays 兑入积分的有效期（天），仅 reward_type=points 生效，0 = 永不过期。
	// 与上面的 ExpiredTime 是两回事：那个管「这张码什么时候不能兑」，这个管
	// 「兑进来的积分什么时候作废」。卖出去的码不设有效期（默认 0）。
	PointsExpireDays int `json:"points_expire_days" gorm:"default:0"`
}

func GetAllRedemptions(startIdx int, num int) (redemptions []*Redemption, total int64, err error) {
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

	// 获取总数
	err = tx.Model(&Redemption{}).Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 获取分页数据
	err = tx.Order("id desc").Limit(num).Offset(startIdx).Find(&redemptions).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// 提交事务
	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	FillRedemptionUsedUserInfo(redemptions)
	return redemptions, total, nil
}

func SearchRedemptions(keyword string, startIdx int, num int) (redemptions []*Redemption, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	// Build query based on keyword type
	query := tx.Model(&Redemption{})

	// Only try to convert to ID if the string represents a valid integer
	if id, err := strconv.Atoi(keyword); err == nil {
		query = query.Where("id = ? OR name LIKE ?", id, keyword+"%")
	} else {
		query = query.Where("name LIKE ?", keyword+"%")
	}

	// Get total count
	err = query.Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated data
	err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&redemptions).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	FillRedemptionUsedUserInfo(redemptions)
	return redemptions, total, nil
}

// FillRedemptionUsedUserInfo 批量填充兑换人的登录账号和邮箱，供管理员查看兑换记录。
// 一条 IN 查询解决，避免逐行补用户信息造成 N+1；瞬态字段不入库。
func FillRedemptionUsedUserInfo(redemptions []*Redemption) {
	userIds := make([]int, 0)
	seen := make(map[int]struct{})
	for _, r := range redemptions {
		if r != nil && r.UsedUserId > 0 {
			if _, ok := seen[r.UsedUserId]; !ok {
				seen[r.UsedUserId] = struct{}{}
				userIds = append(userIds, r.UsedUserId)
			}
		}
	}
	if len(userIds) == 0 {
		return
	}
	type row struct {
		Id       int
		Username string
		Email    string
	}
	var rows []row
	// Unscoped：用户注销后兑换记录仍需保留可追溯的账号和邮箱。
	if err := DB.Unscoped().Model(&User{}).Select("id, username, email").
		Where("id IN ?", userIds).Scan(&rows).Error; err != nil {
		common.SysLog("failed to fill redemption used user info: " + err.Error())
		return
	}
	userMap := make(map[int]row, len(rows))
	for _, r := range rows {
		userMap[r.Id] = r
	}
	for _, redemption := range redemptions {
		if redemption == nil || redemption.UsedUserId <= 0 {
			continue
		}
		if user, ok := userMap[redemption.UsedUserId]; ok {
			redemption.UsedUsername = user.Username
			redemption.UsedEmail = user.Email
		}
	}
}

func GetRedemptionById(id int) (*Redemption, error) {
	if id == 0 {
		return nil, errors.New("id 为空！")
	}
	redemption := Redemption{Id: id}
	var err error = nil
	err = DB.First(&redemption, "id = ?", id).Error
	return &redemption, err
}

// Redeem 兑换成功后返回面值(quota unit)与奖励类型(rewardType)，
// 供接口层区分「充额度 / 充积分」——前端弹窗文案与本地余额更新按类型分支。
func Redeem(key string, userId int) (quota int, rewardType string, err error) {
	if key == "" {
		return 0, "", errors.New("未提供兑换码")
	}
	if userId == 0 {
		return 0, "", errors.New("无效的 user id")
	}
	redemption := &Redemption{}

	keyCol := "`key`"
	if common.UsingPostgreSQL {
		keyCol = `"key"`
	}
	common.RandomSleep()
	err = DB.Transaction(func(tx *gorm.DB) error {
		err := tx.Set("gorm:query_option", "FOR UPDATE").Where(keyCol+" = ?", key).First(redemption).Error
		if err != nil {
			return errors.New("无效的兑换码")
		}
		if redemption.Status != common.RedemptionCodeStatusEnabled {
			return errors.New("该兑换码已被使用")
		}
		if redemption.ExpiredTime != 0 && redemption.ExpiredTime < common.GetTimestamp() {
			return errors.New("该兑换码已过期")
		}
		// 总开关关闭禁兑积分码（§8.5，与创建侧禁建对称）；事务回滚后码保持未使用，
		// 恢复开关后仍可兑（存量积分保留原则的对称面）
		if redemption.RewardType == RedemptionRewardPoints && !operation_setting.GetPointsSetting().Enabled {
			return errors.New("积分系统已关闭，无法兑换积分码")
		}
		// 注意：此处刻意不做 RequireKyc/IsUserPointsEligible 检查——码是用户主动持有的，
		// 拒兑等于没收。RequireKyc 只是发放侧（签到、邀请人赠分）的门，兑入与使用都不设门。
		// 入账流水。兑换码是赠送物（CashFen=0，不计营收）——即使是卖出去的码，收入也已在
		// 售卖那一刻由支付流水记过，这里再记一次就是重复确认收入。
		// 幂等键取兑换码 id：一张码只能兑一次（Status 已置 used），天然唯一。
		redemptionRefId := strconv.Itoa(redemption.Id)
		if redemption.RewardType == RedemptionRewardPoints {
			// 积分码：余额、批次、流水一起走 GrantPointsTx。裸写 points_balance 会让这笔
			// 余额没有批次，下次 sync 直接表现为 surplus。
			now := common.GetTimestamp()
			if _, err := GrantPointsTx(tx, PointsGrant{
				UserId:    userId,
				Quota:     int64(redemption.Quota),
				Source:    FundSourceRedemption,
				RefId:     redemptionRefId,
				ExpiresAt: ExpireAtDays(now, redemption.PointsExpireDays),
				Now:       now,
				Fund: FundEntry{
					Kind: FundKindGift, Source: FundSourceRedemption,
					RefType: FundRefRedemption, RefId: redemptionRefId,
					Remark: redemption.Name,
				},
			}); err != nil {
				return err
			}
		} else {
			if err := tx.Model(&User{}).Where("id = ?", userId).
				Update("quota", gorm.Expr("quota + ?", redemption.Quota)).Error; err != nil {
				return err
			}
			if _, err := insertFundEntryTx(tx, &FundEntry{
				UserId:     userId,
				Account:    FundAccountCash,
				Kind:       FundKindGift,
				QuotaDelta: int64(redemption.Quota),
				CashFen:    0,
				Source:     FundSourceRedemption,
				RefType:    FundRefRedemption,
				RefId:      redemptionRefId,
				Remark:     redemption.Name,
			}); err != nil {
				return err
			}
		}
		redemption.RedeemedTime = common.GetTimestamp()
		redemption.Status = common.RedemptionCodeStatusUsed
		redemption.UsedUserId = userId
		err = tx.Save(redemption).Error
		return err
	})
	if err != nil {
		common.SysError("redemption failed: " + err.Error())
		return 0, "", ErrRedeemFailed
	}
	if redemption.RewardType == RedemptionRewardPoints {
		// 积分走 Redis-first 热路径，兑换后失效缓存下次回源，避免读到旧值
		_ = InvalidateUserCache(userId)
		RecordLog(userId, LogTypeTopup, fmt.Sprintf("通过兑换码获得 %d 积分，兑换码ID %d",
			common.QuotaToPoints(redemption.Quota), redemption.Id)+
			PointsExpiryLogSuffix(ExpireAtDays(redemption.RedeemedTime, redemption.PointsExpireDays)))
	} else {
		RecordLog(userId, LogTypeTopup, fmt.Sprintf("通过兑换码充值 %s，兑换码ID %d", logger.LogQuotaShort(redemption.Quota), redemption.Id))
	}
	return redemption.Quota, redemption.RewardType, nil
}

func (redemption *Redemption) Insert() error {
	var err error
	err = DB.Create(redemption).Error
	return err
}

func (redemption *Redemption) SelectUpdate() error {
	// This can update zero values
	return DB.Model(redemption).Select("redeemed_time", "status").Updates(redemption).Error
}

// Update Make sure your token's fields is completed, because this will update non-zero values
func (redemption *Redemption) Update() error {
	var err error
	err = DB.Model(redemption).Select("name", "status", "quota", "redeemed_time", "expired_time", "points_expire_days").Updates(redemption).Error
	return err
}

func (redemption *Redemption) Delete() error {
	var err error
	err = DB.Delete(redemption).Error
	return err
}

func DeleteRedemptionById(id int) (err error) {
	if id == 0 {
		return errors.New("id 为空！")
	}
	redemption := Redemption{Id: id}
	err = DB.Where(redemption).First(&redemption).Error
	if err != nil {
		return err
	}
	return redemption.Delete()
}

func DeleteInvalidRedemptions() (int64, error) {
	now := common.GetTimestamp()
	result := DB.Where("status IN ? OR (status = ? AND expired_time != 0 AND expired_time < ?)", []int{common.RedemptionCodeStatusUsed, common.RedemptionCodeStatusDisabled}, common.RedemptionCodeStatusEnabled, now).Delete(&Redemption{})
	return result.RowsAffected, result.Error
}
