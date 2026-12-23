package middleware

import (
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// PlatformOverviewAuth 接受两种凭证：
//  1. 平台概览专用只读 Key（po_ 前缀）：只在本路由生效，不需要 New-Api-User；
//  2. 管理员会话 / 管理员系统访问令牌：保持升级前的管理端用法，继续走 AdminAuth。
//
// 只读 Key 永远不会被当作管理员凭证传给其他路由，因为其它路由仍使用 AdminAuth /
// RootAuth，而它们只认 Users.access_token / 管理员会话。
func PlatformOverviewAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		rawKey := platformOverviewBearerToken(c.GetHeader("Authorization"))
		if strings.HasPrefix(rawKey, model.PlatformOverviewAPIKeyPrefix) {
			valid, err := model.ValidatePlatformOverviewAPIKey(rawKey)
			if err != nil {
				c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{
					"success": false,
					"message": "只读 Key 校验失败",
				})
				return
			}
			if !valid {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
					"success": false,
					"message": "无效、已过期或已吊销的平台概览只读 Key",
				})
				return
			}
			c.Next()
			return
		}
		AdminAuth()(c)
	}
}

func platformOverviewBearerToken(authorization string) string {
	authorization = strings.TrimSpace(authorization)
	if len(authorization) >= 7 && strings.EqualFold(authorization[:7], "bearer ") {
		return strings.TrimSpace(authorization[7:])
	}
	return authorization
}
