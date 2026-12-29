package controller

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/QuantumNous/new-api/constant"

	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func Login(c *gin.Context) {
	if !common.PasswordLoginEnabled {
		common.ApiErrorI18n(c, i18n.MsgUserPasswordLoginDisabled)
		return
	}
	var loginRequest LoginRequest
	err := json.NewDecoder(c.Request.Body).Decode(&loginRequest)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	username := loginRequest.Username
	password := loginRequest.Password
	if username == "" || password == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	user := model.User{
		Username: username,
		Password: password,
	}
	err = user.ValidateAndFill()
	if err != nil {
		switch {
		case errors.Is(err, model.ErrDatabase):
			common.SysLog(fmt.Sprintf("Login database error for user %s: %v", username, err))
			common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		case errors.Is(err, model.ErrUserEmptyCredentials):
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		default:
			common.ApiErrorI18n(c, i18n.MsgUserUsernameOrPasswordError)
		}
		return
	}

	// 检查是否启用2FA
	if model.IsTwoFAEnabled(user.Id) {
		// 设置pending session，等待2FA验证
		session := sessions.Default(c)
		session.Set("pending_username", user.Username)
		session.Set("pending_user_id", user.Id)
		err := session.Save()
		if err != nil {
			common.ApiErrorI18n(c, i18n.MsgUserSessionSaveFailed)
			return
		}

		c.JSON(http.StatusOK, gin.H{
			"message": i18n.T(c, i18n.MsgUserRequire2FA),
			"success": true,
			"data": map[string]interface{}{
				"require_2fa": true,
			},
		})
		return
	}

	setupLogin(&user, c)
}

// setup session & cookies and then return user info
func setupLogin(user *model.User, c *gin.Context) {
	model.UpdateUserLastLoginAt(user.Id)
	session := sessions.Default(c)
	session.Set("id", user.Id)
	session.Set("username", user.Username)
	session.Set("role", user.Role)
	session.Set("status", user.Status)
	session.Set("group", user.Group)
	session.Set("sv", user.SessionVersion)
	session.Set("login_at", common.GetTimestamp())
	session.Set(middleware.RecentLoginSessionKey, common.GetTimestamp())
	// 同一浏览器换账号登录时，不能沿用上一个账号的验证结果。
	session.Delete(SecureVerificationSessionKey)
	session.Delete(secureVerificationMethodSessionKey)
	session.Delete(PasskeyReadySessionKey)
	err := session.Save()
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserSessionSaveFailed)
		return
	}
	hasPassword, err := model.UserHasPassword(user.Id)
	if err != nil {
		// 拿不到密码状态时不要误报“未设置密码”；登录本身已经成功。
		common.SysError(fmt.Sprintf("failed to check password state for user %d: %s", user.Id, err.Error()))
		hasPassword = true
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "",
		"success": true,
		"data": map[string]any{
			"id":           user.Id,
			"username":     user.Username,
			"display_name": user.DisplayName,
			"role":         user.Role,
			"status":       user.Status,
			"group":        user.Group,
			"has_password": hasPassword,
			// 前端 userState 直接来源于本响应（localStorage 'user'）。侧边栏的子账户
			// 视图覆盖与「子账户管理」入口依赖这三个字段，登录即下发，避免要等
			// 个人设置/钱包页拉 /self 才生效。
			"kyc_status":        user.KycStatus,
			"enterprise_status": user.EnterpriseStatus,
			"parent_user_id":    user.ParentUserId,
		},
	})
}

// refreshCurrentSessionVersion 在 session_version 递增后同步当前浏览器的 sv，
// 让执行改密码/绑定 Passkey 等自助操作的用户本人保持在线，而其他旧会话被吊销。
func refreshCurrentSessionVersion(c *gin.Context, userId int) {
	user, err := model.GetUserById(userId, false)
	if err != nil {
		common.SysLog(fmt.Sprintf("failed to reload user %d after session_version bump: %s", userId, err.Error()))
		return
	}
	session := sessions.Default(c)
	session.Set("sv", user.SessionVersion)
	if err := session.Save(); err != nil {
		common.SysError(fmt.Sprintf("failed to refresh session_version for user %d: %s", userId, err.Error()))
	}
}

// bumpUserSessionVersion 递增用户 session_version；refreshCurrent 仅用于用户本人操作自己的账号，
// 管理员对他人操作时不能刷新管理员自己的会话。
func bumpUserSessionVersion(c *gin.Context, userId int, refreshCurrent bool) error {
	if err := model.IncrementUserSessionVersion(userId); err != nil {
		return err
	}
	if refreshCurrent {
		refreshCurrentSessionVersion(c, userId)
	}
	return nil
}

// requireSessionUser 校验浏览器会话对应的用户仍启用且 session_version 匹配。
// 不能直接套 UserAuth：它要求 New-Api-User 请求头，而绑定接口（尤其 Telegram 回跳）
// 是浏览器导航，带不上自定义头。
func requireSessionUser(c *gin.Context) (*model.User, bool) {
	user, ok := middleware.SessionUser(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": common.TranslateMessage(c, i18n.MsgAuthNotLoggedIn),
		})
		c.Abort()
		return nil, false
	}
	return user, true
}

// requireBindingUser 在 requireSessionUser 之上要求刚确认过身份，并禁止子账户自行绑定登录方式
// （子账户凭据由企业主账户管理）。所有绑定入口在请求第三方之前调用。
func requireBindingUser(c *gin.Context) (*model.User, bool) {
	user, ok := requireSessionUser(c)
	if !ok {
		return nil, false
	}
	if user.ParentUserId > 0 && user.Role < common.RoleAdminUser {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"message": common.TranslateMessage(c, i18n.MsgSubAccountForbidden),
		})
		c.Abort()
		return nil, false
	}
	return user, middleware.RequireIdentityVerification(c, user.Id)
}

// bindSessionUserColumn 在写库前重新校验会话（等待第三方返回期间会话可能已被吊销），
// 并且只更新绑定列，避免用外部请求前的旧 User 快照整行写回，覆盖并发产生的扣费/余额变化。
func bindSessionUserColumn(c *gin.Context, column, value string) bool {
	user, ok := requireSessionUser(c)
	if !ok {
		return false
	}
	if err := model.UpdateUserBindingColumn(user.Id, column, value); err != nil {
		common.ApiError(c, err)
		return false
	}
	return true
}

