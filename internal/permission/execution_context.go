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

package permission

import (
	"context"
	"strings"
)

type publicExecutionContextKey struct{}
type tokenScopeContextKey struct{}

// TokenScope identifies the single shared integration (chatbot dialog, agent
// canvas, or search app) that a bound API or beta token is permitted to access.
// An empty ResourceID denotes an unbound token.
type TokenScope struct {
	ResourceID string
	Source     string
}

// WithTokenScope attaches a bound token resource scope to ctx.
// Empty scopes leave ctx unchanged.
func WithTokenScope(ctx context.Context, scope TokenScope) context.Context {
	scope.ResourceID = strings.TrimSpace(scope.ResourceID)
	scope.Source = strings.TrimSpace(scope.Source)
	if scope.ResourceID == "" {
		return ctx
	}
	return context.WithValue(ctx, tokenScopeContextKey{}, scope)
}

// TokenScopeFromContext returns the bound token scope attached to ctx, if any.
func TokenScopeFromContext(ctx context.Context) (TokenScope, bool) {
	if ctx == nil {
		return TokenScope{}, false
	}
	scope, ok := ctx.Value(tokenScopeContextKey{}).(TokenScope)
	if !ok || scope.ResourceID == "" {
		return TokenScope{}, false
	}
	return scope, true
}

// AllowsSource reports whether the scope's source binding (when set) permits
// accessing a resource of kind.
func (s TokenScope) AllowsSource(kind ResourceKind) bool {
	switch strings.ToLower(strings.TrimSpace(s.Source)) {
	case "":
		return true
	case "dialog", "chat":
		return kind == ResourceKindChat
	case "agent":
		return kind == ResourceKindCanvas
	case "search":
		return kind == ResourceKindSearchApp
	default:
		return false
	}
}

// AllowsResource reports whether this bound token scope permits accessing the
// named resource. Unbound scopes (empty ResourceID) do not restrict access.
func (s TokenScope) AllowsResource(kind ResourceKind, id string) bool {
	if s.ResourceID == "" {
		return true
	}
	return id != "" && id == s.ResourceID && s.AllowsSource(kind)
}

// WithPublicExecution marks delegated or public execution independently of identity.
func WithPublicExecution(ctx context.Context) context.Context {
	return context.WithValue(ctx, publicExecutionContextKey{}, true)
}

// IsPublicExecution reports whether the caller represents an external consumer.
func IsPublicExecution(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	public, _ := ctx.Value(publicExecutionContextKey{}).(bool)
	return public
}
