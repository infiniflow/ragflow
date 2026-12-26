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

// These tests exercise the deterministic SQL builders and value codecs. They
// need no live SereneDB, matching the pure-unit-test style of the infinity
// engine, so they run under build.sh --test.
package serenedb

import (
	"context"
	"errors"
	"io"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/lib/pq"

	"ragflow/internal/engine/types"
	"ragflow/internal/server/config"
)

func mustContain(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Errorf("expected substring %q in:\n%s", want, got)
	}
}

func mustNotContain(t *testing.T, got, want string) {
	t.Helper()
	if strings.Contains(got, want) {
		t.Errorf("did not expect substring %q in:\n%s", want, got)
	}
}

func TestEscapeLiteral(t *testing.T) {
	cases := map[string]struct {
		in   interface{}
		want string
	}{
		"nil":    {nil, "NULL"},
		"bool":   {true, "true"},
		"int":    {7, "7"},
		"float":  {1.5, "1.5"},
		"string": {"a'b", "'a''b'"},
		"list":   {[]string{"x", "y"}, `'["x","y"]'`},
	}
	for name, c := range cases {
		if got := escapeLiteral(c.in); got != c.want {
			t.Errorf("%s: escapeLiteral(%v) = %q, want %q", name, c.in, got, c.want)
		}
	}
}

func TestBuildFiltersArrayUsesListContains(t *testing.T) {
	got := buildFilters(map[string]interface{}{"tag_kwd": []interface{}{"a", "b"}})
	if len(got) != 1 {
		t.Fatalf("want 1 filter, got %v", got)
	}
	mustContain(t, got[0], "list_contains(tag_kwd, 'a')")
	mustContain(t, got[0], " OR ")
	mustContain(t, got[0], "list_contains(tag_kwd, 'b')")
}

func TestBuildFiltersKnowledgeGraphCompatibility(t *testing.T) {
	got := buildFilters(map[string]interface{}{"knowledge_graph_kwd": []string{"entity", "relation"}})
	want := "(type_kwd IN ('entity', 'relation') OR knowledge_graph_kwd IN ('entity', 'relation'))"
	if len(got) != 1 || got[0] != want {
		t.Fatalf("graph filter = %v, want %q", got, want)
	}
}

func TestBuildFiltersScalarAndIn(t *testing.T) {
	scalar := buildFilters(map[string]interface{}{"doc_id": "d1"})
	if len(scalar) != 1 || scalar[0] != "doc_id = 'd1'" {
		t.Errorf("scalar filter = %v", scalar)
	}
	in := buildFilters(map[string]interface{}{"doc_id": []interface{}{"a", "b"}})
	if len(in) != 1 || in[0] != "doc_id IN ('a', 'b')" {
		t.Errorf("IN filter = %v", in)
	}
}

func TestBuildFiltersExists(t *testing.T) {
	ex := buildFilters(map[string]interface{}{"exists": "img_id"})
	if len(ex) != 1 || ex[0] != "img_id IS NOT NULL" {
		t.Errorf("exists = %v", ex)
	}
	mn := buildFilters(map[string]interface{}{"must_not": map[string]interface{}{"exists": "img_id"}})
	if len(mn) != 1 || mn[0] != "img_id IS NULL" {
		t.Errorf("must_not exists = %v", mn)
	}
}

func TestBuildFiltersSkipsUnknownAndEmpty(t *testing.T) {
	got := buildFilters(map[string]interface{}{"not_a_column": "x", "doc_id": ""})
	if len(got) != 0 {
		t.Errorf("expected no filters, got %v", got)
	}
}

func TestStripESQuery(t *testing.T) {
	got := stripESQuery(`(auto^0.5) (ptr^0.4) "auto _"^0.9 auto`)
	// boosts and punctuation removed; tokens de-duplicated preserving order.
	if got != "auto ptr _" {
		t.Errorf("stripESQuery = %q", got)
	}
}

func TestL2NormalizeUnitLength(t *testing.T) {
	out := l2Normalize([]float64{3, 4})
	if !reflect.DeepEqual(out, []float64{0.6, 0.8}) {
		t.Errorf("l2Normalize = %v", out)
	}
	if got := l2Normalize([]float64{0, 0}); !reflect.DeepEqual(got, []float64{0, 0}) {
		t.Errorf("zero vector should pass through, got %v", got)
	}
}

