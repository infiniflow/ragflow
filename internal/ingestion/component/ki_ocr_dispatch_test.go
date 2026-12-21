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

package component

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/permission/testsupport"
	"ragflow/internal/testutil"
	"ragflow/internal/utility"
)

func seedKiOCRDB(t *testing.T, serverURL string) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&entity.UserTenant{}, &entity.TenantModelProvider{}, &entity.TenantModelInstance{}, &entity.TenantModel{}); err != nil {
		t.Fatal(err)
	}
	if err := testsupport.PrepareEnterprisePermissionFixture(db, "tenant-1"); err != nil {
		t.Fatalf("prepare enterprise permission fixture: %v", err)
	}
	if err := db.Create(&entity.TenantModelProvider{ID: "provider-ki", UserID: "tenant-1", TenantID: "tenant-1", ProviderName: "Ki-OCR"}).Error; err != nil {
		t.Fatal(err)
	}
	decoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unselected Ki-OCR instance was called: %s", r.URL.Path)
		http.Error(w, "wrong instance", http.StatusBadRequest)
	}))
	t.Cleanup(decoy.Close)
	if err := db.Create(&entity.TenantModelInstance{
		ID: "instance-a", ProviderID: "provider-ki", InstanceName: "a",
		APIKey: "fixture-key-a", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, decoy.URL),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.TenantModelInstance{
		ID: "instance-b", ProviderID: "provider-ki", InstanceName: "b",
		APIKey: "fixture-key-b", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, serverURL),
	}).Error; err != nil {
		t.Fatal(err)
	}
	for _, instance := range []string{"a", "b"} {
		if err := db.Create(&entity.TenantModel{
			ID: "model-" + instance, ProviderID: "provider-ki", InstanceID: "instance-" + instance,
			ModelName: "Ki-OCR", ModelType: int(entity.ModelTypeOCR), Status: "active",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func newKiOCRServer(t *testing.T, key string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/parse/async":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Errorf("ParseMultipartForm: %v", err)
				http.Error(w, "invalid multipart", http.StatusBadRequest)
				return
			}
			defer r.MultipartForm.RemoveAll()
			if got := r.FormValue("api_key"); got != key {
				t.Errorf("submit api_key = %q, want %q", got, key)
			}
			file, header, err := r.FormFile("file")
			if err != nil {
				t.Errorf("FormFile: %v", err)
				http.Error(w, "missing file", http.StatusBadRequest)
				return
			}
			defer file.Close()
			if _, err := io.Copy(io.Discard, file); err != nil {
				t.Errorf("read file: %v", err)
			}
			if strings.TrimSpace(header.Filename) == "" {
				t.Error("uploaded file has no filename")
			}
			_, _ = w.Write([]byte(`{"code":0,"message":"accepted","data":{"task_id":"ki-task"}}`))
		case "/v1/parse/async_check":
			_ = r.ParseForm()
			if got := r.FormValue("api_key"); got != key {
				t.Errorf("poll api_key = %q, want %q", got, key)
			}
			if got := r.FormValue("task_id"); got != "ki-task" {
				t.Errorf("poll task_id = %q, want ki-task", got)
			}
			_, _ = w.Write([]byte(`{
				"code": 0,
				"message": "查询成功",
				"data": {
					"task_id": "ki-task",
					"status": "success",
					"result": {
						"file_name": "sample.pdf",
						"outputs": {
							"json": {
								"pages": [
									{
										"page_num": 0,
										"page_size": {"w": 1000, "h": 1400},
										"blocks": [
											{"type": "title", "title_level": 1, "content": "Ki-OCR Title", "bbox": [10, 20, 500, 60]},
											{"type": "text", "content": "Ki-OCR body.", "bbox": [10, 80, 500, 120]}
										]
									}
								]
							}
						}
					}
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestDispatchPDFKiOCR(t *testing.T) {
	withSSRFBypass(t)
	server := newKiOCRServer(t, "fixture-key-b")
	db := seedKiOCRDB(t, server.URL+"/v1")
	setups := map[string]schema.ParserSetup{
		"pdf": {"parse_method": "Ki-OCR@b@Ki-OCR"},
	}
	res, handled, err := maybeDispatchPDFVision(t.Context(), db, utility.FileTypePDF,
		"sample.pdf", makeTestPDF(1), map[string]any{"tenant_id": "tenant-1"}, setups)
	if err != nil || !handled {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	if res.Err != nil {
		t.Fatalf("parse error: %v", res.Err)
	}
	body, _ := json.Marshal(res.JSON)
	if !strings.Contains(string(body), "Ki-OCR Title") || !strings.Contains(string(body), "Ki-OCR body.") {
		t.Fatalf("parsed PDF items = %s, want Ki-OCR title and body", body)
	}
}

func TestDispatchImageKiOCR(t *testing.T) {
	withSSRFBypass(t)
	server := newKiOCRServer(t, "fixture-key-b")
	db := seedKiOCRDB(t, server.URL+"/v1")
	text, err := extractSelectedImageOCR(t.Context(), db, "tenant-1", "model-b", picturePNG(t))
	if err != nil {
		t.Fatalf("extractSelectedImageOCR: %v", err)
	}
	if !strings.Contains(text, "Ki-OCR Title") || !strings.Contains(text, "Ki-OCR body.") {
		t.Fatalf("image OCR text = %q, want Ki-OCR title and body", text)
	}
}
