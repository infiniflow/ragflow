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

	"ragflow/internal/engine"
)

// Row types the wiki compile keeps outside both the chunk history and the page
// chain. They are state, not content: the MAP cache of a document, the marker
// that says a MAP already ran, and the per-document contribution baseline the
// merge diffs against. A restore has no history to put them back, and a stale
// one silently changes what the next merge decides, so they are cleared instead
// of replayed.
const (
	WikiMapExtractRowType        = wikiMapExtractCompileKWD
	WikiMapActiveRowType         = wikiMapActiveCompileKWD
	WikiContributionStateRowType = wikiContributionCompileKWD
)

// WithDatasetRewriteLock runs fn while no compile worker can write the dataset.
//
// It drops the live claim first (the cancelled batch is re-queued and
// re-processed later, so nothing is lost) and then takes the per-dataset lock
// the workers take before their destructive writes. That is the same pairing
// RebuildDataset uses, and it is what makes clearing the wiki state safe: a
// worker that already merged cannot write its contribution baseline back after
// the clear, and one that starts later runs against the restored chunks.
//
// Without an installed scheduler (or with a scheduler that does not implement
// the lock, as the nil assembly point does) fn runs unlocked: the caller is
// responsible for that fallback the same way Publish is a no-op there.
func WithDatasetRewriteLock(ctx context.Context, datasetID string, guard DatasetRewriteGuard, fn func() error) error {
	claimer := defaultClaimer
	if claimer == nil || datasetID == "" {
		return fn()
	}
	switch guard {
	case DatasetRewriteUnderLease:
		return fn()
	case DatasetRewriteLockOnly:
		return claimer.WithDatasetLock(ctx, datasetID, func(string) error { return fn() })
	default:
		if err := claimer.CancelInflight(ctx, datasetID, ""); err != nil {
			return err
		}
		return claimer.WithDatasetLock(ctx, datasetID, func(string) error { return fn() })
	}
}

// DatasetRewriteGuard is how a rewrite serializes with the compile workers.
type DatasetRewriteGuard int

const (
	// DatasetRewriteCancelAndLock is a standalone rewrite: the batch a worker
	// holds in flight is requeued first, then the dataset's write lock is taken.
	// This is what RebuildDataset and a restore that holds no lease use.
	DatasetRewriteCancelAndLock DatasetRewriteGuard = iota

	// DatasetRewriteLockOnly is a rewrite whose lease was lost to someone else -
	// the scheduler reclaimed the dataset, or another restore took it. It must not
	// cancel: the batch in flight now belongs to that owner, and requeuing it would
	// interrupt a merge that is legitimately running. The write lock is enough to
	// keep this rewrite out of that merge's writes.
	DatasetRewriteLockOnly

	// DatasetRewriteUnderLease is a rewrite that holds the dataset's lease. It
	// takes neither step, because both would fight the lease: CancelInflight sees
	// it as live and would clear it, and the row lock would put engine and
	// object-store I/O inside a transaction that other lock takers wait on.
	// Nothing is lost - no worker can claim a leased dataset, and the batch one
	// had in flight was requeued when the lease changed hands.
	DatasetRewriteUnderLease
)

// RebuildWikiContributionBaselines recomputes each document's contribution from
// the document-level pages the engine holds now and writes it back.
//
// A restore clears the stored baselines because they describe a later moment. The
// next merge would then upgrade them from merged pages (the legacy path), and that
// is not a substitute: a merged page's body is the LLM-composed dataset text,
// while the current contribution is built from the single document's page. Every
// signature differs, so every page reads as changed, the merge rewrites the whole
// wiki, and the pages the page chain just restored are replaced by a re-merge the
// user never asked for.
//
// Rebuilding here keeps the two sides comparable: the baseline and the next
// current contribution both come from document-level pages, so a document whose
// content did not move produces no affected key and the merge short-circuits.
//
// It is pure computation over rows the engine already holds (no LLM call). A
// document with no wiki page gets an empty contribution on purpose: "this
// document contributed nothing at this point" is a fact the baseline can state,
// and stating it keeps the next diff from falling back to the legacy path.
func RebuildWikiContributionBaselines(ctx context.Context, docEngine engine.DocEngine, tenantID, datasetID string, docIDs []string) (int, error) {
	if docEngine == nil || tenantID == "" || datasetID == "" || len(docIDs) == 0 {
		return 0, nil
	}
	reader := engineReader{eng: docEngine}
	products, err := reader.LoadDocProductsByDocs(ctx, tenantID, datasetID, docIDs)
	if err != nil {
		return 0, err
	}
	store := newWikiContributionStore(docEngine)
	contributions := make([]wikiDocumentContribution, 0, len(docIDs))
	for _, docID := range docIDs {
		contributions = append(contributions, buildWikiDocumentContribution(docID, products[docID]))
	}
	// One write per document would hold the dataset lock for as many round trips
	// as the version has documents, so a store that can batch is preferred.
	if batch, ok := store.(wikiContributionBatchStore); ok {
		if err := batch.PutMany(ctx, tenantID, datasetID, contributions); err != nil {
			return 0, err
		}
		return len(contributions), nil
	}
	rebuilt := 0
	for _, contribution := range contributions {
		if err := store.Put(ctx, tenantID, datasetID, contribution); err != nil {
			return rebuilt, err
		}
		rebuilt++
	}
	return rebuilt, nil
}
