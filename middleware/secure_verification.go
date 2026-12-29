package middleware

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

const (
	// SecureVerificationSessionKey 安全验证的 session key（与 controller 保持一致）
	SecureVerificationSessionKey       = "secure_verified_at"
	secureVerificationMethodSessionKey = "secure_verified_method"
	// RecentLoginSessionKey 只在登录成功时写入。不能复用 login_at：后者会给升级前的旧会话自动补成当前时间。
	RecentLoginSessionKey = "auth_at"

	VerificationMethod2FA      = "2fa"
	VerificationMethodPasskey  = "passkey"
	VerificationMethodPassword = "password"
	VerificationMethodRelogin  = "relogin"
	// SecureVerificationTimeout 验证有效期（秒）
	SecureVerificationTimeout = 300 // 5分钟
)

// SecureVerificationRequired 强安全验证中间件：只接受 2FA 或 Passkey，不接受登录密码。
// 检查用户是否在有效时间内通过了安全验证
// 如果未验证或验证已过期，返回 401 错误
func SecureVerificationRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		// 检查用户是否已登录
		userId := c.GetInt("id")
		if userId == 0 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "未登录",
			})
			c.Abort()
			return
		}

		// 检查 session 中的验证时间戳
		session := sessions.Default(c)
		verifiedAtRaw := session.Get(SecureVerificationSessionKey)

		if verifiedAtRaw == nil {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": "需要安全验证",
				"code":    "VERIFICATION_REQUIRED",
			})
			c.Abort()
			return
		}

		verifiedAt, ok := verifiedAtRaw.(int64)
		if !ok {
			// session 数据格式错误
			clearSecureVerificationSession(session)
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": "验证状态异常，请重新验证",
				"code":    "VERIFICATION_INVALID",
			})
			c.Abort()
			return
		}

		// 检查验证是否过期
		elapsed := time.Now().Unix() - verifiedAt
		if elapsed >= SecureVerificationTimeout {
			// 验证已过期，清除 session
			clearSecureVerificationSession(session)
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": "验证已过期，请重新验证",
				"code":    "VERIFICATION_EXPIRED",
			})
			c.Abort()
			return
		}

		if method, _ := session.Get(secureVerificationMethodSessionKey).(string); method != VerificationMethod2FA && method != VerificationMethodPasskey {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": "需要安全验证",
				"code":    "VERIFICATION_REQUIRED",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

// IdentityVerificationMethods 返回账号当前可用的身份确认方式。
// 已有 2FA / Passkey 时只能用它们，不能降级成密码；都没有时用登录密码；
// 没有本地密码的第三方登录账号只能重新登录。查询失败时返回错误，调用方必须拒绝操作。
func IdentityVerificationMethods(userId int) ([]string, error) {
	var methods []string
	twoFA, err := model.GetTwoFAByUserId(userId)
	if err != nil {
		return nil, err
	}
	if twoFA != nil && twoFA.IsEnabled {
		methods = append(methods, VerificationMethod2FA)
	}
	if system_setting.GetPasskeySettings().Enabled {
		if _, err := model.GetPasskeyByUserID(userId); err == nil {
			methods = append(methods, VerificationMethodPasskey)
		} else if !errors.Is(err, model.ErrPasskeyNotFound) {
			return nil, err
		}
	}
	if len(methods) > 0 {
		return methods, nil
	}
	hasPassword, err := model.UserHasPassword(userId)
	if err != nil {
		return nil, err
	}
	if hasPassword {
		return []string{VerificationMethodPassword}, nil
	}
	return []string{VerificationMethodRelogin}, nil
}

// IdentityVerified 检查当前会话是否在有效期内用账号认可的方式确认过身份。
func IdentityVerified(c *gin.Context, userId int) (bool, []string, error) {
	methods, err := IdentityVerificationMethods(userId)
	if err != nil {
		return false, nil, err
	}
	session := sessions.Default(c)
	if id, ok := session.Get("id").(int); !ok || id != userId {
		return false, methods, nil
	}
	fresh := func(key string) bool {
		at, ok := session.Get(key).(int64)
		return ok && time.Now().Unix()-at < SecureVerificationTimeout
	}
	verifiedMethod, _ := session.Get(secureVerificationMethodSessionKey).(string)
	for _, method := range methods {
		if method == VerificationMethodRelogin {
			if fresh(RecentLoginSessionKey) {
				return true, methods, nil
			}
		} else if method == verifiedMethod && fresh(SecureVerificationSessionKey) {
			return true, methods, nil
		}
	}
	return false, methods, nil
}

// RequireIdentityVerification 供不经过 UserAuth 的绑定接口直接调用；未通过时写好响应并返回 false。
func RequireIdentityVerification(c *gin.Context, userId int) bool {
	verified, methods, err := IdentityVerified(c, userId)
	if err != nil {
		common.SysError(fmt.Sprintf("failed to check identity verification for user %d: %s", userId, err.Error()))
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "身份验证状态查询失败，请稍后重试",
		})
		c.Abort()
		return false
	}
	if !verified {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": identityVerificationMessage(methods),
			"code":    "VERIFICATION_REQUIRED",
			"data":    gin.H{"methods": methods},
		})
		c.Abort()
		return false
	}
	return true
}

func identityVerificationMessage(methods []string) string {
	switch methods[0] {
	case VerificationMethodPassword:
		return "为保护账户安全，请先验证登录密码"
	case VerificationMethodRelogin:
		return "为保护账户安全，请重新登录后 5 分钟内再操作"
	default:
		return "为保护账户安全，请先完成两步验证或 Passkey 验证"
	}
}

// IdentityVerificationRequired 保护新增登录方式、签发长期凭证、注销账号等操作。
func IdentityVerificationRequired() gin.HandlerFunc {
	return func(c *gin.Context) {
		if RequireIdentityVerification(c, c.GetInt("id")) {
			c.Next()
		}
	}
}

func clearSecureVerificationSession(session sessions.Session) {
	session.Delete(SecureVerificationSessionKey)
	session.Delete(secureVerificationMethodSessionKey)
	_ = session.Save()
}

// OptionalSecureVerification 可选的安全验证中间件
// 如果用户已验证，则在 context 中设置标记，但不阻止请求继续
// 用于某些需要区分是否已验证的场景
func OptionalSecureVerification() gin.HandlerFunc {
	return func(c *gin.Context) {
		userId := c.GetInt("id")
		if userId == 0 {
			c.Set("secure_verified", false)
			c.Next()
			return
		}

		session := sessions.Default(c)
		verifiedAtRaw := session.Get(SecureVerificationSessionKey)

		if verifiedAtRaw == nil {
			c.Set("secure_verified", false)
			c.Next()
			return
		}

		verifiedAt, ok := verifiedAtRaw.(int64)
		if !ok {
			c.Set("secure_verified", false)
			c.Next()
			return
		}

		elapsed := time.Now().Unix() - verifiedAt
		if elapsed >= SecureVerificationTimeout {
			clearSecureVerificationSession(session)
			c.Set("secure_verified", false)
			c.Next()
			return
		}

		c.Set("secure_verified", true)
		c.Set("secure_verified_at", verifiedAt)
		c.Next()
	}
}

// ClearSecureVerification 清除安全验证状态
// 用于用户登出或需要强制重新验证的场景
func ClearSecureVerification(c *gin.Context) {
	session := sessions.Default(c)
	clearSecureVerificationSession(session)
}