func Logout(c *gin.Context) {
	session := sessions.Default(c)
	session.Clear()
	err := session.Save()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"message": err.Error(),
			"success": false,
		})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"message": "",
		"success": true,
	})
}

func Register(c *gin.Context) {
	if !common.RegisterEnabled {
		common.ApiErrorI18n(c, i18n.MsgUserRegisterDisabled)
		return
	}
	if !common.PasswordRegisterEnabled {
		common.ApiErrorI18n(c, i18n.MsgUserPasswordRegisterDisabled)
		return
	}
	var user model.User
	err := json.NewDecoder(c.Request.Body).Decode(&user)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}
	if common.EmailVerificationEnabled {
		if user.Email == "" || user.VerificationCode == "" {
			common.ApiErrorI18n(c, i18n.MsgUserEmailVerificationRequired)
			return
		}
		if !common.VerifyCodeWithKey(user.Email, user.VerificationCode, common.EmailVerificationPurpose) {
			common.ApiErrorI18n(c, i18n.MsgUserVerificationCodeError)
			return
		}
	}
	exist, err := model.CheckUserExistOrDeleted(user.Username, user.Email)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgDatabaseError)
		common.SysLog(fmt.Sprintf("CheckUserExistOrDeleted error: %v", err))
		return
	}
	if exist {
		common.ApiErrorI18n(c, i18n.MsgUserExists)
		return
	}
	affCode := user.AffCode // this code is the inviter's code, not the user's own code
	inviterId, _ := model.GetUserIdByAffCode(affCode)
	cleanUser := model.User{
		Username:           user.Username,
		Password:           user.Password,
		DisplayName:        user.Username,
		InviterId:          inviterId,
		Role:               common.RoleCommonUser, // 明确设置角色为普通用户
		RegistrationMethod: operation_setting.RegisterMethodPassword,
	}
	if common.EmailVerificationEnabled {
		cleanUser.Email = user.Email
	}
	if err := cleanUser.Insert(inviterId); err != nil {
		common.ApiError(c, err)
		return
	}

	// 获取插入后的用户ID
	var insertedUser model.User
	if err := model.DB.Where("username = ?", cleanUser.Username).First(&insertedUser).Error; err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserRegisterFailed)
		return
	}
	// 生成默认令牌
	if constant.GenerateDefaultToken {
		key, err := common.GenerateKey()
		if err != nil {
			common.ApiErrorI18n(c, i18n.MsgUserDefaultTokenFailed)
			common.SysLog("failed to generate token key: " + err.Error())
			return
		}
		// 生成默认令牌
		token := model.Token{
			UserId:             insertedUser.Id, // 使用插入后的用户ID
			Name:               cleanUser.Username + "的初始令牌",
			Key:                key,
			CreatedTime:        common.GetTimestamp(),
			AccessedTime:       common.GetTimestamp(),
			ExpiredTime:        -1,     // 永不过期
			RemainQuota:        500000, // 示例额度
			UnlimitedQuota:     true,
			ModelLimitsEnabled: false,
		}
		if setting.DefaultUseAutoGroup {
			token.Group = "auto"
		}
		if err := token.Insert(); err != nil {
			common.ApiErrorI18n(c, i18n.MsgCreateDefaultTokenErr)
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func GetAllUsers(c *gin.Context) {
	pageInfo := common.GetPageQuery(c)
	kycStatus, _ := strconv.Atoi(c.Query("kyc_status"))
	// -1 = no filter. Unlike kyc_status, status 0 (未认证) is a real filter value,
	// so distinguish "param absent" (-1) from an explicit "0".
	enterpriseStatus := -1
	if v := c.Query("enterprise_status"); v != "" {
		enterpriseStatus, _ = strconv.Atoi(v)
	}
	users, total, err := model.GetAllUsersWithArkAssetFilter(pageInfo, kycStatus, enterpriseStatus, c.Query("ark_asset"))
	if err != nil {
		common.ApiError(c, err)
		return
	}

	model.FillParentUsernames(users) // 子账户行补所属企业主用户名，展示归属关系

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(users)

	common.ApiSuccess(c, pageInfo)
	return
}

func SearchUsers(c *gin.Context) {
	keyword := c.Query("keyword")
	group := c.Query("group")
	kycStatus, _ := strconv.Atoi(c.Query("kyc_status"))
	// -1 = no filter (status 0 = 未认证 is a real value, distinct from "absent").
	enterpriseStatus := -1
	if v := c.Query("enterprise_status"); v != "" {
		enterpriseStatus, _ = strconv.Atoi(v)
	}
	pageInfo := common.GetPageQuery(c)
	users, total, err := model.SearchUsers(keyword, group, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), kycStatus, enterpriseStatus, c.Query("ark_asset"))
	if err != nil {
		common.ApiError(c, err)
		return
	}

	model.FillParentUsernames(users) // 子账户行补所属企业主用户名，展示归属关系

	pageInfo.SetTotal(int(total))
	pageInfo.SetItems(users)
	common.ApiSuccess(c, pageInfo)
	return
}

func GetUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionSameLevel)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user,
	})
	return
}

func GenerateAccessToken(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// get rand int 28-32
	randI := common.GetRandomInt(4)
	key, err := common.GenerateRandomKey(29 + randI)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgGenerateFailed)
		common.SysLog("failed to generate key: " + err.Error())
		return
	}
	user.SetAccessToken(key)

	if model.DB.Where("access_token = ?", user.AccessToken).First(user).RowsAffected != 0 {
		common.ApiErrorI18n(c, i18n.MsgUuidDuplicate)
		return
	}

	if err := user.Update(false); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user.AccessToken,
	})
	return
}

type TransferAffQuotaRequest struct {
	Quota int `json:"quota" binding:"required"`
}

func TransferAffQuota(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	tran := TransferAffQuotaRequest{}
	if err := c.ShouldBindJSON(&tran); err != nil {
		common.ApiError(c, err)
		return
	}
	err = user.TransferAffQuotaToQuota(tran.Quota)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserTransferFailed, map[string]any{"Error": err.Error()})
		return
	}
	common.ApiSuccessI18n(c, i18n.MsgUserTransferSuccess, nil)
}

