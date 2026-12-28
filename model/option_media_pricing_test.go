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
	pricingMap = []Pricing{{ModelName: "sentinel"}}
	lastGetPricingTime = time.Now()
	updatePricingLock.Unlock()

	require.NoError(t, UpdateOption("ImageModelSizeConfig", `{"models":{}}`))

	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()
	require.Nil(t, pricingMap, "媒体配置保存后必须主动失效本副本定价缓存")
	require.True(t, lastGetPricingTime.IsZero())
}