func TestPrepareChunkRowKeepsHiddenParentFields(t *testing.T) {
	cols, values := prepareChunkRow(map[string]interface{}{
		"id":                  "parent-1",
		"doc_id":              "doc-1",
		"content_with_weight": "parent text",
		"mom_id":              "parent-1",
		"available_int":       0,
	}, "kb-1")

	row := make(map[string]interface{}, len(cols))
	for i, col := range cols {
		row[col] = values[i]
	}
	if row["mom_id"] != "parent-1" || row["available_int"] != 0 || row["kb_id"] != "kb-1" {
		t.Fatalf("parent row = %#v, want hidden and dataset-scoped", row)
	}
}

func TestVectorLiteralTyped(t *testing.T) {
	got := vectorLiteral([]float64{3, 4})
	mustContain(t, got, "ARRAY[0.6,0.8]::FLOAT[2]")
}

func TestParsePgArray(t *testing.T) {
	cases := map[string]struct {
		in   string
		want []string
	}{
		"simple": {"{a,b,c}", []string{"a", "b", "c"}},
		"empty":  {"{}", []string{}},
		"quoted": {`{"a,b","c"}`, []string{"a,b", "c"}},
		"nonarr": {"plain", nil},
	}
	for name, c := range cases {
		if got := parsePgArray(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: parsePgArray(%q) = %v, want %v", name, c.in, got, c.want)
		}
	}
}

func TestDecodeValue(t *testing.T) {
	if got := decodeValue("tag_kwd", []byte("{a,b}")); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("array decode = %v", got)
	}
	got := decodeValue("position_int", []byte(`{"p":1}`))
	m, ok := got.(map[string]interface{})
	if !ok || m["p"].(float64) != 1 {
		t.Errorf("json decode = %v", got)
	}
	if got := decodeValue("doc_id", []byte("d1")); got != "d1" {
		t.Errorf("scalar decode = %v", got)
	}
	if got := decodeValue("doc_id", nil); got != nil {
		t.Errorf("nil decode = %v", got)
	}
}

func TestChunkTableDDLLandmines(t *testing.T) {
	stmts := chunkTableDDL("ragflow_t1_kb1", 1024)
	joined := strings.Join(stmts, "\n")
	// dictionary must declare frequency+norm or BM25() silently scores 0.
	mustContain(t, joined, "frequency = true")
	mustContain(t, joined, "norm = true")
	// normalized shadow column indexed with ip/sq8.
	mustContain(t, joined, "q_1024_vec_n FLOAT[1024]")
	mustContain(t, joined, "q_1024_vec_n ivf (metric = 'ip', quant = 'sq8')")
	mustContain(t, joined, "optimize_top_k = 'bm25(1.2, 0.75)'")
	mustContain(t, joined, "CREATE TABLE IF NOT EXISTS ragflow_t1_kb1")
}

func TestBuildFulltextSQLSingleColumn(t *testing.T) {
	sql := buildFulltextSQL("t", "id, content_ltks", "TRUE", "hello world", 10, 0)
	mustContain(t, sql, "content_ltks @@ 'hello world'")
	mustContain(t, sql, "BM25(idx_t.tableoid)")
	mustContain(t, sql, "ORDER BY _score DESC LIMIT 10 OFFSET 0")
	// The scored branch must match one column only, never an OR across fields.
	mustNotContain(t, sql, "title_tks @@")
}

// The similarity threshold must NOT reach the WHERE clause: there it compiles to
// a radius search instead of a top-k lookup (173,001 ms vs 136 ms at k=1024 on
// 111.8M chunks). Elasticsearch applies it as a post-filter, OpenSearch drops
// it, and RAGFlow re-applies it against the hybrid score afterwards.
//
// hasVecThreshold must be SET here. Without it the fixture describes a request
// that supplied no threshold at all, so the assertion holds trivially and the
// test would still pass if buildVectorSQL started emitting the radius predicate
// for a threshold that WAS given - the only case it is meant to guard.
func TestBuildVectorSQLThresholdNotInWhere(t *testing.T) {
	pm := parsedMatch{vectorData: []float64{3, 4}, vecThreshold: 0.2, hasVecThreshold: true}
	sql := buildVectorSQL("t", "id", "TRUE", pm, 10, 5)
	mustNotContain(t, sql, ">= 0.2")
	mustContain(t, sql, "ORDER BY q_2_vec_n <#> ARRAY[0.6,0.8]::FLOAT[2] LIMIT 10 OFFSET 5")
}

