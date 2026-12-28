//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

//go:build desktop

package handler

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/server/local"
	"ragflow/internal/service"
	"ragflow/internal/service/billing"
)

// AuthMiddleware on desktop accepts an explicit Authorization token when one
// is supplied (for local API clients), and otherwise runs as the single local
// workspace owner because desktop has no login page.
func (h *AuthHandler) AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		token := c.GetHeader("Authorization")
		if token == "" {
			if dao.DB == nil {
				common.Respond(c, http.StatusUnauthorized, 401, nil, "Missing Authorization header")
				c.Abort()
				return
			}
			identity, err := service.EnsureDesktopLocalIdentity(ctx)
			if err != nil {
				common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, fmt.Sprintf("local desktop identity: %v", err))
				c.Abort()
				return
			}
			setAuthIdentity(c, identity)
			c.Set("email", identity.User.Email)
			c.Set("auth_via_api_token", false)
			c.Next()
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
