package controller

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/system_setting"

	"github.com/gin-gonic/gin"
)

// 真人认证与访问凭据的网页接口（规格 §12 用户侧后半）。

// ArkAssetSelfCreateLivenessSession POST /liveness/sessions → {session_id, h5_link, expires_in}
func ArkAssetSelfCreateLivenessSession(c *gin.Context) {
	env, ae := arkSelfEnv(c)
	if ae != nil {
		arkFail(c, ae)
		return
	}
	raw, ae := env.CreateVisualValidateSession(c.Request.Context(), map[string]any{})
	if ae != nil {
		arkFail(c, ae)
		return
	}
	var result map[string]any
	_ = common.Unmarshal(raw, &result)
	// 找刚创建的会话（按 token 摘要回查）。
	token := stringField(result, "BytedToken", "Token", "VisualToken")
	h5Link := stringField(result, "H5Link", "H5URL", "Url", "URL", "Link")
	var session model.ArkLivenessSession
	sessionID := 0
	if token != "" {
		eli := arkassetlib.Eligibility(c.GetInt("id"))
		if err := model.DB.Where("user_id = ? AND token_digest = ?", eli.OwnerId, digestOf(token)).
			Order("id desc").First(&session).Error; err == nil {
			sessionID = session.Id
		}
	}
	// BytedToken 的有效期：用上游返回的 ExpiresIn（若有），否则按火山官方 180 秒。
	// 会话行的 ExpiresAt（30 分钟）是供结果查询用的，两者不是一回事。
	expiresIn := 180
	for _, k := range []string{"ExpiresIn", "ExpiredIn", "ExpireIn"} {
		if v, ok := result[k].(float64); ok && v > 0 {
			expiresIn = int(v)
			break
		}
	}
	arkOK(c, gin.H{
		"session_id": sessionID,
		"h5_link":    h5Link,
		"expires_in": expiresIn,
	})
}

// ArkAssetSelfGetLivenessSession GET /liveness/sessions/:id
// 服务端用 TokenEnc 调上游；未过期时上游错误视为 pending 并把上游 code 放 detail；过期 → expired。
func ArkAssetSelfGetLivenessSession(c *gin.Context) {
	eli := arkassetlib.Eligibility(c.GetInt("id"))
	id, _ := strconv.Atoi(c.Param("id"))
	var session model.ArkLivenessSession
	if err := model.DB.Where("id = ? AND user_id = ?", id, eli.OwnerId).First(&session).Error; err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeNotFoundSession, "认证会话不存在", http.StatusNotFound))
		return
	}
	status := session.Status
	detail := ""
	if status == model.ArkLivenessStatusPending {
		if common.GetTimestamp() > session.ExpiresAt {
			status = model.ArkLivenessStatusExpired
			model.DB.Model(&model.ArkLivenessSession{}).Where("id = ?", session.Id).Update("status", status)
		} else if session.TokenEnc != "" {
			// 服务端代查：上游错误视为 pending，code 放 detail。
			token, err := common.DecryptArkAssetSecret(session.TokenEnc)
			if err == nil {
				env, ae := arkSelfEnv(c)
				if ae == nil {
					raw, ae := env.GetVisualValidateResult(c.Request.Context(), c, map[string]any{"BytedToken": token})
					if ae != nil {
						detail = ae.Code
					} else {
						var result map[string]any
						_ = common.Unmarshal(raw, &result)
						if gid := stringField(result, "GroupId", "GroupID"); gid != "" {
							status = model.ArkLivenessStatusSuccess
						} else if st := stringField(result, "Status"); st != "" {
							status = normalizeLivenessStatus(st)
							detail = stringField(result, "FailReason", "Message", "ErrorMessage")
						}
					}
				}
			}
		}
	}
	arkOK(c, gin.H{
		"status":   status,
		"group_id": session.UpstreamGroupId,
		"detail":   detail,
	})
}

func normalizeLivenessStatus(s string) string {
	switch strings.ToLower(s) {
	case "success", "passed", "finish", "finished":
		return model.ArkLivenessStatusSuccess
	case "failed", "fail", "rejected":
		return model.ArkLivenessStatusFailed
	case "expired":
		return model.ArkLivenessStatusExpired
	}
	return model.ArkLivenessStatusPending
}

func stringField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

func digestOf(s string) string {
	return arkassetlib.LivenessDigest(s)
}

// ── 访问凭据 ───────────────────────────────────────────────────────────────

