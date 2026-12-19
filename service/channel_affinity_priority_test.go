package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func buildAffinityTestContext(key string) *gin.Context {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"prompt_cache_key":"`+key+`"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	return ctx
}

func TestChannelAffinityDoesNotRenewAfterWeightChange(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:affinityweight-"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&model.Channel{}, &model.Ability{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	prevDB := model.DB
	model.DB = db
	t.Cleanup(func() { model.DB = prevDB })
	prevMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = true
	t.Cleanup(func() { common.MemoryCacheEnabled = prevMem })

	priority := int64(100)
	zero, hundred := uint(0), uint(100)
	for _, ch := range []model.Channel{
		{Id: 311, Name: "new-weight", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", Weight: &zero, Priority: &priority},
		{Id: 312, Name: "old-weight", Type: 45, Status: common.ChannelStatusEnabled, Group: "default", Models: "gpt-5", Weight: &hundred, Priority: &priority},
	} {
		ch := ch
		if err := db.Create(&ch).Error; err != nil {
			t.Fatalf("create channel: %v", err)
		}
	}
	for _, ability := range []model.Ability{
		{Group: "default", Model: "gpt-5", ChannelId: 311, Enabled: true, Priority: &priority, Weight: 0},
		{Group: "default", Model: "gpt-5", ChannelId: 312, Enabled: true, Priority: &priority, Weight: 100},
	} {
		if err := db.Create(&ability).Error; err != nil {
			t.Fatalf("create ability: %v", err)
		}
	}
	model.InitChannelCache()

	setting := operation_setting.GetChannelAffinitySetting()
	var codexRule *operation_setting.ChannelAffinityRule
	for i := range setting.Rules {
		if setting.Rules[i].Name == "codex cli trace" {
			codexRule = &setting.Rules[i]
			break
		}
	}
	if codexRule == nil {
		t.Fatal("codex affinity rule missing")
	}
	oldRuleTTL := codexRule.TTLSeconds
	codexRule.TTLSeconds = 2
	t.Cleanup(func() { codexRule.TTLSeconds = oldRuleTTL })

	keyValue := "affinity-weight-" + t.Name()
	cacheKey := buildChannelAffinityCacheKeySuffix(*codexRule, "gpt-5", "default", keyValue)
	cache := getChannelAffinityCache()
	t.Cleanup(func() { _, _ = cache.DeleteMany([]string{cacheKey}) })

	// 首次没有亲和记录：只在高优先级层内按权重抽取，选中权重 100 的 312。
	first := buildAffinityTestContext(keyValue)
	if _, found := GetPreferredChannelByAffinity(first, "gpt-5", "default"); found {
		t.Fatal("fresh key unexpectedly had affinity")
	}
	firstSelection := &RetryParam{
		Ctx: first, ModelName: "gpt-5", TokenGroup: "default", Retry: common.GetPointer(0),
	}
	firstChannel, _, err := CacheGetRandomSatisfiedChannel(firstSelection)
	if err != nil || firstChannel == nil || firstChannel.Id != 312 || firstSelection.PreferredChannelUsed {
		t.Fatalf("first weighted pick: ch=%v used=%v err=%v", firstChannel, firstSelection.PreferredChannelUsed, err)
	}
	first.Set("channel_id", firstChannel.Id)
	RecordChannelAffinity(first, firstChannel.Id)
	writtenAt := time.Now()

	entry, found, err := cache.Get(cacheKey)
	if err != nil || !found || entry.ChannelID != 312 || entry.RoutingFingerprint == "" {
		t.Fatalf("entry after first record: entry=%+v found=%v err=%v", entry, found, err)
	}

	// 把权重改成 311:100、312:0，优先级不变。老会话仍可命中 312，
	// 但这次成功不能给它续期：缓存摘要已经变了。
	if err := db.Model(&model.Channel{}).Where("id = ?", 311).Update("weight", 100).Error; err != nil {
		t.Fatalf("update channel 311: %v", err)
	}
	if err := db.Model(&model.Channel{}).Where("id = ?", 312).Update("weight", 0).Error; err != nil {
		t.Fatalf("update channel 312: %v", err)
	}
	if err := db.Model(&model.Ability{}).Where("channel_id = ?", 311).Update("weight", 100).Error; err != nil {
		t.Fatalf("update ability 311: %v", err)
	}
	if err := db.Model(&model.Ability{}).Where("channel_id = ?", 312).Update("weight", 0).Error; err != nil {
		t.Fatalf("update ability 312: %v", err)
	}
	model.InitChannelCache()

	second := buildAffinityTestContext(keyValue)
	preferredID, found := GetPreferredChannelByAffinity(second, "gpt-5", "default")
	if !found || preferredID != 312 {
		t.Fatalf("old session should still hit 312 during grace: id=%d found=%v", preferredID, found)
	}
	secondSelection := &RetryParam{
		Ctx: second, ModelName: "gpt-5", TokenGroup: "default", Retry: common.GetPointer(0),
		PreferredChannelID: preferredID,
	}
	secondChannel, _, err := CacheGetRandomSatisfiedChannel(secondSelection)
	if err != nil || secondChannel == nil || secondChannel.Id != 312 || !secondSelection.PreferredChannelUsed {
		t.Fatalf("same-tier affinity should still win during grace: ch=%v used=%v err=%v", secondChannel, secondSelection.PreferredChannelUsed, err)
	}
	MarkChannelAffinityUsed(second, "default", secondChannel.Id)
	second.Set("channel_id", secondChannel.Id)
	RecordChannelAffinity(second, secondChannel.Id)

	// 如果错误地续了期，下面等待后还能命中。这里等满首次写入的 TTL。
	if remaining := time.Until(writtenAt.Add(2200 * time.Millisecond)); remaining > 0 {
		time.Sleep(remaining)
	}
	third := buildAffinityTestContext(keyValue)
	if id, found := GetPreferredChannelByAffinity(third, "gpt-5", "default"); found {
		t.Fatalf("stale affinity renewed or not expired: id=%d", id)
	}

	// 到期后的下一次分配立即按新权重新抽，应选择权重 100 的 311。
	thirdSelection := &RetryParam{
		Ctx: third, ModelName: "gpt-5", TokenGroup: "default", Retry: common.GetPointer(0),
	}
	thirdChannel, _, err := CacheGetRandomSatisfiedChannel(thirdSelection)
	if err != nil || thirdChannel == nil || thirdChannel.Id != 311 {
		t.Fatalf("after grace should use new weight: ch=%v err=%v", thirdChannel, err)
	}
}

func TestChannelAffinityEntryCodecLegacyInt(t *testing.T) {
	codec := channelAffinityEntryCodec{}
	entry, err := codec.Decode("3712")
	if err != nil || entry.ChannelID != 3712 || entry.RoutingFingerprint != "" {
		t.Fatalf("decode legacy int: entry=%+v err=%v", entry, err)
	}
	raw, err := codec.Encode(channelAffinityCacheEntry{ChannelID: 3712, RoutingFingerprint: "abc"})
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	roundTrip, err := codec.Decode(raw)
	if err != nil || roundTrip.ChannelID != 3712 || roundTrip.RoutingFingerprint != "abc" {
		t.Fatalf("round trip: entry=%+v raw=%q err=%v", roundTrip, raw, err)
	}
}