func TestBuildFusionSQLShape(t *testing.T) {
	pm := parsedMatch{
		textQuery: "q", vectorData: []float64{3, 4},
		textTopN: 200, vectorTopN: 200, vectorWeight: 0.95,
	}
	sql := buildFusionSQL("t", "id, content_ltks", []string{"id", "content_ltks"}, "TRUE", pm, 0, 30)
	mustContain(t, sql, "s / NULLIF(MAX(s) OVER (), 0) AS sn") // window-fn normalization over the whole tenant table
	mustContain(t, sql, "FULL OUTER JOIN vec v ON l.id = v.id")
	mustContain(t, sql, "COALESCE(l.sn, 0) * 0.05 + COALESCE(v.sim, 0) * 0.95 AS fs")
	mustContain(t, sql, "f.fs + COALESCE(t.pagerank_fea, 0) / 100.0 AS _score")
	mustContain(t, sql, "ORDER BY _score DESC")
	mustContain(t, sql, "content_ltks @@ 'q'")
	mustContain(t, sql, "t.id, t.content_ltks") // output fields prefixed with t.
}

func TestBuildFusionSQLThresholdFiltersAfterLimit(t *testing.T) {
	pm := parsedMatch{
		textQuery: "q", vectorData: []float64{3, 4},
		textTopN: 200, vectorTopN: 200, vectorWeight: 0.95,
		vecThreshold: 0.2, hasVecThreshold: true,
	}
	sql := buildFusionSQL("t", "id", []string{"id"}, "TRUE", pm, 0, 30)
	// Applied to the already-limited candidates, so the IVF scan still returns top-k...
	mustContain(t, sql, "LIMIT 200) c WHERE sim >= 0.2")
	// ...and never as a radius predicate on the scan itself.
	mustNotContain(t, sql, "AS sim\n    FROM idx_t WHERE TRUE AND")
}

func TestBuildFusionSQLNoThresholdStillExcludesNulls(t *testing.T) {
	pm := parsedMatch{
		textQuery: "q", vectorData: []float64{3, 4},
		textTopN: 200, vectorTopN: 200, vectorWeight: 0.95,
	}
	sql := buildFusionSQL("t", "id", []string{"id"}, "TRUE", pm, 0, 30)
	mustNotContain(t, sql, "WHERE sim >=")
	// COALESCE(v.sim, 0) would otherwise score a vectorless row as zero.
	mustContain(t, sql, "WHERE sim IS NOT NULL")
}

func TestDropNullSimRemovesVectorlessRows(t *testing.T) {
	rows := []map[string]interface{}{
		{"id": "a", vecSimColumn: 0.9},
		{"id": "b", vecSimColumn: nil},
		{"id": "c"},
		{"id": "d", vecSimColumn: -0.4},
	}
	got := dropNullSim(rows)
	if len(got) != 2 || got[0]["id"] != "a" || got[1]["id"] != "d" {
		t.Errorf("dropNullSim = %v, want the two rows carrying a similarity", got)
	}
}

func TestBuildUpsert(t *testing.T) {
	q, args := buildUpsert("t", []string{"id", "doc_id"}, [][]interface{}{{"1", "d1"}, {"2", "d2"}})
	mustContain(t, q, "INSERT INTO t (id, doc_id) VALUES ($1, $2), ($3, $4)")
	mustContain(t, q, "ON CONFLICT (id) DO UPDATE SET doc_id = EXCLUDED.doc_id")
	mustNotContain(t, q, "id = EXCLUDED.id") // never update the conflict key
	if !reflect.DeepEqual(args, []interface{}{"1", "d1", "2", "d2"}) {
		t.Errorf("args = %v", args)
	}
}

func TestBuildUpdateSetsAddRemove(t *testing.T) {
	sets := buildUpdateSets(map[string]interface{}{
		"add":    map[string]interface{}{"tag_kwd": "x"},
		"remove": map[string]interface{}{"tag_kwd": "y"},
	})
	joined := strings.Join(sets, " | ")
	mustContain(t, joined, "tag_kwd = list_append(tag_kwd, 'x')")
	mustContain(t, joined, "tag_kwd = array_remove(tag_kwd, 'y')")
}

