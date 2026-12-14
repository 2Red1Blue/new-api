package middleware

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// IPBlacklist runs before the dashboard, API, relay and plugin routers.
func IPBlacklist() gin.HandlerFunc {
	return func(c *gin.Context) {
		if model.IPBlocked(c.ClientIP()) {
			DenyBlockedIP(c)
			return
		}
		c.Next()
	}
}

func DenyBlockedIP(c *gin.Context) {
	c.Abort()
	c.Header("Cache-Control", "no-store")
	common.ApiErrorStatus(c, http.StatusForbidden, common.NewMessage("Access denied for this IP address."), gin.H{"code": "IP_BLOCKED"})
}
