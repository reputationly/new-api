package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSyncLoopsExitWhenFrequencyNonPositive(t *testing.T) {
	done := make(chan struct{})
	go func() {
		SyncOptions(0)
		SyncChannelCache(-1)
		SyncChannelModelCostCache(0)
		SyncModelVisibilityCache(-1)
		SyncModelAliasCache(0)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("SYNC_FREQUENCY<=0 时同步循环必须直接返回，不能忙循环")
	}
}

func TestSyncOptionsOnceInvalidatesPricingCache(t *testing.T) {
	withOptionMap(t)
	resetCacheVersionTables(t)

	updatePricingLock.Lock()
	pricingMap = []Pricing{{ModelName: "stale"}}
	lastGetPricingTime = time.Now()
	updatePricingLock.Unlock()

	syncOptionsOnce()

	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()
	require.Nil(t, pricingMap, "SyncOptions 的 60 秒兜底也要失效本副本定价缓存")
	require.True(t, lastGetPricingTime.IsZero())
}