func TestBuildUpdateSetsRejectsUnknownColumns(t *testing.T) {
	// Every branch must whitelist the identifier; an unknown key (including a
	// remove-to-NULL, which is the only branch that emits a bare identifier)
	// must never reach the SQL.
	sets := buildUpdateSets(map[string]interface{}{
		"remove":      map[string]interface{}{"evil = 1; DROP TABLE t; --": nil, "tag_kwd": nil},
		"add":         map[string]interface{}{"not_a_column": "x"},
		"bogus_field": "v",
		"1=1; DROP":   "v",
	})
	joined := strings.Join(sets, " | ")
	mustContain(t, joined, "tag_kwd = NULL")
	mustNotContain(t, joined, "DROP")
	mustNotContain(t, joined, "not_a_column")
	mustNotContain(t, joined, "bogus_field")
}

func TestChunkTableNameIsTenantScoped(t *testing.T) {
	// All datasets share the tenant table; datasetID never enters the name.
	if got := chunkTableName("ragflow_t1"); got != "ragflow_t1" {
		t.Errorf("chunkTableName = %q, want ragflow_t1", got)
	}
}

func TestResolveOutputFields(t *testing.T) {
	got := resolveOutputFields([]string{"content_ltks", "_score", "bogus_field"})
	// id first, _score and unknown dropped, pagerank appended.
	if got[0] != "id" {
		t.Errorf("id must be first: %v", got)
	}
	joined := strings.Join(got, ",")
	mustContain(t, joined, "content_ltks")
	mustContain(t, joined, pagerankField)
	mustNotContain(t, joined, "_score")
	mustNotContain(t, joined, "bogus_field")
}

func TestSearchFiltersScoping(t *testing.T) {
	// KbIDs become an IN predicate over the shared tenant table.
	scored := searchFilters(map[string]interface{}{}, []string{"kb1", "kb2"}, true, false)
	joined := strings.Join(scored, " AND ")
	mustContain(t, joined, "kb_id IN ('kb1', 'kb2')")
	mustContain(t, joined, "available_int = 1")
	// No KbIDs and no match expr -> no predicates.
	if got := searchFilters(map[string]interface{}{}, nil, false, false); len(got) != 0 {
		t.Errorf("expected no filters, got %v", got)
	}
	// A scored query with no available_int/status defaults available_int=1.
	one := searchFilters(map[string]interface{}{}, nil, true, false)
	if len(one) != 1 || one[0] != "available_int = 1" {
		t.Errorf("scored default = %v", one)
	}
	// Blank dataset ids are dropped, so no empty IN () is emitted.
	if got := searchFilters(map[string]interface{}{}, []string{""}, false, false); len(got) != 0 {
		t.Errorf("blank kb ids should yield no filter, got %v", got)
	}
	// Management listing explicitly opts into disabled parent chunks.
	if got := searchFilters(map[string]interface{}{}, nil, true, true); len(got) != 0 {
		t.Errorf("include unavailable filters = %v, want no availability default", got)
	}
}

func TestFusionVectorWeight(t *testing.T) {
	w, ok := fusionVectorWeight(map[string]interface{}{"weights": "0.05,0.95"})
	if !ok || w != 0.95 {
		t.Errorf("weight = %v, ok = %v", w, ok)
	}
	if _, ok := fusionVectorWeight(map[string]interface{}{}); ok {
		t.Error("missing weights should not parse")
	}
}

func TestParseMatchExprs(t *testing.T) {
	pm := parseMatchExprs([]interface{}{
		&types.MatchTextExpr{MatchingText: "auto^1", TopN: 50},
		&types.MatchDenseExpr{EmbeddingData: []float64{1, 2}, TopN: 60, ExtraOptions: map[string]interface{}{"similarity": 0.3}},
		&types.FusionExpr{FusionParams: map[string]interface{}{"weights": "0.1,0.9"}},
	})
	if !pm.hasText || !pm.hasVector {
		t.Fatalf("expected text+vector, got %+v", pm)
	}
	if pm.textQuery != "auto" || pm.textTopN != 50 {
		t.Errorf("text parse = %q/%d", pm.textQuery, pm.textTopN)
	}
	if pm.vecThreshold != 0.3 || pm.vectorTopN != 60 {
		t.Errorf("vector parse = %v/%d", pm.vecThreshold, pm.vectorTopN)
	}
	if pm.vectorWeight != 0.9 {
		t.Errorf("fusion weight = %v", pm.vectorWeight)
	}
}

