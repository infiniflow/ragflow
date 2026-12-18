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
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
	"ragflow/internal/service"
)

func TestStandaloneMCPIdentityAndRevocation(t *testing.T) {
	for _, mode := range []string{"self-host", "host"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			revoked := false
			lastKey := ""
			auth := &AuthHandler{userService: &stubUserTokenResolver{resolveAccessTokenFn: func(ctx context.Context, key string) (*service.AuthIdentity, common.ErrorCode, error) {
				calls++
				lastKey = key
				if mode == "self-host" && calls == 1 {
					if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 60*time.Second {
						t.Error("missing bounded key preflight")
					}
				}
				if revoked {
					return nil, common.CodeUnauthorized, errors.New("revoked")
				}
				return &service.AuthIdentity{User: &entity.User{ID: key}}, common.CodeSuccess, nil
			}}}
			h, err := (&MCPServerHandler{}).NewStandalone(t.Context(), auth, config.MCPConfig{LaunchMode: mode, HostAPIKey: "configured-key", SSE: true, StreamableHTTP: true, JSONResponse: true})
			if err != nil {
				t.Fatal(err)
			}
			defer h.Close()
			warmup := 0
			if mode == "self-host" {
				warmup = 1
			}
			if calls != warmup {
				t.Fatalf("startup auth calls=%d want %d", calls, warmup)
			}
			for _, key := range []string{"alice", "bob"} {
				req := httptest.NewRequest(http.MethodGet, "http://localhost/unknown", nil)
				req.Header.Set("Authorization", "Bearer "+key)
				w := httptest.NewRecorder()
				h.ServeHTTP(w, req)
				want := key
				if mode == "self-host" {
					want = "configured-key"
				}
				if w.Code != http.StatusNotFound || lastKey != want {
					t.Fatalf("credential mapping: %d %q", w.Code, lastKey)
				}
			}
			if calls != warmup+2 {
				t.Fatalf("identity cached: %d calls", calls)
			}
			revoked = true
			req := httptest.NewRequest(http.MethodGet, "http://localhost/mcp", nil)
			req.Header.Set("Authorization", "Bearer alice")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, req)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("revoked key accepted: %d", w.Code)
			}
		})
	}
}

func TestStandaloneMCPRejectsInvalidConfiguredKey(t *testing.T) {
	auth := &AuthHandler{userService: &stubUserTokenResolver{}}
	h, err := (&MCPServerHandler{}).NewStandalone(t.Context(), auth, config.MCPConfig{LaunchMode: "self-host", HostAPIKey: "do-not-print-me"})
	if h != nil || err == nil || err.Error() != "invalid configured MCP API key" {
		t.Fatalf("invalid preflight result: handler=%v error=%v", h, err)
	}
}

func TestResolveMCPUserRejectsBetaToken(t *testing.T) {
	betaCalled := false
	auth := &AuthHandler{userService: &stubUserTokenResolver{resolveBetaAPITokenFn: func(context.Context, string) (*service.AuthIdentity, common.ErrorCode, error) {
		betaCalled = true
		return &service.AuthIdentity{User: &entity.User{ID: "owner"}, TenantID: "tenant"}, common.CodeSuccess, nil
	}}}
	user, err := auth.ResolveMCPUser(t.Context(), "Bearer share-link-beta")
	if user != nil || err == nil {
		t.Fatalf("beta token resolved to user=%v err=%v; want rejection", user, err)
	}
	if betaCalled {
		t.Fatal("ResolveMCPUser consulted the beta token resolver")
	}
}
