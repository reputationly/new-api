package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/oauth"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/gin-contrib/sessions"
	"github.com/gin-contrib/sessions/cookie"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/pquerna/otp/totp"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	identityPassword = "password123"
	identityProvider = "identity-test"
)

// identityOAuthProvider 返回固定的第三方身份；FillUserByProviderID 查 users.github_id。
type identityOAuthProvider struct{ providerUserID string }

func (p *identityOAuthProvider) GetName() string { return "Identity Test" }
func (p *identityOAuthProvider) IsEnabled() bool { return true }
func (p *identityOAuthProvider) ExchangeToken(context.Context, string, *gin.Context) (*oauth.OAuthToken, error) {
	return &oauth.OAuthToken{AccessToken: "token"}, nil
}
func (p *identityOAuthProvider) GetUserInfo(context.Context, *oauth.OAuthToken) (*oauth.OAuthUser, error) {
	return &oauth.OAuthUser{ProviderUserID: p.providerUserID}, nil
}
func (p *identityOAuthProvider) IsUserIDTaken(id string) bool {
	return model.DB.Where("github_id = ?", id).First(&model.User{}).RowsAffected == 1
}
func (p *identityOAuthProvider) FillUserByProviderID(user *model.User, id string) error {
	return model.DB.Where("github_id = ?", id).First(user).Error
}
func (p *identityOAuthProvider) SetProviderUserID(user *model.User, id string) { user.GitHubId = id }
func (p *identityOAuthProvider) GetProviderPrefix() string                     { return "identity_" }

type identityEnv struct {
	t      *testing.T
	engine *gin.Engine
}

// identityClient 模拟一个浏览器：保存最新的会话 cookie。
type identityClient struct {
	env    *identityEnv
	userID int
	cookie *http.Cookie
}

func newIdentityEnv(t *testing.T) *identityEnv {
	t.Helper()
	gin.SetMode(gin.TestMode)
	require.NoError(t, i18n.Init())
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=shared"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.Log{}, &model.TwoFA{}, &model.TwoFABackupCode{},
		&model.PasskeyCredential{}, &model.Channel{}, &model.Token{}))
	sqlDB, err := db.DB()
	require.NoError(t, err)

	prevDB, prevLogDB, prevRedis, prevLimit := model.DB, model.LOG_DB, common.RedisEnabled, common.CriticalRateLimitEnable
	prevSQLite, prevWeChat, prevTelegram := common.UsingSQLite, common.WeChatAuthEnabled, common.TelegramOAuthEnabled
	prevLogin, passkey := common.PasswordLoginEnabled, config.GlobalConfig.Get("passkey").(*system_setting.PasskeySettings)
	prevPasskey := *passkey
	model.DB, model.LOG_DB, common.RedisEnabled, common.CriticalRateLimitEnable = db, db, false, false
	common.UsingSQLite, common.WeChatAuthEnabled, common.TelegramOAuthEnabled = true, true, true
	common.PasswordLoginEnabled, passkey.Enabled, passkey.AllowInsecureOrigin = true, true, true
	oauth.Register(identityProvider, &identityOAuthProvider{providerUserID: "oauth-user"})
	t.Cleanup(func() {
		oauth.Unregister(identityProvider)
		model.DB, model.LOG_DB, common.RedisEnabled, common.CriticalRateLimitEnable = prevDB, prevLogDB, prevRedis, prevLimit
		common.UsingSQLite, common.WeChatAuthEnabled, common.TelegramOAuthEnabled = prevSQLite, prevWeChat, prevTelegram
		common.PasswordLoginEnabled, *passkey = prevLogin, prevPasskey
		_ = sqlDB.Close()
	})

	engine := gin.New()
	engine.Use(sessions.Sessions("session", cookie.NewStore([]byte("identity-test-secret"))))
	// 改写当前会话，用来构造“验证 / 登录发生在 N 秒前”的 cookie。
	engine.POST("/test/session", func(c *gin.Context) {
		var values map[string]*int64
		require.NoError(t, common.DecodeJson(c.Request.Body, &values))
		session := sessions.Default(c)
		for key, value := range values {
			if value == nil {
				session.Delete(key)
			} else {
				session.Set(key, *value)
			}
		}
		require.NoError(t, session.Save())
	})
	SetApiRouter(engine)
	return &identityEnv{t: t, engine: engine}
}

func (e *identityEnv) createUser(user model.User, withPassword bool) *model.User {
	e.t.Helper()
	if withPassword {
		hash, err := common.Password2Hash(identityPassword)
		require.NoError(e.t, err)
		user.Password = hash
	}
	user.Status, user.AffCode = common.UserStatusEnabled, "aff-"+user.Username
	if user.Role == 0 {
		user.Role = common.RoleCommonUser
	}
	require.NoError(e.t, model.DB.Create(&user).Error)
	return &user
}