// ArkAssetSelfListCredentials GET /credentials（永不返回 SK）
func ArkAssetSelfListCredentials(c *gin.Context) {
	userId := c.GetInt("id")
	if !arkassetlib.UserGroupAllowed(userId) {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeAccessDeniedGroup, "素材库未对当前账号分组开放", http.StatusForbidden))
		return
	}
	var rows []model.UserAccessKey
	model.DB.Where("user_id = ?", userId).Order("id desc").Find(&rows)
	items := make([]gin.H, 0, len(rows))
	for _, r := range rows {
		items = append(items, gin.H{
			"id":           r.Id,
			"name":         r.Name,
			"access_key":   r.AccessKey,
			"status":       r.Status,
			"last_used_at": r.LastUsedAt,
			"created_at":   r.CreatedAt,
		})
	}
	arkOK(c, gin.H{"items": items})
}

// ArkAssetSelfCreateCredential POST /credentials {name} → {id, access_key, secret_key}（仅此一次）
func ArkAssetSelfCreateCredential(c *gin.Context) {
	eli := arkassetlib.Eligibility(c.GetInt("id"))
	settings := system_setting.GetArkAssetLibrarySettings()
	if !settings.Enabled {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeServiceDisabled, "素材库未开启", http.StatusForbidden))
		return
	}
	if !eli.Eligible {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeCertificationRequired, "素材库需完成实名认证或企业认证；如需开通请联系管理员", http.StatusForbidden))
		return
	}
	if eli.Frozen {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeAccessDeniedFrozen, "素材库已被冻结", http.StatusForbidden))
		return
	}
	if eli.ReadOnly {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeAccessDeniedReadOnly, "子账号仅可查看主账号素材库", http.StatusForbidden))
		return
	}
	maxCreds := settings.MaxCredentialsPerUser
	if maxCreds <= 0 {
		maxCreds = 5
	}
	var count int64
	model.DB.Model(&model.UserAccessKey{}).Where("user_id = ?", c.GetInt("id")).Count(&count)
	if count >= int64(maxCreds) {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeQuotaExceededCredential, "访问凭据数量已达上限", http.StatusForbidden))
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	_ = c.ShouldBindJSON(&req)
	ak, sk, err := arkassetlib.GenerateAccessKeyPair()
	if err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeInternalServiceError, "凭据生成失败", http.StatusBadGateway))
		return
	}
	enc, err := common.EncryptArkAssetSecret(sk)
	if err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeInternalServiceError, "凭据保存失败", http.StatusBadGateway))
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "default"
	}
	row := model.UserAccessKey{
		UserId:    c.GetInt("id"),
		Name:      truncateStrLen(name, 64),
		AccessKey: ak,
		SecretEnc: enc,
		Status:    model.UserAccessKeyStatusEnabled,
	}
	if err := model.DB.Create(&row).Error; err != nil {
		arkFail(c, arkassetlib.NewActionError(arkassetlib.CodeInternalServiceError, "凭据保存失败", http.StatusBadGateway))
		return
	}
	arkOK(c, gin.H{"id": row.Id, "access_key": ak, "secret_key": sk})
}

func arkOwnCredential(c *gin.Context) (*model.UserAccessKey, bool) {
	id, _ := strconv.Atoi(c.Param("id"))
	var row model.UserAccessKey
	if err := model.DB.Where("id = ? AND user_id = ?", id, c.GetInt("id")).First(&row).Error; err != nil {
		return nil, false
	}
	return &row, true
}

// ArkAssetSelfUpdateCredential PUT /credentials/:id {status}
func ArkAssetSelfUpdateCredential(c *gin.Context) {
	row, ok := arkOwnCredential(c)
	if !ok {
		arkFail(c, arkassetlib.NewActionError("NotFound.Credential", "凭据不存在", http.StatusNotFound))
		return
	}
	var req struct {
		Status int `json:"status"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || (req.Status != model.UserAccessKeyStatusEnabled && req.Status != model.UserAccessKeyStatusDisabled) {
		arkFail(c, arkassetlib.NewActionError("InvalidParameter.Status", "status 必须为 1（启用）或 2（停用）", http.StatusBadRequest))
		return
	}
	model.DB.Model(&model.UserAccessKey{}).Where("id = ?", row.Id).Update("status", req.Status)
	arkOK(c, gin.H{"id": row.Id})
}

// ArkAssetSelfDeleteCredential DELETE /credentials/:id
func ArkAssetSelfDeleteCredential(c *gin.Context) {
	row, ok := arkOwnCredential(c)
	if !ok {
		arkFail(c, arkassetlib.NewActionError("NotFound.Credential", "凭据不存在", http.StatusNotFound))
		return
	}
	model.DB.Delete(&model.UserAccessKey{}, row.Id)
	arkOK(c, gin.H{"id": row.Id})
}

// truncateStrLen 按 rune 截断，保证合法 UTF-8（按字节截会切断多字节字符）。
func truncateStrLen(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
