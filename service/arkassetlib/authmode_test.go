package arkassetlib

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

func settingsJSON(auth, ak, sk string) string {
	s := map[string]any{"ark_asset_enabled": true, "ark_asset_protocol": "ark-action"}
	if auth != "" {
		s["ark_asset_auth"] = auth
	}
	if ak != "" {
		s["ark_asset_access_key"] = ak
	}
	if sk != "" {
		s["ark_asset_secret_key"] = sk
	}
	b, _ := common.Marshal(s)
	return string(b)
}

func authChannel(settings, key string, multi bool) *model.Channel {
	baseURL := "https://jieyun.cc"
	return &model.Channel{
		Type:          constant.ChannelTypeDoubaoVideo,
		BaseURL:       &baseURL,
		Key:           key,
		OtherSettings: settings,
		ChannelInfo:   model.ChannelInfo{IsMultiKey: multi},
	}
}

func TestEffectiveAuthMode(t *testing.T) {
	cases := []struct {
		name     string
		settings dto.ChannelOtherSettings
		want     string
	}{
		{"auto with aksk", dto.ChannelOtherSettings{ArkAssetAccessKey: "AK", ArkAssetSecretKey: "SK"}, AuthAKSK},
		{"auto without keys", dto.ChannelOtherSettings{}, AuthBearer},
		{"auto ak only", dto.ChannelOtherSettings{ArkAssetAccessKey: "AK"}, AuthBearer},
		{"explicit bearer overrides keys", dto.ChannelOtherSettings{ArkAssetAuth: "bearer", ArkAssetAccessKey: "AK", ArkAssetSecretKey: "SK"}, AuthBearer},
		{"explicit aksk without keys", dto.ChannelOtherSettings{ArkAssetAuth: "aksk"}, AuthAKSK},
	}
	for _, tc := range cases {
		if got := EffectiveAuthMode(tc.settings); got != tc.want {
			t.Errorf("%s: got %s want %s", tc.name, got, tc.want)
		}
	}
}

func TestBuildAPIAuthModes(t *testing.T) {
	backend := Backend{Protocol: "ark-action", Endpoint: "https://jieyun.cc"}

	// bearer 模式即使填了 AK/SK 也不签名：scope 必须是 bearer 身份。
	st := dto.ChannelOtherSettings{ArkAssetAuth: "bearer", ArkAssetAccessKey: "AKTEST", ArkAssetSecretKey: "SKTEST", ArkAssetProjectName: "default"}
	_, scope, err := BuildAPI(backend, st, "sk-channelkey", nil)
	if err != nil {
		t.Fatalf("bearer build: %v", err)
	}
	if !strings.Contains(scope, "bearer:") {
		t.Fatalf("bearer mode must use key identity, scope=%s", scope)
	}
	if strings.Contains(scope, "AKTEST") {
		t.Fatal("bearer mode must not sign with AK")
	}

	// aksk 模式 scope 用 AK 身份。
	st.ArkAssetAuth = "aksk"
	_, scope, err = BuildAPI(backend, st, "sk-channelkey", nil)
	if err != nil {
		t.Fatalf("aksk build: %v", err)
	}
	if !strings.Contains(scope, "AKTEST") || strings.Contains(scope, "bearer:") {
		t.Fatalf("aksk mode must use AK identity, scope=%s", scope)
	}

	// aksk 缺 SK 报错。
	st.ArkAssetSecretKey = ""
	if _, _, err = BuildAPI(backend, st, "sk-channelkey", nil); err == nil {
		t.Fatal("aksk missing SK must error")
	}

	// bearer 渠道 key 为空报错。
	st = dto.ChannelOtherSettings{ArkAssetAuth: "bearer"}
	if _, _, err = BuildAPI(backend, st, "", nil); err == nil {
		t.Fatal("bearer empty key must error")
	}

	// 自动模式：有 AK/SK 签名，无则 bearer（与改动前一致）。
	st = dto.ChannelOtherSettings{ArkAssetAccessKey: "AKTEST", ArkAssetSecretKey: "SKTEST"}
	_, scope, _ = BuildAPI(backend, st, "sk-channelkey", nil)
	if !strings.Contains(scope, "AKTEST") {
		t.Fatal("auto with keys must sign")
	}
	st = dto.ChannelOtherSettings{}
	_, scope, _ = BuildAPI(backend, st, "sk-channelkey", nil)
	if !strings.Contains(scope, "bearer:") {
		t.Fatal("auto without keys must bearer")
	}
}

