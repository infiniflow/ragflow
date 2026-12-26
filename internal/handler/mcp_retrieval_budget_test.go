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

package handler

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/mcp"
	"ragflow/internal/permission"
	"ragflow/internal/service"
)

func TestMCPRetrievalCompact(t *testing.T) {
	text := strings.Repeat("报销😀", 180)
	raw := map[string]any{"id": "c1", "dataset_id": "ds-1", "document_id": "doc-a", "document_keyword": "差旅.pdf", "content": text, "similarity": 0.9, "content_ltks": "unused"}
	ds := &recordingDatasetService{response: &service.SearchDatasetsResponse{Chunks: []map[string]any{raw}, Total: 13}}
	docs := batchTestDocuments()
	out, err := mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "user", ""), ds, docs, mcp.RetrievalRequest{DatasetIDs: []string{"ds-1"}, Question: "出差", Compact: true})
	if err != nil {
		t.Fatal(err)
	}
	if docs.listCalls != 0 || docs.metaCalls != 0 || len(out.Chunks) != 1 || raw["content"] != text {
		t.Fatalf("unexpected lookup or mutation: %+v", out)
	}
	chunk := out.Chunks[0]
	for _, key := range []string{"id", "document_id", "dataset_id", "similarity"} {
		if chunk[key] != raw[key] {
			t.Errorf("%s = %v", key, chunk[key])
		}
	}
	if len(chunk) != 7 || chunk["document_name"] != "差旅.pdf" || chunk["dataset_name"] != "dataset-ds-1" || chunk["content"] != string([]rune(text)[:500]) || out.Pagination["truncated"] != true || out.Pagination["omitted_chunks"] != 0 {
		t.Fatalf("compact: %+v", out)
	}
}

func TestMCPRetrievalBudget(t *testing.T) {
	const special = "发票😀\n\"\\<&>"
	text := strings.Repeat(special, 130)
	build := func(n int) *mcp.RetrievalOutput {
		chunks := make([]map[string]any, n)
		for i := range chunks {
			chunks[i] = map[string]any{"id": i, "content": text}
		}
		return mcpRetrievalResult(mcp.RetrievalRequest{Question: "报销", PageSize: 10}, []string{"ds"}, &service.SearchDatasetsResponse{Chunks: chunks, Total: 25}, nil, nil)
	}
	measure := func(out *mcp.RetrievalOutput) int {
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return utf8.RuneCount(b)
	}
	apply := func(out *mcp.RetrievalOutput, limit int) {
		t.Helper()
		if err := limitRetrieval(out, mcp.RetrievalRequest{MaxChars: limit}); err != nil {
			t.Fatal(err)
		}
		if n := measure(out); n > limit {
			t.Fatalf("got %d characters for limit %d", n, limit)
		}
	}
	empty := build(0)
	apply(empty, 512)
	if empty.Chunks == nil || empty.Pagination["truncated"] != false {
		t.Fatal("empty page was truncated")
	}
	whole := build(1)
	apply(whole, 100000)
	exact := measure(whole)
	for _, delta := range []int{0, -1, -2, -7, -31} {
		out := build(1)
		apply(out, exact+delta)
		got := out.Chunks[0]["content"].(string)
		if !utf8.ValidString(got) || !strings.HasPrefix(text, got) || (got == text) != (delta == 0) || out.Pagination["truncated"] != (delta < 0) {
			t.Fatalf("boundary %d: returned %d bytes", delta, len(got))
		}
	}
	page := build(10)
	apply(page, exact+200)
	if len(page.Chunks) != 2 || page.Chunks[0]["content"] != text || page.Chunks[1]["id"] != 1 || page.Pagination["returned_count"] != 2 || page.Pagination["omitted_chunks"] != 8 || page.Pagination["total_chunks"] != int64(25) || page.Pagination["total_pages"] != int64(3) {
		t.Fatalf("bad pagination: %+v", page.Pagination)
	}
	oversized := build(1)
	oversized.Chunks[0]["document_metadata"] = strings.Repeat("x", 2048)
	if err := limitRetrieval(oversized, mcp.RetrievalRequest{MaxChars: 512}); err == nil {
		t.Fatal("oversized citation silently dropped")
	}
}

func TestMCPRetrievalReservesCitations(t *testing.T) {
	chunks := make([]map[string]any, 3)
	for i := range chunks {
		chunks[i] = map[string]any{"id": i, "document_id": strings.Repeat("d", 32), "content": strings.Repeat("中😀", 400)}
	}
	req := mcp.RetrievalRequest{Compact: true, MaxChars: 1300}
	out := mcpRetrievalResult(req, []string{"a"}, &service.SearchDatasetsResponse{Chunks: chunks, Total: 3}, nil, nil)
	if err := limitRetrieval(out, req); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(out)
	if err != nil || utf8.RuneCount(data) > req.MaxChars || len(out.Chunks) != 3 || out.Pagination["truncated"] != true {
		t.Fatalf("invalid page %v %v", out.Pagination, err)
	}
	for i, c := range out.Chunks {
		if c["id"] != i || utf8.RuneCountInString(c["content"].(string)) < 80 {
			t.Fatalf("short passage %d", i)
		}
	}
}

