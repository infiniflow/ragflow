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

package knowledge_compile

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/testutil/tokenizertest"
)

func wikiContributionTestProduct(slug, content string, chunkIDs ...string) kccommon.Product {
	return kccommon.Product{
		ID:      "doc-page-" + slug,
		DocID:   "doc-1",
		Variant: kccommon.VariantWiki,
		Content: content,
		Meta: map[string]any{
			"kind":             "page",
			"page_type":        "entity",
			"slug":             slug,
			"title":            slug,
			"source_doc_ids":   []string{"doc-1"},
			"source_chunk_ids": chunkIDs,
		},
	}
}

func TestDiffWikiDocumentContributionIgnoresUnchangedPages(t *testing.T) {
	product := wikiContributionTestProduct("cao-cao", "same content", "chunk-1")
	previous := buildWikiDocumentContribution("doc-1", []kccommon.Product{product})
	current := buildWikiDocumentContribution("doc-1", []kccommon.Product{product})
	keys, slugs := diffWikiDocumentContribution(previous, current)
	if len(keys) != 0 || len(slugs) != 0 {
		t.Fatalf("unchanged contribution produced diff: keys=%v slugs=%v", keys, slugs)
	}
}

func TestDiffWikiDocumentContributionIncludesChangedAndRemovedPages(t *testing.T) {
	previous := buildWikiDocumentContribution("doc-1", []kccommon.Product{
		wikiContributionTestProduct("cao-cao", "old content", "chunk-1"),
		wikiContributionTestProduct("liu-bei", "removed content", "chunk-2"),
	})
	current := buildWikiDocumentContribution("doc-1", []kccommon.Product{
		wikiContributionTestProduct("cao-cao", "new content", "chunk-3"),
	})
	keys, slugs := diffWikiDocumentContribution(previous, current)
	for _, key := range []string{"entity\x00cao-cao", "entity\x00liu-bei"} {
		if _, ok := keys[key]; !ok {
			t.Fatalf("affected key %q missing from %v", key, keys)
		}
	}
	for _, slug := range []string{"cao-cao", "liu-bei"} {
		if _, ok := slugs[slug]; !ok {
			t.Fatalf("affected slug %q missing from %v", slug, slugs)
		}
	}
}

func TestDiffWikiDocumentContributionTreatsDisabledDocumentAsRetraction(t *testing.T) {
	previous := buildWikiDocumentContribution("doc-1", []kccommon.Product{
		wikiContributionTestProduct("cao-cao", "content", "chunk-1"),
	})
	current := wikiDocumentContribution{DocumentID: "doc-1"}
	keys, _ := diffWikiDocumentContribution(previous, current)
	if _, ok := keys["entity\x00cao-cao"]; !ok {
		t.Fatalf("disabled document did not retract its page: %v", keys)
	}
}

func TestProcessBatchStripsWikiSourcesBeforeStructureFailure(t *testing.T) {
	installRecordingNav(t)
	// The engine can update Wiki pages but cannot rebuild a structure graph.
	eng := &stripEngine{fakeEngine: &fakeEngine{engineType: "unsupported"}, rows: []map[string]any{{
		"id": "page", "scope_kwd": "dataset", "available_int": 1,
		"compile_kwd": "wiki", "type_kwd": "wiki_page",
		"source_doc_ids": []string{"deleted", "disabled", "active"},
	}}}
	consumer := newStructureTestConsumer(eng, nil)
	events := []BacklogEntry{
		{DocID: "disabled", EventType: string(EventTypeDisabled), Variants: []string{"wiki", "structure"}},
		{DocID: "deleted", EventType: string(EventTypeDeleted), Variants: []string{"wiki", "structure"}},
	}
	if err := consumer.processBatch(t.Context(), "tenant", "kb", "stale", events[:1], nil); !errors.Is(err, errClaimSuperseded) || len(eng.updated) != 0 {
		t.Fatalf("superseded claim: err = %v, updates = %v", err, eng.updated)
	}
	err := consumer.processBatch(t.Context(), "tenant", "kb", "", events, nil)
	if err == nil || !strings.Contains(err.Error(), "dataset structure graph unsupported") {
		t.Fatalf("expected a structure error for retry, got %v", err)
	}
	if len(eng.updated) != 1 || !slices.Equal(firstStringSlice(eng.updated[0]["source_doc_ids"]), []string{"active"}) {
		t.Fatalf("expected only the active Wiki source to survive, got %v", eng.updated)
	}
}