func (cl *identityClient) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("New-Api-User", strconv.Itoa(cl.userID))
	if cl.cookie != nil {
		req.AddCookie(cl.cookie)
	}
	rec := httptest.NewRecorder()
	cl.env.engine.ServeHTTP(rec, req)
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == "session" {
			cl.cookie = ck
		}
	}
	return rec
}

func (cl *identityClient) ok(method, path, body string) map[string]any {
	cl.env.t.Helper()
	rec := cl.do(method, path, body)
	var resp struct {
		Success bool           `json:"success"`
		Data    map[string]any `json:"data"`
	}
	require.Equal(cl.env.t, http.StatusOK, rec.Code, rec.Body.String())
	_ = common.Unmarshal(rec.Body.Bytes(), &resp)
	require.Contains(cl.env.t, rec.Body.String(), `"success":true`)
	return resp.Data
}

func (e *identityEnv) passwordLogin(user *model.User) *identityClient {
	e.t.Helper()
	cl := &identityClient{env: e, userID: user.Id}
	cl.ok(http.MethodPost, "/api/user/login", `{"username":"`+user.Username+`","password":"`+identityPassword+`"}`)
	return cl
}

// oauthCallback 走完整的 state → 回调流程；未登录时是登录，已登录时是绑定。
func (cl *identityClient) oauthCallback() *httptest.ResponseRecorder {
	cl.env.t.Helper()
	var resp struct {
		Data string `json:"data"`
	}
	require.NoError(cl.env.t, common.Unmarshal(cl.do(http.MethodGet, "/api/oauth/state", "").Body.Bytes(), &resp))
	return cl.do(http.MethodGet, "/api/oauth/"+identityProvider+"?code=c&state="+resp.Data, "")
}