func TestMCPRetrievalReservesTwoChunkCitations(t *testing.T) {
	escaped := strings.Repeat(`"\\<&>😀`, 80)
	chunks := []map[string]any{
		{"id": 0, "document_id": strings.Repeat("d", 32), "content": escaped},
		{"id": 1, "document_id": strings.Repeat("e", 32), "content": strings.Repeat("中😀", 400)},
	}
	req := mcp.RetrievalRequest{Compact: true}
	resp := &service.SearchDatasetsResponse{Chunks: chunks, Total: 2}
	preview := mcpRetrievalResult(req, []string{"a"}, resp, nil, nil)
	for _, chunk := range preview.Chunks {
		chunk["content"] = string([]rune(chunk["content"].(string))[:80])
	}
	preview.Pagination["returned_count"] = 2
	preview.Pagination["omitted_chunks"] = 0
	preview.Pagination["truncated"] = true
	b, err := json.Marshal(preview)
	if err != nil {
		t.Fatal(err)
	}
	req.MaxChars = utf8.RuneCount(b)
	out := mcpRetrievalResult(req, []string{"a"}, resp, nil, nil)
	if err := limitRetrieval(out, req); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(out)
	if err != nil || utf8.RuneCount(data) > req.MaxChars || len(out.Chunks) != 2 || out.Pagination["omitted_chunks"] != 0 {
		t.Fatalf("two-chunk page lost a citation: %+v %v", out.Pagination, err)
	}
	for i, c := range out.Chunks {
		if c["id"] != i || utf8.RuneCountInString(c["content"].(string)) < 80 {
			t.Fatalf("short passage %d", i)
		}
	}
}

func TestMCPRetrievalSharedSource(t *testing.T) {
	for _, id := range []string{"doc", "other", ""} {
		chunks := []map[string]any{}
		for _, doc := range []string{"doc", id} {
			chunks = append(chunks, map[string]any{"id": "chunk", "dataset_id": "ds", "document_id": doc, "document_keyword": "a.pdf", "content": "报销说明", "similarity": 0.9})
		}
		ds := &recordingDatasetService{response: &service.SearchDatasetsResponse{Chunks: chunks, Total: 2}}
		got, err := mcpRetrievalWithDocs(permission.WithIdentity(t.Context(), "u", ""), ds, nil, mcp.RetrievalRequest{Question: "q", DatasetIDs: []string{"ds"}, Compact: true, SharedSource: true, MaxChars: 2000})
		if err != nil {
			t.Fatal(err)
		}
		if (got.Source != nil) != (id == "doc") || len(got.Chunks) != 2 {
			t.Fatalf("unexpected source: %+v", got)
		}
		for i, c := range got.Chunks {
			if got.Source != nil {
				if len(c) != 3 || got.Source["document_id"] != "doc" || got.Source["dataset_id"] != "ds" {
					t.Fatal(got)
				}
			} else if c["document_id"] != chunks[i]["document_id"] {
				t.Fatal(c)
			}
		}
	}
}

func TestMCPRetrievalReservesCompletePagePagination(t *testing.T) {
	ids := strings.Repeat("d", 32)
	lengths := []int{92, 92, 1}
	raw := make([]map[string]any, len(lengths))
	for i, n := range lengths {
		raw[i] = map[string]any{
			"id": ids, "dataset_id": ids, "document_id": ids,
			"document_keyword": "N", "similarity": 0.5,
			"content": strings.Repeat("x", n),
		}
	}
	// At this boundary the complete page's "truncated":false pagination is
	// one character larger than the all-omitted envelope. Without reserving
	// the larger envelope the last citation is dropped far below the budget.
	req := mcp.RetrievalRequest{Compact: true, MaxChars: 981}
	resp := &service.SearchDatasetsResponse{Chunks: raw, Total: 3}
	out := mcpRetrievalResult(req, []string{ids}, resp, map[string]string{ids: "D"}, nil)
	if err := limitRetrieval(out, req); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(out)
	if err != nil || utf8.RuneCount(data) > req.MaxChars {
		t.Fatalf("page exceeds budget: %d (limit %d) %v", utf8.RuneCount(data), req.MaxChars, err)
	}
	if len(out.Chunks) != 3 || out.Pagination["omitted_chunks"] != 0 {
		t.Fatalf("complete page lost a reserved citation: chunks=%d pagination=%+v", len(out.Chunks), out.Pagination)
	}
	for i, c := range out.Chunks {
		if c["id"] != ids || c["dataset_name"] != "D" || c["document_name"] != "N" || utf8.RuneCountInString(c["content"].(string)) < 1 {
			t.Fatalf("damaged citation %d: %+v", i, c)
		}
	}
}

