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

//go:build integration
// +build integration

package nlp

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	"ragflow/internal/server"
	"ragflow/internal/service/nav"
)

// repoRootOf walks up from the package directory to the repository root (the
// dir containing go.mod). Kept local to this test package so it needs no shared
// helper from another package.
func repoRootOf(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("repository root (go.mod) not found above cwd")
		}
		dir = parent
	}
}

// findNavRow reads the nav row for a doc directly from the document engine.
func findNavRow(t *testing.T, tenantID, kbID, docID string) map[string]interface{} {
	t.Helper()
	de := engine.Get()
	if de == nil {
		t.Skip("no live document engine")
	}
	idx := "ragflow_" + tenantID
	// The nav row's role marker is type_kwd (nav_doc/nav_cluster). Since the #20587
	// field-name refactor compile_kwd carries the real compilation kind
	// ("tree"/"page_index"), so it is no longer the selector that scopes nav rows.
	req := &types.SearchRequest{
		IndexNames: []string{idx},
		// KbIDs is what lets the engine resolve the per-KB table on Infinity
		// (ragflow_<tenant>_<kb>); without it the read matches no table and the
		// row is never found. ES keys on the tenant index alone, so it is inert
		// there.
		KbIDs:        []string{kbID},
		Filter:       map[string]interface{}{"doc_id": []string{docID}, "type_kwd": []string{"nav_doc"}},
		SelectFields: []string{"available_int", "compile_kwd", "type_kwd"},
		Limit:        10,
	}
	res, err := de.Search(t.Context(), req)
	if err != nil {
		t.Fatalf("search nav row: %v", err)
	}
	for _, row := range res.Chunks {
		return row
	}
	t.Fatalf("no nav row found for doc %s", docID)
	return nil
}

// TestDatasetNav_AvailableIntZero_Isolation is an integration test against a real
// ES/Infinity backend (requires conf/service_conf.yaml + a live document store).
// It verifies acceptance criterion #6: a nav row written with available_int=0 is
// invisible to the default retriever (which filters available_int=1) but IS
// reachable through NavService.Search.
//
// Run with: bash build.sh --test-integration ./internal/service/nlp/...
//
// Runs in the integration CI job (infinity). The nav row's role marker is
// type_kwd (nav_doc/nav_cluster); compile_kwd carries the real compilation kind
// ("tree"/"page_index") since the #20587 field-name refactor, so the row is
// located and asserted by type_kwd.
func TestDatasetNav_AvailableIntZero_Isolation(t *testing.T) {
	common.InitLogger("info", common.FileOutput{}, "")
	configPath := filepath.Join(repoRootOf(t), "conf", "service_conf.yaml")
	if err := server.Init(configPath); err != nil {
		t.Fatalf("init service config: %v", err)
	}
	if err := engine.InitDocEngine(context.Background()); err != nil {
		t.Fatalf("init document engine: %v", err)
	}
	if engine.Get() == nil {
		t.Skip("no live document engine configured")
	}

	tenantID := "navint_t1"
	kbID := "navint_kb1"
	docID := "navint_doc1"

	ns := NewNavService(stubNavEmbedder{})
	if err := ns.UpsertDoc(t.Context(), nav.UpsertDocInput{
		TenantID: tenantID, KbID: kbID, DocID: docID, Summary: "rocket propulsion integration evidence",
	}); err != nil {
		t.Fatalf("upsert nav doc: %v", err)
	}
	t.Cleanup(func() { _ = ns.RemoveDoc(context.Background(), tenantID, kbID, docID) })

	// NavService.Search must find the nav row (reads nav rows directly).
	hits, err := ns.Search(t.Context(), tenantID, kbID, "rocket propulsion", nil, nil, 5)
	if err != nil {
		t.Fatalf("nav search: %v", err)
	}
	if len(hits) == 0 {
		t.Fatal("NavService.Search returned no hits; nav row is not reachable")
	}

	// The written nav row must be a nav_doc with available_int=0, so the default
	// retriever (available_int=1 filter) will not surface it.
	row := findNavRow(t, tenantID, kbID, docID)
	// type_kwd may come back list-wrapped by the engine, so use firstStrOrSlice.
	if tk := firstStrOrSlice(row["type_kwd"]); tk != "nav_doc" {
		t.Errorf("nav row type_kwd = %q, want nav_doc", tk)
	}
	avail := intValue(row["available_int"])
	if avail != 0 {
		t.Errorf("nav row available_int = %d, want 0 (so it is hidden from the default retriever)", avail)
	}
}

// firstStrOrSlice returns the first string of a value that may be a plain string
// or a list-wrapped string (engine fields are often returned as []interface{}).
func firstStrOrSlice(v interface{}) string {
	switch tv := v.(type) {
	case string:
		return tv
	case []string:
		if len(tv) > 0 {
			return tv[0]
		}
	case []interface{}:
		if len(tv) > 0 {
			if s, ok := tv[0].(string); ok {
				return s
			}
		}
	}
	return ""
}
