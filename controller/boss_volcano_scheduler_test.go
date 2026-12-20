package controller

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/require"
)

func TestNextBossVolcanoDailySyncDelay(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	cases := []struct {
		name string
		now  time.Time
		want time.Duration
	}{
		{
			name: "before eight",
			now:  time.Date(2026, 12, 20, 7, 59, 59, 0, loc),
			want: time.Second,
		},
		{
			name: "exactly eight schedules next day",
			now:  time.Date(2026, 12, 20, 8, 0, 0, 0, loc),
			want: 24 * time.Hour,
		},
		{
			name: "after eight",
			now:  time.Date(2026, 12, 20, 9, 0, 0, 0, loc),
			want: 23 * time.Hour,
		},
		{
			name: "utc input uses beijing clock",
			now:  time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
			want: 24 * time.Hour,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, nextBossVolcanoDailySyncDelay(tc.now))
		})
	}
}

func TestBossVolcanoAccountsNeedCatchUp(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	eight := time.Date(2026, 12, 20, 8, 0, 0, 0, loc)
	cutoff := eight.Unix()

	enabled := model.BossVolcanoAccount{Enabled: true}
	disabled := model.BossVolcanoAccount{Enabled: false}

	t.Run("before eight never catches up", func(t *testing.T) {
		require.False(t, bossVolcanoAccountsNeedCatchUp(
			[]model.BossVolcanoAccount{enabled}, eight.Add(-time.Second)))
	})
	t.Run("enabled account missing today sync needs catch up", func(t *testing.T) {
		require.True(t, bossVolcanoAccountsNeedCatchUp([]model.BossVolcanoAccount{enabled}, eight))
	})
	t.Run("disabled account is ignored", func(t *testing.T) {
		require.False(t, bossVolcanoAccountsNeedCatchUp([]model.BossVolcanoAccount{disabled}, eight))
	})
	t.Run("both metrics synced after eight needs no catch up", func(t *testing.T) {
		done := enabled
		done.UsageSyncedAt = cutoff + 10
		done.BillSyncedAt = cutoff + 20
		require.False(t, bossVolcanoAccountsNeedCatchUp([]model.BossVolcanoAccount{done}, eight))
	})
	t.Run("only one metric is not enough", func(t *testing.T) {
		partial := enabled
		partial.UsageSyncedAt = cutoff + 10
		partial.BillSyncedAt = cutoff - 1
		require.True(t, bossVolcanoAccountsNeedCatchUp([]model.BossVolcanoAccount{partial}, eight))
	})
	t.Run("pending identity always needs verification", func(t *testing.T) {
		pending := enabled
		pending.UsageSyncedAt = cutoff + 10
		pending.BillSyncedAt = cutoff + 20
		pending.IdentityPending = true
		require.True(t, bossVolcanoAccountsNeedCatchUp([]model.BossVolcanoAccount{pending}, eight))
	})
}

func TestFutureBossVolcanoRetryTimes(t *testing.T) {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	caseAt := func(now time.Time) []string {
		out := make([]string, 0)
		for _, target := range futureBossVolcanoRetryTimes(now) {
			out = append(out, target.In(loc).Format("15:04"))
		}
		return out
	}
	require.Equal(t, []string{"08:15", "09:00"}, caseAt(time.Date(2026, 12, 20, 8, 0, 0, 0, loc)))
	require.Equal(t, []string{"09:00"}, caseAt(time.Date(2026, 12, 20, 8, 20, 0, 0, loc)))
	require.Empty(t, caseAt(time.Date(2026, 12, 20, 9, 1, 0, 0, loc)))
	// 换成 UTC 的同一时刻，仍然按北京时间计算。
	require.Equal(t, []string{"08:15", "09:00"}, caseAt(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)))
}
