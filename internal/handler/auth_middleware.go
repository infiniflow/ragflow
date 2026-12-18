//go:build !desktop

package handler

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/server/local"
	"ragflow/internal/service/billing"
)

func (h *AuthHandler) AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		token := c.GetHeader("Authorization")
		if token == "" {
			common.Respond(c, http.StatusUnauthorized, 401, nil, "Missing Authorization header")
			c.Abort()
			return
		}

		authViaAPIToken := false

		identity, code, err := h.userService.ResolveAccessToken(ctx, token)
		if err != nil {
			identity, code, err = h.userService.ResolveAPIToken(ctx, token)
			if err != nil {
				common.Respond(c, http.StatusUnauthorized, code, nil, "Invalid access token")
				c.Abort()
				return
			}
			authViaAPIToken = true
		}

		if authViaAPIToken {
			if allowed, err := billing.Get().APIAuthAllowed(ctx, identity.TenantID); !allowed {
				if err == nil {
					err = errors.New("access is not allowed")
				}
				common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, err.Error())
				c.Abort()
				return
			}
		}

		if identity.User.IsSuperuser != nil && *identity.User.IsSuperuser {
			common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, "Super user shouldn't access the URL")
			c.Abort()
			return
		}

		if !local.IsAdminAvailable() {
			adminStatus := local.GetAdminStatus()
			errMsg := fmt.Sprintf("server error: %s", adminStatus.Reason)
			common.Warn(errMsg)
			common.Respond(c, http.StatusServiceUnavailable, common.CodeUnauthorized, nil, errMsg)
			c.Abort()
			return
		}

		setAuthIdentity(c, identity)
		c.Set("email", identity.User.Email)
		c.Set("auth_via_api_token", authViaAPIToken)
		c.Next()
	}
}
