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

package service

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/agentic_rag"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
)

type fakeCitationEngine struct {
	engine.DocEngine
	requests []*enginetypes.SearchRequest
	chunks   []map[string]interface{}
}

func (e *fakeCitationEngine) Search(_ context.Context, req *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.requests = append(e.requests, req)
	docIDs, _ := req.Filter["doc_id"].([]string)
	result := &enginetypes.SearchResult{}
	for _, chunk := range e.chunks {
		docID, _ := chunk["doc_id"].(string)
		if docIDs == nil || slices.Contains(docIDs, docID) {
			result.Chunks = append(result.Chunks, chunk)
		}
	}
	return result, nil
}

func useCitationTestEngine(t *testing.T, de *fakeCitationEngine) {
	t.Helper()
	previous := citationDocEngine
	citationDocEngine = func() engine.DocEngine { return de }
	t.Cleanup(func() { citationDocEngine = previous })
}

func TestFetchChunksByIDsAppliesDocumentScope(t *testing.T) {
	for _, tc := range []struct {
		name       string
		bindScope  bool
		docIDs     []string
		wantSearch bool
	}{
		{name: "unbound", wantSearch: true},
		{name: "nil scope", bindScope: true, wantSearch: true},
		{name: "empty scope", bindScope: true, docIDs: []string{}},
		{name: "matching document", bindScope: true, docIDs: []string{"allowed-doc"}, wantSearch: true},
		{name: "manual no match", bindScope: true, docIDs: []string{NoMatchDocIDSentinel}, wantSearch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			de := &fakeCitationEngine{}
			useCitationTestEngine(t, de)
			ctx := agentic_rag.WithDatasetTenants(t.Context(), map[string]string{"kb1": "tenant-1"})
			if tc.bindScope {
				ctx = agentic_rag.WithDocumentScope(ctx, tc.docIDs)
			}
			datasetIDs, chunkIDs := []string{"kb1"}, []string{"c-pdf", "c-txt"}
			got := fetchChunksByIDs(ctx, datasetIDs, chunkIDs)
			if !tc.wantSearch {
				if got != nil || len(de.requests) != 0 {
					t.Fatalf("empty scope returned %v and made %d searches", got, len(de.requests))
				}
				return
			}
			if len(de.requests) != 1 {
				t.Fatalf("made %d searches, want 1", len(de.requests))
			}
			req := de.requests[0]
			wantFilter := map[string]interface{}{"id": chunkIDs}
			if tc.docIDs != nil {
				wantFilter["doc_id"] = tc.docIDs
			}
			if !slices.Equal(req.KbIDs, datasetIDs) || !reflect.DeepEqual(req.Filter, wantFilter) {
				t.Fatalf("search datasets and filter = %v, %v, want %v, %v", req.KbIDs, req.Filter, datasetIDs, wantFilter)
			}
		})
	}
}

func TestBuildCodexReferenceAppliesDocumentScope(t *testing.T) {
	useCitationTestEngine(t, &fakeCitationEngine{chunks: []map[string]interface{}{
		{"id": "c-pdf", "doc_id": "allowed-doc", "docnm_kwd": "allowed.pdf"},
		{"id": "c-txt", "doc_id": "excluded-doc", "docnm_kwd": "excluded.txt"},
	}})
	ctx := agentic_rag.WithDatasetTenants(t.Context(), map[string]string{"kb1": "tenant-1"})
	ctx = agentic_rag.WithDocumentScope(ctx, []string{"allowed-doc"})
	answer := "PDF evidence. (doc: allowed.pdf, doc_id: allowed-doc, chunk_id: c-pdf, snippet: \"PDF evidence\")\n" +
		"TXT evidence. (doc: excluded.txt, doc_id: excluded-doc, chunk_id: c-txt, snippet: \"TXT evidence\")"

	ref, marked := (&ChatPipelineService{}).buildCodexReference(ctx, "tenant-1", []string{"kb1"}, answer)
	chunks, ok := ref["chunks"].([]map[string]interface{})
	if !ok || len(chunks) != 1 || chunks[0]["id"] != "c-pdf" || chunks[0]["document_name"] != "allowed.pdf" {
		t.Fatalf("citation chunks = %v, want only the allowed PDF chunk", ref["chunks"])
	}
	wantAggs := []interface{}{map[string]interface{}{"doc_id": "allowed-doc", "doc_name": "allowed.pdf", "count": 1}}
	if !reflect.DeepEqual(ref["doc_aggs"], wantAggs) {
		t.Fatalf("citation documents = %v, want %v", ref["doc_aggs"], wantAggs)
	}
	if !strings.HasPrefix(marked, "PDF evidence. [ID:0]\n") || strings.Count(marked, "[ID:") != 1 {
		t.Fatalf("citation markers do not match the PDF reference at index 0: %q", marked)
	}
}

