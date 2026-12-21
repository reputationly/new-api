package moderation

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

func withModerationSettings(t *testing.T, mutate func(*system_setting.ModerationSettings)) {
	t.Helper()
	s := system_setting.GetModerationSettings()
	oldMode, oldOutput, oldKeyword := s.Mode, s.OutputMode, s.KeywordEnabled
	oldFilter, oldGroups, oldChannels := s.ModelFilter, s.GroupPolicies, s.ChannelPolicies
	oldInputMedia, oldEndpoints := s.InputMediaMode, s.Endpoints
	t.Cleanup(func() {
		s.Mode, s.OutputMode, s.KeywordEnabled = oldMode, oldOutput, oldKeyword
		s.ModelFilter, s.GroupPolicies, s.ChannelPolicies = oldFilter, oldGroups, oldChannels
		s.InputMediaMode, s.Endpoints = oldInputMedia, oldEndpoints
	})
	mutate(s)
}

func TestChannelKeywordModeOverridesGroup(t *testing.T) {
	withWords(t, []string{"赌博"})
	withModerationSettings(t, func(s *system_setting.ModerationSettings) {
		s.Mode = system_setting.ModerationModeObserve
		s.KeywordEnabled = true
		s.GroupPolicies = nil
		s.ChannelPolicies = map[string]system_setting.GroupPolicy{
			"9": {KeywordMode: system_setting.ModerationModeBlocking},
		}
	})

	withoutChannel := Moderate(context.Background(), &Request{
		Texts: []string{"我想赌博"},
		Group: "default",
	})
	if withoutChannel.Blocked {
		t.Fatal("全局 observe 下没有渠道覆盖的请求不应被拦")
	}
	withChannel := Moderate(context.Background(), &Request{
		Texts:     []string{"我想赌博"},
		Group:     "default",
		ChannelId: 9,
	})
	if !withChannel.Blocked || withChannel.Provider != "L0" {
		t.Fatalf("渠道 KeywordMode=blocking 应拦住 L0 命中: %+v", withChannel)
	}
}

func TestModelFilterDoesNotOverwriteObserveForKeyword(t *testing.T) {
	withWords(t, []string{"赌博"})
	withModerationSettings(t, func(s *system_setting.ModerationSettings) {
		s.Mode = system_setting.ModerationModeBlocking
		s.KeywordEnabled = true
		s.ModelFilter = system_setting.ModelFilter{Mode: "exclude", Models: []string{"embedding-*"}}
		s.GroupPolicies = map[string]system_setting.GroupPolicy{
			"observe": {Mode: system_setting.ModerationModeObserve},
		}
		s.ChannelPolicies = nil
	})

	// 模型被过滤只应关掉 L1，不能把整条链的 mode 改成 off。
	// 旧实现会令 group=observe 的关键词命中从「只记录」变成「拦截」。
	res := Moderate(context.Background(), &Request{
		Texts:     []string{"我想赌博"},
		Group:     "observe",
		ModelName: "embedding-3",
	})
	if res.Blocked {
		t.Fatal("observe 分组命中关键词不应因模型范围过滤而变成拦截")
	}
	if res.Action != ActionBlock {
		t.Fatalf("observe 仍应完成判定并产出 block，得到 %q", res.Action)
	}
}

func TestChannelOutputModeIsIndependent(t *testing.T) {
	s := system_setting.GetModerationSettings()
	oldEndpoints := s.Endpoints
	t.Cleanup(func() { s.Endpoints = oldEndpoints })
	s.Endpoints = []system_setting.ModerationEndpoint{{
		Name: "img", BaseURL: "http://x", Model: "m",
		Modality: "image", Enabled: true,
	}}

	withModerationSettings(t, func(s *system_setting.ModerationSettings) {
		s.OutputMode = system_setting.ModerationModeOff
		s.GroupPolicies = map[string]system_setting.GroupPolicy{
			"vip": {OutputMode: system_setting.ModerationModeObserve},
		}
		s.ChannelPolicies = map[string]system_setting.GroupPolicy{
			"9": {OutputMode: system_setting.ModerationModeBlocking},
		}
	})

	if !OutputMediaActive("vip", "gpt-image-1") {
		t.Fatal("分组的产物模式应覆盖全局 off")
	}
	if got := s.ResolveOutputPolicy("vip", 9); got == nil {
		t.Fatal("没有配置产物策略时应回退默认策略")
	}
	if !OutputMediaActive("vip", "gpt-image-1", 9) {
		t.Fatal("渠道的产物模式应覆盖分组")
	}
	if OutputMediaActive("other", "gpt-image-1") {
		t.Fatal("未配置的新分组应继承全局 off")
	}
}

func TestOBSOutputWithoutSignedURLIsNotPassed(t *testing.T) {
	withModerationSettings(t, func(s *system_setting.ModerationSettings) {
		s.OutputMode = system_setting.ModerationModeBlocking
		s.Endpoints = []system_setting.ModerationEndpoint{{
			Name: "img", BaseURL: "http://x", Model: "m", Modality: "image", Enabled: true,
		}}
	})
	ms := system_setting.GetMediaStorageSettings()
	oldMS := *ms
	t.Cleanup(func() { *ms = oldMS })
	ms.Enabled = false // 签不出 OBS URL：不能按“拿不到地址→跳过”直接放行

	task := &model.Task{TaskID: "obs-sign-fail", Action: constant.TaskActionImageGenerate}
	task.Properties.OriginModelName = "img-model"
	res := ModerateTaskOutput(context.Background(), task, "obs://t2i/2026/12/20/1/x.png", "")
	if !res.Unavailable || res.Blocked {
		t.Fatalf("OBS 对象无法签名送审时不能当作通过，也不能按内容拦截处理: %+v", res)
	}
}

func TestModerateOBSImageOutputSkipsBeforeSigningWhenOutputInactive(t *testing.T) {
	withModerationSettings(t, func(s *system_setting.ModerationSettings) {
		s.OutputMode = system_setting.ModerationModeOff
	})
	// 审核关闭时应该直接 pass：不能因为签不出 OBS URL 就误删对象。
	res := ModerateOBSImageOutput(context.Background(), &Request{
		Group: "default", ModelName: "gpt-image-1",
	}, "t2i/2026/12/21/1/x.png")
	if res.Blocked || res.Unavailable {
		t.Fatalf("OutputMediaActive=false 时不能签 URL 或删除对象: %+v", res)
	}
}
