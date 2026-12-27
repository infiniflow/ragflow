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
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"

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
	for _, query := range []string{
		"SELECT * FROM (SELECT * FROM t LIMIT 5) sub",
		"WITH x AS (SELECT * FROM t LIMIT 5) SELECT * FROM x",
		"SELECT * FROM t WHERE id IN (SELECT id FROM u LIMIT 5)",
	} {
		want := query + "\nLIMIT 1024"
		if got, err := boundRunSQL(query, 1024); err != nil || got != want {
			t.Errorf("nested LIMIT must not suppress outer bound: %q -> %q, error = %v", query, got, err)
		}
	}
	if got, err := boundRunSQL("SELECT * FROM t LIMIT ALL", 1024); err != nil || got != "SELECT * FROM t LIMIT 1024" {
		t.Errorf("LIMIT ALL must be bounded: %q, error = %v", got, err)
	}
	if got, err := boundRunSQL("SELECT * FROM t LIMIT NULL OFFSET 5", 1024); err != nil || got != "SELECT * FROM t LIMIT 1024 OFFSET 5" {
		t.Errorf("LIMIT NULL must be bounded while keeping OFFSET: %q, error = %v", got, err)
	}
	if got, err := boundRunSQL("SELECT 'LIMIT 5' FROM t", 1024); err != nil || got != "SELECT 'LIMIT 5' FROM t\nLIMIT 1024" {
		t.Errorf("quoted LIMIT text must not suppress outer bound: %q, error = %v", got, err)
	}
	for _, query := range []string{
		"SELECT t.limit FROM t",
		"SELECT id AS limit FROM t",
		"SELECT * FROM t WHERE t.limit = 1",
		"SELECT limit FROM t",
		"SELECT * FROM t WHERE limit > 10",
		"SELECT * FROM t limit",
		"SELECT limit(1) FROM t",
		"SELECT limit FROM t WHERE x = limit",
		"SELECT * FROM t WHERE NOT limit + 1 > 0",
		"SELECT * FROM t WHERE x BETWEEN limit + 1 AND 2",
		"SELECT * FROM t WHERE NOT limit(1)",
		"SELECT * FROM t WHERE x LIKE limit + 1",
		"SELECT * FROM t WHERE limit IS NULL",
		"SELECT * FROM t ORDER BY limit DESC",
		"WITH limit AS (SELECT 1) SELECT * FROM limit",
		"WITH limit(x) AS (SELECT NULL) SELECT * FROM limit",
		"SELECT sum(x) OVER limit FROM t WINDOW limit AS (ORDER BY x)",
		"SELECT * FROM t limit WHERE (TRUE)",
		"SELECT * FROM t limit WHERE (x > 0)",
		"SELECT * FROM (SELECT 1) limit WHERE (TRUE)",
		"SELECT x limit FROM (SELECT 1 AS x) s",
		"SELECT 1 limit FROM (SELECT 1) t",
		"SELECT count(*) limit FROM (SELECT 1) t",
		"SELECT 1 limit WHERE (TRUE)",
		"SELECT * FROM t limit JOIN (SELECT 1 AS x) s ON true",
		"SELECT * FROM t limit UNION (SELECT 1)",
		"SELECT * FROM t limit HAVING (count(*) > 0)",
		"SELECT * FROM t limit(x)",
		"WITH c AS (SELECT 1) SELECT * FROM c limit WHERE (TRUE)",
		"SELECT DISTINCT ON (x) limit + 1 FROM (SELECT 1 AS x, 2 AS limit) t",
		"SELECT * FROM t QUALIFY limit + 1 > 0",
		"SELECT * FROM t OFFSET limit + 1",
		"SELECT * FROM t TABLESAMPLE limit(10)",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE limit(1)",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE limit(10)",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE limit + 1",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE limit(1) OFFSET 2",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE limit(1) FOR SHARE",
		"SELECT * FROM t WHERE x AT TIME ZONE limit(1)",
		"SELECT * FROM t WHERE x AT TIME ZONE limit(1) OFFSET 5",
		"SELECT * FROM t WHERE x OPERATOR(pg_catalog.=) limit + 1",
		"SELECT * FROM t WHERE x OPERATOR(pg_catalog.=) limit + 1 OFFSET 2",
		"SELECT * FROM t WHERE x OPERATOR(pg_catalog.=) limit(1)",
		"SELECT * FROM t QUALIFY limit + 1",
		"SELECT * FROM t WHERE x LIKE by ESCAPE limit(1)",
		"SELECT * FROM t WHERE x LIKE zone ESCAPE limit(1)",
		"SELECT * FROM t WHERE x LIKE zone ESCAPE limit + 1",
		"SELECT * FROM t WHERE x LIKE over ESCAPE limit(1)",
		"SELECT * FROM t WHERE x LIKE filter ESCAPE limit(1)",
		"SELECT * FROM t WHERE x LIKE at ESCAPE limit(1)",
		"SELECT * FROM t WHERE x LIKE between ESCAPE limit(1)",
		"SELECT * FROM t WHERE x LIKE t.zone ESCAPE limit(1)",
		"SELECT * FROM t WHERE x LIKE t.by ESCAPE limit + 1 OFFSET 2",
		"SELECT * FROM t WHERE x LIKE zone ESCAPE limit(1) FOR SHARE",
		"SELECT * FROM t WHERE x LIKE ? ESCAPE limit(1)",
		"SELECT * FROM t AS by QUALIFY limit + 1",
		"SELECT * FROM t by QUALIFY limit + 1",
		"SELECT * FROM t AS filter QUALIFY limit + 1",
		"SELECT * FROM t AS over QUALIFY limit + 1",
		"SELECT * FROM t AS zone QUALIFY limit + 1",
		"SELECT * FROM t AS at QUALIFY limit + 1",
		"SELECT * FROM t AS between QUALIFY limit + 1",
		"SELECT * FROM t AS by QUALIFY limit + 1 OFFSET 2",
		"SELECT * FROM t WHERE x = zone QUALIFY limit + 1",
		"SELECT * FROM t WHERE zone QUALIFY limit + 1",
		"SELECT * FROM t AS by QUALIFY limit(1)",
	} {
		want := query + "\nLIMIT 1024"
		if got, err := boundRunSQL(query, 1024); err != nil || got != want {
			t.Errorf("LIMIT identifier/alias must not suppress outer bound: %q -> %q, error = %v", query, got, err)
		}
	}
	for _, query := range []string{
		"SELECT limit FROM t LIMIT 10",
		"SELECT * FROM t WHERE limit > 10 LIMIT 10",
		"SELECT 1. LIMIT 5",
		"SELECT * FROM (SELECT 1 AS x) filter FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM (VALUES (1)) t(by) ORDER BY by LIMIT 5",
		"SELECT * FROM (VALUES (1)) t(every) ORDER BY every LIMIT 5",
		"SELECT * FROM (VALUES (1)) AS by LIMIT 5",
		"SELECT * FROM (VALUES (1)) AS every LIMIT 5",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE limit(1) LIMIT 5",
		"SELECT * FROM (VALUES (1)) AS by FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM (VALUES (1)) AS every FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM (VALUES (1)) t(by) ORDER BY by FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM (VALUES (1)) t(every) ORDER BY every FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE escape LIMIT 5",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE zone LIMIT 5",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE qualify LIMIT 5",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE escape LIMIT 5 OFFSET 2",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE escape FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM t WHERE x LIKE 'a%' ESCAPE zone FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM t QUALIFY zone LIMIT 5",
		"SELECT * FROM t QUALIFY escape LIMIT 5",
		"SELECT * FROM t QUALIFY qualify LIMIT 5",
		"SELECT * FROM t QUALIFY zone FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM t WHERE x OPERATOR(pg_catalog.=) zone LIMIT 5",
		"SELECT * FROM t WHERE x OPERATOR(pg_catalog.=) escape LIMIT 5",
		"SELECT * FROM t WHERE x OPERATOR(pg_catalog.=) qualify LIMIT 5",
		"SELECT * FROM t WHERE x OPERATOR(pg_catalog.=) zone FETCH FIRST 5 ROWS ONLY",
		"SELECT pg_catalog.operator(1) LIMIT 5",
		"SELECT public.operator(x) LIMIT 5",
	} {
		if got, err := boundRunSQL(query, 1024); err != nil || got != query {
			t.Errorf("real LIMIT after identifier use must be kept: %q -> %q, error = %v", query, got, err)
		}
	}
	if got, err := boundRunSQL("SELECT * FROM t WHERE x LIKE 'a%' ESCAPE escape LIMIT ALL", 1024); err != nil || got != "SELECT * FROM t WHERE x LIKE 'a%' ESCAPE escape LIMIT 1024" {
		t.Errorf("real LIMIT ALL after identifier use must be bounded once: %q -> %q, error = %v", "escape LIMIT ALL", got, err)
	}
	for _, query := range []string{
		"SELECT * FROM (SELECT 1 LIMIT 1) s FETCH FIRST 1 ROW ONLY",
		"SELECT * FROM t FETCH NEXT 5 ROWS ONLY",
		"SELECT * FROM t OFFSET 2 ROWS FETCH FIRST 3 ROWS ONLY",
		"SELECT * FROM t FETCH FIRST 25 ROWS ONLY",
		"SELECT * FROM t FETCH NEXT 10 ROW ONLY",
	} {
		if got, err := boundRunSQL(query, 1024); err != nil || got != query {
			t.Errorf("FETCH first/next must keep its bound: %q -> %q, error = %v", query, got, err)
		}
	}
	for _, query := range []string{
		"SELECT * FROM t LIMIT NULL::integer - 2048",
		"SELECT * FROM t LIMIT ALL + 1",
		"SELECT * FROM t LIMIT (NULL)",
		"SELECT * FROM t LIMIT (NULL::integer - 2048)",
		"SELECT * FROM t LIMIT COALESCE(NULL, NULL)",
		"SELECT * FROM t LIMIT NULL ORDER BY id",
		"SELECT * FROM t LIMIT + NULL",
		"SELECT * FROM t LIMIT 1 + NULL",
		"SELECT * FROM t LIMIT 5 * NULL",
		"SELECT * FROM t LIMIT NULLIF(1, 1)",
		"SELECT * FROM t LIMIT (NULLIF(1, 1))",
		"SELECT * FROM t LIMIT (SELECT 1 WHERE false)",
		"SELECT * FROM t LIMIT (SELECT NULLIF(1, 1))",
		"SELECT * FROM t LIMIT (CASE WHEN false THEN 1 END)",
		"SELECT * FROM t LIMIT CASE WHEN false THEN 1 END",
		"SELECT * FROM t LIMIT - (NULL::bigint)",
		"SELECT * FROM t LIMIT 1e2 + NULL",
	} {
		if got, err := boundRunSQL(query, 1024); err == nil {
			t.Errorf("unsupported LIMIT expression must be rejected: %q -> %q", query, got)
		}
	}
	for _, query := range []string{
		"SELECT * FROM t LIMIT (5)",
		"SELECT * FROM t LIMIT ABS(5)",
		"SELECT * FROM t LIMIT COALESCE(5, 10)",
		"SELECT * FROM t LIMIT 1 + 2",
		"SELECT * FROM t LIMIT (1 + 2) * 3",
		"SELECT * FROM t LIMIT ABS(5) * 2",
	} {
		if got, err := boundRunSQL(query, 1024); err != nil || got != query {
			t.Errorf("bounded parenthesized/function LIMIT must be kept: %q -> %q, error = %v", query, got, err)
		}
	}
	for _, query := range []string{
		"SELECT * FROM (VALUES (1)) t(between) ORDER BY between LIMIT 5",
		"SELECT * FROM (VALUES (1)) t(exists) ORDER BY exists LIMIT 5",
		"SELECT * FROM (VALUES (1)) t(values) ORDER BY values LIMIT 5",
		"SELECT * FROM (VALUES (1)) t(escape) ORDER BY escape LIMIT 5",
		"SELECT * FROM (VALUES (1)) t(filter) ORDER BY filter LIMIT 5",
		"SELECT * FROM (VALUES (1)) t(over) ORDER BY over LIMIT 5",
		"SELECT * FROM (VALUES (1)) t(partition) ORDER BY partition LIMIT 5",
		"SELECT * FROM (VALUES (1)) t(recursive) ORDER BY recursive LIMIT 5",
		"SELECT * FROM (VALUES (1)) AS filter LIMIT 5",
		"SELECT * FROM (SELECT 1 AS x) partition LIMIT 5",
	} {
		if got, err := boundRunSQL(query, 1024); err != nil || got != query {
			t.Errorf("LIMIT after unreserved-keyword identifier must be kept: %q -> %q, error = %v", query, got, err)
		}
	}
	for _, query := range []string{
		"SELECT * FROM t FETCH FIRST NULL ROWS ONLY",
		"SELECT * FROM t FETCH FIRST (5) ROWS ONLY",
		"SELECT * FROM t FETCH NEXT COALESCE(5, 10) ROWS ONLY",
		"SELECT * FROM t FETCH FIRST ALL ROWS ONLY",
		"SELECT * FROM t FETCH FIRST 5.5 ROWS ONLY",
		"SELECT * FROM t FETCH FIRST +5 ROWS ONLY",
		"SELECT * FROM t FETCH FIRST 5 ROWS WITH TIES",
		"SELECT * FROM t FETCH NEXT 10 ROWS WITH TIES",
	} {
		if got, err := boundRunSQL(query, 1024); err == nil {
			t.Errorf("unsupported FETCH count must be rejected: %q -> %q", query, got)
		}
	}
	for _, query := range []string{
		"SELECT fetch FROM t",
		"SELECT * FROM t WHERE fetch = 1",
		"SELECT t.fetch first FROM t",
		"SELECT id AS fetch next FROM t",
		"SELECT fetch first FROM t",
		"SELECT * FROM t fetch",
		"SELECT * FROM t WHERE fetch > 1",
	} {
		want := query + "\nLIMIT 1024"
		if got, err := boundRunSQL(query, 1024); err != nil || got != want {
			t.Errorf("FETCH identifier/alias must not suppress outer bound: %q -> %q, error = %v", query, got, err)
		}
	}
}

