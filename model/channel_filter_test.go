package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

// §15-5 素材库路由过滤：GetRandomSatisfiedChannelFiltered 在内存缓存与 DB 两路径都生效。

func seedFilterChannels(t *testing.T, db *gorm.DB) {
	t.Helper()
	w := uint(10)
	for _, ch := range []Channel{
		{Id: 101, Name: "in-scope", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "m1", Weight: &w},
		{Id: 102, Name: "out-scope", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "m1", Weight: &w},
	} {
		c := ch
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("create channel %d: %v", c.Id, err)
		}
	}
	for _, ab := range []Ability{
		{Group: "default", Model: "m1", ChannelId: 101, Enabled: true, Weight: 10},
		{Group: "default", Model: "m1", ChannelId: 102, Enabled: true, Weight: 10},
	} {
		if err := db.Create(&ab).Error; err != nil {
			t.Fatalf("create ability: %v", err)
		}
	}
}

func setupFilterDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:chanfilter-"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Channel{}, &Ability{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	prev := DB
	DB = db
	t.Cleanup(func() { DB = prev })
	seedFilterChannels(t, db)
	return db
}

func onlyChannel101(ch *Channel) bool { return ch.Id == 101 }

// DB 路径：过滤器生效，且滤光后返回 nil（由上层决定报「暂无可用的 xx 渠道」）。
func TestGetRandomSatisfiedChannelFiltered_DBPath(t *testing.T) {
	setupFilterDB(t)
	prevMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = prevMem })

	// 无过滤器：两个渠道都能选中（采 20 次至少各出现一次——权重相同，概率上几乎必然；
	// 为避免随机失败只断言不报错且非 nil）。
	ch, err := GetRandomSatisfiedChannelFiltered("default", "m1", 0, nil)
	if err != nil || ch == nil {
		t.Fatalf("unfiltered: ch=%v err=%v", ch, err)
	}

	// 只留 101：选 50 次都必须是 101。
	for i := 0; i < 50; i++ {
		ch, err = GetRandomSatisfiedChannelFiltered("default", "m1", 0, onlyChannel101)
		if err != nil {
			t.Fatalf("filtered err: %v", err)
		}
		if ch == nil || ch.Id != 101 {
			t.Fatalf("filtered picked %v, want 101", ch)
		}
	}

	// 全部滤掉 → nil,nil。
	ch, err = GetRandomSatisfiedChannelFiltered("default", "m1", 0, func(c *Channel) bool { return false })
	if err != nil || ch != nil {
		t.Fatalf("all-filtered: ch=%v err=%v, want nil,nil", ch, err)
	}
}

// 内存缓存路径：同一语义。
func TestGetRandomSatisfiedChannelFiltered_MemoryPath(t *testing.T) {
	setupFilterDB(t)
	prevMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() { common.MemoryCacheEnabled = prevMem })
	InitChannelCache()

	for i := 0; i < 50; i++ {
		ch, err := GetRandomSatisfiedChannelFiltered("default", "m1", 0, onlyChannel101)
		if err != nil {
			t.Fatalf("filtered err: %v", err)
		}
		if ch == nil || ch.Id != 101 {
			t.Fatalf("memory path filtered picked %v, want 101", ch)
		}
	}
	ch, err := GetRandomSatisfiedChannelFiltered("default", "m1", 0, func(c *Channel) bool { return false })
	if err != nil || ch != nil {
		t.Fatalf("memory all-filtered: ch=%v err=%v, want nil,nil", ch, err)
	}

	// 不过滤时两个渠道都在候选集里（各出现至少一次，50 次采样）。
	seen := map[int]bool{}
	for i := 0; i < 50; i++ {
		ch, err = GetRandomSatisfiedChannelFiltered("default", "m1", 0, nil)
		if err == nil && ch != nil {
			seen[ch.Id] = true
		}
	}
	if !seen[101] || !seen[102] {
		t.Fatalf("unfiltered should reach both channels, seen=%v", seen)
	}
}
