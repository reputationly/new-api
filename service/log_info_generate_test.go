package service

import (
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

func TestInjectTieredBillingInfoOnlyWritesArkRuntimeFieldsWhenPriced(t *testing.T) {
	t.Run("non st expression does not expose default service tier", func(t *testing.T) {
		other := map[string]interface{}{}
		info := &relaycommon.RelayInfo{
			ServiceTier: "default",
			TieredBillingSnapshot: &billingexpr.BillingSnapshot{
				ExprString: `v2:tier("default", p * 6 + c * 30)`,
			},
		}
		InjectTieredBillingInfo(other, info, nil)
		require.NotContains(t, other, "service_tier")
		require.NotContains(t, other, "cache_storage_token_hours")
	})

	t.Run("st expression exposes service tier", func(t *testing.T) {
		other := map[string]interface{}{}
		info := &relaycommon.RelayInfo{
			ServiceTier: "flex",
			TieredBillingSnapshot: &billingexpr.BillingSnapshot{
				ExprString: `v2:st == "flex" ? tier("flex", p * 3) : tier("default", p * 6)`,
			},
		}
		InjectTieredBillingInfo(other, info, nil)
		require.Equal(t, "flex", other["service_tier"])
	})

	t.Run("cache storage is written only when positive", func(t *testing.T) {
		other := map[string]interface{}{}
		info := &relaycommon.RelayInfo{
			ArkCachingRequestEnabled:  true,
			ArkCacheStorageTokenHours: 0,
			TieredBillingSnapshot: &billingexpr.BillingSnapshot{
				ExprString: `v2:tier("default", p * 6 + cs * 0.017)`,
			},
		}
		InjectTieredBillingInfo(other, info, nil)
		require.NotContains(t, other, "cache_storage_token_hours")

		info.ArkCacheStorageTokenHours = 360
		InjectTieredBillingInfo(other, info, nil)
		require.Equal(t, 360.0, other["cache_storage_token_hours"])
	})
}