func TestBoundRunSQLDynamicKeywordAliasesAndOperators(t *testing.T) {
	for _, query := range []string{
		"SELECT * FROM t escape QUALIFY limit + 1",
		"SELECT * FROM t over QUALIFY limit + 1",
		"SELECT * FROM t filter QUALIFY limit + 1",
		"SELECT * FROM t at QUALIFY limit + 1",
		"SELECT * FROM t between QUALIFY limit + 1",
		"SELECT * FROM t escape QUALIFY limit(1)",
		"SELECT * FROM (SELECT 1) escape QUALIFY limit + 1",
		"SELECT * FROM (SELECT 1) over QUALIFY limit + 1",
		"SELECT * FROM (SELECT 1) filter QUALIFY limit + 1",
		"SELECT * FROM (SELECT 1) at QUALIFY limit + 1",
		"SELECT * FROM (SELECT 1) between QUALIFY limit + 1",
		"SELECT * FROM t escape QUALIFY limit + 1 OFFSET 2",
		"SELECT * FROM t escape QUALIFY limit - 1",
		"SELECT * FROM t WHERE 1. OPERATOR(pg_catalog.=) limit + 1",
		"SELECT * FROM t WHERE 1. OPERATOR(pg_catalog.=) limit(1)",
		"SELECT * FROM t WHERE 1. OPERATOR(pg_catalog.=) limit + 1 OFFSET 2",
		"SELECT * FROM t WHERE 1. OPERATOR(pg_catalog.=) limit(1) FOR SHARE",
		"SELECT * FROM t WHERE x LIKE 1. ESCAPE limit(1)",
		"SELECT * FROM t WHERE x LIKE 1. ESCAPE limit + 1",
	} {
		want := query + "\nLIMIT 1024"
		if got, err := boundRunSQL(query, 1024); err != nil || got != want {
			t.Errorf("alias/operator LIMIT identifier must be bounded: %q -> %q, error = %v", query, got, err)
		}
	}
	for _, query := range []string{
		"SELECT * FROM t WHERE 1. OPERATOR(pg_catalog.=) limit + 1 LIMIT 5",
		"SELECT * FROM t WHERE 1. OPERATOR(pg_catalog.=) limit(1) LIMIT 5",
		"SELECT * FROM t escape QUALIFY limit + 1 LIMIT 5",
		"SELECT * FROM (SELECT 1) escape QUALIFY limit(1) LIMIT 5",
		"SELECT * FROM (SELECT 1) escape LIMIT 5",
		"SELECT * FROM (SELECT 1) qualify LIMIT 5",
		"SELECT * FROM (SELECT 1) escape FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM (SELECT 1) qualify FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM t escape LIMIT 5",
		"SELECT * FROM t qualify LIMIT 5",
		"SELECT * FROM t zone LIMIT 5",
		"SELECT * FROM t escape FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM t qualify FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM t zone FETCH FIRST 5 ROWS ONLY",
		"SELECT abs(1) escape LIMIT 5",
		"SELECT abs(1) qualify LIMIT 5",
		"SELECT (1) escape LIMIT 5",
		"SELECT (1) qualify LIMIT 5",
		"SELECT * FROM f() escape LIMIT 5",
		"SELECT * FROM f() qualify LIMIT 5",
		"SELECT * FROM (VALUES (1)) escape LIMIT 5",
		"SELECT * FROM (VALUES (1)) qualify LIMIT 5",
		"SELECT * FROM (VALUES (1)) escape FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM (VALUES (1)) qualify FETCH FIRST 5 ROWS ONLY",
		`SELECT * FROM (VALUES ('{"a":1}'::jsonb, 'a')) t(data, escape) WHERE data ? escape LIMIT 5`,
		`SELECT * FROM (VALUES ('{"a":1}'::jsonb, 'a')) t(data, qualify) WHERE data ? qualify LIMIT 5`,
		`SELECT * FROM (VALUES ('{"a":1}'::jsonb, 'a')) t(data, zone) WHERE data ? zone LIMIT 5`,
		`SELECT * FROM (VALUES ('{"a":1}'::jsonb, 'a')) t(data, escape) WHERE data ? escape FETCH FIRST 5 ROWS ONLY`,
		`SELECT * FROM (VALUES ('{"a":1}'::jsonb, 'a')) t(data, qualify) WHERE data ? qualify FETCH FIRST 5 ROWS ONLY`,
		`SELECT * FROM (VALUES ('{"a":1}'::jsonb, 'a')) t(data, zone) WHERE data ? zone FETCH FIRST 5 ROWS ONLY`,
		`SELECT * FROM (VALUES ('{"a":1}'::jsonb, 'a')) t(data, escape) WHERE data ? escape LIMIT 5 OFFSET 2`,
		`SELECT * FROM (VALUES ('{"a":1}'::jsonb, 'a')) t(data, qualify) WHERE data ? qualify LIMIT 5 OFFSET 2`,
		`SELECT * FROM (VALUES ('{"a":1}'::jsonb, 'a')) t(data, zone) WHERE data ? zone LIMIT 5 OFFSET 2`,
		"SELECT * FROM (VALUES (1)) t(escape) WHERE 1. OPERATOR(pg_catalog.=) escape LIMIT 5",
		"SELECT * FROM (VALUES (1)) t(escape) WHERE 1. OPERATOR(pg_catalog.=) escape FETCH FIRST 5 ROWS ONLY",
	} {
		if got, err := boundRunSQL(query, 1024); err != nil || got != query {
			t.Errorf("real LIMIT/FETCH after alias/operator must be kept: %q -> %q, error = %v", query, got, err)
		}
	}
}

