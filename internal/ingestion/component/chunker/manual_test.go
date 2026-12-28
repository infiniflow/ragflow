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

package chunker

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/ingestion/component/schema"
)

// manualChunkerInput is a small builder for a structured (output_format=chunks)
// upstream payload, mirroring the shape the Parser emits for PDF/JSON output.
func manualChunkerInput(name string, items ...map[string]any) map[string]any {
	return map[string]any{
		"name":          name,
		"output_format": "chunks",
		"chunks":        items,
	}
}

// posItem builds a chunk item carrying a PDF position matrix
// [page,left,right,top,bottom] under the `_pdf_positions` key (matching
// schema.ChunkDoc.PDFPositions).
func posItem(text string, page, left, right, top, bottom float64) map[string]any {
	return map[string]any{
		"text":           text,
		"doc_type_kwd":   "text",
		"_pdf_positions": [][]float64{{page, left, right, top, bottom}},
	}
}

// mustPosJSON marshals a single 5-tuple position matrix into the
// json.RawMessage form used by lineRecord.pdfPositions / positions.
func mustPosJSON(t *testing.T, page, left, right, top, bottom float64) json.RawMessage {
	t.Helper()
	b, err := json.Marshal([][]float64{{page, left, right, top, bottom}})
	if err != nil {
		t.Fatalf("marshal positions: %v", err)
	}
	return b
}

func plainItem(text string) map[string]any {
	return map[string]any{"text": text, "doc_type_kwd": "text"}
}

func mustManual(t *testing.T, params map[string]any) *ManualChunkerComponent {
	t.Helper()
	c, err := NewManualChunker(params)
	if err != nil {
		t.Fatalf("NewManualChunker: %v", err)
	}
	mc, ok := c.(*ManualChunkerComponent)
	if !ok {
		t.Fatalf("NewManualChunker returned %T, want *ManualChunkerComponent", c)
	}
	return mc
}

// manualChunkTexts pulls the ordered chunk texts out of a chunker output map.
func manualChunkTexts(out map[string]any) []string {
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	out2 := make([]string, 0, len(chunks))
	for _, ck := range chunks {
		if s, _ := ck["text"].(string); s != "" {
			out2 = append(out2, s)
		}
	}
	return out2
}

// TestManualChunker_Registered pins that the component is discoverable via the
// runtime registry under the CategoryIngestion category with non-empty
// input/output metadata.
func TestManualChunker_Registered(t *testing.T) {
	factory, cat, meta, ok := runtime.DefaultRegistry.Lookup(ComponentNameManualChunker)
	if !ok {
		t.Fatal("ManualChunker: registry miss")
	}
	if cat != runtime.CategoryIngestion {
		t.Errorf("category = %q, want %q", cat, runtime.CategoryIngestion)
	}
	if factory == nil {
		t.Error("factory is nil")
	}
	if len(meta.Inputs) == 0 {
		t.Error("inputs metadata empty")
	}
	if len(meta.Outputs) == 0 {
		t.Error("outputs metadata empty")
	}
}

// TestManualChunker_Empty is the trivial boundary: no records => empty outputs.
func TestManualChunker_Empty(t *testing.T) {
	c := mustManual(t, map[string]any{"levels": [][]string{{`^# `}}})
	out, err := c.Invoke(t.Context(), nil, map[string]any{"name": "doc"})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 0 {
		t.Errorf("chunks = %d, want 0", len(chunks))
	}
}

// TestManualChunker_NoPositionsEqualsGroupChunker is the regression lock: when
// the upstream payload carries NO physical coordinates (e.g. docx, which Go
// emits in document-logical order — exactly as Python's manual docx branch,
// which performs no coordinate resort), ManualChunker MUST behave bit-for-bit
// like GroupTitleChunker. Any divergence here is an unintended regression.
func TestManualChunker_NoPositionsEqualsGroupChunker(t *testing.T) {
	var mkLevels = [][]string{{`^# `}, {`^## `}}
	input := manualChunkerInput("doc",
		plainItem("# H1"),
		plainItem("body under h1 a"),
		plainItem("body under h1 b"),
		plainItem("## H2"),
		plainItem("body under h2"),
		plainItem("more body under h2"),
	)

	gc, err := NewGroupTitleChunker(map[string]any{"levels": mkLevels})
	if err != nil {
		t.Fatalf("NewGroupTitleChunker: %v", err)
	}
	gOut, err := gc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("group Invoke: %v", err)
	}

	mc := mustManual(t, map[string]any{"levels": mkLevels})
	mOut, err := mc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("manual Invoke: %v", err)
	}

	gChunks, _ := schema.ChunkCarrierToMaps(gOut["chunks"])
	mChunks, _ := schema.ChunkCarrierToMaps(mOut["chunks"])
	if !reflect.DeepEqual(gChunks, mChunks) {
		t.Fatalf("ManualChunker output diverges from GroupTitleChunker on no-coordinate input\n group: %#v\n manual: %#v", gChunks, mChunks)
	}
}

