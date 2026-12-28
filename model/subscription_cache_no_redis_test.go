package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupSubscriptionCacheTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&SubscriptionPlan{}, &UserSubscription{}))
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		_ = sqlDB.Close()
	})

	previousRDB, previousRedisEnabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = nil, false
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled = previousRDB, previousRedisEnabled
	})
	return db
}

func TestSubscriptionPlanReadsDatabaseWithoutRedis(t *testing.T) {
	db := setupSubscriptionCacheTestDB(t)
	plan := SubscriptionPlan{
		Title:       "Original title",
		Currency:    "CNY",
		PriceAmount: 10,
		Enabled:     true,
	}
	require.NoError(t, db.Create(&plan).Error)

	first, err := GetSubscriptionPlanById(plan.Id)
	require.NoError(t, err)
	require.Equal(t, "Original title", first.Title)

	require.NoError(t, db.Model(&SubscriptionPlan{}).Where("id = ?", plan.Id).Update("title", "Updated title").Error)

	second, err := GetSubscriptionPlanById(plan.Id)
	require.NoError(t, err)
	require.Equal(t, "Updated title", second.Title, "Redis 关闭时必须直接读库，不能返回本副本旧缓存")
}

func TestSubscriptionPlanInfoReadsDatabaseWithoutRedis(t *testing.T) {
	db := setupSubscriptionCacheTestDB(t)
	plan := SubscriptionPlan{
		Title:       "Original title",
		Currency:    "CNY",
		PriceAmount: 10,
		Enabled:     true,
	}
	require.NoError(t, db.Create(&plan).Error)
	subscription := UserSubscription{
		UserId: 1,
		PlanId: plan.Id,
		Status: "active",
	}
	require.NoError(t, db.Create(&subscription).Error)

	first, err := GetSubscriptionPlanInfoByUserSubscriptionId(subscription.Id)
	require.NoError(t, err)
	require.Equal(t, "Original title", first.PlanTitle)

	require.NoError(t, db.Model(&SubscriptionPlan{}).Where("id = ?", plan.Id).Update("title", "Updated title").Error)

	second, err := GetSubscriptionPlanInfoByUserSubscriptionId(subscription.Id)
	require.NoError(t, err)
	require.Equal(t, "Updated title", second.PlanTitle, "Redis 关闭时 PlanInfo 也必须直接读库")
}
