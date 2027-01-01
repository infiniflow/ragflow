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
	"ragflow/internal/common"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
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
		if ids, ok := req.Filter["id"].([]string); ok && !slices.Contains(ids, chunk["id"].(string)) {
			continue
		}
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

// TestInsertCitationsWithVectors_MarkerFollowsItsSentence pins where the marker
// lands: right after the cited sentence, without taking the first character of
// the next one.
func TestInsertCitationsWithVectors_MarkerFollowsItsSentence(t *testing.T) {
	cases := []struct{ answer, want string }{
		{"巴黎是法国的首都。柏林是德国的首都。", "巴黎是法国的首都。 [ID:0]柏林是德国的首都。"},
		{"- Paris is the capital\n- Berlin is the other one\n", "- Paris is the capital [ID:0]\n- Berlin is the other one\n"},
		{"Paris is the capital, and Berlin is large.", "Paris is the capital, [ID:0] and Berlin is large."},
	}
	for _, c := range cases {
		sentences, idx := splitAnswer(c.answer)
		if len(sentences) != 2 {
			t.Fatalf("%q: got %d sentences %q, want 2", c.answer, len(sentences), sentences)
		}
		got, cited := InsertCitationsWithVectors(c.answer, []SourcedChunk{{ID: "c0"}},
			[][]float64{{1, 0}, {0, 1}}, [][]float64{{1, 0}}, sentences, idx)
		if got != c.want || len(cited) != 1 {
			t.Errorf("%q:\n got %q\nwant %q (cited %v)", c.answer, got, c.want, cited)
		}
	}
}

// TestInsertCitationsWithVectors_CodeBlockKeepsClosingFence: a cited fenced
// code block keeps its closing fence on its own line, so the prose after it is
// not swallowed into the block.
func TestInsertCitationsWithVectors_CodeBlockKeepsClosingFence(t *testing.T) {
	answer := "Intro text here.\n```py\nprint(1)\n```\nAfter text here."
	sentences, idx := splitAnswer(answer)
	if len(sentences) != 3 || !strings.HasPrefix(sentences[1], "```") {
		t.Fatalf("unexpected split %q", sentences)
	}
	got, cited := InsertCitationsWithVectors(answer, []SourcedChunk{{ID: "c0"}},
		[][]float64{{0, 1}, {1, 0}, {0, 1}}, [][]float64{{1, 0}}, sentences, idx)
	if len(cited) != 1 || !strings.Contains(got, "[ID:0]") {
		t.Fatalf("code block was not cited: %q", got)
	}
	if !strings.Contains(got, "print(1)\n```\n") || strings.Contains(got, "``` [ID:0]") {
		t.Fatalf("marker landed on the closing fence: %q", got)
	}
}