// TestManualChunker_SortsByPageTopLeft is the core behavioural difference
// vs. GroupTitleChunker. For a multi-column / manual PDF, the parser emits
// records in READING order (column-by-column), not in PHYSICAL/top-down
// order. ManualChunker must resort records by (page, top, left) before
// grouping so that, e.g., the left column's content precedes the right
// column's when they share a page band.
func TestManualChunker_SortsByPageTopLeft(t *testing.T) {
	// page 1, all body (no heading markers). Physical layout:
	//   top=100, left=10  -> "left col top"
	//   top=100, left=400 -> "right col"
	//   top=300, left=10  -> "left col bottom"
	//   top=400, left=200 -> "footer title"
	// Parser reading order is scrambled relative to physical order.
	input := manualChunkerInput("doc",
		posItem("footer title", 1, 200, 400, 400, 500),
		posItem("left col bottom", 1, 10, 200, 300, 400),
		posItem("right col", 1, 400, 600, 100, 400),
		posItem("left col top", 1, 10, 200, 100, 200),
	)

	mc := mustManual(t, map[string]any{"levels": [][]string{{`^# `}}})
	out, err := mc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	// Whether merged into one chunk or several, the concatenated text MUST
	// follow physical order: left col top, right col, left col bottom,
	// footer title.
	var full strings.Builder
	for _, s := range manualChunkTexts(out) {
		full.WriteString(s)
		full.WriteString("\n")
	}
	joined := full.String()
	wantOrder := []string{"left col top", "right col", "left col bottom", "footer title"}
	last := -1
	for _, w := range wantOrder {
		idx := strings.Index(joined, w)
		if idx < 0 {
			t.Fatalf("expected %q to appear in manual output %q", w, joined)
		}
		if idx <= last {
			t.Fatalf("physical order violated: %q appears after a later element in %q", w, joined)
		}
		last = idx
	}
}

// TestManualChunker_SortDiffersFromGroupWhenPositionsPresent proves the resort
// actually fires (and is not a no-op): the same scrambled input must produce a
// DIFFERENT text order from GroupTitleChunker, which groups in input order.
func TestManualChunker_SortDiffersFromGroupWhenPositionsPresent(t *testing.T) {
	input := manualChunkerInput("doc",
		posItem("parser-reads-2nd-col-first", 1, 400, 600, 100, 400),
		posItem("parser-reads-1st-col-first", 1, 10, 200, 100, 200),
	)

	gc, _ := NewGroupTitleChunker(map[string]any{"levels": [][]string{{`^# `}}})
	gOut, err := gc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("group Invoke: %v", err)
	}
	mc := mustManual(t, map[string]any{"levels": [][]string{{`^# `}}})
	mOut, err := mc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("manual Invoke: %v", err)
	}
	if reflect.DeepEqual(gOut["chunks"], mOut["chunks"]) {
		t.Fatalf("ManualChunker did not reorder relative to GroupTitleChunker; both = %#v", mOut["chunks"])
	}
	// ManualChunker must place the 1st-column item first.
	if texts := manualChunkTexts(mOut); len(texts) == 0 || !strings.Contains(texts[0], "1st-col") {
		t.Fatalf("expected 1st-column text first in manual output, got %#v", texts)
	}
}