func TestBuildAgenticReferenceAppliesDocumentScope(t *testing.T) {
	de := &fakeCitationEngine{chunks: []map[string]interface{}{
		{"id": "c-pdf", "doc_id": "allowed-doc", "docnm_kwd": "allowed.pdf"},
	}}
	useCitationTestEngine(t, de)
	ctx := agentic_rag.WithDatasetTenants(t.Context(), map[string]string{"kb1": "tenant-1"})
	docIDs := []string{"allowed-doc"}
	answer := `PDF evidence. (doc: allowed.pdf, doc_id: allowed-doc, chunk_id: c-pdf, snippet: "PDF evidence")`
	draft := agenticDraft{answer: answer}
	ref := (&ChatPipelineService{}).buildAgenticReference(ctx, []string{"kb1"}, docIDs, &draft, agentic_rag.NewEvidenceRegistry())
	marked := draft.answer
	if len(de.requests) != 1 || !reflect.DeepEqual(de.requests[0].Filter["doc_id"], docIDs) {
		t.Fatalf("citation lookup did not apply document scope %v: %v", docIDs, de.requests)
	}
	chunks, ok := ref["chunks"].([]map[string]interface{})
	if !ok || len(chunks) != 1 || chunks[0]["id"] != "c-pdf" || marked != "PDF evidence. [ID:0]" {
		t.Fatalf("expected the allowed chunk at citation index 0, got reference %v and answer %q", ref, marked)
	}
}

func TestNativeChatAgenticCitationOrder(t *testing.T) {
	engine := &fakeCitationEngine{chunks: []map[string]any{{"id": "c1", "doc_id": "d1"}, {"id": "c3", "doc_id": "d3"}}}
	useCitationTestEngine(t, engine)
	registry := agentic_rag.NewEvidenceRegistry()
	for _, id := range []string{"c1", "c2", "c3"} {
		registry.Stamp(id)
	}
	draft := agenticDraft{blocks: []turnBlock{{BlockID: "r1", Kind: "reasoning", Text: "A [ID:2]"}}, answer: "B [ID:0] C [ID:1]"}
	ctx := agentic_rag.WithDatasetTenants(t.Context(), map[string]string{"kb": "tenant"})
	reference := (&ChatPipelineService{}).buildAgenticReference(ctx, []string{"kb"}, nil, &draft, registry)
	chunks, ok := reference["chunks"].([]map[string]any)
	if !ok || len(chunks) != 2 || chunks[0]["id"] != "c3" || chunks[1]["id"] != "c1" {
		t.Fatalf("unexpected citation order: %v", reference)
	}
	if draft.blocks[0].Text != "A [ID:0]" || draft.answer != "B [ID:1] C " || len(engine.requests) != 1 {
		t.Fatalf("draft=%+v, refs=%v", draft, reference)
	}
}