func TestBoundRunSQL(t *testing.T) {
	if got, err := boundRunSQL("SELECT * FROM t;", 1024); err != nil || got != "SELECT * FROM t\nLIMIT 1024" {
		t.Errorf("bound = %q, error = %v", got, err)
	}
	if got, err := boundRunSQL("SELECT * FROM t LIMIT 5", 1024); err != nil || got != "SELECT * FROM t LIMIT 5" {
		t.Errorf("existing limit must be kept: %q, error = %v", got, err)
	}
	if _, err := boundRunSQL("UPDATE t SET x=1", 1024); err == nil {
		t.Error("UPDATE should be rejected")
	}
	if _, err := boundRunSQL("WITH changed AS (DELETE FROM t RETURNING id) SELECT * FROM changed", 1024); err == nil {
		t.Error("data-modifying CTE should be rejected")
	}
	if _, err := boundRunSQL("SELECT 1; DROP TABLE t", 1024); err == nil {
		t.Error("multiple statements should be rejected")
	}
	if _, err := boundRunSQL("SELECT 1 --\r; DROP TABLE t", 1024); err == nil {
		t.Error("CR-terminated comment must not hide a second statement")
	}
	if _, err := boundRunSQL(`SELECT E'\'' ; DROP TABLE t; --'`, 1024); err == nil {
		t.Error("backslash escape in E string must not hide a second statement")
	}
	if _, err := boundRunSQL("SELECT 'x\\'; DROP TABLE t; --'", 1024); err == nil {
		t.Error("ambiguous backslash escape in a plain string must be rejected")
	}
	if got, err := boundRunSQL("SELECT 'UPDATE; DROP'; -- ignored trailing comment", 1024); err != nil || got != "SELECT 'UPDATE; DROP'\nLIMIT 1024" {
		t.Errorf("quoted commands should not be interpreted as SQL: %q, error = %v", got, err)
	}
	if got, err := boundRunSQL("SELECT * FROM t -- trailing comment", 1024); err != nil || got != "SELECT * FROM t -- trailing comment\nLIMIT 1024" {
		t.Errorf("limit should follow a trailing line comment: %q, error = %v", got, err)
	}
}

func TestRunSQLRejectsMutationStatementsBeforeExecution(t *testing.T) {
	for _, query := range []string{
		"DROP TABLE chunks",
		"UPDATE chunks SET content = 'changed'",
		"SELECT 1 INTO chunks",
		"WITH changed AS (DELETE FROM chunks RETURNING id) SELECT * FROM changed",
		"SELECT 1; DROP TABLE chunks",
	} {
		t.Run(query, func(t *testing.T) {
			db, _, err := sqlmock.New()
			if err != nil {
				t.Fatalf("sqlmock.New: %v", err)
			}
			defer db.Close()

			engine := &serenedbEngine{db: db}
			_, err = engine.RunSQL(context.Background(), query, "json")
			if err == nil {
				t.Fatalf("RunSQL(%q) error = %v, want read-only SELECT rejection before query execution", query, err)
			}
			if !strings.Contains(err.Error(), "only read-only SELECT statements") && !strings.Contains(err.Error(), "multiple SQL statements are not allowed") {
				t.Fatalf("RunSQL(%q) error = %v, want read-only SELECT rejection before query execution", query, err)
			}
		})
	}
}

func TestRunSQLUsesReadOnlyTransaction(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT 1\nLIMIT 1024")).WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(1))
	mock.ExpectCommit()

	engine := &serenedbEngine{db: db}
	rows, err := engine.RunSQL(context.Background(), "SELECT 1", "json")
	if err != nil {
		t.Fatalf("RunSQL: %v", err)
	}
	if len(rows) != 1 || rows[0]["value"] != int64(1) {
		t.Fatalf("RunSQL rows = %#v", rows)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations: %v", err)
	}
}

func TestMetadataTableDDL(t *testing.T) {
	stmts := metadataTableDDL("ragflow_doc_meta_t1")
	joined := strings.Join(stmts, "\n")
	mustContain(t, joined, "CREATE TABLE IF NOT EXISTS ragflow_doc_meta_t1")
	mustContain(t, joined, "meta_fields JSON")
	mustContain(t, joined, "id VARCHAR PRIMARY KEY")
}

