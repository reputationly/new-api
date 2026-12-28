package controller

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestAddChannelRefreshesLocalChannelCacheImmediately(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "_"))
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&model.Channel{}, &model.Ability{}))

	previousDB := model.DB
	previousMemoryCache := common.MemoryCacheEnabled
	previousRDB, previousRedisEnabled := common.RDB, common.RedisEnabled
	model.DB = db
	common.MemoryCacheEnabled = true
	common.RDB, common.RedisEnabled = nil, false
	t.Cleanup(func() {
		model.DB = previousDB
		common.MemoryCacheEnabled = previousMemoryCache
		common.RDB, common.RedisEnabled = previousRDB, previousRedisEnabled
		_ = sqlDB.Close()
	})

	model.InitChannelCache()
	_, err = model.GetRandomSatisfiedChannel("default", "add-cache-model", 0)
	require.NoError(t, err)

	body := `{
		"mode":"single",
		"channel":{
			"name":"add-cache-test",
			"type":1,
			"key":"sk-add-cache-test",
			"models":"add-cache-model",
			"group":"default",
			"status":1
		}
	}`
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/channel/", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	AddChannel(c)

	require.Equal(t, http.StatusOK, rec.Code)
	var response map[string]any
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &response))
	require.Equal(t, true, response["success"], rec.Body.String())

	channel, err := model.GetRandomSatisfiedChannel("default", "add-cache-model", 0)
	require.NoError(t, err)
	require.NotNil(t, channel, "AddChannel 成功后本副本渠道缓存必须立即可路由")
	require.Equal(t, "add-cache-test", channel.Name)
}