// TestManualChunker_MergesPositions pins parity with GroupTitleChunker: when
// adjacent text records are merged into one chunk, the PDF position matrices
// are MERGED across the merged records (not dropped), and parser position tags
// are stripped from the text.
func TestManualChunker_MergesPositions(t *testing.T) {
	input := manualChunkerInput("doc",
		posItem("body one", 1, 10, 20, 30, 40),
		posItem("body two", 2, 15, 25, 35, 45),
	)
	mc := mustManual(t, map[string]any{"levels": [][]string{{`^# `}}})
	out, err := mc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	found := false
	for _, ck := range chunks {
		text, _ := ck["text"].(string)
		if !strings.Contains(text, "body one") || !strings.Contains(text, "body two") {
			continue
		}
		found = true
		if strings.Contains(text, "@@") {
			t.Errorf("parser position tags leaked into chunk text: %q", text)
		}
		pos, ok := ck["_pdf_positions"].([][]any)
		if !ok {
			t.Fatalf("_pdf_positions missing or wrong type %T on merged group chunk", ck["_pdf_positions"])
		}
		if len(pos) != 2 {
			// Hard fail: the page/top/left checks below would index out of
			// range if the merged matrix does not have exactly two rows.
			t.Fatalf("merged _pdf_positions = %d rows, want 2 (both records)", len(pos))
		}
		// Merged matrix must itself be sorted by (page, top, left) — the
		// same key positionRowLess uses when merging.
		if positionRowLess(pos[1], pos[0]) {
			t.Errorf("merged _pdf_positions not sorted by (page, top, left): %v", pos)
		}
	}
	if !found {
		t.Fatal("merged body group chunk not found in output")
	}
}

// TestSortRecordsByPosition_Unit pins the comparator directly: (page, top,
// left) ascending, stable for equal keys, and records without positions keep
// their original relative order (so a no-coordinate payload is untouched).
func TestSortRecordsByPosition_Unit(t *testing.T) {
	recs := []lineRecord{
		{text: "a", pdfPositions: mustPosJSON(t, 1, 200, 300, 400, 500)},
		{text: "b", pdfPositions: mustPosJSON(t, 1, 10, 100, 300, 400)},
		{text: "c", pdfPositions: mustPosJSON(t, 1, 10, 100, 100, 200)},
		{text: "d"}, // no position
	}
	sortRecordsByPosition(recs)
	got := []string{recs[0].text, recs[1].text, recs[2].text, recs[3].text}
	want := []string{"c", "b", "a", "d"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sorted order = %v, want %v", got, want)
	}
}

// TestHasPdfPositions is a tiny white-box check for the gate that decides
// whether a resort is performed at all.
func TestHasPdfPositions(t *testing.T) {
	if hasPdfPositions([]lineRecord{{text: "x"}}) {
		t.Error("plain record should report no positions")
	}
	if !hasPdfPositions([]lineRecord{{text: "x", pdfPositions: mustPosJSON(t, 1, 1, 1, 1, 1)}}) {
		t.Error("record with pdf_positions should report positions")
	}
	if !hasPdfPositions([]lineRecord{{text: "x", positions: mustPosJSON(t, 1, 1, 1, 1, 1)}}) {
		t.Error("record with positions should report positions")
	}
}

// parserShapedItem builds a chunk item that mirrors EXACTLY the JSON shape the
// Go PDF parser emits via pdfParseResultToJSON (see
// TestPDFParseResultToJSON_NormalizesCoreFields): _pdf_positions is a [][]any
// with 1-based page numbers, accompanied by layout / page_number /
// doc_type_kwd. Using [][]any — not [][]float64 — matters: that is the concrete
// in-memory type the parser produces, and recordsFromStructured must consume it
// after the decodeChunkerFromUpstream JSON round-trip.
func parserShapedItem(text string, page, left, right, top, bottom float64) map[string]any {
	return map[string]any{
		"text":           text,
		"doc_type_kwd":   "text",
		"layout":         "text",
		"page_number":    int(page),
		"_pdf_positions": [][]any{{page, left, right, top, bottom}},
	}
}

// legacyPosItem is like posItem but uses the legacy `positions` key instead of
// the structured `_pdf_positions` key.
func legacyPosItem(text string, page, left, right, top, bottom float64) map[string]any {
	return map[string]any{
		"text":         text,
		"doc_type_kwd": "text",
		"positions":    [][]float64{{page, left, right, top, bottom}},
	}
}

