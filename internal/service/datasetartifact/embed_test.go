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

package datasetartifact

import (
	"context"
	"errors"
	"slices"
	"testing"

	"ragflow/internal/engine/types"
	componentpkg "ragflow/internal/ingestion/component"
)

// stubPageEmbedder is a component.Embedder that answers with one fixed vector and
// remembers the texts it was asked to encode.
type stubPageEmbedder struct {
	vector []float64
	err    error
	seen   []string
}

func (s *stubPageEmbedder) MaxTokens() int { return 8192 }
func (s *stubPageEmbedder) BatchSize() int { return 16 }

func (s *stubPageEmbedder) Encode(_ context.Context, texts []string) ([]componentpkg.EmbeddingResult, error) {
	if s.err != nil {
		return nil, s.err
	}
	out := make([]componentpkg.EmbeddingResult, len(texts))
	for i, text := range texts {
		s.seen = append(s.seen, text)
		out[i] = componentpkg.EmbeddingResult{Vector: s.vector}
	}
	return out, nil
}

// withPageEmbedder installs a resolver for one test and restores the previous one,
// because the resolver is a package-level seam the process wires at startup.
func withPageEmbedder(t *testing.T, resolver componentpkg.EmbedderResolver) {
	t.Helper()
	previous := componentpkg.DefaultEmbedderResolver
	componentpkg.DefaultEmbedderResolver = resolver
	t.Cleanup(func() { componentpkg.DefaultEmbedderResolver = previous })
}

// fixedPageResolver answers every lookup with the same embedder and model id, and
// records the dataset it was asked about.
func fixedPageResolver(embedder componentpkg.Embedder, embdID string, datasets *[]string) componentpkg.EmbedderResolver {
	return func(_ context.Context, _ string, datasetID string) (componentpkg.Embedder, string, error) {
		if datasets != nil {
			*datasets = append(*datasets, datasetID)
		}
		return embedder, embdID, nil
	}
}

// TestWikiPageEmbeddingUsesDatasetEmbedder pins what a page vector is: the body
// alone, embedded by the dataset's own model, under the engine's column naming. No
// title is weighted in - the compile pass compares this vector with the one it
// writes for a candidate page, and it embeds the body on its own.
func TestWikiPageEmbeddingUsesDatasetEmbedder(t *testing.T) {
	embedder := &stubPageEmbedder{vector: []float64{0.25, 0.5, 0.75}}
	var datasets []string
	withPageEmbedder(t, fixedPageResolver(embedder, "bge-large", &datasets))

	field, vector, err := wikiPageEmbedding(t.Context(), "tenant-1", "kb-1", "  # Alpha  ")
	if err != nil {
		t.Fatalf("wikiPageEmbedding returned error: %v", err)
	}
	if field != "q_3_vec" {
		t.Fatalf("field = %q, want q_3_vec", field)
	}
	if !slices.Equal(vector, embedder.vector) {
		t.Fatalf("vector = %v, want %v", vector, embedder.vector)
	}
	if !slices.Equal(datasets, []string{"kb-1"}) {
		t.Fatalf("resolved datasets = %v, want [kb-1]", datasets)
	}
	// One input, trimmed: the page body, not the title.
	if !slices.Equal(embedder.seen, []string{"# Alpha"}) {
		t.Fatalf("encoded texts = %q, want [# Alpha]", embedder.seen)
	}
}

// TestWikiPageEmbeddingBlankBodySkips pins that a blank body costs no model call:
// there is nothing to embed, and the caller writes its fields without a vector.
func TestWikiPageEmbeddingBlankBodySkips(t *testing.T) {
	embedder := &stubPageEmbedder{vector: []float64{1, 0}}
	withPageEmbedder(t, fixedPageResolver(embedder, "bge-large", nil))

	field, vector, err := wikiPageEmbedding(t.Context(), "tenant-1", "kb-1", "   \n\t ")
	if err != nil {
		t.Fatalf("wikiPageEmbedding returned error: %v", err)
	}
	if field != "" || vector != nil {
		t.Fatalf("field = %q, vector = %v, want no vector", field, vector)
	}
	if len(embedder.seen) != 0 {
		t.Fatalf("encoded %q for a blank body", embedder.seen)
	}
}

// TestWikiPageEmbeddingWithoutModelSkips pins the dataset that has no embedding
// model: a page is stored as text, and that is not an error.
func TestWikiPageEmbeddingWithoutModelSkips(t *testing.T) {
	withPageEmbedder(t, func(context.Context, string, string) (componentpkg.Embedder, string, error) {
		return nil, "", nil
	})

	field, vector, err := wikiPageEmbedding(t.Context(), "tenant-1", "kb-1", "# Alpha")
	if err != nil {
		t.Fatalf("wikiPageEmbedding returned error: %v", err)
	}
	if field != "" || vector != nil {
		t.Fatalf("field = %q, vector = %v, want no vector", field, vector)
	}
}