func (cl *identityClient) requireDenied(rec *httptest.ResponseRecorder, method string) {
	cl.env.t.Helper()
	var resp struct {
		Success bool   `json:"success"`
		Code    string `json:"code"`
		Data    struct {
			Methods []string `json:"methods"`
		} `json:"data"`
	}
	require.Equal(cl.env.t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.NoError(cl.env.t, common.Unmarshal(rec.Body.Bytes(), &resp))
	require.False(cl.env.t, resp.Success)
	require.Equal(cl.env.t, "VERIFICATION_REQUIRED", resp.Code)
	require.Contains(cl.env.t, resp.Data.Methods, method)
}

var identityProtectedOps = []struct{ name, method, path, body string }{
	{"绑定邮箱", http.MethodPost, "/api/oauth/email/bind", `{"email":"other@example.com","code":"123456"}`},
	{"绑定微信", http.MethodPost, "/api/oauth/wechat/bind", `{"code":"x"}`},
	{"绑定 Telegram", http.MethodGet, "/api/oauth/telegram/bind?id=1&hash=x", ""},
	{"注册 Passkey 开始", http.MethodPost, "/api/user/passkey/register/begin", ""},
	{"注册 Passkey 完成", http.MethodPost, "/api/user/passkey/register/finish", "{}"},
	{"设置两步验证", http.MethodPost, "/api/user/2fa/setup", ""},
	{"重置访问令牌", http.MethodGet, "/api/user/token", ""},
	{"注销账号", http.MethodDelete, "/api/user/self", ""},
}

func registerBindCode() {
	common.RegisterVerificationCodeWithKey("other@example.com", "123456", common.EmailVerificationPurpose)
}

func TestIdentityVerificationPasswordUser(t *testing.T) {
	env := newIdentityEnv(t)
	user := env.createUser(model.User{Username: "pw-user", Email: "own@example.com"}, true)
	registerBindCode()
	cl := env.passwordLogin(user)

	for _, op := range identityProtectedOps {
		t.Run(op.name, func(t *testing.T) {
			cl.requireDenied(cl.do(op.method, op.path, op.body), "password")
		})
	}
	cl.requireDenied(cl.oauthCallback(), "password")
	var current model.User
	require.NoError(t, model.DB.First(&current, user.Id).Error, "被拒绝的注销不能删除账号")
	require.Equal(t, "own@example.com", current.Email)
	require.Empty(t, current.GitHubId)

	require.Contains(t, cl.do(http.MethodPost, "/api/verify", `{"method":"password","password":"wrong"}`).Body.String(), `"success":false`)
	cl.requireDenied(cl.do(http.MethodGet, "/api/user/token", ""), "password")

	// 修改已有密码仍由原密码保护，不需要额外确认。
	cl.ok(http.MethodPut, "/api/user/self", `{"username":"pw-user","original_password":"password123","password":"password123"}`)

	cl.ok(http.MethodPost, "/api/verify", `{"method":"password","password":"password123"}`)
	require.Equal(t, true, cl.ok(http.MethodGet, "/api/verify", "")["verified"])
	cl.ok(http.MethodPost, "/api/oauth/email/bind", identityProtectedOps[0].body)
	require.Contains(t, cl.oauthCallback().Body.String(), `"action":"bind"`)
	cl.ok(http.MethodGet, "/api/user/token", "")
	cl.ok(http.MethodPost, "/api/user/passkey/register/begin", "")

	cl.do(http.MethodPost, "/test/session", `{"secure_verified_at":`+strconv.FormatInt(time.Now().Unix()-301, 10)+`}`)
	cl.requireDenied(cl.do(http.MethodGet, "/api/user/token", ""), "password")
}

func TestIdentityVerificationOAuthOnlyUser(t *testing.T) {
	env := newIdentityEnv(t)
	user := env.createUser(model.User{Username: "oauth-user", GitHubId: "oauth-user"}, false)
	registerBindCode()
	login := func() *identityClient {
		cl := &identityClient{env: env, userID: user.Id}
		require.Contains(t, cl.oauthCallback().Body.String(), `"success":true`)
		return cl
	}
	firstPassword := `{"username":"oauth-user","password":"password123"}`
	expired := strconv.FormatInt(time.Now().Unix()-301, 10)

	for name, session := range map[string]string{
		"登录已超过 5 分钟": `{"auth_at":` + expired + `}`,
		"升级前的旧会话":    `{"auth_at":null,"login_at":null}`,
	} {
		t.Run(name, func(t *testing.T) {
			cl := login()
			cl.do(http.MethodPost, "/test/session", session)
			for _, op := range identityProtectedOps {
				cl.requireDenied(cl.do(op.method, op.path, op.body), "relogin")
			}
			cl.requireDenied(cl.do(http.MethodPut, "/api/user/self", firstPassword), "relogin")
			// 没有密码的账号不能靠空密码通过验证。
			require.Contains(t, cl.do(http.MethodPost, "/api/verify", `{"method":"password","password":""}`).Body.String(), `"success":false`)
			hasPassword, err := model.UserHasPassword(user.Id)
			require.NoError(t, err)
			require.False(t, hasPassword)
		})
	}

	cl := login()
	cl.ok(http.MethodPost, "/api/oauth/email/bind", identityProtectedOps[0].body)
	cl.ok(http.MethodPut, "/api/user/self", firstPassword)
	// 有了密码之后就必须用密码确认，不能继续依赖刚才的登录。
	cl.requireDenied(cl.do(http.MethodGet, "/api/user/token", ""), "password")
}

func TestIdentityVerificationStrongFactorCannotBeDowngraded(t *testing.T) {
	env := newIdentityEnv(t)
	user := env.createUser(model.User{Username: "2fa-user", Role: common.RoleRootUser}, true)
	cl := env.passwordLogin(user)
	cl.ok(http.MethodPost, "/api/verify", `{"method":"password","password":"password123"}`)
	require.Equal(t, http.StatusForbidden, cl.do(http.MethodPost, "/api/channel/1/key", "{}").Code,
		"密码验证不能用于查看渠道密钥")

	key, err := common.GenerateTOTPSecret(user.Username)
	require.NoError(t, err)
	require.NoError(t, model.DB.Create(&model.TwoFA{UserId: user.Id, Secret: key.Secret(), IsEnabled: true}).Error)
	cl.requireDenied(cl.do(http.MethodGet, "/api/user/token", ""), "2fa")
	require.Contains(t, cl.do(http.MethodPost, "/api/verify", `{"method":"password","password":"password123"}`).Body.String(), `"success":false`)
	cl.requireDenied(cl.do(http.MethodGet, "/api/user/token", ""), "2fa")

	code, err := totp.GenerateCode(key.Secret(), time.Now())
	require.NoError(t, err)
	cl.ok(http.MethodPost, "/api/verify", `{"method":"2fa","code":"`+code+`"}`)
	cl.ok(http.MethodGet, "/api/user/token", "")
	require.NotEqual(t, http.StatusForbidden, cl.do(http.MethodPost, "/api/channel/1/key", "{}").Code)
}

func TestIdentityVerificationPasskeyUserNeedsPasskey(t *testing.T) {
	env := newIdentityEnv(t)
	user := env.createUser(model.User{Username: "pk-user"}, true)
	require.NoError(t, model.DB.Create(&model.PasskeyCredential{UserID: user.Id, CredentialID: "cid", PublicKey: "pk"}).Error)
	cl := env.passwordLogin(user)
	require.Contains(t, cl.do(http.MethodPost, "/api/verify", `{"method":"password","password":"password123"}`).Body.String(), `"success":false`)
	// 更换 Passkey 也是新增登录方式。
	cl.requireDenied(cl.do(http.MethodPost, "/api/user/passkey/register/begin", ""), "passkey")
}

func TestIdentityVerificationProtectsAPITokenOperations(t *testing.T) {
	env := newIdentityEnv(t)
	user := env.createUser(model.User{Username: "token-user"}, true)
	cl := env.passwordLogin(user)

	readKeyPath := ""
	// 密钥路径依赖创建出来的令牌 ID，先验证创建和批量接口。
	for _, op := range []struct{ name, method, path, body string }{
		{"创建 API 令牌", http.MethodPost, "/api/token/", `{"name":"issued","unlimited_quota":true}`},
		{"批量读取 API 令牌密钥", http.MethodPost, "/api/token/batch/keys", `{"ids":[1]}`},
	} {
		t.Run("未验证-"+op.name, func(t *testing.T) {
			cl.requireDenied(cl.do(op.method, op.path, op.body), "password")
		})
	}
	var count int64
	require.NoError(t, model.DB.Model(&model.Token{}).Where("user_id = ?", user.Id).Count(&count).Error)
	require.Zero(t, count, "未验证时不能写入 API 令牌")

	cl.ok(http.MethodPost, "/api/verify", `{"method":"password","password":"password123"}`)
	cl.ok(http.MethodPost, "/api/token/", `{"name":"issued","unlimited_quota":true}`)
	var token model.Token
	require.NoError(t, model.DB.Where("user_id = ? AND name = ?", user.Id, "issued").First(&token).Error)
	readKeyPath = "/api/token/" + strconv.Itoa(token.Id) + "/key"

	keyData := cl.ok(http.MethodPost, readKeyPath, "")
	require.Equal(t, token.GetFullKey(), keyData["key"])
	// 批量接口的查询依赖完整数据库初始化，这里用空 ids 验证已通过身份中间件并到达控制器。
	batchRec := cl.do(http.MethodPost, "/api/token/batch/keys", `{"ids":[]}`)
	require.Equal(t, http.StatusOK, batchRec.Code)
	require.Contains(t, batchRec.Body.String(), `"success":false`)
	require.NotContains(t, batchRec.Body.String(), `VERIFICATION_REQUIRED`)

	cl.do(http.MethodPost, "/test/session", `{"secure_verified_at":`+strconv.FormatInt(time.Now().Unix()-301, 10)+`}`)
	for _, op := range []struct{ name, method, path, body string }{
		{"读取 API 令牌密钥", http.MethodPost, readKeyPath, ""},
		{"批量读取 API 令牌密钥", http.MethodPost, "/api/token/batch/keys", `{"ids":[` + strconv.Itoa(token.Id) + `]}`},
	} {
		t.Run("验证过期-"+op.name, func(t *testing.T) {
			cl.requireDenied(cl.do(op.method, op.path, op.body), "password")
		})
	}
}

func TestIdentityVerificationSubAccountCannotBind(t *testing.T) {
	env := newIdentityEnv(t)
	user := env.createUser(model.User{Username: "sub-user", ParentUserId: 999}, true)
	registerBindCode()
	cl := env.passwordLogin(user)
	cl.ok(http.MethodPost, "/api/verify", `{"method":"password","password":"password123"}`)
	for _, op := range identityProtectedOps {
		require.Equal(t, http.StatusForbidden, cl.do(op.method, op.path, op.body).Code, op.name)
	}
	require.Equal(t, http.StatusForbidden, cl.oauthCallback().Code)
	var current model.User
	require.NoError(t, model.DB.First(&current, user.Id).Error)
	require.Empty(t, current.Email)
	require.Empty(t, current.GitHubId)
}

func TestIdentityVerificationDoesNotCarryAcrossAccounts(t *testing.T) {
	env := newIdentityEnv(t)
	first := env.createUser(model.User{Username: "first-user"}, true)
	second := env.createUser(model.User{Username: "second-user"}, true)
	cl := env.passwordLogin(first)
	cl.ok(http.MethodPost, "/api/verify", `{"method":"password","password":"password123"}`)
	cl.userID = second.Id
	cl.ok(http.MethodPost, "/api/user/login", `{"username":"second-user","password":"password123"}`)
	cl.requireDenied(cl.do(http.MethodGet, "/api/user/token", ""), "password")
}

func TestIdentityVerificationFailsClosedOnDatabaseError(t *testing.T) {
	env := newIdentityEnv(t)
	cl := env.passwordLogin(env.createUser(model.User{Username: "db-user"}, true))
	cl.ok(http.MethodPost, "/api/verify", `{"method":"password","password":"password123"}`)
	require.NoError(t, model.DB.Migrator().DropTable(&model.TwoFA{}))
	require.Equal(t, http.StatusInternalServerError, cl.do(http.MethodGet, "/api/user/token", "").Code)
}
