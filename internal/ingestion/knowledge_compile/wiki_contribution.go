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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

const wikiContributionCompileKWD = "wiki_contribution_state"

type wikiContributionPage struct {
	Key       string `json:"key"`
	Slug      string `json:"slug"`
	PageType  string `json:"page_type"`
	Signature string `json:"signature"`
}

type wikiDocumentContribution struct {
	DocumentID string                 `json:"document_id"`
	Pages      []wikiContributionPage `json:"pages"`
}

type wikiContributionStore interface {
	Get(ctx context.Context, tenantID, datasetID, documentID string) (wikiDocumentContribution, bool, error)
	Put(ctx context.Context, tenantID, datasetID string, contribution wikiDocumentContribution) error
	Delete(ctx context.Context, tenantID, datasetID, documentID string) error
	ClearDataset(ctx context.Context, tenantID, datasetID string) error
}

// wikiContributionBatchStore is the optional batch write a store can offer. A
// restore rebuilds one baseline per document of the version, under the
// per-dataset lock, so a store that cannot batch pays a round trip per document.
type wikiContributionBatchStore interface {
	PutMany(ctx context.Context, tenantID, datasetID string, contributions []wikiDocumentContribution) error
}

type engineWikiContributionStore struct {
	engine engine.DocEngine
}

// newWikiContributionStore returns the engine-backed store. A nil engine is a
// wiring mistake: the store then fails fast on every access instead of
// silently degrading to an in-memory map, which would diff contributions
// against empty state and ack a batch that merged nothing.
func newWikiContributionStore(docEngine engine.DocEngine) wikiContributionStore {
	if docEngine == nil {
		return unconfiguredWikiContributionStore{}
	}
	return &engineWikiContributionStore{engine: docEngine}
}

// unconfiguredWikiContributionStore fails fast when the consumer was assembled
// without a doc engine (see WithDocEngine).
type unconfiguredWikiContributionStore struct{}

func (unconfiguredWikiContributionStore) Get(context.Context, string, string, string) (wikiDocumentContribution, bool, error) {
	return wikiDocumentContribution{}, false, errEngineNotConfigured
}

func (unconfiguredWikiContributionStore) Put(context.Context, string, string, wikiDocumentContribution) error {
	return errEngineNotConfigured
}

func (unconfiguredWikiContributionStore) Delete(context.Context, string, string, string) error {
	return errEngineNotConfigured
}

func (unconfiguredWikiContributionStore) ClearDataset(context.Context, string, string) error {
	return errEngineNotConfigured
}

func (s *engineWikiContributionStore) Get(ctx context.Context, tenantID, datasetID, documentID string) (wikiDocumentContribution, bool, error) {
	key := wikiContributionStateID(datasetID, documentID)
	result, err := s.engine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   []string{fmt.Sprintf("ragflow_%s", tenantID)},
		KbIDs:        []string{datasetID},
		Limit:        1,
		SelectFields: []string{"id", "compile_kwd", "type_kwd", "content_with_weight"},
		Filter: map[string]any{
			"id":            []string{key},
			"type_kwd":      wikiContributionCompileKWD,
			"available_int": 0,
		},
	})
	if err != nil {
		return wikiDocumentContribution{}, false, err
	}
	if result == nil || len(result.Chunks) == 0 {
		return wikiDocumentContribution{}, false, nil
	}
	var contribution wikiDocumentContribution
	if err := json.Unmarshal([]byte(mapStoreString(result.Chunks[0]["content_with_weight"])), &contribution); err != nil {
		return wikiDocumentContribution{}, false, fmt.Errorf("decode Wiki contribution for document %s: %w", documentID, err)
	}
	return contribution, true, nil
}

func (s *engineWikiContributionStore) Put(ctx context.Context, tenantID, datasetID string, contribution wikiDocumentContribution) error {
	row, err := wikiContributionRow(datasetID, contribution)
	if err != nil {
		return err
	}
	_, err = s.engine.InsertChunks(ctx, []map[string]any{row}, fmt.Sprintf("ragflow_%s", tenantID), datasetID, "")
	return err
}

