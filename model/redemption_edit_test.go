package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestRedemptionUpdate_DoesNotOverwriteRedeemedState(t *testing.T) {
	truncateTables(t)
	redemption := &Redemption{
		UserId:     1,
		Key:        "edit-race-redemption-000000001",
		Status:     common.RedemptionCodeStatusEnabled,
		Name:       "old-name",
		Quota:      5000,
		RewardType: RedemptionRewardQuota,
	}
	require.NoError(t, DB.Create(redemption).Error)

	// 管理员先读到未使用状态。
	stale, err := GetRedemptionById(redemption.Id)
	require.NoError(t, err)
	require.Equal(t, common.RedemptionCodeStatusEnabled, stale.Status)

	// 用户在此期间完成兑换。
	redeemedAt := common.GetTimestamp()
	require.NoError(t, DB.Model(&Redemption{}).Where("id = ?", redemption.Id).
		Updates(map[string]interface{}{
			"status":        common.RedemptionCodeStatusUsed,
			"redeemed_time": redeemedAt,
			"used_user_id":  314,
		}).Error)

	// 管理员随后保存名称、面额、有效期；不能用旧快照覆盖领取状态。
	stale.Name = "new-name"
	stale.Quota = 6000
	stale.ExpiredTime = redeemedAt + 3600
	require.NoError(t, stale.Update())

	stored, err := GetRedemptionById(redemption.Id)
	require.NoError(t, err)
	require.Equal(t, "new-name", stored.Name)
	require.Equal(t, 6000, stored.Quota)
	require.Equal(t, redeemedAt+3600, stored.ExpiredTime)
	require.Equal(t, common.RedemptionCodeStatusUsed, stored.Status)
	require.Equal(t, redeemedAt, stored.RedeemedTime)
	require.Equal(t, 314, stored.UsedUserId)
}

func TestRedemptionUpdateStatus_DoesNotOverrideUsed(t *testing.T) {
	truncateTables(t)
	used := &Redemption{
		UserId:       1,
		Key:          "status-locked-redemption-000001",
		Status:       common.RedemptionCodeStatusUsed,
		Name:         "used",
		Quota:        5000,
		RewardType:   RedemptionRewardQuota,
		UsedUserId:   314,
		RedeemedTime: common.GetTimestamp(),
	}
	require.NoError(t, DB.Create(used).Error)
	used.Status = common.RedemptionCodeStatusDisabled
	require.Error(t, used.UpdateStatus())

	stored, err := GetRedemptionById(used.Id)
	require.NoError(t, err)
	require.Equal(t, common.RedemptionCodeStatusUsed, stored.Status)

	unused := &Redemption{
		UserId:     1,
		Key:        "status-change-redemption-000001",
		Status:     common.RedemptionCodeStatusEnabled,
		Name:       "unused",
		Quota:      5000,
		RewardType: RedemptionRewardQuota,
	}
	require.NoError(t, DB.Create(unused).Error)
	unused.Status = common.RedemptionCodeStatusDisabled
	require.NoError(t, unused.UpdateStatus())
	stored, err = GetRedemptionById(unused.Id)
	require.NoError(t, err)
	require.Equal(t, common.RedemptionCodeStatusDisabled, stored.Status)
}
