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

package dao

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"
)

func openMetadataFieldDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger(), TranslateError: true})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.DatasetMetadataField{}, &entity.DatasetMetadataCheck{}); err != nil {
		t.Fatalf("migrate dataset metadata fields: %v", err)
	}
	return db
}

func TestDatasetMetadataFieldInsertIsIdempotent(t *testing.T) {
	// Two writers can declare the same key at the same time. The primary key on
	// (kb_id, metadata_key) makes one declaration win; the second insert must not
	// rewrite it, because a type change is an explicit operation, not a side
	// effect of writing a value in another shape.
	db := openMetadataFieldDB(t)
	dao := NewDatasetMetadataFieldDAO()

	first := &entity.DatasetMetadataField{TenantID: "tenant-1", KBID: "kb-1", Key: "character", Type: "string"}
	if _, err := dao.InsertIfAbsent(t.Context(), db, []*entity.DatasetMetadataField{first}); err != nil {
		t.Fatalf("insert first: %v", err)
	}

	second := &entity.DatasetMetadataField{TenantID: "tenant-1", KBID: "kb-1", Key: "character", Type: "number"}
	if _, err := dao.InsertIfAbsent(t.Context(), db, []*entity.DatasetMetadataField{second}); err != nil {
		t.Fatalf("insert second: %v", err)
	}

	types, err := dao.GetTypesByKB(t.Context(), db, "kb-1", nil)
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if types["character"] != "string" {
		t.Fatalf("character = %q, want the first declaration (string) to survive", types["character"])
	}
}

func TestDatasetMetadataFieldDeleteByKeysIsScoped(t *testing.T) {
	// A delete that clears a dataset's last value of a field drops that field's
	// row. Only the named keys of the named dataset may go: another key of the
	// same dataset and the same key of another dataset are different contracts.
	db := openMetadataFieldDB(t)
	dao := NewDatasetMetadataFieldDAO()
	if _, err := dao.InsertIfAbsent(t.Context(), db, []*entity.DatasetMetadataField{
		{TenantID: "tenant-1", KBID: "kb-1", Key: "character", Type: "list"},
		{TenantID: "tenant-1", KBID: "kb-1", Key: "year", Type: "number"},
		{TenantID: "tenant-1", KBID: "kb-2", Key: "character", Type: "string"},
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	if err := dao.DeleteByKeys(t.Context(), db, "kb-1", []string{"character"}); err != nil {
		t.Fatalf("DeleteByKeys: %v", err)
	}

	types, err := dao.GetTypesByKB(t.Context(), db, "kb-1", nil)
	if err != nil {
		t.Fatalf("GetTypesByKB kb-1: %v", err)
	}
	if _, ok := types["character"]; ok {
		t.Fatalf("types = %#v, want kb-1's character row gone", types)
	}
	if types["year"] != "number" {
		t.Fatalf("types = %#v, want kb-1's year row kept", types)
	}

	types, err = dao.GetTypesByKB(t.Context(), db, "kb-2", nil)
	if err != nil {
		t.Fatalf("GetTypesByKB kb-2: %v", err)
	}
	if types["character"] != "string" {
		t.Fatalf("types = %#v, want kb-2's character row kept", types)
	}

	// No keys is a no-op, not a mistake: the caller may have an empty drop set.
	if err := dao.DeleteByKeys(t.Context(), db, "kb-1", nil); err != nil {
		t.Fatalf("DeleteByKeys with no keys: %v", err)
	}
}

func TestDatasetMetadataFieldReadsAreScoped(t *testing.T) {
	db := openMetadataFieldDB(t)
	dao := NewDatasetMetadataFieldDAO()
	if _, err := dao.InsertIfAbsent(t.Context(), db, []*entity.DatasetMetadataField{
		{TenantID: "tenant-1", KBID: "kb-1", Key: "character", Type: "string"},
		{TenantID: "tenant-1", KBID: "kb-1", Key: "year", Type: "number"},
		{TenantID: "tenant-1", KBID: "kb-2", Key: "character", Type: "list"},
	}); err != nil {
		t.Fatalf("insert: %v", err)
	}

	// One dataset's type must not answer for another dataset's same key: the type
	// is a per-dataset contract.
	types, err := dao.GetTypesByKB(t.Context(), db, "kb-2", []string{"character"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if len(types) != 1 || types["character"] != "list" {
		t.Fatalf("types = %#v, want only kb-2's character=list", types)
	}

	// A key filter narrows the read to the keys a write asks about.
	types, err = dao.GetTypesByKB(t.Context(), db, "kb-1", []string{"year"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if len(types) != 1 || types["year"] != "number" {
		t.Fatalf("types = %#v, want only year=number", types)
	}

	if err := dao.DeleteByKB(t.Context(), db, "kb-1"); err != nil {
		t.Fatalf("DeleteByKB: %v", err)
	}
	types, err = dao.GetTypesByKB(t.Context(), db, "kb-1", nil)
	if err != nil {
		t.Fatalf("GetTypesByKB after delete: %v", err)
	}
	if len(types) != 0 {
		t.Fatalf("types = %#v, want kb-1's rows gone", types)
	}
}

func TestFinishCheckCommitsOnlyTheRequestItStartedFrom(t *testing.T) {
	db := openMetadataFieldDB(t)
	dao := NewDatasetMetadataFieldDAO()
	if _, err := dao.InsertIfAbsent(t.Context(), db, []*entity.DatasetMetadataField{
		{TenantID: "tenant-1", KBID: "kb-1", Key: "status", Type: "string"},
	}); err != nil {
		t.Fatal(err)
	}
	request := func() entity.DatasetMetadataCheck {
		t.Helper()
		if err := dao.RequestCheck(t.Context(), db, "kb-1"); err != nil {
			t.Fatal(err)
		}
		checks, err := dao.ListChecks(t.Context(), db, "", 10)
		if err != nil || len(checks) != 1 {
			t.Fatalf("queue = %v, %v, want one request per dataset", checks, err)
		}
		return checks[0]
	}
	verified := []entity.DatasetMetadataField{{KBID: "kb-1", Key: "status", VerifiedContract: "print"}}
	missing := []*entity.DatasetMetadataField{{TenantID: "tenant-1", KBID: "kb-1", Key: "legacy", Type: "number"}}
	status := func() string {
		t.Helper()
		rows, err := dao.ListByKBs(t.Context(), db, []string{"kb-1"}, []string{"status"})
		if err != nil || len(rows) != 1 {
			t.Fatalf("rows = %v, %v", rows, err)
		}
		return rows[0].VerifiedContract
	}

	stale := request()
	if err := dao.ClearVerified(t.Context(), db, "kb-1", []string{"status"}); err != nil {
		t.Fatal(err)
	}
	if finished, err := dao.FinishCheck(t.Context(), db, stale, missing, verified); err != nil || finished {
		t.Fatalf("a renewed request: finished=%v err=%v", finished, err)
	}
	types, _ := dao.GetTypesByKB(t.Context(), db, "kb-1", nil)
	if _, ok := types["legacy"]; ok || status() != "" {
		t.Fatal("a stale check wrote its result")
	}

	if finished, err := dao.FinishCheck(t.Context(), db, request(), missing, verified); err != nil || !finished {
		t.Fatalf("a current request: finished=%v err=%v", finished, err)
	}
	types, _ = dao.GetTypesByKB(t.Context(), db, "kb-1", nil)
	pending, _ := dao.PendingChecks(t.Context(), db, []string{"kb-1"})
	if types["legacy"] != "number" || status() != "print" || pending["kb-1"] {
		t.Fatalf("types=%v status=%q pending=%v", types, status(), pending)
	}
}