func TestGetScoresFromKNNStructure(t *testing.T) {
	e := &serenedbEngine{}
	knn := map[string]interface{}{"hits": map[string]interface{}{"hits": []interface{}{
		map[string]interface{}{"_id": "a", "_score": 1.5},
		map[string]interface{}{"_id": "b", "_score": 0.0},
	}}}
	got := e.GetScores(knn)
	if got["a"] != 1.5 || got["b"] != 0.0 {
		t.Errorf("GetScores = %v", got)
	}
}

func TestBuildFiltersEmptyListNeverMatches(t *testing.T) {
	// An empty IN / array list must not emit invalid `col IN ()`; it reduces to
	// a never-match predicate so a DELETE/UPDATE cannot widen scope.
	if got := buildFilters(map[string]interface{}{"doc_id": []interface{}{}}); len(got) != 1 || got[0] != neverMatch {
		t.Errorf("empty IN filter = %v", got)
	}
	if got := buildFilters(map[string]interface{}{"tag_kwd": []interface{}{}}); len(got) != 1 || got[0] != neverMatch {
		t.Errorf("empty array filter = %v", got)
	}
}

func TestUnrecognizedFilterKeys(t *testing.T) {
	unknown := unrecognizedFilterKeys(map[string]interface{}{
		"doc_id": "x", "exists": "img_id", "must_not": nil, "tag_kwd": "t", "bogus": "y",
	})
	if len(unknown) != 1 || unknown[0] != "bogus" {
		t.Errorf("unrecognized keys = %v, want [bogus]", unknown)
	}
}

func TestValidIdentifier(t *testing.T) {
	for _, ok := range []string{"ragflow_t1", "ragflow_doc_meta_abc", "_x"} {
		if !validIdentifier(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"a; DROP TABLE t", "1abc", "a b", "a-b", "", "t';--"} {
		if validIdentifier(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestRedactDSN(t *testing.T) {
	mustContain(t, redactDSN("host=h user=u password=secret sslmode=disable"), "password=***")
	mustNotContain(t, redactDSN("host=h password=secret"), "secret")
	// URL form (SERENEDB_DSN)
	got := redactDSN("postgresql://u:secret@host:7890/db")
	mustContain(t, got, "://u:***@host")
	mustNotContain(t, got, "secret")
}

func TestQuoteDSNValue(t *testing.T) {
	if got := quoteDSNValue("p'a ss"); got != `'p\'a ss'` {
		t.Errorf("quoteDSNValue = %q", got)
	}
	if got := quoteDSNValue(`a\b`); got != `'a\\b'` {
		t.Errorf("quoteDSNValue backslash = %q", got)
	}
}

func TestBuildDSNSSLMode(t *testing.T) {
	t.Setenv("SERENEDB_DSN", "") // force the config path, not the env override
	def := buildDSN(config.SereneDBConfig{Host: "h", Port: 7890, User: "u"})
	mustContain(t, def, "sslmode='disable'") // safe default preserved
	enc := buildDSN(config.SereneDBConfig{Host: "h", User: "u", SSLMode: "require"})
	mustContain(t, enc, "sslmode='require'")
}

// One tenant shares one chunk table, so a model with another dimension cannot
// rely on CREATE TABLE IF NOT EXISTS to add its vector column. Preparation must
// report that instead of succeeding for a store whose inserts will fail.
func TestCreateChunkStoreRejectsMissingVectorDimension(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT 1 FROM information_schema.tables WHERE table_name = $1 AND table_schema = current_schema() LIMIT 1")).
		WithArgs("ragflow_t1").
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND table_schema = current_schema() AND column_name = $2 LIMIT 1")).
		WithArgs("ragflow_t1", "q_768_vec").
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}))

	engine := &serenedbEngine{db: db}
	err = engine.CreateChunkStore(context.Background(), "ragflow_t1", "kb-1", 768, "naive", "")
	if err == nil || !strings.Contains(err.Error(), "q_768_vec") {
		t.Fatalf("CreateChunkStore = %v, want a missing q_768_vec column error", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations: %v", err)
	}
}

func TestCreateChunkStoreAcceptsExistingVectorDimension(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT 1 FROM information_schema.tables WHERE table_name = $1 AND table_schema = current_schema() LIMIT 1")).
		WithArgs("ragflow_t1").
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}).AddRow(1))
	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND table_schema = current_schema() AND column_name = $2 LIMIT 1")).
		WithArgs("ragflow_t1", "q_1024_vec").
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}).AddRow(1))
	for _, stmt := range chunkTableDDL("ragflow_t1", 1024) {
		mock.ExpectExec(regexp.QuoteMeta(stmt)).WillReturnResult(sqlmock.NewResult(0, 0))
	}
	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND table_schema = current_schema() AND column_name = $2 LIMIT 1")).
		WithArgs("ragflow_t1", "q_1024_vec").
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}).AddRow(1))

	engine := &serenedbEngine{db: db}
	if err := engine.CreateChunkStore(context.Background(), "ragflow_t1", "kb-1", 1024, "naive", ""); err != nil {
		t.Fatalf("CreateChunkStore = %v, want nil", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations: %v", err)
	}
}

