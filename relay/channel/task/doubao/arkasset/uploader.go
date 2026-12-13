package arkasset

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/cachex"

	"github.com/samber/hot"
	"golang.org/x/sync/errgroup"
	"golang.org/x/sync/singleflight"
)

// assetIDTTL 同一素材 URL 复用已入库素材的时长。素材本身在素材库里长期有效，TTL 只是
// 兜住「素材在控制台被手动删掉」这种情况，过期后重新入库一次即可。
const assetIDTTL = 24 * time.Hour

const defaultPollInterval = time.Second

// Item 一个待入库的媒体。Type 为 AssetTypeImage / AssetTypeVideo。
// Key 可选：非空时缓存键与 urlDigest 用它而不是 URL——同一内容每次签名出的 URL
// 都不同（如 OBS 签名链接），用内容摘要做键才能跨请求去重。
type Item struct {
	URL  string
	Type string
	Key  string
}

// FailedError 素材预处理失败（Status=Failed）。是输入本身的问题，换渠道重试也一样。
type FailedError struct {
	URL     string
	Code    string
	Message string
}

func (e *FailedError) Error() string {
	return fmt.Sprintf("ark asset processing failed: %s %s", e.Code, e.Message)
}

// AssetAPI 是素材库后端的最小接口。方舟（*Client）与移动云（*EcloudClient）各实现一份，
// 上层的并发、去重、轮询与缓存对协议无感。
type AssetAPI interface {
	FindGroup(ctx context.Context, name string) (string, error)
	CreateGroup(ctx context.Context, name, description string) (string, error)
	CreateAsset(ctx context.Context, groupID, url, assetType, name string) (string, error)
	GetAsset(ctx context.Context, id string) (*Asset, error)
	DeleteAsset(ctx context.Context, id string) error
}

// Recorder 自动入库的业务回调，由 service/arkassetlib 实现（叶子包只定义接口，
// 不反向依赖）。属主维度让缓存键与落库都按用户隔离；Recorder 为 nil 时行为与
// 引入回调前完全一致（纯内存/Redis 缓存，无落库）。
// SharedGroupProvider 由业务层提供共享组 ID，上传器不再自己 FindGroup/CreateGroup，
// 避免用户接口与自动入库各建一个同名组。refresh=true 表示上游明确报组不存在，需要重建。
type SharedGroupProvider interface {
	SharedGroupID(ctx context.Context, refresh bool) (string, error)
}

type Recorder interface {
	// Lookup 缓存未命中时查库复用（Active 且未删除的同名 URL 素材）。
	Lookup(ctx context.Context, urlDigest, contentHex string) (assetID string, ok bool)
	// GroupReady 组查找/创建成功后 upsert 本地组（source=auto）。
	GroupReady(ctx context.Context, groupID, name string)
	// AssetCreated 素材入库成功后落库（source=auto, status=Active）。
	AssetCreated(ctx context.Context, it Item, assetID, groupID, urlDigest, cacheKey string)
	// AssetHit 命中已有素材（缓存或库）时更新 LastUsedAt（实现方自行节流）。
	AssetHit(ctx context.Context, assetID string)
}

type idCache interface {
	Get(key string) (string, bool, error)
	SetWithTTL(key string, v string, ttl time.Duration) error
}

type Uploader struct {
	api           AssetAPI
	cache         idCache
	scope         string // 缓存隔离：同一账号 + 项目下的素材 ID 才能互相复用
	owner         string // 属主维度：同一渠道账号下不同用户的素材互不复用
	groupName     string
	groupProvider SharedGroupProvider
	recorder      Recorder
	pollInterval  time.Duration
}

// NewUploader scope 标识素材归属的账号与协议（见 Scope / EcloudScope）；groupName 是自动查找/创建的素材组名。
func NewUploader(api AssetAPI, scope, groupName string) *Uploader {
	return &Uploader{api: api, cache: assetIDCache(), scope: scope, groupName: groupName, pollInterval: defaultPollInterval}
}

// NewUploaderWithOwner 在 NewUploader 之上加属主维度与业务回调。owner 为空时与
// NewUploader 完全等价；recorder 为 nil 时行为与现状一致（不落库、不查库复用）。
func NewUploaderWithOwner(api AssetAPI, scope, owner, groupName string, recorder Recorder) *Uploader {
	u := NewUploader(api, scope, groupName)
	u.owner = owner
	u.recorder = recorder
	return u
}

