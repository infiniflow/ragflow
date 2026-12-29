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

package esoscommon_test

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"ragflow/internal/engine/internal/esoscommon"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

func TestIsASCIILetter(t *testing.T) {
	if !esoscommon.IsASCIILetter('a') || !esoscommon.IsASCIILetter('Z') {
		t.Error("ASCII letters should be true")
	}
	if esoscommon.IsASCIILetter('1') || esoscommon.IsASCIILetter(' ') {
		t.Error("non-letters should be false")
	}
	// adversarial: a byte outside ASCII range is passed as a rune value 0xff
	if esoscommon.IsASCIILetter(byte(0xff)) {
		t.Error("0xff byte should be false")
	}
}

func TestIsLatinKeyword(t *testing.T) {
	if !esoscommon.IsLatinKeyword("hello") {
		t.Error("latin word should be true")
	}
	if esoscommon.IsLatinKeyword("") {
		t.Error("empty string should be false")
	}
	if esoscommon.IsLatinKeyword("病毒") {
		t.Error("CJK should be false (adversarial)")
	}
	if !esoscommon.IsLatinKeyword("café") {
		t.Error("accented latin should be true")
	}
}

func TestLowerCaseQueryText(t *testing.T) {
	if got := esoscommon.LowerCaseQueryText("Foo AND Bar"); got != "foo AND bar" {
		t.Errorf("got %q want %q", got, "foo AND bar")
	}
	// operators stay upper; non-operator words fold even inside quotes.
	if got := esoscommon.LowerCaseQueryText("\"Hello World\" AND test"); got != "\"hello world\" AND test" {
		t.Errorf("got %q want %q", got, "\"hello world\" AND test")
	}
	// lowercase operator is a regular term, not kept upper
	if got := esoscommon.LowerCaseQueryText("virus or malware"); got != "virus or malware" {
		t.Errorf("got %q want %q", got, "virus or malware")
	}
}

func TestCopyFields(t *testing.T) {
	src := map[string]interface{}{"a": 1, "b": "x"}
	c := esoscommon.CopyFields(src)
	if &c == &src {
		t.Error("CopyFields must return a distinct map")
	}
	if c["a"] != 1 || c["b"] != "x" {
		t.Errorf("CopyFields content mismatch: %v", c)
	}
	c["a"] = 2
	if src["a"] != 1 {
		t.Error("CopyFields must be a shallow copy (top-level writes must not affect src)")
	}
}

func TestChunkExtraTextEncoding(t *testing.T) {
	row := map[string]any{"extra": map[string]any{"producer": "pdf", "image_refs": []any{}}}
	for _, input := range []map[string]any{row, {"extra": entity.JSONMap{"producer": "pdf", "image_refs": []any{}}}} {
		doc, _, err := esoscommon.CopyChunkFields(input)
		if err != nil || doc["extra"] != `{"image_refs":[],"producer":"pdf"}` {
			t.Fatalf("extra = %#v, err = %v", doc["extra"], err)
		}
	}
	if _, ok := row["extra"].(map[string]any); !ok {
		t.Fatal("encoding mutated the original chunk")
	}
	if _, _, err := esoscommon.CopyChunkFields(map[string]any{"extra": []any{}}); err == nil {
		t.Fatal("non-object extra must fail the write")
	}
}

func TestSortValuesEqual(t *testing.T) {
	if esoscommon.SortValuesEqual([]interface{}{1, 2}, []interface{}{2, 1}) {
		t.Error("order-dependent: [1,2] vs [2,1] must be false")
	}
	if esoscommon.SortValuesEqual([]interface{}{1, 2}, []interface{}{1, 3}) {
		t.Error("different values should be false")
	}
	// single-element and empty are adversarial edges
	if !esoscommon.SortValuesEqual([]interface{}{1}, []interface{}{1}) {
		t.Error("single element equal should be true")
	}
	if !esoscommon.SortValuesEqual([]interface{}{}, []interface{}{}) {
		t.Error("empty slices should be equal")
	}
	if esoscommon.SortValuesEqual([]interface{}{1}, []interface{}{1, 1}) {
		// differing lengths with same multiset of distinct values
		t.Error("different lengths should be false")
	}
}