func GetAffCode(c *gin.Context) {
	id := c.GetInt("id")
	user, err := model.GetUserById(id, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if user.AffCode == "" {
		user.AffCode = common.GetRandomString(4)
		if err := user.Update(false); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    user.AffCode,
	})
	return
}

// GetAffInvitees 分页返回当前用户邀请的用户列表（按注册时间由近到远）。
// 额外返回 verified_total（已实名被邀请人数），供邀请卡统计区展示。
func GetAffInvitees(c *gin.Context) {
	id := c.GetInt("id")
	pageInfo := common.GetPageQuery(c)
	invitees, total, verifiedTotal, err := model.GetInviteesByInviter(id, pageInfo.GetPage(), pageInfo.GetPageSize())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, gin.H{
		"items":          invitees,
		"total":          total,
		"verified_total": verifiedTotal,
		"page":           pageInfo.GetPage(),
		"page_size":      pageInfo.GetPageSize(),
	})
	return
}

func GetSelf(c *gin.Context) {
	id := c.GetInt("id")
	userRole := c.GetInt("role")
	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// Hide admin remarks: set to empty to trigger omitempty tag, ensuring the remark field is not included in JSON returned to regular users
	user.Remark = ""

	// 计算用户权限信息
	permissions := calculateUserPermissions(userRole)

	// 获取用户设置并提取sidebar_modules
	userSetting := user.GetSetting()
	hasPassword, err := model.UserHasPassword(user.Id)
	if err != nil {
		// 无法判断时按已设置处理，避免把数据库错误变成错误的设置密码提醒。
		common.SysError(fmt.Sprintf("failed to check password state for user %d: %s", user.Id, err.Error()))
		hasPassword = true
	}

	// 构建响应数据，包含用户信息和权限
	responseData := map[string]interface{}{
		"id":             user.Id,
		"username":       user.Username,
		"display_name":   user.DisplayName,
		"role":           user.Role,
		"status":         user.Status,
		"email":          user.Email,
		"github_id":      user.GitHubId,
		"discord_id":     user.DiscordId,
		"oidc_id":        user.OidcId,
		"wechat_id":      user.WeChatId,
		"telegram_id":    user.TelegramId,
		"group":          user.Group,
		"quota":          user.Quota,
		"used_quota":     user.UsedQuota,
		"points_balance": user.PointsBalance,
		"points_used":    user.PointsUsed,
		// 授信：客户要能看到自己的额度与欠款——否则余额为 0 却还能调用，也不知道欠了多少
		"credit_limit":      user.CreditLimit,
		"credit_used":       user.CreditUsed,
		"request_count":     user.RequestCount,
		"aff_code":          user.AffCode,
		"aff_count":         user.AffCount,
		"aff_quota":         user.AffQuota,
		"aff_history_quota": user.AffHistoryQuota,
		"aff_points_earned": user.AffPointsEarned,
		"inviter_id":        user.InviterId,
		"linux_do_id":       user.LinuxDOId,
		"setting":           user.Setting,
		"stripe_customer":   user.StripeCustomer,
		"sidebar_modules":   userSetting.SidebarModules,
		"permissions":       permissions,
		"kyc_status":        user.KycStatus,
		"enterprise_status": user.EnterpriseStatus,
		"parent_user_id":    user.ParentUserId,
		"has_password":      hasPassword,
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    responseData,
	})
	return
}

// 计算用户权限的辅助函数
func calculateUserPermissions(userRole int) map[string]interface{} {
	permissions := map[string]interface{}{}

	// 根据用户角色计算权限
	if userRole == common.RoleRootUser {
		// 超级管理员不需要边栏设置功能
		permissions["sidebar_settings"] = false
		permissions["sidebar_modules"] = map[string]interface{}{}
	} else if userRole == common.RoleAdminUser {
		// 管理员可以设置边栏，但不包含系统设置功能
		permissions["sidebar_settings"] = true
		permissions["sidebar_modules"] = map[string]interface{}{
			"admin": map[string]interface{}{
				"setting": false, // 管理员不能访问系统设置
			},
		}
	} else {
		// 普通用户只能设置个人功能，不包含管理员区域
		permissions["sidebar_settings"] = true
		permissions["sidebar_modules"] = map[string]interface{}{
			"admin": false, // 普通用户不能访问管理员区域
		}
	}

	return permissions
}

// 根据用户角色生成默认的边栏配置
func generateDefaultSidebarConfig(userRole int) string {
	defaultConfig := map[string]interface{}{}

	// 聊天区域 - 所有用户都可以访问
	defaultConfig["chat"] = map[string]interface{}{
		"enabled":    true,
		"playground": true,
		"chat":       true,
	}

	// 控制台区域 - 所有用户都可以访问
	defaultConfig["console"] = map[string]interface{}{
		"enabled":    true,
		"detail":     true,
		"token":      true,
		"log":        true,
		"midjourney": true,
		"task":       true,
	}

	// 个人中心区域 - 所有用户都可以访问
	defaultConfig["personal"] = map[string]interface{}{
		"enabled":  true,
		"topup":    true,
		"personal": true,
	}

	// 管理员区域 - 根据角色决定
	if userRole == common.RoleAdminUser {
		// 管理员可以访问管理员区域，但不能访问系统设置
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    false, // 管理员不能访问系统设置
		}
	} else if userRole == common.RoleRootUser {
		// 超级管理员可以访问所有功能
		defaultConfig["admin"] = map[string]interface{}{
			"enabled":    true,
			"channel":    true,
			"models":     true,
			"redemption": true,
			"user":       true,
			"setting":    true,
		}
	}
	// 普通用户不包含admin区域

	// 转换为JSON字符串
	configBytes, err := json.Marshal(defaultConfig)
	if err != nil {
		common.SysLog("生成默认边栏配置失败: " + err.Error())
		return ""
	}

	return string(configBytes)
}