// TestManualChunker_RealParserShapedPayload exercises the EXACT payload shape
// the Go PDF parser delivers to the chunker (pdfParseResultToJSON ->
// recordsFromStructured). It closes the coverage gap where the template
// integration test only feeds a .txt fixture (no coordinates): here a
// coordinate-bearing, parser-shaped multi-column doc proves the (page, top,
// left) resort actually fires and produces a different order from
// GroupTitleChunker (which groups in parser reading order).
func TestManualChunker_RealParserShapedPayload(t *testing.T) {
	input := manualChunkerInput("doc",
		// Parser reading order (column-by-column) is scrambled vs physical.
		parserShapedItem("right column, read first", 1, 400, 600, 100, 400),
		parserShapedItem("left column, read second", 1, 10, 200, 100, 200),
	)

	gc, _ := NewGroupTitleChunker(map[string]any{"levels": [][]string{{`^# `}}})
	gOut, err := gc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("group Invoke: %v", err)
	}
	mc := mustManual(t, map[string]any{"levels": [][]string{{`^# `}}})
	mOut, err := mc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("manual Invoke: %v", err)
	}
	if reflect.DeepEqual(gOut["chunks"], mOut["chunks"]) {
		t.Fatalf("ManualChunker did not reorder parser-shaped payload; both = %#v", mOut["chunks"])
	}
	// Physical (page, top, left) order must put the left column first.
	if texts := manualChunkTexts(mOut); len(texts) == 0 || !strings.Contains(texts[0], "left column") {
		t.Fatalf("expected left-column text first after resort, got %#v", texts)
	}
}

// TestManualChunker_LegacyPositionsKeyTriggersSort pins that the resort fires
// when records carry the LEGACY `positions` key rather than the structured
// `_pdf_positions` key. firstPositionRow (and thus the shared pdfPosRowLess
// comparator) must read both forms, otherwise a payload emitted with the old
// key would silently skip the resort.
func TestManualChunker_LegacyPositionsKeyTriggersSort(t *testing.T) {
	input := manualChunkerInput("doc",
		legacyPosItem("right column, read first", 1, 400, 600, 100, 400),
		legacyPosItem("left column, read second", 1, 10, 200, 100, 200),
	)
	mc := mustManual(t, map[string]any{"levels": [][]string{{`^# `}}})
	out, err := mc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	// Without the legacy-key path the output would keep parser reading order
	// (right column before left). The resort must place the left column first.
	if texts := manualChunkTexts(out); len(texts) == 0 || !strings.Contains(texts[0], "left column") {
		t.Fatalf("legacy `positions` key did not trigger resort; got %#v", texts)
	}
}

// TestManualChunker_MixedPositionedAndPlain exercises the boundary where a
// payload mixes coordinate-bearing records with coordinate-free records. A
// single document type will not usually do this (production payloads are
// homogeneously positioned-or-plain), but the sort must not corrupt order when
// it happens: the contiguous positioned run reorders by (page, top, left) and
// coordinate-free records keep their ORIGINAL relative order. (Go's stable
// sort only reorders within a contiguous positioned run — a coordinate-free
// record between two positioned records correctly stops the reorder from
// crossing it, which is why the positioned records here are kept adjacent.)
func TestManualChunker_MixedPositionedAndPlain(t *testing.T) {
	input := manualChunkerInput("doc",
		plainItem("plain A"),
		posItem("right col", 1, 400, 600, 100, 400),
		posItem("left col", 1, 10, 200, 100, 200),
		plainItem("plain B"),
	)
	mc := mustManual(t, map[string]any{"levels": [][]string{{`^# `}}})
	out, err := mc.Invoke(t.Context(), nil, input)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	joined := strings.Join(manualChunkTexts(out), "\n")
	// The contiguous positioned run keeps physical order relative to itself.
	if i, j := strings.Index(joined, "left col"), strings.Index(joined, "right col"); i < 0 || j < 0 || i > j {
		t.Fatalf("positioned records not in physical order in %q", joined)
	}
	// Coordinate-free records keep their original relative order.
	if i, j := strings.Index(joined, "plain A"), strings.Index(joined, "plain B"); i < 0 || j < 0 || i > j {
		t.Fatalf("coordinate-free records lost original order in %q", joined)
	}
}

