package model

import "gorm.io/gorm"

// ArkAssetGroup 素材库素材组的本地登记。UserId 是有效属主（子账号归主账号），
// legacy（旧版渠道组）登记为 0，只读展示、不计入任何配额。
type ArkAssetGroup struct {
	Id              int            `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId          int            `json:"user_id" gorm:"index"`
	ScopeHash       string         `json:"scope_hash" gorm:"type:varchar(64);uniqueIndex:idx_ark_group_scope_upstream"`
	UpstreamGroupId string         `json:"upstream_group_id" gorm:"type:varchar(128);uniqueIndex:idx_ark_group_scope_upstream"`
	GroupType       string         `json:"group_type" gorm:"type:varchar(32)"` // AIGC|LivenessFace
	Source          string         `json:"source" gorm:"type:varchar(16)"`     // api|auto|liveness|legacy
	Name            string         `json:"name" gorm:"type:varchar(128)"`
	Description     string         `json:"description" gorm:"type:varchar(255)"`
	CreatedAt       int64          `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt       int64          `json:"updated_at" gorm:"autoUpdateTime"`
	DeletedAt       gorm.DeletedAt `json:"-" gorm:"index"`
}

const (
	ArkAssetGroupTypeAIGC         = "AIGC"
	ArkAssetGroupTypeLivenessFace = "LivenessFace"

	ArkAssetSourceApi      = "api"
	ArkAssetSourceUpload   = "upload"
	ArkAssetSourceAuto     = "auto"
	ArkAssetSourceLiveness = "liveness"
	ArkAssetSourceLegacy   = "legacy"
	// ArkAssetSourceShared 全部用户共用的一个 AIGC 组（虚拟人像素材库）。
	ArkAssetSourceShared = "shared"
)

// ArkAsset 素材的本地登记。计费字段（ChargedQuota/ChargedCredit/ChargedTokenId/Refunded）
// 驱动失败退款：退款以行为准，条件更新 Refunded 防重。
type ArkAsset struct {
	Id              int            `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId          int            `json:"user_id" gorm:"index"`
	ScopeHash       string         `json:"scope_hash" gorm:"type:varchar(64);uniqueIndex:idx_ark_asset_scope_upstream"`
	UpstreamAssetId string         `json:"upstream_asset_id" gorm:"type:varchar(128);uniqueIndex:idx_ark_asset_scope_upstream"`
	UpstreamGroupId string         `json:"upstream_group_id" gorm:"type:varchar(128);index"`
	AssetType       string         `json:"asset_type" gorm:"type:varchar(16)"`
	Status          string         `json:"status" gorm:"type:varchar(16);index:idx_ark_asset_status_source_created,priority:1"` // Processing|Active|Failed
	FailCode        string         `json:"fail_code" gorm:"type:varchar(255)"`
	FailMessage     string         `json:"fail_message" gorm:"type:varchar(255)"`
	Source          string         `json:"source" gorm:"type:varchar(16);index:idx_ark_asset_status_source_created,priority:2"` // api|upload|auto
	Name            string         `json:"name" gorm:"type:varchar(128)"`
	UrlDigest       string         `json:"url_digest" gorm:"type:varchar(64);index"`
	ContentDigest   string         `json:"content_digest" gorm:"type:varchar(64);index"`
	CacheKey        string         `json:"cache_key" gorm:"type:varchar(64)"`
	ObsKey          string         `json:"obs_key" gorm:"type:varchar(512)"`
	LastUsedAt      int64          `json:"last_used_at" gorm:"index"`
	ChargedQuota    int            `json:"charged_quota"`
	ChargedCredit   int            `json:"charged_credit"`
	ChargedTokenId  int            `json:"charged_token_id"`
	Refunded        bool           `json:"refunded"`
	CreatedAt       int64          `json:"created_at" gorm:"autoCreateTime;index:idx_ark_asset_status_source_created,priority:3"`
	UpdatedAt       int64          `json:"updated_at" gorm:"autoUpdateTime"`
	DeletedAt       gorm.DeletedAt `json:"-" gorm:"index"`
}

const (
	ArkAssetStatusProcessing = "Processing"
	ArkAssetStatusActive     = "Active"
	ArkAssetStatusFailed     = "Failed"
)

// ArkLivenessSession 真人认证会话。TokenEnc 加密保存上游 BytedToken，
// 服务端代查结果时使用；TokenDigest 用于会话归属校验。
type ArkLivenessSession struct {
	Id              int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId          int    `json:"user_id" gorm:"index"`
	TokenDigest     string `json:"token_digest" gorm:"type:varchar(64);uniqueIndex"`
	TokenEnc        string `json:"-" gorm:"type:text"`
	ExpiresAt       int64  `json:"expires_at"`
	Status          string `json:"status" gorm:"type:varchar(16)"` // pending|success|failed|expired
	UpstreamGroupId string `json:"upstream_group_id" gorm:"type:varchar(128)"`
	Charged         bool   `json:"charged"`
	ChargedQuota    int    `json:"charged_quota"`
	ChargedCredit   int    `json:"charged_credit"`
	ChargedTokenId  int    `json:"charged_token_id"`
	CreatedAt       int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt       int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

const (
	ArkLivenessStatusPending = "pending"
	ArkLivenessStatusSuccess = "success"
	ArkLivenessStatusFailed  = "failed"
	ArkLivenessStatusExpired = "expired"
)

// ArkAssetUserOverride 管理员对单用户的资格/配额覆盖。配额字段为指针，nil=跟随分组/默认。
type ArkAssetUserOverride struct {
	Id              int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId          int    `json:"user_id" gorm:"uniqueIndex"`
	Granted         bool   `json:"granted"`
	GrantExpiresAt  int64  `json:"grant_expires_at"` // 0=永久
	Frozen          bool   `json:"frozen"`
	MaxGroups       *int   `json:"max_groups"`
	MaxAssets       *int   `json:"max_assets"`
	CreatePerMinute *int   `json:"create_per_minute"`
	LivenessPerDay  *int   `json:"liveness_per_day"`
	Remark          string `json:"remark" gorm:"type:varchar(255)"`
	OperatorId      int    `json:"operator_id"`
	CreatedAt       int64  `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt       int64  `json:"updated_at" gorm:"autoUpdateTime"`
}

// ArkAssetAuditLog 管理员资格/配额操作的审计。
type ArkAssetAuditLog struct {
	Id           int    `json:"id" gorm:"primaryKey;autoIncrement"`
	OperatorId   int    `json:"operator_id"`
	TargetUserId int    `json:"target_user_id" gorm:"index"`
	Action       string `json:"action" gorm:"type:varchar(32)"`
	Before       string `json:"before" gorm:"type:text"`
	After        string `json:"after" gorm:"type:text"`
	Remark       string `json:"remark" gorm:"type:varchar(255)"`
	CreatedAt    int64  `json:"created_at" gorm:"autoCreateTime"`
}
