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
	"time"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func TestMergeWikiProductsBySlugKeepsSingleDocumentPageContent(t *testing.T) {
	page := kccommon.Product{
		ID:      "doc-page-1",
		DocID:   "doc-1",
		Variant: kccommon.VariantWiki,
		Content: "# Original\n\nDocument-level Wiki content.",
		Meta: map[string]any{
			"kind":      "page",
			"page_type": "entity",
			"slug":      "entity/alpha",
			"title":     "Alpha",
		},
	}

	consumer := &Consumer{}
	merged, err := consumer.mergeWikiProductsBySlug(t.Context(), "tenant-1", "kb-1", []kccommon.Product{page})
	if err != nil {
		t.Fatalf("mergeWikiProductsBySlug failed: %v", err)
	}
	if len(merged) != 1 {
		t.Fatalf("merged pages = %d, want 1", len(merged))
	}
	if merged[0].Content != page.Content {
		t.Fatalf("single-source content changed: got %q, want %q", merged[0].Content, page.Content)
	}
	if merged[0].DocID != "kb-1" || !merged[0].Merged {
		t.Fatalf("dataset page identity not applied: doc_id=%q merged=%t", merged[0].DocID, merged[0].Merged)
	}
}

// A bare slug and its "<page_type>/<slug>" form name the same stored wiki
// page: mergedChunkMap writes slug_kwd in the prefixed form, so the merge key
// and the dataset-level id must canonicalize the same way. Otherwise one page
// yields two rows that share slug_kwd but carry different ids, and a
// slug-filtered read returns whichever row the engine orders first.
func TestWikiPageIdentityNormalizesBareSlug(t *testing.T) {
	bare := kccommon.Product{
		Variant: kccommon.VariantWiki,
		Content: "body",
		Meta: map[string]any{
			"kind": "page", "page_type": "entity", "slug": "alpha", "title": "Alpha",
		},
	}
	full := kccommon.Product{
		Variant: kccommon.VariantWiki,
		Content: "body",
		Meta: map[string]any{
			"kind": "page", "page_type": "entity", "slug": "entity/alpha", "title": "Alpha",
		},
	}
	if got, want := canonicalKey(bare), canonicalKey(full); got != want {
		t.Fatalf("canonicalKey(bare) = %q, canonicalKey(full) = %q; want equal", got, want)
	}
	if got, want := canonicalKey(bare), "entity/alpha"; got != want {
		t.Fatalf("canonicalKey(bare) = %q, want %q", got, want)
	}
	if got, want := datasetLevelID("tenant-1", "kb-1", bare), datasetLevelID("tenant-1", "kb-1", full); got != want {
		t.Fatalf("datasetLevelID(bare) = %q, datasetLevelID(full) = %q; want equal", got, want)
	}
	if got, want := wikiPageMergeKey(bare), wikiPageMergeKey(full); got != want {
		t.Fatalf("wikiPageMergeKey(bare) = %q, wikiPageMergeKey(full) = %q; want equal", got, want)
	}
	row := mergedChunkMap("tenant-1", "kb-1", "run-1", "hash-1", time.Unix(0, 0), bare)
	if got, want := kccommon.MetaString(row, "slug_kwd"), "entity/alpha"; got != want {
		t.Fatalf("slug_kwd = %q, want %q", got, want)
	}
}

// A row stored before the namespace fix keeps page_type_kwd=topic with
// slug_kwd="entity/alpha". Its merge key now normalizes to the topic page's
// key while its id predates the fix, so it is superseded: deleted only after
// the replacement is written.
func TestWikiPageCleanupSupersedesLegacyForeignPrefixRow(t *testing.T) {
	current := kccommon.Product{
		Variant: kccommon.VariantWiki,
		Content: "topic body",
		Meta: map[string]any{
			"kind": "page", "page_type": "topic", "slug": "entity/alpha", "title": "Alpha",
		},
	}
	legacy := kccommon.Product{
		ID:      "legacy-topic-id",
		Variant: kccommon.VariantWiki,
		Content: "topic body",
		Meta: map[string]any{
			"kind": "page", "page_type": "topic", "slug": "entity/alpha", "title": "Alpha",
		},
	}
	missing, superseded, _ := wikiPageRowIDsToDelete("tenant-1", "kb-1", nil, []kccommon.Product{current}, []kccommon.Product{legacy})
	if len(missing) != 0 {
		t.Fatalf("missing = %v, want none", missing)
	}
	if len(superseded) != 1 || superseded[0] != "legacy-topic-id" {
		t.Fatalf("superseded = %v, want [legacy-topic-id]", superseded)
	}
}

