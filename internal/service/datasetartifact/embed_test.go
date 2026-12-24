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

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
	componentpkg "ragflow/internal/ingestion/component"
	"ragflow/internal/permission"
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

// TestWikiPageEmbeddingResolvesTheModelAsTheCaller pins the permission shape of a
// page write: the model is the dataset's, named by its embd_id, but using it is a
// grant the caller must hold. The identity travels to the resolver so the model
// factory can refuse a caller who was never granted that provider - the restore is
// refused rather than embedded under the owner's configuration on the caller's
// behalf.
func TestWikiPageEmbeddingResolvesTheModelAsTheCaller(t *testing.T) {
	embedder := &stubPageEmbedder{vector: []float64{0.1, 0.2}}
	var seenTenant, seenUser string
	withPageEmbedder(t, func(ctx context.Context, tenantID, _ string) (componentpkg.Embedder, string, error) {
		seenTenant = tenantID
		seenUser = permission.UserIDFromContext(ctx)
		return embedder, "bge-large", nil
	})

	ctx := permission.WithIdentity(t.Context(), "user-manage-only", "tenant-1")
	if _, _, err := wikiPageEmbedding(ctx, "tenant-1", "kb-1", "# Alpha"); err != nil {
		t.Fatalf("wikiPageEmbedding returned error: %v", err)
	}
	if seenTenant != "tenant-1" {
		t.Fatalf("resolver tenant = %q, want the dataset's", seenTenant)
	}
	if seenUser != "user-manage-only" {
		t.Fatalf("resolver user = %q, want the caller's: the grant is checked, not borrowed", seenUser)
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

// TestRestoreWikiPageCopiesTheSnapshotVector pins the point of saving the vector
// with the page: putting the body back is a copy. No model is resolved, so a caller
// without access to the dataset's provider can still restore, and the row the
// compile pass matches on describes the text the restore wrote.
func TestRestoreWikiPageCopiesTheSnapshotVector(t *testing.T) {
	withPageEmbedder(t, func(context.Context, string, string) (componentpkg.Embedder, string, error) {
		t.Fatal("RestoreWikiPage resolved a model for a snapshot that carries its vector")
		return nil, "", nil
	})

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}

	snapshot := map[string]interface{}{
		"content_with_weight": "# Alpha at v3",
		"title_kwd":           "Alpha",
		// What a stored snapshot decodes to: the vector under the column its
		// dimension names, as JSON numbers.
		"q_3_vec": []interface{}{0.3, 0.6, 0.9},
	}
	fields, err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", WikiPageIdentity{PageType: "entity", Slug: "alpha"}, "page-1", snapshot, nil)
	if err != nil {
		t.Fatalf("RestoreWikiPage returned error: %v", err)
	}
	if got := docEngine.updated["content_with_weight"]; got != "# Alpha at v3" {
		t.Fatalf("content_with_weight = %v, want the snapshot body", got)
	}
	vector, ok := docEngine.updated["q_3_vec"].([]float64)
	if !ok {
		t.Fatalf("q_3_vec = %v (%T), want the snapshot's vector", docEngine.updated["q_3_vec"], docEngine.updated["q_3_vec"])
	}
	if !slices.Equal(vector, []float64{0.3, 0.6, 0.9}) {
		t.Fatalf("q_3_vec = %v, want the snapshot's vector", vector)
	}
	// The surfaces the caller records: a version whose snapshot dropped the vector
	// would make every later restore of it derive one again.
	if _, ok := fields["q_3_vec"].([]float64); !ok {
		t.Fatalf("returned fields = %v, want the vector the row was written with", fields)
	}
}

// TestRestoreWikiPageRebuildsWithTheSnapshotVector covers the page the engine lost:
// the rebuilt row carries the snapshot's vector with the rest of its identity, or
// the compile pass has nothing to match it against.
func TestRestoreWikiPageRebuildsWithTheSnapshotVector(t *testing.T) {
	withPageEmbedder(t, func(context.Context, string, string) (componentpkg.Embedder, string, error) {
		t.Fatal("RestoreWikiPage resolved a model for a snapshot that carries its vector")
		return nil, "", nil
	})

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}

	snapshot := map[string]interface{}{
		"content_with_weight": "# Alpha at v3",
		// The in-memory slice a snapshot built by the writer holds.
		"q_3_vec": []float64{1, 0, 0},
	}
	if _, err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", WikiPageIdentity{PageType: "entity", Slug: "alpha"}, "", snapshot, nil); err != nil {
		t.Fatalf("RestoreWikiPage returned error: %v", err)
	}
	if docEngine.inserted == nil {
		t.Fatal("expected the missing page to be rebuilt")
	}
	vector, ok := docEngine.inserted["q_3_vec"].([]float64)
	if !ok || !slices.Equal(vector, []float64{1, 0, 0}) {
		t.Fatalf("q_3_vec = %v (%T), want the rebuilt page's vector", docEngine.inserted["q_3_vec"], docEngine.inserted["q_3_vec"])
	}
	if docEngine.inserted["doc_id"] != "kb-1" {
		t.Fatalf("doc_id = %v, want the dataset id", docEngine.inserted["doc_id"])
	}
}

