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

package infinity

import (
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	infinity "github.com/infiniflow/infinity-go-sdk"

	"ragflow/internal/utility"
)

func loadMappingSchema(t *testing.T, name string) *orderedFields {
	t.Helper()
	path, err := utility.FindConfFileInProject(name)
	if err != nil || path == nil {
		t.Fatalf("locate %s: %v", name, err)
	}
	data, err := os.ReadFile(*path)
	if err != nil {
		t.Fatalf("read %s: %v", *path, err)
	}
	var schema orderedFields
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatalf("parse %s: %v", *path, err)
	}
	return &schema
}

// fakeColumnAdder records the AddColumns calls a reconcile makes and fails
// them on demand.
type fakeColumnAdder struct {
	calls   int
	added   []string
	defs    []infinity.ColumnDefinition
	failErr error
}

func (f *fakeColumnAdder) AddColumns(columnDefs infinity.TableSchema) (interface{}, error) {
	f.calls++
	for _, def := range columnDefs {
		if def == nil {
			continue
		}
		f.added = append(f.added, def.Name)
		f.defs = append(f.defs, *def)
	}
	if f.failErr != nil {
		return nil, f.failErr
	}
	return nil, nil
}

// TestReconcileMediaOrdinalColumnsUsesSelectedMappingDefinitions pins that
// the reconcile follows the configured mapping: it adds only the ordinal
// columns that mapping declares and uses that mapping's definition, never the
// hard-coded column set. A custom mapping that omits an ordinal must leave
// the physical schema and the stored row untouched for that field.
func TestReconcileMediaOrdinalColumnsUsesSelectedMappingDefinitions(t *testing.T) {
	t.Run("custom mapping declares one ordinal", func(t *testing.T) {
		schema := &orderedFields{
			Keys: []string{"slide_number"},
			Fields: map[string]fieldInfo{
				"slide_number": {Type: "varchar", Default: "0"},
			},
		}
		adder := &fakeColumnAdder{}
		chunks := []map[string]interface{}{{"id": "c1", "slide_number": 2, "media_order": 3}}

		err := (&Engine{}).reconcileMediaOrdinalColumns(adder, schema, chunks, map[string]bool{}, func(string) (bool, error) {
			return false, nil
		})
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		if len(adder.added) != 1 || adder.added[0] != "slide_number" {
			t.Fatalf("added columns = %v, want [slide_number]", adder.added)
		}
		if added := adder.defs[0]; added.DataType != "varchar" || added.Default != "0" {
			t.Fatalf("added definition = %+v, want the mapping's varchar/\"0\" definition", added)
		}
	})

	t.Run("bundled mapping declares both", func(t *testing.T) {
		schema := loadMappingSchema(t, "infinity_mapping.json")
		adder := &fakeColumnAdder{}
		chunks := []map[string]interface{}{{"id": "c1", "slide_number": 2, "media_order": 3}}

		err := (&Engine{}).reconcileMediaOrdinalColumns(adder, schema, chunks, map[string]bool{}, func(string) (bool, error) {
			return false, nil
		})
		if err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		if len(adder.added) != 2 {
			t.Fatalf("added columns = %v, want slide_number and media_order", adder.added)
		}
		for _, def := range adder.defs {
			declared, ok := schema.Fields[def.Name]
			if !ok {
				t.Fatalf("%s is not declared in conf/infinity_mapping.json", def.Name)
			}
			if def.DataType != declared.Type || def.Default != declared.Default {
				t.Errorf("%s reconcile definition = %+v, mapping declares %+v", def.Name, def, declared)
			}
		}
	})

	t.Run("skill mapping declares neither", func(t *testing.T) {
		schema := loadMappingSchema(t, "skill_infinity_mapping.json")
		adder := &fakeColumnAdder{}
		chunks := []map[string]interface{}{{"id": "c1", "slide_number": 2, "media_order": 3}}

		if err := (&Engine{}).reconcileMediaOrdinalColumns(adder, schema, chunks, map[string]bool{}, func(string) (bool, error) {
			return false, nil
		}); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		if adder.calls != 0 {
			t.Fatalf("AddColumns called %d times for a mapping without ordinals, want 0", adder.calls)
		}
	})
}

