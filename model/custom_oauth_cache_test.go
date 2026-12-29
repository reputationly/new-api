package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupCustomOAuthCacheTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&Option{}, &CustomOAuthProvider{}, &UserOAuthBinding{}))

	previousDB := DB
	DB = db
	t.Cleanup(func() {
		DB = previousDB
		_ = sqlDB.Close()
	})
	return db
}

func newCacheVersionCustomOAuthProvider(slug string) *CustomOAuthProvider {
	return &CustomOAuthProvider{
		Name:                  "Cache Version OAuth",
		Slug:                  slug,
		Enabled:               true,
		ClientId:              "cache-version-client",
		ClientSecret:          "cache-version-secret",
		AuthorizationEndpoint: "https://oauth.example.com/authorize",
		TokenEndpoint:         "https://oauth.example.com/token",
		UserInfoEndpoint:      "https://oauth.example.com/userinfo",
		Scopes:                "openid profile email",
	}
}

func TestCustomOAuthProviderWritesNotify(t *testing.T) {
	mr := withCacheVersionRedis(t)
	setupCustomOAuthCacheTestDB(t)
	provider := newCacheVersionCustomOAuthProvider("cache-version-oauth")

	require.NoError(t, CreateCustomOAuthProvider(provider))
	assert.Equal(t, "1", versionValue(t, mr, CacheDomainCustomOAuth))

	provider.Enabled = false
	provider.ClientId = "cache-version-client-2"
	require.NoError(t, UpdateCustomOAuthProvider(provider))
	assert.Equal(t, "2", versionValue(t, mr, CacheDomainCustomOAuth))

	require.NoError(t, DeleteCustomOAuthProvider(provider.Id))
	assert.Equal(t, "3", versionValue(t, mr, CacheDomainCustomOAuth))
}

func TestCustomOAuthProviderFailedWriteDoesNotNotify(t *testing.T) {
	mr := withCacheVersionRedis(t)
	db := setupCustomOAuthCacheTestDB(t)

	invalid := newCacheVersionCustomOAuthProvider("cache-version-invalid")
	invalid.ClientId = ""
	require.Error(t, CreateCustomOAuthProvider(invalid))
	assert.False(t, mr.Exists(versionKey(CacheDomainCustomOAuth)))

	require.NoError(t, db.Migrator().DropTable(&CustomOAuthProvider{}))
	valid := newCacheVersionCustomOAuthProvider("cache-version-db-error")
	require.Error(t, CreateCustomOAuthProvider(valid))
	assert.False(t, mr.Exists(versionKey(CacheDomainCustomOAuth)))
}