// TestRestoreWikiPageDerivesAVectorWhenTheSnapshotHasNone pins what a snapshot
// recorded before vectors were saved does: the body goes back with a vector derived
// from it. The row the restore overwrites still holds the vector of the body being
// replaced, and leaving it alone would rank the restored page by text it no longer
// has. The derived vector comes back to the caller, so the version this restore
// records carries it and the chain stops losing it.
func TestRestoreWikiPageDerivesAVectorWhenTheSnapshotHasNone(t *testing.T) {
	embedder := &stubPageEmbedder{vector: []float64{0.5, 0.25, 0.125}}
	withPageEmbedder(t, fixedPageResolver(embedder, "bge-large", nil))

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}

	snapshot := map[string]interface{}{"content_with_weight": "# Alpha at v3"}
	fields, err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", WikiPageIdentity{PageType: "entity", Slug: "alpha"}, "page-1", snapshot, nil)
	if err != nil {
		t.Fatalf("RestoreWikiPage returned error: %v", err)
	}
	vector, ok := docEngine.updated["q_3_vec"].([]float64)
	if !ok {
		t.Fatalf("q_3_vec = %v (%T), want the derived vector", docEngine.updated["q_3_vec"], docEngine.updated["q_3_vec"])
	}
	if !slices.Equal(vector, embedder.vector) {
		t.Fatalf("q_3_vec = %v, want %v", vector, embedder.vector)
	}
	if !slices.Equal(embedder.seen, []string{"# Alpha at v3"}) {
		t.Fatalf("encoded texts = %q, want the restored body", embedder.seen)
	}
	if _, ok := fields["q_3_vec"].([]float64); !ok {
		t.Fatalf("returned fields = %v, want the vector the row was written with", fields)
	}
}

// TestRestoreWikiPageRestoresTheBodyWhenDerivingFails pins the best-effort stance: a
// caller without the dataset's provider still restores. The page goes back without a
// vector, which the log says, rather than the restore failing.
func TestRestoreWikiPageRestoresTheBodyWhenDerivingFails(t *testing.T) {
	withPageEmbedder(t, func(context.Context, string, string) (componentpkg.Embedder, string, error) {
		return nil, "", errors.New("model provider down")
	})

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}

	snapshot := map[string]interface{}{"content_with_weight": "# Alpha at v3"}
	if _, err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", WikiPageIdentity{PageType: "entity", Slug: "alpha"}, "page-1", snapshot, nil); err != nil {
		t.Fatalf("RestoreWikiPage returned error: %v", err)
	}
	if got := docEngine.updated["content_with_weight"]; got != "# Alpha at v3" {
		t.Fatalf("content_with_weight = %v, want the snapshot body", got)
	}
	for key := range docEngine.updated {
		if _, ok := common.VectorColumnDim(key); ok {
			t.Fatalf("updated = %v, want no vector column when none can be derived", docEngine.updated)
		}
	}
}

// TestRestoreWikiPageStopsDerivingAfterTheFirstFailure pins what one restore shares
// between its pages: a provider that is down is paid once. The first page fails to
// derive its vector and goes back without one, and the pages after it do not ask
// again - a batch of old snapshots must not cost one timeout each.
func TestRestoreWikiPageStopsDerivingAfterTheFirstFailure(t *testing.T) {
	var asked int
	withPageEmbedder(t, func(context.Context, string, string) (componentpkg.Embedder, string, error) {
		asked++
		return nil, "", errors.New("model provider down")
	})

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}
	derivation := &WikiPageVectorDerivation{}
	identity := WikiPageIdentity{PageType: "entity", Slug: "alpha"}
	snapshot := map[string]interface{}{"content_with_weight": "# Alpha at v3"}

	for page := 0; page < 3; page++ {
		fields, err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", identity, "page-1", snapshot, derivation)
		if err != nil {
			t.Fatalf("restore %d returned error: %v", page, err)
		}
		if got := fields["content_with_weight"]; got != "# Alpha at v3" {
			t.Fatalf("restore %d content_with_weight = %v, want the snapshot body", page, got)
		}
	}
	if asked != 1 {
		t.Fatalf("resolver asked %d times, want 1: a failed provider is paid once per restore", asked)
	}
}

