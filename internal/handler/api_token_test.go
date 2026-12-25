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
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
	"ragflow/internal/permission"
	"ragflow/internal/service"
)

func setupAPIKeyHandlerTest(t *testing.T) (*gorm.DB, string) {
	t.Helper()

	db := testutil.SetupTestDB(t, &entity.Tenant{}, &entity.UserTenant{}, &entity.APIToken{})
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	if err := db.Create(&entity.Tenant{ID: "tenant-1", ParserIDs: ""}).Error; err != nil {
		t.Fatal(err)
	}
	status := entity.TenantMembershipStatusJoined
	if err := db.Create(&entity.UserTenant{ID: "membership-1", UserID: "user-1", TenantID: "tenant-1", Role: "owner", Status: &status}).Error; err != nil {
		t.Fatal(err)
	}
	token := "ragflow-ZxYwVuTsRqPoNmLkJiHgFeDcBa9876543210"
	userID := "user-1"
	if err := db.Create(&entity.APIToken{TenantID: "tenant-1", UserID: &userID, Token: token}).Error; err != nil {
		t.Fatal(err)
	}
	return db, token
}

func callDeleteAPIKeyHandler(t *testing.T, identifier string) *httptest.ResponseRecorder {
	t.Helper()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set("user", &entity.User{ID: "user-1"})
	c.Set("tenant_id", "tenant-1")
	c.Params = gin.Params{{Key: "key", Value: identifier}}
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/v1/system/keys/"+identifier, nil).
		WithContext(permission.WithIdentity(t.Context(), "user-1", "tenant-1"))
	NewSystemHandler(&service.SystemService{}).DeleteKey(c)
	return recorder
}

func TestDeleteKeyReturnsNotFoundWhenNoRowMatches(t *testing.T) {
	db, token := setupAPIKeyHandlerTest(t)

	recorder := callDeleteAPIKeyHandler(t, "ragf***3210")
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("masked delete status = %d, want %d; body=%s", recorder.Code, http.StatusNotFound, recorder.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body["code"] != float64(404) {
		t.Fatalf("masked delete body code = %v, want 404", body["code"])
	}
	var count int64
	if err := db.Model(&entity.APIToken{}).Where("token = ?", token).Count(&count).Error; err != nil {
		t.Fatalf("count api_token rows: %v", err)
	}
	if count != 1 {
		t.Fatalf("masked delete removed the key, count = %d", count)
	}
}

func TestDeleteKeyAcceptsListedKeyIdentifier(t *testing.T) {
	db, token := setupAPIKeyHandlerTest(t)

	ctx := permission.WithIdentity(t.Context(), "user-1", "tenant-1")
	keys, err := (&service.SystemService{}).ListAPIKeys(ctx)
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	payload, err := json.Marshal(keys)
	if err != nil {
		t.Fatalf("marshal list response: %v", err)
	}
	var rows []map[string]interface{}
	if err := json.Unmarshal(payload, &rows); err != nil {
		t.Fatalf("unmarshal list response: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("listed %d keys, want 1", len(rows))
	}
	keyID, _ := rows[0]["key_id"].(string)
	if keyID == "" {
		t.Fatalf("list response missing key_id: %v", rows[0])
	}

	recorder := callDeleteAPIKeyHandler(t, keyID)
	if recorder.Code != http.StatusOK {
		t.Fatalf("delete by key_id status = %d, want %d; body=%s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var count int64
	if err := db.Model(&entity.APIToken{}).Where("token = ?", token).Count(&count).Error; err != nil {
		t.Fatalf("count api_token rows: %v", err)
	}
	if count != 0 {
		t.Fatal("key remained after delete by key_id")
	}
}
