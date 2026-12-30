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

package tool

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
	"ragflow/internal/testutil"

	einotool "github.com/cloudwego/eino/components/tool"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestSplitKeywords_BigramFallback(t *testing.T) {
	got := splitKeywords("alpha, beta, gamma")
	if len(got) != 3 {
		t.Fatalf("comma kwds = %d, want 3", len(got))
	}
	got = splitKeywords("a b c d")
	// 4 words -> 3 bigrams
	if len(got) != 3 {
		t.Fatalf("bigram kwds = %d, want 3", len(got))
	}
	if got[0] != "a b" {
		t.Errorf("bigram[0] = %q, want \"a b\"", got[0])
	}
}

// TestNarrowContent_KeepsKeywordSentence asserts narrowing keeps the
// keyword-bearing sentence and its neighbours, and highlights the keyword.
func TestNarrowContent_KeepsKeywordSentence(t *testing.T) {
	content := "The introduction is boring. The key insight about rocket engines is here. The conclusion is short."
	nc, ok := narrowContent(content, []string{"rocket"})
	if !ok {
		t.Fatal("expected keyword match")
	}
	if !strings.Contains(nc, "key insight") {
		t.Errorf("narrowed content missing keyword sentence: %q", nc)
	}
	if !strings.Contains(nc, "*rocket*") {
		t.Errorf("narrowed content missing highlight: %q", nc)
	}
}

// TestNarrowContent_NoKeyword asserts narrowing returns false when no keyword
// occurs.
func TestNarrowContent_NoKeyword(t *testing.T) {
	if _, ok := narrowContent("no match here at all", []string{"zzz"}); ok {
		t.Fatal("expected no match")
	}
}

// TestSplitSentences_DigitPeriod asserts "3.14" is not split into two sentences.
func TestSplitSentences_DigitPeriod(t *testing.T) {
	sents := splitSentences("pi is 3.14 and e is 2.71. end.")
	found := false
	for _, s := range sents {
		if strings.Contains(s, "3.14") {
			found = true
		}
	}
	if !found {
		t.Fatalf("digit-period sentence lost: %v", sents)
	}
}

// TestNarrowContent_KeepsTerminators pins Python _split_plain: each sentence
// keeps its terminator, and only a period next to a digit is not one.
func TestNarrowContent_KeepsTerminators(t *testing.T) {
	cases := []struct{ content, kw, want string }{
		{"RAGFlow是开源的。它支持Go。别的内容。", "go", "...RAGFlow是开源的。它支持*Go*。别的内容。..."},
		{"截至2023年底员工总数为500。2024年公司扩张。", "公司", "...截至2023年底员工总数为500。2024年*公司*扩张。..."},
		{"价格是3；5号到货。", "到货", "...价格是3；5号*到货*。..."},
		{"Alpha is fast. Beta is slow.", "beta", "...Alpha is fast. *Beta* is slow...."},
		{"pi is 3.14 here.", "pi", "...*pi* is 3.14 here...."},
	}
	for _, c := range cases {
		got, ok := narrowContent(c.content, []string{c.kw})
		if !ok || got != c.want {
			t.Errorf("narrowContent(%q, %q)\n got %q\nwant %q", c.content, c.kw, got, c.want)
		}
	}
}