// TestWikiPageEmbeddingWithoutResolverSkips pins an assembly that wired no
// resolver at all: pages keep being written as text rather than failing.
func TestWikiPageEmbeddingWithoutResolverSkips(t *testing.T) {
	withPageEmbedder(t, nil)

	field, vector, err := wikiPageEmbedding(t.Context(), "tenant-1", "kb-1", "# Alpha")
	if err != nil {
		t.Fatalf("wikiPageEmbedding returned error: %v", err)
	}
	if field != "" || vector != nil {
		t.Fatalf("field = %q, vector = %v, want no vector", field, vector)
	}
}

// TestWikiPageEmbeddingWrapsResolverError pins that a resolver failure reaches the
// caller as an error (the edit or the restore refuses the write) instead of as a
// page saved under a vector that describes other text.
func TestWikiPageEmbeddingWrapsResolverError(t *testing.T) {
	withPageEmbedder(t, func(context.Context, string, string) (componentpkg.Embedder, string, error) {
		return nil, "", errors.New("model provider down")
	})

	if _, _, err := wikiPageEmbedding(t.Context(), "tenant-1", "kb-1", "# Alpha"); err == nil {
		t.Fatal("expected a resolver failure to surface")
	}
}

// TestWikiPageEmbeddingWrapsEncodeError covers the provider failing mid-request.
func TestWikiPageEmbeddingWrapsEncodeError(t *testing.T) {
	embedder := &stubPageEmbedder{err: errors.New("encode failed")}
	withPageEmbedder(t, fixedPageResolver(embedder, "bge-large", nil))

	if _, _, err := wikiPageEmbedding(t.Context(), "tenant-1", "kb-1", "# Alpha"); err == nil {
		t.Fatal("expected an encode failure to surface")
	}
}

// wikiPageWriteEngine is a DocEngine that serves one page row and records what the
// page writers send it.
type wikiPageWriteEngine struct {
	fakeChatDocEngine
	row      map[string]interface{}
	updated  map[string]interface{}
	inserted map[string]interface{}
}

func (e *wikiPageWriteEngine) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	if e.row == nil {
		return &types.SearchResult{}, nil
	}
	return &types.SearchResult{Chunks: []map[string]interface{}{e.row}, Total: 1}, nil
}

func (e *wikiPageWriteEngine) UpdateChunks(_ context.Context, _ map[string]interface{}, newValue map[string]interface{}, _ string, _ string) error {
	e.updated = newValue
	return nil
}

func (e *wikiPageWriteEngine) InsertChunks(_ context.Context, chunks []map[string]interface{}, _ string, _ string, _ string) ([]string, error) {
	if len(chunks) > 0 {
		e.inserted = chunks[0]
	}
	return nil, nil
}

// TestUpdateWikiPageWritesVectorWithBody pins that a hand edit stores the new body
// and the vector that describes it in one write: the merged row is KNN-matched by
// the next compile, so a row left with the vector of its old text is matched
// against the topic the page no longer has.
func TestUpdateWikiPageWritesVectorWithBody(t *testing.T) {
	embedder := &stubPageEmbedder{vector: []float64{0.1, 0.2}}
	withPageEmbedder(t, fixedPageResolver(embedder, "bge-large", nil))

	docEngine := &wikiPageWriteEngine{row: map[string]interface{}{
		"id":                  "page-1",
		"slug_kwd":            "entity/alpha",
		"page_type_kwd":       "entity",
		"content_with_weight": "# Alpha, edited",
	}}
	svc := &DatasetArtifactService{docEngine: docEngine}

	if _, err := svc.UpdateWikiPage(t.Context(), "tenant-1", "kb-1", "entity", "alpha", "# Alpha, edited", "", nil); err != nil {
		t.Fatalf("UpdateWikiPage returned error: %v", err)
	}
	if got := docEngine.updated["content_with_weight"]; got != "# Alpha, edited" {
		t.Fatalf("content_with_weight = %v, want the edited body", got)
	}
	vector, ok := docEngine.updated["q_2_vec"].([]float64)
	if !ok {
		t.Fatalf("q_2_vec = %v (%T), want the page vector in the same write", docEngine.updated["q_2_vec"], docEngine.updated["q_2_vec"])
	}
	if !slices.Equal(vector, embedder.vector) {
		t.Fatalf("q_2_vec = %v, want %v", vector, embedder.vector)
	}
	if !slices.Equal(embedder.seen, []string{"# Alpha, edited"}) {
		t.Fatalf("encoded texts = %q, want the edited body", embedder.seen)
	}
}