func TestProcessBatchRetractionWithoutWikiContributionSkipsMerge(t *testing.T) {
	store := &memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}
	installRecordingNav(t)
	fw := &fakeWriter{}
	factoryCalled := false
	consumer := NewConsumer(NewFakeScheduler(),
		WithReader(&fakeReader{}),
		WithWriter(fw),
		withWikiContributionStore(store),
		WithDeduperFactory(func(context.Context, string) (Deduper, error) {
			factoryCalled = true
			return nil, nil
		}),
	)
	if err := consumer.processBatch(context.Background(), "tenant-1", "kb-1", "", []BacklogEntry{{
		DocID: "doc-1", EventType: string(EventTypeDisabled), Variants: []string{"wiki"},
	}}, []string{kccommon.TaskTypeWiki}); err != nil {
		t.Fatalf("processBatch failed: %v", err)
	}
	if factoryCalled {
		t.Fatal("retraction-only Wiki event initialized the dataset merge path")
	}
	if fw.writeMergedCalls != 0 {
		t.Fatalf("retraction-only Wiki event wrote %d merged product batches", fw.writeMergedCalls)
	}
	if fw.projectWikiGraphCalls != 0 {
		t.Fatalf("retraction without a Wiki contribution projected graph %d times, want 0", fw.projectWikiGraphCalls)
	}
}

func TestProcessBatchSkipsUnchangedWikiOnlyEvent(t *testing.T) {
	product := wikiContributionTestProduct("cao-cao", "same content", "chunk-1")
	store := &memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}
	if err := store.Put(t.Context(), "tenant-1", "kb-1", buildWikiDocumentContribution("doc-1", []kccommon.Product{product})); err != nil {
		t.Fatalf("seed contribution: %v", err)
	}
	factoryCalled := false
	consumer := NewConsumer(NewFakeScheduler(),
		WithReader(&fakeReader{products: []kccommon.Product{product}}),
		withWikiContributionStore(store),
		WithDeduperFactory(func(context.Context, string) (Deduper, error) {
			factoryCalled = true
			return nil, nil
		}),
	)
	if err := consumer.processBatch(context.Background(), "tenant-1", "kb-1", "token-1", []BacklogEntry{{
		DocID: "doc-1", EventType: string(EventTypeCompleted), Variants: []string{"wiki"},
	}}, []string{kccommon.TaskTypeWiki}); err != nil {
		t.Fatalf("processBatch failed: %v", err)
	}
	if factoryCalled {
		t.Fatal("unchanged Wiki-only event initialized the dataset merge path")
	}
}

type hookWriter struct {
	fakeWriter
	onMergeStructure   func(ctx context.Context, tenant, kb string) error
	onProjectWikiGraph func(ctx context.Context, tenant, kb string) error
}

func (w *hookWriter) MergeStructure(ctx context.Context, tenant, kb string, products []kccommon.Product, replaced map[string][]string) error {
	if err := w.fakeWriter.MergeStructure(ctx, tenant, kb, products, replaced); err != nil {
		return err
	}
	if w.onMergeStructure != nil {
		return w.onMergeStructure(ctx, tenant, kb)
	}
	return nil
}

func (w *hookWriter) DeleteMergedWikiPages(context.Context, string, string, []string) error {
	return nil
}

func (w *hookWriter) ProjectWikiGraph(ctx context.Context, tenant, kb string) error {
	if err := w.fakeWriter.ProjectWikiGraph(ctx, tenant, kb); err != nil {
		return err
	}
	if w.onProjectWikiGraph != nil {
		return w.onProjectWikiGraph(ctx, tenant, kb)
	}
	return nil
}

func TestProcessBatchFencesWikiContributionCommit(t *testing.T) {
	installRecordingNav(t)
	t.Run("full_merge", func(t *testing.T) {
		sched := NewFakeScheduler()
		cr := mustClaimWikiDoc(t, sched, EventTypeCompleted)
		store := &memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}
		product := wikiContributionTestProduct("cao-cao", "fresh content", "chunk-1")
		writer := &hookWriter{
			onProjectWikiGraph: func(ctx context.Context, tenant, kb string) error {
				if err := sched.CancelInflight(ctx, kb, ""); err != nil {
					return err
				}
				return store.ClearDataset(ctx, tenant, kb)
			},
		}
		consumer := newLeaseTestConsumer(sched, nil, &blockingReader{fakeReader: fakeReader{products: []kccommon.Product{product}}}, writer, store)
		if err := consumer.processBatch(t.Context(), "tenant-1", "kb-1", cr.Token, cr.Entries, []string{kccommon.TaskTypeWiki}); !errors.Is(err, errClaimSuperseded) {
			t.Fatalf("processBatch err = %v, want errClaimSuperseded", err)
		}
		if got, exists, err := store.Get(t.Context(), "tenant-1", "kb-1", "doc-1"); err != nil || exists {
			t.Fatalf("superseded batch repopulated wiki contributions: exists=%v err=%v got=%+v", exists, err, got)
		}
	})

	t.Run("retraction_only", func(t *testing.T) {
		sched := NewFakeScheduler()
		cr := mustClaimWikiDoc(t, sched, EventTypeDeleted)
		store := &memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}
		fresh := buildWikiDocumentContribution("doc-1", []kccommon.Product{
			wikiContributionTestProduct("liu-bei", "new owner content", "chunk-new"),
		})
		// MergeStructure is the last locked write before the retraction-only commit.
		writer := &hookWriter{
			onMergeStructure: func(ctx context.Context, tenant, kb string) error {
				if err := sched.CancelInflight(ctx, kb, ""); err != nil {
					return err
				}
				return store.Put(ctx, tenant, kb, fresh)
			},
		}

		consumer := newLeaseTestConsumer(sched, nil, &fakeReader{}, writer, store)
		if err := consumer.processBatch(t.Context(), "tenant-1", "kb-1", cr.Token, cr.Entries, []string{kccommon.TaskTypeWiki}); !errors.Is(err, errClaimSuperseded) {
			t.Fatalf("processBatch err = %v, want errClaimSuperseded", err)
		}
		if _, exists, err := store.Get(t.Context(), "tenant-1", "kb-1", "doc-1"); err != nil || !exists {
			t.Fatalf("superseded retraction batch deleted fresh wiki contributions: exists=%v err=%v", exists, err)
		}
	})
}

