package arkruntime

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNormalizeArkServiceTier(t *testing.T) {
	cases := map[string]string{
		"":          "default",
		"auto":      "default",
		" AUTO ":    "default",
		"Flex":      "flex",
		" default ": "default",
	}
	for in, want := range cases {
		require.Equal(t, want, NormalizeArkServiceTier(in), in)
	}
}

func TestArkCacheStorageTokenHours(t *testing.T) {
	// Document example: created 10:57, expire 12:27 crosses 10, 11 and 12 o'clock buckets.
	created := time.Date(2026, 1, 2, 10, 57, 0, 0, time.UTC).Unix()
	expire := time.Date(2026, 1, 2, 12, 27, 0, 0, time.UTC).Unix()
	require.Equal(t, float64(30), ArkCacheStorageTokenHours(10, 0, 0, float64(created), float64(expire)))

	// N = input - cached + output, clamped at zero.
	require.Equal(t, float64((100-40+20)*3), ArkCacheStorageTokenHours(100, 40, 20, float64(created), float64(expire)))
	require.Zero(t, ArkCacheStorageTokenHours(10, 100, 0, float64(created), float64(expire)))
	require.Zero(t, ArkCacheStorageTokenHours(100, 0, 0, 0, float64(expire)))
	require.Zero(t, ArkCacheStorageTokenHours(100, 0, 0, float64(created), 0))
}

func TestArkEstimateCacheStorageTokenHoursDefaultTTL(t *testing.T) {
	now := time.Unix(3600, 0)
	require.Positive(t, ArkEstimateCacheStorageTokenHours(10, 0, now))
}
