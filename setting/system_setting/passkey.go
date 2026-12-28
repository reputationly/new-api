package system_setting

import (
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

type PasskeySettings struct {
	Enabled              bool   `json:"enabled"`
	RPDisplayName        string `json:"rp_display_name"`
	RPID                 string `json:"rp_id"`
	Origins              string `json:"origins"`
	AllowInsecureOrigin  bool   `json:"allow_insecure_origin"`
	UserVerification     string `json:"user_verification"`
	AttachmentPreference string `json:"attachment_preference"`
}

var defaultPasskeySettings = PasskeySettings{
	Enabled:              false,
	RPDisplayName:        common.SystemName,
	RPID:                 "",
	Origins:              "",
	AllowInsecureOrigin:  false,
	UserVerification:     "preferred",
	AttachmentPreference: "",
}

func init() {
	config.GlobalConfig.Register("passkey", &defaultPasskeySettings)
}

func GetPasskeySettings() *PasskeySettings {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()

	// 返回带有效推导值的副本，不把推导结果写回全局配置：
	//   - 显式配置的 RPID / Origins 始终优先；
	//   - 未配置的部分每次按当前 ServerAddress 重新推导，改站点地址后立即生效；
	//   - 配置重放与请求读取都受 OptionMapRWMutex 保护，避免读写竞争。
	settings := defaultPasskeySettings
	serverAddr := strings.TrimSpace(ServerAddress)
	if settings.RPID == "" && serverAddr != "" {
		// 从ServerAddress提取域名作为RPID
		// ServerAddress可能是 "https://newapi.pro" 这种格式
		if parsed, err := url.Parse(serverAddr); err == nil && parsed.Host != "" {
			settings.RPID = parsed.Host
		} else {
			settings.RPID = serverAddr
		}
	}
	if settings.Origins == "" || settings.Origins == "[]" {
		settings.Origins = ServerAddress
	}
	return &settings
}