func TestBuildAgenticReferenceRetainsWebChunkCitations(t *testing.T) {
	for _, answer := range []string{
		"Public facts. [ID:1]",
		"Public facts. [Public source](https://example.com/source)",
	} {
		t.Run(answer, func(t *testing.T) {
			registry := agentic_rag.NewEvidenceRegistry()
			registry.Stamp("uncited-corpus-chunk")
			web := agentic_rag.WebResult{Title: "Public source", URL: "https://example.com/source", Content: "Public facts."}
			registry.StampWebResult(web)
			registry.StampWebResult(agentic_rag.WebResult{URL: "https://example.com/uncited", Content: "Other facts."})
			s := &ChatPipelineService{}
			draft := agenticDraft{answer: answer}
			reference := s.buildAgenticReference(t.Context(), []string{"kb"}, nil, &draft, registry)
			marked := draft.answer
			if !strings.Contains(marked, "[ID:0]") || strings.Contains(marked, "[ID:1]") {
				t.Errorf("citation was not compacted to its reference position: %q", marked)
			}
			chunks, ok := reference["chunks"].([]map[string]interface{})
			if !ok || len(chunks) != 1 {
				t.Fatalf("expected only the cited web chunk: %v", reference)
			}
			chunk := chunks[0]
			if chunk["id"] != registry.IDs()[1] || chunk["document_id"] != web.URL || chunk["document_name"] != web.Title || chunk["content"] != web.Content || chunk["url"] != web.URL {
				t.Errorf("web reference lost its source metadata: %v", chunk)
			}
			aggs, ok := reference["doc_aggs"].([]interface{})
			if !ok || len(aggs) != 1 {
				t.Fatalf("expected one web source card: %v", reference["doc_aggs"])
			}
			agg, ok := aggs[0].(map[string]interface{})
			if !ok || agg["url"] != web.URL || agg["doc_name"] != web.Title || agg["count"] != 1 {
				t.Errorf("web source card lost its URL or snippet count: %v", agg)
			}
		})
	}
}

func TestSentenceSplit_PlainText(t *testing.T) {
	result := sentenceSplit("Hello world. This is a test.")
	if len(result) < 2 {
		t.Errorf("expected at least 2 sentences, got %d: %q", len(result), result)
	}
}

func TestSentenceSplit_Chinese(t *testing.T) {
	result := sentenceSplit("你好世界。这是一个测试。")
	if len(result) < 2 {
		t.Errorf("expected at least 2 sentences, got %d: %q", len(result), result)
	}
}

func TestSentenceSplit_SingleSentence(t *testing.T) {
	result := sentenceSplit("hello world")
	if len(result) != 1 {
		t.Errorf("expected 1 sentence, got %d: %q", len(result), result)
	}
}

func TestSplitAnswer_Basic(t *testing.T) {
	sentences, idx := splitAnswer("Hello world. This is a test.")
	if len(sentences) < 2 {
		t.Errorf("expected >=2, got %d", len(sentences))
	}
	if len(idx) != len(sentences) {
		t.Errorf("idx len %d != sentences len %d", len(idx), len(sentences))
	}
}

func TestSplitAnswer_Empty(t *testing.T) {
	s, i := splitAnswer("")
	if len(s) != 0 || len(i) != 0 {
		t.Errorf("expected empty, got %d, %d", len(s), len(i))
	}
}

func TestSplitAnswer_CodeBlock(t *testing.T) {
	sentences, _ := splitAnswer("Hello. ```code``` World.")
	if len(sentences) < 2 {
		t.Errorf("expected >=2 sentences, got %d", len(sentences))
	}
}

func TestSplitAnswer_ShortSentencesFiltered(t *testing.T) {
	// "Hi" is too short (< 5 chars), should be filtered.
	sentences, _ := splitAnswer("Hi. Hello world and more text here.")
	for _, s := range sentences {
		if len(strings.TrimSpace(s)) < minSentenceLen {
			t.Errorf("short sentence not filtered: %q", s)
		}
	}
}

func TestVecNorm(t *testing.T) {
	if vecNorm([]float64{3, 4}) != 5 {
		t.Error("norm of [3,4] should be 5")
	}
	if vecNorm([]float64{0, 0}) != 0 {
		t.Error("norm of zero vector should be 0")
	}
}

func TestSplitAnswer_Chinese(t *testing.T) {
	sentences, idx := splitAnswer("你好世界。这是一个测试。")
	if len(sentences) < 2 {
		t.Errorf("expected >=2 sentences for Chinese, got %d: %q", len(sentences), sentences)
	}
	if len(idx) != len(sentences) {
		t.Errorf("idx len mismatch: %d vs %d", len(idx), len(sentences))
	}
	for i, s := range sentences {
		if len(s) < minSentenceLen {
			t.Errorf("sentence %d too short: %q", i, s)
		}
		// Each sentence must be valid UTF-8 and end with 。or contain meaningful text.
		if !strings.ContainsAny(s, "。世界测试") && len(s) < 10 {
			t.Errorf("unexpected short sentence without context: %q", s)
		}
	}
}

