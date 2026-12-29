package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// expired_time 是后加的列；历史兑换码可能仍是 NULL。不能被抢占条件误判为已使用。
func TestRedeem_LegacyNullExpiredTime(t *testing.T) {
	truncateTables(t)
	require.NoError(t, DB.Create(&User{
		Id: 312, Username: "redeem_null_expiry", Role: 1, Status: 1,
	}).Error)
	const key = "legacy-null-expiry-000000000001"
	redemption := &Redemption{
		UserId:     1,
		Key:        key,
		Status:     common.RedemptionCodeStatusEnabled,
		Name:       "legacy-null-expiry",
		Quota:      5000,
		RewardType: RedemptionRewardQuota,
	}
	require.NoError(t, DB.Create(redemption).Error)
	require.NoError(t, DB.Model(&Redemption{}).Where("id = ?", redemption.Id).
		UpdateColumn("expired_time", gorm.Expr("NULL")).Error)

	var nullCount int64
	require.NoError(t, DB.Model(&Redemption{}).
		Where("id = ? AND expired_time IS NULL", redemption.Id).Count(&nullCount).Error)
	require.EqualValues(t, 1, nullCount, "前置条件：该历史码的 expired_time 为 NULL")

	quota, rewardType, err := Redeem(key, 312)
	require.NoError(t, err)
	require.Equal(t, 5000, quota)
	require.Equal(t, RedemptionRewardQuota, rewardType)
	_, userQuota := redeemBalances(t, 312)
	require.Equal(t, 5000, userQuota)
}

func TestRedeem_ExpiredCodeStillRejected(t *testing.T) {
	truncateTables(t)
	require.NoError(t, DB.Create(&User{
		Id: 313, Username: "redeem_expired", Role: 1, Status: 1,
	}).Error)
	const key = "expired-legacy-code-0000000001"
	redemption := &Redemption{
		UserId:      1,
		Key:         key,
		Status:      common.RedemptionCodeStatusEnabled,
		Name:        "expired",
		Quota:       5000,
		RewardType:  RedemptionRewardQuota,
		ExpiredTime: common.GetTimestamp() - 10,
	}
	require.NoError(t, DB.Create(redemption).Error)

	_, _, err := Redeem(key, 313)
	require.Error(t, err)
	_, userQuota := redeemBalances(t, 313)
	require.Zero(t, userQuota)
	var stored Redemption
	require.NoError(t, DB.First(&stored, redemption.Id).Error)
	require.Equal(t, common.RedemptionCodeStatusEnabled, stored.Status)
}
