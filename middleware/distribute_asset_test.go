package middleware

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// §15-5 Distribute 端到端：asset:// 引用校验在选渠道之前执行；
// 通过后无渠道时报「素材所在账号暂无可用的 xx 渠道」。

var initModelOnce sync.Once

func setupDistributeDB(t *testing.T) *gorm.DB {
	t.Helper()
	t.Cleanup(arkassetlib.DisableGroupGateForTest())
	// model 的 SQL 片段（commonGroupCol 等）只有 chooseDB 才初始化；
	// 走一次内存 sqlite 的 InitDB 让它们就位（只跑一次）。
	initModelOnce.Do(func() {
		_ = os.Setenv("SQL_DSN", "local")
		common.SQLitePath = ":memory:"
		master := common.IsMasterNode
		common.IsMasterNode = false
		if err := model.InitDB(); err != nil {
			panic("init model db: " + err.Error())
		}
		common.IsMasterNode = master
	})
	if err := i18n.Init(); err != nil { // Distribute 的失败路径走 i18n.T，未初始化会 nil panic
		t.Fatalf("i18n init: %v", err)
	}
	db, err := gorm.Open(sqlite.Open("file:distribute-"+strings.NewReplacer("/", "_").Replace(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Channel{}, &model.Ability{},
		&model.ArkAsset{}, &model.ArkAssetGroup{}, &model.ArkAssetUserOverride{}, &model.Token{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	prev := model.DB
	model.DB = db
	prevRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { model.DB = prev; common.RedisEnabled = prevRedis })
	prevMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = prevMem })
	return db
}

func runDistribute(t *testing.T, userId int, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	// 模拟前置鉴权中间件写入的用户 id。
	c.Set("id", userId)
	Distribute()(c)
	return rec
}

func seedAssetUser(t *testing.T, db *gorm.DB) (userId int, assetId string) {
	t.Helper()
	u := &model.User{Username: "distuser", Password: "x", Status: common.UserStatusEnabled, AffCode: "aff-dist", Group: "default", KycStatus: model.KYCStatusApproved}
	if err := db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	hash := arkassetlib.HashScope("scope-dist")
	db.Create(&model.ArkAsset{
		UserId: u.Id, ScopeHash: hash, UpstreamAssetId: "dist-asset-1",
		UpstreamGroupId: "g", AssetType: "Image", Status: model.ArkAssetStatusActive, Source: model.ArkAssetSourceApi,
	})
	return u.Id, "dist-asset-1"
}

func enableLib(t *testing.T) {
	t.Helper()
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	settings.Enabled = true
	t.Cleanup(func() { *settings = snap })
}

// 他人素材 → 400 中文文案，不进入选渠道。
func TestDistributeRejectsOthersAsset(t *testing.T) {
	db := setupDistributeDB(t)
	enableLib(t)
	_, assetId := seedAssetUser(t, db)
	// 另一个用户引用不属于自己的素材。
	other := &model.User{Username: "distother", Password: "x", Status: common.UserStatusEnabled, AffCode: "aff-other", Group: "default"}
	db.Create(other)

	rec := runDistribute(t, other.Id, "/api/v3/contents/generations/tasks", `{"model":"m1","image":"asset://`+assetId+`"}`)
	body := rec.Body.String()
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, body)
	}
	if !strings.Contains(body, "不存在或无权使用") {
		t.Fatalf("body = %s", body)
	}
}

// 本人素材但无任何匹配渠道 → 503「素材所在账号暂无可用的 xx 渠道」。
func TestDistributeNoChannelInScope(t *testing.T) {
	db := setupDistributeDB(t)
	enableLib(t)
	userId, assetId := seedAssetUser(t, db)

	// 有一个渠道但它的 settings 不含素材 AK/SK → scope 对不上（过滤器滤掉）。
	w := uint(10)
	db.Create(&model.Channel{Id: 301, Name: "no-ark", Type: 45, Status: common.ChannelStatusEnabled,
		Group: "default", Models: "m1", Weight: &w, Key: "k"})
	db.Create(&model.Ability{Group: "default", Model: "m1", ChannelId: 301, Enabled: true, Weight: 10})

	rec := runDistribute(t, userId, "/api/v3/contents/generations/tasks", `{"model":"m1","image":"asset://`+assetId+`"}`)
	body := rec.Body.String()
	if !strings.Contains(body, "素材所在账号暂无可用的") {
		t.Fatalf("status=%d body = %s, want scoped no-channel message", rec.Code, body)
	}
}

// 本人素材 + scope 匹配的渠道 → 通过校验并选中该渠道（过滤器不拦正确渠道）。
func TestDistributeSelectsScopedChannel(t *testing.T) {
	db := setupDistributeDB(t)
	enableLib(t)
	userId, assetId := seedAssetUser(t, db)

	// 渠道的 scope 由 ChannelScopeHash 算出：需要与素材行的 scope hash 一致。
	// 最简单：先建渠道，算出其 scope hash，再回填素材行。
	settingsJSON := `{"ark_asset_access_key":"AKX","ark_asset_secret_key":"SKY","ark_asset_endpoint":"https://ark.example.com"}`
	w := uint(10)
	baseURL := "https://ark.example.com"
	ch := model.Channel{Id: 302, Name: "ark-ch", Type: constant.ChannelTypeVolcEngine, Status: common.ChannelStatusEnabled,
		Group: "default", Models: "m1", Weight: &w, Key: "k", OtherSettings: settingsJSON, BaseURL: &baseURL}
	db.Create(&ch)
	db.Create(&model.Ability{Group: "default", Model: "m1", ChannelId: 302, Enabled: true, Weight: 10})

	hash, ok := arkassetlib.ChannelScopeHash(&ch)
	if !ok {
		t.Fatal("channel scope hash failed")
	}
	db.Model(&model.ArkAsset{}).Where("upstream_asset_id = ?", assetId).Update("scope_hash", hash)

	rec := runDistribute(t, userId, "/api/v3/contents/generations/tasks", `{"model":"m1","image":"asset://`+assetId+`"}`)
	// 通过校验后还会继续走（渠道选中或后续失败），但绝不能是引用校验的 400。
	if strings.Contains(rec.Body.String(), "不存在或无权使用") {
		t.Fatalf("own asset in-scope must pass validation: %d %s", rec.Code, rec.Body.String())
	}
}