func TestWikiPageStorageSlugKeepsPrefixedSlugs(t *testing.T) {
	for _, tc := range []struct {
		pageType, slug, want string
	}{
		{"entity", "entity/person/alpha", "entity/person/alpha"},
		{"topic", "topic/history", "topic/history"},
		{"entity", " alpha ", "entity/alpha"},
		{"", "alpha", "alpha"},
		{"entity", "", ""},
		// A prefix naming another page type is part of the slug, not this
		// page's identity: it stays inside the page's own namespace.
		{"topic", "entity/alpha", "topic/entity/alpha"},
		{"entity", "topic/history", "entity/topic/history"},
	} {
		if got := kccommon.WikiPageStorageSlug(tc.pageType, tc.slug); got != tc.want {
			t.Errorf("WikiPageStorageSlug(%q, %q) = %q, want %q", tc.pageType, tc.slug, got, tc.want)
		}
	}
}

// A topic page planned with an entity slug must not take the entity page's
// dataset-level id: the later WriteMerged upsert would replace that page
// without an error.
func TestWikiPageIdentitySeparatesForeignTypePrefix(t *testing.T) {
	topic := kccommon.Product{
		Variant: kccommon.VariantWiki,
		Content: "topic body",
		Meta: map[string]any{
			"kind": "page", "page_type": "topic", "slug": "entity/alpha", "title": "Alpha",
		},
	}
	entity := kccommon.Product{
		Variant: kccommon.VariantWiki,
		Content: "entity body",
		Meta: map[string]any{
			"kind": "page", "page_type": "entity", "slug": "alpha", "title": "Alpha",
		},
	}
	if got, other := canonicalKey(topic), canonicalKey(entity); got == other {
		t.Fatalf("canonicalKey(topic) = canonicalKey(entity) = %q; want distinct", got)
	}
	if got, other := datasetLevelID("tenant-1", "kb-1", topic), datasetLevelID("tenant-1", "kb-1", entity); got == other {
		t.Fatalf("datasetLevelID(topic) = datasetLevelID(entity) = %q; want distinct", got)
	}
	if got, other := wikiPageMergeKey(topic), wikiPageMergeKey(entity); got == other {
		t.Fatalf("wikiPageMergeKey(topic) = wikiPageMergeKey(entity) = %q; want distinct", got)
	}
	row := mergedChunkMap("tenant-1", "kb-1", "run-1", "hash-1", time.Unix(0, 0), topic)
	if got, want := kccommon.MetaString(row, "slug_kwd"), "topic/entity/alpha"; got != want {
		t.Fatalf("slug_kwd = %q, want %q", got, want)
	}
}

// Sections and non-wiki products are not dataset-level pages; their identity
// must keep the raw slug so existing merged-row ids do not move.
func TestWikiPageIdentityLeavesNonPageProductsAlone(t *testing.T) {
	section := kccommon.Product{Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "section", "page_type": "entity", "slug": "body",
	}}
	if got := canonicalKey(section); got != "body" {
		t.Fatalf("canonicalKey(section) = %q, want raw section slug", got)
	}
}