// TestUpdateWikiPageRefusesEditWhenEmbeddingFails pins the failure stance shared
// with the chunk editor: nothing is written, so the page never holds a new body
// under a vector that describes the body it replaced.
func TestUpdateWikiPageRefusesEditWhenEmbeddingFails(t *testing.T) {
	embedder := &stubPageEmbedder{err: errors.New("encode failed")}
	withPageEmbedder(t, fixedPageResolver(embedder, "bge-large", nil))

	docEngine := &wikiPageWriteEngine{row: map[string]interface{}{
		"id":                  "page-1",
		"slug_kwd":            "entity/alpha",
		"page_type_kwd":       "entity",
		"content_with_weight": "# Alpha",
	}}
	svc := &DatasetArtifactService{docEngine: docEngine}

	if _, err := svc.UpdateWikiPage(t.Context(), "tenant-1", "kb-1", "entity", "alpha", "# Alpha, edited", "", nil); err == nil {
		t.Fatal("expected the edit to be refused when the body cannot be embedded")
	}
	if docEngine.updated != nil {
		t.Fatalf("engine was written despite the failure: %v", docEngine.updated)
	}
}

// TestRestoreWikiPageEmbedsRestoredBody pins that a restored page is not only its
// text: the snapshot records no vector, so the body being put back is embedded on
// the way in, and the row the compile pass matches on describes what the restore
// wrote rather than what it replaced.
func TestRestoreWikiPageEmbedsRestoredBody(t *testing.T) {
	embedder := &stubPageEmbedder{vector: []float64{0.3, 0.6, 0.9}}
	withPageEmbedder(t, fixedPageResolver(embedder, "bge-large", nil))

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}

	snapshot := map[string]interface{}{
		"content_with_weight": "# Alpha at v3",
		"title_kwd":           "Alpha",
	}
	if err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", WikiPageIdentity{PageType: "entity", Slug: "alpha"}, "page-1", snapshot); err != nil {
		t.Fatalf("RestoreWikiPage returned error: %v", err)
	}
	if got := docEngine.updated["content_with_weight"]; got != "# Alpha at v3" {
		t.Fatalf("content_with_weight = %v, want the snapshot body", got)
	}
	vector, ok := docEngine.updated["q_3_vec"].([]float64)
	if !ok {
		t.Fatalf("q_3_vec = %v (%T), want the restored body's vector", docEngine.updated["q_3_vec"], docEngine.updated["q_3_vec"])
	}
	if !slices.Equal(vector, embedder.vector) {
		t.Fatalf("q_3_vec = %v, want %v", vector, embedder.vector)
	}
}

// TestRestoreWikiPageEmbedsRebuiltPage covers the page the engine lost: the rebuilt
// row carries the vector with the rest of its identity, or the compile pass has
// nothing to match it against.
func TestRestoreWikiPageEmbedsRebuiltPage(t *testing.T) {
	embedder := &stubPageEmbedder{vector: []float64{1, 0, 0}}
	withPageEmbedder(t, fixedPageResolver(embedder, "bge-large", nil))

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}

	snapshot := map[string]interface{}{"content_with_weight": "# Alpha at v3"}
	if err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", WikiPageIdentity{PageType: "entity", Slug: "alpha"}, "", snapshot); err != nil {
		t.Fatalf("RestoreWikiPage returned error: %v", err)
	}
	if docEngine.inserted == nil {
		t.Fatal("expected the missing page to be rebuilt")
	}
	if _, ok := docEngine.inserted["q_3_vec"].([]float64); !ok {
		t.Fatalf("q_3_vec = %v (%T), want the rebuilt page's vector", docEngine.inserted["q_3_vec"], docEngine.inserted["q_3_vec"])
	}
	if docEngine.inserted["doc_id"] != "kb-1" {
		t.Fatalf("doc_id = %v, want the dataset id", docEngine.inserted["doc_id"])
	}
}

// TestRestoreWikiPageRefusesWhenEmbeddingFails pins that a page whose body cannot
// be embedded is left as it is: the caller records it as skipped and retries on the
// next restore, instead of writing the version's text under another vector.
func TestRestoreWikiPageRefusesWhenEmbeddingFails(t *testing.T) {
	embedder := &stubPageEmbedder{err: errors.New("encode failed")}
	withPageEmbedder(t, fixedPageResolver(embedder, "bge-large", nil))

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}

	snapshot := map[string]interface{}{"content_with_weight": "# Alpha at v3"}
	err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", WikiPageIdentity{PageType: "entity", Slug: "alpha"}, "page-1", snapshot)
	if err == nil {
		t.Fatal("expected the restore of that page to be refused")
	}
	if docEngine.updated != nil || docEngine.inserted != nil {
		t.Fatalf("engine was written despite the failure: updated=%v inserted=%v", docEngine.updated, docEngine.inserted)
	}
}
