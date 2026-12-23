package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// PlatformOverviewAPIKey 是只允许读取 GET /api/platform/overview 的只读 Key。
// 它不绑定 Users.access_token，也不继承任何用户角色；只会被平台概览的
// 专用鉴权中间件识别。库里只存 SHA-256 哈希，明文只在创建响应里返回一次。
type PlatformOverviewAPIKey struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Name       string `json:"name" gorm:"type:varchar(64);not null;default:''"`
	KeyHash    string `json:"-" gorm:"type:varchar(64);not null;uniqueIndex"`
	KeyPrefix  string `json:"key_prefix" gorm:"type:varchar(24);not null;default:''"`
	CreatedBy  int    `json:"created_by" gorm:"not null;default:0"`
	CreatedAt  int64  `json:"created_at" gorm:"not null;default:0"`
	ExpiresAt  int64  `json:"expires_at" gorm:"not null;default:0"` // 0 = 永不过期
	LastUsedAt int64  `json:"last_used_at" gorm:"not null;default:0"`
	RevokedAt  int64  `json:"revoked_at" gorm:"not null;default:0"` // 0 = 未吊销
}

func (PlatformOverviewAPIKey) TableName() string {
	return "platform_overview_api_keys"
}

const (
	// PlatformOverviewAPIKeyPrefix 用于让鉴权中间件快速区分只读 Key 和管理员访问令牌。
	PlatformOverviewAPIKeyPrefix = "po_"
	// PlatformOverviewAPIKeyPrefixLength 是库中保留用于展示的前缀长度。
	PlatformOverviewAPIKeyPrefixLength = 9
)

func HashPlatformOverviewAPIKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// CreatePlatformOverviewAPIKey 生成新的只读 Key。expiresInDays=0 表示永不过期。
// 返回的 rawKey 只在创建时出现，调用方负责一次性展示给管理员；数据库只存哈希。
func CreatePlatformOverviewAPIKey(name string, createdBy int, expiresInDays int) (*PlatformOverviewAPIKey, string, error) {
	random, err := common.GenerateRandomCharsKey(48)
	if err != nil {
		return nil, "", err
	}
	rawKey := PlatformOverviewAPIKeyPrefix + random
	now := common.GetTimestamp()
	expiresAt := int64(0)
	if expiresInDays > 0 {
		expiresAt = now + int64(expiresInDays)*86400
	}
	key := &PlatformOverviewAPIKey{
		Name:      name,
		KeyHash:   HashPlatformOverviewAPIKey(rawKey),
		KeyPrefix: rawKey[:PlatformOverviewAPIKeyPrefixLength],
		CreatedBy: createdBy,
		CreatedAt: now,
		ExpiresAt: expiresAt,
	}
	if err := DB.Create(key).Error; err != nil {
		return nil, "", err
	}
	return key, rawKey, nil
}

// ListPlatformOverviewAPIKeys 返回未吊销的只读 Key 元数据（不含哈希和明文）。
func ListPlatformOverviewAPIKeys() ([]*PlatformOverviewAPIKey, error) {
	keys := make([]*PlatformOverviewAPIKey, 0)
	err := DB.Where("revoked_at = 0").Order("id DESC").Find(&keys).Error
	return keys, err
}

// RevokePlatformOverviewAPIKey 将 Key 标记为已吊销。返回 false 表示不存在或已吊销。
func RevokePlatformOverviewAPIKey(id int) (bool, error) {
	result := DB.Model(&PlatformOverviewAPIKey{}).
		Where("id = ? AND revoked_at = 0", id).
		Update("revoked_at", common.GetTimestamp())
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// ValidatePlatformOverviewAPIKey 校验只读 Key 是否有效（存在、未吊销、未过期），
// 并在有效时更新 last_used_at。只接受平台概览专用前缀的 Key。
func ValidatePlatformOverviewAPIKey(rawKey string) (bool, error) {
	if rawKey == "" || !strings.HasPrefix(rawKey, PlatformOverviewAPIKeyPrefix) {
		return false, nil
	}
	var key PlatformOverviewAPIKey
	err := DB.Where("key_hash = ? AND revoked_at = 0", HashPlatformOverviewAPIKey(rawKey)).First(&key).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	now := common.GetTimestamp()
	if key.ExpiresAt > 0 && key.ExpiresAt <= now {
		return false, nil
	}
	if err := DB.Model(&PlatformOverviewAPIKey{}).
		Where("id = ?", key.Id).
		UpdateColumn("last_used_at", now).Error; err != nil {
		common.SysLog("failed to update platform overview key last_used_at: " + err.Error())
	}
	return true, nil
}
