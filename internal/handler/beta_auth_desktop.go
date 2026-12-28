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

	"ragflow/internal/common"
	"ragflow/internal/service/billing"

	"github.com/gin-gonic/gin"
)

// BetaAuthMiddleware on desktop serves local previews, thumbnails and images as
// well as SDK bot traffic. ("Beta" is the legacy name for the share-link /
// api_token.beta token column, which is why document preview and image routes
// live in this middleware group alongside bot routes — see auth.go.) Valid explicit tokens keep their exact server-side
// identity; when the request carries no token or a stale browser token from a
// previous server session (common on <img>/preview requests and during dev on a
// shared localhost origin) a verified loopback peer acts as the local desktop
// owner instead of failing with 102 "Authorization is not valid!".
func (h *AuthHandler) BetaAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		auth := c.GetHeader("Authorization")
		if auth == "" {
			if cookie, err := c.Cookie(oauthAuthCookie); err == nil {
				auth = cookie
			}
		}
		if auth == "" {
			// Some preview/download URLs carry the token in the query string.
			auth = c.Query("auth")
		}

		if auth != "" {
			if identity, code, err := h.userService.ResolveAccessToken(ctx, auth); err == nil && code == common.CodeSuccess {
				setAuthIdentity(c, identity)
				c.Next()
				return
			}
			if identity, code, err := h.userService.ResolveAPIToken(ctx, auth); err == nil && code == common.CodeSuccess {
				if allowed, err := billing.Get().APIAuthAllowed(ctx, identity.TenantID); !allowed {
					if err == nil {
						err = errors.New("access is not allowed")
					}
					common.RespondError(c, common.CodeForbidden, err.Error())
					c.Abort()
					return
				}
				setAuthIdentity(c, identity)
				c.Set("auth_via_api_token", true)
				c.Next()
				return
			}
			if identity, code, err := h.userService.ResolveBetaAPIToken(ctx, auth); err == nil && code == common.CodeSuccess {
				if allowed, err := billing.Get().APIAuthAllowed(ctx, identity.TenantID); !allowed {
					if err == nil {
						err = errors.New("access is not allowed")
					}
					common.RespondError(c, common.CodeForbidden, err.Error())
					c.Abort()
					return
				}
				setAuthIdentity(c, identity)
				c.Set("auth_via_beta_token", true)
				markPublicExecution(c)
				if identity.APIToken != nil && identity.APIToken.DialogID != nil {
					c.Set("agent_id", *identity.APIToken.DialogID)
				}
				c.Next()
				return
			}
		}

		if isLoopbackDesktopPeer(c) {
			h.finishLocalDesktopOwner(c)
			return
		}

		common.RespondError(c, common.CodeDataError, "Authorization is not valid!")
		c.Abort()
	}
}
