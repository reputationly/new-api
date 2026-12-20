package system_setting

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/config"
)

func TestModerationSceneResolversPrecedence(t *testing.T) {
	s := &ModerationSettings{
		Mode:           ModerationModeBlocking,
		InputMediaMode: ModerationModeObserve,
		OutputMode:     ModerationModeOff,
		Policies: []ModerationPolicy{
			{Name: "标准", Strictness: StrictnessStandard},
			{Name: "严格", Strictness: StrictnessStrict},
		},
		DefaultPolicy: "标准",
		GroupPolicies: map[string]GroupPolicy{
			"vip": {
				InputTextMode:    ModerationModeObserve,
				InputMediaPolicy: "严格",
				OutputMode:       ModerationModeBlocking,
				Policy:           "严格",
				KeywordMode:      ModerationModeOff,
			},
			"legacy": {Mode: ModerationModeObserve, Policy: "严格"},
		},
		ChannelPolicies: map[string]GroupPolicy{
			"12": {
				InputTextMode:  ModerationModeBlocking,
				InputMediaMode: ModerationModeOff,
				OutputMode:     ModerationModeObserve,
				OutputPolicy:   "标准",
			},
		},
	}

	if got := s.ResolveInputTextMode("vip", 12); got != ModerationModeBlocking {
		t.Fatalf("渠道输入文本模式应压过分组，得到 %q", got)
	}
	if got := s.ResolveInputMediaMode("vip", 12); got != ModerationModeOff {
		t.Fatalf("渠道输入媒体模式应压过分组，得到 %q", got)
	}
	if got := s.ResolveOutputMode("vip", 12); got != ModerationModeObserve {
		t.Fatalf("渠道产物模式应压过分组，得到 %q", got)
	}
	if got := s.ResolveOutputPolicy("vip", 12); got == nil || got.Name != "标准" {
		t.Fatalf("渠道产物策略应为标准，得到 %+v", got)
	}

	if got := s.ResolveInputTextMode("vip"); got != ModerationModeObserve {
		t.Fatalf("没有渠道覆盖时应回退分组，得到 %q", got)
	}
	if got := s.ResolveInputMediaMode("vip"); got != ModerationModeObserve {
		t.Fatalf("输入媒体未配分组值时应回退全局 InputMediaMode，得到 %q", got)
	}
	if got := s.ResolveInputMediaPolicy("vip"); got == nil || got.Name != "严格" {
		t.Fatalf("输入媒体策略应回退分组的旧 Policy，得到 %+v", got)
	}
	if got := s.ResolveOutputMode("vip"); got != ModerationModeBlocking {
		t.Fatalf("产物模式应读分组 OutputMode，得到 %q", got)
	}
	if got := s.ResolveOutputPolicy("vip"); got == nil || got.Name != "严格" {
		t.Fatalf("产物策略应回退分组 Policy，得到 %+v", got)
	}
	if got := s.ResolveKeywordMode("vip"); got != ModerationModeOff {
		t.Fatalf("显式关键词模式应生效，得到 %q", got)
	}

	if got := s.ResolveInputTextMode("new-group"); got != ModerationModeBlocking {
		t.Fatalf("新分组应继承全局 Mode，得到 %q", got)
	}
	if got := s.ResolveInputMediaMode("new-group"); got != ModerationModeObserve {
		t.Fatalf("新分组应继承全局 InputMediaMode，得到 %q", got)
	}
	if got := s.ResolveOutputMode("new-group"); got != ModerationModeOff {
		t.Fatalf("新分组应继承全局 OutputMode，得到 %q", got)
	}
	if got := s.ResolveInputTextPolicy("new-group"); got == nil || got.Name != "标准" {
		t.Fatalf("新分组应用默认策略，得到 %+v", got)
	}

	if got := s.ResolveInputTextMode("legacy"); got != ModerationModeObserve {
		t.Fatalf("旧 Mode 应回退为输入文本模式，得到 %q", got)
	}
	if got := s.ResolveInputMediaMode("legacy"); got != ModerationModeObserve {
		t.Fatalf("旧 Mode 应同时回退输入媒体模式，得到 %q", got)
	}
	if got := s.ResolveInputMediaPolicy("legacy"); got == nil || got.Name != "严格" {
		t.Fatalf("旧 Policy 应回退输入媒体策略，得到 %+v", got)
	}
	if got := s.ResolveKeywordMode("legacy"); got != ModerationModeObserve {
		t.Fatalf("旧 observe 分组的关键词应只观察，得到 %q", got)
	}
}

