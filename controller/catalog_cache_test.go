package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupCatalogCacheTest(t *testing.T) (*gorm.DB, *miniredis.Miniredis) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(
		&model.Channel{},
		&model.Ability{},
		&model.Model{},
		&model.Vendor{},
	))

	previousDB := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previousDB
		model.InvalidatePricingCache()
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

	model.InvalidatePricingCache()
	return db, mr
}

func seedCatalogModelAbility(t *testing.T, db *gorm.DB, modelName string) {
	t.Helper()
	channel := &model.Channel{
		Name:   "catalog-" + modelName,
		Type:   1,
		Key:    "sk-catalog-test",
		Status: common.ChannelStatusEnabled,
		Group:  "default",
		Models: modelName,
	}
	require.NoError(t, db.Create(channel).Error)
	require.NoError(t, db.Create(&model.Ability{
		ChannelId: channel.Id,
		Group:     "default",
		Model:     modelName,
		Enabled:   true,
	}).Error)
}

func catalogModelMetaVersion(t *testing.T, mr *miniredis.Miniredis) string {
	t.Helper()
	version, err := mr.Get("cache_version:model_meta")
	require.NoError(t, err)
	return version
}

func findPricing(t *testing.T, modelName string) model.Pricing {
	t.Helper()
	for _, pricing := range model.GetPricing() {
		if pricing.ModelName == modelName {
			return pricing
		}
	}
	t.Fatalf("pricing entry not found: %s", modelName)
	return model.Pricing{}
}

func vendorNameByID(vendorID int) string {
	for _, vendor := range model.GetVendors() {
		if vendor.ID == vendorID {
			return vendor.Name
		}
	}
	return ""
}

func callCatalogJSONHandler(
	t *testing.T,
	handler gin.HandlerFunc,
	method string,
	id string,
	body string,
) {
	t.Helper()
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(method, "/api/catalog", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	handler(c)
	require.Equal(t, http.StatusOK, rec.Code)
	var response map[string]any
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
	require.Equal(t, true, response["success"], rec.Body.String())
}

func TestVendorCRUDRefreshesPricingCacheAndNotifies(t *testing.T) {
	db, mr := setupCatalogCacheTest(t)
	seedCatalogModelAbility(t, db, "vendor-catalog-model")
	model.RefreshPricing()
	require.Empty(t, model.GetVendors())

	callCatalogJSONHandler(
		t,
		CreateVendorMeta,
		http.MethodPost,
		"",
		`{"name":"Catalog Vendor","description":"old","icon":"old-icon","status":1}`,
	)
	var created model.Vendor
	require.NoError(t, db.Where("name = ?", "Catalog Vendor").First(&created).Error)
	assert.Equal(t, "Catalog Vendor", vendorNameByID(created.Id))
	assert.Equal(t, "1", catalogModelMetaVersion(t, mr))

	callCatalogJSONHandler(
		t,
		UpdateVendorMeta,
		http.MethodPut,
		fmt.Sprintf("%d", created.Id),
		fmt.Sprintf(
			`{"id":%d,"name":"Catalog Vendor Renamed","description":"new","icon":"new-icon","status":1}`,
			created.Id,
		),
	)
	assert.Equal(t, "Catalog Vendor Renamed", vendorNameByID(created.Id))
	assert.Equal(t, "2", catalogModelMetaVersion(t, mr))

	callCatalogJSONHandler(
		t,
		DeleteVendorMeta,
		http.MethodDelete,
		fmt.Sprintf("%d", created.Id),
		"",
	)
	assert.Empty(t, vendorNameByID(created.Id))
	assert.Equal(t, "3", catalogModelMetaVersion(t, mr))
}

func TestSyncUpstreamModelsRefreshesCatalogCacheAndNotifies(t *testing.T) {
	db, mr := setupCatalogCacheTest(t)
	const modelName = "sync-catalog-model"
	seedCatalogModelAbility(t, db, modelName)
	model.RefreshPricing()
	initial := findPricing(t, modelName)
	require.Empty(t, initial.Description)
	require.Zero(t, initial.VendorID)

	var modelsPayload atomic.Value
	var vendorsPayload atomic.Value
	modelsPayload.Store([]byte(`{"success":true,"data":[{
		"model_name":"sync-catalog-model",
		"description":"From upstream",
		"icon":"upstream-icon",
		"tags":"chat",
		"vendor_name":"Catalog Vendor",
		"name_rule":0,
		"status":1
	}]}`))
	vendorsPayload.Store([]byte(`{"success":true,"data":[{
		"name":"Catalog Vendor",
		"description":"Vendor from upstream",
		"icon":"vendor-icon",
		"status":1
	}]}`))
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/newapi/models.json":
			_, _ = w.Write(modelsPayload.Load().([]byte))
		case "/api/newapi/vendors.json":
			_, _ = w.Write(vendorsPayload.Load().([]byte))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(upstream.Close)
	t.Setenv("SYNC_UPSTREAM_BASE", upstream.URL)

	callCatalogJSONHandler(t, SyncUpstreamModels, http.MethodPost, "", "")
	var created model.Model
	require.NoError(t, db.Where("model_name = ?", modelName).First(&created).Error)
	require.NotZero(t, created.VendorID)
	assert.Equal(t, "From upstream", created.Description)
	refreshed := findPricing(t, modelName)
	assert.Equal(t, "From upstream", refreshed.Description)
	assert.Equal(t, created.VendorID, refreshed.VendorID)
	assert.Equal(t, "Catalog Vendor", vendorNameByID(created.VendorID))
	assert.Equal(t, "1", catalogModelMetaVersion(t, mr))

	// 覆盖更新只允许处理 sync_official<>0 的模型；同步新建时该字段为 0，这里打开以覆盖该分支。
	require.NoError(t, db.Model(&model.Model{}).Where("id = ?", created.Id).Update("sync_official", 1).Error)

	modelsPayload.Store([]byte(`{"success":true,"data":[{
		"model_name":"sync-catalog-model",
		"description":"Updated upstream",
		"icon":"new-icon",
		"tags":"updated",
		"vendor_name":"Catalog Vendor Updated",
		"name_rule":0,
		"status":1
	}]}`))
	vendorsPayload.Store([]byte(`{"success":true,"data":[
		{"name":"Catalog Vendor","description":"Vendor from upstream","icon":"vendor-icon","status":1},
		{"name":"Catalog Vendor Updated","description":"New vendor","icon":"new-vendor-icon","status":1}
	]}`))
	callCatalogJSONHandler(
		t,
		SyncUpstreamModels,
		http.MethodPost,
		"",
		`{"overwrite":[{"model_name":"sync-catalog-model","fields":["description","icon","tags","vendor"]}]}`,
	)
	require.NoError(t, db.Where("model_name = ?", modelName).First(&created).Error)
	assert.Equal(t, "Updated upstream", created.Description)
	assert.NotEqual(t, refreshed.VendorID, created.VendorID)
	updated := findPricing(t, modelName)
	assert.Equal(t, "Updated upstream", updated.Description)
	assert.Equal(t, created.VendorID, updated.VendorID)
	assert.Equal(t, "Catalog Vendor Updated", vendorNameByID(created.VendorID))
	assert.Equal(t, "2", catalogModelMetaVersion(t, mr))
}
