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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/service"
	"ragflow/internal/testutil"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func setupSearchbotDetailHandlerDB(t *testing.T) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("failed to open sqlite: %v", err)
	}

	if err := db.AutoMigrate(&entity.User{}, &entity.Tenant{}, &entity.UserTenant{}, &entity.Search{}, &entity.APIToken{}); err != nil {
		t.Fatalf("failed to migrate: %v", err)
	}

	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() {
		dao.DB = orig
	})
}

func newSearchbotDetailRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	h := NewSearchBotHandler(service.NewSearchService(), nil, nil, nil)
	r := gin.New()
	r.GET("/api/v1/searchbots/detail", h.SearchBotDetail)
	return r
}

func TestSearchbotDetailSuccess(t *testing.T) {
	setupSearchbotDetailHandlerDB(t)

	status := "1"
	accessToken := "access-token"
	tenantAvatar := "tenant-avatar"
	beta := "beta-token"
	userID := "tenant-1"
	searchAvatar := "search-avatar"

	if err := dao.DB.Create(&entity.User{
		ID:              "tenant-1",
		Email:           "tenant@example.com",
		Nickname:        "Tenant",
		Avatar:          &tenantAvatar,
		AccessToken:     &accessToken,
		IsAuthenticated: "1",
		IsActive:        "1",
		IsAnonymous:     "0",
		Status:          &status,
	}).Error; err != nil {
		t.Fatalf("failed to create user: %v", err)
	}

	if err := dao.DB.Create(&entity.UserTenant{
		ID:        "ut-1",
		UserID:    "tenant-1",
		TenantID:  "tenant-1",
		Role:      "owner",
		InvitedBy: "tenant-1",
		Status:    &status,
	}).Error; err != nil {
		t.Fatalf("failed to create user_tenant: %v", err)
	}

	if err := dao.DB.Create(&entity.APIToken{
		TenantID: "tenant-1",
		UserID:   &userID,
		Token:    "token-1",
		Beta:     &beta,
	}).Error; err != nil {
		t.Fatalf("failed to create api token: %v", err)
	}

	if err := dao.DB.Create(&entity.Search{
		ID:           "search-1",
		Avatar:       &searchAvatar,
		TenantID:     "tenant-1",
		Name:         "Search App",
		CreatedBy:    "tenant-1",
		SearchConfig: entity.JSONMap{"summary": true},
		Status:       &status,
	}).Error; err != nil {
		t.Fatalf("failed to create search: %v", err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(dao.DB, "tenant-1", "tenant-1"); err != nil {
		t.Fatalf("prepare search permission fixture: %v", err)
	}

	r := newSearchbotDetailRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/searchbots/detail?search_id=search-1", nil)
	req.Header.Set("Authorization", "Bearer "+beta)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if resp["code"] != float64(common.CodeSuccess) {
		t.Fatalf("code = %v, want %v", resp["code"], common.CodeSuccess)
	}
	data := resp["data"].(map[string]interface{})
	if data["id"] != "search-1" {
		t.Fatalf("id = %v, want search-1", data["id"])
	}
	if _, ok := data["avatar"]; !ok {
		t.Fatal("expected avatar key in response")
	}
	if data["avatar"] != searchAvatar {
		t.Fatalf("avatar = %v, want %q", data["avatar"], searchAvatar)
	}
	if _, ok := data["nickname"]; ok {
		t.Fatalf("did not expect nickname in response, got %v", data["nickname"])
	}
	if _, ok := data["tenant_avatar"]; ok {
		t.Fatalf("did not expect tenant_avatar in response, got %v", data["tenant_avatar"])
	}
}

func TestSearchbotDetailRejectsMissingSearchID(t *testing.T) {
	setupSearchbotDetailHandlerDB(t)

	r := newSearchbotDetailRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/searchbots/detail", nil)
	r.ServeHTTP(w, req)

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if resp["code"] != float64(common.CodeArgumentError) {
		t.Fatalf("code = %v, want %v", resp["code"], common.CodeArgumentError)
	}
}

func TestSearchbotDetailRejectsInvalidBetaToken(t *testing.T) {
	setupSearchbotDetailHandlerDB(t)

	r := newSearchbotDetailRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/searchbots/detail?search_id=search-1", nil)
	req.Header.Set("Authorization", "Bearer missing")
	r.ServeHTTP(w, req)

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if resp["code"] != float64(common.CodeUnauthorized) {
		t.Fatalf("code = %v, want %v", resp["code"], common.CodeUnauthorized)
	}
}

func TestSearchbotDetailRejectsUnauthorizedSearchAccess(t *testing.T) {
	setupSearchbotDetailHandlerDB(t)

	status := "1"
	beta := "beta-token"
	userID := "user-2"
	accessToken := "access-token"

	for _, u := range []entity.User{
		{
			ID:              "tenant-1",
			Email:           "tenant1@example.com",
			Nickname:        "Tenant1",
			IsAuthenticated: "1",
			IsActive:        "1",
			IsAnonymous:     "0",
			Status:          &status,
		},
		{
			ID:              "user-2",
			Email:           "user2@example.com",
			Nickname:        "User2",
			AccessToken:     &accessToken,
			IsAuthenticated: "1",
			IsActive:        "1",
			IsAnonymous:     "0",
			Status:          &status,
		},
	} {
		user := u
		if err := dao.DB.Create(&user).Error; err != nil {
			t.Fatalf("failed to create user %s: %v", user.ID, err)
		}
	}

	if err := dao.DB.Create(&entity.UserTenant{
		ID:        "ut-1",
		UserID:    "user-2",
		TenantID:  "user-2",
		Role:      "owner",
		InvitedBy: "user-2",
		Status:    &status,
	}).Error; err != nil {
		t.Fatalf("failed to create user_tenant: %v", err)
	}

	if err := dao.DB.Create(&entity.APIToken{
		TenantID: "user-2",
		UserID:   &userID,
		Token:    "token-1",
		Beta:     &beta,
	}).Error; err != nil {
		t.Fatalf("failed to create api token: %v", err)
	}

	if err := dao.DB.Create(&entity.Search{
		ID:           "search-1",
		TenantID:     "tenant-1",
		Name:         "Search App",
		CreatedBy:    "tenant-1",
		SearchConfig: entity.JSONMap{"summary": true},
		Status:       &status,
	}).Error; err != nil {
		t.Fatalf("failed to create search: %v", err)
	}
	for tenantID, memberID := range map[string]string{"tenant-1": "tenant-1", "user-2": "user-2"} {
		if err := testsupport.PrepareEnterprisePermissionFixture(dao.DB, tenantID, memberID); err != nil {
			t.Fatalf("prepare search permission fixture for tenant %s: %v", tenantID, err)
		}
	}

	r := newSearchbotDetailRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/searchbots/detail?search_id=search-1", nil)
	req.Header.Set("Authorization", "Bearer "+beta)
	r.ServeHTTP(w, req)

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if resp["code"] != float64(common.CodeNotFound) {
		t.Fatalf("code = %v, want %v", resp["code"], common.CodeNotFound)
	}
}

func TestSearchbotDetailRedactsInternalErrorText(t *testing.T) {
	setupSearchbotDetailHandlerDB(t)

	status := "1"
	accessToken := "access-token"
	beta := "beta-token"
	userID := "tenant-1"
	if err := dao.DB.Create(&entity.User{
		ID:              "tenant-1",
		Email:           "tenant@example.com",
		Nickname:        "Tenant",
		AccessToken:     &accessToken,
		IsAuthenticated: "1",
		IsActive:        "1",
		IsAnonymous:     "0",
		Status:          &status,
	}).Error; err != nil {
		t.Fatalf("failed to create user: %v", err)
	}
	if err := dao.DB.Create(&entity.Tenant{
		ID:        "tenant-1",
		ParserIDs: "",
		Status:    &status,
	}).Error; err != nil {
		t.Fatalf("failed to create tenant: %v", err)
	}
	if err := dao.DB.Create(&entity.UserTenant{
		ID:       "ut-1",
		UserID:   userID,
		TenantID: "tenant-1",
		Role:     "owner",
		Status:   &status,
	}).Error; err != nil {
		t.Fatalf("failed to create user_tenant: %v", err)
	}
	if err := dao.DB.Create(&entity.APIToken{
		TenantID: "tenant-1",
		UserID:   &userID,
		Token:    "token-1",
		Beta:     &beta,
	}).Error; err != nil {
		t.Fatalf("failed to create api token: %v", err)
	}
	if err := dao.DB.Create(&entity.Search{
		ID:           "search-1",
		TenantID:     "tenant-1",
		Name:         "Search App",
		CreatedBy:    "tenant-1",
		SearchConfig: entity.JSONMap{},
		Status:       &status,
	}).Error; err != nil {
		t.Fatalf("failed to create search: %v", err)
	}
	if err := dao.DB.Exec("DROP TABLE search").Error; err != nil {
		t.Fatalf("failed to drop search table: %v", err)
	}

	r := newSearchbotDetailRouter()
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("GET", "/api/v1/searchbots/detail?search_id=search-1", nil)
	req.Header.Set("Authorization", "Bearer "+beta)
	r.ServeHTTP(w, req)

	body := w.Body.String()
	if strings.Contains(body, "no such table") {
		t.Fatalf("response exposed underlying database error: %s", body)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	if resp["code"] != float64(common.CodeServerError) {
		t.Fatalf("code = %v, want %v", resp["code"], common.CodeServerError)
	}
	if resp["message"] != common.CodeServerError.Message() {
		t.Fatalf("message = %v, want %q", resp["message"], common.CodeServerError.Message())
	}
}