func TestToFloat64(t *testing.T) {
	if v, ok := esoscommon.ToFloat64("1.5"); ok {
		t.Errorf("string 1.5 not supported, got (%v,%v)", v, ok)
	}
	if _, ok := esoscommon.ToFloat64("x"); ok {
		t.Error("non-numeric string should fail")
	}
	if _, ok := esoscommon.ToFloat64(nil); ok {
		t.Error("nil should fail")
	}
	if v, ok := esoscommon.ToFloat64(3); !ok || v != 3 {
		t.Errorf("int 3 = (%v,%v)", v, ok)
	}
	if v, ok := esoscommon.ToFloat64(3.5); !ok || v != 3.5 {
		t.Errorf("float 3.5 = (%v,%v)", v, ok)
	}
}

func TestConditionTermsList(t *testing.T) {
	if lst, ok := esoscommon.ConditionTermsList([]string{"a", "b"}); !ok || len(lst) != 2 {
		t.Errorf("string slice -> (%v,%v)", lst, ok)
	}
	if lst, ok := esoscommon.ConditionTermsList("a"); ok || lst != nil {
		t.Errorf("scalar string should fail, got (%v,%v)", lst, ok)
	}
	if _, ok := esoscommon.ConditionTermsList(5); ok {
		t.Error("unsupported type should fail (adversarial)")
	}
	if _, ok := esoscommon.ConditionTermsList(nil); ok {
		t.Error("nil should fail")
	}
}

func TestMapMemoryMessageESField(t *testing.T) {
	if got := esoscommon.MapMemoryMessageESField("message_type", false); got != "message_type_kwd" {
		t.Errorf("message_type -> %q", got)
	}
	if got := esoscommon.MapMemoryMessageESField("status", false); got != "status_int" {
		t.Errorf("status -> %q", got)
	}
	if got := esoscommon.MapMemoryMessageESField("content", true); got != "tokenized_content_ltks" {
		t.Errorf("content tokenized -> %q", got)
	}
	if got := esoscommon.MapMemoryMessageESField("content", false); got != "content_ltks" {
		t.Errorf("content plain -> %q", got)
	}
	// boost suffix preserved (coupled field pair)
	if got := esoscommon.MapMemoryMessageESField("content^2", false); got != "content_ltks^2" {
		t.Errorf("content boost -> %q", got)
	}
}

func TestMapMemoryMessageESFields(t *testing.T) {
	// deduplicates mapped fields
	got := esoscommon.MapMemoryMessageESFields([]string{"content", "content"}, false)
	if len(got) != 1 || got[0] != "content_ltks" {
		t.Errorf("dedup -> %v", got)
	}
	// empty input returned unchanged (adversarial)
	empty := esoscommon.MapMemoryMessageESFields([]string{}, false)
	if len(empty) != 0 {
		t.Errorf("empty -> %v", empty)
	}
}

func TestMapSkillSearchFields(t *testing.T) {
	got := esoscommon.MapSkillSearchFields([]string{"name", "description^3"})
	if len(got) != 2 || got[0] != "name_tks" || got[1] != "description_tks^3" {
		t.Errorf("skill fields -> %v", got)
	}
}