func TestBoundRunSQLAliasAndQualifyEdgeCases(t *testing.T) {
	for _, query := range []string{
		"SELECT * FROM (SELECT 1) QUALIFY limit + 1",
		"SELECT * FROM (SELECT 1) QUALIFY limit(1)",
		"SELECT abs(1) QUALIFY limit + 1",
		"SELECT (1) QUALIFY limit + 1",
		"SELECT * FROM t WHERE x = f() QUALIFY limit + 1",
		"SELECT * FROM t WHERE x = f() QUALIFY limit(1)",
		"SELECT * FROM t WHERE x IN (SELECT 1) QUALIFY limit + 1",
		"SELECT * FROM t WHERE x = f() QUALIFY limit - 1",
		"SELECT * FROM (SELECT 1) QUALIFY limit + 1 OFFSET 2",
		"SELECT * FROM f() QUALIFY limit + 1",
		"SELECT * FROM (VALUES (1)) QUALIFY limit + 1",
		"SELECT * FROM t t2 JOIN t ON t.x = f() QUALIFY limit + 1",
		"SELECT * FROM (SELECT limit FROM t) QUALIFY limit + 1",
		"SELECT * FROM t WHERE x = (1) QUALIFY limit + 1",
		`SELECT * FROM "t" escape QUALIFY limit + 1`,
		`SELECT * FROM "t" escape QUALIFY limit(1)`,
		`SELECT * FROM "t" over QUALIFY limit + 1`,
		`SELECT * FROM "t" escape QUALIFY limit + 1 OFFSET 2`,
		"SELECT * FROM ONLY t escape QUALIFY limit + 1",
		"SELECT 1. escape QUALIFY limit + 1",
		"SELECT 'a' escape QUALIFY limit + 1",
		"SELECT * FROM t WHERE x = 1. OPERATOR(pg_catalog.=) escape QUALIFY limit + 1",
		"SELECT * FROM t WHERE data ? escape QUALIFY limit + 1",
	} {
		want := query + "\nLIMIT 1024"
		if got, err := boundRunSQL(query, 1024); err != nil || got != want {
			t.Errorf("QUALIFY condition LIMIT alias must be bounded: %q -> %q, error = %v", query, got, err)
		}
	}
	for _, query := range []string{
		"SELECT * FROM (SELECT 1) QUALIFY limit + 1 LIMIT 5",
		"SELECT * FROM (SELECT 1) QUALIFY limit(1) LIMIT 5",
		"SELECT * FROM t WHERE x = f() QUALIFY limit + 1 LIMIT 5",
		"SELECT * FROM (SELECT 1) QUALIFY limit + 1 FETCH FIRST 5 ROWS ONLY",
		`SELECT * FROM "t" escape LIMIT 5`,
		`SELECT * FROM "t" escape FETCH FIRST 5 ROWS ONLY`,
		`SELECT * FROM "t" qualify LIMIT 5`,
		`SELECT * FROM "t" qualify FETCH FIRST 5 ROWS ONLY`,
		`SELECT * FROM public."t" escape LIMIT 5`,
		`SELECT * FROM "t" escape QUALIFY limit + 1 LIMIT 5`,
		"SELECT 1. escape LIMIT 5",
		"SELECT 1. escape FETCH FIRST 5 ROWS ONLY",
		"SELECT 1. qualify LIMIT 5",
		"SELECT 1. zone LIMIT 5",
		"SELECT 1.0 escape LIMIT 5",
		"SELECT 1 escape LIMIT 5",
		"SELECT 1 escape FETCH FIRST 5 ROWS ONLY",
		"SELECT 'a' escape LIMIT 5",
		"SELECT 'a' qualify LIMIT 5",
		"SELECT 'a' zone LIMIT 5",
		"SELECT 'a' escape FETCH FIRST 5 ROWS ONLY",
		"SELECT 'a' qualify FETCH FIRST 5 ROWS ONLY",
		"SELECT ARRAY[1] escape LIMIT 5",
		"SELECT ARRAY[1] qualify LIMIT 5",
		"SELECT ARRAY[1] escape FETCH FIRST 5 ROWS ONLY",
	} {
		if got, err := boundRunSQL(query, 1024); err != nil || got != query {
			t.Errorf("real LIMIT/FETCH after alias expression must be kept: %q -> %q, error = %v", query, got, err)
		}
	}
}

