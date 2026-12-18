package controller

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	modelTestTokenIssuer       = "new-api"
	modelTestTokenAudience     = "model-service-test"
	modelTestTokenLifetime     = 120 * time.Second
	modelTestSecretMinByteSize = 32
)

// StartModelTest hands a short-lived, audience-scoped identity token to the
// model-test site. The test site exchanges it for its own session cookie.
func StartModelTest(c *gin.Context) {
	siteURL := strings.TrimRight(common.GetEnvOrDefaultString("MST_TEST_SITE_URL", ""), "/")
	secret := common.GetEnvOrDefaultString("MST_SSO_SECRET", "")
	if siteURL == "" || len(secret) < modelTestSecretMinByteSize {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"message": "模型测试登录尚未配置MST_TEST_SITE_URL或MST_SSO_SECRET",
		})
		return
	}

	site, err := url.Parse(siteURL)
	if err != nil || site.IsAbs() == false || site.Host == "" ||
		(site.Scheme != "http" && site.Scheme != "https") {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"message": "MST_TEST_SITE_URL 配置不是有效的 HTTP(S) 地址",
		})
		return
	}

	userID := c.GetInt("id")
	role := c.GetInt("role")
	if userID <= 0 {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false,
			"message": "未登录或用户信息无效",
		})
		return
	}

	token, err := signModelTestToken(
		strconv.Itoa(userID),
		role,
		common.UserStatusEnabled,
		secret,
		time.Now(),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"message": "无法生成模型测试登录票据",
		})
		return
	}

	callback, err := url.Parse(siteURL + "/api/auth/callback")
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"success": false,
			"message": "MST_TEST_SITE_URL 配置无效",
		})
		return
	}
	query := callback.Query()
	query.Set("token", token)
	if c.Query("embed") == "1" {
		query.Set("embed", "1")
	}
	callback.RawQuery = query.Encode()
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, callback.String())
}

func signModelTestToken(subject string, role, status int, secret string, now time.Time) (string, error) {
	claims := jwt.MapClaims{
		"iss":    modelTestTokenIssuer,
		"aud":    modelTestTokenAudience,
		"sub":    subject,
		"role":   role,
		"status": status,
		"iat":    now.Unix(),
		"exp":    now.Add(modelTestTokenLifetime).Unix(),
		"jti":    uuid.NewString(),
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(secret))
}
