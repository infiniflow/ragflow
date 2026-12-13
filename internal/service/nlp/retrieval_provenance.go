package nlp

import (
	"context"
	"strings"

	"ragflow/internal/dao"
	"ragflow/internal/permission"
)

// readableProvenanceIDs answers which of candidateIDs the caller is allowed to
// read. It is a package variable so a test can answer without a database;
// production points it at the same check the document filter uses.
var readableProvenanceIDs = func(ctx context.Context, datasetIDs, candidateIDs []string) ([]string, error) {
	return permission.ListReadableDocumentIDs(ctx, dao.DB, datasetIDs, candidateIDs)
}

// provenanceIDs normalises the three shapes the engine returns for
// source_doc_ids ([]string, []interface{}, or a CSV/space separated string) into
// one list. ok is false when the value is not a provenance field at all.
func provenanceIDs(value interface{}) (ids []string, ok bool) {
	switch v := value.(type) {
	case []string:
		return v, true
	case []interface{}:
		ids = make([]string, 0, len(v))
		for _, item := range v {
			if id, isString := item.(string); isString {
				ids = append(ids, id)
			}
		}
		return ids, true
	case string:
		for _, id := range strings.FieldsFunc(v, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t' || r == '\n'
		}) {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
		return ids, true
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

	candidates := make([]string, 0, len(chunks))
	seen := make(map[string]struct{}, len(chunks))
	for _, chunk := range chunks {
		value, exists := chunk["source_doc_ids"]
		if !exists || value == nil {
			continue
		}
		ids, ok := provenanceIDs(value)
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
	if len(candidates) == 0 {
		return nil
	}

	readable, err := readableProvenanceIDs(ctx, req.KbIDs, candidates)
	if err != nil {
		// Fail closed: a page whose provenance cannot be checked is not a page
		// we can answer, and the caller must not receive the unfiltered IDs.
		return err
	}
	allowed := make(map[string]struct{}, len(readable))
	for _, id := range readable {
		allowed[id] = struct{}{}
	}

	for _, chunk := range chunks {
		value, exists := chunk["source_doc_ids"]
		if !exists || value == nil {
			continue
		}
		ids, ok := provenanceIDs(value)
		if !ok {
			continue
		}
		kept := make([]string, 0, len(ids))
		for _, id := range ids {
			if _, ok := allowed[id]; ok {
				kept = append(kept, id)
			}
		}
		// An empty list is the honest answer here: the artifact does have
		// sources, none of which this caller may see. Dropping the key would
		// instead claim the artifact has no provenance at all.
		chunk["source_doc_ids"] = kept
	}
	return nil
}
