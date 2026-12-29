package model

import (
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// 历史额度码的流水 (ref_type, ref_id) 唯一。若一张码被错误地恢复为可兑、但流水
// 已存在，第二次兑换必须整笔回滚：不能加额度，也不能把码重新标记为已使用。
func TestRedeem_QuotaCodeDuplicateLedgerRollsBack(t *testing.T) {
	truncateTables(t)
	require.NoError(t, DB.Create(&User{
		Id: 311, Username: "redeem_dup_ledger", Role: 1, Status: 1,
	}).Error)
	const key = "quota-duplicate-ledger-000000001"
	seedRedemption(t, key, RedemptionRewardQuota, 5000)

	quota, rewardType, err := Redeem(key, 311)
	require.NoError(t, err)
	require.Equal(t, 5000, quota)
	require.NotEqual(t, RedemptionRewardPoints, rewardType)

	var redemption Redemption
	require.NoError(t, DB.Where("`key` = ?", key).First(&redemption).Error)
	refId := strconv.Itoa(redemption.Id)
	require.EqualValues(t, 1, countFundEntries(t, FundRefRedemption, refId))
	_, beforeQuota := redeemBalances(t, 311)
	require.Equal(t, 5000, beforeQuota)

	// 模拟异常重放：码回到未使用状态，但已有的入账流水仍在。
	require.NoError(t, DB.Model(&Redemption{}).Where("id = ?", redemption.Id).
		Updates(map[string]interface{}{
			"status":        common.RedemptionCodeStatusEnabled,
			"redeemed_time": 0,
			"used_user_id":  0,
		}).Error)

	_, _, err = Redeem(key, 311)
	require.Error(t, err, "已有入账流水时必须拒绝再次入账")

	_, afterQuota := redeemBalances(t, 311)
	require.Equal(t, 5000, afterQuota, "重复流水必须回滚余额增加")
	require.EqualValues(t, 1, countFundEntries(t, FundRefRedemption, refId))
	require.NoError(t, DB.Where("`key` = ?", key).First(&redemption).Error)
	require.Equal(t, common.RedemptionCodeStatusEnabled, redemption.Status,
		"事务失败后状态抢占也必须回滚")
}

// 用独立的文件库和多连接模拟多人同时兑换。不能在包级 :memory: 库上跑，因为
// TestMain 为内存库只开了一条连接，并发请求会被串行成顺序执行。
func TestRedeem_QuotaCodeConcurrentOnlyOneCredited(t *testing.T) {
	dsn := "file:" + filepath.Join(t.TempDir(), "redeem-concurrency.db") +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(16)
	t.Cleanup(func() {
		_ = sqlDB.Close()
	})
	require.NoError(t, db.AutoMigrate(&User{}, &Redemption{}, &FundEntry{}))
	assertConcurrentQuotaRedeemOnce(t, db)
}

// 供 SQLite 与外部 MySQL / PostgreSQL 测试共用：多个用户同时抢同一张额度码，
// 只能有一人成功、只能有一条入账流水。
func assertConcurrentQuotaRedeemOnce(t *testing.T, db *gorm.DB) {
	t.Helper()
	const workers = 8
	const rewardQuota = 50000
	userIds := make([]int, workers)
	for i := 0; i < workers; i++ {
		userIds[i] = 3200 + i
		require.NoError(t, db.Create(&User{
			Id:       userIds[i],
			Username: fmt.Sprintf("redeem_race_%d", i),
			AffCode:  fmt.Sprintf("race_aff_%d", i),
			Role:     1,
			Status:   1,
		}).Error)
	}
	const key = "concurrent-quota-code-000000001"
	redemption := &Redemption{
		UserId:     1,
		Key:        key,
		Status:     common.RedemptionCodeStatusEnabled,
		Name:       "concurrent",
		Quota:      rewardQuota,
		RewardType: RedemptionRewardQuota,
	}
	require.NoError(t, db.Create(redemption).Error)

	start := make(chan struct{})
	results := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i] = db.Transaction(func(tx *gorm.DB) error {
				_, err := redeemTx(tx, key, userIds[i])
				return err
			})
		}(i)
	}
	close(start)
	wg.Wait()

	successes := 0
	for _, resultErr := range results {
		if resultErr == nil {
			successes++
		}
	}
	require.Equal(t, 1, successes, "同一张码只能有一个并发请求兑换成功")

	creditedUsers := make([]int, 0, 1)
	for _, userId := range userIds {
		var user User
		require.NoError(t, db.Select("quota").First(&user, userId).Error)
		if user.Quota > 0 {
			creditedUsers = append(creditedUsers, userId)
			require.Equal(t, rewardQuota, user.Quota, "只有成功者能获得一次面值")
		}
	}
	require.Len(t, creditedUsers, 1, "只能给一个用户入账")

	var entries int64
	require.NoError(t, db.Model(&FundEntry{}).
		Where("ref_type = ? AND ref_id = ?", FundRefRedemption, strconv.Itoa(redemption.Id)).
		Count(&entries).Error)
	require.EqualValues(t, 1, entries, "只能产生一条入账流水")

	var stored Redemption
	require.NoError(t, db.First(&stored, redemption.Id).Error)
	require.Equal(t, common.RedemptionCodeStatusUsed, stored.Status)
	require.Equal(t, creditedUsers[0], stored.UsedUserId)
}