// TestAgenticSearchKeywordWeights pins the fusion weight each mode asks for.
// KeywordsSimilarityWeight is the keyword share: the nlp layer derives the
// vector share as 1-weight, treats a zero keyword share as dense-only and a
// total keyword share as keyword-only. The Python tools this package was
// ported from passed vector_similarity_weight (1.0 for vector_search, 0 for
// bm25_search), so copying those constants verbatim inverts all three modes.
func TestAgenticSearchKeywordWeights(t *testing.T) {
	previous := GetRetrievalService()
	service := &capturingRetrievalService{}
	SetRetrievalService(service)
	t.Cleanup(func() { SetRetrievalService(previous) })

	state := runtime.NewCanvasState("run-weights", "session-weights")
	state.Sys["tenant_id"] = "tenant-1"
	ctx := runtime.WithState(t.Context(), state)

	embeddingModel := &modelModule.EmbeddingModel{}
	tests := []struct {
		mode             string
		wantKeyword      float64
		wantVectorOnly   bool
		wantEmbedding    bool
		wantVectorWeight float64
	}{
		{mode: toolHybridSearch, wantKeyword: 0.7, wantVectorOnly: false, wantEmbedding: true, wantVectorWeight: 0.3},
		{mode: toolVectorSearch, wantKeyword: 0, wantVectorOnly: true, wantEmbedding: true, wantVectorWeight: 1},
		{mode: toolBM25Search, wantKeyword: 1, wantVectorOnly: false, wantEmbedding: false, wantVectorWeight: 0},
	}
	for _, testCase := range tests {
		t.Run(testCase.mode, func(t *testing.T) {
			if _, err := NewAgenticSearchTool(testCase.mode).InvokableRun(ctx, `{"query":"hello","kb_ids":["kb-1"]}`); err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if service.req.KeywordsSimilarityWeight == nil {
				t.Fatal("KeywordsSimilarityWeight is nil")
			}
			if got := *service.req.KeywordsSimilarityWeight; math.Abs(got-testCase.wantKeyword) > 1e-9 {
				t.Fatalf("KeywordsSimilarityWeight = %v, want %v", got, testCase.wantKeyword)
			}

			nlpRequest := nlpRequestFromRetrieval(service.req, []string{"tenant-1"}, 12, embeddingModel, false)
			if nlpRequest.VectorOnly != testCase.wantVectorOnly {
				t.Fatalf("VectorOnly = %v, want %v", nlpRequest.VectorOnly, testCase.wantVectorOnly)
			}
			if (nlpRequest.EmbeddingModel != nil) != testCase.wantEmbedding {
				t.Fatalf("EmbeddingModel set = %v, want %v", nlpRequest.EmbeddingModel != nil, testCase.wantEmbedding)
			}
			if nlpRequest.VectorSimilarityWeight == nil || math.Abs(*nlpRequest.VectorSimilarityWeight-testCase.wantVectorWeight) > 1e-9 {
				t.Fatalf("VectorSimilarityWeight = %v, want %v", nlpRequest.VectorSimilarityWeight, testCase.wantVectorWeight)
			}
		})
	}
}

func publishSingleSearchReference(t *testing.T, evidence *SearchEvidence, state *runtime.CanvasState, chunkID, docID string) map[string]any {
	t.Helper()
	evidence.Publish(state, map[string]bool{chunkID: true})
	chunks := state.GetRetrievalChunks()
	if len(chunks) != 1 || chunks[0]["id"] != chunkID {
		t.Fatalf("expected a single reference for %s, got %v", chunkID, chunks)
	}
	if docs := state.GetRetrievalDocAggs(); len(docs) != 1 || docs[docID]["count"] != 1 {
		t.Errorf("expected one reference to document %s, got %v", docID, docs)
	}
	return chunks[0]
}