func TestFormatOrderedTagFeas(t *testing.T) {
	// nil -> (nil, false)
	if _, ok := esoscommon.FormatOrderedTagFeas(nil); ok {
		t.Error("nil should be false")
	}
	for _, tc := range []struct {
		input any
		want  string
	}{
		{map[string]int{"a": 1, "b": 2}, `{"b":2,"a":1}`},
		{
			map[string]float64{"finance": 0.25, "travel": 0.4, "books": 0.25, "food": 4},
			`{"food":4,"travel":0.4,"books":0.25,"finance":0.25}`,
		},
		{
			map[string]any{"low": json.Number("0.25"), "high": json.Number("8.7"), "mid": 5.6, "whole": int64(9007199254740993)},
			`{"whole":9007199254740993,"high":8.7,"mid":5.6,"low":0.25}`,
		},
	} {
		raw, ok := esoscommon.FormatOrderedTagFeas(tc.input)
		if !ok || string(raw) != tc.want {
			t.Errorf("FormatOrderedTagFeas(%v) = (%s, %v), want (%s, true)", tc.input, raw, ok, tc.want)
		}
	}
	// empty map -> "{}" with ok true
	if raw, ok := esoscommon.FormatOrderedTagFeas(map[string]int{}); !ok || string(raw) != "{}" {
		t.Errorf("empty map -> (%s,%v)", raw, ok)
	}
}

func TestParseMemoryMessageVectorSize(t *testing.T) {
	if dim, ok := esoscommon.ParseMemoryMessageVectorSize("q_128_vec"); !ok || dim != 128 {
		t.Errorf("q_128_vec -> (%v,%v)", dim, ok)
	}
	if _, ok := esoscommon.ParseMemoryMessageVectorSize("foo"); ok {
		t.Error("non-vector field should fail (adversarial)")
	}
	if _, ok := esoscommon.ParseMemoryMessageVectorSize("q_0_vec"); ok {
		t.Error("zero dim should fail (adversarial)")
	}
}

func TestMemoryMessageVectorField(t *testing.T) {
	if got := esoscommon.MemoryMessageVectorField(128); got == "" {
		t.Error("expected non-empty vector column name")
	}
}

func TestGetDefaultSkillMapping(t *testing.T) {
	m := esoscommon.GetDefaultSkillMapping(esoscommon.ESVectorField)
	if m == nil {
		t.Error("mapping must not be nil")
	}
}

func TestLoadSkillMapping(t *testing.T) {
	m, err := esoscommon.LoadSkillMapping("conf/skill_es_mapping.json", esoscommon.ESVectorField)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if m == nil {
		t.Error("mapping must not be nil")
	}
}

func TestBuildRankFeatureQuery(t *testing.T) {
	q := esoscommon.BuildRankFeatureQuery(map[string]float64{"pagerank": 0.5}, true)
	if len(q) == 0 {
		t.Error("expected at least one rank feature clause")
	}
	// empty input -> empty slice (adversarial)
	if q := esoscommon.BuildRankFeatureQuery(map[string]float64{}, true); len(q) != 0 {
		t.Errorf("empty input -> %v", q)
	}
}

func TestBuildQueryStringQuery(t *testing.T) {
	q := esoscommon.BuildQueryStringQuery(&types.MatchTextExpr{MatchingText: "foo"}, false, false)
	if q == nil {
		t.Error("query must not be nil")
	}
	if _, ok := q["query_string"]; !ok {
		t.Errorf("expected query_string key, got %v", q)
	}
}

func TestBuildQueryStringQueryKeepCase(t *testing.T) {
	// Default: the query_string lowercase fold applies — letters fold while
	// query-string operators and non-letter characters (wildcards, quotes)
	// pass through unchanged.
	folded := esoscommon.BuildQueryStringQuery(&types.MatchTextExpr{MatchingText: "*AURORA* AND nebula"}, false, false)
	qs, _ := folded["query_string"].(map[string]interface{})
	if qs == nil {
		t.Fatalf("expected query_string clause, got %v", folded)
	}
	if q, _ := qs["query"].(string); q != "*aurora* AND nebula" {
		t.Errorf("default fold: expected %q, got %q", "*aurora* AND nebula", q)
	}

	// KeepCase=true skips the fold — wildcard patterns like *AURORA* reach
	// the engine with their original case so case-sensitive keyword matches
	// keep working.
	kept := esoscommon.BuildQueryStringQuery(&types.MatchTextExpr{MatchingText: "*AURORA* AND nebula", KeepCase: true}, false, false)
	qs, _ = kept["query_string"].(map[string]interface{})
	if qs == nil {
		t.Fatalf("expected query_string clause, got %v", kept)
	}
	if q, _ := qs["query"].(string); q != "*AURORA* AND nebula" {
		t.Errorf("KeepCase=true must preserve the original casing, got %q", q)
	}
}

