package arkassetlib

import (
	"errors"
	"github.com/QuantumNous/new-api/model"

	"gorm.io/gorm"
)

// 组与素材的 (scope_hash, upstream_*_id) 组合唯一索引会被软删行占住：直接 Create 同 ID
// 会撞唯一键。所以所有「新建本地行」的路径统一走这两个 helper——先 Unscoped 查，
// 存在则恢复（deleted_at 置空）并刷新归属/来源/名称等字段，不存在才 Create。

// ErrUpsertConflict 已存在行（含软删行）属于其他用户：不改写归属，调用方按冲突处理。
var ErrUpsertConflict = errors.New("ark asset: upsert conflict: row owned by another user")

func upsertLocalGroup(row *model.ArkAssetGroup) error {
	var existing model.ArkAssetGroup
	err := model.DB.Unscoped().Where("scope_hash = ? AND upstream_group_id = ?",
		row.ScopeHash, row.UpstreamGroupId).First(&existing).Error
	if err == gorm.ErrRecordNotFound {
		return model.DB.Create(row).Error
	}
	if err != nil {
		return err
	}
	// 他人（含软删行）的绑定不能抢占——legacy 登记行（user_id=0）例外，可被真人
	// 绑定/API 创建接管。
	if existing.UserId != row.UserId && existing.UserId != 0 {
		return ErrUpsertConflict
	}
	updates := map[string]any{
		"deleted_at":  nil,
		"user_id":     row.UserId,
		"source":      row.Source,
		"name":        row.Name,
		"description": row.Description,
		"group_type":  row.GroupType,
	}
	row.Id = existing.Id
	return model.DB.Unscoped().Model(&model.ArkAssetGroup{}).Where("id = ?", existing.Id).Updates(updates).Error
}

// upsertLocalAssetRow 素材版。状态/类型/摘要/缓存键与计费字段一律以新行为准
// （旧行的扣费若留着，配上 refunded=false 会在下次失败时被重复退款）。
func upsertLocalAssetRow(row *model.ArkAsset) error {
	var existing model.ArkAsset
	err := model.DB.Unscoped().Where("scope_hash = ? AND upstream_asset_id = ?",
		row.ScopeHash, row.UpstreamAssetId).First(&existing).Error
	if err == gorm.ErrRecordNotFound {
		return model.DB.Create(row).Error
	}
	if err != nil {
		return err
	}
	if existing.UserId != row.UserId && existing.UserId != 0 {
		return ErrUpsertConflict
	}
	updates := map[string]any{
		"deleted_at":        nil,
		"user_id":           row.UserId,
		"source":            row.Source,
		"name":              row.Name,
		"status":            row.Status,
		"asset_type":        row.AssetType,
		"upstream_group_id": row.UpstreamGroupId,
		"url_digest":        row.UrlDigest,
		"content_digest":    row.ContentDigest,
		"cache_key":         row.CacheKey,
		"obs_key":           row.ObsKey,
		"last_used_at":      row.LastUsedAt,
		"fail_code":         "",
		"fail_message":      "",
		"charged_quota":     row.ChargedQuota,
		"charged_credit":    row.ChargedCredit,
		"charged_token_id":  row.ChargedTokenId,
		"refunded":          false,
	}
	row.Id = existing.Id
	return model.DB.Unscoped().Model(&model.ArkAsset{}).Where("id = ?", existing.Id).Updates(updates).Error
}
