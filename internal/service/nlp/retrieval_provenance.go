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

package nlp

import (
	"context"

	"ragflow/internal/dao"
	"ragflow/internal/permission"
)

// readableProvenanceIDs answers which of candidateIDs the caller is allowed to
// read. It is a package variable so a test can answer without a database;
// production points it at the same check the document filter uses.
var readableProvenanceIDs = func(ctx context.Context, datasetIDs, candidateIDs []string) ([]string, error) {
	return permission.ListReadableDocumentIDs(ctx, dao.DB, datasetIDs, candidateIDs)
}

// provenanceIDs normalises source_doc_ids without a second parser: the field is
// read with firstStringSlice, the package's one answer for the three shapes the
// engine returns ([]string, []interface{}, a CSV or JSON string). ok is false
// when the value is not a provenance field at all.
func provenanceIDs(value interface{}) (ids []string, ok bool) {
	switch value.(type) {
	case []string, []interface{}, string:
		return firstStringSlice(value), true
	}
	return nil, false
}

// filterUnreadableProvenance removes the source document IDs the caller cannot
// read from a page of retrieval chunks.
//
// A dataset-level compiled row is admitted by dataset ID alone: the permission
// gate above filters ordinary document chunks, but it cannot speak for the
// documents an artifact was compiled from. Returning their IDs would name
// documents the caller cannot open - the same leak the artifact endpoints
// already refuse (filterStructureSources drops an artifact whose sources are
// unreadable and never emits source_doc_ids), so retrieval must not become the
// endpoint that names them.
//
// The gate is deliberately the same one the document filter uses: no
// authenticated user, no dataset scope (a caller searching by document IDs
// alone is filtered by its own resolver). Anything narrower would filter a page
// the document filter itself left alone.
//
// DocumentPermissionsChecked is deliberately *not* part of that gate. The flag
// says the caller already resolved which document IDs it may search - true of
// every path that feeds dataset products into DocIDs (dataset search,
// chunk retrieval test, the Dify retrieval handler). It says nothing about the
// documents behind a product: those were admitted by dataset ID and never went
// through the caller's document resolver, which is the whole reason this filter
// exists. Honouring the flag here would make it a no-op on exactly the paths
// that leak, so a page only skips the check when it carries no provenance at
// all - no lookup, no scope question.
func filterUnreadableProvenance(ctx context.Context, req *RetrievalRequest, chunks []map[string]interface{}) error {
	if req == nil || permission.UserIDFromContext(ctx) == "" {
		return nil
	}
	if len(req.KbIDs) == 0 {
		return nil
	}

	candidates := collectProvenanceCandidates(chunks)
	if len(candidates) == 0 {
		return nil
	}

	readable, err := readableProvenanceIDs(ctx, req.KbIDs, candidates)
	if err != nil {
		// Fail closed: a page whose provenance cannot be checked is not a page
		// we can answer, and the caller must not receive the unfiltered IDs.
		return err
	}
	rewriteProvenance(chunks, provenanceSet(readable))
	return nil
}

// provenanceField extracts the source_doc_ids value of one chunk. ok is false
// when the chunk has no provenance field or its value is not a supported shape.
func provenanceField(chunk map[string]interface{}) ([]string, bool) {
	value, exists := chunk["source_doc_ids"]
	if !exists || value == nil {
		return nil, false
	}
	return provenanceIDs(value)
}

// collectProvenanceCandidates deduplicates every source document ID named by
// the page so the permission check stays one batched lookup.
func collectProvenanceCandidates(chunks []map[string]interface{}) []string {
	candidates := make([]string, 0, len(chunks))
	seen := make(map[string]struct{}, len(chunks))
	for _, chunk := range chunks {
		ids, ok := provenanceField(chunk)
		if !ok {
			continue
		}
		for _, id := range ids {
			if _, known := seen[id]; known || id == "" {
				continue
			}
			seen[id] = struct{}{}
			candidates = append(candidates, id)
		}
	}
	return candidates
}

func provenanceSet(ids []string) map[string]struct{} {
	set := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set
}

// rewriteProvenance keeps only the allowed source IDs on each chunk. An empty
// list is the honest answer when the artifact does have sources, none of which
// this caller may see; dropping the key would instead claim the artifact has no
// provenance at all.
func rewriteProvenance(chunks []map[string]interface{}, allowed map[string]struct{}) {
	for _, chunk := range chunks {
		ids, ok := provenanceField(chunk)
		if !ok {
			continue
		}
		kept := make([]string, 0, len(ids))
		for _, id := range ids {
			if _, ok := allowed[id]; ok {
				kept = append(kept, id)
			}
		}
		chunk["source_doc_ids"] = kept
	}
}
