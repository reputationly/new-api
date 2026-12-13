package arkassetlib

import (
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// EligibilityResult 资格判定的完整结果，self/status 与 Action 鉴权共用。
type EligibilityResult struct {
	Enabled          bool   `json:"enabled"`
	Eligible         bool   `json:"eligible"`
	Source           string `json:"source"` // kyc|enterprise|admin_grant|admin_role|open|none
	Frozen           bool   `json:"frozen"`
	GrantExpired     bool   `json:"grant_expired"`
	GrantExpiresAt   int64  `json:"grant_expires_at"`
	ReadOnly         bool   `json:"read_only"`
	GroupAllowed     bool   `json:"group_allowed"`
	KycStatus        int    `json:"kyc_status"`
	EnterpriseStatus int    `json:"enterprise_status"`
	OwnerId          int    `json:"owner_id"`
	UserId           int    `json:"user_id"`
	Role             int    `json:"-"`
}

// EffectiveOwnerId 有效属主：子账号归主账号。
func EffectiveOwnerId(userId int) (ownerId int, readOnly bool, err error) {
	if userId <= 0 {
		return 0, false, errInvalidUser()
	}
	uc, err := model.GetUserCache(userId)
	if err != nil {
		return 0, false, err
	}
	ownerId, readOnly = effectiveOwnerFromCache(uc)
	return ownerId, readOnly, nil
}

func effectiveOwnerFromCache(uc *model.UserBase) (int, bool) {
	if uc.ParentUserId > 0 {
		return uc.ParentUserId, true
	}
	return uc.Id, false
}

// GetOverride 读用户覆盖（无行时返回零值，err 为 nil；查询出错返回 err——
// 调用方必须区分「无记录」与「查询出错」，出错时不能按无冻结/无授权放行）。
func GetOverride(ownerId int) (*model.ArkAssetUserOverride, error) {
	var rows []model.ArkAssetUserOverride
	if err := model.DB.Where("user_id = ?", ownerId).Limit(1).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return &model.ArkAssetUserOverride{UserId: ownerId}, nil
	}
	return &rows[0], nil
}

// Eligibility 资格判定，按规格 §2.1 顺序命中即止。userId 为认证用户（可能是子账号）。
func Eligibility(userId int) EligibilityResult {
	return eligibility(userId, false)
}

// EligibilityForAutoIngest 自动入库的认证门槛判定。与 Eligibility 同一套规则，
// 唯一差别是不受素材库总开关影响——总开关管的是用户接口，自动入库是生成链路的
// 内部环节，它的开关就是 AutoIngestRequireCertification 自己。
func EligibilityForAutoIngest(userId int) EligibilityResult {
	return eligibility(userId, true)
}

func eligibility(userId int, ignoreEnabled bool) EligibilityResult {
	settings := system_setting.GetArkAssetLibrarySettings()
	res := EligibilityResult{Enabled: settings.Enabled, Source: "none", UserId: userId}
	if !settings.Enabled && !ignoreEnabled {
		return res
	}
	if userId <= 0 {
		return res
	}
	uc, err := model.GetUserCache(userId)
	if err != nil {
		return res
	}
	res.KycStatus = uc.KycStatus
	res.EnterpriseStatus = uc.EnterpriseStatus

	ownerId, readOnly := effectiveOwnerFromCache(uc)
	res.OwnerId = ownerId
	res.ReadOnly = readOnly

	// 子账号用主账号的资格与额度。
	ownerCache := uc
	if ownerId != userId {
		if oc, err := model.GetUserCache(ownerId); err == nil {
			ownerCache = oc
			res.KycStatus = oc.KycStatus
			res.EnterpriseStatus = oc.EnterpriseStatus
		}
	}
	res.GroupAllowed = !groupGateEnabled.Load() || !settings.Enabled || ownerCache.Role >= common.RoleAdminUser || AllowedUserGroups()[ownerCache.Group]

	ov, err := GetOverride(ownerId)
	if err != nil {
		// 覆盖表查询出错：视为无资格（写操作被拒），不能 fail-open 放过冻结用户。
		common.SysLog("ark asset: override query failed for owner " + strconv.Itoa(ownerId) + ": " + err.Error())
		return res
	}
	res.Frozen = ov.Frozen
	res.GrantExpiresAt = ov.GrantExpiresAt
	now := common.GetTimestamp()

	// 1. 冻结：不可新增、asset:// 不可用于生成；可查看/删除。资格本身仍按下面规则判定
	//    （冻结与资格是两个维度），这里只置 frozen。
	// 2. 角色 >= admin → eligible。
	if ownerCache.Role >= common.RoleAdminUser {
		res.Eligible = true
		res.Source = "admin_role"
		return res
	}
	// 3. 用户分组白名单：不在允许分组内，直接无资格（写接口/菜单都拒绝）。
	if !res.GroupAllowed {
		return res
	}
	// 4. RequireCertification=false → open。
	if !settings.RequireCertification {
		res.Eligible = true
		res.Source = "open"
		return res
	}
	// 5. 认证通过。两者都通过取 enterprise。
	kycOK := ownerCache.KycStatus == model.KYCStatusApproved
	entOK := ownerCache.EnterpriseStatus == model.EnterpriseStatusApproved
	switch {
	case entOK:
		res.Eligible = true
		res.Source = "enterprise"
		return res
	case kycOK:
		res.Eligible = true
		res.Source = "kyc"
		return res
	}
	// 6. 管理员手动开放（含有效期）。
	if ov.Granted {
		if ov.GrantExpiresAt == 0 || ov.GrantExpiresAt > now {
			res.Eligible = true
			res.Source = "admin_grant"
			return res
		}
		res.GrantExpired = true
	}
	return res
}