// PutMany writes many baselines in batched engine calls. A restore rebuilds one
// per document of the version under the per-dataset lock, so a write per
// document would hold the lock for as many round trips as the dataset has
// documents.
func (s *engineWikiContributionStore) PutMany(ctx context.Context, tenantID, datasetID string, contributions []wikiDocumentContribution) error {
	if len(contributions) == 0 {
		return nil
	}
	const batchSize = 200
	rows := make([]map[string]any, 0, min(batchSize, len(contributions)))
	flush := func() error {
		if len(rows) == 0 {
			return nil
		}
		_, err := s.engine.InsertChunks(ctx, rows, fmt.Sprintf("ragflow_%s", tenantID), datasetID, "")
		rows = rows[:0]
		return err
	}
	for _, contribution := range contributions {
		row, err := wikiContributionRow(datasetID, contribution)
		if err != nil {
			return err
		}
		rows = append(rows, row)
		if len(rows) >= batchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

// wikiContributionRow is the engine row one baseline is stored as.
func wikiContributionRow(datasetID string, contribution wikiDocumentContribution) (map[string]any, error) {
	if contribution.DocumentID == "" {
		return nil, fmt.Errorf("save Wiki contribution: document_id is required")
	}
	payload, err := json.Marshal(contribution)
	if err != nil {
		return nil, fmt.Errorf("encode Wiki contribution: %w", err)
	}
	return map[string]any{
		"id":                  wikiContributionStateID(datasetID, contribution.DocumentID),
		"doc_id":              "wiki_contribution:" + contribution.DocumentID,
		"kb_id":               datasetID,
		"compile_kwd":         "wiki",
		"type_kwd":            wikiContributionCompileKWD,
		"scope_kwd":           "doc",
		"source_doc_ids":      []string{contribution.DocumentID},
		"content_with_weight": string(payload),
		"available_int":       0,
	}, nil
}

func (s *engineWikiContributionStore) Delete(ctx context.Context, tenantID, datasetID, documentID string) error {
	_, err := s.engine.DeleteChunks(ctx, map[string]any{
		"id":    []string{wikiContributionStateID(datasetID, documentID)},
		"kb_id": datasetID,
	}, fmt.Sprintf("ragflow_%s", tenantID), datasetID)
	return err
}

func (s *engineWikiContributionStore) ClearDataset(ctx context.Context, tenantID, datasetID string) error {
	_, err := s.engine.DeleteChunks(ctx, map[string]any{
		"kb_id":         datasetID,
		"type_kwd":      wikiContributionCompileKWD,
		"available_int": 0,
	}, fmt.Sprintf("ragflow_%s", tenantID), datasetID)
	return err
}

func wikiContributionStateID(datasetID, documentID string) string {
	sum := sha256.Sum256([]byte(datasetID + "\x00" + documentID + "\x00wiki-contribution"))
	return hex.EncodeToString(sum[:])
}

type memoryWikiContributionStore struct {
	mu    sync.Mutex
	items map[string]wikiDocumentContribution
}

func (s *memoryWikiContributionStore) Get(_ context.Context, _, datasetID, documentID string) (wikiDocumentContribution, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[datasetID+"\x00"+documentID]
	return item, ok, nil
}

func (s *memoryWikiContributionStore) Put(_ context.Context, _, datasetID string, contribution wikiDocumentContribution) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[datasetID+"\x00"+contribution.DocumentID] = contribution
	return nil
}

func (s *memoryWikiContributionStore) Delete(_ context.Context, _, datasetID, documentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, datasetID+"\x00"+documentID)
	return nil
}

func (s *memoryWikiContributionStore) ClearDataset(_ context.Context, _, datasetID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prefix := datasetID + "\x00"
	for key := range s.items {
		if strings.HasPrefix(key, prefix) {
			delete(s.items, key)
		}
	}
	return nil
}

func buildWikiDocumentContribution(documentID string, products []kccommon.Product) wikiDocumentContribution {
	pagesByKey := make(map[string]wikiContributionPage)
	for _, product := range products {
		if product.Variant != kccommon.VariantWiki || kccommon.MetaString(product.Meta, "kind") != "page" {
			continue
		}
		key := wikiPageMergeKey(product)
		if key == "" {
			continue
		}
		pagesByKey[key] = wikiContributionPage{
			Key:       key,
			Slug:      strings.TrimSpace(kccommon.MetaString(product.Meta, "slug")),
			PageType:  strings.ToLower(strings.TrimSpace(kccommon.MetaString(product.Meta, "page_type"))),
			Signature: wikiContributionSignature(product),
		}
	}
	keys := make([]string, 0, len(pagesByKey))
	for key := range pagesByKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pages := make([]wikiContributionPage, 0, len(keys))
	for _, key := range keys {
		pages = append(pages, pagesByKey[key])
	}
	return wikiDocumentContribution{DocumentID: documentID, Pages: pages}
}