func TestBoundRunSQLNumericAliasesAndPatternContexts(t *testing.T) {
	for _, query := range []string{
		"SELECT 10 escape LIMIT 5",
		"SELECT 10 escape FETCH FIRST 5 ROWS ONLY",
		"SELECT 10 qualify LIMIT 5",
		"SELECT 10 zone LIMIT 5",
		"SELECT 10. escape LIMIT 5",
		"SELECT 10. escape FETCH FIRST 5 ROWS ONLY",
		"SELECT 10. qualify LIMIT 5",
		"SELECT 10. zone LIMIT 5",
		"SELECT 1.25 escape LIMIT 5",
		"SELECT 12.34 escape LIMIT 5",
		"SELECT 10.0 escape LIMIT 5",
		"SELECT 123 escape LIMIT 5",
		"SELECT 1.25 qualify LIMIT 5",
		"SELECT 12.34 qualify FETCH FIRST 5 ROWS ONLY",
		"SELECT abs(1) qualify LIMIT (5)",
		"SELECT * FROM (SELECT 1) qualify LIMIT (5)",
		"SELECT * FROM (SELECT 1) qualify FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM (SELECT 1) qualify LIMIT 5",
		"SELECT abs(1) qualify LIMIT +5",
		"SELECT abs(1) qualify LIMIT abs(5)",
		"SELECT abs(1) qualify LIMIT COALESCE(1,2)",
		"SELECT * FROM (SELECT 1) qualify LIMIT 5 OFFSET 2",
		"SELECT abs(1) qualify FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM (VALUES (1)) qualify LIMIT 5",
		`SELECT * FROM t WHERE x LIKE '%' || ? ESCAPE escape LIMIT 5`,
		`SELECT * FROM t WHERE x LIKE '%' || ? ESCAPE escape QUALIFY limit + 1 LIMIT 5`,
		`SELECT * FROM t WHERE 'a' SIMILAR TO '%' || ? ESCAPE escape LIMIT 5`,
		`SELECT * FROM t WHERE 'a' SIMILAR TO ? ESCAPE escape LIMIT 5`,
		"SELECT ARRAY[1,2] escape LIMIT 5",
		"SELECT ARRAY[ARRAY[1]] escape LIMIT 5",
		"SELECT ARRAY(SELECT 1) escape LIMIT 5",
		`SELECT * FROM ONLY "t" escape LIMIT 5`,
		`SELECT * FROM public."t" qualify LIMIT 5`,
		`SELECT * FROM "public"."t" escape LIMIT 5`,
		`SELECT "a" escape LIMIT 5`,
		`SELECT "a" qualify LIMIT 5`,
		`SELECT "a" qualify FETCH FIRST 5 ROWS ONLY`,
		"SELECT 'a' qualify FETCH FIRST 5 ROWS ONLY",
		"SELECT ARRAY[1] qualify FETCH FIRST 5 ROWS ONLY",
		"SELECT 'a' qualify LIMIT (5)",
		"SELECT 1 qualify LIMIT (5)",
		"SELECT ARRAY[1] qualify LIMIT (5)",
		"SELECT * FROM t WHERE x = 12. OPERATOR(pg_catalog.=) escape LIMIT 5",
		"SELECT * FROM t WHERE x = 12.34 OPERATOR(pg_catalog.=) escape LIMIT 5",
		"SELECT * FROM t WHERE 10. OPERATOR(pg_catalog.=) limit + 1 LIMIT 5",
		"SELECT * FROM t WHERE data ? escape LIMIT 5",
		"SELECT * FROM t WHERE data ? escape FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM t WHERE data ? escape QUALIFY limit + 1 LIMIT 5",
		`SELECT * FROM "t" /* c */ escape LIMIT 5`,
		"SELECT 'a''b' escape LIMIT 5",
		`SELECT E'a\'b' escape LIMIT 5`,
		"SELECT $$a$$ escape LIMIT 5",
		"SELECT * FROM (SELECT 1) QUALIFY limit(1) FETCH FIRST 5 ROWS ONLY",
		"SELECT .5 escape LIMIT 5",
		"SELECT .5 qualify LIMIT 5",
		"SELECT 1e5 escape LIMIT 5",
		"SELECT 1e5 qualify LIMIT 5",
		"SELECT 1e5 escape FETCH FIRST 5 ROWS ONLY",
		"SELECT 12.34e5 escape LIMIT 5",
		"SELECT 1e-5 escape LIMIT 5",
		"SELECT 1_000 escape LIMIT 5",
		"SELECT 1_000.25 escape LIMIT 5",
		"SELECT .5 qualify LIMIT (5)",
		"SELECT 1e5 qualify LIMIT (5)",
		`SELECT U&'abc' escape LIMIT 5`,
		"SELECT N'abc' escape LIMIT 5",
		"SELECT B'101' escape LIMIT 5",
		"SELECT X'1f' escape LIMIT 5",
		`SELECT U&'abc' qualify LIMIT 5`,
		"SELECT -1 escape LIMIT 5",
		"SELECT +1 escape LIMIT 5",
		"SELECT -1.5 escape LIMIT 5",
		"SELECT 1::int escape LIMIT 5",
		"SELECT 'a'::text escape LIMIT 5",
		"SELECT 'a' || 'b' escape LIMIT 5",
		"SELECT 1 + 1 escape LIMIT 5",
		"SELECT a.b::int escape LIMIT 5",
		"SELECT (1)::int escape LIMIT 5",
		"SELECT CASE WHEN true THEN 1 END escape LIMIT 5",
		"SELECT 1::int escape FETCH FIRST 5 ROWS ONLY",
		`SELECT E'a\'b'::text escape LIMIT 5`,
		"SELECT 10::int qualify LIMIT (5)",
		"SELECT int '5' escape LIMIT 5",
		"SELECT text 'abc' escape LIMIT 5",
		"SELECT timestamp '2020-01-01' escape LIMIT 5",
		"SELECT interval '1 day' escape LIMIT 5",
		"SELECT NULL escape LIMIT 5",
		"SELECT true escape LIMIT 5",
		"SELECT now() escape LIMIT 5",
		"SELECT CAST(1 AS int) escape LIMIT 5",
		`SELECT 'a' COLLATE "C" escape LIMIT 5`,
		`SELECT 'a'::text COLLATE "C" escape LIMIT 5`,
		"SELECT .5::int escape LIMIT 5",
		"SELECT 1e5::int escape LIMIT 5",
		"SELECT -1 qualify LIMIT 5",
		"SELECT 'a' || 'b' qualify LIMIT 5",
		"SELECT 'a'::text qualify LIMIT 5",
		"SELECT 1 + 1 qualify LIMIT (5)",
		"SELECT * FROM qualify escape LIMIT 5",
		"SELECT * FROM qualify escape FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM qualify qualify LIMIT 5",
		"SELECT * FROM escape escape LIMIT 5",
		"SELECT * FROM escape qualify LIMIT 5",
		"SELECT * FROM public.qualify escape LIMIT 5",
		"SELECT * FROM t, qualify escape LIMIT 5",
		"SELECT * FROM qualify escape QUALIFY limit + 1 LIMIT 5",
		"SELECT qualify escape LIMIT 5",
		"SELECT escape escape LIMIT 5",
		"SELECT * FROM ONLY qualify escape LIMIT 5",
		"SELECT CASE WHEN 'a' LIKE 'a' THEN 1 END escape LIMIT 5",
		"SELECT CASE WHEN 'a' ILIKE 'a' THEN 1 END escape LIMIT 5",
		"SELECT CASE WHEN 'a' SIMILAR TO 'a' THEN 1 END escape LIMIT 5",
		"SELECT CASE WHEN 'a' LIKE 'a' ESCAPE '!' THEN 1 END escape LIMIT 5",
		"SELECT CASE WHEN 'a' LIKE 'a' THEN 1 END qualify LIMIT 5",
		"SELECT DISTINCT ON (a) 1 escape LIMIT 5",
		"SELECT DISTINCT ON (a) a escape LIMIT 5",
		"SELECT * FROM t ORDER BY ALL LIMIT 5",
		"SELECT * FROM t GROUP BY ALL LIMIT 5",
		"SELECT * FROM t ORDER BY ALL FETCH FIRST 5 ROWS ONLY",
		"SELECT * FROM t GROUP BY ALL FETCH FIRST 5 ROWS ONLY",
		"SELECT 1 qualify LIMIT(5)",
		"SELECT 1 qualify LIMIT + 5",
		"SELECT 1 qualify LIMIT(5) OFFSET 2",
		"SELECT 1 qualify LIMIT(5) FOR SHARE",
		"SELECT 1e5 qualify LIMIT(5)",
		"SELECT 1. qualify LIMIT(5)",
		`SELECT * FROM "t" QUALIFY limit + 1 LIMIT 5`,
		`SELECT * FROM "t" QUALIFY limit(1) LIMIT 5`,
		`SELECT * FROM "t" QUALIFY limit(1) FETCH FIRST 5 ROWS ONLY`,
		`SELECT * FROM "t" QUALIFY limit + 1 FETCH FIRST 5 ROWS ONLY`,
	} {
		if got, err := boundRunSQL(query, 1024); err != nil || got != query {
			t.Errorf("real LIMIT/FETCH must be kept: %q -> %q, error = %v", query, got, err)
		}
	}
	for _, query := range []string{
		"SELECT 10. escape QUALIFY limit + 1",
		`SELECT * FROM t WHERE x LIKE '%' || ? ESCAPE limit(1)`,
		`SELECT * FROM t WHERE x LIKE '%' || ? ESCAPE escape QUALIFY limit + 1`,
		`SELECT * FROM t WHERE 'a' SIMILAR TO '%' || ? ESCAPE escape QUALIFY limit + 1`,
		"SELECT * FROM t WHERE x = 12. OPERATOR(pg_catalog.=) escape QUALIFY limit + 1",
		"SELECT * FROM t WHERE x = 12.34 OPERATOR(pg_catalog.=) escape QUALIFY limit + 1",
		"SELECT * FROM t WHERE 10. OPERATOR(pg_catalog.=) limit + 1",
		"SELECT * FROM t WHERE data ? escape QUALIFY limit + 1",
		"SELECT * FROM t WHERE data ? escape QUALIFY limit(1)",
		"SELECT * FROM (SELECT 1) QUALIFY limit(1) FOR SHARE",
		`SELECT * FROM "t" escape QUALIFY limit + 1 -- tail`,
		"SELECT .5 escape QUALIFY limit + 1",
		"SELECT 1e5 escape QUALIFY limit + 1",
		"SELECT 12.34e5 escape QUALIFY limit + 1",
		"SELECT 1_000 escape QUALIFY limit + 1",
		"SELECT 1e-5 escape QUALIFY limit + 1",
		`SELECT U&'abc' escape QUALIFY limit + 1`,
		"SELECT N'abc' escape QUALIFY limit + 1",
		`SELECT E'a\'b' escape QUALIFY limit + 1`,
		"SELECT -1 escape QUALIFY limit + 1",
		"SELECT 1::int escape QUALIFY limit + 1",
		"SELECT 'a'::text escape QUALIFY limit + 1",
		"SELECT 'a' || 'b' escape QUALIFY limit + 1",
		"SELECT 1 + 1 escape QUALIFY limit + 1",
		"SELECT * FROM qualify escape QUALIFY limit + 1",
		"SELECT * FROM escape escape QUALIFY limit(1)",
		"SELECT * FROM public.qualify escape QUALIFY limit + 1",
		"SELECT * FROM t, qualify escape QUALIFY limit + 1",
		"SELECT qualify escape QUALIFY limit + 1",
		"SELECT escape escape QUALIFY limit + 1",
		"SELECT CASE WHEN 'a' LIKE 'a' THEN 1 END escape QUALIFY limit + 1",
		"SELECT CASE WHEN 'a' ILIKE 'a' THEN 1 END escape QUALIFY limit + 1",
		"SELECT CASE WHEN 'a' SIMILAR TO 'a' THEN 1 END escape QUALIFY limit(1)",
		"SELECT CASE WHEN 'a' LIKE 'a' ESCAPE '!' THEN 1 END escape QUALIFY limit + 1",
		"SELECT * FROM t WHERE x = 1 QUALIFY limit + 1",
		`SELECT * FROM "t" QUALIFY limit + 1`,
		`SELECT * FROM "t" QUALIFY limit(1)`,
		`SELECT * FROM "t" QUALIFY limit + 1 OFFSET 2`,
		`SELECT * FROM public."t" QUALIFY limit + 1`,
		`SELECT * FROM t, "u" QUALIFY limit + 1`,
		`SELECT * FROM (SELECT 1) "t" QUALIFY limit + 1`,
		`SELECT * FROM t AS "x" QUALIFY limit + 1`,
		`SELECT * FROM ONLY "t" QUALIFY limit + 1`,
		"SELECT * FROM t GROUP BY x, 1 QUALIFY limit + 1",
		"SELECT * FROM t ORDER BY x, 1 QUALIFY limit + 1",
		"SELECT * FROM t GROUP BY x, 1 QUALIFY limit(1)",
		"SELECT * FROM t ORDER BY x, 'a' QUALIFY limit + 1",
	} {
		want := query + "\nLIMIT 1024"
		if got, err := boundRunSQL(query, 1024); err != nil || got != want {
			t.Errorf("unbounded QUALIFY/pattern form must be bounded: %q -> %q, error = %v", query, got, err)
		}
	}
	for _, query := range []string{
		"SELECT abs(1) qualify LIMIT ALL",
		"SELECT abs(1) qualify LIMIT NULL",
		"SELECT * FROM (SELECT 1) qualify LIMIT ALL",
		"SELECT * FROM (SELECT 1) qualify LIMIT NULL",
		"SELECT (1) qualify LIMIT ALL",
		"SELECT count(*) qualify LIMIT ALL",
		"SELECT * FROM (VALUES (1)) qualify LIMIT ALL",
		"SELECT 'a' qualify LIMIT ALL",
		"SELECT ARRAY[1] qualify LIMIT ALL",
		"SELECT 1 qualify LIMIT ALL",
		"SELECT * FROM qualify escape LIMIT ALL",
		"SELECT * FROM escape qualify LIMIT NULL",
		"SELECT * FROM t ORDER BY ALL LIMIT ALL",
		"SELECT * FROM t GROUP BY ALL LIMIT NULL",
	} {
		want := strings.Replace(strings.Replace(query, "LIMIT ALL", "LIMIT 1024", 1), "LIMIT NULL", "LIMIT 1024", 1)
		if got, err := boundRunSQL(query, 1024); err != nil || got != want {
			t.Errorf("QUALIFY alias LIMIT ALL/NULL must be bounded once: %q -> %q, error = %v", query, got, err)
		}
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