type survivingWikiReader struct {
	engineReader
	page kccommon.Product
	err  error
}

func (r *survivingWikiReader) LoadDocumentWikiPagesBySlugs(context.Context, string, string, []string) ([]kccommon.Product, error) {
	return []kccommon.Product{r.page}, r.err
}

func TestProcessBatchRewritesSharedWikiAfterGraphReadFailure(t *testing.T) {
	installRecordingNav(t)
	tokenizertest.Init(t)
	ctx := t.Context()
	// The merged page is the only record of doc-1's contribution before retraction.
	store := &memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}
	live := wikiContributionTestProduct("entity/alpha", "surviving text", "kept")
	live.DocID = "doc-2"
	live.Meta["source_doc_ids"] = []string{"doc-2"}
	graphErr := errors.New("graph contributor read failed")
	wikiErr := errors.New("Wiki page read failed")
	eng := &structureStore{contributorErr: graphErr, fakeEngine: &fakeEngine{engineType: "elasticsearch", searchChunks: []map[string]any{
		{"id": "shared", "scope_kwd": "dataset", "type_kwd": "entity", "compile_kwd": "graph", "name_kwd": "a", "source_doc_ids": []string{"doc-1", "doc-2"}},
		{"id": datasetLevelID("tenant", "kb", live), "scope_kwd": "dataset", "type_kwd": "wiki_page", "compile_kwd": "wiki", "slug_kwd": "entity/alpha", "entity_type_kwd": "entity",
			"source_doc_ids": []string{"doc-1", "doc-2"}, "content_with_weight": "retired and surviving text"},
	}}}
	reader := &survivingWikiReader{engineReader: engineReader{eng: eng}, page: live, err: wikiErr}
	scheduler := NewFakeScheduler()
	consumer := NewConsumer(scheduler, WithReader(reader), WithWriter(engineWriter{eng: eng, pageVersionRecorder: silentPageHistory{}}),
		WithDeduperFactory(func(context.Context, string) (Deduper, error) { return NewNoopDeduper(), nil }),
		withWikiContributionStore(store))
	run := func() error {
		return consumer.processBatch(ctx, "tenant", "kb", "", []BacklogEntry{{DocID: "doc-1", EventType: string(EventTypeDisabled)}}, nil)
	}
	if err := run(); !errors.Is(err, graphErr) || !errors.Is(err, wikiErr) {
		t.Errorf("want both failures for retry, got %v", err)
	}
	previous, exists, err := store.Get(ctx, "tenant", "kb", "doc-1")
	if err != nil || !exists || len(previous.Pages) != 1 || previous.Pages[0].Slug != "entity/alpha" {
		t.Fatalf("missing recovered Wiki page for retry: %+v, err %v", previous, err)
	}
	reader.err = nil
	if err := run(); !errors.Is(err, graphErr) {
		t.Fatalf("want graph error for retry, got %v", err)
	}
	if row := scheduler.rows["kb"]; row.progress == 1 || row.currentPhase == "completed" {
		t.Fatal("claim reported completion while graph still needs retry")
	}
	assertSurvivingWikiPage(t, reader, store, live.Content)
	// Only the graph needs another attempt.
	eng.contributorErr = nil
	reader.err = wikiErr
	if err := run(); err != nil {
		t.Fatalf("graph retry: %v", err)
	}
}

func assertSurvivingWikiPage(t *testing.T, reader *survivingWikiReader, store *memoryWikiContributionStore, wantContent string) {
	t.Helper()
	ctx := t.Context()
	pages, err := reader.LoadMergedWikiPages(ctx, "tenant", "kb")
	if err != nil || len(pages) != 1 || pages[0].Content != wantContent ||
		!slices.Equal(kccommon.MetaStringSlice(pages[0].Meta, "source_doc_ids"), []string{"doc-2"}) ||
		!slices.Equal(kccommon.MetaStringSlice(pages[0].Meta, "source_chunk_ids"), []string{"kept"}) {
		t.Fatalf("expected only the surviving Wiki contribution, got %+v, err %v", pages, err)
	}
	if _, exists, err := store.Get(ctx, "tenant", "kb", "doc-1"); err != nil || exists {
		t.Fatalf("retracted Wiki contribution still present: exists=%v, err=%v", exists, err)
	}
}