// When the table did not exist, this call creates it with the requested
// dimension only. If the post-DDL check then fails, the still-bound model has
// no vector column in the created table; the error must name that state so the
// caller does not present the failed switch as a harmless retry.
// A catalog query failure after the DDL does not prove the vector column is
// absent: the error must stay the query error instead of reporting a missing
// column or the previously bound model's state.
func TestCreateChunkStoreReportsCatalogErrorAfterDDLAsQueryFailure(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT 1 FROM information_schema.tables WHERE table_name = $1 AND table_schema = current_schema() LIMIT 1")).
		WithArgs("ragflow_t1").
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}))
	for _, stmt := range chunkTableDDL("ragflow_t1", 768) {
		mock.ExpectExec(regexp.QuoteMeta(stmt)).WillReturnResult(sqlmock.NewResult(0, 0))
	}
	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND table_schema = current_schema() AND column_name = $2 LIMIT 1")).
		WithArgs("ragflow_t1", "q_768_vec").
		WillReturnError(io.ErrUnexpectedEOF)

	engine := &serenedbEngine{db: db}
	err = engine.CreateChunkStore(context.Background(), "ragflow_t1", "kb-1", 768, "naive", "")
	if err == nil || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("CreateChunkStore = %v, want the catalog query error", err)
	}
	if strings.Contains(err.Error(), "has no q_768_vec column") || strings.Contains(err.Error(), "previously bound model") {
		t.Fatalf("CreateChunkStore = %v, a failed catalog query must not report the column as missing", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations: %v", err)
	}
}

// Another dataset can create the shared table between the existence check and
// the DDL with its own dimension: CREATE TABLE IF NOT EXISTS is then a no-op
// and the requested column never appears. Preparation must notice that after
// the DDL instead of reporting success for a table the new model cannot write.
func TestCreateChunkStoreRejectsTableCreatedConcurrentlyWithOtherDimension(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT 1 FROM information_schema.tables WHERE table_name = $1 AND table_schema = current_schema() LIMIT 1")).
		WithArgs("ragflow_t1").
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}))
	for _, stmt := range chunkTableDDL("ragflow_t1", 768) {
		mock.ExpectExec(regexp.QuoteMeta(stmt)).WillReturnResult(sqlmock.NewResult(0, 0))
	}
	mock.ExpectQuery(regexp.QuoteMeta(
		"SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND table_schema = current_schema() AND column_name = $2 LIMIT 1")).
		WithArgs("ragflow_t1", "q_768_vec").
		WillReturnRows(sqlmock.NewRows([]string{"?column?"}))

	engine := &serenedbEngine{db: db}
	err = engine.CreateChunkStore(context.Background(), "ragflow_t1", "kb-1", 768, "naive", "")
	if err == nil || !strings.Contains(err.Error(), "q_768_vec") {
		t.Fatalf("CreateChunkStore = %v, want a missing q_768_vec column error", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations: %v", err)
	}
}

// A server rejection (*pq.Error) is a definite insert failure; any other
// execution error leaves the outcome open, because the statement may have been
// committed before the connection dropped.
func TestClassifyInsertError(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		wantUnknown bool
	}{
		{name: "server_rejection", err: &pq.Error{Code: "42703", Message: "column q_64_vec does not exist"}, wantUnknown: false},
		{name: "dropped_connection", err: io.ErrUnexpectedEOF, wantUnknown: true},
		{name: "timeout_after_send", err: context.DeadlineExceeded, wantUnknown: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyInsertError(tc.err)
			if got := errors.Is(err, types.ErrInsertOutcomeUnknown); got != tc.wantUnknown {
				t.Fatalf("errors.Is(err, ErrInsertOutcomeUnknown) = %v, want %v (err = %v)", got, tc.wantUnknown, err)
			}
		})
	}
}