func GetUserModels(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		id = c.GetInt("id")
	}
	user, err := model.GetUserCache(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	// 计费主体的分组：企业子账号用主账号的令牌调用，实际能访问哪些分组由主账号
	// 决定（middleware/auth.go 校验的是 token.UserId 的分组）。这里若按子账号
	// 自己的分组过滤，会给出一份「看得到却调不了」或「调得了却看不到」的模型列表。
	billingGroup := model.GetBillingUserGroup(user)
	usableGroups := service.GetUserUsableGroups(billingGroup)
	requested := strings.TrimSpace(c.Query("group"))

	// 收集目标分组列表
	var targetGroups []string
	switch requested {
	case "":
		for g := range usableGroups {
			targetGroups = append(targetGroups, g)
		}
	case "auto":
		targetGroups = service.GetUserAutoGroup(billingGroup)
	default:
		if _, ok := usableGroups[requested]; !ok {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": fmt.Sprintf("无权访问分组 %s", requested),
			})
			return
		}
		targetGroups = []string{requested}
	}

	// 一次查询跨全部目标分组,按展示优先级降序 —— 而不是按分组逐个查再去重追加。
	// 后者的结果是「按分组分块」的:组间顺序由循环决定,全局优先级会被打散。自动分组
	// (targetGroups 有多个)与不传 group(取用户全部可用分组)两条路径都会踩到。
	models := model.GetGroupsEnabledModelsOrdered(targetGroups)
	// 可见性裁剪（§6bis）：令牌页与操练场的模型下拉都读这个接口，用户档看不到的
	// 模型不该出现在这里——否则会配出一个「选得了却调不通」的令牌白名单。
	models = model.FilterModelsByVisibility(models, billingGroup)
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    models,
	})
	return
}

func UpdateUser(c *gin.Context) {
	var updatedUser model.User
	err := json.NewDecoder(c.Request.Body).Decode(&updatedUser)
	if err != nil || updatedUser.Id == 0 {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if updatedUser.Password == "" {
		updatedUser.Password = "$I_LOVE_U" // make Validator happy :)
	}
	if err := common.Validate.Struct(&updatedUser); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}
	originUser, err := model.GetUserById(updatedUser.Id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= originUser.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return
	}
	if myRole <= updatedUser.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserCannotCreateHigherLevel)
		return
	}
	if updatedUser.Password == "$I_LOVE_U" {
		updatedUser.Password = "" // rollback to what it should be
	}
	updatePassword := updatedUser.Password != ""
	if err := updatedUser.Edit(updatePassword); err != nil {
		common.ApiError(c, err)
		return
	}
	if updatePassword && updatedUser.Id == c.GetInt("id") {
		refreshCurrentSessionVersion(c, updatedUser.Id)
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func AdminClearUserBinding(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	bindingType := strings.ToLower(strings.TrimSpace(c.Param("binding_type")))
	if bindingType == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	user, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}

	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionSameLevel)
		return
	}

	if err := user.ClearBinding(bindingType); err != nil {
		common.ApiError(c, err)
		return
	}

	model.RecordLog(user.Id, model.LogTypeManage, fmt.Sprintf("admin cleared %s binding for user %s", bindingType, user.Username))

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "success",
	})
}

func UpdateSelf(c *gin.Context) {
	var requestData map[string]interface{}
	err := json.NewDecoder(c.Request.Body).Decode(&requestData)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	// 检查是否是用户设置更新请求 (sidebar_modules 或 language)
	if sidebarModules, sidebarExists := requestData["sidebar_modules"]; sidebarExists {
		userId := c.GetInt("id")
		user, err := model.GetUserById(userId, false)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		// 只改 sidebar_modules，其余字段（通知配置等）原样保留
		if err := user.MutateSetting(func(currentSetting *dto.UserSetting) {
			if sidebarModulesStr, ok := sidebarModules.(string); ok {
				currentSetting.SidebarModules = sidebarModulesStr
			}
		}); err != nil {
			common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
			return
		}

		common.ApiSuccessI18n(c, i18n.MsgUpdateSuccess, nil)
		return
	}

	// 检查是否是语言偏好更新请求
	if language, langExists := requestData["language"]; langExists {
		userId := c.GetInt("id")
		user, err := model.GetUserById(userId, false)
		if err != nil {
			common.ApiError(c, err)
			return
		}

		// 只改 language，其余字段（通知配置等）原样保留
		if err := user.MutateSetting(func(currentSetting *dto.UserSetting) {
			if langStr, ok := language.(string); ok {
				currentSetting.Language = langStr
			}
		}); err != nil {
			common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
			return
		}

		common.ApiSuccessI18n(c, i18n.MsgUpdateSuccess, nil)
		return
	}

	// 原有的用户信息更新逻辑
	var user model.User
	requestDataBytes, err := json.Marshal(requestData)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	err = json.Unmarshal(requestDataBytes, &user)
	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	if user.Password == "" {
		user.Password = "$I_LOVE_U" // make Validator happy :)
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidInput)
		return
	}

	cleanUser := model.User{
		Id:          c.GetInt("id"),
		Username:    user.Username,
		Password:    user.Password,
		DisplayName: user.DisplayName,
	}
	if user.Password == "$I_LOVE_U" {
		user.Password = "" // rollback to what it should be
		cleanUser.Password = ""
	}
	updatePassword, err := checkUpdatePassword(user.OriginalPassword, user.Password, cleanUser.Id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if updatePassword {
		// 首次设置密码等于新增登录方式，没有原密码可校验，需要先确认身份。
		hasPassword, err := model.UserHasPassword(cleanUser.Id)
		if err != nil {
			common.ApiError(c, err)
			return
		}
		if !hasPassword && !middleware.RequireIdentityVerification(c, cleanUser.Id) {
			return
		}
	}
	if err := cleanUser.Update(updatePassword); err != nil {
		common.ApiError(c, err)
		return
	}
	if updatePassword {
		refreshCurrentSessionVersion(c, cleanUser.Id)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func checkUpdatePassword(originalPassword string, newPassword string, userId int) (updatePassword bool, err error) {
	var currentUser *model.User
	currentUser, err = model.GetUserById(userId, true)
	if err != nil {
		return
	}

	// 密码不为空,需要验证原密码
	// 支持第一次账号绑定时原密码为空的情况
	if !common.ValidatePasswordAndHash(originalPassword, currentUser.Password) && currentUser.Password != "" {
		err = fmt.Errorf("原密码错误")
		return
	}
	if newPassword == "" {
		return
	}
	updatePassword = true
	return
}

func DeleteUser(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, err)
		return
	}
	originUser, err := model.GetUserById(id, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= originUser.Role {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return
	}
	err = model.HardDeleteUserById(id)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
		})
		return
	}
}

