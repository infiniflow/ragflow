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

package contextapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/testutil"
)

func setupContextDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger:         testutil.NewDBLogger(),
		TranslateError: true,
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.User{}, &entity.Tenant{}, &entity.UserTenant{}, &entity.Knowledgebase{}, &entity.Document{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	status := string(entity.StatusValid)
	db.Create(&entity.User{ID: "user-1", Nickname: "test", Email: "test@test.com", Password: sptr("x")})
	db.Create(&entity.Tenant{ID: "tenant-1"})
	db.Create(&entity.UserTenant{ID: "ut-owner", UserID: "owner-1", TenantID: "tenant-1", Role: "owner", Status: &status, LLMID: "llm-1", EmbdID: "embd-1", ASRID: "asr-1"})
	db.Create(&entity.UserTenant{ID: "ut-1", UserID: "user-1", TenantID: "tenant-1", Role: "normal", Status: &status})
	db.Create(&entity.Knowledgebase{
		ID: "ds-1", TenantID: "tenant-1", Name: "test-kb", EmbdID: "embd-1",
		CreatedBy: "user-1", Permission: string(entity.TenantPermissionTeam),
		Status: &status,
	})
	db.Create(&entity.Document{
		ID: "doc-1", KbID: "ds-1", ParserID: "naive", ParserConfig: entity.JSONMap{},
		CreatedBy: "user-1", Type: "pdf", Suffix: "pdf", Status: &status,
	})

	db.Create(&entity.Tenant{ID: "tenant-2"})
	db.Create(&entity.UserTenant{ID: "ut-owner-2", UserID: "owner-2", TenantID: "tenant-2", Role: "owner", Status: &status})
	db.Create(&entity.Knowledgebase{
		ID: "ds-foreign", TenantID: "tenant-2", Name: "foreign", EmbdID: "embd-1",
		CreatedBy: "owner-2", Permission: string(entity.TenantPermissionTeam),
		Status: &status,
	})
	db.Create(&entity.Document{
		ID: "doc-foreign", KbID: "ds-foreign", ParserID: "naive", ParserConfig: entity.JSONMap{},
		CreatedBy: "owner-2", Type: "pdf", Suffix: "pdf", Status: &status,
	})
	previous := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = previous })
	return db
}

func sptr(v string) *string { return &v }

func requireContextError(t *testing.T, err error, status int) *Error {
	t.Helper()
	var ctxErr *Error
	if !errors.As(err, &ctxErr) {
		t.Fatalf("err = %v, want *contextapi.Error", err)
	}
	if ctxErr.Status != status {
		t.Fatalf("status = %d, want %d (message %q)", ctxErr.Status, status, ctxErr.Message)
	}
	return ctxErr
}

func TestCatalogMatchesSchemaContract(t *testing.T) {
	rt := NewRuntime()
	ops := rt.Operations()
	if len(ops) != 13 {
		t.Fatalf("operations = %d, want 13", len(ops))
	}
	if got := len(rt.Catalog()); got != len(ops) {
		t.Fatalf("catalog = %d, want %d", got, len(ops))
	}
	seenMCP := map[string]bool{}
	for _, op := range ops {
		if op.MCPName != "ragflow_context_"+strings.ReplaceAll(op.ID, ".", "_") {
			t.Errorf("operation %s MCPName = %q", op.ID, op.MCPName)
		}
		if seenMCP[op.MCPName] {
			t.Errorf("duplicate MCP tool name %q", op.MCPName)
		}
		seenMCP[op.MCPName] = true
		if !strings.HasPrefix(op.Path, "/api/v1/context/knowledge/") {
			t.Errorf("operation %s path = %q", op.ID, op.Path)
		}

		var schema map[string]any
		if err := json.Unmarshal(op.InputSchema, &schema); err != nil {
			t.Fatalf("operation %s schema: %v", op.ID, err)
		}
		required := schema["required"].([]any)
		requiredNames := make([]string, 0, len(required))
		for _, item := range required {
			requiredNames = append(requiredNames, item.(string))
		}
		switch {
		case strings.HasPrefix(op.ID, "knowledge.ontology."), op.ID == "knowledge.actions.contract":
			for _, field := range []string{"model_id", "knowledge_dataset_ids"} {
				if !slices.Contains(requiredNames, field) {
					t.Errorf("operation %s schema must require %q", op.ID, field)
				}
			}
			if slices.Contains(requiredNames, "dataset_ids") {
				t.Errorf("operation %s schema must not require dataset_ids", op.ID)
			}
		default:
			if !slices.Contains(requiredNames, "dataset_ids") {
				t.Errorf("operation %s schema must require dataset_ids", op.ID)
			}
		}
	}
	actionOp, ok := NewRuntime().registry.lookup("knowledge.actions.contract")
	if !ok || actionOp.Path != "/api/v1/context/knowledge/actions/:action/contract" {
		t.Fatalf("action contract operation path = %q", actionOp.Path)
	}
	var actionSchema map[string]any
	if err := json.Unmarshal(actionOp.InputSchema, &actionSchema); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(actionSchema["required"].([]any), any("action")) {
		t.Error("action contract schema must require action")
	}
}

