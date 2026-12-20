package middleware

import (
	"crypto/subtle"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// BossDashboardSyncTokenHeader 是外部硅基同步器调用入库接口时携带的共享密钥。
// 这个密钥只允许写硅基每日快照，不能读取看板或修改其他配置，权限刻意做窄。
const BossDashboardSyncTokenHeader = "X-Boss-Dashboard-Sync-Token"

func BossDashboardSyncAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		expected := strings.TrimSpace(os.Getenv("BOSS_DASHBOARD_SYNC_TOKEN"))
		if expected == "" {
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"success": false,
				"message": "Boss 看板同步未启用：未设置 BOSS_DASHBOARD_SYNC_TOKEN",
			})
			c.Abort()
			return
		}
		actual := strings.TrimSpace(c.GetHeader(BossDashboardSyncTokenHeader))
		if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "无效的 Boss 看板同步凭据",
			})
			c.Abort()
			return
		}
		c.Next()
	}
}
