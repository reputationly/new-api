package system_setting

import (
	"github.com/QuantumNous/new-api/setting/config"
)

// ArkAssetQuota 素材库四级配额（每项独立回落：用户覆盖 > 分组覆盖 > 默认）。
type ArkAssetQuota struct {
	MaxGroups       int `json:"max_groups"`
	MaxAssets       int `json:"max_assets"`
	CreatePerMinute int `json:"create_per_minute"`
	LivenessPerDay  int `json:"liveness_per_day"`
}

// ArkAssetLibrarySettings 素材库（火山方舟素材库，按用户隔离）全局设置。
// 落 options 表（前缀 ark_asset_library.），map/slice/struct 由 config manager 序列化为 JSON。
type ArkAssetLibrarySettings struct {
	Enabled            bool   `json:"enabled"`
	HostingChannelId   int    `json:"hosting_channel_id"` // 0=未配置
	Tier               string `json:"tier"`               // entry|advanced|premium|custom
	PlatformMaxAssets  int    `json:"platform_max_assets"`
	PlatformMaxGroups  int    `json:"platform_max_groups"`
	PlatformCreateQPM  int    `json:"platform_create_qpm"`
	WarnPercent        int    `json:"warn_percent"`
	AutoReservePercent int    `json:"auto_reserve_percent"`
	QPMReservePercent  int    `json:"qpm_reserve_percent"`

	RequireCertification           bool `json:"require_certification"`
	AutoIngestRequireCertification bool `json:"auto_ingest_require_certification"`

	DefaultQuota ArkAssetQuota            `json:"default_quota"`
	GroupQuotas  map[string]ArkAssetQuota `json:"group_quotas"`

	CreateAssetPrice float64 `json:"create_asset_price"` // 元/个
	LivenessPrice    float64 `json:"liveness_price"`     // 元/次

	LivenessEnabled bool `json:"liveness_enabled"` // false 时真人认证接口整体关闭（兼容网关不支持该 Action）

	SmartIngestEnabled       bool     `json:"smart_ingest_enabled"`
	FaceDetectModel          string   `json:"face_detect_model"`
	FaceDetectTokenId        int      `json:"face_detect_token_id"`
	FaceDetectTimeoutSeconds int      `json:"face_detect_timeout_seconds"`
	FaceDetectConcurrency    int      `json:"face_detect_concurrency"`
	FaceDetectCacheDays      int      `json:"face_detect_cache_days"`
	PrivacyRetryEnabled      bool     `json:"privacy_retry_enabled"`
	AutoAssetRetentionDays   int      `json:"auto_asset_retention_days"`
	Whitelist                []string `json:"whitelist"`
	LivenessCallbackURL      string   `json:"liveness_callback_url"` // 空 = ServerAddress + "/ark-liveness/done"
	MaxCredentialsPerUser    int      `json:"max_credentials_per_user"`
}

// ArkAssetTierPreset 档位预设：{PlatformMaxAssets, PlatformMaxGroups, PlatformCreateQPM}。
// 前端选择档位时带出，后端校验也用它。
type ArkAssetTierPreset struct {
	PlatformMaxAssets int `json:"platform_max_assets"`
	PlatformMaxGroups int `json:"platform_max_groups"`
	PlatformCreateQPM int `json:"platform_create_qpm"`
}

var ArkAssetTierPresets = map[string]ArkAssetTierPreset{
	"entry":    {50, 50, 3},
	"advanced": {1000000, 1000000, 120},
	"premium":  {5000000, 5000000, 300},
}

var arkAssetLibrarySettings = ArkAssetLibrarySettings{
	Enabled:                        false,
	Tier:                           "advanced",
	PlatformMaxAssets:              1000000,
	PlatformMaxGroups:              1000000,
	PlatformCreateQPM:              120,
	WarnPercent:                    80,
	AutoReservePercent:             5,
	QPMReservePercent:              20,
	LivenessEnabled:                true,
	RequireCertification:           true,
	AutoIngestRequireCertification: false,
	DefaultQuota:                   ArkAssetQuota{MaxGroups: 20, MaxAssets: 200, CreatePerMinute: 10, LivenessPerDay: 5},
	GroupQuotas:                    map[string]ArkAssetQuota{},
	AutoAssetRetentionDays:         7,
	Whitelist:                      []string{},
	MaxCredentialsPerUser:          5,
	FaceDetectTimeoutSeconds:       15,
	FaceDetectConcurrency:          4,
	FaceDetectCacheDays:            30,
	PrivacyRetryEnabled:            true,
}

func init() {
	config.GlobalConfig.Register("ark_asset_library", &arkAssetLibrarySettings)
	config.GlobalConfig.RegisterSnapshot("ark_asset_library")
}

// GetArkAssetLibrarySettings 返回当前配置快照（config manager 已按 DB 覆盖）。
func GetArkAssetLibrarySettings() *ArkAssetLibrarySettings {
	return config.GetSnapshot[ArkAssetLibrarySettings]("ark_asset_library")
}