// A bare-slug build keyed the dataset-level id on the raw slug while already
// storing "<page_type>/<slug>" in slug_kwd. Once the rewritten page lands under
// the normalized id, that old row has to go with it; otherwise both rows stay
// under one slug_kwd and a slug-filtered read can return either. The old row is
// reported separately so the caller removes it only after WriteMerged succeeds.
func TestWikiPageRowIDsToDeleteRemovesPreNormalizationRow(t *testing.T) {
	bare := kccommon.Product{Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "alpha",
	}}
	legacyID := hashStr("tenant-1\x00kb-1\x00" + string(kccommon.VariantWiki) + "\x00alpha")
	currentID := datasetLevelID("tenant-1", "kb-1", bare)
	if legacyID == currentID {
		t.Fatalf("legacy and normalized ids coincide: %q", legacyID)
	}
	legacyRow := kccommon.Product{ID: legacyID, DocID: "kb-1", Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "entity/alpha",
	}}
	currentRow := kccommon.Product{ID: currentID, DocID: "kb-1", Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "entity/alpha",
	}}
	affected := map[string]struct{}{wikiPageMergeKey(bare): {}}

	missing, superseded, _ := wikiPageRowIDsToDelete("tenant-1", "kb-1", affected, []kccommon.Product{bare}, []kccommon.Product{legacyRow, currentRow})
	if len(missing) != 0 {
		t.Fatalf("missing ids = %v, want none", missing)
	}
	if len(superseded) != 1 || superseded[0] != legacyID {
		t.Fatalf("superseded ids = %v, want [%s]", superseded, legacyID)
	}
	missing, superseded, _ = wikiPageRowIDsToDelete("tenant-1", "kb-1", affected, []kccommon.Product{bare}, []kccommon.Product{currentRow})
	if len(missing) != 0 || len(superseded) != 0 {
		t.Fatalf("up-to-date row reported stale: missing=%v superseded=%v", missing, superseded)
	}

	// A page outside this batch must not be touched just because its snapshot
	// was loaded for the merge.
	other := kccommon.Product{ID: "other-row", Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "entity/beta",
	}}
	missing, superseded, _ = wikiPageRowIDsToDelete("tenant-1", "kb-1", affected, []kccommon.Product{bare}, []kccommon.Product{other})
	if len(missing) != 0 || len(superseded) != 0 {
		t.Fatalf("out-of-batch page reported stale: missing=%v superseded=%v", missing, superseded)
	}

	// A page whose contribution was dropped still reports its row for immediate
	// deletion.
	dropped := map[string]struct{}{wikiPageMergeKey(other): {}}
	missing, superseded, _ = wikiPageRowIDsToDelete("tenant-1", "kb-1", dropped, nil, []kccommon.Product{other})
	if len(missing) != 1 || missing[0] != "other-row" || len(superseded) != 0 {
		t.Fatalf("dropped page ids: missing=%v superseded=%v, want [other-row] and none", missing, superseded)
	}
}

// A superseded row keeps the page's identity and slug, so its replacement owns
// that slug and the links pointing at the page stay valid. Only rows that really
// vanish may feed the link cleanup; unlinking a superseded slug would strip live
// references to the page that is still there.
func TestWikiPageRowIDsToDeleteKeepsLinksOfSupersededPages(t *testing.T) {
	current := kccommon.Product{Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "alpha",
	}}
	legacy := current
	legacy.ID = "legacy-bare-slug-row"
	affected := map[string]struct{}{wikiPageMergeKey(current): {}}

	missing, superseded, gone := wikiPageRowIDsToDelete("tenant-1", "kb-1", affected,
		[]kccommon.Product{current}, []kccommon.Product{legacy})
	if len(missing) != 0 || len(gone) != 0 {
		t.Fatalf("superseded row fed the link cleanup: missing=%v gone=%v", missing, gone)
	}
	if len(superseded) != 1 || superseded[0] != "legacy-bare-slug-row" {
		t.Fatalf("superseded = %v, want [legacy-bare-slug-row]", superseded)
	}
}

