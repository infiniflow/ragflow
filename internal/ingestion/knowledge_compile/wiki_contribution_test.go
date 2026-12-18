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
	// The merge key carries the storage form of the slug ("<page_type>/<slug>"),
	// the same identity mergedChunkMap writes into slug_kwd.
	for _, key := range []string{"entity\x00entity/cao-cao", "entity\x00entity/liu-bei"} {
		if _, ok := keys[key]; !ok {
			t.Fatalf("affected key %q missing from %v", key, keys)
		}
	}
	// The slug request must use the same "<page_type>/<slug>" form the writer
	// stores in slug_kwd, or the reader misses the stored row of a page whose
	// contribution carries a bare slug.
	for _, slug := range []string{"entity/cao-cao", "entity/liu-bei"} {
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
	if _, ok := keys["entity\x00entity/cao-cao"]; !ok {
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

func TestDiffWikiDocumentContributionMigratesALegacyBareSlugKey(t *testing.T) {
	current := buildWikiDocumentContribution("doc-1", []kccommon.Product{wikiContributionTestProduct("cao-cao", "same content", "chunk-1")})
	legacy := wikiDocumentContribution{DocumentID: "doc-1", Pages: []wikiContributionPage{{
		Key:       "entity\x00cao-cao",
		Slug:      "cao-cao",
		PageType:  "entity",
		Signature: current.Pages[0].Signature,
	}}}
	keys, slugs := diffWikiDocumentContribution(legacy, current)
	// The stored row still answers to the bare-slug key while the next merge
	// writes "entity/cao-cao": the page has to be re-merged, so the normalized
	// key is affected work. The legacy key is not reported as vanished — its page
	// still exists, it only needs to be re-keyed.
	if _, ok := keys["entity\x00entity/cao-cao"]; !ok || len(keys) != 1 {
		t.Fatalf("a legacy bare-slug key did not schedule its own migration: keys=%v", keys)
	}
	if _, ok := keys["entity\x00cao-cao"]; ok {
		t.Fatalf("the legacy key was reported as vanished: keys=%v", keys)
	}
	if _, ok := slugs["entity/cao-cao"]; !ok || len(slugs) != 1 {
		t.Fatalf("a legacy bare-slug key did not carry its storage slug: slugs=%v", slugs)
	}
}

func TestDiffWikiDocumentContributionKeepsAnUnchangedCurrentKeyQuiet(t *testing.T) {
	// The migration above must not fire for a page already persisted under its
	// normalized identity: re-merging every unchanged page would rewrite the whole
	// dataset on each event.
	product := wikiContributionTestProduct("cao-cao", "same content", "chunk-1")
	previous := buildWikiDocumentContribution("doc-1", []kccommon.Product{product})
	current := buildWikiDocumentContribution("doc-1", []kccommon.Product{product})
	keys, slugs := diffWikiDocumentContribution(previous, current)
	if len(keys) != 0 || len(slugs) != 0 {
		t.Fatalf("an up-to-date key produced diff: keys=%v slugs=%v", keys, slugs)
	}
}

func TestDiffWikiDocumentContributionKeepsAnUnreadableLegacyKey(t *testing.T) {
	// Without a recorded page type the identity cannot be rebuilt, so the stored
	// key stays authoritative: hiding a real removal would leave the page in the
	// index after its contribution disappeared.
	previous := wikiDocumentContribution{DocumentID: "doc-1", Pages: []wikiContributionPage{{
		Key:       "entity\x00removed",
		Slug:      "removed",
		Signature: "old",
	}}}
	keys, _ := diffWikiDocumentContribution(previous, wikiDocumentContribution{DocumentID: "doc-1"})
	if _, ok := keys["entity\x00removed"]; !ok || len(keys) != 1 {
		t.Fatalf("a removal recorded under an unrebuilt key was not reported: keys=%v", keys)
	}
}