// TestNewManualChunker_StripsUnsupportedTitleParams pins the issue #20139
// contract: the three title-family params that the operator form accepts but
// ManualChunker cannot honour (`method`, `chunk_token_cap`,
// `include_heading_content`) must not be propagated to `c.param`, regardless
// of what the caller passed. The fix strips them inside NewManualChunker
// with a `common.Warn` so the silent-ignore failure mode becomes a visible
// log line. Runtime semantics are unchanged because the group path would
// have ignored them anyway.
func TestNewManualChunker_StripsUnsupportedTitleParams(t *testing.T) {
	cases := []struct {
		name   string
		params map[string]any
	}{
		{
			name: "method downgrade attempt is dropped",
			params: map[string]any{
				"method":                  "naive",
				"levels":                  [][]string{{`^# `}},
				"chunk_token_cap":         128,
				"include_heading_content": true,
			},
		},
		{
			name: "method upgrade attempt is dropped",
			params: map[string]any{
				"method":                  "hierarchy",
				"levels":                  [][]string{{`^# `}},
				"chunk_token_cap":         256,
				"include_heading_content": false,
			},
		},
		{
			name: "only cap and heading flag set",
			params: map[string]any{
				"levels":                  [][]string{{`^# `}},
				"chunk_token_cap":         1024,
				"include_heading_content": true,
			},
		},
		{
			name:   "no unsupported params is the baseline",
			params: map[string]any{"levels": [][]string{{`^# `}}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := mustManual(t, tc.params)
			if got, want := c.param.TitleChunkerParam.Method, "group"; got != want {
				t.Errorf("Method = %q, want %q (ManualChunker pins method=group)", got, want)
			}
			if got := c.param.TitleChunkerParam.ChunkTokenCap; got != 512 {
				t.Errorf("ChunkTokenCap = %d, want 512 (stripped before Update)", got)
			}
			if got := c.param.TitleChunkerParam.IncludeHeadingContent; got != false {
				t.Errorf("IncludeHeadingContent = %v, want false (stripped before Update)", got)
			}
		})
	}
}

// TestNewManualChunker_KeepsSupportedParamsAroundPinnedOnes pins that the
// three pinned keys do not bleed into the rest of the conf: levels, hierarchy
// and root_chunk_as_heading still flow through to `c.param` exactly as before.
func TestNewManualChunker_KeepsSupportedParamsAroundPinnedOnes(t *testing.T) {
	c := mustManual(t, map[string]any{
		"method":                  "naive", // dropped
		"chunk_token_cap":         999,     // dropped
		"include_heading_content": true,    // dropped
		"levels":                  [][]string{{`^# `}, {`^## `}},
		"hierarchy":               2,
		"root_chunk_as_heading":   true,
	})
	if len(c.param.TitleChunkerParam.Levels) != 2 {
		t.Errorf("Levels len = %d, want 2", len(c.param.TitleChunkerParam.Levels))
	} else {
		if got := c.param.TitleChunkerParam.Levels[0]; len(got) == 0 || got[0] != "^# " {
			t.Errorf("Levels[0] = %#v, want [\"^# \"]", got)
		}
		if got := c.param.TitleChunkerParam.Levels[1]; len(got) == 0 || got[0] != "^## " {
			t.Errorf("Levels[1] = %#v, want [\"^## \"]", got)
		}
	}
	if c.param.TitleChunkerParam.Hierarchy == nil || *c.param.TitleChunkerParam.Hierarchy != 2 {
		t.Errorf("Hierarchy = %v, want pointer to 2", c.param.TitleChunkerParam.Hierarchy)
	}
	if !c.param.TitleChunkerParam.RootChunkAsHeading {
		t.Errorf("RootChunkAsHeading = false, want true")
	}
	if c.param.TitleChunkerParam.Method != "group" {
		t.Errorf("Method = %q, want group (still pinned even with other params set)", c.param.TitleChunkerParam.Method)
	}
}