// scope 与 ChannelScopeHash 一致性：BuildAPI 产出的 scope 散列必须等于 ChannelScopeHash，
// 否则入库与查找会落到两个隔离键下。
func TestScopeConsistencyWithChannelScopeHash(t *testing.T) {
	for _, auth := range []string{"", "bearer", "aksk"} {
		ch := authChannel(settingsJSON(auth, "AKTEST", "SKTEST"), "sk-channelkey", false)
		backend := ResolveBackend(ch.GetOtherSettings(), ch.GetBaseURL())
		_, scope, err := BuildAPI(backend, ch.GetOtherSettings(), ch.Key, nil)
		if err != nil {
			t.Fatalf("auth=%q build: %v", auth, err)
		}
		hash, ok := ChannelScopeHash(ch)
		if !ok {
			t.Fatalf("auth=%q no scope hash", auth)
		}
		if HashScope(scope) != hash {
			t.Fatalf("auth=%q scope mismatch: BuildAPI %s vs ChannelScopeHash %s", auth, HashScope(scope), hash)
		}
	}
	// bearer 与 aksk 的 scope 必须不同（身份不同）。
	chB := authChannel(settingsJSON("bearer", "AKTEST", "SKTEST"), "sk-channelkey", false)
	chA := authChannel(settingsJSON("aksk", "AKTEST", "SKTEST"), "sk-channelkey", false)
	hB, _ := ChannelScopeHash(chB)
	hA, _ := ChannelScopeHash(chA)
	if hB == hA {
		t.Fatal("bearer and aksk scopes must differ")
	}
}

func TestHostingRequirementsOKAuthModes(t *testing.T) {
	// bearer + 单 key 通过（即使没填 AK/SK）。
	if !HostingRequirementsOK(authChannel(settingsJSON("bearer", "", ""), "sk-key", false)) {
		t.Fatal("bearer single-key must pass")
	}
	// bearer + 多 key 不通过。
	if HostingRequirementsOK(authChannel(settingsJSON("bearer", "", ""), "sk-key", true)) {
		t.Fatal("bearer multi-key must fail")
	}
	// bearer + key 为空不通过。
	if HostingRequirementsOK(authChannel(settingsJSON("bearer", "", ""), "", false)) {
		t.Fatal("bearer empty key must fail")
	}
	// aksk 缺 SK 不通过。
	if HostingRequirementsOK(authChannel(settingsJSON("aksk", "AKTEST", ""), "sk-key", false)) {
		t.Fatal("aksk missing SK must fail")
	}
	// aksk 齐全通过（多 key 不影响——签名身份与 key 无关）。
	if !HostingRequirementsOK(authChannel(settingsJSON("aksk", "AKTEST", "SKTEST"), "sk-key", true)) {
		t.Fatal("aksk complete must pass even multi-key")
	}
	// 自动模式无 AK/SK 时按 bearer 要求：多 key 不通过。
	if HostingRequirementsOK(authChannel(settingsJSON("", "", ""), "sk-key", true)) {
		t.Fatal("auto no-keys multi-key must fail")
	}
	if !HostingRequirementsOK(authChannel(settingsJSON("", "", ""), "sk-key", false)) {
		t.Fatal("auto no-keys single-key must pass")
	}
}

func TestLivenessDisabledGate(t *testing.T) {
	// 先 setup 再在 withSettings 快照之后置 false：withSettings 的 cleanup 会恢复快照，
	// 若先置 false 再 setup，快照里就是 false，cleanup 会把它带回到后续测试。
	fx := setupActionTest(t)
	settings := system_setting.GetArkAssetLibrarySettings()
	old := settings.LivenessEnabled
	settings.LivenessEnabled = false
	defer func() { settings.LivenessEnabled = old }()

	ctx, _ := testCtx()
	env := fx.env(t, fx.userA)
	_, ae := env.CreateVisualValidateSession(ctx, map[string]any{})
	if ae == nil {
		t.Fatal("liveness must be blocked when disabled")
	}
	if ae.Code != CodeLivenessDisabled {
		t.Fatalf("want %s got %s", CodeLivenessDisabled, ae.Code)
	}
}