func TestValidateChannelPolicies(t *testing.T) {
	policies := []ModerationPolicy{{Name: "标准", Strictness: StrictnessStandard}}

	if err := ValidateModerationPolicyConfig(policies, "标准", nil,
		map[string]GroupPolicy{"7": {InputTextMode: ModerationModeObserve, OutputPolicy: "标准"}}); err != nil {
		t.Fatalf("合法的渠道覆盖被拒绝: %v", err)
	}
	if err := ValidateModerationPolicyConfig(policies, "标准", nil,
		map[string]GroupPolicy{"7": {OutputMode: "halt"}}); err == nil {
		t.Fatal("渠道覆盖中的非法模式必须被拒绝")
	}
	if err := ValidateModerationPolicyConfig(policies, "标准", nil,
		map[string]GroupPolicy{"7": {InputMediaPolicy: "不存在"}}); err == nil {
		t.Fatal("渠道覆盖绑定不存在的策略必须被拒绝")
	}
	if err := ValidateChannelPoliciesJSON(`{"7":{"keyword_mode":"observe"}}`); err != nil {
		t.Fatalf("合法 channel_policies JSON 被拒绝: %v", err)
	}
}

func TestResolveKeywordModeHasGlobalOverride(t *testing.T) {
	s := &ModerationSettings{
		Mode:        ModerationModeBlocking,
		KeywordMode: ModerationModeOff,
	}
	if got := s.ResolveKeywordMode("new-group"); got != ModerationModeOff {
		t.Fatalf("全局 keyword_mode=off 应覆盖旧推导，得到 %q", got)
	}
	s.KeywordMode = ModerationModeObserve
	s.GroupPolicies = map[string]GroupPolicy{
		"vip": {KeywordMode: ModerationModeBlocking},
	}
	if got := s.ResolveKeywordMode("new-group"); got != ModerationModeObserve {
		t.Fatalf("未配置分组的应读全局 keyword_mode，得到 %q", got)
	}
	if got := s.ResolveKeywordMode("vip"); got != ModerationModeBlocking {
		t.Fatalf("分组 keyword_mode 应覆盖全局，得到 %q", got)
	}
	s.ChannelPolicies = map[string]GroupPolicy{
		"3": {KeywordMode: ModerationModeOff},
	}
	if got := s.ResolveKeywordMode("vip", 3); got != ModerationModeOff {
		t.Fatalf("渠道 keyword_mode 应覆盖分组，得到 %q", got)
	}
}

func TestModerationConfigKeysRegistered(t *testing.T) {
	m, err := config.ConfigToMap(&ModerationSettings{})
	if err != nil {
		t.Fatalf("ConfigToMap: %v", err)
	}
	for _, key := range []string{"input_media_mode", "keyword_mode", "channel_policies"} {
		if _, ok := m[key]; !ok {
			t.Fatalf("顶层配置键 %q 未注册；json tag 不能带 ,omitempty", key)
		}
	}
	for key := range m {
		if len(key) > 0 && (key[len(key)-1] == ')' || containsComma(key)) {
			t.Fatalf("配置键 %q 疑似被 json tag 的 ,omitempty 污染", key)
		}
	}
}

func containsComma(s string) bool {
	for _, c := range s {
		if c == ',' {
			return true
		}
	}
	return false
}
