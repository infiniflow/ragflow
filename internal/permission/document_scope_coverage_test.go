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
	"net/url"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func newDocumentScopeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+url.QueryEscape(t.Name())+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.Document{}); err != nil {
		t.Fatalf("migrate document table: %v", err)
	}
	return db
}

func insertScopeTestDocument(t *testing.T, db *gorm.DB, id, kbID, status string) {
	t.Helper()
	doc := entity.Document{
		ID:           id,
		KbID:         kbID,
		ParserID:     "general",
		ParserConfig: entity.JSONMap{},
		SourceType:   "local",
		Type:         "doc",
		CreatedBy:    "user-1",
		Suffix:       "md",
		Status:       &status,
	}
	if err := db.Create(&doc).Error; err != nil {
		t.Fatalf("create document %q: %v", id, err)
	}
}

// TestDocumentScopeCoversAllDocuments pins the proof the retrieval elision rests
// on: the readable list is a subset of the dataset's rows, so length equality
// with the UNFILTERED row count is the only safe signal. A dataset holding one
// non-valid document must refuse coverage even when every valid document is
// readable, because that document's chunks may still be available in the engine.
func TestDocumentScopeCoversAllDocuments(t *testing.T) {
	valid := string(entity.StatusValid)
	disabled := "0"
	ctx := context.Background()

	t.Run("all valid and all readable", func(t *testing.T) {
		db := newDocumentScopeTestDB(t)
		insertScopeTestDocument(t, db, "doc-1", "kb-1", valid)
		insertScopeTestDocument(t, db, "doc-2", "kb-1", valid)

		covered, err := documentScopeCoversAllDocuments(ctx, db, []string{"kb-1"}, []string{"doc-1", "doc-2"}, 1)
		if err != nil {
			t.Fatalf("coverage check: %v", err)
		}
		if !covered {
			t.Fatal("expected coverage when every document is valid and readable")
		}
	})

	t.Run("disabled document blocks coverage", func(t *testing.T) {
		db := newDocumentScopeTestDB(t)
		insertScopeTestDocument(t, db, "doc-1", "kb-1", valid)
		insertScopeTestDocument(t, db, "doc-2", "kb-1", disabled)

		covered, err := documentScopeCoversAllDocuments(ctx, db, []string{"kb-1"}, []string{"doc-1"}, 1)
		if err != nil {
			t.Fatalf("coverage check: %v", err)
		}
		if covered {
			t.Fatal("a non-valid document must keep the explicit id list")
		}
	})

	t.Run("omitted readable document blocks coverage", func(t *testing.T) {
		db := newDocumentScopeTestDB(t)
		insertScopeTestDocument(t, db, "doc-1", "kb-1", valid)
		insertScopeTestDocument(t, db, "doc-2", "kb-1", valid)

		covered, err := documentScopeCoversAllDocuments(ctx, db, []string{"kb-1"}, []string{"doc-1"}, 1)
		if err != nil {
			t.Fatalf("coverage check: %v", err)
		}
		if covered {
			t.Fatal("a partial grant must keep the per-document restriction")
		}
	})

	t.Run("duplicate readable ids do not fake coverage", func(t *testing.T) {
		db := newDocumentScopeTestDB(t)
		insertScopeTestDocument(t, db, "doc-1", "kb-1", valid)
		insertScopeTestDocument(t, db, "doc-2", "kb-1", valid)

		covered, err := documentScopeCoversAllDocuments(ctx, db, []string{"kb-1"}, []string{"doc-1", "doc-1"}, 1)
		if err != nil {
			t.Fatalf("coverage check: %v", err)
		}
		if covered {
			t.Fatal("duplicates must not stand in for a missing document")
		}
	})

	t.Run("below threshold is refused without a query", func(t *testing.T) {
		db := newDocumentScopeTestDB(t)
		insertScopeTestDocument(t, db, "doc-1", "kb-1", valid)

		covered, err := documentScopeCoversAllDocuments(ctx, db, []string{"kb-1"}, []string{"doc-1"}, 2)
		if err != nil {
			t.Fatalf("coverage check: %v", err)
		}
		if covered {
			t.Fatal("a list below the coverage threshold must keep today's behaviour")
		}
	})
}

// TestListReadableDocumentScope pins the coupling the elision rests on: the ids
// and the coverage answer come from one call, and a candidate list — the other
// way a caller narrows the readable set — never proves coverage.
func TestListReadableDocumentScope(t *testing.T) {
	valid := string(entity.StatusValid)
	db := newDocumentScopeTestDB(t)
	if err := db.AutoMigrate(&entity.Knowledgebase{}, &entity.UserTenant{}); err != nil {
		t.Fatalf("migrate permission tables: %v", err)
	}
	dataset := entity.Knowledgebase{
		ID: "kb-1", UserID: "user-1", TenantID: "tenant-1", CreatedBy: "user-1",
		Permission: string(entity.TenantPermissionMe), Status: &valid,
	}
	membership := entity.UserTenant{
		ID: "membership-1", UserID: "user-1", TenantID: dataset.TenantID,
		Role: string(RoleOwner), Status: &valid,
	}
	if err := db.Create(&dataset).Error; err != nil {
		t.Fatalf("create dataset: %v", err)
	}
	if err := db.Create(&membership).Error; err != nil {
		t.Fatalf("create membership: %v", err)
	}
	// The enterprise edition resolves reads through tenants, roles and resource
	// ACLs; the stub is a no-op in the community build.
	if err := prepareEnterpriseDatabaseSourceFixture(db, dataset.TenantID); err != nil {
		t.Fatalf("prepare permission fixture: %v", err)
	}
	insertScopeTestDocument(t, db, "doc-1", dataset.ID, valid)
	insertScopeTestDocument(t, db, "doc-2", dataset.ID, valid)

	ctx := WithIdentity(context.Background(), "user-1", "tenant-1")
	ids, covered, err := listReadableDocumentScope(ctx, db, []string{dataset.ID}, nil, 1)
	if err != nil {
		t.Fatalf("readable scope: %v", err)
	}
	if len(ids) != 2 {
		t.Fatalf("ids = %v, want both readable documents", ids)
	}
	if !covered {
		t.Fatal("every document row is readable, so the list covers the dataset")
	}

	ids, covered, err = listReadableDocumentScope(ctx, db, []string{dataset.ID}, []string{"doc-1"}, 1)
	if err != nil {
		t.Fatalf("readable scope with candidates: %v", err)
	}
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want the one candidate", ids)
	}
	if covered {
		t.Fatal("a candidate list narrows the set, so it must not prove coverage")
	}
}