func DeleteSelf(c *gin.Context) {
	id := c.GetInt("id")
	user, _ := model.GetUserById(id, false)

	if user.Role == common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserCannotDeleteRootUser)
		return
	}

	err := model.DeleteUserById(id)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

func CreateUser(c *gin.Context) {
	var user model.User
	err := json.NewDecoder(c.Request.Body).Decode(&user)
	user.Username = strings.TrimSpace(user.Username)
	if err != nil || user.Username == "" || user.Password == "" {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	if err := common.Validate.Struct(&user); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUserInputInvalid, map[string]any{"Error": err.Error()})
		return
	}
	if user.DisplayName == "" {
		user.DisplayName = user.Username
	}
	myRole := c.GetInt("role")
	if user.Role >= myRole {
		common.ApiErrorI18n(c, i18n.MsgUserCannotCreateHigherLevel)
		return
	}
	// Even for admin users, we cannot fully trust them!
	cleanUser := model.User{
		Username:    user.Username,
		Password:    user.Password,
		DisplayName: user.DisplayName,
		Role:        user.Role, // 保持管理员设置的角色
	}
	if err := cleanUser.Insert(0); err != nil {
		common.ApiError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

type ManageRequest struct {
	Id     int    `json:"id"`
	Action string `json:"action"`
	Value  int    `json:"value"`
	Mode   string `json:"mode"`

	// 以下字段服务于 action=fund_op（资金操作），旧的 add_quota/add_points 不使用。
	Op      string `json:"op"`       // prepay | gift | credit_grant | ar_settle
	CashFen int64  `json:"cash_fen"` // 实收人民币（分），仅 prepay / ar_settle 必填且 > 0
	Ref     string `json:"ref"`      // 凭证号 / 合同号 / 授信协议号 / 回款凭证
	Remark  string `json:"remark"`   // 备注；gift 用作赠送事由

	// 积分有效期（决策 7：管理员发放的有效期**必选**，不给默认值）。
	// 适用 fund_op/gift、add_points/add、add_points/override（仅调高时）。
	PointsExpireMode string `json:"points_expire_mode"` // never | days | date
	PointsExpireDays int    `json:"points_expire_days"` // mode=days，1~3650
	PointsExpireDate string `json:"points_expire_date"` // mode=date，YYYY-MM-DD
}

// resolvePointsExpiresAt 把管理端选择的有效期换算成绝对到期时刻（Unix 秒，0 = 永不过期）。
//
// 到期时刻一律由**服务端**按北京时间计算，不信任浏览器时区。
// mode 缺失或非法直接报错：漏设就变成永久有效，而这个字段存在的意义正是逼运营显式决定。
func resolvePointsExpiresAt(req ManageRequest) (int64, error) {
	switch strings.TrimSpace(req.PointsExpireMode) {
	case "never":
		return 0, nil
	case "days":
		if req.PointsExpireDays < 1 || req.PointsExpireDays > operation_setting.MaxPointsExpireDays {
			return 0, fmt.Errorf("有效期需在 1~%d 天之间；永久有效请选择「永不过期」", operation_setting.MaxPointsExpireDays)
		}
		return model.ExpireAtDays(common.GetTimestamp(), req.PointsExpireDays), nil
	case "date":
		return model.ExpireAtDate(req.PointsExpireDate)
	default:
		return 0, errors.New("请选择积分有效期")
	}
}

// ManageUser Only admin user can do this
func ManageUser(c *gin.Context) {
	var req ManageRequest
	err := json.NewDecoder(c.Request.Body).Decode(&req)

	if err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}
	user := model.User{
		Id: req.Id,
	}
	// Fill attributes
	// 查询错误不能忽略：查不到时 user.Id 仍是请求里的 id，会通过下面的 Id==0 检查，
	// 对一个不存在的用户写下流水与积分批次。id<=0 时 Where(&user) 没有条件，
	// 会取到表里第一个用户，同样必须拦住。
	if req.Id <= 0 || model.DB.Unscoped().Where(&user).First(&user).Error != nil {
		common.ApiErrorI18n(c, i18n.MsgUserNotExists)
		return
	}
	myRole := c.GetInt("role")
	if myRole <= user.Role && myRole != common.RoleRootUser {
		common.ApiErrorI18n(c, i18n.MsgUserNoPermissionHigherLevel)
		return
	}
	switch req.Action {
	case "disable":
		user.Status = common.UserStatusDisabled
		if user.Role == common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserCannotDisableRootUser)
			return
		}
	case "enable":
		user.Status = common.UserStatusEnabled
	case "delete":
		if user.Role == common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserCannotDeleteRootUser)
			return
		}
		if err := user.Delete(); err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"message": err.Error(),
			})
			return
		}
		// 删除用户后，强制清理 Redis 中所有该用户令牌的缓存，
		// 避免已缓存的令牌在 TTL 过期前仍能通过 TokenAuth 校验。
		if err := model.InvalidateUserTokensCache(user.Id); err != nil {
			common.SysLog(fmt.Sprintf("failed to invalidate tokens cache for user %d: %s", user.Id, err.Error()))
		}
	case "promote":
		// 子账户是「隶属企业的只读视图」，恒为普通用户。提成管理员会绕过 SubAccountForbidden
		// 却仍带 parent_user_id，造成可充值/建 key 但数据按子账户口径的矛盾态，故直接禁止。
		if user.ParentUserId > 0 {
			common.ApiErrorMsg(c, "子账户不支持角色变更")
			return
		}
		if myRole != common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserAdminCannotPromote)
			return
		}
		if user.Role >= common.RoleAdminUser {
			common.ApiErrorI18n(c, i18n.MsgUserAlreadyAdmin)
			return
		}
		user.Role = common.RoleAdminUser
	case "demote":
		if user.ParentUserId > 0 {
			common.ApiErrorMsg(c, "子账户不支持角色变更")
			return
		}
		if user.Role == common.RoleRootUser {
			common.ApiErrorI18n(c, i18n.MsgUserCannotDemoteRootUser)
			return
		}
		if user.Role == common.RoleCommonUser {
			common.ApiErrorI18n(c, i18n.MsgUserAlreadyCommon)
			return
		}
		user.Role = common.RoleCommonUser
	case "fund_op":
		// 资金操作：四个语义明确的动作，每个都落一条 fund_entries 流水。
		// 旧的 add_quota / add_points 保留（web/default 仍在调用），但它们不说明
		// 资金性质，流水只能记为 kind=adjust 供报表单列做异常监控。
		handleFundOperation(c, &user, req)
		return
	case "add_quota":
		adminName := c.GetString("username")
		adminId := c.GetInt("id")
		adminInfo := map[string]interface{}{
			"admin_id":       adminId,
			"admin_username": adminName,
		}
		switch req.Mode {
		case "add":
			if req.Value <= 0 {
				common.ApiErrorI18n(c, i18n.MsgUserQuotaChangeZero)
				return
			}
			if err := model.IncreaseUserQuota(user.Id, req.Value, true); err != nil {
				common.ApiError(c, err)
				return
			}
			recordAdjustEntry(user.Id, adminId, model.FundAccountCash, int64(req.Value), "add_quota/add")
			model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员增加用户额度 %s", logger.LogQuotaShort(req.Value)), adminInfo)
		case "subtract":
			if req.Value <= 0 {
				common.ApiErrorI18n(c, i18n.MsgUserQuotaChangeZero)
				return
			}
			if err := model.DecreaseUserQuota(user.Id, req.Value, true); err != nil {
				common.ApiError(c, err)
				return
			}
			recordAdjustEntry(user.Id, adminId, model.FundAccountCash, -int64(req.Value), "add_quota/subtract")
			model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员减少用户额度 %s", logger.LogQuotaShort(req.Value)), adminInfo)
		case "override":
			oldQuota := user.Quota
			if err := model.DB.Model(&model.User{}).Where("id = ?", user.Id).Update("quota", req.Value).Error; err != nil {
				common.ApiError(c, err)
				return
			}
			// 覆盖式改余额是账本黑洞：差额是收了钱还是送的无从判定。流水按差额记，
			// 至少让自洽校验能平、让报表看得见这笔性质不明的变动。
			recordAdjustEntry(user.Id, adminId, model.FundAccountCash, int64(req.Value-oldQuota), "add_quota/override")
			model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员覆盖用户额度从 %s 为 %s", logger.LogQuotaShort(oldQuota), logger.LogQuotaShort(req.Value)), adminInfo)
		default:
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
		})
		return
	case "add_points":
		// 镜像 add_quota：req.Value 为 quota unit（前端已把积分数换算），日志展示积分数
		adminName := c.GetString("username")
		adminId := c.GetInt("id")
		adminInfo := map[string]interface{}{
			"admin_id":       adminId,
			"admin_username": adminName,
		}
		switch req.Mode {
		case "add":
			if req.Value <= 0 {
				common.ApiErrorI18n(c, i18n.MsgUserQuotaChangeZero)
				return
			}
			expiresAt, expErr := resolvePointsExpiresAt(req)
			if expErr != nil {
				common.ApiErrorMsg(c, expErr.Error())
				return
			}
			refId := model.NewAdminOpRefId()
			if _, err := model.GrantPoints(model.PointsGrant{
				UserId:    user.Id,
				Quota:     int64(req.Value),
				Source:    model.FundSourceAdminAdjust,
				RefId:     refId,
				ExpiresAt: expiresAt,
				Fund: model.FundEntry{
					Kind: model.FundKindAdjust, Source: model.FundSourceAdminAdjust,
					RefType: model.FundRefAdminOp, RefId: refId,
					OperatorId: adminId, Remark: "add_points/add",
				},
			}); err != nil {
				common.ApiError(c, err)
				return
			}
			model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员增加用户积分 %d", common.QuotaToPoints(req.Value))+
					model.PointsExpiryLogSuffix(expiresAt), adminInfo)
		case "subtract":
			if req.Value <= 0 {
				common.ApiErrorI18n(c, i18n.MsgUserQuotaChangeZero)
				return
			}
			// 记 applied 而非 req.Value：DecreaseUserPoints 会把扣减量钳到当前余额，
			// 扣 1000 而用户只有 300 时实扣 300。流水必须等于实际余额变化，否则
			// 每日自洽校验会不平。
			applied, err := model.DecreaseUserPoints(user.Id, req.Value, true)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			recordAdjustEntry(user.Id, adminId, model.FundAccountPoints, -int64(applied), "add_points/subtract")
			// 日志同样报 applied：报请求值会和流水、和实际余额三者对不上。
			// 钳位时额外标注请求值——只说「减少 300」运营会困惑「我明明填了 1000」，
			// 而余额不足这件事他需要知道。
			subtractMsg := fmt.Sprintf("管理员减少用户积分 %d", common.QuotaToPoints(applied))
			if applied < req.Value {
				subtractMsg += fmt.Sprintf("（请求 %d，余额不足已钳位）", common.QuotaToPoints(req.Value))
			}
			model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage, subtractMsg, adminInfo)
		case "override":
			// 目标值必须非负：余额为负会破坏分摊算法依赖的「余额 ≥ 0」前提
			//（旧实现只靠前端限制最小值 0）。
			if req.Value < 0 {
				common.ApiErrorMsg(c, "积分余额不能为负")
				return
			}
			// 只有调高需要有效期（决策 7 说的是「发放」）；调低只是收回积分，
			// 前端在调低时也不显示该选项，所以这里不强制。
			expiresAt := int64(0)
			expiryProvided := strings.TrimSpace(req.PointsExpireMode) != ""
			if expiryProvided {
				resolved, expErr := resolvePointsExpiresAt(req)
				if expErr != nil {
					common.ApiErrorMsg(c, expErr.Error())
					return
				}
				expiresAt = resolved
			}
			refId := model.NewAdminOpRefId()
			oldPoints := user.PointsBalance
			// 差额在事务内按加锁后的余额计算，消除「读旧余额 → 覆盖」与并发扣费的竞态；
			// 调高会建批次，调低只减余额（归属惰性完成）。
			diff, err := model.SetUserPointsBalance(user.Id, int64(req.Value), common.GetTimestamp(), model.PointsGrant{
				Source:    model.FundSourceAdminAdjust,
				RefId:     refId,
				ExpiresAt: expiresAt,
				Fund: model.FundEntry{
					Kind: model.FundKindAdjust, Source: model.FundSourceAdminAdjust,
					RefType: model.FundRefAdminOp, RefId: refId,
					OperatorId: adminId, Remark: "add_points/override",
				},
			}, expiryProvided)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			model.RecordLogWithAdminInfo(user.Id, model.LogTypeManage,
				fmt.Sprintf("管理员覆盖用户积分从 %d 为 %d（差额 %d）",
					common.QuotaToPoints(oldPoints), common.QuotaToPoints(req.Value), common.QuotaToPoints(int(diff))), adminInfo)
		default:
			common.ApiErrorI18n(c, i18n.MsgInvalidParams)
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"message": "",
		})
		return
	}

	if err := user.Update(false); err != nil {
		common.ApiError(c, err)
		return
	}
	// 禁用 / 角色调整后，强制失效用户缓存与其全部令牌缓存，
	// 避免在 Redis TTL 过期前仍使用旧状态（尤其是禁用后仍可发起请求的问题）。
	// InvalidateUserCache 会让下一次 GetUserCache 从数据库重新加载，
	// InvalidateUserTokensCache 则确保令牌侧的缓存也同步刷新。
	if req.Action == "disable" || req.Action == "promote" || req.Action == "demote" {
		if err := model.InvalidateUserCache(user.Id); err != nil {
			common.SysLog(fmt.Sprintf("failed to invalidate user cache for user %d: %s", user.Id, err.Error()))
		}
		if err := model.InvalidateUserTokensCache(user.Id); err != nil {
			common.SysLog(fmt.Sprintf("failed to invalidate tokens cache for user %d: %s", user.Id, err.Error()))
		}
	}
	// 封禁期间 status 已会阻止访问；同时递增 session_version 防止解封后旧 cookie 复活。
	if req.Action == "disable" {
		if err := model.IncrementUserSessionVersion(user.Id); err != nil {
			common.SysLog(fmt.Sprintf("failed to increment session_version for disabled user %d: %s", user.Id, err.Error()))
		}
	}
	clearUser := model.User{
		Role:   user.Role,
		Status: user.Status,
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    clearUser,
	})
	return
}