func TestParseOrderByExpr(t *testing.T) {
	q := esoscommon.ParseOrderByExpr(&types.OrderByExpr{Fields: []types.OrderByField{{Field: "a", Type: types.SortAsc}}})
	if q == nil {
		t.Error("order by must not be nil")
	}
	if q := esoscommon.ParseOrderByExpr(nil); q != nil {
		t.Errorf("nil should yield nil, got %v", q)
	}
}

func TestGetChunkScore(t *testing.T) {
	if v := esoscommon.GetChunkScore(map[string]interface{}{"_score": 1.5}); v != 1.5 {
		t.Errorf("_score 1.5 -> %v", v)
	}
	if v := esoscommon.GetChunkScore(map[string]interface{}{}); v != 0 {
		t.Errorf("missing score -> %v", v)
	}
}

func TestSortByScore(t *testing.T) {
	in := []map[string]interface{}{
		{"_score": 1.0},
		{"_score": 3.0},
		{"_score": 2.0},
	}
	out := esoscommon.SortByScore(in, 2)
	if len(out) != 2 {
		t.Fatalf("limit 2 -> %d", len(out))
	}
	if out[0]["_score"].(float64) < out[1]["_score"].(float64) {
		t.Error("should be sorted by score desc")
	}
}

func TestSortByFields(t *testing.T) {
	in := []map[string]interface{}{
		{"a": 1.0},
		{"a": 3.0},
	}
	out := esoscommon.SortByFields(in, &types.OrderByExpr{Fields: []types.OrderByField{{Field: "a", Type: types.SortDesc}}})
	if len(out) != 2 || out[0]["a"].(float64) < out[1]["a"].(float64) {
		t.Errorf("sort by fields desc wrong: %v", out)
	}
}

func TestCalculateScores(t *testing.T) {
	in := []map[string]interface{}{
		{"score": 1.0, "pagerank": 0.5},
	}
	out := esoscommon.CalculateScores(in, "score", "pagerank")
	if len(out) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(out))
	}
}

func TestNormalizeMemoryMessageChunks(t *testing.T) {
	in := []map[string]interface{}{
		{"content_ltks": "hi", "message_type_kwd": "chat", "status_int": 1, "q_1_vec": []float32{0.1}},
	}
	esoscommon.NormalizeMemoryMessageChunks(in)
	c := in[0]
	if c["content"] != "hi" {
		t.Errorf("content_ltks should map to content, got %v", c["content"])
	}
	if c["message_type"] != "chat" {
		t.Errorf("message_type_kwd should map to message_type, got %v", c["message_type"])
	}
	if c["status"] != true {
		t.Errorf("status_int 1 should map to status true, got %v", c["status"])
	}
	if c["content_embed"] == nil {
		t.Error("vector field q_1_vec should map to content_embed")
	}
	if _, ok := c["content_ltks"]; ok {
		t.Error("content_ltks should be deleted after remap")
	}
}

func TestMapMemoryMessageToESDoc(t *testing.T) {
	doc := esoscommon.MapMemoryMessageToESDoc(map[string]interface{}{"id": "1", "content": "x"})
	if doc == nil {
		t.Error("doc must not be nil")
	}
}

func TestMapMemoryMessageESConditionFields(t *testing.T) {
	out := esoscommon.MapMemoryMessageESConditionFields(map[string]interface{}{"message_type": "x"})
	if out == nil {
		t.Error("must not be nil")
	}
}

func TestMapMemoryMessageESUpdateFields(t *testing.T) {
	out := esoscommon.MapMemoryMessageESUpdateFields(map[string]interface{}{"content": "x"})
	if out == nil {
		t.Error("must not be nil")
	}
}

