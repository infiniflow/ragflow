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
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/service"
)

func failTokenResolve(context.Context, string) (*service.AuthIdentity, common.ErrorCode, error) {
	return nil, common.CodeUnauthorized, errors.New("token not in this db")
}

func runDesktopAuthMiddleware(t *testing.T, mw gin.HandlerFunc, token, remoteAddr string) (*httptest.ResponseRecorder, string, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	var capturedUserID string
	r.GET("/api/v1/documents/doc-1/preview", mw, func(c *gin.Context) {
		if v, ok := c.Get("user_id"); ok {
			capturedUserID, _ = v.(string)
		}
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/documents/doc-1/preview", nil)
	if token != "" {
		req.Header.Set("Authorization", token)
	}
	req.RemoteAddr = remoteAddr
	req.Host = "127.0.0.1"
	r.ServeHTTP(w, req)

	out := map[string]any{}
	if w.Body.Len() > 0 {
		var body map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &body); err == nil {
			out = body
		}
	}
	return w, capturedUserID, out
}

// seedDesktopOwnerForTest pre-creates the fixed local desktop identity row so
// EnsureDesktopLocalIdentity takes its existing-user fast path (the create-new
// branch reads server.GetConfig(), which unit tests do not initialize).
func seedDesktopOwnerForTest(t *testing.T, db interface{ Create(value any) *gorm.DB }) {
	t.Helper()
	status := "1"
	const ownerID = "desktopowner00000000000000000001"
	if err := db.Create(&entity.User{ID: ownerID, Email: "local@ragflow.desktop", Nickname: "Local User", Status: &status, IsActive: "1", IsAuthenticated: "1", IsAnonymous: "0"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Tenant{ID: ownerID, Status: &status, ParserIDs: "naive"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserTenant{ID: "ut-desktop-owner", UserID: ownerID, TenantID: ownerID, Role: "owner", Status: &status}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestBetaDesktopAuthFallbackForLocalPreviews(t *testing.T) {
	seedDesktopOwnerForTest(t, setupLocalSourceHandlerDB(t))
	ah := &AuthHandler{userService: &stubUserTokenResolver{
		resolveAccessTokenFn:  failTokenResolve,
		resolveAPITokenFn:     failTokenResolve,
		resolveBetaAPITokenFn: failTokenResolve,
	}}

	// 1. <img>/preview request without Authorization header on loopback must pass as owner, not 102.
	w, uid, res := runDesktopAuthMiddleware(t, ah.BetaAuthMiddleware(), "", "127.0.0.1:54321")
	if w.Code != http.StatusOK {
		t.Fatalf("headerless preview got HTTP %d body=%v, want 200", w.Code, res)
	}
	if uid == "" {
		t.Fatal("expected local desktop owner user_id to be set")
	}

	// 2. Stale localStorage token on loopback must also fall back to the same local owner.
	w2, uid2, res2 := runDesktopAuthMiddleware(t, ah.BetaAuthMiddleware(), "Bearer stale-server-token", "127.0.0.1:54322")
	if w2.Code != http.StatusOK || uid2 != uid {
		t.Fatalf("stale-token preview failed: HTTP %d uid=%q (want %q) body=%v", w2.Code, uid2, uid, res2)
	}

	// 3. Non-loopback peer without credentials must STILL fail with exact code 102 message.
	w3, uid3, body3 := runDesktopAuthMiddleware(t, ah.BetaAuthMiddleware(), "", "203.0.113.10:4444")
	if uid3 != "" || body3["code"] != float64(common.CodeDataError) || body3["message"] != "Authorization is not valid!" {
		t.Fatalf("non-loopback peer must get exact 102 rejection, got HTTP %d uid=%q body=%v", w3.Code, uid3, body3)
	}

	// 4. Valid explicit user token keeps its own identity (not overridden by local owner).
	const explicitUser = "explicit-user-999"
	ahValid := &AuthHandler{userService: &stubUserTokenResolver{
		resolveAccessTokenFn: func(context.Context, string) (*service.AuthIdentity, common.ErrorCode, error) {
			return &service.AuthIdentity{User: &entity.User{ID: explicitUser}, TenantID: "tenant-custom"}, common.CodeSuccess, nil
		},
	}}
	w4, uid4, _ := runDesktopAuthMiddleware(t, ahValid.BetaAuthMiddleware(), "Bearer valid-user-token", "127.0.0.1:54323")
	if w4.Code != http.StatusOK || uid4 != explicitUser {
		t.Fatalf("valid token identity not respected: HTTP %d uid=%q want %q", w4.Code, uid4, explicitUser)
	}
}

func TestAuthMiddlewareDesktopFallsBackOnStaleBrowserToken(t *testing.T) {
	seedDesktopOwnerForTest(t, setupLocalSourceHandlerDB(t))
	ah := &AuthHandler{userService: &stubUserTokenResolver{
		resolveAccessTokenFn: failTokenResolve,
		resolveAPITokenFn:    failTokenResolve,
	}}

	// Stale Authorization header in dev localStorage: loopback request gets local owner, not HTTP 401.
	w, uid, _ := runDesktopAuthMiddleware(t, ah.AuthMiddleware(), "stale-localstorage-jwt", "127.0.0.1:41001")
	if w.Code != http.StatusOK || uid == "" {
		t.Fatalf("stale browser token caused HTTP %d (uid=%q), expected local owner pass-through", w.Code, uid)
	}

	// Non-loopback invalid token still rejected with HTTP 401.
	w2, uid2, _ := runDesktopAuthMiddleware(t, ah.AuthMiddleware(), "bad-token", "203.0.113.10:41002")
	if w2.Code != http.StatusUnauthorized || uid2 != "" {
		t.Fatalf("non-loopback bad token must be HTTP 401, got HTTP %d uid=%q", w2.Code, uid2)
	}
}