func TestAgenticSearchReferences(t *testing.T) {
	previous := GetRetrievalService()
	t.Cleanup(func() { SetRetrievalService(previous) })
	SetRetrievalService(staticRetrievalService{chunks: []RetrievalChunk{
		{ID: "c1", DocumentID: "d1", DocumentName: "Timetable", DatasetID: "kb", Content: "The shuttle leaves at 09:00."},
		{ID: "c2", DocumentID: "d2", DocumentName: "Forecast", DatasetID: "kb", Content: "Cloudy skies."},
		{ID: "c3", DocumentID: "d3", DocumentName: "Copy", DatasetID: "kb", Content: "The shuttle leaves at 09:00."},
	}})
	ctx := permission.WithIdentity(t.Context(), "user", "tenant")
	const args = `{"query":"schedule","kb_ids":["kb"],"keywords":"shuttle"}`
	for _, mode := range []string{toolHybridSearch, toolVectorSearch, toolBM25Search} {
		t.Run(mode, func(t *testing.T) {
			state := runtime.NewCanvasState("run", "session")
			search := NewAgenticSearchTool(mode)
			evidence := &SearchEvidence{}
			out, err := search.InvokableRun(WithSearchEvidence(runtime.WithState(ctx, state), evidence), args)
			if err != nil {
				t.Fatal(err)
			}
			var result agenticSearchResult
			if err := json.Unmarshal([]byte(out), &result); err != nil {
				t.Fatal(err)
			}
			const want = "...The *shuttle* leaves at 09:00...."
			if len(result.Chunks) != 1 || result.Chunks[0]["id"] != "c1" || result.Chunks[0]["content"] != want {
				t.Fatalf("tool output = %s", out)
			}
			if hits := evidence.Chunks(); len(hits) != 1 || hits[0].ID != "c1" {
				t.Fatalf("grounding candidates = %v", hits)
			}
			chunk := publishSingleSearchReference(t, evidence, state, "c1", "d1")
			if chunk["dataset_id"] != "kb" || chunk["content"] != want {
				t.Errorf("reference chunk = %v", chunk)
			}
			if plain, err := search.InvokableRun(ctx, args); err != nil || plain != out {
				t.Errorf("without canvas state: output = %s, err = %v", plain, err)
			}
		})
	}

	search := NewAgenticSearchTool(toolHybridSearch)
	state := runtime.NewCanvasState("run", "session")
	evidence := &SearchEvidence{}
	ctx = WithSearchEvidence(runtime.WithState(ctx, state), evidence)
	const noMatch = `{"query":"schedule","kb_ids":["kb"],"keywords":"rail"}`
	if out, err := search.InvokableRun(ctx, noMatch); err != nil || out != jsonChunksEmpty() || state.GetRetrievalReference() != nil {
		t.Fatalf("no match: output = %s, err = %v, references = %v", out, err, state.GetRetrievalReference())
	}
	SetRetrievalService(staticRetrievalService{chunks: []RetrievalChunk{{ID: "c4", DocumentID: "d4", DocumentName: "Invalid", Content: "Unencodable hit", Score: math.NaN()}}})
	if out, err := search.InvokableRun(ctx, `{"query":"schedule","kb_ids":["kb"]}`); err != nil || out != jsonChunksEmpty() || state.GetRetrievalReference() != nil {
		t.Fatalf("invalid score: output = %s, err = %v, references = %v", out, err, state.GetRetrievalReference())
	}
	if hits := evidence.Chunks(); len(hits) != 0 {
		t.Errorf("unexpected grounding candidates = %v", hits)
	}
}

func TestAgenticSearchReferencesKeepDistinctExcerpts(t *testing.T) {
	previous := GetRetrievalService()
	t.Cleanup(func() { SetRetrievalService(previous) })
	const content = "Take the shuttle. Stop here. Unrelated text. Turn left. Board the ferry."
	const image = "\nImage: Gate 7"
	SetRetrievalService(staticRetrievalService{chunks: []RetrievalChunk{{
		ID: "c1", DocumentID: "d1", DocumentName: "Guide", Content: content, ImageEvidence: image,
	}}})
	search := NewAgenticSearchTool(toolHybridSearch)
	run := func(evidence *SearchEvidence, keyword string) {
		t.Helper()
		ctx := WithSearchEvidence(permission.WithIdentity(t.Context(), "user", "tenant"), evidence)
		if _, err := search.InvokableRun(ctx, `{"query":"route","kb_ids":["kb"],"keywords":"`+keyword+`"}`); err != nil {
			t.Fatal(err)
		}
	}
	state := runtime.NewCanvasState("run", "session")
	evidence := &SearchEvidence{}
	run(evidence, "shuttle")
	first := evidence.Chunks()
	run(evidence, "ferry")
	run(evidence, "shuttle")
	if len(first) != 1 || first[0].Content != "...Take the *shuttle*. Stop here...." {
		t.Errorf("first snapshot changed: %v", first)
	}
	evidence.Publish(state, map[string]bool{"c1": true})
	chunks := state.GetRetrievalChunks()
	if len(chunks) != 1 || chunks[0]["id"] != "c1" {
		t.Fatalf("expected a single reference for c1, got %v", chunks)
	}
	text := chunks[0]["content"].(string)
	if strings.Count(text, "shuttle") != 1 || strings.Count(text, "ferry") != 1 || strings.Contains(text, "Unrelated") || chunks[0]["content_with_weight"] != text {
		t.Errorf("unexpected merged excerpts: %q", text)
	}

	unfiltered := runtime.NewCanvasState("other", "session")
	evidence = &SearchEvidence{}
	run(evidence, "")
	evidence.Publish(unfiltered, map[string]bool{"c1": true})
	ref := unfiltered.GetRetrievalChunks()[0]
	if ref["content"] != content+image || ref["content_with_weight"] != content+image {
		t.Errorf("unfiltered reference missing image evidence: %v", ref)
	}

	for _, keywords := range [][]string{{"shuttle", ""}, {"", "shuttle"}} {
		hits := &SearchEvidence{}
		for _, keyword := range keywords {
			run(hits, keyword)
		}
		if got := hits.Chunks(); len(got) != 1 || got[0].Content != content+image {
			t.Errorf("searches %q should keep the full passage once, got %v", keywords, got)
		}
	}

	// A different query may return the same chunk without matching its image.
	hits := &SearchEvidence{}
	run(hits, "gate")
	SetRetrievalService(staticRetrievalService{chunks: []RetrievalChunk{{ID: "c1", Content: content}}})
	run(hits, "")
	if got := hits.Chunks(); len(got) != 1 || !strings.Contains(got[0].Content, "*Gate* 7") || !strings.Contains(got[0].Content, content) {
		t.Errorf("lost query-specific image evidence: %v", got)
	}
}

