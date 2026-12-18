package middleware

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-contrib/sessions"
	"github.com/gin-gonic/gin"
)

// ModelTestNavigationAuth is the auth middleware for the browser navigation
// entry to the external model-test site. Browser page navigation cannot set
// the New-Api-User header required by UserAuth, so a missing header is
// filled from the signed new-api session before running the normal auth
// checks (including the fresh database role/status check).
func ModelTestNavigationAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Header.Get("New-Api-User") == "" {
			session := sessions.Default(c)
			if id := session.Get("id"); id != nil {
				c.Request.Header.Set("New-Api-User", fmt.Sprint(id))
			}
		}
		authHelper(c, common.RoleCommonUser)
	}
}