func TestSplitAnswer_Arabic(t *testing.T) {
	// Arabic: "Hello world. This is a test." in Arabic script
	sentences, _ := splitAnswer("مرحبا بالعالم. هذا اختبار.")
	if len(sentences) == 0 {
		t.Fatal("expected at least 1 sentence for Arabic")
	}
	for _, s := range sentences {
		// Must be valid UTF-8 — no replacement characters or garbled bytes
		if strings.ContainsRune(s, '�') {
			t.Errorf("garbled UTF-8 in Arabic sentence: %q", s)
		}
	}
}

func TestSplitAnswer_Japanese(t *testing.T) {
	sentences, _ := splitAnswer("こんにちは世界。これはテストです。")
	if len(sentences) < 2 {
		t.Errorf("expected >=2 sentences for Japanese, got %d: %q", len(sentences), sentences)
	}
	for _, s := range sentences {
		if strings.ContainsRune(s, '�') {
			t.Errorf("garbled UTF-8 in Japanese sentence: %q", s)
		}
	}
}

func TestSplitAnswer_Korean(t *testing.T) {
	sentences, _ := splitAnswer("안녕하세요 세계. 이것은 테스트입니다.")
	if len(sentences) < 2 {
		t.Errorf("expected >=2 sentences for Korean, got %d: %q", len(sentences), sentences)
	}
	for _, s := range sentences {
		if strings.ContainsRune(s, '�') {
			t.Errorf("garbled UTF-8 in Korean sentence: %q", s)
		}
	}
}

func TestDot(t *testing.T) {
	if dot([]float64{1, 2}, []float64{3, 4}) != 11 {
		t.Error("1*3+2*4 = 11")
	}
}

func TestCosineSimMatrix(t *testing.T) {
	a := [][]float64{{1, 0}, {0, 1}}
	b := [][]float64{{1, 0}, {0.707, 0.707}}
	m := cosineSimMatrix(a, b)
	if math.Abs(m[0][0]-1.0) > 1e-9 {
		t.Errorf("m[0][0] = %f, want 1.0", m[0][0])
	}
	if math.Abs(m[0][1]-0.707) > 1e-3 {
		t.Errorf("m[0][1] = %f", m[0][1])
	}
}

func TestFindCitations(t *testing.T) {
	// Sentence 0 is very similar to chunk 0.
	// Sentence 1 is similar to chunk 1.
	sim := [][]float64{
		{0.9, 0.1},
		{0.1, 0.85},
	}
	cites := findCitations(sim)
	if len(cites) == 0 {
		t.Fatal("expected citations found")
	}
	if c, ok := cites[0]; !ok || len(c) == 0 || c[0] != 0 {
		t.Errorf("sentence 0 should cite chunk 0: %v", cites[0])
	}
	if c, ok := cites[1]; !ok || len(c) == 0 || c[0] != 1 {
		t.Errorf("sentence 1 should cite chunk 1: %v", cites[1])
	}
}

func TestFindCitations_ThresholdDescent(t *testing.T) {
	// All similarities are moderate (0.5) — none above 0.63*0.99=0.62
	// After 0.63*0.8=0.504, still below
	// After 0.504*0.8=0.403, 0.5 > 0.403*0.99=0.399 → found!
	sim := [][]float64{{0.5}}
	cites := findCitations(sim)
	if len(cites) == 0 {
		t.Fatal("expected citations after threshold descent")
	}
}

func TestFindCitations_NoMatch(t *testing.T) {
	sim := [][]float64{{0.1}}
	cites := findCitations(sim)
	if len(cites) != 0 {
		t.Errorf("expected no citations for low similarity")
	}
}

