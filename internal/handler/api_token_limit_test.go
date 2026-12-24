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
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
	"ragflow/internal/permission"
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

func TestCreateKeyQuotaReturnsBadRequest(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.Tenant{}, &entity.UserTenant{}, &entity.APIToken{}, &entity.SystemSettings{})
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	if err := dao.NewSystemSettingsDAO().SaveOrCreate(t.Context(), db, "expose_api.enabled", "true", "runtime", "bool"); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Tenant{ID: "tenant-1", ParserIDs: ""}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.UserTenant{ID: "membership", UserID: "user-1", TenantID: "tenant-1", Role: "owner"}).Error; err != nil {
		t.Fatal(err)
	}
	for i := range dao.DefaultAPITokenLimit {
		if err := db.Create(&entity.APIToken{TenantID: "tenant-1", Token: fmt.Sprint(i)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Set("user", &entity.User{ID: "user-1"})
	c.Set("tenant_id", "tenant-1")
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/system/keys", nil).
		WithContext(permission.WithIdentity(t.Context(), "user-1", "tenant-1"))
	NewSystemHandler(&service.SystemService{}).CreateKey(c)
	if recorder.Code != http.StatusBadRequest || !strings.Contains(recorder.Body.String(), "API key limit reached") {
		t.Fatalf("unexpected quota response: status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