type emailBindRequest struct {
	Email string `json:"email"`
	Code  string `json:"code"`
}

func EmailBind(c *gin.Context) {
	if _, ok := requireBindingUser(c); !ok {
		return
	}
	var req emailBindRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiError(c, errors.New("invalid request body"))
		return
	}
	email := req.Email
	code := req.Code
	if !common.VerifyCodeWithKey(email, code, common.EmailVerificationPurpose) {
		common.ApiErrorI18n(c, i18n.MsgUserVerificationCodeError)
		return
	}
	// no need to check if this email already taken, because we have used verification code to check it
	if !bindSessionUserColumn(c, "email", email) {
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
	})
	return
}

type topUpRequest struct {
	Key string `json:"key"`
}

var topUpLocks sync.Map
var topUpCreateLock sync.Mutex

type topUpTryLock struct {
	ch chan struct{}
}

func newTopUpTryLock() *topUpTryLock {
	return &topUpTryLock{ch: make(chan struct{}, 1)}
}

func (l *topUpTryLock) TryLock() bool {
	select {
	case l.ch <- struct{}{}:
		return true
	default:
		return false
	}
}

func (l *topUpTryLock) Unlock() {
	select {
	case <-l.ch:
	default:
	}
}

func getTopUpLock(userID int) *topUpTryLock {
	if v, ok := topUpLocks.Load(userID); ok {
		return v.(*topUpTryLock)
	}
	topUpCreateLock.Lock()
	defer topUpCreateLock.Unlock()
	if v, ok := topUpLocks.Load(userID); ok {
		return v.(*topUpTryLock)
	}
	l := newTopUpTryLock()
	topUpLocks.Store(userID, l)
	return l
}