// TestRestoreWikiPageStopsAskingWhenTheDatasetHasNoModel covers the other answer
// that cannot change mid-restore: a dataset with no embedding model is looked up
// once instead of once per page.
func TestRestoreWikiPageStopsAskingWhenTheDatasetHasNoModel(t *testing.T) {
	var asked int
	withPageEmbedder(t, func(context.Context, string, string) (componentpkg.Embedder, string, error) {
		asked++
		return nil, "", nil
	})

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}
	derivation := &WikiPageVectorDerivation{}
	identity := WikiPageIdentity{PageType: "entity", Slug: "alpha"}
	snapshot := map[string]interface{}{"content_with_weight": "# Alpha at v3"}

	for page := 0; page < 2; page++ {
		if _, err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", identity, "page-1", snapshot, derivation); err != nil {
			t.Fatalf("restore %d returned error: %v", page, err)
		}
	}
	if asked != 1 {
		t.Fatalf("resolver asked %d times, want 1: the dataset's model does not appear mid-restore", asked)
	}
}

// TestRestoreWikiPageWithoutVectorOrModelStillRestoresTheBody pins the dataset that
// has no embedding model: there is nothing to derive from, and that is not an error.
func TestRestoreWikiPageWithoutVectorOrModelStillRestoresTheBody(t *testing.T) {
	withPageEmbedder(t, func(context.Context, string, string) (componentpkg.Embedder, string, error) {
		return nil, "", nil
	})

	docEngine := &wikiPageWriteEngine{}
	svc := &DatasetArtifactService{docEngine: docEngine}

	snapshot := map[string]interface{}{"content_with_weight": "# Alpha at v3"}
	fields, err := svc.RestoreWikiPage(t.Context(), "tenant-1", "kb-1", WikiPageIdentity{PageType: "entity", Slug: "alpha"}, "page-1", snapshot, nil)
	if err != nil {
		t.Fatalf("RestoreWikiPage returned error: %v", err)
	}
	if got := docEngine.updated["content_with_weight"]; got != "# Alpha at v3" {
		t.Fatalf("content_with_weight = %v, want the snapshot body", got)
	}
	for key := range fields {
		if _, ok := common.VectorColumnDim(key); ok {
			t.Fatalf("fields = %v, want no vector column for a dataset with no model", fields)
		}
	}
}

// TestNormalizeWikiPageSnapshotKeepsTheRestorableFields pins what a version records
// after a restore: the page's own fields and its vector column. The row the restore
// wrote also carries the engine's bookkeeping - the row id, doc_id, kb_id, type_kwd
// and the availability flag - and recording it would make a snapshot's shape depend
// on which path wrote it, with an id naming the row of the moment a page was
// rebuilt.
func TestNormalizeWikiPageSnapshotKeepsTheRestorableFields(t *testing.T) {
	normalized := NormalizeWikiPageSnapshot(map[string]interface{}{
		"content_with_weight": "# Alpha",
		"title_kwd":           "Alpha",
		"compile_kwd":         "wiki",
		"q_3_vec":             []float64{1, 0, 0},
		"id":                  "row-1",
		"doc_id":              "kb-1",
		"kb_id":               "kb-1",
		"type_kwd":            "wiki_page",
		"available_int":       1,
	})
	for _, key := range []string{"id", "doc_id", "kb_id", "type_kwd", "available_int"} {
		if _, ok := normalized[key]; ok {
			t.Fatalf("normalized = %v, want %q dropped: it describes the engine row, not the page", normalized, key)
		}
	}
	if normalized["content_with_weight"] != "# Alpha" || normalized["title_kwd"] != "Alpha" || normalized["compile_kwd"] != "wiki" {
		t.Fatalf("normalized = %v, want the page fields kept", normalized)
	}
	vector, ok := normalized["q_3_vec"].([]float64)
	if !ok || !slices.Equal(vector, []float64{1, 0, 0}) {
		t.Fatalf("normalized q_3_vec = %v (%T), want the vector kept", normalized["q_3_vec"], normalized["q_3_vec"])
	}
}

// TestNormalizeWikiPageSnapshotOfNothingRestorableIsNil pins the fallback: a row with
// no page field in it leaves the caller's snapshot alone rather than replacing it
// with an empty one.
func TestNormalizeWikiPageSnapshotOfNothingRestorableIsNil(t *testing.T) {
	if got := NormalizeWikiPageSnapshot(map[string]interface{}{"id": "row-1", "available_int": 1}); got != nil {
		t.Fatalf("normalized = %v, want nil", got)
	}
}

// TestRestoreWikiPageDropsAVectorWhoseDimensionDisagrees pins the malformed case: a
// column named q_3_vec holding four numbers would be written to a column the engine
// compares against three-element vectors, so it is dropped rather than copied.
func TestRestoreWikiPageDropsAVectorWhoseDimensionDisagrees(t *testing.T) {
	fields := wikiPageRestoreFields(
		WikiPageIdentity{PageType: "entity", Slug: "alpha"},
		map[string]interface{}{
			"content_with_weight": "# Alpha",
			"q_3_vec":             []interface{}{1.0, 0.0, 0.0, 0.0},
		},
	)
	if _, ok := fields["q_3_vec"]; ok {
		t.Fatalf("fields = %v, want the mismatched vector dropped", fields)
	}
}
