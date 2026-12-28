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

//go:build !desktop

package handler

import (
	"errors"

	"ragflow/internal/common"
	"ragflow/internal/service/billing"

	"github.com/gin-gonic/gin"
)

// BetaAuthMiddleware resolves a user token, API token, or beta API token
// from the Authorization header and sets the user on the gin.Context.
//
// Here "beta API token" means the secondary token stored in the legacy
// api_token.beta column (used for share links and embedded bots), not an
// unstable or beta-stage feature. It is kept distinct from ResolveAPIToken
// (which checks api_token.token) to preserve server compatibility with
// Python's AUTH_BETA semantics.
//
// A beta endpoint also accepts user and regular API tokens. Order of
// precedence:
//
//  1. User token             → ResolveAccessToken
//  2. API token              → ResolveAPIToken
//  3. Beta API token         → ResolveBetaAPIToken
//  4. Fall through           → code 102 "Authorization is not valid!"
//
// The user-token branch accepts either a raw token or a Bearer token.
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
			// Any auth failure on beta endpoints returns a business error, not an HTTP 401.
			common.RespondError(c, common.CodeDataError, "Authorization is not valid!")
			c.Abort()
			return
		}
		if identity, code, err := h.userService.ResolveAccessToken(ctx, auth); err == nil && code == common.CodeSuccess {
			setAuthIdentity(c, identity)
			c.Next()
			return
		}
		// Then try a regular API token (non-beta public bot flow).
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
		// Fall back to beta API token (public bot access).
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
		// Reject unresolved credentials with a business error rather than HTTP 401.
		common.RespondError(c, common.CodeDataError, "Authorization is not valid!")
		c.Abort()
	}
}
