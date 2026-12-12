package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// §15-5 选路服务层：CacheGetRandomSatisfiedChannel（首次与重试共用同一入口）
// 从 gin context 读素材库过滤器并生效。service 包不 import arkassetlib，
// 这里直接以相同的 func 形态写入 context key 来模拟。
func TestCacheGetRandomSatisfiedChannel_ContextFilter(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:chanselectfilter?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Channel{}, &model.Ability{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	prev := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = prev })
	prevMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = prevMem })

	w := uint(10)
	for _, ch := range []model.Channel{
		{Id: 201, Name: "in", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "m1", Weight: &w},
		{Id: 202, Name: "out", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "m1", Weight: &w},
	} {
		c := ch
		if err := db.Create(&c).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, ab := range []model.Ability{
		{Group: "default", Model: "m1", ChannelId: 201, Enabled: true, Weight: 10},
		{Group: "default", Model: "m1", ChannelId: 202, Enabled: true, Weight: 10},
	} {
		if err := db.Create(&ab).Error; err != nil {
			t.Fatal(err)
		}
	}

	newCtx := func(withFilter bool) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		if withFilter {
			common.SetContextKey(c, constant.ContextKeyArkAssetChannelFilter, func(ch *model.Channel) bool {
				return ch.Id == 201
			})
		}
		return c
	}

	// 带过滤器：50 次全中 201。
	for i := 0; i < 50; i++ {
		ch, _, err := CacheGetRandomSatisfiedChannel(&RetryParam{
			Ctx: newCtx(true), ModelName: "m1", TokenGroup: "default",
		})
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if ch == nil || ch.Id != 201 {
			t.Fatalf("filtered picked %v, want 201", ch)
		}
	}

	// 不带过滤器：两个都能命中。
	seen := map[int]bool{}
	for i := 0; i < 80; i++ {
		ch, _, _ := CacheGetRandomSatisfiedChannel(&RetryParam{
			Ctx: newCtx(false), ModelName: "m1", TokenGroup: "default",
		})
		if ch != nil {
			seen[ch.Id] = true
		}
	}
	if !seen[201] || !seen[202] {
		t.Fatalf("unfiltered seen=%v", seen)
	}

	// 过滤器全滤掉 → nil channel（上层据此报「素材所在账号暂无可用的 xx 渠道」）。
	c := newCtx(true)
	common.SetContextKey(c, constant.ContextKeyArkAssetChannelFilter, func(ch *model.Channel) bool { return false })
	ch, _, err := CacheGetRandomSatisfiedChannel(&RetryParam{
		Ctx: c, ModelName: "m1", TokenGroup: "default",
	})
	if err != nil || ch != nil {
		t.Fatalf("all-filtered: ch=%v err=%v", ch, err)
	}
}
