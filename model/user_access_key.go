package model

import "gorm.io/gorm"

// UserAccessKey 素材库开放接口（火山兼容 Action 协议）的用户级 AK/SK。
// SK 加密落库（common.EncryptArkAssetSecret），只在创建响应里明文返回一次。
type UserAccessKey struct {
	Id         int            `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId     int            `json:"user_id" gorm:"index"`
	Name       string         `json:"name" gorm:"type:varchar(64)"`
	AccessKey  string         `json:"access_key" gorm:"type:varchar(64);uniqueIndex"`
	SecretEnc  string         `json:"-" gorm:"type:text"`
	Status     int            `json:"status"` // 1=启用 2=停用
	LastUsedAt int64          `json:"last_used_at"`
	CreatedAt  int64          `json:"created_at" gorm:"autoCreateTime"`
	UpdatedAt  int64          `json:"updated_at" gorm:"autoUpdateTime"`
	DeletedAt  gorm.DeletedAt `json:"-" gorm:"index"`
}

const (
	UserAccessKeyStatusEnabled  = 1
	UserAccessKeyStatusDisabled = 2
)
