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
	"fmt"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/entity"
)

func TestFileDAO_GetSubtreeIDsUsesBatchedParentLookupWithoutFullTenantScan(t *testing.T) {
	db, rec := openLookupIndexTestDB(t, &entity.File{})
	seedFileTree(t, db)
	// Seed a cyclic link inside another branch to confirm cycle safety too.
	testFile(t, db, "cyc-a", "dirA", "t1", "cyc-a", "folder")
	if err := db.Model(&entity.File{}).Where("id = ?", "dirA").Update("parent_id", "root").Error; err != nil {
		t.Fatalf("update dirA: %v", err)
	}
	// Create a self-looping subfolder inside dirA.
	testFile(t, db, "loop", "cyc-a", "t1", "loop", "folder")
	if err := db.Model(&entity.File{}).Where("id = ?", "cyc-a").Update("parent_id", "loop").Error; err != nil {
		t.Fatalf("wire cycle: %v", err)
	}
	// Put a real folder under dirA plus many unrelated files under other.
	for i := range 20 {
		testFile(t, db, fmt.Sprintf("unrelated-%d", i), "other", "t1", fmt.Sprintf("noise-%d.pdf", i), "doc")
	}

	d := NewFileDAO()
	rec.queries = nil
	ids, err := d.GetSubtreeIDs(t.Context(), db, "t1", "dirA")
	if err != nil {
		t.Fatalf("GetSubtreeIDs: %v", err)
	}
	slices.Sort(ids)
	want := []string{"dirA", "f-deep", "subB"}
	if !slices.Equal(ids, want) {
		t.Fatalf("GetSubtreeIDs(dirA) = %v, want %v", ids, want)
	}
	if len(rec.queries) == 0 {
		t.Fatal("expected parent_id BFS queries")
	}
	for _, q := range rec.queries {
		upper := strings.ToUpper(q)
		if !strings.Contains(upper, "PARENT_ID IN") {
			t.Fatalf("GetSubtreeIDs issued unscoped tenant scan instead of parent_id IN BFS: %s", q)
		}
	}

	// Verify cycle termination when starting directly inside a cycle.
	cycleIDs, err := d.GetSubtreeIDs(t.Context(), db, "t1", "cyc-a")
	if err != nil {
		t.Fatalf("GetSubtreeIDs(cycle): %v", err)
	}
	slices.Sort(cycleIDs)
	if !slices.Equal(cycleIDs, []string{"cyc-a", "loop"}) {
		t.Fatalf("GetSubtreeIDs(cycle) = %v, want [cyc-a loop]", cycleIDs)
	}
}

func TestFileDAO_GetByPfID_KeywordsFiltersOnlyFolderParentIDs(t *testing.T) {
	db, rec := openLookupIndexTestDB(t, &entity.File{})
	seedFileTree(t, db)
	for i := range 25 {
		testFile(t, db, fmt.Sprintf("leaf-%02d", i), "dirA", "t1", fmt.Sprintf("report-%02d.pdf", i), "doc")
	}

	d := NewFileDAO()
	rec.queries = nil
	files, total, err := d.GetByPfID(t.Context(), db, "t1", "dirA", 1, 50, []OrderTerm{{Column: "name"}}, "report", false)
	if err != nil {
		t.Fatalf("GetByPfID: %v", err)
	}
	if total != 25 || len(files) != 25 {
		t.Fatalf("total=%d len=%d, want 25/25", total, len(files))
	}

	foundMainQuery := false
	for _, q := range rec.queries {
		upper := strings.ToUpper(q)
		if strings.Contains(upper, "LOWER(NAME) LIKE") {
			foundMainQuery = true
			if strings.Contains(q, "leaf-00") {
				t.Fatalf("keyword search IN clause included leaf file IDs instead of folders only: %s", q)
			}
		}
	}
	if !foundMainQuery {
		t.Fatalf("expected keyword LIKE query in %v", rec.queries)
	}
}
