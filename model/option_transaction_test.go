package model

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupOptionTransactionTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Option{}))
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		_ = sqlDB.Close()
	})
	return db
}

func TestUpdateOptionRollsBackNewRowWhenSaveFails(t *testing.T) {
	db := setupOptionTransactionTestDB(t)
	require.NoError(t, db.Exec(
		"CREATE TRIGGER fail_option_update BEFORE UPDATE ON options BEGIN SELECT RAISE(ABORT, 'forced update failure'); END;",
	).Error)

	err := UpdateOption("SystemName", "should-not-persist")
	require.Error(t, err)

	var count int64
	require.NoError(t, db.Model(&Option{}).Where("`key` = ?", "SystemName").Count(&count).Error)
	require.Zero(t, count, "新键首次保存失败时必须回滚刚插入的空值行")
}

func TestUpdatePricingQueryErrorsKeepOldCache(t *testing.T) {
	sentinelPricing := []Pricing{{ModelName: "sentinel"}}
	sentinelVendors := []PricingVendor{{ID: 99, Name: "sentinel"}}
	previousBDTime := lastGetPricingTime
	previousBlockedUntil := pricingRefreshBlockedUntil

	setup := func(t *testing.T, migrateVendors, migrateModels bool) *gorm.DB {
		t.Helper()
		dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
		db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
		require.NoError(t, err)
		sqlDB, err := db.DB()
		require.NoError(t, err)
		require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}))
		if migrateModels {
			require.NoError(t, db.AutoMigrate(&Model{}))
		}
		if migrateVendors {
			require.NoError(t, db.AutoMigrate(&Vendor{}))
		}
		previousDB := DB
		DB = db
		t.Cleanup(func() {
			DB = previousDB
			_ = sqlDB.Close()
		})
		return db
	}

	run := func(t *testing.T, db *gorm.DB) {
		t.Helper()
		updatePricingLock.Lock()
		defer updatePricingLock.Unlock()
		pricingMap = sentinelPricing
		vendorsList = sentinelVendors
		lastGetPricingTime = time.Now()
		sentinelTime := lastGetPricingTime

		updatePricing("", "", "", "")

		require.Equal(t, sentinelPricing, pricingMap, "模型/供应商查询失败时不得覆盖旧定价缓存")
		require.Equal(t, sentinelVendors, vendorsList)
		require.Equal(t, sentinelTime, lastGetPricingTime)
	}

	t.Run("models query fails", func(t *testing.T) {
		db := setup(t, false, false)
		run(t, db)
	})
	t.Run("vendors query fails", func(t *testing.T) {
		db := setup(t, false, true)
		run(t, db)
	})

	t.Cleanup(func() {
		updatePricingLock.Lock()
		pricingMap = nil
		vendorsList = nil
		lastGetPricingTime = previousBDTime
		pricingRefreshBlockedUntil = previousBlockedUntil
		updatePricingLock.Unlock()
	})
}