func TestManualAndGroupChunker_MediaPreservesHeadingContextAndAvoidsHeadingStub(t *testing.T) {
	levels := [][]string{{`^# `, `^## `}}
	tbl := tableItem(t, titleTestTableHTML)
	wantTable := renderedChunkText(t, tbl)

	cases := []struct {
		name  string
		items []map[string]any
		want  []string
	}{
		{
			name: "heading directly before table folds onto post-table continuation",
			items: []map[string]any{
				plainItem("# 3.1 部署步骤"),
				tbl,
				plainItem("完成服务配置后请先检查环境变量与监听端口设置，确认数据库连接参数与缓存策略符合预期后再启动主进程并验证接口响应。"),
				plainItem("# 3.2 下一步"),
				plainItem("完成验证后归档记录。"),
			},
			want: []string{
				wantTable,
				"# 3.1 部署步骤\n完成服务配置后请先检查环境变量与监听端口设置，确认数据库连接参数与缓存策略符合预期后再启动主进程并验证接口响应。\n",
				"# 3.2 下一步\n完成验证后归档记录。\n",
			},
		},
		{
			name: "heading with pre-table intro carries open headings onto post-table continuation",
			items: []map[string]any{
				plainItem("# 第3章 服务配置"),
				plainItem("## 3.1 参数说明"),
				plainItem("详细参数见下表："),
				tbl,
				plainItem("修改上述配置后需重新加载服务生效。"),
			},
			want: []string{
				"# 第3章 服务配置\n## 3.1 参数说明\n详细参数见下表：\n",
				wantTable,
				"# 第3章 服务配置\n## 3.1 参数说明\n修改上述配置后需重新加载服务生效。\n",
			},
		},
		{
			name: "heading before table with no same-section continuation is retained",
			items: []map[string]any{
				plainItem("# 3.1 参数表"),
				tbl,
				plainItem("# 3.2 结论"),
				plainItem("结论说明。"),
			},
			want: []string{
				"# 3.1 参数表\n",
				wantTable,
				"# 3.2 结论\n结论说明。\n",
			},
		},
		{
			name: "sibling subheading after table does not steal previous subheading",
			items: []map[string]any{
				plainItem("# 第1章"),
				plainItem("## 1.1 指标表"),
				tbl,
				plainItem("## 1.2 说明"),
				plainItem("补充说明。"),
			},
			want: []string{
				"# 第1章\n## 1.1 指标表\n",
				wantTable,
				"# 第1章\n## 1.2 说明\n补充说明。\n",
			},
		},
		{
			name: "consecutive tables keep deferred heading for trailing continuation",
			items: []map[string]any{
				plainItem("# 4.1 对比数据"),
				tbl,
				tbl,
				plainItem("上述两表展示了完整对照结果。"),
			},
			want: []string{
				wantTable,
				wantTable,
				"# 4.1 对比数据\n上述两表展示了完整对照结果。\n",
			},
		},
	}

	for _, tc := range cases {
		for _, variant := range []string{"manual", "group"} {
			t.Run(tc.name+"/"+variant, func(t *testing.T) {
				var comp runtime.Component
				var err error
				params := map[string]any{"levels": levels, "hierarchy": 1}
				if variant == "manual" {
					comp, err = NewManualChunker(params)
				} else {
					comp, err = NewGroupTitleChunker(params)
				}
				if err != nil {
					t.Fatalf("construct %s: %v", variant, err)
				}
				out, err := comp.Invoke(t.Context(), nil, manualChunkerInput("guide.docx", tc.items...))
				if err != nil {
					t.Fatalf("Invoke: %v", err)
				}
				got := manualChunkTexts(out)
				if !reflect.DeepEqual(got, tc.want) {
					t.Fatalf("%s chunks =\n got: %#v\nwant: %#v", variant, got, tc.want)
				}
			})
		}
	}
}

func TestManualChunker_CarriedHeadingDropsSourcePositions(t *testing.T) {
	levels := [][]string{{`^# `}}
	tbl := tableItem(t, titleTestTableHTML, map[string]any{
		"_pdf_positions": [][]float64{{1, 10, 200, 50, 90}},
	})
	comp := mustManual(t, map[string]any{"levels": levels, "hierarchy": 1})
	out, err := comp.Invoke(t.Context(), nil, manualChunkerInput("guide.pdf",
		posItem("# 1. Overview", 1, 10, 200, 10, 20),
		posItem("Intro before table.", 1, 10, 200, 25, 40),
		tbl,
		posItem("Body after table on page two.", 2, 10, 200, 10, 30),
	))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3: %#v", len(chunks), chunks)
	}
	postText, _ := chunks[2]["text"].(string)
	if postText != "# 1. Overview\nBody after table on page two.\n" {
		t.Fatalf("post-table text = %q, want carried heading", postText)
	}
	pos, ok := chunks[2]["_pdf_positions"].([][]any)
	if !ok || len(pos) != 1 || pos[0][0] != float64(2) {
		t.Fatalf("carried heading leaked page-1 positions into page-2 chunk: %#v", chunks[2]["_pdf_positions"])
	}
}

