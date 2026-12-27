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

package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"

	"github.com/gin-gonic/gin"
)

func setupActiveAdmin(t *testing.T) *Handler {
	t.Helper()
	h := setupAdminUserDetailTest(t)
	db, err := dao.DB.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := dao.DB.Model(&entity.User{}).Where("id = ?", "user-1").
		Updates(map[string]any{"is_superuser": true, "access_token": "original"}).Error; err != nil {
		t.Fatal(err)
	}
	return h
}

func addSecondAdmin(t *testing.T, active, status string) {
	t.Helper()
	admin := true
	user := entity.User{ID: "user-2", Email: "second@example.com", Nickname: "Two",
		IsSuperuser: &admin, IsActive: active, Status: &status}
	if err := dao.DB.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
}

func requireAccessConflict(t *testing.T, err error) {
	t.Helper()
	var coded *common.CodedError
	if !errors.As(err, &coded) || coded.Code != common.CodeConflict {
		t.Fatalf("want conflict, got %v", err)
	}
}

func requireOriginalAdmin(t *testing.T) {
	t.Helper()
	u, err := dao.NewUserDAO().GetByID(t.Context(), dao.DB, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if u.IsActive != "1" || u.IsSuperuser == nil || !*u.IsSuperuser || u.AccessToken == nil || *u.AccessToken != "original" {
		t.Fatal("conflict changed administrator state or token")
	}
}

func TestAdminAccessConflictHTTP(t *testing.T) {
	h := setupActiveAdmin(t)
	router := gin.New()
	actor := "other"
	router.Use(func(c *gin.Context) { c.Set("user_id", actor) })
	router.PUT("/users/:user_id/status", h.UpdateUserActivateStatus)
	router.DELETE("/users/:user/admin", h.RevokeAdmin)
	for _, scenario := range []string{"last", "self"} {
		if scenario == "self" {
			addSecondAdmin(t, "1", "1")
			actor = "user-1"
		}
		for _, target := range []string{"user-1", "user@example.com"} {
			for _, req := range []*http.Request{
				httptest.NewRequest(http.MethodPut, "/users/"+target+"/status", strings.NewReader(`{"enabled":false}`)),
				httptest.NewRequest(http.MethodDelete, "/users/"+target+"/admin", nil),
			} {
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				var response adminTestResponse
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != http.StatusOK || response.Code != int(common.CodeConflict) {
					t.Fatalf("%s %s %s: got HTTP %d, %s", scenario, req.Method, target, w.Code, w.Body)
				}
				requireOriginalAdmin(t)
			}
		}
	}
}

func TestLastActiveAdmin(t *testing.T) {
	for _, scenario := range []string{"only", "inactive", "invalid", "deactivate", "revoke"} {
		t.Run(scenario, func(t *testing.T) {
			s := setupActiveAdmin(t).service
			ctx := t.Context()
			switch scenario {
			case "inactive":
				addSecondAdmin(t, "0", "1")
			case "invalid":
				addSecondAdmin(t, "1", "0")
			case "deactivate", "revoke":
				addSecondAdmin(t, "1", "1")
				for range 2 {
					var err error
					if scenario == "deactivate" {
						err = s.UpdateUserActivateStatus(ctx, "user-1", "user-2", false)
					} else {
						err = s.RevokeAdmin(ctx, "user-1", "user-2")
					}
					if err != nil {
						t.Fatal(err)
					}
				}
			}
			requireAccessConflict(t, s.UpdateUserActivateStatus(ctx, "user-2", "user-1", false))
			requireAccessConflict(t, s.RevokeAdmin(ctx, "user-2", "user-1"))
			requireOriginalAdmin(t)
		})
	}
}

func TestConcurrentAdminAccess(t *testing.T) {
	for _, scenario := range []string{"deactivate", "revoke", "mixed"} {
		t.Run(scenario, func(t *testing.T) {
			s := setupActiveAdmin(t).service
			addSecondAdmin(t, "1", "1")
			db, err := dao.DB.DB()
			if err != nil {
				t.Fatal(err)
			}
			db.SetMaxOpenConns(2)
			ctx := t.Context()
			start := make(chan struct{})
			results := make(chan error, 2)
			run := func(actor, target string, revoke bool) {
				<-start
				if revoke {
					results <- s.RevokeAdmin(ctx, actor, target)
				} else {
					results <- s.UpdateUserActivateStatus(ctx, actor, target, false)
				}
			}
			go run("user-1", "user-2", scenario == "revoke")
			go run("user-2", "user-1", scenario != "deactivate")
			close(start)
			first, second := <-results, <-results
			if first != nil && second != nil {
				t.Fatalf("both failed: %v, %v", first, second)
			}
			requireAccessConflict(t, errors.Join(first, second))
			var count int64
			if err := dao.DB.Model(&entity.User{}).Where("is_active = ? AND status = ? AND is_superuser = ?", "1", "1", true).Count(&count).Error; err != nil || count != 1 {
				t.Fatalf("active superusers = %d, want 1, err = %v", count, err)
			}
		})
	}
}