func diffWikiDocumentContribution(previous, current wikiDocumentContribution) (map[string]struct{}, map[string]struct{}) {
	previousByKey := make(map[string]wikiContributionPage, len(previous.Pages))
	for _, page := range previous.Pages {
		previousByKey[wikiContributionIdentity(page)] = page
	}
	currentByKey := make(map[string]wikiContributionPage, len(current.Pages))
	for _, page := range current.Pages {
		currentByKey[wikiContributionIdentity(page)] = page
	}
	affectedKeys := make(map[string]struct{})
	affectedSlugs := make(map[string]struct{})
	for key, page := range currentByKey {
		old, exists := previousByKey[key]
		// An unchanged page is a no-op only when it was also persisted under the
		// identity it is compared by. A record stored before the storage slug
		// gained its type prefix still carries the bare-slug key, so its row is
		// keyed differently from the page the next merge writes: skipping it would
		// leave the old row in place forever, and a read for the normalized slug
		// would keep answering "page not found". Marking the normalized key as
		// affected re-merges the page, which writes the replacement and then
		// supersedes the legacy row.
		if exists && old.Signature == page.Signature && old.Key == key {
			continue
		}
		affectedKeys[key] = struct{}{}
		if slug := kccommon.WikiPageStorageSlug(page.PageType, page.Slug); slug != "" {
			affectedSlugs[slug] = struct{}{}
		}
	}
	for key, page := range previousByKey {
		if _, exists := currentByKey[key]; exists {
			continue
		}
		affectedKeys[key] = struct{}{}
		if slug := kccommon.WikiPageStorageSlug(page.PageType, page.Slug); slug != "" {
			affectedSlugs[slug] = struct{}{}
		}
	}
	return affectedKeys, affectedSlugs
}

// wikiContributionIdentity returns the key a stored contribution page is
// compared under. The identity is rebuilt from the recorded page type and slug
// when both are present, so a page persisted under the old bare-slug key still
// matches the same page after the storage slug gained its type prefix. Records
// that predate the recorded fields keep their stored key: without a page type
// there is nothing to rebuild from, and inventing one could hide a real removal.
func wikiContributionIdentity(page wikiContributionPage) string {
	if strings.TrimSpace(page.PageType) == "" {
		return page.Key
	}
	if key := wikiPageIdentityKey(page.PageType, page.Slug); key != "" {
		return key
	}
	return page.Key
}