// NewUploaderWithOwnerAndProvider 使用业务层共享组；groupName 仅用于日志/Recorder。
func NewUploaderWithOwnerAndProvider(api AssetAPI, scope, owner, groupName string, provider SharedGroupProvider, recorder Recorder) *Uploader {
	u := NewUploader(api, scope, groupName)
	u.owner = owner
	u.groupProvider = provider
	u.recorder = recorder
	return u
}

// Scope 由素材库地址、项目与凭据身份拼出缓存隔离键。凭据只取摘要，不落明文。
func Scope(cfg Config) string {
	identity := cfg.AccessKey
	if identity == "" {
		identity = "bearer:" + digest(cfg.APIKey)[:16]
	}
	return cfg.Endpoint + "|" + cfg.ProjectName + "|" + identity
}

// Resolve 把 items 去重后并发入库并等到 Active，返回 URL → 素材 ID。任一失败即整体失败
// （其余在途的会被取消）：少一张参考图生成出来的视频不是客户要的。
func (u *Uploader) Resolve(ctx context.Context, items []Item) (map[string]string, error) {
	out := make(map[string]string, len(items))
	var mu sync.Mutex
	g, gctx := errgroup.WithContext(ctx)
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		if seen[it.URL] {
			continue
		}
		seen[it.URL] = true
		g.Go(func() error {
			id, err := u.resolveOne(gctx, it)
			if err != nil {
				return err
			}
			mu.Lock()
			out[it.URL] = id
			mu.Unlock()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return out, nil
}

func (u *Uploader) resolveOne(ctx context.Context, it Item) (string, error) {
	digestInput := it.URL
	if it.Key != "" {
		digestInput = it.Key
	}
	// url_digest 一律按 URL 算：智能入库的 URL 复用按 digest(URL) 查，Key 只用于
	// 缓存键与内容摘要，混用会让带 Key 的入库行永远查不中。
	urlDigest := digest(it.URL)
	contentHex := strings.TrimPrefix(it.Key, "sha256:")
	if contentHex == it.Key {
		contentHex = ""
	}
	// owner 为空（未接回调的存量用法）时保持旧缓存键格式，升级后 24h TTL 内的存量
	// 缓存条目继续命中，不会因为键形变化而全部重新入库一遍。
	cacheKeyInput := u.scope + "|" + digestInput
	if u.owner != "" {
		cacheKeyInput = u.scope + "|" + u.owner + "|" + digestInput
	}
	cacheKey := digest(cacheKeyInput)
	if id, ok, err := u.cache.Get(cacheKey); err == nil && ok && id != "" {
		if u.recorder != nil {
			u.recorder.AssetHit(ctx, id)
		}
		return id, nil
	}
	// 缓存未命中时查库复用：缓存会过期、会随进程重启丢失，而素材在上游长期有效，
	// 不查库的话同一 URL 每隔 24h 就重复入库一次，把用户的素材组塞满副本。
	if u.recorder != nil {
		if id, ok := u.recorder.Lookup(ctx, urlDigest, contentHex); ok && id != "" {
			if err := u.cache.SetWithTTL(cacheKey, id, assetIDTTL); err != nil {
				common.SysLog("ark asset: cache asset id failed: " + err.Error())
			}
			u.recorder.AssetHit(ctx, id)
			return id, nil
		}
	}

	groupID, err := u.ensureGroup(ctx)
	if err != nil {
		return "", err
	}
	id, err := u.api.CreateAsset(ctx, groupID, it.URL, it.Type, "newapi-"+cacheKey[:16])
	if err != nil && isGroupNotFoundErr(err) {
		// 只在错误明确是「组不存在」时清缓存重建重试一次：网络错误/超时重试会造成
		// 「上游已建、本地无行」的孤儿素材（第一次请求其实成功了）。
		groupIDs.Delete(u.groupKey())
		if groupID, err = u.ensureGroupWithRefresh(ctx, true); err != nil {
			return "", err
		}
		if id, err = u.api.CreateAsset(ctx, groupID, it.URL, it.Type, "newapi-"+cacheKey[:16]); err != nil {
			return "", err
		}
	}
	if err != nil {
		return "", err
	}
	if err := u.waitActive(ctx, id, it.URL); err != nil {
		return "", err
	}
	if err := u.cache.SetWithTTL(cacheKey, id, assetIDTTL); err != nil {
		common.SysLog("ark asset: cache asset id failed: " + err.Error())
	}
	if u.recorder != nil {
		u.recorder.AssetCreated(ctx, it, id, groupID, urlDigest, cacheKey)
	}
	return id, nil
}

func (u *Uploader) waitActive(ctx context.Context, id, url string) error {
	ticker := time.NewTicker(u.pollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for ark asset %s to become active: %w", id, ctx.Err())
		case <-ticker.C:
		}
		asset, err := u.api.GetAsset(ctx, id)
		if err != nil {
			return err
		}
		switch asset.Status {
		case StatusActive:
			return nil
		case StatusFailed:
			return &FailedError{URL: url, Code: asset.Error.Code, Message: asset.Error.Message}
		}
	}
}

// 素材组 ID 进程内缓存。组是长期存在的，重启后按名称查回来即可，不需要落库。
var (
	groupIDs    sync.Map
	groupFlight singleflight.Group
)

func (u *Uploader) groupKey() string {
	if u.owner == "" {
		return u.scope + "|" + u.groupName
	}
	return u.scope + "|" + u.owner + "|" + u.groupName
}

func (u *Uploader) ensureGroup(ctx context.Context) (string, error) {
	return u.ensureGroupWithRefresh(ctx, false)
}

func (u *Uploader) ensureGroupWithRefresh(ctx context.Context, refresh bool) (string, error) {
	if u.groupProvider != nil {
		id, err := u.groupProvider.SharedGroupID(ctx, refresh)
		if err != nil {
			return "", err
		}
		if id == "" {
			return "", errors.New("ark asset: empty shared group id")
		}
		if u.recorder != nil {
			u.recorder.GroupReady(ctx, id, u.groupName)
		}
		return id, nil
	}
	key := u.groupKey()
	if v, ok := groupIDs.Load(key); ok && !refresh {
		return v.(string), nil
	}
	v, err, _ := groupFlight.Do(key, func() (any, error) {
		id, err := u.api.FindGroup(ctx, u.groupName)
		if err != nil {
			return "", err
		}
		if id == "" {
			if id, err = u.api.CreateGroup(ctx, u.groupName, "new-api 自动创建：客户上传的参考图与参考视频"); err != nil {
				return "", err
			}
		}
		if id == "" {
			return "", errors.New("ark asset: empty asset group id")
		}
		groupIDs.Store(key, id)
		if u.recorder != nil {
			u.recorder.GroupReady(ctx, id, u.groupName)
		}
		return id, nil
	})
	if err != nil {
		return "", err
	}
	return v.(string), nil
}

var (
	assetCacheOnce sync.Once
	assetCache     *cachex.HybridCache[string]
)

func assetIDCache() idCache {
	assetCacheOnce.Do(func() {
		assetCache = cachex.NewHybridCache[string](cachex.HybridCacheConfig[string]{
			Namespace:    cachex.Namespace("ark_asset_id"),
			Redis:        common.RDB,
			RedisEnabled: func() bool { return common.RedisEnabled && common.RDB != nil },
			RedisCodec:   cachex.StringCodec{},
			Memory: func() *hot.HotCache[string, string] {
				return hot.NewHotCache[string, string](hot.LRU, 10_000).
					WithTTL(assetIDTTL).
					WithJanitor().
					Build()
			},
		})
	})
	return assetCache
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// DeleteCachedAssetID 删除指定缓存键的素材 ID 条目（进程内 + Redis）。
// 素材被 GC/删除后若留着缓存，复用方会拿到一个上游已不存在的 asset://。
func DeleteCachedAssetID(cacheKey string) {
	if err := assetIDCache().SetWithTTL(cacheKey, "", time.Second); err != nil {
		common.SysLog("ark asset: evict asset id cache failed: " + err.Error())
	}
}

// isGroupNotFoundErr 判定 CreateAsset 失败是否明确为「组不存在」：
// APIError 且 HTTP 404，或错误码含 NotFound/GroupId。网络错误/超时一律 false。
func isGroupNotFoundErr(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	if apiErr.HTTPStatus == 404 {
		return true
	}
	return strings.Contains(apiErr.Code, "NotFound") || strings.Contains(apiErr.Code, "GroupId")
}
