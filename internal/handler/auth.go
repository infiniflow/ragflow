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

package handler

import (
	"context"
	"errors"
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/service"
	"ragflow/internal/service/billing"
	"strings"

	"github.com/gin-gonic/gin"
)

// AuthHandler auth handler
type AuthHandler struct {
	userService userTokenResolver
}

// ResolveMCPUser applies the same API-key and user-token resolution used by
// the public MCP route, for the standalone native MCP transport. Beta tokens
// are rejected: they are embedded in share links and must not grant the full
// identity that MCP tools act with.
func (h *AuthHandler) ResolveMCPUser(ctx context.Context, authorization string) (*entity.User, error) {
	if authorization == "" {
		return nil, fmt.Errorf("missing authorization header")
	}
	if identity, code, err := h.userService.ResolveAccessToken(ctx, authorization); err == nil && code == common.CodeSuccess {
		return identity.User, nil
	}
	if identity, code, err := h.userService.ResolveAPIToken(ctx, authorization); err == nil && code == common.CodeSuccess {
		if allowed, err := billing.Get().APIAuthAllowed(ctx, identity.TenantID); !allowed {
			if err == nil {
				err = errors.New("access is not allowed")
			}
			return nil, err
		}
		return identity.User, nil
	}
	return nil, fmt.Errorf("invalid authorization")
}

// userTokenResolver is the subset of UserService the auth
// middleware actually depends on. We keep it as a small interface
// so the test suite can swap in a stub without spinning up the
// full UserService (which requires a live Redis + token signing key).
type userTokenResolver interface {
	ResolveAccessToken(ctx context.Context, authorization string) (*service.AuthIdentity, common.ErrorCode, error)
	ResolveAPIToken(ctx context.Context, token string) (*service.AuthIdentity, common.ErrorCode, error)
	ResolveBetaAPIToken(ctx context.Context, token string) (*service.AuthIdentity, common.ErrorCode, error)
}

// NewAuthHandler create auth handler
func NewAuthHandler() *AuthHandler {
	return &AuthHandler{
		userService: service.NewUserService(),
	}
}

// BetaAuthMiddleware is defined per build target: beta_auth_default.go on
// server (strict token resolution) and beta_auth_desktop.go on desktop (local
// loopback owner fallback for browser previews that carry no valid session
// token).
//
// Naming note: "Beta" is historical, not a beta build quality label or a
// desktop/server build tag. It refers to the legacy api_token.beta column
// (originally Python's AUTH_BETA credential type), which holds the share-link /
// embedded-bot token rather than a session JWT. Routes sit behind this
// middleware (document preview, thumbnails, images, searchbot endpoints) when
// they must be reachable by share/embedded pages carrying that beta token as
// well as by logged-in users; see router.go's apiBetaAuth group.

// AuthMiddleware authenticates API requests and rejects system admins from
// using the tenant API surface.

func setAuthIdentity(c *gin.Context, identity *service.AuthIdentity) {
	c.Set("user", identity.User)
	c.Set("user_id", identity.User.ID)
	c.Set("tenant_id", identity.TenantID)
	ctx := permission.WithIdentity(c.Request.Context(), identity.User.ID, identity.TenantID)
	if identity.APIToken != nil && identity.APIToken.DialogID != nil {
		if dialogID := strings.TrimSpace(*identity.APIToken.DialogID); dialogID != "" {
			source := ""
			if identity.APIToken.Source != nil {
				source = strings.TrimSpace(*identity.APIToken.Source)
			}
			ctx = permission.WithTokenScope(ctx, permission.TokenScope{
				ResourceID: dialogID,
				Source:     source,
			})
			c.Set("agent_id", dialogID)
		}
	}
	c.Request = c.Request.WithContext(permission.WithRequestCache(ctx))
}

func boundTokenAllowsResource(c *gin.Context, kind permission.ResourceKind, resourceID string) bool {
	if scope, ok := permission.TokenScopeFromContext(c.Request.Context()); ok {
		return scope.AllowsResource(kind, resourceID)
	}
	if boundID := strings.TrimSpace(c.GetString("agent_id")); boundID != "" {
		return resourceID != "" && boundID == resourceID
	}
	return true
}