// citationBudgetPage reproduces the reviewer's compact page: one dataset
// named Travel, one hit per document, 16-character chunk IDs, 32-character
// dataset/document IDs, similarity 0.5 and 400-character ASCII passages.
func citationBudgetPage(hits int, maxChars int) (mcp.RetrievalRequest, *mcp.RetrievalOutput) {
	datasetID := strings.Repeat("d", 32)
	raw := make([]map[string]any, 0, hits)
	for i, doc := range []string{"a.pdf", "b.pdf", "c.pdf"}[:hits] {
		raw = append(raw, map[string]any{
			"id":               strings.Repeat("c", 16),
			"dataset_id":       datasetID,
			"document_id":      strings.Repeat(string(rune('A'+i)), 32),
			"document_keyword": doc,
			"similarity":       0.5,
			"content":          strings.Repeat("x", 400),
		})
	}
	req := mcp.RetrievalRequest{Compact: true, Page: 1, PageSize: 10, MaxChars: maxChars}
	resp := &service.SearchDatasetsResponse{Chunks: raw, Total: int64(hits)}
	return req, mcpRetrievalResult(req, []string{datasetID}, resp, map[string]string{datasetID: "Travel"}, nil)
}

func assertLeadingCitations(t *testing.T, req mcp.RetrievalRequest, out *mcp.RetrievalOutput, hits int) {
	t.Helper()
	data, err := json.Marshal(out)
	if err != nil || utf8.RuneCount(data) > req.MaxChars {
		t.Fatalf("page exceeds budget: %d (limit %d) %v", utf8.RuneCount(data), req.MaxChars, err)
	}
	if len(out.Chunks) < 2 {
		t.Fatalf("lost a leading citation: %d chunks, %+v", len(out.Chunks), out.Pagination)
	}
	if out.Pagination["returned_count"] != len(out.Chunks) || out.Pagination["omitted_chunks"] != hits-len(out.Chunks) || out.Pagination["truncated"] != true {
		t.Fatalf("inaccurate pagination: %+v", out.Pagination)
	}
	for i, name := range []string{"a.pdf", "b.pdf"} {
		c := out.Chunks[i]
		if c["dataset_name"] != "Travel" || c["document_name"] != name || c["similarity"] != 0.5 || utf8.RuneCountInString(c["content"].(string)) < 80 {
			t.Fatalf("damaged citation %d: %+v", i, c)
		}
	}
}

func TestMCPRetrievalReservesLargestFittingPreviewSet(t *testing.T) {
	// Three 80-character previews need 1015 characters, two need 734. The
	// largest fitting set must be kept instead of clearing all reservations.
	req, out := citationBudgetPage(3, 800)
	if err := limitRetrieval(out, req); err != nil {
		t.Fatal(err)
	}
	assertLeadingCitations(t, req, out, 3)
	if len(out.Chunks) != 2 {
		t.Fatalf("expected the largest fitting two-preview set, got %d chunks", len(out.Chunks))
	}
}

func TestMCPRetrievalReservesExactTwoPreviewBudget(t *testing.T) {
	// Two previews fit exactly at 734 with truncated=true; the complete page's
	// truncated=false pagination would cost one character more.
	req, out := citationBudgetPage(2, 734)
	if err := limitRetrieval(out, req); err != nil {
		t.Fatal(err)
	}
	assertLeadingCitations(t, req, out, 2)
	if len(out.Chunks) != 2 || out.Pagination["omitted_chunks"] != 0 {
		t.Fatalf("exact-fit page lost a citation: %+v", out.Pagination)
	}
}

func TestMCPRetrievalShortFirstPreview(t *testing.T) {
	req, out := citationBudgetPage(2, 655)
	out.Chunks[0]["content"] = "x"
	if err := limitRetrieval(out, req); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(out)
	if err != nil || utf8.RuneCount(data) != req.MaxChars || len(out.Chunks) != 2 || out.Chunks[0]["content"] != "x" || out.Chunks[1]["content"] != strings.Repeat("x", 80) {
		t.Fatalf("expected both previews at the exact boundary: %s (%v)", data, err)
	}
}

func TestMCPRetrievalBudgetBoundaries(t *testing.T) {
	// These are the exact JSON sizes of two and three leading previews.
	for limit := 512; limit <= 1100; limit++ {
		req, out := citationBudgetPage(3, limit)
		if err := limitRetrieval(out, req); err != nil {
			t.Fatalf("limit %d: %v", limit, err)
		}
		want := 1
		if limit >= 734 {
			want = 2
		}
		if limit >= 1015 {
			want = 3
		}
		data, err := json.Marshal(out)
		if err != nil || utf8.RuneCount(data) > limit || len(out.Chunks) != want || out.Pagination["returned_count"] != want || out.Pagination["omitted_chunks"] != 3-want || out.Pagination["truncated"] != true {
			t.Fatalf("limit %d: want %d previews, got %s (%v)", limit, want, data, err)
		}
		for i, chunk := range out.Chunks {
			if chunk["document_name"] != []string{"a.pdf", "b.pdf", "c.pdf"}[i] || utf8.RuneCountInString(chunk["content"].(string)) < 80 {
				t.Fatalf("limit %d: incomplete preview %d", limit, i)
			}
		}
	}
}
