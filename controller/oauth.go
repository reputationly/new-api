package controller

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// providerParams returns map with Provider key for i18n templates
func providerParams(name string) map[string]any {
	return map[string]any{"Provider": name}
}

// GenerateOAuthCode generates a state code for OAuth CSRF protection
func GenerateOAuthCode(c *gin.Context) {
	session := sessions.Default(c)
	if session.Get("id") != nil || session.Get("username") != nil {
		if _, ok := middleware.SessionUser(c); !ok {
			// 旧 cookie 里的登录态已失效（版本被吊销 / 超过绝对有效期 / 用户被禁用或删除）。
			// 不清掉的话 HandleOAuth 会把它当成“绑定账号”，而绑定校验又会拒绝，
			// 导致第三方登录永远返回 401（每次点登录还会续期旧 cookie）。
			session.Clear()
		}
	}
	state := common.GetRandomString(12)
	nonce := common.GetRandomString(32)
	affCode := c.Query("aff")
	if affCode != "" {
		session.Set("aff", affCode)
	}
	session.Set("oauth_state", state)
	session.Set("oauth_nonce", nonce)
	err := session.Save()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	responseData := any(state)
	if c.Query("include_nonce") == "1" {
		responseData = gin.H{
			"state": state,
			"nonce": nonce,
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    responseData,
	})
}

// authorizeOAuthUser exchanges the authorization code, verifies the ID token
// for OIDC providers, fetches userinfo, and links the two subjects together.
func authorizeOAuthUser(c *gin.Context, provider oauth.Provider, session sessions.Session) (*oauth.OAuthUser, error) {
	token, err := provider.ExchangeToken(c.Request.Context(), c.Query("code"), c)
	if err != nil {
		return nil, err
	}

	verifier, hasVerifier := provider.(oauth.OIDCVerifier)
	idTokenSubject := ""
	if hasVerifier {
		nonce, _ := session.Get("oauth_nonce").(string)
		idTokenSubject, err = verifier.VerifyIDToken(c.Request.Context(), token, nonce)
		if err != nil {
			common.SysLog(fmt.Sprintf("[OAuth] %s id_token verification failed: %s", provider.GetName(), err.Error()))
			return nil, oauth.NewOAuthError(i18n.MsgOAuthIDTokenInvalid, nil)
		}
	}

	oauthUser, err := provider.GetUserInfo(c.Request.Context(), token)
	if err != nil {
		return nil, err
	}
	if hasVerifier && idTokenSubject != "" {
		if err := verifier.VerifyUserInfoSubject(idTokenSubject, oauthUser); err != nil {
			common.SysLog(fmt.Sprintf("[OAuth] %s userinfo subject verification failed: %s", provider.GetName(), err.Error()))
			return nil, oauth.NewOAuthError(i18n.MsgOAuthIDTokenInvalid, nil)
		}
	}
	return oauthUser, nil
}

func clearOAuthRequestState(session sessions.Session) {
	// A successful callback must not be replayable by browser back/refresh.
	session.Delete("oauth_state")
	session.Delete("oauth_nonce")
}

// HandleOAuth handles OAuth callback for all standard OAuth providers
func HandleOAuth(c *gin.Context) {
	providerName := c.Param("provider")
	provider := oauth.GetProvider(providerName)
	if provider == nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgOAuthUnknownProvider),
		})
		return
	}

	session := sessions.Default(c)

	// 1. Validate state (CSRF protection)
	state := c.Query("state")
	if state == "" || session.Get("oauth_state") == nil || state != session.Get("oauth_state").(string) {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": i18n.T(c, i18n.MsgOAuthStateInvalid),
		})
		return
	}

	// 2. Check if user is already logged in (bind flow)
	username := session.Get("username")
	if username != nil {
		handleOAuthBind(c, provider)
		return
	}

	// 3. Check if provider is enabled
	if !provider.IsEnabled() {
		common.ApiErrorI18n(c, i18n.MsgOAuthNotEnabled, providerParams(provider.GetName()))
		return
	}

	// 4. Handle error from provider
	errorCode := c.Query("error")
	if errorCode != "" {
		errorDescription := c.Query("error_description")
		c.JSON(http.StatusOK, gin.H{
			"success": false,
			"message": errorDescription,
		})
		return
	}

	// 5. Exchange token, verify id_token, and fetch matching userinfo
	oauthUser, err := authorizeOAuthUser(c, provider, session)
	if err != nil {
		handleOAuthError(c, err)
		return
	}

	// 6. Find or create user
	user, err := findOrCreateOAuthUser(c, provider, providerName, oauthUser, session)
	if err != nil {
		switch err.(type) {
		case *OAuthUserDeletedError:
			common.ApiErrorI18n(c, i18n.MsgOAuthUserDeleted)
		case *OAuthRegistrationDisabledError:
			common.ApiErrorI18n(c, i18n.MsgUserRegisterDisabled)
		default:
			common.ApiError(c, err)
		}
		return
	}

	// 7. Check user status
	if user.Status != common.UserStatusEnabled {
		common.ApiErrorI18n(c, i18n.MsgOAuthUserBanned)
		return
	}

	// 8. Setup login
	clearOAuthRequestState(session)
	setupLogin(user, c)
}