func TestMemoryMessageStatusBool(t *testing.T) {
	if !esoscommon.MemoryMessageStatusBool(true) {
		t.Error("true -> true")
	}
	if !esoscommon.MemoryMessageStatusBool("weird") {
		t.Error("non-empty string should be true")
	}
}

func TestMemoryMessageStatusInt(t *testing.T) {
	if v := esoscommon.MemoryMessageStatusInt(1); v != 1 {
		t.Errorf("int 1 -> %v", v)
	}
	if v := esoscommon.MemoryMessageStatusInt("active"); v != 1 {
		t.Errorf("string active -> %v", v)
	}
}

func TestMemoryMessageVectorProperty(t *testing.T) {
	p := esoscommon.MemoryMessageVectorProperty(128, esoscommon.ESVectorField)
	if p == nil {
		t.Error("property must not be nil")
	}
}

func TestGetMemoryMessageMapping(t *testing.T) {
	m := esoscommon.GetMemoryMessageMapping(128, esoscommon.ESVectorField)
	if m == nil {
		t.Error("mapping must not be nil")
	}
}

// TestMemoryMessageBasePropertiesCoverTheEnvelope pins the columns an existing
// memory index is topped up with. A column that is declared only inside the
// mapping factory can never reach an index created before it existed, and the
// first write then leaves its type to dynamic mapping.
func TestMemoryMessageBasePropertiesCoverTheEnvelope(t *testing.T) {
	base := esoscommon.MemoryMessageBaseProperties()
	if _, ok := base["mentioned_at"]; !ok {
		t.Fatal("mentioned_at is missing from the envelope columns")
	}
	dated, _ := base["mentioned_at"].(map[string]interface{})
	if dated["type"] != "date" {
		t.Fatalf("mentioned_at = %#v, want a date column", base["mentioned_at"])
	}
	for _, field := range []string{"session_id", "valid_at", "invalid_at", "forget_at", "message_type_kwd", "status_int", "message_id"} {
		if _, ok := base[field]; !ok {
			t.Fatalf("%s is missing from the envelope columns", field)
		}
	}

	// The factory must stay the union of the envelope, the extra columns and the
	// vector field, or the top-up would resurrect a column the factory dropped.
	mapping := esoscommon.GetMemoryMessageMapping(128, esoscommon.ESVectorField)
	properties, _ := mapping["mappings"].(map[string]interface{})["properties"].(map[string]interface{})
	for name := range base {
		if _, ok := properties[name]; !ok {
			t.Fatalf("factory mapping dropped envelope column %q", name)
		}
	}
	for name := range esoscommon.MemoryMessageExtraProperties() {
		if _, ok := properties[name]; !ok {
			t.Fatalf("factory mapping dropped extra column %q", name)
		}
	}
	if _, ok := properties[esoscommon.MemoryMessageVectorField(128)]; !ok {
		t.Fatal("factory mapping dropped the vector field")
	}
}

func TestRefreshChunkIndex(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		ok     bool
	}{
		{200, `{"_shards":{"failed":0}}`, true},
		{404, `{"error":{"type":"index_not_found_exception"}}`, true},
		{404, `{}`, false},
		{200, `{"_shards":{"failed":1}}`, false},
		{200, `{"_shards":{}}`, false},
		{200, `{}`, false},
		{503, `{"_shards":{"failed":0}}`, false},
	} {
		err := esoscommon.RefreshChunkIndex(t.Context(), func(r *http.Request) (*http.Response, error) {
			if r.Method != "POST" || r.URL.Path != "/ragflow_test/_refresh" {
				t.Fatalf("unexpected request %s %s", r.Method, r.URL)
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		}, "ragflow_test")
		if (err == nil) != tc.ok {
			t.Errorf("response %d %s: %v", tc.status, tc.body, err)
		}
	}

}

