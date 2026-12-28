package model

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type pricingCacheTestState struct {
	pricingMap            []Pricing
	vendorsList           []PricingVendor
	lastGetPricingTime    time.Time
	blockedUntil          time.Time
	supportedEndpointMap  map[string]common.EndpointInfo
	modelSupportEndpoints map[string][]constant.EndpointType
	modelEnableGroups     map[string][]string
	modelQuotaTypeMap     map[string]int
	modelEnableChannels   map[string][]int
	modelMaxPriority      map[string]int64
}

func snapshotPricingCacheForTest() pricingCacheTestState {
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()
	modelSupportEndpointsLock.Lock()
	defer modelSupportEndpointsLock.Unlock()
	modelEnableGroupsLock.Lock()
	defer modelEnableGroupsLock.Unlock()
	return pricingCacheTestState{
		pricingMap:            pricingMap,
		vendorsList:           vendorsList,
		lastGetPricingTime:    lastGetPricingTime,
		blockedUntil:          pricingRefreshBlockedUntil,
		supportedEndpointMap:  supportedEndpointMap,
		modelSupportEndpoints: modelSupportEndpointTypes,
		modelEnableGroups:     modelEnableGroups,
		modelQuotaTypeMap:     modelQuotaTypeMap,
		modelEnableChannels:   modelEnableChannels,
		modelMaxPriority:      modelMaxPriority,
	}
}

func restorePricingCacheForTest(state pricingCacheTestState) {
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()
	modelSupportEndpointsLock.Lock()
	defer modelSupportEndpointsLock.Unlock()
	modelEnableGroupsLock.Lock()
	defer modelEnableGroupsLock.Unlock()
	pricingMap = state.pricingMap
	vendorsList = state.vendorsList
	lastGetPricingTime = state.lastGetPricingTime
	pricingRefreshBlockedUntil = state.blockedUntil
	supportedEndpointMap = state.supportedEndpointMap
	modelSupportEndpointTypes = state.modelSupportEndpoints
	modelEnableGroups = state.modelEnableGroups
	modelQuotaTypeMap = state.modelQuotaTypeMap
	modelEnableChannels = state.modelEnableChannels
	modelMaxPriority = state.modelMaxPriority
}

func setupPricingFallbackTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&Channel{}, &Ability{}))
	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		_ = sqlDB.Close()
	})
	return db
}

func TestPricingCacheKeepsSnapshotAcrossFailedRefreshAndBackoff(t *testing.T) {
	state := snapshotPricingCacheForTest()
	t.Cleanup(func() { restorePricingCacheForTest(state) })
	db := setupPricingFallbackTestDB(t)

	cachedPricing := []Pricing{{ModelName: "cached-before-outage"}}
	cachedVendors := []PricingVendor{{ID: 7, Name: "cached-vendor"}}
	updatePricingLock.Lock()
	pricingMap = cachedPricing
	vendorsList = cachedVendors
	lastGetPricingTime = time.Now()
	pricingRefreshBlockedUntil = time.Time{}
	updatePricingLock.Unlock()

	InvalidatePricingCache()
	updatePricingLock.RLock()
	require.Equal(t, cachedPricing, pricingMap, "失效只应标记过期，不能清空可回退的旧定价")
	require.Equal(t, cachedVendors, vendorsList)
	require.True(t, lastGetPricingTime.IsZero())
	updatePricingLock.RUnlock()

	// models 表不存在，模拟失效后的第一次回源失败。
	got := GetPricing()
	require.Equal(t, cachedPricing, got, "查询失败时必须返回失效前的完整快照")
	updatePricingLock.RLock()
	require.Equal(t, cachedPricing, pricingMap)
	require.Equal(t, cachedVendors, vendorsList)
	require.True(t, lastGetPricingTime.IsZero())
	require.True(t, pricingRefreshBlockedUntil.After(time.Now()), "失败后必须进入冷却，避免每个请求都串行查库")
	updatePricingLock.RUnlock()

	// 数据库恢复，但冷却尚未结束时不应继续回源；请求继续使用旧快照。
	require.NoError(t, db.AutoMigrate(&Model{}, &Vendor{}))
	updatePricingLock.Lock()
	pricingRefreshBlockedUntil = time.Now().Add(time.Minute)
	updatePricingLock.Unlock()
	got = GetPricing()
	require.Equal(t, cachedPricing, got)
	updatePricingLock.RLock()
	require.True(t, lastGetPricingTime.IsZero())
	updatePricingLock.RUnlock()

	// 冷却结束后允许再次回源，成功时替换快照并清除冷却。
	updatePricingLock.Lock()
	pricingRefreshBlockedUntil = time.Now().Add(-time.Second)
	updatePricingLock.Unlock()
	got = GetPricing()
	require.Empty(t, got, "恢复后数据库为空，应替换为新的空定价快照")
	updatePricingLock.RLock()
	require.False(t, lastGetPricingTime.IsZero(), "成功刷新后必须更新刷新时间")
	require.True(t, pricingRefreshBlockedUntil.IsZero())
	updatePricingLock.RUnlock()
}

func TestGetPricingConcurrentFailuresKeepSnapshot(t *testing.T) {
	state := snapshotPricingCacheForTest()
	t.Cleanup(func() { restorePricingCacheForTest(state) })
	setupPricingFallbackTestDB(t)

	cachedPricing := []Pricing{{ModelName: "cached-during-outage"}}
	updatePricingLock.Lock()
	pricingMap = cachedPricing
	lastGetPricingTime = time.Now()
	pricingRefreshBlockedUntil = time.Time{}
	updatePricingLock.Unlock()
	InvalidatePricingCache()

	const workers = 16
	start := make(chan struct{})
	results := make(chan []Pricing, workers)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			<-start
			results <- GetPricing()
		}()
	}
	close(start)
	wg.Wait()
	close(results)

	for got := range results {
		require.Equal(t, cachedPricing, got, "并发失败期间每个请求都应拿到旧快照")
	}
}