func wikiContributionSignature(product kccommon.Product) string {
	normalized := struct {
		Content        string
		Title          string
		Topic          string
		Summary        string
		EntityNames    []string
		RelatedKBPages []string
		Outlinks       []string
		SourceChunkIDs []string
	}{
		Content:        strings.TrimSpace(product.Content),
		Title:          strings.TrimSpace(kccommon.MetaString(product.Meta, "title")),
		Topic:          kccommon.NormalizeWikiTopicPath(kccommon.MetaString(product.Meta, "topic")),
		Summary:        strings.TrimSpace(kccommon.MetaString(product.Meta, "summary")),
		EntityNames:    common.DeduplicateSorted(kccommon.MetaStringSlice(product.Meta, "entity_names")),
		RelatedKBPages: common.DeduplicateSorted(kccommon.MetaStringSlice(product.Meta, "related_kb_pages")),
		Outlinks:       common.DeduplicateSorted(kccommon.MetaStringSlice(product.Meta, "outlinks")),
		SourceChunkIDs: common.DeduplicateSorted(kccommon.MetaStringSlice(product.Meta, "source_chunk_ids")),
	}
	payload, _ := json.Marshal(normalized)
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

type wikiContributionDiffResult struct {
	productsByDoc map[string][]kccommon.Product
	currentByDoc  map[string]wikiDocumentContribution
	affectedKeys  map[string]struct{}
	affectedSlugs map[string]struct{}
}

func (c *Consumer) prepareWikiContributionDiff(ctx context.Context, tenantID, datasetID string, completed []BacklogEntry, deleted []string) (wikiContributionDiffResult, error) {
	if c.contributions == nil {
		// NewConsumer always installs a store (the unconfigured sentinel when
		// WithDocEngine was not passed); a nil here means the Consumer struct
		// was assembled by hand. Fail fast rather than silently diffing
		// against empty state.
		return wikiContributionDiffResult{}, errEngineNotConfigured
	}
	result := wikiContributionDiffResult{
		productsByDoc: make(map[string][]kccommon.Product, len(completed)),
		currentByDoc:  make(map[string]wikiDocumentContribution, len(completed)),
		affectedKeys:  map[string]struct{}{},
		affectedSlugs: map[string]struct{}{},
	}
	completedByDoc := make(map[string]BacklogEntry, len(completed))
	completedDocIDs := make([]string, 0, len(completed))
	seenDoc := make(map[string]struct{})
	for _, entry := range completed {
		completedByDoc[entry.DocID] = entry // last entry per doc wins, as before
		if _, ok := seenDoc[entry.DocID]; !ok {
			seenDoc[entry.DocID] = struct{}{}
			completedDocIDs = append(completedDocIDs, entry.DocID)
		}
	}
	// One query for every completed document instead of one query per document.
	productsByDocAll, err := c.reader.LoadDocProductsByDocs(ctx, tenantID, datasetID, completedDocIDs)
	if err != nil {
		return wikiContributionDiffResult{}, err
	}
	for docID, entry := range completedByDoc {
		products := productsByDocAll[docID]
		result.productsByDoc[docID] = products
		wikiProducts := products
		if len(entry.Variants) > 0 && !variantsContain(entry.Variants, "wiki") {
			wikiProducts = nil
		}
		result.currentByDoc[docID] = buildWikiDocumentContribution(docID, wikiProducts)
	}

	allDocIDs := make([]string, 0, len(completed)+len(deleted))
	for docID := range completedByDoc {
		allDocIDs = append(allDocIDs, docID)
	}
	allDocIDs = append(allDocIDs, deleted...)
	sort.Strings(allDocIDs)

	previousByDoc := make(map[string]wikiDocumentContribution, len(allDocIDs))
	missingPrevious := make(map[string]struct{})
	for _, docID := range allDocIDs {
		previous, exists, err := c.contributions.Get(ctx, tenantID, datasetID, docID)
		if err != nil {
			return wikiContributionDiffResult{}, err
		}
		if exists {
			previousByDoc[docID] = previous
		} else {
			missingPrevious[docID] = struct{}{}
		}
	}

	// Upgrade legacy datasets lazily. Before contribution snapshots existed, the
	// only durable ownership record was source_doc_ids on merged pages. Recover
	// enough page identity from those rows to retract a deleted/disabled document
	// correctly on its first post-upgrade event.
	if len(missingPrevious) > 0 {
		if reader, ok := c.reader.(mergedWikiPageReader); ok {
			mergedPages, err := reader.LoadMergedWikiPages(ctx, tenantID, datasetID)
			if err != nil {
				return wikiContributionDiffResult{}, err
			}
			legacyProducts := make(map[string][]kccommon.Product, len(missingPrevious))
			for _, page := range mergedPages {
				for _, docID := range kccommon.MetaStringSlice(page.Meta, "source_doc_ids") {
					if _, wanted := missingPrevious[docID]; wanted {
						legacyProducts[docID] = append(legacyProducts[docID], page)
					}
				}
			}
			for docID, products := range legacyProducts {
				previousByDoc[docID] = buildWikiDocumentContribution(docID, products)
			}
		}
	}

	for _, docID := range allDocIDs {
		previous := previousByDoc[docID]
		current, completedNow := result.currentByDoc[docID]
		if !completedNow {
			current = wikiDocumentContribution{DocumentID: docID}
		}
		keys, slugs := diffWikiDocumentContribution(previous, current)
		for key := range keys {
			result.affectedKeys[key] = struct{}{}
		}
		for slug := range slugs {
			result.affectedSlugs[slug] = struct{}{}
		}
	}
	return result, nil
}

func (c *Consumer) commitWikiContributions(ctx context.Context, tenantID, datasetID string, current map[string]wikiDocumentContribution, deleted []string) error {
	for documentID, contribution := range current {
		if len(contribution.Pages) == 0 {
			if err := c.contributions.Delete(ctx, tenantID, datasetID, documentID); err != nil {
				return fmt.Errorf("delete Wiki contribution for document %s: %w", documentID, err)
			}
			continue
		}
		if err := c.contributions.Put(ctx, tenantID, datasetID, contribution); err != nil {
			return fmt.Errorf("save Wiki contribution for document %s: %w", documentID, err)
		}
	}
	for _, documentID := range deleted {
		if err := c.contributions.Delete(ctx, tenantID, datasetID, documentID); err != nil {
			return fmt.Errorf("delete Wiki contribution for document %s: %w", documentID, err)
		}
	}
	return nil
}