func TestInsertCitationsWithVectors_Happy(t *testing.T) {
	chunks := []SourcedChunk{{ID: "abc123"}, {ID: "def456"}}
	sentences, sIdx := splitAnswer("First sentence is interesting. Second one too.")
	sentenceVecs := [][]float64{{1, 0, 0}, {0, 1, 0}}
	chunkVecs := [][]float64{{1, 0, 0}, {0, 1, 0}}
	answer, cited := InsertCitationsWithVectors(
		"First sentence is interesting. Second one too.",
		chunks, sentenceVecs, chunkVecs, sentences, sIdx)
	if len(cited) == 0 {
		t.Fatal("expected citations")
	}
	// Markers carry the chunk's position in `chunks` (the list the caller returns
	// as the reference), not its chunk id.
	if !strings.Contains(answer, "[ID:0]") {
		t.Errorf("answer should contain [ID:0]: %q", answer)
	}
	if !strings.Contains(answer, "[ID:1]") {
		t.Errorf("answer should contain [ID:1]: %q", answer)
	}
}

func TestInsertCitationsWithVectors_Empty(t *testing.T) {
	answer, cited := InsertCitationsWithVectors("", nil, nil, nil, nil, nil)
	if answer != "" || len(cited) != 0 {
		t.Error("empty input should give empty output")
	}
}

func TestApplyCitations(t *testing.T) {
	chunks := []SourcedChunk{{ID: "c1"}}
	cites := map[int][]int{0: {0}}
	answer, cited := applyCitations("Hello world.", []string{"Hello world."}, []int{0}, cites, chunks)
	if answer != "Hello world. [ID:0]" {
		t.Errorf("got %q", answer)
	}
	if len(cited) != 1 || cited[0] != 0 {
		t.Errorf("cited = %v", cited)
	}
}

// fakeEmbedder implements Embedder with pre-computed vectors.
type fakeEmbedder struct {
	vecs [][]float64
	err  error
}

func (f *fakeEmbedder) Encode(ctx context.Context, texts []string) ([][]float64, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.vecs, nil
}

func TestInsertCitations_Happy(t *testing.T) {
	ctx := t.Context()
	chunks := []SourcedChunk{{ID: "abc123"}, {ID: "def456"}}
	chunkVectors := [][]float64{{1, 0, 0}, {0, 1, 0}}
	embedder := &fakeEmbedder{vecs: [][]float64{{1, 0, 0}, {0, 1, 0}}}
	answer, cited := InsertCitations(ctx, "First sentence. Second sentence here.", chunks, embedder, chunkVectors)
	if len(cited) == 0 {
		t.Fatalf("expected citations, got none. answer=%q", answer)
	}
	if !strings.Contains(answer, "[ID:0]") || !strings.Contains(answer, "[ID:1]") {
		t.Errorf("missing positional [ID:*] markers: %q", answer)
	}
}

func TestInsertCitations_EmptyAnswer(t *testing.T) {
	ctx := t.Context()
	c, _ := InsertCitations(ctx, "", nil, &fakeEmbedder{}, nil)
	if c != "" {
		t.Errorf("empty answer: %q", c)
	}
}

func TestInsertCitations_NoChunks(t *testing.T) {
	ctx := t.Context()
	c, _ := InsertCitations(ctx, "Hello world.", nil, &fakeEmbedder{}, [][]float64{})
	if c != "Hello world." {
		t.Errorf("no chunks should return original: %q", c)
	}
}

func TestInsertCitations_EncodeError(t *testing.T) {
	ctx := t.Context()
	c, _ := InsertCitations(ctx, "Hello world.", []SourcedChunk{{ID: "c1"}}, &fakeEmbedder{err: fmt.Errorf("offline")}, [][]float64{{1, 0}})
	if c != "Hello world." {
		t.Errorf("encode error should return original: %q", c)
	}
}

func TestInsertCitations_EncodeEmpty(t *testing.T) {
	ctx := t.Context()
	c, _ := InsertCitations(ctx, "Hello world.", []SourcedChunk{{ID: "c1"}}, &fakeEmbedder{vecs: [][]float64{}}, [][]float64{{1, 0}})
	if c != "Hello world." {
		t.Errorf("empty encode result should return original: %q", c)
	}
}

