package router

import (
	"net/http"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	"github.com/gin-gonic/gin"
)

// maxBytesBody 在读 body 之前用 MaxBytesReader 限死请求体大小——HMAC 验签会把整个
// body 读进内存算哈希，不限制的话一个无上限 POST 就能把节点内存打爆。
func maxBytesBody(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

// SetArkAssetRouter 火山兼容素材 Action 接口（规格 §11.1）。
// 必须在 SetWebRouter 之前注册：POST / 落进 static.Serve + NoRoute 就成了 SPA 兜底。
// GET / 等页面路由行为不变——这里只注册 POST。
func SetArkAssetRouter(router *gin.Engine) {
	auth := middleware.ArkAssetAuth()
	// 与 /api 组同一套全局限流（每 IP 滑动窗口，Redis/进程内自适应）。
	rl := middleware.GlobalAPIRateLimit()
	// Action/Version 的形状校验在鉴权之前：缺参是协议形状问题（400），
	// 不该被鉴权失败（401）掩盖——客户端首先要知道自己打错了形状。
	router.POST("/", controller.ArkAssetActionShapeCheck(), maxBytesBody(1<<20), rl, auth, controller.ArkAssetAction)
	router.POST("/ark-asset/", controller.ArkAssetActionShapeCheck(), maxBytesBody(1<<20), rl, auth, controller.ArkAssetAction)
	// 上传整包上限 = MAX_REQUEST_BODY_MB：与网页上传路由同一口径，HMAC 验签读 body 也受此限。
	router.POST("/ark-asset/upload", maxBytesBody(uploadBodyLimitBytes()), rl, auth, controller.ArkAssetUpload)
}

// uploadBodyLimitBytes 上传路由的整包上限，与 MAX_REQUEST_BODY_MB 同口径。
func uploadBodyLimitBytes() int64 {
	mb := constant.MaxRequestBodyMB
	if mb < 1 {
		mb = 1
	}
	return int64(mb) << 20
}