// The locked pass deletes the vanished row and strips the links that pointed at
// it. On a retry the row is already gone, so the affected key alone has to supply
// the identity: skipping the pass there would leave the dangling links behind
// forever, because the next compile no longer lists the page as affected.
func TestDeleteMissingScopedWikiPagesUnlinksTheVanishedPage(t *testing.T) {
	page := kccommon.Product{Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "alpha",
	}}
	row := page
	row.ID = "row-id"
	affected := map[string]struct{}{wikiPageMergeKey(page): {}}

	w := &recordingWikiWriter{fakeWriter: &fakeWriter{}}
	c := &Consumer{scheduler: NewFakeScheduler(), reader: wikiPageReaderStub{&fakeReader{}}, writer: w}
	if _, _, err := c.deleteMissingScopedWikiPages(t.Context(), "tenant-1", "kb-1", "", affected, nil,
		[]kccommon.Product{row}); err != nil {
		t.Fatalf("delete the vanished page: %v", err)
	}
	if len(w.deletedIDs) != 1 || w.deletedIDs[0] != "row-id" {
		t.Fatalf("deleted ids = %v, want [row-id]", w.deletedIDs)
	}
	if len(w.unlinkedSlugs) != 1 || w.unlinkedSlugs[0] != "entity/alpha" {
		t.Fatalf("unlinked slugs = %v, want [entity/alpha]", w.unlinkedSlugs)
	}

	w = &recordingWikiWriter{fakeWriter: &fakeWriter{}}
	c = &Consumer{scheduler: NewFakeScheduler(), reader: wikiPageReaderStub{&fakeReader{}}, writer: w}
	if _, _, err := c.deleteMissingScopedWikiPages(t.Context(), "tenant-1", "kb-1", "", affected, nil, nil); err != nil {
		t.Fatalf("retry the vanished page cleanup: %v", err)
	}
	if len(w.deletedIDs) != 0 {
		t.Fatalf("retry deleted ids = %v, want none", w.deletedIDs)
	}
	if len(w.unlinkedSlugs) != 1 || w.unlinkedSlugs[0] != "entity/alpha" {
		t.Fatalf("retry unlinked slugs = %v, want [entity/alpha]", w.unlinkedSlugs)
	}
}

// recordingWikiWriter adds the two Wiki cleanup capabilities fakeWriter omits and
// records what the merge step asked for.
type recordingWikiWriter struct {
	*fakeWriter
	deletedIDs    []string
	unlinkedSlugs []string
}

// wikiPageReaderStub adds the reader capability the scoped cleanup requires; the
// snapshot it would load is passed to the merge step directly by each test.
type wikiPageReaderStub struct {
	*fakeReader
}

func (wikiPageReaderStub) LoadMergedWikiPages(context.Context, string, string) ([]kccommon.Product, error) {
	return nil, nil
}

func (w *recordingWikiWriter) DeleteMergedWikiPages(_ context.Context, _, _ string, ids []string) error {
	w.deletedIDs = append(w.deletedIDs, ids...)
	return nil
}

func (w *recordingWikiWriter) removeMergedWikiLinksToPages(_ context.Context, _, _ string, pages []kccommon.Product) error {
	for _, page := range pages {
		w.unlinkedSlugs = append(w.unlinkedSlugs, kccommon.MetaString(page.Meta, "slug"))
	}
	return nil
}

func TestSelectMergedWikiTopicPathUsesSourceSupport(t *testing.T) {
	products := []kccommon.Product{
		{DocID: "doc-1", Meta: map[string]any{
			"topic": "三国演义/人物/蜀汉人物", "source_doc_ids": []string{"doc-1"}, "source_chunk_ids": []string{"c1"},
		}},
		{DocID: "doc-2", Meta: map[string]any{
			"topic": "三国演义 / 人物 / 蜀汉人物", "source_doc_ids": []string{"doc-2"}, "source_chunk_ids": []string{"c2"},
		}},
		{DocID: "doc-3", Meta: map[string]any{
			"topic": "文学/人物", "source_doc_ids": []string{"doc-3"}, "source_chunk_ids": []string{"c3", "c4", "c5"},
		}},
	}
	if got := selectMergedWikiTopicPath(products); got != "三国演义/人物/蜀汉人物" {
		t.Fatalf("selected topic = %q, want path supported by two documents", got)
	}
}