func TestCosineSimMatrix_ZeroVectors(t *testing.T) {
	m := cosineSimMatrix([][]float64{{0, 0}}, [][]float64{{1, 2}})
	if m[0][0] != 0 {
		t.Errorf("zero vector sim should be 0: %f", m[0][0])
	}
}

func TestMaxRow(t *testing.T) {
	if maxRow([]float64{1, 3, 2}) != 3 {
		t.Error("max should be 3")
	}
	if maxRow(nil) != 0 {
		t.Error("max of nil should be 0")
	}
}

// TestRepairBadCitationFormats covers the malformed-citation shapes
// RepairBadCitationFormats rewrites to "[ID:N]", including the
// markdown-asterisk-wrapped parenthetical form (**ID:5**) that mirrors Python
// agentic_rag.py:885's re.sub(r"\(\**(ID:\d+)\**\)", r"[\1]", ...).
func TestRepairBadCitationFormats(t *testing.T) {
	cases := []struct{ in, want string }{
		{"(**ID:5**)", "[ID:5]"}, // Python deep-research asterisk form
		{"(*ID: 5*)", "[ID:5]"},  // single star, spaced
		{"(ID:12)", "[ID:12]"},   // plain parenthetical (existing pattern)
		{"[ID: 12]", "[ID:12]"},  // already canonical-ish but spaced
		{"[ref=14] [ref: 15] [ref 16] [ref17]", "[ID:14] [ID:15] [ID:16] [ID:17]"},
		{"ref=18 ref:19 ref20 ref 21", "[ID:18] [ID:19] [ID:20] [ID:21]"},
		{"[reference 31] prefer=32", "[reference 31] prefer=32"},
		{"https://example.com/?ref=12", "https://example.com/?ref=12"},
		{"[Guide](https://example.com/ref12?next=ref34) ref56", "[Guide](https://example.com/ref12?next=ref34) [ID:56]"},
		{"Built in 1865 (**ID:1**).", "Built in 1865 [ID:1]."},
		{"plain text no cites", "plain text no cites"},
	}
	for _, c := range cases {
		if got := RepairBadCitationFormats(c.in); got != c.want {
			t.Errorf("RepairBadCitationFormats(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCitationStreamFilterPreservesURLRefQuery(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"See https://example.com/?ref=12 now.", "See https://example.com/?ref=12 now."},
		{"See https://example.com/?ref= 12 results.", "See https://example.com/?ref= 12 results."},
		{"[Guide](https://example.com/ref12?next=ref34) ref56", "[Guide](https://example.com/ref12?next=ref34) "},
		{"See https://example.com/?ref=12", "See https://example.com/?ref=12"},
		{"[Guide](http://example.com/?x=y&ref=12) ref=15", "[Guide](http://example.com/?x=y&ref=12) "},
	} {
		for split := 1; split < len(test.input); split++ {
			var filter citationStreamFilter
			got := filter.write(test.input[:split]) + filter.write(test.input[split:]) + filter.flush()
			if got != test.want {
				t.Errorf("split %q | %q: got %q, want %q", test.input[:split], test.input[split:], got, test.want)
			}
		}
		var filter citationStreamFilter
		var streamed strings.Builder
		for _, char := range test.input {
			streamed.WriteString(filter.write(string(char)))
		}
		streamed.WriteString(filter.flush())
		if got := streamed.String(); got != test.want {
			t.Errorf("character-by-character stream of %q: got %q, want %q", test.input, got, test.want)
		}
	}
}

func TestCitationStreamFilterPreservesEmptyURLRefParameter(t *testing.T) {
	const want = "See https://example.com/?ref= 12 results."
	var filter citationStreamFilter
	var got string
	for _, delta := range []string{"See https://example.com/?ref=", " ", "12 results."} {
		got += filter.write(delta)
		if !strings.HasPrefix(want, got) {
			t.Fatalf("stream prefix = %q, want a prefix of %q", got, want)
		}
	}
	got += filter.flush()
	if got != want {
		t.Fatalf("filtered answer = %q, want %q", got, want)
	}
}

// -----------------------------------------------------------------------

func TestCitationStreamFilter(t *testing.T) {
	var filter citationStreamFilter
	want := "Answer\n## Heading\n[2024][guide](https://example.com) end"
	got := ""
	for _, delta := range []string{"Answer[", "ID:0][ID:1-", "3][ID:Slot 0](ID: 2)#", "#0", "$", "$\n#", "# Heading\n[2024][guide](https://example.com) end"} {
		got += filter.write(delta)
		if !strings.HasPrefix(want, got) {
			t.Fatalf("stream leaked citation text: %q", got)
		}
	}
	got += filter.flush()
	if got != want {
		t.Fatalf("filtered answer=%q, want %q", got, want)
	}
}

func TestCitationStreamFilterHoldsRefMarkersAcrossDeltas(t *testing.T) {
	var filter citationStreamFilter
	if got := filter.write("Answer [ref="); got != "Answer " {
		t.Fatalf("partial ref marker leaked into stream: %q", got)
	}
	if got := filter.write("14] continues."); got != " continues." {
		t.Fatalf("completed ref marker leaked into stream: %q", got)
	}
}

func TestStandaloneRefCitationDigitBoundaries(t *testing.T) {
	for _, test := range []struct{ input, repaired, withoutCitations string }{
		{"ref 2۱", "[ID:21]", ""},
		{"ref ۲۱", "[ID:21]", ""},
		{"ref:١٢.", "[ID:12].", "."},
		{"ref٢1中文", "[ID:21]中文", "中文"},
		{"ref21abc", "ref21abc", "ref21abc"},
		{"ref١٢abc", "ref١٢abc", "ref١٢abc"},
		{"ref١٢ref3", "ref١٢ref3", "ref١٢ref3"},
		{"ref2۱ref3", "ref2۱ref3", "ref2۱ref3"},
		{"ref١٢ref", "ref١٢ref", "ref١٢ref"},
		{"ref١٢re", "ref١٢re", "ref١٢re"},
		{"ref١٢ref٣aref4.", "ref١٢ref٣aref4.", "ref١٢ref٣aref4."},
		{"ref۱۲ref۳aref4.", "ref۱۲ref۳aref4.", "ref۱۲ref۳aref4."},
		{"ref١٢ref٣ref4.", "ref١٢ref٣ref4.", "ref١٢ref٣ref4."},
		{"ref١٢ref٣re ref5.", "ref١٢ref٣re [ID:5].", "ref١٢ref٣re ."},
		{"ref١٢ref٣re", "ref١٢ref٣re", "ref١٢ref٣re"},
		{"ref4.", "[ID:4].", "."},
		{"https://example.com/?ref=۲۱", "https://example.com/?ref=۲۱", "https://example.com/?ref=۲۱"},
	} {
		if got := RepairBadCitationFormats(test.input); got != test.repaired {
			t.Errorf("RepairBadCitationFormats(%q) = %q, want %q", test.input, got, test.repaired)
		}
		if got := stripCitations(test.input); got != test.withoutCitations {
			t.Errorf("stripCitations(%q) = %q, want %q", test.input, got, test.withoutCitations)
		}
		for _, streaming := range []bool{true, false} {
			if got := stripChannelCitations(test.input, streaming); got != test.withoutCitations {
				t.Errorf("stripChannelCitations(%q, %t) = %q, want %q", test.input, streaming, got, test.withoutCitations)
			}
		}
		for split := range test.input {
			var filter citationStreamFilter
			got := filter.write(test.input[:split]) + filter.write(test.input[split:]) + filter.flush()
			if got != test.withoutCitations {
				t.Errorf("stream split %q | %q: got %q, want %q", test.input[:split], test.input[split:], got, test.withoutCitations)
			}
		}
		var filter citationStreamFilter
		var output strings.Builder
		for _, char := range test.input {
			output.WriteString(filter.write(string(char)))
		}
		output.WriteString(filter.flush())
		if got := output.String(); got != test.withoutCitations {
			t.Errorf("character-by-character stream of %q: got %q, want %q", test.input, got, test.withoutCitations)
		}
	}
}