func TopUp(c *gin.Context) {
	id := c.GetInt("id")
	lock := getTopUpLock(id)
	if !lock.TryLock() {
		common.ApiErrorI18n(c, i18n.MsgUserTopUpProcessing)
		return
	}
	defer lock.Unlock()
	req := topUpRequest{}
	err := c.ShouldBindJSON(&req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	quota, rewardType, err := model.Redeem(req.Key, id)
	if err != nil {
		if errors.Is(err, model.ErrRedeemFailed) {
			common.ApiErrorI18n(c, i18n.MsgRedeemFailed)
			return
		}
		common.ApiError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "",
		"data":    quota,
		// 积分码与额度码前端展示/本地余额更新不同；data 维持面值(quota unit)不变以兼容旧客户端
		"reward_type": rewardType,
	})
}

type UpdateUserSettingRequest struct {
	QuotaWarningType                 string  `json:"notify_type"`
	QuotaWarningThreshold            float64 `json:"quota_warning_threshold"`
	QuotaRemindEnabled               *bool   `json:"quota_remind_enabled,omitempty"`
	WebhookUrl                       string  `json:"webhook_url,omitempty"`
	WebhookSecret                    *string `json:"webhook_secret,omitempty"`
	NotificationEmail                string  `json:"notification_email,omitempty"`
	BarkUrl                          string  `json:"bark_url,omitempty"`
	GotifyUrl                        string  `json:"gotify_url,omitempty"`
	GotifyToken                      string  `json:"gotify_token,omitempty"`
	GotifyPriority                   int     `json:"gotify_priority,omitempty"`
	UpstreamModelUpdateNotifyEnabled *bool   `json:"upstream_model_update_notify_enabled,omitempty"`
}