// A batch that scopes a Wiki page must not treat an empty deletion set as
// "nothing to do": a reader without LoadMergedWikiPages produces that empty
// set, so the stale row would survive unnoticed. The error must depend on the
// batch scope, not on the snapshot the reader returned. A non-Wiki batch has
// no scoped pages, so a partial reader stays fine.
func TestDeleteMissingScopedWikiPagesChecksReaderCapabilityByScope(t *testing.T) {
	page := kccommon.Product{Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "alpha",
	}}
	scoped := map[string]struct{}{wikiPageMergeKey(page): {}}

	c := &Consumer{reader: &fakeReader{}, writer: &fakeWriter{}}
	_, _, err := c.deleteMissingScopedWikiPages(t.Context(), "tenant-1", "kb-1", "token", scoped, []kccommon.Product{page}, nil)
	if err == nil {
		t.Fatalf("scoped batch with a partial reader reported success")
	}

	if _, _, err := c.deleteMissingScopedWikiPages(t.Context(), "tenant-1", "kb-1", "token", nil, nil, nil); err != nil {
		t.Fatalf("non-Wiki batch must not require cleanup support: %v", err)
	}
}

func TestDeleteMissingScopedWikiPagesRequiresDeletionForSupersededRows(t *testing.T) {
	page := kccommon.Product{Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "alpha",
	}}
	page.ID = datasetLevelID("tenant-1", "kb-1", page)
	legacy := page
	legacy.ID = "legacy-bare-slug-row"

	// The superseded delete runs only after WriteMerged, so a writer without
	// deletion support must be refused before anything is written, not after
	// the replacement has already been stored.
	c := &Consumer{reader: &fakeReader{}, writer: &fakeWriter{}}
	missing, superseded, err := c.deleteMissingScopedWikiPages(t.Context(), "tenant-1", "kb-1", "token", nil,
		[]kccommon.Product{page}, []kccommon.Product{legacy})
	if err == nil {
		t.Fatalf("superseded-only cleanup with a partial writer reported success")
	}
	if len(missing) != 0 || len(superseded) != 0 {
		t.Fatalf("failed cleanup returned ids: missing=%v superseded=%v", missing, superseded)
	}

	// Nothing to delete keeps accepting a partial writer.
	if _, _, err := c.deleteMissingScopedWikiPages(t.Context(), "tenant-1", "kb-1", "token", nil,
		[]kccommon.Product{page}, []kccommon.Product{page}); err != nil {
		t.Fatalf("cleanup without deletions must not require deletion support: %v", err)
	}
}

// The post-write cleanup deletes by id, so an id the same batch just wrote must
// survive it: a topic page stored as `entity/alpha` is superseded by its
// normalized id, and its old row id is exactly the id the entity page now owns.
func TestCleanupPageIDsKeepsWhatTheBatchJustWrote(t *testing.T) {
	entity := kccommon.Product{Variant: kccommon.VariantWiki, Meta: map[string]any{
		"kind": "page", "page_type": "entity", "slug": "alpha",
	}}
	entityID := datasetLevelID("tenant-1", "kb-1", entity)
	otherStale := "stale-row-id"

	cleanup := cleanupPageIDs("tenant-1", "kb-1",
		[]string{otherStale}, []string{entityID}, []kccommon.Product{entity})
	if len(cleanup) != 1 || cleanup[0] != otherStale {
		t.Fatalf("cleanup ids = %v, want only the id the batch did not write", cleanup)
	}

	// Without a written page carrying that id, the superseded row is still
	// removed: the filter only protects what this batch stored.
	cleanup = cleanupPageIDs("tenant-1", "kb-1", nil, []string{entityID}, nil)
	if len(cleanup) != 1 || cleanup[0] != entityID {
		t.Fatalf("cleanup ids = %v, want the superseded row removed", cleanup)
	}
}
