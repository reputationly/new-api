package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestUpdateOptionInvalidatesMediaPricingCache(t *testing.T) {
	previousRDB, previousRedisEnabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = nil, false
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled = previousRDB, previousRedisEnabled
	})
	withOptionMap(t)
	resetCacheVersionTables(t)

	updatePricingLock.Lock()
	previousPricing := pricingMap
	previousVendors := vendorsList
	previousTime := lastGetPricingTime
	previousBlockedUntil := pricingRefreshBlockedUntil
	pricingMap = []Pricing{{ModelName: "sentinel"}}
	lastGetPricingTime = time.Now()
	updatePricingLock.Unlock()
	t.Cleanup(func() {
		updatePricingLock.Lock()
		pricingMap = previousPricing
		vendorsList = previousVendors
		lastGetPricingTime = previousTime
		pricingRefreshBlockedUntil = previousBlockedUntil
		updatePricingLock.Unlock()
	})

	require.NoError(t, UpdateOption("ImageModelSizeConfig", `{"models":{}}`))

	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()
	require.Equal(t, []Pricing{{ModelName: "sentinel"}}, pricingMap, "媒体配置保存后应保留旧快照用于回退")
	require.True(t, lastGetPricingTime.IsZero())
}
