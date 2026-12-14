package service

import (
	"context"
	"strconv"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"

	"github.com/go-redis/redis/v8"
)

// GPUStack 实例亲和的长首次计算标记。
//
// 在飞字节数看不出「这台实例正被一个长 prompt 卡住」：300k token 也只有约 1MB，
// 远低于默认 3MB 上限；但 vLLM 在长 prefill 期间会显著拖慢同实例其它请求的
// 解码。这里单独记录一个短寿命标记，首个响应 chunk 到达或请求结束时清除，
// deadline 只作为调用方崩溃后的兜底。
//
// Redis 键是每实例一个 ZSET：member 为请求 id，score 为 deadline 的 unix 纳秒。
// 只使用 Redis 3.0 已有的 ZADD/ZREM/ZREMRANGEBYSCORE/ZCARD；Redis 故障一律按
// 「没有活跃标记」处理，亲和只是性能优化，不能把故障放大成错误路由。

const (
	gpustackPrefillRedisNamespace = "new-api:gpustack_affinity_prefill:v1"
	gpustackPrefillRedisTimeout   = time.Second
	// gpustackAffinityDefaultLongPrefillBytes 默认把约 85k token 以上的请求视为
	// 长首次计算（按约 3 字节/token 估算）。
	gpustackAffinityDefaultLongPrefillBytes = 256 * 1024
)

type gpustackPrefillBackend interface {
	active(instKey string) bool
	mark(instKey, member string, deadline time.Time)
	clear(instKey, member string)
}

type gpustackRedisPrefill struct{}

func (gpustackRedisPrefill) key(instKey string) string {
	return gpustackPrefillRedisNamespace + ":" + instKey
}

func (b gpustackRedisPrefill) active(instKey string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), gpustackPrefillRedisTimeout)
	defer cancel()
	key := b.key(instKey)
	now := strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := common.RDB.ZRemRangeByScore(ctx, key, "-inf", now).Err(); err != nil {
		return false
	}
	n, err := common.RDB.ZCard(ctx, key).Result()
	return err == nil && n > 0
}

func (b gpustackRedisPrefill) mark(instKey, member string, deadline time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), gpustackPrefillRedisTimeout)
	defer cancel()
	_ = common.RDB.ZAdd(ctx, b.key(instKey), &redis.Z{
		Score:  float64(deadline.UnixNano()),
		Member: member,
	}).Err()
}

func (b gpustackRedisPrefill) clear(instKey, member string) {
	ctx, cancel := context.WithTimeout(context.Background(), gpustackPrefillRedisTimeout)
	defer cancel()
	_ = common.RDB.ZRem(ctx, b.key(instKey), member).Err()
}

type gpustackMemPrefill struct {
	mu      sync.Mutex
	entries map[string]map[string]time.Time // instKey -> member -> deadline
}

var gpustackPrefillMem = &gpustackMemPrefill{entries: map[string]map[string]time.Time{}}

func (b *gpustackMemPrefill) active(instKey string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	members := b.entries[instKey]
	now := time.Now()
	active := false
	for member, deadline := range members {
		if !now.Before(deadline) {
			delete(members, member)
			continue
		}
		active = true
	}
	if len(members) == 0 {
		delete(b.entries, instKey)
	}
	return active
}

func (b *gpustackMemPrefill) mark(instKey, member string, deadline time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	members := b.entries[instKey]
	if members == nil {
		members = map[string]time.Time{}
		b.entries[instKey] = members
	}
	members[member] = deadline
}

func (b *gpustackMemPrefill) clear(instKey, member string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if members := b.entries[instKey]; members != nil {
		delete(members, member)
		if len(members) == 0 {
			delete(b.entries, instKey)
		}
	}
}

func gpustackPrefillBackendNow() gpustackPrefillBackend {
	if common.RedisEnabled && common.RDB != nil {
		return gpustackRedisPrefill{}
	}
	return gpustackPrefillMem
}

func gpustackPrefillActive(instKey string) bool {
	return gpustackPrefillBackendNow().active(instKey)
}

func gpustackPrefillMark(instKey, member string, deadline time.Time) {
	gpustackPrefillBackendNow().mark(instKey, member, deadline)
}

func gpustackPrefillClear(instKey, member string) {
	gpustackPrefillBackendNow().clear(instKey, member)
}

// gpustackAffinityLongPrefillThreshold 解析长首次计算阈值：0 用默认，负数关闭。
func gpustackAffinityLongPrefillThreshold(setting dto.ChannelSettings) int64 {
	if setting.GPUStackAffinityLongPrefillBytes == 0 {
		return gpustackAffinityDefaultLongPrefillBytes
	}
	return setting.GPUStackAffinityLongPrefillBytes
}

func gpustackAffinityShouldMarkPrefill(setting dto.ChannelSettings, promptBytes int64) bool {
	threshold := gpustackAffinityLongPrefillThreshold(setting)
	return threshold >= 0 && promptBytes >= threshold
}

// gpustackAffinityPrefillDuration 估算本轮首次计算还会持续多久。
//
// 线上长 prompt 约 10–20k token/s；按约 3 字节/token 并取较慢侧折算为
// 30KB/s，再用 15–300s 截断覆盖并发争用与异常短/长输入。这只是 spill 信号的
// 兜底寿命，正常路径在首个响应 chunk 或请求结束时提前清除。
func gpustackAffinityPrefillDuration(promptBytes int64) time.Duration {
	seconds := float64(promptBytes) / float64(30*1024)
	if seconds < 15 {
		seconds = 15
	}
	if seconds > 300 {
		seconds = 300
	}
	return time.Duration(seconds * float64(time.Second))
}
