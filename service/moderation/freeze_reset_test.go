package moderation

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
)

func TestOptionsReloadClearsFreezesOnlyWhenModerationEndpointsChange(t *testing.T) {
	require.NotNil(t, model.OptionsReloadHook, "审核包必须注入 options 重放钩子")
	settings := system_setting.GetModerationSettings()

	common.OptionMapRWMutex.Lock()
	previousEndpoints := append([]system_setting.ModerationEndpoint(nil), settings.Endpoints...)
	settings.Endpoints = []system_setting.ModerationEndpoint{{
		Name:    "freeze-test-node",
		BaseURL: "https://moderation-old.example.com",
		Model:   "test-model",
		Enabled: true,
	}}
	common.OptionMapRWMutex.Unlock()

	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		settings.Endpoints = previousEndpoints
		common.OptionMapRWMutex.Unlock()
		moderationEndpointsFingerprintMu.Lock()
		moderationEndpointsFingerprintReady = false
		moderationEndpointsFingerprint = [32]byte{}
		moderationEndpointsFingerprintMu.Unlock()
		ClearAllFreezes()
	})

	// 第一次重放只建立指纹基线；之后 60 秒兜底在配置未变时不得误清冻结。
	model.OptionsReloadHook()
	freezeEndpoint("freeze-test-node", time.Minute)
	require.Contains(t, FrozenEndpoints(), "freeze-test-node")
	model.OptionsReloadHook()
	require.Contains(t, FrozenEndpoints(), "freeze-test-node", "配置未变的重放不应清空熔断")

	// 节点地址（或凭据、开关、协议等）变化后，旧熔断结论作废。
	common.OptionMapRWMutex.Lock()
	settings.Endpoints[0].BaseURL = "https://moderation-new.example.com"
	common.OptionMapRWMutex.Unlock()
	model.OptionsReloadHook()
	require.Empty(t, FrozenEndpoints(), "配置指纹变化后必须清空本副本熔断")

	// 指纹已更新为新配置，后续重放继续保持不变时不应再次清空。
	freezeEndpoint("freeze-test-node", time.Minute)
	model.OptionsReloadHook()
	require.Contains(t, FrozenEndpoints(), "freeze-test-node")
}
