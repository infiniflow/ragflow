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
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/service/nav"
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

func TestProcessBatchRetractionWithoutWikiContributionSkipsMerge(t *testing.T) {
	store := &memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}
	previousNav := nav.GetNavService()
	nav.SetNavService(&recordingNavService{})
	t.Cleanup(func() { nav.SetNavService(previousNav) })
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

type hookNavService struct {
	recordingNavService
	onRemoveDoc func(ctx context.Context, tenantID, kbID, docID string) error
}

func (h *hookNavService) RemoveDoc(ctx context.Context, tenantID, kbID, docID string) error {
	if err := h.recordingNavService.RemoveDoc(ctx, tenantID, kbID, docID); err != nil {
		return err
	}
	if h.onRemoveDoc != nil {
		return h.onRemoveDoc(ctx, tenantID, kbID, docID)
	}
	return nil
}

type hookWriter struct {
	fakeWriter
	onProjectWikiGraph func(ctx context.Context, tenant, kb string) error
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
	t.Run("full_merge", func(t *testing.T) {
		prevNav := nav.GetNavService()
		nav.SetNavService(&recordingNavService{})
		t.Cleanup(func() { nav.SetNavService(prevNav) })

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
		prevNav := nav.GetNavService()
		nav.SetNavService(&hookNavService{
			onRemoveDoc: func(ctx context.Context, tenant, kb, _ string) error {
				if err := sched.CancelInflight(ctx, kb, ""); err != nil {
					return err
				}
				return store.Put(ctx, tenant, kb, fresh)
			},
		})
		t.Cleanup(func() { nav.SetNavService(prevNav) })

		consumer := newLeaseTestConsumer(sched, nil, &fakeReader{}, nil, store)
		if err := consumer.processBatch(t.Context(), "tenant-1", "kb-1", cr.Token, cr.Entries, []string{kccommon.TaskTypeWiki}); !errors.Is(err, errClaimSuperseded) {
			t.Fatalf("processBatch err = %v, want errClaimSuperseded", err)
		}
		if _, exists, err := store.Get(t.Context(), "tenant-1", "kb-1", "doc-1"); err != nil || !exists {
			t.Fatalf("superseded retraction batch deleted fresh wiki contributions: exists=%v err=%v", exists, err)
		}
	})
}