// handleOAuthBind handles binding OAuth account to existing user
func handleOAuthBind(c *gin.Context, provider oauth.Provider) {
	if _, ok := requireSessionUser(c); !ok {
		return
	}
	if !provider.IsEnabled() {
		common.ApiErrorI18n(c, i18n.MsgOAuthNotEnabled, providerParams(provider.GetName()))
		return
	}

	session := sessions.Default(c)

	// Exchange token, verify id_token, and fetch matching userinfo
	oauthUser, err := authorizeOAuthUser(c, provider, session)
	if err != nil {
		handleOAuthError(c, err)
		return
	}

	// Check if this OAuth account is already bound (check both new ID and legacy ID)
	if provider.IsUserIDTaken(oauthUser.ProviderUserID) {
		common.ApiErrorI18n(c, i18n.MsgOAuthAlreadyBound, providerParams(provider.GetName()))
		return
	}
	// Also check legacy ID to prevent duplicate bindings during migration period
	if legacyID, ok := oauthUser.Extra["legacy_id"].(string); ok && legacyID != "" {
		if provider.IsUserIDTaken(legacyID) {
			common.ApiErrorI18n(c, i18n.MsgOAuthAlreadyBound, providerParams(provider.GetName()))
			return
		}
	}

	// Handle binding based on provider type
	if genericProvider, ok := provider.(*oauth.GenericOAuthProvider); ok {
		// Custom provider: use user_oauth_bindings table
		user, ok := requireSessionUser(c)
		if !ok {
			return
		}
		if err := model.UpdateUserOAuthBinding(user.Id, genericProvider.GetProviderId(), oauthUser.ProviderUserID); err != nil {
			common.ApiError(c, err)
			return
		}
	} else {
		// Built-in provider: 写库前重新校验会话，并只更新绑定列，避免旧 User 快照整行写回覆盖余额
		current, ok := requireSessionUser(c)
		if !ok {
			return
		}
		column, value, ok := oauthBindingColumnFor(provider, current, oauthUser.ProviderUserID)
		if !ok {
			common.ApiErrorMsg(c, "不支持的 OAuth 提供商")
			return
		}
		if err := model.UpdateUserBindingColumn(current.Id, column, value); err != nil {
			common.ApiError(c, err)
			return
		}
	}

	clearOAuthRequestState(session)
	if err := session.Save(); err != nil {
		common.SysLog(fmt.Sprintf("[OAuth] failed to clear OAuth request state: %s", err.Error()))
	}
	common.ApiSuccessI18n(c, i18n.MsgOAuthBindSuccess, gin.H{
		"action": "bind",
	})
}

// oauthBindingColumnFor 通过 provider.SetProviderUserID 改动的字段推断要更新哪一列，
// 不依赖具体 provider 类型，也不把整个 User 写回。
func oauthBindingColumnFor(provider oauth.Provider, current *model.User, providerUserID string) (string, string, bool) {
	probe := *current
	provider.SetProviderUserID(&probe, providerUserID)
	switch {
	case probe.GitHubId != current.GitHubId:
		return "github_id", probe.GitHubId, true
	case probe.DiscordId != current.DiscordId:
		return "discord_id", probe.DiscordId, true
	case probe.OidcId != current.OidcId:
		return "oidc_id", probe.OidcId, true
	case probe.LinuxDOId != current.LinuxDOId:
		return "linux_do_id", probe.LinuxDOId, true
	case probe.WeChatId != current.WeChatId:
		return "wechat_id", probe.WeChatId, true
	case probe.TelegramId != current.TelegramId:
		return "telegram_id", probe.TelegramId, true
	case probe.Email != current.Email:
		return "email", probe.Email, true
	default:
		return "", "", false
	}
}

// oauthRegisterMethod 返回该 OAuth provider 对应的稳定注册方式键。
// custom OAuth 必须用 provider 的稳定 id，而不是可变的 URL slug。
func oauthRegisterMethod(providerName string, provider oauth.Provider) string {
	if genericProvider, ok := provider.(*oauth.GenericOAuthProvider); ok {
		return operation_setting.CustomRegisterMethod(genericProvider.GetProviderId())
	}
	if operation_setting.IsBuiltinRegisterMethod(providerName) {
		return providerName
	}
	return ""
}