func TestAgenticSearchImageRanks(t *testing.T) {
	for _, tc := range []struct {
		name          string
		first, second []entity.ChunkImageRef
		want          []entity.ChunkImageRef
	}{
		{
			name:   "later match",
			first:  []entity.ChunkImageRef{{ImageID: "a"}, {ImageID: "b", TextOffset: 5}},
			second: []entity.ChunkImageRef{{ImageID: "a"}, {ImageID: "b", MatchRank: 1}},
			want:   []entity.ChunkImageRef{{ImageID: "a"}, {ImageID: "b", TextOffset: 5, MatchRank: 1}},
		},
		{
			name:   "different matches",
			first:  []entity.ChunkImageRef{{ImageID: "a", MatchRank: 2}, {ImageID: "b", MatchRank: 1}},
			second: []entity.ChunkImageRef{{ImageID: "c", MatchRank: 2}, {ImageID: "a", MatchRank: 1}},
			want:   []entity.ChunkImageRef{{ImageID: "a", MatchRank: 1}, {ImageID: "b", MatchRank: 1}, {ImageID: "c", MatchRank: 2}},
		},
		{
			name:   "reverse order",
			first:  []entity.ChunkImageRef{{ImageID: "c", MatchRank: 2}, {ImageID: "a", MatchRank: 1}},
			second: []entity.ChunkImageRef{{ImageID: "a", MatchRank: 2}, {ImageID: "b", MatchRank: 1}},
			want:   []entity.ChunkImageRef{{ImageID: "c", MatchRank: 2}, {ImageID: "a", MatchRank: 1}, {ImageID: "b", MatchRank: 1}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			evidence := &SearchEvidence{}
			first := RetrievalChunk{ID: "c1", DocumentID: "d1", DocumentName: "Guide", Content: "Route", Score: 0.6, ImageRefs: tc.first}
			before := slices.Clone(tc.first)
			evidence.add([]RetrievalChunk{{ID: "other", Content: "Uncited"}, first}, nil)
			snapshot := evidence.Chunks()
			// Identical excerpts can still carry different image matches.
			second := first
			second.ImageRefs = tc.second
			second.Score = 0.9
			evidence.add([]RetrievalChunk{second}, nil)
			if !reflect.DeepEqual(snapshot[1].ImageRefs, before) || !reflect.DeepEqual(first.ImageRefs, before) {
				t.Fatal("previous image references changed")
			}
			if hits := evidence.Chunks(); len(hits) != 2 || len(hits[0].ImageRefs) != 0 || !reflect.DeepEqual(hits[1].ImageRefs, tc.want) {
				t.Errorf("search candidates = %+v", hits)
			}

			state := runtime.NewCanvasState("run", "session")
			evidence.Publish(state, nil)
			if state.GetRetrievalReference() != nil {
				t.Fatal("published uncited images")
			}
			chunk := publishSingleSearchReference(t, evidence, state, "c1", "d1")
			if chunk["content"] != "Route" || chunk["similarity"] != first.Score {
				t.Fatalf("published chunk = %+v", chunk)
			}
			if got := entity.DecodeChunkImageRefs(chunk); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("published images = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAgenticSearchReferencesAcrossInvocations(t *testing.T) {
	state := runtime.NewCanvasState("run", "session")
	publish := func(excerpts ...string) {
		evidence := &SearchEvidence{}
		for _, content := range excerpts {
			evidence.add([]RetrievalChunk{{ID: "c1", DocumentID: "d1", DocumentName: "Guide", Content: content}}, nil)
		}
		evidence.Publish(state, map[string]bool{"c1": true})
	}
	const shuttle = "...Take the *shuttle*...."
	const ferry = "...Board the *ferry*...."
	publish(shuttle)
	first := state.GetRetrievalChunks()
	publish(shuttle, ferry)
	publish(shuttle)
	if len(first) != 1 || first[0]["content"] != shuttle {
		t.Errorf("earlier snapshot changed: %v", first)
	}
	chunks := state.GetRetrievalChunks()
	want := shuttle + "\n" + ferry
	if len(chunks) != 1 || chunks[0]["content"] != want || chunks[0]["content_with_weight"] != want {
		t.Errorf("cited excerpts across invocations = %v", chunks)
	}

	const gate70 = "Route.\nImage: Gate 70"
	const gate7 = "Route.\nImage: Gate 7"
	publish(gate70)
	saved, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	state = &runtime.CanvasState{}
	if err := json.Unmarshal(saved, state); err != nil {
		t.Fatal(err)
	}
	publish(ferry, gate7, gate70)
	if got := state.GetRetrievalChunks(); len(got) != 1 || got[0]["content"] != want+"\n"+gate70+"\n"+gate7 {
		t.Errorf("restored excerpts = %v", got)
	}

	state.SetRetrievalChunks(nil)
	state.SetRetrievalReferences([]map[string]any{{"id": "c1", "chunk_id": "c1", "content": "Original retrieval"}}, nil)
	publish(ferry)
	if got := state.GetRetrievalChunks(); len(got) != 1 || got[0]["content"] != "Original retrieval" {
		t.Errorf("ordinary retrieval content changed: %v", got)
	}
}

func TestAgenticSearchTenantContext(t *testing.T) {
	previous := GetRetrievalService()
	t.Cleanup(func() { SetRetrievalService(previous) })

	search, err := BuildByName(toolHybridSearch, nil)
	if err != nil {
		t.Fatalf("BuildByName: %v", err)
	}
	for _, tc := range []struct {
		name             string
		canvasTenant     string
		permissionTenant string
		wantTenant       string
	}{
		{name: "missing tenant"},
		{name: "canvas tenant", canvasTenant: "canvas-tenant", wantTenant: "canvas-tenant"},
		{name: "permission tenant", permissionTenant: "active-tenant", wantTenant: "active-tenant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &capturingRetrievalService{}
			SetRetrievalService(service)
			state := runtime.NewCanvasState("run-1", "session-1")
			state.SeedIdentity("user-1", tc.canvasTenant)
			ctx := permission.WithIdentity(t.Context(), "user-1", tc.permissionTenant)
			ctx = runtime.WithState(ctx, state)

			out, err := search.(einotool.InvokableTool).InvokableRun(ctx, `{"query":"hello","kb_ids":["kb-1"]}`)
			if err != nil {
				t.Fatalf("InvokableRun: %v", err)
			}
			if tc.wantTenant == "" {
				if service.req.Query != "" {
					t.Fatalf("retrieval called with tenant %q despite missing tenant context", service.req.TenantID)
				}
				if out != jsonChunksEmpty() {
					t.Errorf("result = %s, want empty chunks", out)
				}
			} else if service.req.TenantID != tc.wantTenant {
				t.Errorf("retrieval tenant = %q, want %q", service.req.TenantID, tc.wantTenant)
			}
		})
	}
}

func TestNarrowByKeywords_CommaSeparatedTerms(t *testing.T) {
	chunks := []RetrievalChunk{
		{ID: "ride", Content: "The airport shuttle departs every hour."},
		{ID: "stay", Content: "A hotel is open downtown."},
		{ID: "other", Content: "The airport is busy."},
	}
	for _, keywords := range []string{"shuttle,hotel", "shuttle, hotel", "airport shuttle, hotel"} {
		got, _ := narrowByKeywords(chunks, keywords)
		if len(got) != 2 || got[0].ID != "ride" || got[1].ID != "stay" {
			t.Errorf("keywords %q: got %v, want ride and stay", keywords, got)
		}
	}
}

func TestNarrowByKeywords_CJKDelimiters(t *testing.T) {
	chunks := []RetrievalChunk{
		{ID: "guan", Content: "关羽镇守荆州。"},
		{ID: "zhang", Content: "张飞据守长坂桥。"},
		{ID: "other", Content: "曹操平定北方。"},
	}
	for _, keywords := range []string{"关羽,张飞", "关羽，张飞", "关羽， 张飞", "关羽、张飞", "关羽；张飞", "关羽\n张飞"} {
		got, _ := narrowByKeywords(chunks, keywords)
		if len(got) != 2 || got[0].ID != "guan" || got[1].ID != "zhang" {
			t.Errorf("keywords %q: got %v, want guan and zhang", keywords, got)
		}
	}
}

func TestNarrowByKeywords_TrailingNewlineKeepsBigrams(t *testing.T) {
	chunks := []RetrievalChunk{{ID: "pair", Content: "An alpha beta release."}}
	for _, keywords := range []string{"alpha beta gamma", "alpha beta gamma\n"} {
		if got, _ := narrowByKeywords(chunks, keywords); len(got) != 1 {
			t.Errorf("keywords %q: got %v, want pair", keywords, got)
		}
	}
}

// TestNarrowByKeywords_DropsKeywordless asserts chunks without keywords are
// dropped and deduped by narrowed content hash.
func TestNarrowByKeywords_DropsKeywordless(t *testing.T) {
	chunks := []RetrievalChunk{
		{ID: "c1", Content: "alpha talks about beta in detail here."},
		{ID: "c2", Content: "unrelated content entirely."},
		{ID: "c3", Content: "alpha talks about beta in detail here."}, // dup of c1
	}
	out, _ := narrowByKeywords(chunks, "beta")
	if len(out) != 1 {
		t.Fatalf("narrowed chunks = %d, want 1 (drops keywordless + dedups)", len(out))
	}
	if out[0].ID != "c1" {
		t.Errorf("kept chunk = %q, want c1", out[0].ID)
	}
}

// TestAgenticSearchForwardsTheApplicationDB pins that the retrieval service is
// handed the application database. The permission checker behind the NLP
// retrieval adapter loads memberships and dataset rows from it, and every
// sibling canvas tool already passes dao.DB.
func TestAgenticSearchForwardsTheApplicationDB(t *testing.T) {
	previous := GetRetrievalService()
	service := &capturingRetrievalService{}
	SetRetrievalService(service)
	t.Cleanup(func() { SetRetrievalService(previous) })

	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	originalDB := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = originalDB })

	state := runtime.NewCanvasState("run-db", "session-db")
	state.Sys["tenant_id"] = "tenant-1"
	ctx := runtime.WithState(t.Context(), state)

	if _, err := NewAgenticSearchTool(toolHybridSearch).InvokableRun(ctx, `{"query":"hello","kb_ids":["kb-1"]}`); err != nil {
		t.Fatalf("InvokableRun: %v", err)
	}
	if service.db == nil {
		t.Fatal("retrieval service received a nil database")
	}
	if service.db != dao.DB {
		t.Fatal("retrieval service received a database other than the application handle")
	}
}