func UpdateUserSetting(c *gin.Context) {
	var req UpdateUserSettingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorI18n(c, i18n.MsgInvalidParams)
		return
	}

	// 验证预警类型
	if req.QuotaWarningType != dto.NotifyTypeEmail && req.QuotaWarningType != dto.NotifyTypeWebhook && req.QuotaWarningType != dto.NotifyTypeBark && req.QuotaWarningType != dto.NotifyTypeGotify {
		common.ApiErrorI18n(c, i18n.MsgSettingInvalidType)
		return
	}

	// 验证预警阈值
	if req.QuotaWarningThreshold <= 0 {
		common.ApiErrorI18n(c, i18n.MsgQuotaThresholdGtZero)
		return
	}

	// 如果是webhook类型,验证webhook地址
	if req.QuotaWarningType == dto.NotifyTypeWebhook {
		if req.WebhookUrl == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingWebhookEmpty)
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.WebhookUrl); err != nil {
			common.ApiErrorI18n(c, i18n.MsgSettingWebhookInvalid)
			return
		}
	}

	// 如果是邮件类型，验证邮箱地址
	if req.QuotaWarningType == dto.NotifyTypeEmail && req.NotificationEmail != "" {
		// 验证邮箱格式
		if !strings.Contains(req.NotificationEmail, "@") {
			common.ApiErrorI18n(c, i18n.MsgSettingEmailInvalid)
			return
		}
	}

	// 如果是Bark类型，验证Bark URL
	if req.QuotaWarningType == dto.NotifyTypeBark {
		if req.BarkUrl == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingBarkUrlEmpty)
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.BarkUrl); err != nil {
			common.ApiErrorI18n(c, i18n.MsgSettingBarkUrlInvalid)
			return
		}
		// 检查是否是HTTP或HTTPS
		if !strings.HasPrefix(req.BarkUrl, "https://") && !strings.HasPrefix(req.BarkUrl, "http://") {
			common.ApiErrorI18n(c, i18n.MsgSettingUrlMustHttp)
			return
		}
	}

	// 如果是Gotify类型，验证Gotify URL和Token
	if req.QuotaWarningType == dto.NotifyTypeGotify {
		if req.GotifyUrl == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingGotifyUrlEmpty)
			return
		}
		if req.GotifyToken == "" {
			common.ApiErrorI18n(c, i18n.MsgSettingGotifyTokenEmpty)
			return
		}
		// 验证URL格式
		if _, err := url.ParseRequestURI(req.GotifyUrl); err != nil {
			common.ApiErrorI18n(c, i18n.MsgSettingGotifyUrlInvalid)
			return
		}
		// 检查是否是HTTP或HTTPS
		if !strings.HasPrefix(req.GotifyUrl, "https://") && !strings.HasPrefix(req.GotifyUrl, "http://") {
			common.ApiErrorI18n(c, i18n.MsgSettingUrlMustHttp)
			return
		}
	}

	userId := c.GetInt("id")
	user, err := model.GetUserById(userId, true)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	existingSettings := user.GetSetting()
	upstreamModelUpdateNotifyEnabled := existingSettings.UpstreamModelUpdateNotifyEnabled
	if user.Role >= common.RoleAdminUser && req.UpstreamModelUpdateNotifyEnabled != nil {
		upstreamModelUpdateNotifyEnabled = *req.UpstreamModelUpdateNotifyEnabled
	}

	// 企业子账户不是计费主体：它用主账户的令牌消费，额度提醒（以及整条额度判定）
	// 都按主账户的设置走，子账户自己这条开关没有意义，不支持设置。只在调用方
	// 真的提交了这个字段时拒绝——前端对子账户不渲染该开关，其余字段照常可存。
	if req.QuotaRemindEnabled != nil && user.ParentUserId > 0 {
		common.ApiErrorMsg(c, "企业子账户不参与计费，额度提醒沿用主账户设置，不支持单独设置")
		return
	}

	// 只覆盖本次提交的通知字段。走 MutateSetting 是为了保住本接口不认识的
	// sidebar_modules / billing_preference / language——历史上这里从零值整体
	// 覆盖，用户保存一次通知配置就把那三项清掉了。
	if err := user.MutateSetting(func(settings *dto.UserSetting) {
		settings.NotifyType = req.QuotaWarningType
		settings.QuotaWarningThreshold = req.QuotaWarningThreshold
		settings.UpstreamModelUpdateNotifyEnabled = upstreamModelUpdateNotifyEnabled
		if req.QuotaRemindEnabled != nil {
			settings.QuotaRemindEnabled = *req.QuotaRemindEnabled
		}

		// 如果是webhook类型,添加webhook相关设置
		if req.QuotaWarningType == dto.NotifyTypeWebhook {
			settings.WebhookUrl = req.WebhookUrl
			// 指针为 nil = 调用方没传（不回显密钥的客户端），沿用原值；
			// 显式传空串 = 用户清空。不能用 `!= ""` 判断，那会让密钥永远清不掉。
			if req.WebhookSecret != nil {
				settings.WebhookSecret = *req.WebhookSecret
			}
		}

		// 邮件类型的邮箱字段以本次提交为准：留空表示改用账号绑定的邮箱，
		// 所以不能再加 `!= ""` 的守卫，否则空值永远清不掉。
		if req.QuotaWarningType == dto.NotifyTypeEmail {
			settings.NotificationEmail = req.NotificationEmail
		}

		// 如果是Bark类型，添加Bark URL到设置中
		if req.QuotaWarningType == dto.NotifyTypeBark {
			settings.BarkUrl = req.BarkUrl
		}

		// 如果是Gotify类型，添加Gotify配置到设置中
		if req.QuotaWarningType == dto.NotifyTypeGotify {
			settings.GotifyUrl = req.GotifyUrl
			settings.GotifyToken = req.GotifyToken
			// Gotify优先级范围0-10，超出范围则使用默认值5
			if req.GotifyPriority < 0 || req.GotifyPriority > 10 {
				settings.GotifyPriority = 5
			} else {
				settings.GotifyPriority = req.GotifyPriority
			}
		}
	}); err != nil {
		common.ApiErrorI18n(c, i18n.MsgUpdateFailed)
		return
	}

	common.ApiSuccessI18n(c, i18n.MsgSettingSaved, nil)
}