// TestInsertCitationsWithVectors_KeepsMarkdownHardBreak: a backslash before
// the newline is a Markdown hard break, so the marker must not land between
// the backslash and the newline.
func TestInsertCitationsWithVectors_KeepsMarkdownHardBreak(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		answer := "First line here\\" + eol + "Second line here"
		sentences, idx := splitAnswer(answer)
		if len(sentences) != 2 {
			t.Fatalf("unexpected split %q", sentences)
		}
		got, _ := InsertCitationsWithVectors(answer, []SourcedChunk{{ID: "c0"}},
			[][]float64{{1, 0}, {0, 1}}, [][]float64{{1, 0}}, sentences, idx)
		if want := "First line here [ID:0]\\" + eol + "Second line here"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

// TestInsertCitationsWithVectors_KeepsNumbersWhole: the '.' in 3.5 and the ','
// in 1,000 do not end a sentence, so the marker never lands inside a number.
func TestInsertCitationsWithVectors_KeepsNumbersWhole(t *testing.T) {
	cases := []struct{ answer, want string }{
		{"Revenue grew 3.5 percent this year. Costs fell.", "Revenue grew 3.5 percent this year. [ID:0] Costs fell."},
		{"本季度收入增长了3.5%。利润下降了。", "本季度收入增长了3.5%。 [ID:0]利润下降了。"},
		{"Total revenue was 1,000 dollars. Costs fell.", "Total revenue was 1,000 dollars. [ID:0] Costs fell."},
	}
	for _, c := range cases {
		sentences, idx := splitAnswer(c.answer)
		if len(sentences) != 2 {
			t.Errorf("%q: got %d sentences %q, want 2", c.answer, len(sentences), sentences)
			continue
		}
		got, _ := InsertCitationsWithVectors(c.answer, []SourcedChunk{{ID: "c0"}},
			[][]float64{{1, 0}, {0, 1}}, [][]float64{{1, 0}}, sentences, idx)
		if got != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.answer, got, c.want)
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
		{"ref=18 ref:19 ref20", "[ID:18] [ID:19] [ID:20]"},
		{"[reference 31] prefer=32", "[reference 31] prefer=32"},
		{"https://example.com/?ref=12", "https://example.com/?ref=12"},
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
	var filter citationStreamFilter
	got := filter.write("See https://example.com/?ref=") + filter.write("12 now.") + filter.flush()
	if got != "See https://example.com/?ref=12 now." {
		t.Fatalf("URL query parameter changed by citation filtering: %q", got)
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

// TestStripCitations pins that the answer path removes every citation shape it
// accepts, the bare "ref12" shape included.
func TestStripCitations(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Answer ref12 here [ID:2].", "Answer  here ."},
		{"a (ID: 1) b 【ID: 2】 c (**ID:3**) d [ID:Slot 0] e ##4$$", "a  b  c  d  e "},
		{"[2024][guide](https://example.com)", "[2024][guide](https://example.com)"},
	}
	for _, c := range cases {
		if got := stripCitations(c.in); got != c.want {
			t.Errorf("stripCitations(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// TestHistoryMessageContent pins what a history message keeps on its way back
// to the model: a previous answer loses its [ID:n] markers in every delimited
// spelling, so the model cannot reuse that turn's numbering in a new answer,
// but keeps a bare "ref123", which may be ordinary text, while user
// messages keep their text and only lose the ##n$$ markers.
func TestHistoryMessageContent(t *testing.T) {
	cases := []struct {
		name, role, in, want string
	}{
		{"answer markers", "assistant", "Delibera n. 815 sugli elicotteri [ID:20] e [ID: 21].", "Delibera n. 815 sugli elicotteri  e ."},
		{"answer legacy markers", "assistant", "testo ##3$$ fine", "testo  fine"},
		{"answer without markers", "assistant", "nessuna citazione", "nessuna citazione"},
		{"answer keeps ref text", "assistant", "The filing is ref123 [ID:2].", "The filing is ref123 ."},
		{"answer delimited bad markers", "assistant", "a (ID: 1) b 【ID: 2】 c (**ID:3**) d [ID:4-5]", "a  b  c  d "},
		{"user keeps brackets", "user", "cosa dice [ID:3]?", "cosa dice [ID:3]?"},
		{"user legacy markers", "user", "testo ##3$$ fine", "testo  fine"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := historyMessageContent(c.role, c.in); got != c.want {
				t.Fatalf("historyMessageContent(%q, %q) = %q, want %q", c.role, c.in, got, c.want)
			}
		})
	}
}

// TestHistoryMessageContentStripsBareMarkers pins that a previous answer also
// loses the bare "[n]" markers, which ExtractCitationMarkers reads as
// citations, while the brackets of code and of a subscript survive and a user
// message is left alone. Every answer here cites the index its bare marker
// repeats: that is what makes the marker a citation rather than content.
func TestHistoryMessageContentStripsBareMarkers(t *testing.T) {
	cases := []struct {
		name, role, in, want string
	}{
		{"bare marker", "assistant", "La giunta ha approvato la delibera [3]. Fonte [ID:3].", "La giunta ha approvato la delibera . Fonte ."},
		{"bare and canonical", "assistant", "testo [3] e [ID:3] fine", "testo  e  fine"},
		{"arabic digits", "assistant", "testo [\u0663] fine [ID:\u0663]", "testo  fine "},
		{"arabic bare with ascii citation", "assistant", "testo [\u0663] fine [ID:3]", "testo  fine "},
		{"subscript", "assistant", "Leggi arr[0] e poi x[12] [4]. [ID:0][ID:12][ID:4]", "Leggi arr[0] e poi x[12] . "},
		{"code span", "assistant", "Usa `a[1]` cosi\u0300 [2]. [ID:1][ID:2]", "Usa `a[1]` cosi\u0300 . "},
		{"code block", "assistant", "prima [1]\n```go\nv := arr[2]\nw := m[3]\n```\ndopo [4] [ID:1][ID:2][ID:3][ID:4]", "prima \n```go\nv := arr[2]\nw := m[3]\n```\ndopo  "},
		{"unterminated code block", "assistant", "prima [1] [ID:1]\n```go\nv := m[2]\n", "prima  \n```go\nv := m[2]\n"},
		{"range covers the bare marker", "assistant", "primo [2] poi [ID:1-3]", "primo  poi "},
		{"slot citation covers the bare marker", "assistant", "primo [0] poi [ID:Slot 0]", "primo  poi "},
		{"legacy marker covers the bare marker", "assistant", "primo [7] poi ##7$$", "primo  poi "},
		{"user keeps bare marker", "user", "cosa dice [3]?", "cosa dice [3]?"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := historyMessageContent(c.role, c.in); got != c.want {
				t.Fatalf("historyMessageContent(%q, %q) = %q, want %q", c.role, c.in, got, c.want)
			}
		})
	}
}

// TestHistoryMessageContentKeepsUncitedNumbers pins that a number an answer
// did not cite stays, so a follow-up that depends on it still has it. The
// bracketed year of "the allowed years are [2024]" is the shape that made the
// blind strip destructive: it reads as a citation and is content.
func TestHistoryMessageContentKeepsUncitedNumbers(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"no citation in the turn", "The allowed years are [2024].", "The allowed years are [2024]."},
		{"cited turn, uncited number", "Il bilancio [ID:2] copre gli anni [2024].", "Il bilancio  copre gli anni [2024]."},
		{"cited turn, uncited small number", "Vedi il capitolo [3] della relazione [ID:1].", "Vedi il capitolo [3] della relazione ."},
		{"json array of one element", "La risposta e\u0300 [1] quando il campo manca.", "La risposta e\u0300 [1] quando il campo manca."},
		// A bare "ref123" survives as text, so it cannot prove index 123 was
		// cited: reading it as evidence would cost the number its own answer
		// carries.
		{"bare ref text is not evidence", "The filing is ref123 and the allowed years are [123].", "The filing is ref123 and the allowed years are [123]."},
		{"ref= is evidence, it is removed too", "Fonte ref=123, anno [123].", "Fonte , anno ."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := historyMessageContent("assistant", c.in); got != c.want {
				t.Fatalf("historyMessageContent(assistant, %q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// TestHistoryMessageContentKeepsTildeFencedCode pins that the other fence
// CommonMark defines protects its content as the backtick one does: inside it
// a bare marker is source text, whatever the turn cited.
func TestHistoryMessageContentKeepsTildeFencedCode(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"tilde fence", "prima [1]\n~~~json\n{\"years\": [1]}\n~~~\ndopo [1] [ID:1]", "prima \n~~~json\n{\"years\": [1]}\n~~~\ndopo  "},
		{"unterminated tilde fence", "prima [1] [ID:1]\n~~~json\n{\"years\": [1]}\n", "prima  \n~~~json\n{\"years\": [1]}\n"},
		{"strikethrough is not a fence", "il testo ~~vecchio~~ [1] [ID:1]", "il testo ~~vecchio~~  "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := historyMessageContent("assistant", c.in); got != c.want {
				t.Fatalf("historyMessageContent(assistant, %q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// TestHistoryMessageContentStripsMarkersAfterLetters pins that a marker goes
// even where the character before it is a letter, which happens wherever a
// script writes no space before its punctuation. The answer path reads such a
// marker as a citation of the new turn's passages, so leaving it in is the
// defect, and an indexed expression is told apart by the turn's citations
// rather than by that character.
func TestHistoryMessageContentStripsMarkersAfterLetters(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"chinese prose", "\u6839\u636e\u6587\u4ef6[ID:3]\uff0c\u51b3\u8bae\u5df2\u901a\u8fc7[3]\u3002", "\u6839\u636e\u6587\u4ef6\uff0c\u51b3\u8bae\u5df2\u901a\u8fc7\u3002"},
		{"japanese prose", "\u6c7a\u8b70\u306f\u901a\u904e\u3057\u305f[2]\u3002[ID:2]", "\u6c7a\u8b70\u306f\u901a\u904e\u3057\u305f\u3002"},
		{"chinese prose, uncited index", "\u51b3\u8bae\u5df2\u901a\u8fc7[3]\u3002", "\u51b3\u8bae\u5df2\u901a\u8fc7[3]\u3002"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := historyMessageContent("assistant", c.in); got != c.want {
				t.Fatalf("historyMessageContent(assistant, %q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// TestHistoryMessageContentKeepsIndexedExpressions pins that an indexed
// expression keeps its brackets whether or not the turn cited that index: the
// identifier before it is evidence of its own, and an answer about code cites
// passages whose numbers its arrays also use.
func TestHistoryMessageContentKeepsIndexedExpressions(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"cited index", "Il valore e\u0300 arr[3] come nel brano [ID:3].", "Il valore e\u0300 arr[3] come nel brano ."},
		{"uncited index", "Il valore e\u0300 arr[3].", "Il valore e\u0300 arr[3]."},
		{"underscore identifier", "Il valore e\u0300 my_arr[3] [ID:3]", "Il valore e\u0300 my_arr[3] "},
		{"digit before the bracket", "Il valore e\u0300 x2[3] [ID:3]", "Il valore e\u0300 x2[3] "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := historyMessageContent("assistant", c.in); got != c.want {
				t.Fatalf("historyMessageContent(assistant, %q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// The answer path must keep reading a bare "[n]" as a citation: the history
// strip exists because it does.
func TestExtractCitationMarkersReadsBareMarker(t *testing.T) {
	if got := ExtractCitationMarkers("approvata [3].", 8); len(got) != 1 || got[0] != 3 {
		t.Fatalf("ExtractCitationMarkers(\"approvata [3].\") = %v, want [3]", got)
	}
}

// promptRecordingDriver records the system prompt FullQuestion sends.
type promptRecordingDriver struct {
	*modelModule.DummyModel
	system string
}

func (d *promptRecordingDriver) ChatWithMessages(
	ctx context.Context,
	modelName string,
	messages []modelModule.Message,
	apiConfig *modelModule.APIConfig,
	chatModelConfig *modelModule.ChatConfig,
	modelUsage *common.ModelUsage,
) (*modelModule.ChatResponse, error) {
	if len(messages) > 0 {
		d.system, _ = messages[0].Content.(string)
	}
	answer := "refined question"
	return &modelModule.ChatResponse{Answer: &answer}, nil
}

// TestFullQuestionStripsCitationMarkersFromHistory pins that the multi-turn
// refinement prompt carries prior answers without their [ID:n] or ##n$$
// citation markers, which would otherwise leak into the rewritten question.
func TestFullQuestionStripsCitationMarkersFromHistory(t *testing.T) {
	driver := &promptRecordingDriver{DummyModel: modelModule.NewDummyModel(nil, modelModule.URLSuffix{})}
	modelName := "dummy"
	chatModel := &modelModule.ChatModel{ModelDriver: driver, ModelName: &modelName, APIConfig: &modelModule.APIConfig{}}
	messages := []map[string]interface{}{
		{"role": "user", "content": "Which acts were approved?"},
		{"role": "assistant", "content": "Act 12 [ID:0] and act 14 [ID:3] ##1$$ were approved."},
		{"role": "user", "content": "And who signed them?"},
	}
	if _, err := FullQuestion(t.Context(), chatModel, messages, ""); err != nil {
		t.Fatalf("FullQuestion: %v", err)
	}
	for _, marker := range []string{"[ID:0]", "[ID:3]", "##1$$"} {
		if strings.Contains(driver.system, marker) {
			t.Errorf("refinement prompt still contains %q:\n%s", marker, driver.system)
		}
	}
	if !strings.Contains(driver.system, "Act 12") || !strings.Contains(driver.system, "act 14") {
		t.Errorf("refinement prompt lost the answer text:\n%s", driver.system)
	}
}

// TestConvertMessagesToEinoStripsCitationMarkers pins that the agentic path
// receives prior answers without their [ID:n] markers, which would otherwise
// resolve against the new run's evidence numbering, and user turns without
// ##n$$ markers.
func TestConvertMessagesToEinoStripsCitationMarkers(t *testing.T) {
	s := &ChatPipelineService{}
	out, err := s.convertMessagesToEino(t.Context(), "chat", []map[string]interface{}{
		{"role": "user", "content": "Which acts were approved? ##2$$"},
		{"role": "assistant", "content": "Act 12 [ID:0] and act 14 [ID:3] were approved."},
		{"role": "user", "content": "And who signed them?"},
	})
	if err != nil {
		t.Fatalf("convertMessagesToEino: %v", err)
	}
	if len(out) != 3 {
		t.Fatalf("converted %d messages, want 3", len(out))
	}
	for i, msg := range out {
		for _, marker := range []string{"[ID:0]", "[ID:3]", "##2$$"} {
			if strings.Contains(msg.Content, marker) {
				t.Errorf("message %d (%s) still contains %q: %q", i, msg.Role, marker, msg.Content)
			}
		}
	}
	if !strings.Contains(out[1].Content, "Act 12") || !strings.Contains(out[1].Content, "act 14") {
		t.Errorf("assistant message lost its text: %q", out[1].Content)
	}
	if !strings.Contains(out[0].Content, "Which acts were approved?") {
		t.Errorf("user message lost its text: %q", out[0].Content)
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

func TestAgenticCitationResolvesParentImages(t *testing.T) {
	parent := map[string]any{"id": "mom", "doc_id": "doc", "kb_id": []any{"kb"}, "content_with_weight": "full"}
	entity.SetChunkImageRefs(parent, []entity.ChunkImageRef{{ImageID: "kb-img"}})
	de := &fakeCitationEngine{chunks: []map[string]any{{"id": "child", "doc_id": "doc", "kb_id": "kb", "mom_id": "mom"}, parent}}
	useCitationTestEngine(t, de)
	ctx := agentic_rag.WithDatasetTenants(t.Context(), map[string]string{"kb": "tenant"})
	rows := fetchChunksByIDs(ctx, []string{"kb"}, []string{"child"})
	if len(rows) != 1 || rows[0]["id"] != "child" || rows[0]["chunk_id"] != "mom" || len(entity.StoredChunkImageRefs(rows[0])) != 1 || len(de.requests) != 2 || !de.requests[1].IncludeUnavailable {
		t.Fatalf("missing parent citation: %v", rows)
	}
	parent["doc_id"] = "different"
	rows = fetchChunksByIDs(ctx, []string{"kb"}, []string{"child"})
	if len(rows) != 1 || len(entity.StoredChunkImageRefs(rows[0])) != 0 {
		t.Fatal("parent crossed document boundary")
	}
}
