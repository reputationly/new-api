package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestRedemptionQueries_FillUsedUserInfo(t *testing.T) {
	truncateTables(t)
	require.NoError(t, DB.Create(&User{
		Id:       701,
		Username: "redeemer_account",
		Email:    "redeemer@example.com",
		AffCode:  "aff_redeemer_701",
		Role:     1,
		Status:   1,
	}).Error)
	require.NoError(t, DB.Create(&User{
		Id:       702,
		Username: "deleted_account",
		Email:    "deleted@example.com",
		AffCode:  "aff_deleted_702",
		Role:     1,
		Status:   1,
	}).Error)
	require.NoError(t, DB.Delete(&User{}, 702).Error)

	require.NoError(t, DB.Create(&Redemption{
		Id: 801, UserId: 1, Key: "usedby70100000000000000000000001", Status: common.RedemptionCodeStatusUsed,
		Name: "batch-used", UsedUserId: 701,
	}).Error)
	require.NoError(t, DB.Create(&Redemption{
		Id: 802, UserId: 1, Key: "usedby70200000000000000000000002", Status: common.RedemptionCodeStatusUsed,
		Name: "batch-deleted", UsedUserId: 702,
	}).Error)
	require.NoError(t, DB.Create(&Redemption{
		Id: 803, UserId: 1, Key: "unused000000000000000000000003", Status: common.RedemptionCodeStatusEnabled,
		Name: "batch-unused",
	}).Error)
	require.NoError(t, DB.Create(&Redemption{
		Id: 804, UserId: 1, Key: "usedbymissing00000000000000004", Status: common.RedemptionCodeStatusUsed,
		Name: "batch-missing", UsedUserId: 99999,
	}).Error)

	assertFilled := func(t *testing.T, redemptions []*Redemption) {
		t.Helper()
		byId := make(map[int]*Redemption, len(redemptions))
		for _, r := range redemptions {
			byId[r.Id] = r
		}
		require.Len(t, byId, 4)
		require.Equal(t, "redeemer_account", byId[801].UsedUsername)
		require.Equal(t, "redeemer@example.com", byId[801].UsedEmail)
		require.Equal(t, "deleted_account", byId[802].UsedUsername, "软删用户仍需保留历史展示信息")
		require.Equal(t, "deleted@example.com", byId[802].UsedEmail)
		require.Empty(t, byId[803].UsedUsername)
		require.Empty(t, byId[803].UsedEmail)
		require.Empty(t, byId[804].UsedUsername, "用户记录不存在时不影响兑换码列表")
		require.Empty(t, byId[804].UsedEmail)
	}

	redemptions, total, err := GetAllRedemptions(0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(4), total)
	assertFilled(t, redemptions)

	redemptions, total, err = SearchRedemptions("batch", 0, 10)
	require.NoError(t, err)
	require.Equal(t, int64(4), total)
	assertFilled(t, redemptions)

	payload, err := common.Marshal(redemptions)
	require.NoError(t, err)
	require.Contains(t, string(payload), `"used_username":"redeemer_account"`)
	require.Contains(t, string(payload), `"used_email":"redeemer@example.com"`)
	require.NotContains(t, string(payload), "display_name")
}
