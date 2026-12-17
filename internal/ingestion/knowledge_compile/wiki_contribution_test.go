package knowledge_compile

import (
	"context"
	"errors"
	"slices"
	"strings"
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

func TestProcessBatchStripsWikiSourcesBeforeStructureFailure(t *testing.T) {
	// The engine can update Wiki pages but cannot rebuild a structure graph.
	eng := &stripEngine{fakeEngine: &fakeEngine{engineType: "unsupported"}, rows: []map[string]any{{
		"id": "page", "scope_kwd": "dataset", "available_int": 1,
		"compile_kwd": "wiki", "type_kwd": "wiki_page",
		"source_doc_ids": []string{"deleted", "disabled", "active"},
	}}}
	consumer := NewConsumer(NewFakeScheduler(), WithReader(&fakeReader{}), WithWriter(engineWriter{eng: eng}),
		withWikiContributionStore(&memoryWikiContributionStore{items: map[string]wikiDocumentContribution{}}))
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
