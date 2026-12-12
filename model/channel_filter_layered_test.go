package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
)

// A4：过滤器存在时先过滤再分层。高优先级层（priority 100）的渠道被滤掉后，
// 低优先级层（priority 10）里唯一符合 scope 的渠道必须能被选中——retry=0 也不例外。
func setupLayeredDB(t *testing.T) {
	t.Helper()
	db := setupFilterDB(t)
	hi := int64(100)
	lo := int64(10)
	w := uint(10)
	for _, ch := range []Channel{
		{Id: 201, Name: "hi-out-of-scope", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "m2", Weight: &w},
		{Id: 202, Name: "lo-in-scope", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "m2", Weight: &w},
	} {
		c := ch
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("create channel %d: %v", c.Id, err)
		}
	}
	for _, ab := range []Ability{
		{Group: "default", Model: "m2", ChannelId: 201, Enabled: true, Weight: 10, Priority: &hi},
		{Group: "default", Model: "m2", ChannelId: 202, Enabled: true, Weight: 10, Priority: &lo},
	} {
		if err := db.Create(&ab).Error; err != nil {
			t.Fatalf("create ability: %v", err)
		}
	}
}

func onlyChannel202(ch *Channel) bool { return ch.Id == 202 }

func TestGetChannelFilteredLayered_DBPath(t *testing.T) {
	setupLayeredDB(t)
	prevMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = prevMem })

	// retry=0 也必须落到过滤后的低优先级层（202）。
	for i := 0; i < 30; i++ {
		ch, err := GetChannelFiltered("default", "m2", 0, onlyChannel202)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if ch == nil || ch.Id != 202 {
			t.Fatalf("picked %v, want 202", ch)
		}
	}
	// retry 超出层数取最后一层，仍是 202。
	ch, err := GetChannelFiltered("default", "m2", 5, onlyChannel202)
	if err != nil || ch == nil || ch.Id != 202 {
		t.Fatalf("retry clamp: ch=%v err=%v", ch, err)
	}
	// 无过滤器时高优先级层 201 优先。
	ch, err = GetChannelFiltered("default", "m2", 0, nil)
	if err != nil || ch == nil || ch.Id != 201 {
		t.Fatalf("unfiltered should prefer hi layer: ch=%v err=%v", ch, err)
	}
}

func TestGetChannelFilteredLayered_MemoryPath(t *testing.T) {
	setupLayeredDB(t)
	prevMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() { common.MemoryCacheEnabled = prevMem })
	InitChannelCache()

	for i := 0; i < 30; i++ {
		ch, err := GetRandomSatisfiedChannelFiltered("default", "m2", 0, onlyChannel202)
		if err != nil {
			t.Fatalf("err: %v", err)
		}
		if ch == nil || ch.Id != 202 {
			t.Fatalf("memory picked %v, want 202", ch)
		}
	}
}