func TestGroupAndManualChunker_RootChunkAsHeadingPreservesLeadingMediaAndAvoidsDuplicateHeading(t *testing.T) {
	levels := [][]string{{`^# `, `^## `}}

	t.Run("heading directly before image keeps image chunk", func(t *testing.T) {
		img := map[string]any{
			"text":           "",
			"doc_type_kwd":   "image",
			"image":          "data:image/png;base64," + pngBase64,
			"_pdf_positions": [][]float64{{1, 10, 100, 30, 60}},
		}
		comp := mustManual(t, map[string]any{
			"levels":                levels,
			"hierarchy":             1,
			"root_chunk_as_heading": true,
		})
		out, err := comp.Invoke(t.Context(), nil, manualChunkerInput("guide.pdf",
			plainItem("# Overview"),
			img,
			plainItem("Continuation text after the image."),
		))
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
		if len(chunks) != 2 {
			t.Fatalf("got %d chunks, want image + continuation: %#v", len(chunks), chunks)
		}
		if chunks[0]["doc_type_kwd"] != "image" || chunks[0]["image"] != img["image"] {
			t.Fatalf("leading image was dropped or altered: %#v", chunks[0])
		}
		contText, _ := chunks[1]["text"].(string)
		if strings.Count(contText, "# Overview") != 1 {
			t.Fatalf("continuation duplicated or lost root heading: %q", contText)
		}
	})

	t.Run("root heading with intro is not duplicated in post-table continuation", func(t *testing.T) {
		tbl := tableItem(t, titleTestTableHTML)
		comp, err := NewGroupTitleChunker(map[string]any{
			"levels":                levels,
			"hierarchy":             1,
			"root_chunk_as_heading": true,
		})
		if err != nil {
			t.Fatal(err)
		}
		out, err := comp.Invoke(t.Context(), nil, manualChunkerInput("guide.docx",
			plainItem("# Overview"),
			plainItem("Introduction before table."),
			tbl,
			plainItem("Continuation after table."),
		))
		if err != nil {
			t.Fatalf("Invoke: %v", err)
		}
		chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
		if len(chunks) != 2 {
			t.Fatalf("got %d chunks, want table + continuation: %#v", len(chunks), chunks)
		}
		contText, _ := chunks[1]["text"].(string)
		if strings.Count(contText, "# Overview") != 1 {
			t.Fatalf("root heading duplicated in continuation: %q", contText)
		}
	})
}

func TestManualChunker_NestedDeferredHeadingsAcrossMultipleTablesAvoidStub(t *testing.T) {
	levels := [][]string{{`^# `, `^## `}}
	tbl := tableItem(t, titleTestTableHTML)
	wantTable := renderedChunkText(t, tbl)
	comp := mustManual(t, map[string]any{"levels": levels, "hierarchy": 1})
	out, err := comp.Invoke(t.Context(), nil, manualChunkerInput("guide.docx",
		plainItem("# Parent"),
		tbl,
		plainItem("## Child"),
		tbl,
		plainItem("Final body paragraph under parent and child."),
	))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	want := []string{
		wantTable,
		wantTable,
		"# Parent\n## Child\nFinal body paragraph under parent and child.\n",
	}
	if got := manualChunkTexts(out); !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks =\n got: %#v\nwant: %#v", got, want)
	}
}

