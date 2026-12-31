package router

import (
	"testing"

	"github.com/gin-gonic/gin"
)

// /api/channel、/api/group 各自被拆成了两个中间件不同的分组
// （管理员可读的共享接口 vs 仅超管的管理接口），/api/user 也分成了多个同前缀分组。gin 的路由树对同前缀下静态段与
// 通配段混用会在注册期直接 panic，这里兜住启动即崩，并锁住拆分后没有漏注册路由。
// 注意：本测试只覆盖“路由存在”，不覆盖挂的是 AdminAuth 还是 RootAuth。
func TestSetApiRouterRegistersSplitGroups(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	SetApiRouter(engine)

	registered := map[string]bool{}
	for _, r := range engine.Routes() {
		registered[r.Method+" "+r.Path] = true
	}

	for _, route := range []string{
		"GET /api/channel/",
		"POST /api/channel/",
		"GET /api/channel/search",
		"PUT /api/channel/",
		"DELETE /api/channel/:id",
		"GET /api/group/",
		"GET /api/group/overview",
		"GET /api/group/models",
		"GET /api/group/references",
		"POST /api/group/resolve",
		"GET /api/boss-dashboard/overview",
		"GET /api/platform/overview",
		"GET /api/platform/overview/keys",
		"POST /api/platform/overview/keys",
		"DELETE /api/platform/overview/keys/:id",
		"GET /api/boss-dashboard/config",
		"PUT /api/boss-dashboard/config",
		"GET /api/boss-dashboard/chart-config",
		"PUT /api/boss-dashboard/chart-config",
		"POST /api/boss-dashboard/silicon/ingest",
		"GET /api/boss-dashboard/volcano/accounts",
		"POST /api/boss-dashboard/volcano/accounts",
		"PUT /api/boss-dashboard/volcano/accounts/:id",
		"DELETE /api/boss-dashboard/volcano/accounts/:id",
		"POST /api/boss-dashboard/volcano/accounts/:id/sync",
		"POST /api/boss-dashboard/volcano/sync",
		"GET /api/user/",
		"GET /api/user/search",
		"GET /api/user/:id",
		"GET /api/user/topup",
		"POST /api/user/manage",
		"DELETE /api/user/:id",
		"DELETE /api/user/:id/2fa",
		"GET /api/user/2fa/stats",
		"GET /api/user/kyc/admin",
		"GET /api/user/feedback/admin/assistant",
		"GET /api/user/feedback/admin/assistant/:id",
		"POST /api/assistant/feedback",
		"OPTIONS /api/assistant/feedback",
		"GET /api/playground_admin/options",
		"PUT /api/playground_admin/option",
		"GET /api/playground_admin/model_availability",
		"GET /api/subscription/admin/plans",
		"GET /api/points/admin/options",
		"PUT /api/points/admin/options",
		"GET /api/points/admin/registration-rewards",
		"PUT /api/points/admin/registration-rewards",
	} {
		if !registered[route] {
			t.Errorf("route not registered: %s", route)
		}
	}
}
