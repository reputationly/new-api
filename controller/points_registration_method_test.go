package controller

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestOAuthRegisterMethod_StableKeys(t *testing.T) {
	generic := oauth.NewGenericOAuthProvider(&model.CustomOAuthProvider{Id: 12, Slug: "mutable-slug"})
	require.Equal(t, "custom:12", oauthRegisterMethod("mutable-slug", generic),
		"custom provider 必须用稳定 id 而不是可变 slug")
	for name, want := range map[string]string{
		"github":  operation_setting.RegisterMethodGitHub,
		"discord": operation_setting.RegisterMethodDiscord,
		"oidc":    operation_setting.RegisterMethodOIDC,
		"linuxdo": operation_setting.RegisterMethodLinuxDO,
	} {
		require.Equal(t, want, oauthRegisterMethod(name, &oidcHandlerTestProvider{}))
	}
	require.Empty(t, oauthRegisterMethod("unknown-provider", &oidcHandlerTestProvider{}))
}

func TestRegisterPasswordPath_SetsMethodAndAppliesMethodReward(t *testing.T) {
	setupPointsAdminAPIDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.PointsLot{}, &model.FundEntry{}))
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{
		"enabled":          "true",
		"register_rewards": `[{"method":"password","enabled":true,"points":50,"expire_days":7}]`,
	})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	origEmailVerification := common.EmailVerificationEnabled
	common.EmailVerificationEnabled = false
	t.Cleanup(func() { common.EmailVerificationEnabled = origEmailVerification })
	origQuotaForNewUser := common.QuotaForNewUser
	common.QuotaForNewUser = 0
	t.Cleanup(func() { common.QuotaForNewUser = origQuotaForNewUser })

	rec := callRegister(t, `{"username":"method_pw_user","password":"password123"}`)
	require.Contains(t, rec.Body.String(), `"success":true`, rec.Body.String())

	var user model.User
	require.NoError(t, model.DB.Where("username = ?", "method_pw_user").First(&user).Error)
	require.Equal(t, common.PointsToQuota(50), user.PointsBalance,
		"password 注册路径必须按 password 方式的规则发放")

	var lot model.PointsLot
	require.NoError(t, model.DB.Where("user_id = ? AND source = ?", user.Id, model.FundSourceRegister).First(&lot).Error)
	require.EqualValues(t, common.PointsToQuota(50), lot.Amount)
	require.NotZero(t, lot.ExpiresAt, "规则配置了 7 天有效期")
}

func TestFindOrCreateOAuthUser_CustomProviderSetsStableMethod(t *testing.T) {
	db := setupPointsAdminAPIDB(t)
	snapshotPointsAdminConfig(t, "points_setting", map[string]string{
		"enabled":          "false",
		"register_rewards": "[]",
	})
	backupPointsAdminGlobalFlags(t)
	common.RegisterEnabled = true
	origQuotaForNewUser := common.QuotaForNewUser
	common.QuotaForNewUser = 0
	t.Cleanup(func() { common.QuotaForNewUser = origQuotaForNewUser })

	providerConfig := &model.CustomOAuthProvider{
		Id:       12,
		Name:     "江城模镜",
		Slug:     "mutable-slug",
		Enabled:  true,
		ClientId: "cid",
	}
	require.NoError(t, db.Create(providerConfig).Error)
	generic := oauth.NewGenericOAuthProvider(providerConfig)

	engine := gin.New()
	engine.Use(sessions.Sessions("registration-method-test", cookie.NewStore([]byte("test-secret"))))
	var created *model.User
	var handlerErr error
	engine.GET("/register", func(c *gin.Context) {
		created, handlerErr = findOrCreateOAuthUser(c, generic, "mutable-slug", &oauth.OAuthUser{
			ProviderUserID: "subject-1",
			Username:       "custom_oauth_user",
			DisplayName:    "Custom User",
		}, sessions.Default(c))
	})
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/register", nil))
	require.NoError(t, handlerErr)
	require.NotNil(t, created)
	require.Equal(t, "custom:12", created.RegistrationMethod,
		"共享 OAuth 回调必须按稳定 provider id 记录注册方式")

	var binding model.UserOAuthBinding
	require.NoError(t, db.Where("user_id = ? AND provider_id = ?", created.Id, 12).First(&binding).Error)
}