func TestChunkSourceDecodesStoredExtraOnlyOnRead(t *testing.T) {
	const object = `{"handle":18446744073709551615}`
	quoted, _ := json.Marshal(object)
	for _, value := range []any{json.RawMessage(object), object, string(quoted)} {
		data, _ := json.Marshal(map[string]any{"extra": value, "score": 1})
		var row esoscommon.ChunkSource
		if err := json.Unmarshal(data, &row); err != nil {
			t.Fatal(err)
		}
		extra, ok := row["extra"].(map[string]any)
		if !ok || extra["handle"] != json.Number("18446744073709551615") || row["score"] != float64(1) {
			t.Fatal(row)
		}
		row["id"] = "chunk"
		fields := (esoscommon.ChunkResults{}).GetFields([]map[string]any{row}, []string{"extra"})
		if got, _ := fields["chunk"]["extra"].(map[string]any); got["handle"] != extra["handle"] {
			t.Fatalf("projected extra lost the handle: %v", got)
		}
	}
	for _, value := range []string{`{"extra":"{bad"}`, `{"extra":[]}`} {
		var row esoscommon.ChunkSource
		if err := json.Unmarshal([]byte(value), &row); err == nil {
			t.Fatalf("accepted %s", value)
		}
	}
	if _, _, err := esoscommon.CopyChunkFields(map[string]any{"extra": object}); err == nil {
		t.Fatal("accepted text on write")
	}
}

func TestUpdateByQueryResults(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		ok     bool
	}{
		{200, `{"updated":0,"failures":[]}`, true},
		{200, `{"updated":1,"timed_out":true}`, false},
		{200, `{"updated":1,"version_conflicts":2}`, false},
		{200, `{"updated":1,"failures":[{"cause":{"reason":"bad mapping"}}]}`, false},
		{200, `{"updated":1,"timed_out":"true"}`, false},
		{200, `{"updated":1,"version_conflicts":"1"}`, false},
		{200, `{"updated":1,"failures":{}}`, false},
		{200, `{"updated":1.5}`, false},
		{200, `{}`, false},
		{200, `{"updated":`, false},
		{503, `{"updated":1}`, false},
	} {
		err := esoscommon.UpdateChunksByQuery(t.Context(), func(r *http.Request) (*http.Response, error) {
			if r.Method != http.MethodPost || r.URL.Path != "/ragflow_test/_update_by_query" {
				t.Fatalf("unexpected request %s %s", r.Method, r.URL)
			}
			return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		}, "ragflow_test", map[string]any{"term": map[string]any{"doc_id": "a"}}, map[string]any{"available_int": 1})
		if (err == nil) != tc.ok {
			t.Errorf("response %d %s: %v", tc.status, tc.body, err)
		}
	}
}

func TestChunkExtraSingleUpdate(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  string
	}{
		{map[string]any{"handle": uint64(1<<64 - 1)}, `{"handle":18446744073709551615}`},
		{map[string]any{}, "{}"},
		{nil, "{}"},
	} {
		fields, _, err := esoscommon.CopyChunkFields(map[string]any{"extra": tc.value})
		if err != nil {
			t.Fatal(err)
		}
		body, err := esoscommon.ChunkUpdate(fields, nil)
		if err != nil {
			t.Fatal(err)
		}
		var update struct {
			Doc map[string]any `json:"doc"`
		}
		if err := json.Unmarshal(body, &update); err != nil || update.Doc["extra"] != tc.want {
			t.Fatalf("update=%s err=%v", body, err)
		}
	}
}

func TestChunkExtraMappings(t *testing.T) {
	for _, file := range []string{"mapping.json", "os_mapping.json"} {
		body, err := esoscommon.BuildIndexTemplate("chunks", "ragflow_*", "", file)
		if err != nil {
			t.Fatal(err)
		}
		if body.Priority != 1 || body.Template["settings"] == nil {
			t.Fatalf("%s: expected chunk settings and default priority 1", file)
		}
		props := body.Template["mappings"].(map[string]any)["properties"].(map[string]any)
		if extra, _ := props["extra"].(map[string]any); extra["type"] != "text" || extra["index"] != false {
			t.Errorf("%s: expected unindexed text, got %v", file, extra)
		}
		for _, key := range types.ChunkObjectColumns() {
			if field, _ := props[key].(map[string]any); field["type"] != "object" || field["enabled"] != false {
				t.Errorf("%s: %s mapping = %v", file, key, field)
			}
		}
	}
}