// TestReconcileInsertMediaOrdinalsHonorsConfiguredMapping runs the insert
// path's mapping selection: a dataset configured with infinity.mapping_file_name
// pointing at a schema that omits an ordinal must not add that column even
// when the batch carries it, while an ordinal the mapping declares is added
// with the mapping's definition.
func TestReconcileInsertMediaOrdinalsHonorsConfiguredMapping(t *testing.T) {
	dir := t.TempDir()
	confDir := filepath.Join(dir, "conf")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mapping := `{"slide_number": {"type": "varchar", "default": "0"}}`
	if err := os.WriteFile(filepath.Join(confDir, "custom_infinity_mapping.json"), []byte(mapping), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RAG_PROJECT_BASE", dir)

	engine := &Engine{mappingFileName: "custom_infinity_mapping.json"}
	adder := &fakeColumnAdder{}
	chunks := []map[string]interface{}{{"id": "c1", "slide_number": 2, "media_order": 3}}
	err := engine.reconcileInsertMediaOrdinals(adder, "ragflow_tenant", "kb1", chunks, map[string]bool{}, func(string) (bool, error) {
		return false, nil
	})
	if err != nil {
		t.Fatalf("reconcileInsertMediaOrdinals: %v", err)
	}
	if len(adder.added) != 1 || adder.added[0] != "slide_number" {
		t.Fatalf("added columns = %v, want only the declared slide_number", adder.added)
	}
	if adder.defs[0].DataType != "varchar" || adder.defs[0].Default != "0" {
		t.Fatalf("added definition = %+v, want the custom mapping's definition", adder.defs[0])
	}

	t.Run("mapping omits both ordinals", func(t *testing.T) {
		dir := t.TempDir()
		confDir := filepath.Join(dir, "conf")
		if err := os.MkdirAll(confDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(confDir, "custom_infinity_mapping.json"), []byte(`{"id": {"type": "varchar", "default": ""}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("RAG_PROJECT_BASE", dir)

		adder := &fakeColumnAdder{}
		err := (&Engine{mappingFileName: "custom_infinity_mapping.json"}).reconcileInsertMediaOrdinals(adder, "ragflow_tenant", "kb1", chunks, map[string]bool{}, func(string) (bool, error) {
			return false, nil
		})
		if err != nil {
			t.Fatalf("reconcileInsertMediaOrdinals: %v", err)
		}
		if adder.calls != 0 {
			t.Fatalf("AddColumns called %d times for a mapping omitting both ordinals, want 0", adder.calls)
		}
	})
}

// TestReconcileMediaOrdinalColumnsAddsMissingColumns pins that the reconcile
// adds exactly the missing ordinal columns the batch carries and leaves the
// existing ones alone.
func TestReconcileMediaOrdinalColumnsAddsMissingColumns(t *testing.T) {
	schema := &orderedFields{
		Keys: []string{"slide_number", "media_order"},
		Fields: map[string]fieldInfo{
			"slide_number": {Type: "integer", Default: 0},
			"media_order":  {Type: "integer", Default: 0},
		},
	}
	adder := &fakeColumnAdder{}
	chunks := []map[string]interface{}{{"id": "c1", "media_order": 2}}

	err := (&Engine{}).reconcileMediaOrdinalColumns(adder, schema, chunks, map[string]bool{"slide_number": true}, func(string) (bool, error) {
		return false, nil
	})
	if err != nil {
		t.Fatalf("reconcile: %v", err)
	}
	if len(adder.added) != 1 || adder.added[0] != "media_order" {
		t.Fatalf("added columns = %v, want [media_order]", adder.added)
	}
}

// TestReconcileMediaOrdinalColumnsSkipsBatchesWithoutOrdinals pins that only a
// batch carrying slide_number/media_order reconciles the columns onto the
// table.
func TestReconcileMediaOrdinalColumnsSkipsBatchesWithoutOrdinals(t *testing.T) {
	adder := &fakeColumnAdder{}
	chunks := []map[string]interface{}{{"id": "c1"}}

	if err := (&Engine{}).reconcileMediaOrdinalColumns(adder, loadMappingSchema(t, "infinity_mapping.json"), chunks, map[string]bool{}, nil); err != nil {
		t.Fatalf("a batch without ordinal columns must not reconcile: %v", err)
	}
	if adder.calls != 0 {
		t.Fatalf("AddColumns called %d times, want 0", adder.calls)
	}
}

// TestReconcileMediaOrdinalColumnsAbortsOnFailure pins that a failed ordinal
// reconcile aborts the write instead of being logged and ignored: the insert
// that follows rejects a batch naming an undeclared column, so continuing
// would drop the matching rows on the delete and only then fail (#20500).
func TestReconcileMediaOrdinalColumnsAbortsOnFailure(t *testing.T) {
	schema := loadMappingSchema(t, "infinity_mapping.json")
	adder := &fakeColumnAdder{failErr: errors.New("add columns failed")}
	chunks := []map[string]interface{}{{"id": "c1", "slide_number": 1}}

	err := (&Engine{}).reconcileMediaOrdinalColumns(adder, schema, chunks, map[string]bool{}, func(string) (bool, error) {
		return false, nil
	})
	if err == nil {
		t.Fatal("a failed reconcile must abort the write, not be swallowed")
	}
	if !strings.Contains(err.Error(), "add columns failed") {
		t.Fatalf("error %q must wrap the AddColumns failure", err)
	}
	if adder.calls != 1 {
		t.Fatalf("AddColumns called %d times, want 1", adder.calls)
	}
}

// TestReconcileMediaOrdinalColumnsClassifiesTransportFailures pins the decision
// the connection eviction keys on. A reconcile that failed at the transport
// level leaves the socket with an incomplete Thrift exchange, so the caller
// must be able to tell that from the error the reconcile returns and drop the
// pooled connection. An ordinary schema failure must not be classified as a
// transport failure: the connection is still healthy and must survive it.
func TestReconcileMediaOrdinalColumnsClassifiesTransportFailures(t *testing.T) {
	tests := []struct {
		name        string
		addErr      error
		wantConnErr bool
	}{
		{
			name:        "infinity EOF",
			addErr:      errors.New("InfinityException(7018, Failed to execute query: EOF)"),
			wantConnErr: true,
		},
		{
			name:        "thrift transport failure",
			addErr:      errors.New("TProtocolException: transport is not open"),
			wantConnErr: true,
		},
		{
			name:        "schema rejection",
			addErr:      errors.New("add columns failed"),
			wantConnErr: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			schema := loadMappingSchema(t, "infinity_mapping.json")
			adder := &fakeColumnAdder{failErr: tc.addErr}
			chunks := []map[string]interface{}{{"id": "c1", "slide_number": 1}}
			rechecks := 0

			err := (&Engine{}).reconcileMediaOrdinalColumns(adder, schema, chunks, map[string]bool{}, func(string) (bool, error) {
				rechecks++
				return false, nil
			})
			if err == nil {
				t.Fatal("a failed reconcile must return the AddColumns error")
			}
			if !strings.Contains(err.Error(), tc.addErr.Error()) {
				t.Fatalf("error %q must wrap the AddColumns failure", err)
			}
			if got := isConnectionLevelError(err); got != tc.wantConnErr {
				t.Fatalf("isConnectionLevelError(%q) = %v, want %v", err, got, tc.wantConnErr)
			}
			if tc.wantConnErr && rechecks != 0 {
				t.Fatalf("rechecked the live schema %d times after a transport failure, want 0", rechecks)
			}
		})
	}
}

// TestReconcileMediaOrdinalColumnsToleratesConcurrentAddition pins the
// concurrent-add race: when another writer adds the missing columns after
// this request read the schema and before its AddColumns reaches Infinity,
// Infinity rejects the duplicate column. The write must re-read the live
// schema and succeed if the columns are now present instead of returning the
// duplicate-column error.
func TestReconcileMediaOrdinalColumnsToleratesConcurrentAddition(t *testing.T) {
	schema := loadMappingSchema(t, "infinity_mapping.json")
	chunks := []map[string]interface{}{{"id": "c1", "slide_number": 1, "media_order": 2}}
	duplicateErr := errors.New("InfinityException(3013, Duplicate column name: slide_number)")

	t.Run("all required columns are now live", func(t *testing.T) {
		adder := &fakeColumnAdder{failErr: duplicateErr}
		var rechecked []string
		err := (&Engine{}).reconcileMediaOrdinalColumns(adder, schema, chunks, map[string]bool{}, func(name string) (bool, error) {
			rechecked = append(rechecked, name)
			return true, nil
		})
		if err != nil {
			t.Fatalf("a concurrent successful addition must be tolerated, got: %v", err)
		}
		if adder.calls != 1 {
			t.Fatalf("AddColumns called %d times, want 1", adder.calls)
		}
		if len(rechecked) != 2 {
			t.Fatalf("live schema rechecked for %v, want both ordinal columns", rechecked)
		}
	})

	t.Run("a required column is still missing", func(t *testing.T) {
		adder := &fakeColumnAdder{failErr: duplicateErr}
		err := (&Engine{}).reconcileMediaOrdinalColumns(adder, schema, chunks, map[string]bool{}, func(name string) (bool, error) {
			return name == "slide_number", nil
		})
		if err == nil {
			t.Fatal("a still-missing column must keep the reconcile error")
		}
		if !strings.Contains(err.Error(), duplicateErr.Error()) {
			t.Fatalf("error %q must wrap the AddColumns failure", err)
		}
	})

	t.Run("live schema check fails", func(t *testing.T) {
		adder := &fakeColumnAdder{failErr: duplicateErr}
		err := (&Engine{}).reconcileMediaOrdinalColumns(adder, schema, chunks, map[string]bool{}, func(string) (bool, error) {
			return false, errors.New("ShowColumns failed")
		})
		if err == nil {
			t.Fatal("a failed live schema check must keep the reconcile error")
		}
	})
}

// TestParserIDFromChunks pins the table-parser detection that gates the
// chunk_data column reconcile: only a batch that carries chunk_data needs the
// parser-specific column, and any position in the batch counts (a mixed batch
// still writes chunk_data on the rows that have it).
func TestParserIDFromChunks(t *testing.T) {
	var nilMap map[string]interface{}

	tests := []struct {
		name   string
		chunks []map[string]interface{}
		want   string
	}{
		{name: "no chunks", chunks: nil, want: ""},
		{name: "plain chunk", chunks: []map[string]interface{}{{"id": "c1"}}, want: ""},
		{name: "nil chunk_data", chunks: []map[string]interface{}{{"chunk_data": nil}}, want: ""},
		{name: "typed nil chunk_data", chunks: []map[string]interface{}{{"chunk_data": nilMap}}, want: ""},
		{name: "empty chunk_data", chunks: []map[string]interface{}{{"chunk_data": map[string]interface{}{}}}, want: "table"},
		{
			name:   "table chunk after a plain chunk",
			chunks: []map[string]interface{}{{"id": "c1"}, {"chunk_data": map[string]interface{}{"rows": []interface{}{}}}},
			want:   "table",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parserIDFromChunks(tc.chunks); got != tc.want {
				t.Fatalf("parserIDFromChunks() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestBatchNeedsMediaOrdinalColumns pins the gate for the media ordinal
// reconcile on the insert path: only a batch that actually carries
// slide_number or media_order (the PPTX slide/image rows) should reconcile
// the columns onto a legacy table, in any batch position.
func TestBatchNeedsMediaOrdinalColumns(t *testing.T) {
	tests := []struct {
		name   string
		chunks []map[string]interface{}
		want   bool
	}{
		{name: "no chunks", chunks: nil, want: false},
		{name: "plain chunk", chunks: []map[string]interface{}{{"id": "c1"}}, want: false},
		{name: "slide row", chunks: []map[string]interface{}{{"slide_number": 3}}, want: true},
		{name: "image row", chunks: []map[string]interface{}{{"media_order": 2}}, want: true},
		{
			name: "slide row after a plain chunk",
			chunks: []map[string]interface{}{
				{"id": "c1"},
				{"id": "c2", "slide_number": 1},
			},
			want: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := batchNeedsMediaOrdinalColumns(tc.chunks); got != tc.want {
				t.Fatalf("batchNeedsMediaOrdinalColumns() = %v, want %v", got, tc.want)
			}
		})
	}
}

// insertChunksWriteOrder reports where InsertChunks guards the media ordinal
// reconcile relative to the delete of the rows with the same ids, and whether
// the reconcile error aborts the write. The offsets are byte positions in
// chunk.go; a zero offset means the construct was not found.
func insertChunksWriteOrder(t *testing.T) (reconcileOffset, deleteOffset int, abortsOnError bool) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "chunk.go", nil, 0)
	if err != nil {
		t.Fatalf("parse chunk.go: %v", err)
	}

	var insert *ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if ok && fn.Name.Name == "InsertChunks" {
			insert = fn
			break
		}
	}
	if insert == nil {
		t.Fatal("chunk.go does not declare InsertChunks")
	}

	ast.Inspect(insert.Body, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.IfStmt:
			if !callsMethod(node, "reconcileInsertMediaOrdinals") {
				return true
			}
			reconcileOffset = fset.Position(node.Pos()).Offset
			for _, stmt := range node.Body.List {
				ret, ok := stmt.(*ast.ReturnStmt)
				if !ok {
					continue
				}
				for _, res := range ret.Results {
					if ident, ok := res.(*ast.Ident); ok && ident.Name == "err" {
						abortsOnError = true
					}
				}
			}
		case *ast.AssignStmt:
			if callsTableDelete(node) {
				deleteOffset = fset.Position(node.Pos()).Offset
			}
		}
		return true
	})
	return reconcileOffset, deleteOffset, abortsOnError
}

// callsTableDelete reports whether the node contains a call to table.Delete.
func callsTableDelete(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Delete" {
			return true
		}
		if recv, ok := sel.X.(*ast.Ident); ok && recv.Name == "table" {
			found = true
		}
		return true
	})
	return found
}

// callsMethod reports whether the node contains a call to the named method.
func callsMethod(node ast.Node, method string) bool {
	found := false
	ast.Inspect(node, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == method {
			found = true
		}
		return true
	})
	return found
}

// TestInsertChunksReconcilesBeforeDeleting is the caller-level regression
// test for the insert path: the media ordinal reconcile must run before the
// delete of the rows with the same ids, and its error must abort the write.
//
// The insert path holds a real *infinity.Table from db.GetTable, so an
// AddColumns failure cannot be produced without a live Infinity instance.
// This test reads chunk.go instead and pins the two properties the caller
// depends on: a change that ignores the reconcile error, or that moves the
// delete ahead of the reconcile, fails here.
//
// The order matters because of what a failed reconcile means: the batch still
// names an undeclared ordinal column, so the insert below fails anyway —
// after the delete has already dropped the matching rows (#20500).
func TestInsertChunksReconcilesBeforeDeleting(t *testing.T) {
	reconcileOffset, deleteOffset, abortsOnError := insertChunksWriteOrder(t)

	if reconcileOffset == 0 {
		t.Fatal("InsertChunks does not guard the media ordinal reconcile with an if statement")
	}
	if !abortsOnError {
		t.Error("InsertChunks must return the reconcile error instead of continuing")
	}
	if deleteOffset == 0 {
		t.Fatal("InsertChunks does not delete the rows with the same ids")
	}
	if reconcileOffset > deleteOffset {
		t.Errorf("the media ordinal reconcile (offset %d) must run before the delete (offset %d): a failed reconcile leaves the batch naming an undeclared column, so the insert would fail after the delete already dropped the matching rows (#20500)",
			reconcileOffset, deleteOffset)
	}
}
