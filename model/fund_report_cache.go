package model

import (
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cachex"
	"github.com/samber/hot"
	"golang.org/x/sync/singleflight"
)

// 对账报表的短 TTL 缓存。
//
// 小时汇总表（fund_consume_hourly.go）已经把两条重查询降到毫秒级；这里再挡一层
// 重复打开页面时的「同一时间范围 / 同一次自洽校验」重复计算。缓存走 HybridCache：
// 开 Redis 时多副本共享，没开时退化为进程内 LRU。失败一律当未命中，计算仍要成功。
const (
	fundSummaryCacheNamespace     = "new-api:fund_summary:v2"
	fundConsistencyCacheNamespace = "new-api:fund_consistency:v2"
	fundSummaryCacheTTL           = 30 * time.Second
	fundConsistencyCacheTTL       = 60 * time.Second
)

var (
	fundSummaryCacheOnce     sync.Once
	fundConsistencyCacheOnce sync.Once

	fundSummaryCache     *cachex.HybridCache[FundSummary]
	fundConsistencyCache *cachex.HybridCache[FundConsistencyReport]

	fundSummaryFlight     singleflight.Group
	fundConsistencyFlight singleflight.Group
)

func getFundSummaryCache() *cachex.HybridCache[FundSummary] {
	fundSummaryCacheOnce.Do(func() {
		fundSummaryCache = cachex.NewHybridCache[FundSummary](cachex.HybridCacheConfig[FundSummary]{
			Namespace: cachex.Namespace(fundSummaryCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[FundSummary]{},
			Memory: func() *hot.HotCache[string, FundSummary] {
				return hot.NewHotCache[string, FundSummary](hot.LRU, 512).
					WithTTL(fundSummaryCacheTTL).
					WithJanitor().
					Build()
			},
		})
	})
	return fundSummaryCache
}

func getFundConsistencyCache() *cachex.HybridCache[FundConsistencyReport] {
	fundConsistencyCacheOnce.Do(func() {
		fundConsistencyCache = cachex.NewHybridCache[FundConsistencyReport](cachex.HybridCacheConfig[FundConsistencyReport]{
			Namespace: cachex.Namespace(fundConsistencyCacheNamespace),
			Redis:     common.RDB,
			RedisEnabled: func() bool {
				return common.RedisEnabled && common.RDB != nil
			},
			RedisCodec: cachex.JSONCodec[FundConsistencyReport]{},
			Memory: func() *hot.HotCache[string, FundConsistencyReport] {
				return hot.NewHotCache[string, FundConsistencyReport](hot.LRU, 16).
					WithTTL(fundConsistencyCacheTTL).
					WithJanitor().
					Build()
			},
		})
	})
	return fundConsistencyCache
}

// GetFundSummaryCached 与 GetFundSummary 口径相同，额外带短 TTL 缓存。
// refresh=true 时跳过读缓存、强制重算，并把新结果写回缓存（页面「刷新」按钮用）。
func GetFundSummaryCached(start, end int64, refresh bool) (*FundSummary, error) {
	key := fmt.Sprintf("%d:%d", start, end)
	cache := getFundSummaryCache()

	if !refresh {
		if cached, found, err := cache.Get(key); err == nil && found {
			return &cached, nil
		}
		v, err, _ := fundSummaryFlight.Do(key, func() (any, error) {
			// singleflight 等待期间可能已有别的请求把缓存填好。
			if cached, found, e := cache.Get(key); e == nil && found {
				return cached, nil
			}
			summary, e := GetFundSummary(start, end)
			if e != nil {
				return nil, e
			}
			_ = cache.SetWithTTL(key, *summary, fundSummaryCacheTTL)
			return *summary, nil
		})
		if err != nil {
			return nil, err
		}
		summary := v.(FundSummary)
		return &summary, nil
	}

	summary, err := GetFundSummary(start, end)
	if err != nil {
		return nil, err
	}
	_ = cache.SetWithTTL(key, *summary, fundSummaryCacheTTL)
	return summary, nil
}

// GetFundConsistencyCached 与 CheckFundConsistency 口径相同，额外带短 TTL 缓存。
// 注意：该接口不依赖页面选择的时间范围；刷新按钮会带 refresh=true 强制重算。
func GetFundConsistencyCached(refresh bool) (*FundConsistencyReport, error) {
	const key = "all"
	cache := getFundConsistencyCache()

	if !refresh {
		if cached, found, err := cache.Get(key); err == nil && found {
			return &cached, nil
		}
	}
	flightKey := key
	if refresh {
		// 强制刷新不与普通未命中请求共用 singleflight，避免拿到刷新前已开始的计算结果。
		flightKey = key + ":refresh"
	}
	v, err, _ := fundConsistencyFlight.Do(flightKey, func() (any, error) {
		report, e := CheckFundConsistency()
		if e != nil {
			return nil, e
		}
		_ = cache.SetWithTTL(key, *report, fundConsistencyCacheTTL)
		return *report, nil
	})
	if err != nil {
		return nil, err
	}
	report := v.(FundConsistencyReport)
	return &report, nil
}

// PurgeFundReportCaches 清空对账缓存。初始化对账基线后调用：基线会让 summary 的
// 流水列表和 consistency 的 has_baseline 同时变化，不能让旧结果再撑一个 TTL。
//
// 这里必须通过 getter 取缓存：sync.Once 可能还没在这个副本上执行过（例如缓存是
// 另一个副本写进共享 Redis 的），直接判 nil 会跳过清理，旧结果还能再撑一个 TTL；
// 同时 getter 也消除了和 sync.Once 初始化之间的数据竞争。没开 Redis 时其它副本的
// 进程内缓存仍要等 TTL 过期，这一点可接受。
func PurgeFundReportCaches() {
	_ = getFundSummaryCache().Purge()
	_ = getFundConsistencyCache().Purge()
}
