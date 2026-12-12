package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// 修复项 7：自助 REST 只展示托管 scope 下的组；托管未配置时列表为空；
// 响应不含 scope_hash，带 asset_count / processing_count。

func setupArkSelfTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	service.InitHttpClient()
	dsn := "file:" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Channel{}, &model.ArkAssetGroup{}, &model.ArkAsset{}, &model.ArkAssetUserOverride{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	orig := model.DB
	model.DB = db
	origRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() {
		model.DB = orig
		common.RedisEnabled = origRedis
	})
	return db
}

func TestArkAssetSelfListGroupsScopeRestriction(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db := setupArkSelfTestDB(t)

	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	defer func() { *settings = snap }()
	settings.Enabled = true

	u := &model.User{Username: "selfuser", AffCode: "self-aff-1"}
	if err := db.Create(u).Error; err != nil {
		t.Fatalf("user: %v", err)
	}

	// 未配置托管渠道 → 空列表。
	db.Create(&model.ArkAssetGroup{
		UserId: u.Id, ScopeHash: "any-scope", UpstreamGroupId: "g-pre",
		GroupType: model.ArkAssetGroupTypeAIGC, Source: model.ArkAssetSourceApi, Name: "pre",
	})
	callList := func() map[string]any {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("id", u.Id)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/ark-asset/self/groups", nil)
		ArkAssetSelfListGroups(c)
		var body struct {
			Success bool           `json:"success"`
			Data    map[string]any `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode: %v body=%s", err, w.Body.String())
		}
		if !body.Success {
			t.Fatalf("not success: %s", w.Body.String())
		}
		return body.Data
	}
	data := callList()
	if total, _ := data["total"].(float64); total != 0 {
		t.Fatalf("hosting not configured → empty list expected, got total=%v", total)
	}

	// 配置托管渠道。
	baseURL := "https://ark.cn-beijing.volces.com"
	ch := model.Channel{
		Name: "hosting", Type: constant.ChannelTypeVolcEngine, Key: "ck", BaseURL: &baseURL,
		Status:        common.ChannelStatusEnabled,
		OtherSettings: `{"ark_asset_access_key":"AK","ark_asset_secret_key":"SK"}`,
	}
	if err := db.Create(&ch).Error; err != nil {
		t.Fatalf("channel: %v", err)
	}
	settings.HostingChannelId = ch.Id

	// 托管 scope 的组 + 素材（1 Active + 1 Processing）。
	scopeHash, err := arkassetlib.HostingScopeHash()
	if err != nil {
		t.Fatalf("hosting scope hash: %v", err)
	}
	db.Create(&model.ArkAssetGroup{
		UserId: u.Id, ScopeHash: scopeHash, UpstreamGroupId: "g-in",
		GroupType: model.ArkAssetGroupTypeAIGC, Source: model.ArkAssetSourceApi, Name: "inscope",
	})
	db.Create(&model.ArkAsset{
		UserId: u.Id, ScopeHash: scopeHash, UpstreamAssetId: "a1", UpstreamGroupId: "g-in",
		AssetType: "Image", Status: model.ArkAssetStatusActive, Source: model.ArkAssetSourceApi,
	})
	db.Create(&model.ArkAsset{
		UserId: u.Id, ScopeHash: scopeHash, UpstreamAssetId: "a2", UpstreamGroupId: "g-in",
		AssetType: "Image", Status: model.ArkAssetStatusProcessing, Source: model.ArkAssetSourceApi,
	})
	db.Create(&model.ArkAsset{
		UserId: u.Id, ScopeHash: scopeHash, UpstreamAssetId: "a3", UpstreamGroupId: "g-in",
		AssetType: "Image", Status: model.ArkAssetStatusFailed, Source: model.ArkAssetSourceApi,
	})

	data = callList()
	if total, _ := data["total"].(float64); total != 1 {
		t.Fatalf("only hosting-scope group visible, got total=%v", total)
	}
	items, _ := data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items len=%d", len(items))
	}
	item, _ := items[0].(map[string]any)
	if _, leaked := item["scope_hash"]; leaked {
		t.Fatal("scope_hash must not be exposed to frontend")
	}
	if item["asset_count"].(float64) != 3 {
		t.Fatalf("asset_count=%v want 3", item["asset_count"])
	}
	if item["processing_count"].(float64) != 1 {
		t.Fatalf("processing_count=%v want 1", item["processing_count"])
	}
	if item["name"] != "inscope" {
		t.Fatalf("name=%v", item["name"])
	}
}