func TestMetadataIndexTemplate(t *testing.T) {
	body, err := esoscommon.BuildIndexTemplate("metadata", "ragflow_doc_meta_*", "doc_meta_es_mapping.json", "mapping.json", 0)
	if err != nil {
		t.Fatal(err)
	}
	mapping := body.Template["mappings"].(map[string]any)
	if body.Priority != 0 || mapping["dynamic"] != "runtime" {
		t.Errorf("priority = %d, dynamic = %v", body.Priority, mapping["dynamic"])
	}
	props := mapping["properties"].(map[string]any)
	for _, key := range types.ChunkObjectColumns() {
		if _, ok := props[key]; ok {
			t.Errorf("metadata template includes chunk column %q", key)
		}
	}
}

func TestChunkObjectColumns(t *testing.T) {
	props := esoscommon.DefaultChunkMapping()["mappings"].(map[string]any)["properties"].(map[string]any)
	for _, key := range types.ChunkObjectColumns() {
		field, _ := props[key].(map[string]any)
		if field["type"] != "object" || field["enabled"] != false {
			t.Errorf("%s mapping = %v", key, field)
		}
		var src esoscommon.ChunkSource
		if err := json.Unmarshal([]byte(`{"`+key+`":{"id":18446744073709551615}}`), &src); err != nil {
			t.Fatal(err)
		}
		if v := src[key].(map[string]any)["id"]; v != json.Number("18446744073709551615") {
			t.Errorf("%s.id = %v", key, v)
		}
		src["id"] = "chunk"
		projected := (esoscommon.ChunkResults{}).GetFields([]map[string]any{src}, []string{key})
		if obj, _ := projected["chunk"][key].(map[string]any); obj["id"] != json.Number("18446744073709551615") {
			t.Errorf("projected %s = %#v", key, projected)
		}
		for _, query := range []map[string]any{nil, {"match_all": map[string]any{}}} {
			body, err := esoscommon.ChunkUpdate(map[string]any{key: map[string]any{}}, query)
			if err != nil || !strings.Contains(string(body), `"replace":["`+key+`"]`) {
				t.Errorf("%s replacement: %s %v", key, body, err)
			}
		}
	}
}

func TestChunkObjectWriteContract(t *testing.T) {
	for _, key := range types.ChunkObjectColumns() {
		for _, v := range []any{nil, map[string]any(nil), []any{1}, "note", json.RawMessage("null"), json.RawMessage("{"), 7, true} {
			if _, _, err := esoscommon.CopyChunkFields(map[string]any{key: v}); err == nil {
				t.Errorf("accepted %s=%#v", key, v)
			}
		}
		for _, raw := range []string{`"note"`, `"{}"`, `[]`, `1`} {
			var src esoscommon.ChunkSource
			if err := json.Unmarshal([]byte(`{"`+key+`":`+raw+`}`), &src); err == nil {
				t.Errorf("accepted source %s=%s", key, raw)
			}
		}
		var src esoscommon.ChunkSource
		if err := json.Unmarshal([]byte(`{"`+key+`":null}`), &src); err != nil {
			t.Fatal(err)
		}
		if obj, _ := src[key].(map[string]any); obj == nil || len(obj) != 0 {
			t.Errorf("clear lost: %#v", src)
		}
		for _, q := range []map[string]any{nil, {"match_all": map[string]any{}}} {
			for _, v := range []any{nil, map[string]any(nil), "bad", []any{}} {
				if _, err := esoscommon.ChunkUpdate(map[string]any{key: v, "available_int": 1}, q); err == nil {
					t.Errorf("accepted invalid %q update %#v byQuery=%v", key, v, q != nil)
				}
			}
		}
	}
}
