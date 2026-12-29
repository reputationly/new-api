package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 额度码兑换后必须失效用户缓存，否则刚到账的用户仍会按旧额度被判余额不足。
func TestRedeem_QuotaCodeInvalidatesUserCache(t *testing.T) {
	truncateTables(t)
	mr := withCacheVersionRedis(t)
	user := User{Id: 315, Username: "redeem_cache", Role: 1, Status: 1}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, updateUserCache(user))
	cacheKey := getUserCacheKey(user.Id)
	require.Equal(t, "0", mr.HGet(cacheKey, "Quota"), "前置条件：缓存里是兑换前的旧额度")

	const key = "quota-cache-invalidate-000000001"
	seedRedemption(t, key, RedemptionRewardQuota, 5000)
	_, _, err := Redeem(key, user.Id)
	require.NoError(t, err)
	// 失效后，写充值日志取用户名时会异步从库里重建缓存，重建出的必须是新额度。
	require.Eventually(t, func() bool {
		return mr.HGet(cacheKey, "Quota") == "5000"
	}, 2*time.Second, 10*time.Millisecond)
}