func TestRuntimeInvokeRequiresIdentityAndKnownOperation(t *testing.T) {
	rt := NewRuntime()
	_, err := rt.Invoke(context.Background(), "knowledge.metadata.query", map[string]any{"dataset_ids": []any{"ds-1"}})
	requireContextError(t, err, http.StatusUnauthorized)

	ctx := permission.WithIdentity(context.Background(), "user-1", "tenant-1")
	_, err = rt.Invoke(ctx, "knowledge.does_not_exist", nil)
	requireContextError(t, err, http.StatusNotFound)
}

func TestDatasetScopeIsValidatedBeforeToolInvocation(t *testing.T) {
	rt := NewRuntime()
	ctx := permission.WithIdentity(context.Background(), "user-1", "tenant-1")

	_, err := rt.Invoke(ctx, "knowledge.search", map[string]any{})
	requireContextError(t, err, http.StatusBadRequest)

	_, err = rt.Invoke(ctx, "knowledge.search", map[string]any{"dataset_ids": []any{" "}})
	requireContextError(t, err, http.StatusBadRequest)
}

func TestAuthorizedDatasetRunsMetadataQuery(t *testing.T) {
	setupContextDB(t)
	rt := NewRuntime()
	ctx := permission.WithIdentity(context.Background(), "user-1", "tenant-1")

	result, err := rt.Invoke(ctx, "knowledge.metadata.query", map[string]any{
		"dataset_ids": []any{"ds-1"},
		"filters":     []any{},
	})
	if err != nil {
		t.Fatalf("metadata query error = %v", err)
	}
	if result.ContentType != "application/json" {
		t.Fatalf("content type = %q, want application/json", result.ContentType)
	}
	if !strings.Contains(result.Content, "search_metadata") {
		t.Fatalf("content = %q, want search_metadata result", result.Content)
	}
}

func TestForeignDatasetIsRejected(t *testing.T) {
	setupContextDB(t)
	rt := NewRuntime()
	ctx := permission.WithIdentity(context.Background(), "user-1", "tenant-1")

	_, err := rt.Invoke(ctx, "knowledge.metadata.query", map[string]any{
		"dataset_ids": []any{"ds-foreign"},
		"filters":     []any{},
	})
	requireContextError(t, err, http.StatusForbidden)
}

func TestDocumentScopeMustBelongToAuthorizedDataset(t *testing.T) {
	setupContextDB(t)
	rt := NewRuntime()
	ctx := permission.WithIdentity(context.Background(), "user-1", "tenant-1")

	_, err := rt.Invoke(ctx, "knowledge.chunks.read", map[string]any{
		"dataset_ids":      []any{"ds-1"},
		"doc_id":           "doc-foreign",
		"anchor_chunk_ids": []any{"c1"},
	})
	requireContextError(t, err, http.StatusForbidden)

	_, err = rt.Invoke(ctx, "knowledge.chunks.read", map[string]any{
		"dataset_ids":      []any{"ds-1"},
		"doc_id":           "missing-doc",
		"anchor_chunk_ids": []any{"c1"},
	})
	requireContextError(t, err, http.StatusNotFound)

	result, err := rt.Invoke(ctx, "knowledge.chunks.read", map[string]any{
		"dataset_ids":      []any{"ds-1"},
		"doc_id":           "doc-1",
		"anchor_chunk_ids": []any{"c1"},
	})
	if err != nil {
		t.Fatalf("chunks.read error = %v", err)
	}
	if result.Content == "" {
		t.Fatal("chunks.read returned empty content")
	}
}

func TestOntologyOperationRequiresModelBinding(t *testing.T) {
	setupContextDB(t)
	rt := NewRuntime()
	ctx := permission.WithIdentity(context.Background(), "user-1", "tenant-1")

	_, err := rt.Invoke(ctx, "knowledge.ontology.query", map[string]any{
		"knowledge_dataset_ids": []any{"ds-1"},
		"question":              "what happened",
	})
	requireContextError(t, err, http.StatusBadRequest)

	result, err := rt.Invoke(ctx, "knowledge.ontology.query", map[string]any{
		"model_id":              "model-1",
		"knowledge_dataset_ids": []any{"ds-1"},
		"question":              "what happened",
	})
	if err != nil {
		t.Fatalf("ontology query error = %v", err)
	}
	if result.ContentType != "application/json" {
		t.Fatalf("content type = %q, want application/json notice", result.ContentType)
	}
	if !strings.Contains(result.Content, `"unavailable"`) || strings.Contains(result.Content, "no_ontology_bound") {
		t.Fatalf("content = %q, want unavailable notice with binding installed", result.Content)
	}
}
