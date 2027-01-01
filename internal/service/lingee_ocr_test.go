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

package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
)

const lingeeTestSuccess = `{"code":0,"message":"任务成功","warnings":[],"data":{"task_id":"t","error":null,"result":{"file_name":"probe.png","outputs":{"markdown":""}},"metadata":{"page_num":1}}}`

func TestVerifyProviderModelWithLingeeOCR(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	const alias = "Lingee-OCR"
	var keys []string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/parse/sync" {
			t.Errorf("request = %s %s, want POST /v1/parse/sync", r.Method, r.URL.Path)
		}
		if r.FormValue("output_formats") != "markdown" {
			t.Errorf("output_formats = %q, want markdown", r.FormValue("output_formats"))
		}
		if _, _, err := r.FormFile("file"); err != nil {
			t.Errorf("missing file form field: %v", err)
		}
		keys = append(keys, r.FormValue("api_key"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, lingeeTestSuccess)
	}))
	defer server.Close()
	client := common.GetSchemeSafeLongCallHTTPClient()
	previousTransport := client.Transport
	client.Transport = server.Client().Transport
	t.Cleanup(func() { client.Transport = previousTransport })

	driver, err := modelModule.NewModelFactory().CreateModelDriver("Lingee-OCR", nil, modelModule.URLSuffix{OCR: "parse/sync"})
	if err != nil {
		t.Fatal(err)
	}
	driver = driver.NewInstance(map[string]string{"default": server.URL})
	info := []CheckConnectionModelInfo{{ModelName: alias, ModelTypes: []string{"ocr"}}}
	if result, err := verifyProviderModel(t.Context(), driver, nil, &modelModule.APIConfig{}, info); err != nil || result[alias] != entity.ModelVerifySuccess {
		t.Fatalf("keyless verification: result=%v err=%v", result, err)
	}
	key := "lingee-key"
	if result, err := verifyProviderModel(t.Context(), driver, nil, &modelModule.APIConfig{ApiKey: &key}, info); err != nil || result[alias] != entity.ModelVerifySuccess {
		t.Fatalf("keyed verification: result=%v err=%v", result, err)
	}
	if len(keys) != 2 || keys[0] != "dummy" || keys[1] != "lingee-key" {
		t.Fatalf("api_key values = %v, want [dummy lingee-key]", keys)
	}
}

func TestLingeeOCRRequiresEnrolledModel(t *testing.T) {
	t.Setenv(common.EnvAllowAnyHost, "true")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/parse/sync" {
			t.Errorf("path = %q, want /v1/parse/sync", r.URL.Path)
		}
		if r.FormValue("api_key") != "dummy" {
			t.Errorf("api_key = %q, want dummy", r.FormValue("api_key"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, lingeeTestSuccess)
	}))
	defer server.Close()

	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	ctx := serviceTestContext(t, "owner", "owner")
	provider := &entity.TenantModelProvider{ID: "p", TenantID: "owner", UserID: "owner", ProviderName: "Lingee-OCR"}
	instance := &entity.TenantModelInstance{ID: "i", ProviderID: provider.ID, InstanceName: "default", Status: "active", Extra: fmt.Sprintf(`{"base_url":%q}`, server.URL)}
	for _, row := range []any{provider, instance} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	const name = "Lingee-OCR"
	const ref = name + "@default@Lingee-OCR"
	service := NewModelCallService()
	check := func(ctx context.Context, ref string, allowed bool) {
		t.Helper()
		before := calls.Load()
		result, code, err := service.OCRFile(ctx, ref, minimalPNG(), nil, nil)
		sent := calls.Load() - before
		if allowed {
			if err != nil || code != common.CodeSuccess || result == nil || sent != 1 {
				t.Errorf("enrolled %q: code=%v err=%v requests=%d", ref, code, err, sent)
			}
		} else if !errors.Is(err, errModelConfigUnavailable) || code != common.CodeNotFound || result != nil || sent != 0 {
			t.Errorf("unauthorized %q: code=%v err=%v requests=%d", ref, code, err, sent)
		}
	}
	check(ctx, ref, false)
	check(ctx, name+"@Lingee-OCR", false)
	model := &entity.TenantModel{ID: "m", ProviderID: provider.ID, InstanceID: instance.ID, ModelName: name, ModelType: int(entity.ModelTypeOCR), Status: "active"}
	if err := db.Create(model).Error; err != nil {
		t.Fatal(err)
	}
	check(ctx, ref, true)
	check(ctx, name+"@Lingee-OCR", true)
	check(ctx, model.ID, true)
	if err := db.Model(model).Update("status", "inactive").Error; err != nil {
		t.Fatal(err)
	}
	check(ctx, ref, false)
}
