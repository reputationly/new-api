package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupPreferenceDB(t *testing.T) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:chanpreference-"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&Channel{}, &Ability{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	prevDB := DB
	DB = db
	t.Cleanup(func() { DB = prevDB })

	high, low := int64(100), int64(50)
	highWeight, lowWeight := uint(1), uint(100)
	for _, ch := range []Channel{
		{Id: 301, Name: "high", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "m1", Weight: &highWeight, Priority: &high},
		{Id: 302, Name: "low", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "m1", Weight: &lowWeight, Priority: &low},
	} {
		c := ch
		if err := db.Create(&c).Error; err != nil {
			t.Fatalf("create channel: %v", err)
		}
	}
	for _, ab := range []Ability{
		{Group: "default", Model: "m1", ChannelId: 301, Enabled: true, Priority: &high, Weight: 1},
		{Group: "default", Model: "m1", ChannelId: 302, Enabled: true, Priority: &low, Weight: 100},
	} {
		if err := db.Create(&ab).Error; err != nil {
			t.Fatalf("create ability: %v", err)
		}
	}
}

func TestPreferenceCannotCrossPriorityMemory(t *testing.T) {
	setupPreferenceDB(t)
	prev := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() { common.MemoryCacheEnabled = prev })
	InitChannelCache()

	// 低优先级渠道权重再高，也不能被亲和直接选中。
	for i := 0; i < 20; i++ {
		ch, used, err := GetRandomSatisfiedChannelFilteredWithPreference("default", "m1", 0, nil, 302)
		if err != nil || ch == nil || ch.Id != 301 || used {
			t.Fatalf("lower-priority preference crossed tier: ch=%v used=%v err=%v", ch, used, err)
		}
	}
	// 偏好就在最高层时不再按权重随机，返回 used=true。
	ch, used, err := GetRandomSatisfiedChannelFilteredWithPreference("default", "m1", 0, nil, 301)
	if err != nil || ch == nil || ch.Id != 301 || !used {
		t.Fatalf("same-tier preference not honored: ch=%v used=%v err=%v", ch, used, err)
	}
}

func TestPreferenceCannotCrossPriorityDB(t *testing.T) {
	setupPreferenceDB(t)
	prev := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = prev })

	ch, used, err := GetRandomSatisfiedChannelFilteredWithPreference("default", "m1", 0, nil, 302)
	if err != nil || ch == nil || ch.Id != 301 || used {
		t.Fatalf("DB lower-priority preference crossed tier: ch=%v used=%v err=%v", ch, used, err)
	}
	ch, used, err = GetRandomSatisfiedChannelFilteredWithPreference("default", "m1", 0, nil, 301)
	if err != nil || ch == nil || ch.Id != 301 || !used {
		t.Fatalf("DB same-tier preference not honored: ch=%v used=%v err=%v", ch, used, err)
	}
}

func TestChannelRoutingFingerprintChangesWithWeight(t *testing.T) {
	setupPreferenceDB(t)
	prev := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() { common.MemoryCacheEnabled = prev })
	InitChannelCache()

	before, err := GetChannelRoutingFingerprint("default", "m1")
	if err != nil || before == "" {
		t.Fatalf("fingerprint before: %q err=%v", before, err)
	}
	weight := uint(2)
	if err := DB.Model(&Channel{}).Where("id = ?", 301).Update("weight", weight).Error; err != nil {
		t.Fatalf("update channel weight: %v", err)
	}
	if err := DB.Model(&Ability{}).Where("channel_id = ?", 301).Update("weight", weight).Error; err != nil {
		t.Fatalf("update ability weight: %v", err)
	}
	InitChannelCache()

	after, err := GetChannelRoutingFingerprint("default", "m1")
	if err != nil || after == "" {
		t.Fatalf("fingerprint after: %q err=%v", after, err)
	}
	if after == before {
		t.Fatalf("fingerprint did not change after weight update: %q", after)
	}
}