// findOrCreateOAuthUser finds existing user or creates new user
func findOrCreateOAuthUser(c *gin.Context, provider oauth.Provider, providerName string, oauthUser *oauth.OAuthUser, session sessions.Session) (*model.User, error) {
	user := &model.User{}

	// Check if user already exists with new ID
	if provider.IsUserIDTaken(oauthUser.ProviderUserID) {
		err := provider.FillUserByProviderID(user, oauthUser.ProviderUserID)
		if err != nil {
			return nil, err
		}
		// Check if user has been deleted
		if user.Id == 0 {
			return nil, &OAuthUserDeletedError{}
		}
		return user, nil
	}

	// Try to find user with legacy ID (for GitHub migration from login to numeric ID)
	if legacyID, ok := oauthUser.Extra["legacy_id"].(string); ok && legacyID != "" {
		if provider.IsUserIDTaken(legacyID) {
			err := provider.FillUserByProviderID(user, legacyID)
			if err != nil {
				return nil, err
			}
			if user.Id != 0 {
				// Found user with legacy ID, migrate to new ID
				common.SysLog(fmt.Sprintf("[OAuth] Migrating user %d from legacy_id=%s to new_id=%s",
					user.Id, legacyID, oauthUser.ProviderUserID))
				if err := user.UpdateGitHubId(oauthUser.ProviderUserID); err != nil {
					common.SysError(fmt.Sprintf("[OAuth] Failed to migrate user %d: %s", user.Id, err.Error()))
					// Continue with login even if migration fails
				}
				return user, nil
			}
		}
	}

	// User doesn't exist, create new user if registration is enabled
	if !common.RegisterEnabled {
		return nil, &OAuthRegistrationDisabledError{}
	}

	// Set up new user
	user.Username = provider.GetProviderPrefix() + strconv.Itoa(model.GetMaxUserId()+1)

	if oauthUser.Username != "" {
		if exists, err := model.CheckUserExistOrDeleted(oauthUser.Username, ""); err == nil && !exists {
			// 防止索引退化
			if len(oauthUser.Username) <= model.UserNameMaxLength {
				user.Username = oauthUser.Username
			}
		}
	}

	if oauthUser.DisplayName != "" {
		user.DisplayName = oauthUser.DisplayName
	} else if oauthUser.Username != "" {
		user.DisplayName = oauthUser.Username
	} else {
		user.DisplayName = provider.GetName() + " User"
	}
	if oauthUser.Email != "" {
		user.Email = oauthUser.Email
	}
	user.Role = common.RoleCommonUser
	user.Status = common.UserStatusEnabled
	user.RegistrationMethod = oauthRegisterMethod(providerName, provider)

	// Handle affiliate code
	affCode := session.Get("aff")
	inviterId := 0
	if affCode != nil {
		inviterId, _ = model.GetUserIdByAffCode(affCode.(string))
	}

	// Use transaction to ensure user creation and OAuth binding are atomic
	if genericProvider, ok := provider.(*oauth.GenericOAuthProvider); ok {
		// Custom provider: create user and binding in a transaction
		err := model.DB.Transaction(func(tx *gorm.DB) error {
			// Create user
			if err := user.InsertWithTx(tx, inviterId); err != nil {
				return err
			}

			// Create OAuth binding
			binding := &model.UserOAuthBinding{
				UserId:         user.Id,
				ProviderId:     genericProvider.GetProviderId(),
				ProviderUserId: oauthUser.ProviderUserID,
			}
			if err := model.CreateUserOAuthBindingWithTx(tx, binding); err != nil {
				return err
			}

			return nil
		})
		if err != nil {
			return nil, err
		}

		// Perform post-transaction tasks (logs, sidebar config, inviter rewards)
		user.FinalizeOAuthUserCreation(inviterId)
	} else {
		// Built-in provider: create user and update provider ID in a transaction
		err := model.DB.Transaction(func(tx *gorm.DB) error {
			// Create user
			if err := user.InsertWithTx(tx, inviterId); err != nil {
				return err
			}

			// Set the provider user ID on the user model and update
			provider.SetProviderUserID(user, oauthUser.ProviderUserID)
			if err := tx.Model(user).Updates(map[string]interface{}{
				"github_id":   user.GitHubId,
				"discord_id":  user.DiscordId,
				"oidc_id":     user.OidcId,
				"linux_do_id": user.LinuxDOId,
				"wechat_id":   user.WeChatId,
				"telegram_id": user.TelegramId,
			}).Error; err != nil {
				return err
			}

			return nil
		})
		if err != nil {
			return nil, err
		}

		// Perform post-transaction tasks
		user.FinalizeOAuthUserCreation(inviterId)
	}

	return user, nil
}

// Error types for OAuth
type OAuthUserDeletedError struct{}

func (e *OAuthUserDeletedError) Error() string {
	return "user has been deleted"
}

type OAuthRegistrationDisabledError struct{}

func (e *OAuthRegistrationDisabledError) Error() string {
	return "registration is disabled"
}

// handleOAuthError handles OAuth errors and returns translated message
func handleOAuthError(c *gin.Context, err error) {
	switch e := err.(type) {
	case *oauth.OAuthError:
		if e.Params != nil {
			common.ApiErrorI18n(c, e.MsgKey, e.Params)
		} else {
			common.ApiErrorI18n(c, e.MsgKey)
		}
	case *oauth.AccessDeniedError:
		common.ApiErrorMsg(c, e.Message)
	case *oauth.TrustLevelError:
		common.ApiErrorI18n(c, i18n.MsgOAuthTrustLevelLow)
	default:
		common.ApiError(c, err)
	}
}
