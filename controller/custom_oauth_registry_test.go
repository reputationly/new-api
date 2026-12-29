package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func callCustomOAuthHandler(
	t *testing.T,
	handler gin.HandlerFunc,
	method string,
	id string,
	body string,
) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, "/api/oauth/custom", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	handler(c)
	require.Equal(t, http.StatusOK, rec.Code)

	var response map[string]any
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
	require.Equal(t, true, response["success"], rec.Body.String())
	return response
}

func TestCustomOAuthCRUDSyncsRegistryAndVersion(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf(
		"file:%s?mode=memory&cache=shared",
		strings.ReplaceAll(t.Name(), "/", "_"),
	)
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Option{}, &model.CustomOAuthProvider{}, &model.UserOAuthBinding{}))

	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		_ = sqlDB.Close()
	})

	mr := miniredis.RunT(t)
	previousRDB, previousRedisEnabled := common.RDB, common.RedisEnabled
	common.RDB = redis.NewClient(&redis.Options{Addr: mr.Addr()})
	common.RedisEnabled = true
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RDB, common.RedisEnabled = previousRDB, previousRedisEnabled
	})

	const slug = "controller-sync"
	const renamedSlug = "controller-sync-renamed"
	require.NoError(t, oauth.ReloadCustomProviders())
	t.Cleanup(func() {
		oauth.Unregister(slug)
		oauth.Unregister(renamedSlug)
	})

	createBody := `{
		"name": "Controller Sync",
		"slug": "controller-sync",
		"enabled": true,
		"client_id": "controller-client",
		"client_secret": "controller-secret",
		"authorization_endpoint": "https://oauth.example.com/authorize",
		"token_endpoint": "https://oauth.example.com/token",
		"user_info_endpoint": "https://oauth.example.com/userinfo",
		"scopes": "openid profile email"
	}`
	callCustomOAuthHandler(t, CreateCustomOAuthProvider, http.MethodPost, "", createBody)

	created, err := model.GetCustomOAuthProviderBySlug(slug)
	require.NoError(t, err)
	provider := oauth.GetProvider(slug)
	require.NotNil(t, provider)
	assert.True(t, provider.IsEnabled())
	assert.Equal(t, "Controller Sync", provider.GetName())
	version, err := mr.Get("cache_version:custom_oauth")
	require.NoError(t, err)
	assert.Equal(t, "1", version)

	updateBody := `{"slug": "controller-sync-renamed", "enabled": false}`
	callCustomOAuthHandler(t, UpdateCustomOAuthProvider, http.MethodPut, strconv.Itoa(created.Id), updateBody)

	assert.Nil(t, oauth.GetProvider(slug), "改 slug 后旧注册 key 必须移除")
	updated := oauth.GetProvider(renamedSlug)
	require.NotNil(t, updated)
	assert.False(t, updated.IsEnabled())
	assert.Empty(t, oauth.GetEnabledCustomProviders())
	version, err = mr.Get("cache_version:custom_oauth")
	require.NoError(t, err)
	assert.Equal(t, "2", version)

	callCustomOAuthHandler(t, DeleteCustomOAuthProvider, http.MethodDelete, strconv.Itoa(created.Id), "")

	assert.Nil(t, oauth.GetProvider(renamedSlug))
	version, err = mr.Get("cache_version:custom_oauth")
	require.NoError(t, err)
	assert.Equal(t, "3", version)
}
