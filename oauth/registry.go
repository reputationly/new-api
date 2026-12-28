package oauth

import (
	"fmt"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

var (
	providers = make(map[string]Provider)
	mu        sync.RWMutex
	// reloadMu 串行化「查库 → 构建新表 → 原子替换」整段流程，避免旧快照的重载
	// 晚于新快照完成替换，把注册表回滚到旧配置。
	reloadMu sync.Mutex
	// customProviderSlugs tracks which providers are custom (can be unregistered)
	customProviderSlugs = make(map[string]bool)
)

func init() {
	model.CustomOAuthReloadHook = ReloadCustomProviders
}

// Register registers an OAuth provider with the given name
func Register(name string, provider Provider) {
	mu.Lock()
	defer mu.Unlock()
	providers[name] = provider
}

// Unregister removes a provider from the registry
func Unregister(name string) {
	mu.Lock()
	defer mu.Unlock()
	delete(providers, name)
	delete(customProviderSlugs, name)
}

// GetProvider returns the OAuth provider for the given name
func GetProvider(name string) Provider {
	mu.RLock()
	defer mu.RUnlock()
	return providers[name]
}

// GetAllProviders returns all registered OAuth providers
func GetAllProviders() map[string]Provider {
	mu.RLock()
	defer mu.RUnlock()
	result := make(map[string]Provider, len(providers))
	for k, v := range providers {
		result[k] = v
	}
	return result
}

// GetEnabledCustomProviders returns all enabled custom OAuth providers
func GetEnabledCustomProviders() []*GenericOAuthProvider {
	mu.RLock()
	defer mu.RUnlock()
	var result []*GenericOAuthProvider
	for name, provider := range providers {
		if customProviderSlugs[name] {
			if gp, ok := provider.(*GenericOAuthProvider); ok && gp.IsEnabled() {
				result = append(result, gp)
			}
		}
	}
	return result
}

// IsProviderRegistered checks if a provider is registered
func IsProviderRegistered(name string) bool {
	mu.RLock()
	defer mu.RUnlock()
	_, ok := providers[name]
	return ok
}

// IsCustomProvider checks if a provider is a custom provider
func IsCustomProvider(name string) bool {
	mu.RLock()
	defer mu.RUnlock()
	return customProviderSlugs[name]
}

// loadCustomProviders 从数据库构建完整的新表后再原子替换自定义 Provider 部分。
// 查库失败时直接返回，保留旧表，不制造空窗；内置 Provider 不受影响。
func loadCustomProviders(logLoaded bool) error {
	reloadMu.Lock()
	defer reloadMu.Unlock()

	customProviders, err := model.GetAllCustomOAuthProviders()
	if err != nil {
		common.SysError("Failed to load custom OAuth providers: " + err.Error())
		return err
	}

	nextProviders := make(map[string]Provider, len(customProviders))
	nextCustomSlugs := make(map[string]bool, len(customProviders))
	for _, config := range customProviders {
		nextProviders[config.Slug] = NewGenericOAuthProvider(config)
		nextCustomSlugs[config.Slug] = true
	}

	mu.Lock()
	for slug := range customProviderSlugs {
		delete(providers, slug)
	}
	for slug, provider := range nextProviders {
		providers[slug] = provider
	}
	customProviderSlugs = nextCustomSlugs
	mu.Unlock()

	if logLoaded {
		for _, config := range customProviders {
			common.SysLog("Loaded custom OAuth provider: " + config.Name + " (" + config.Slug + ")")
		}
		common.SysLog(fmt.Sprintf("Loaded %d custom OAuth providers", len(customProviders)))
	}
	return nil
}

// LoadCustomProviders 启动时加载全部自定义 OAuth Provider。
func LoadCustomProviders() error {
	return loadCustomProviders(true)
}

// ReloadCustomProviders 静默重建注册表；成功时由调用方记录变更，失败时保留旧表。
func ReloadCustomProviders() error {
	return loadCustomProviders(false)
}

// SyncCustomProviders 保留 60 秒数据库兜底：Redis 关闭或版本通知失败时，
// 各副本仍会按 SYNC_FREQUENCY 从数据库收敛。
func SyncCustomProviders(frequency int) {
	if frequency <= 0 {
		return
	}
	runCustomProviderSync(time.Duration(frequency)*time.Second, nil)
}

func runCustomProviderSync(frequency time.Duration, stop <-chan struct{}) {
	if frequency <= 0 {
		return
	}
	ticker := time.NewTicker(frequency)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			_ = ReloadCustomProviders()
		case <-stop:
			return
		}
	}
}
