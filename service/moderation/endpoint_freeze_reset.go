package moderation

import (
	"crypto/sha256"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

var (
	moderationEndpointsFingerprintMu    sync.Mutex
	moderationEndpointsFingerprint      [32]byte
	moderationEndpointsFingerprintReady bool
)

func init() {
	model.OptionsReloadHook = clearFreezesWhenModerationEndpointsChanged
}

// clearFreezesWhenModerationEndpointsChanged 在 options 全量重放后比较审核节点配置指纹。
// 节点配置变化会令旧熔断结论失效；若只是 60 秒兜底重放、配置未变，则保留冻结状态。
func clearFreezesWhenModerationEndpointsChanged() {
	// options 重放逐键持有 OptionMap 写锁；读完前一直持读锁，避免与单键保存交错，
	// 也保证并发重放不会把旧配置的指纹写回新配置之后。
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()

	settings := system_setting.GetModerationSettings()
	endpoints := append([]system_setting.ModerationEndpoint(nil), settings.Endpoints...)
	payload, err := common.Marshal(endpoints)
	if err != nil {
		common.SysError("moderation: failed to fingerprint endpoints after options reload: " + err.Error())
		return
	}
	fingerprint := sha256.Sum256(payload)

	moderationEndpointsFingerprintMu.Lock()
	defer moderationEndpointsFingerprintMu.Unlock()
	if moderationEndpointsFingerprintReady && fingerprint == moderationEndpointsFingerprint {
		return
	}
	moderationEndpointsFingerprint = fingerprint
	moderationEndpointsFingerprintReady = true
	ClearAllFreezes()
}