func TestGroupChunker_OversizedCarriedHeadingNotEmittedAlone(t *testing.T) {
	levels := [][]string{{`^# `, `^## `}}
	tbl := tableItem(t, titleTestTableHTML)
	longHeading := "# " + strings.Repeat("architecture overview ", 80) // > 128 tokens
	comp, err := NewGroupTitleChunker(map[string]any{
		"levels":          levels,
		"hierarchy":       1,
		"chunk_token_cap": 128,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := comp.Invoke(t.Context(), nil, manualChunkerInput("guide.docx",
		plainItem(longHeading),
		plainItem("Intro paragraph."),
		tbl,
		plainItem("Continuation paragraph after table."),
	))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	texts := manualChunkTexts(out)
	tableIdx := -1
	for i, txt := range texts {
		if strings.Contains(txt, "<table>") {
			tableIdx = i
			break
		}
	}
	if tableIdx < 0 {
		t.Fatalf("table chunk missing from output: %#v", texts)
	}
	afterTable := texts[tableIdx+1:]
	wantAfter := []string{"Continuation paragraph after table.\n"}
	if !reflect.DeepEqual(afterTable, wantAfter) {
		t.Fatalf("chunks after table = %#v, want %#v (oversized carried heading must not emit a standalone duplicate chunk)", afterTable, wantAfter)
	}
}

func TestGroupAndManualChunker_LeadingMediaKeptWhenRootChunkAsHeading(t *testing.T) {
	levels := [][]string{{`^# `, `^## `}}
	tbl := tableItem(t, titleTestTableHTML)
	img := map[string]any{
		"text":           "",
		"doc_type_kwd":   "image",
		"image":          "data:image/png;base64," + pngBase64,
		"_pdf_positions": [][]float64{{1, 10, 100, 30, 60}},
	}

	for _, tc := range []struct {
		name    string
		media   map[string]any
		docType string
	}{
		{name: "leading table", media: tbl, docType: "table"},
		{name: "leading image", media: img, docType: "image"},
	} {
		for _, variant := range []struct {
			name  string
			build func() (runtime.Component, error)
		}{
			{
				name: "manual",
				build: func() (runtime.Component, error) {
					return NewManualChunker(map[string]any{
						"levels":                levels,
						"hierarchy":             1,
						"root_chunk_as_heading": true,
					})
				},
			},
			{
				name: "group",
				build: func() (runtime.Component, error) {
					return NewGroupTitleChunker(map[string]any{
						"levels":                levels,
						"hierarchy":             1,
						"root_chunk_as_heading": true,
					})
				},
			},
		} {
			t.Run(tc.name+"/"+variant.name, func(t *testing.T) {
				comp, err := variant.build()
				if err != nil {
					t.Fatalf("build %s chunker: %v", variant.name, err)
				}
				out, err := comp.Invoke(t.Context(), nil, manualChunkerInput("guide.pdf",
					tc.media,
					plainItem("# Section One"),
					plainItem("Body paragraph under section one."),
				))
				if err != nil {
					t.Fatalf("Invoke: %v", err)
				}
				chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
				if len(chunks) != 2 {
					t.Fatalf("got %d chunks, want leading media + section chunk: %#v", len(chunks), chunks)
				}
				if chunks[0]["doc_type_kwd"] != tc.docType {
					t.Fatalf("chunk[0] doc_type_kwd = %v, want %q", chunks[0]["doc_type_kwd"], tc.docType)
				}
				if got := chunks[1]["text"]; got != "# Section One\nBody paragraph under section one.\n" {
					t.Fatalf("chunk[1] text = %q, want section heading and body", got)
				}
			})
		}
	}
}

func TestGroupChunker_DoesNotCarryHeadingAcrossSheetBoundary(t *testing.T) {
	levels := [][]string{{`^# `, `^## `}}
	tbl := tableItem(t, titleTestTableHTML)
	comp, err := NewGroupTitleChunker(map[string]any{
		"levels":    levels,
		"hierarchy": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := comp.Invoke(t.Context(), nil, manualChunkerInput("workbook.xlsx",
		map[string]any{"text": "# Sheet One Heading", "doc_type_kwd": "text", "sheet": "First", "sheet_index": 0},
		map[string]any{"text": "Intro on first sheet.", "doc_type_kwd": "text", "sheet": "First", "sheet_index": 0},
		tbl,
		map[string]any{"text": "Continuation on second sheet.", "doc_type_kwd": "text", "sheet": "Second", "sheet_index": 1},
	))
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	if len(chunks) != 3 {
		t.Fatalf("got %d chunks, want 3: %#v", len(chunks), chunks)
	}
	if chunks[2]["sheet"] != "Second" || chunks[2]["sheet_index"] != float64(1) {
		t.Fatalf("continuation chunk lost sheet metadata: sheet=%v sheet_index=%v", chunks[2]["sheet"], chunks[2]["sheet_index"])
	}
	if got := chunks[2]["text"]; got != "Continuation on second sheet.\n" {
		t.Fatalf("sheet-1 heading leaked onto sheet-2 chunk: %q", got)
	}
}

func TestGroupChunker_OversizedOriginalHeadingStaysBeforeTable(t *testing.T) {
	levels := [][]string{{`^# `, `^## `}}
	tbl := tableItem(t, titleTestTableHTML)
	longHeading := "# " + strings.Repeat("architecture overview ", 80) // > 128 tokens
	comp, err := NewGroupTitleChunker(map[string]any{
		"levels":                levels,
		"hierarchy":             1,
		"chunk_token_cap":       128,
		"root_chunk_as_heading": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := comp.Invoke(t.Context(), nil, manualChunkerInput("guide.docx",
		plainItem(longHeading),
		tbl,
		plainItem("Continuation paragraph after table."),
	))
	if err != nil {
		t.Fatal(err)
	}
	texts := manualChunkTexts(out)
	tableIdx := -1
	for i, txt := range texts {
		if strings.Contains(txt, "<table>") {
			tableIdx = i
			break
		}
	}
	if tableIdx <= 0 {
		t.Fatalf("oversized original heading must remain before table, got chunks: %#v", texts)
	}
	afterTable := texts[tableIdx+1:]
	wantAfter := []string{"Continuation paragraph after table.\n"}
	if !reflect.DeepEqual(afterTable, wantAfter) {
		t.Fatalf("chunks after table = %#v, want %#v", afterTable, wantAfter)
	}
}
