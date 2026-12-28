package oauth

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupCustomOAuthRegistryTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.CustomOAuthProvider{}, &model.UserOAuthBinding{}))

	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		_ = sqlDB.Close()
	})

	previousRDB, previousRedisEnabled := common.RDB, common.RedisEnabled
	common.RDB, common.RedisEnabled = nil, false
	t.Cleanup(func() {
		common.RDB, common.RedisEnabled = previousRDB, previousRedisEnabled
	})

	resetCustomOAuthRegistry(t)
	return db
}

func resetCustomOAuthRegistry(t *testing.T) {
	t.Helper()
	clearRegistry := func() {
		mu.Lock()
		for slug := range customProviderSlugs {
			delete(providers, slug)
		}
		customProviderSlugs = make(map[string]bool)
		mu.Unlock()
	}
	clearRegistry()
	t.Cleanup(clearRegistry)
}

func newRegistryTestProvider(slug string) *model.CustomOAuthProvider {
	return &model.CustomOAuthProvider{
		Name:                  "Registry Test " + slug,
		Slug:                  slug,
		Enabled:               true,
		ClientId:              "registry-test-client",
		ClientSecret:          "registry-test-secret",
		AuthorizationEndpoint: "https://oauth.example.com/authorize",
		TokenEndpoint:         "https://oauth.example.com/token",
		UserInfoEndpoint:      "https://oauth.example.com/userinfo",
		Scopes:                "openid profile email",
	}
}

func requireCustomProviderConfig(t *testing.T, slug string) *model.CustomOAuthProvider {
	t.Helper()
	provider := GetProvider(slug)
	require.NotNil(t, provider, "provider not registered: %s", slug)
	generic, ok := provider.(*GenericOAuthProvider)
	require.True(t, ok, "provider %s is not generic", slug)
	return generic.GetConfig()
}

func enabledCustomProviderSlugs() []string {
	enabled := GetEnabledCustomProviders()
	slugs := make([]string, 0, len(enabled))
	for _, provider := range enabled {
		slugs = append(slugs, provider.GetConfig().Slug)
	}
	return slugs
}

func TestCustomOAuthReloadSyncsNewDisabledRenamedAndDeletedProviders(t *testing.T) {
	db := setupCustomOAuthRegistryTestDB(t)
	alpha := newRegistryTestProvider("alpha")
	beta := newRegistryTestProvider("beta")
	require.NoError(t, db.Create(alpha).Error)
	require.NoError(t, db.Create(beta).Error)

	require.NoError(t, LoadCustomProviders())
	require.NotNil(t, model.CustomOAuthReloadHook, "oauth init 必须向 model 注入重载钩子")
	assert.Equal(t, "registry-test-client", requireCustomProviderConfig(t, "alpha").ClientId)

	alpha.Enabled = false
	alpha.ClientId = "alpha-client-2"
	require.NoError(t, db.Save(alpha).Error)
	beta.Slug = "beta-renamed"
	require.NoError(t, db.Save(beta).Error)
	gamma := newRegistryTestProvider("gamma")
	require.NoError(t, db.Create(gamma).Error)

	require.NoError(t, model.CustomOAuthReloadHook())
	alphaConfig := requireCustomProviderConfig(t, "alpha")
	assert.False(t, alphaConfig.Enabled)
	assert.Equal(t, "alpha-client-2", alphaConfig.ClientId)
	assert.Nil(t, GetProvider("beta"), "改 slug 后旧 key 必须移除")
	assert.Equal(t, "beta-renamed", requireCustomProviderConfig(t, "beta-renamed").Slug)
	assert.Equal(t, "gamma", requireCustomProviderConfig(t, "gamma").Slug)
	assert.ElementsMatch(t, []string{"beta-renamed", "gamma"}, enabledCustomProviderSlugs())

	require.NoError(t, db.Delete(alpha).Error)
	require.NoError(t, ReloadCustomProviders())
	assert.Nil(t, GetProvider("alpha"), "删除后注册表必须移除")
	assert.ElementsMatch(t, []string{"beta-renamed", "gamma"}, enabledCustomProviderSlugs())
}

func TestCustomOAuthReloadFailureKeepsOldProviders(t *testing.T) {
	db := setupCustomOAuthRegistryTestDB(t)
	keep := newRegistryTestProvider("keep")
	require.NoError(t, db.Create(keep).Error)
	require.NoError(t, LoadCustomProviders())
	oldProvider, ok := GetProvider("keep").(*GenericOAuthProvider)
	require.True(t, ok)

	require.NoError(t, db.Migrator().DropTable(&model.CustomOAuthProvider{}))
	require.Error(t, ReloadCustomProviders())

	currentProvider, ok := GetProvider("keep").(*GenericOAuthProvider)
	require.True(t, ok, "查库失败时旧表必须保留")
	assert.Same(t, oldProvider, currentProvider)
	assert.True(t, IsCustomProvider("keep"))
}

func TestCustomOAuthRegistryConcurrentReadsAndReloads(t *testing.T) {
	db := setupCustomOAuthRegistryTestDB(t)
	require.NoError(t, db.Create(newRegistryTestProvider("concurrent")).Error)
	require.NoError(t, LoadCustomProviders())

	errCh := make(chan error, 5)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if GetProvider("concurrent") == nil {
					errCh <- fmt.Errorf("reader observed missing provider")
					return
				}
				if len(GetEnabledCustomProviders()) == 0 {
					errCh <- fmt.Errorf("reader observed empty enabled provider list")
					return
				}
				_ = GetAllProviders()
				_ = IsProviderRegistered("concurrent")
				_ = IsCustomProvider("concurrent")
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 25; j++ {
			if err := ReloadCustomProviders(); err != nil {
				errCh <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}

func TestCustomOAuthFallbackReloadsWithoutRedis(t *testing.T) {
	db := setupCustomOAuthRegistryTestDB(t)
	provider := newRegistryTestProvider("fallback")
	require.NoError(t, db.Create(provider).Error)
	require.NoError(t, LoadCustomProviders())
	require.True(t, requireCustomProviderConfig(t, "fallback").Enabled)

	provider.Enabled = false
	require.NoError(t, db.Save(provider).Error)
	stop := make(chan struct{})
	done := make(chan struct{})
	t.Cleanup(func() {
		close(stop)
		<-done
	})
	go func() {
		defer close(done)
		runCustomProviderSync(10*time.Millisecond, stop)
	}()

	require.Eventually(t, func() bool {
		current := GetProvider("fallback")
		generic, ok := current.(*GenericOAuthProvider)
		return ok && !generic.IsEnabled()
	}, time.Second, 10*time.Millisecond, "Redis 关闭时 60 秒兜底逻辑必须能从数据库收敛")
}

func TestSyncCustomProvidersSkipsNonPositiveFrequency(t *testing.T) {
	done := make(chan struct{})
	go func() {
		SyncCustomProviders(0)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("frequency<=0 时不应启动轮询")
	}
}
