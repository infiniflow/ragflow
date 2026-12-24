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
	"fmt"
	"strings"

	"ragflow/internal/common"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

const maxMergedWikiMarkdownBytes = 256 * 1024

// errWikiMarkdownTruncated reports that a deterministic evidence union dropped
// blocks beyond maxMergedWikiMarkdownBytes. Merge callers must fail rather than
// persist or acknowledge a page missing evidence.
var errWikiMarkdownTruncated = fmt.Errorf("knowledge_compile: merged wiki markdown truncated at %d bytes", maxMergedWikiMarkdownBytes)

// wikiEntityMerge combines evidence for the same stable page without
// using a page replacement consumer. Existing and incoming Markdown blocks are
// retained deterministically; source provenance is unioned. The second result
// reports whether the content cap dropped distinct evidence blocks.
func wikiEntityMerge(existing, incoming kccommon.Product) (kccommon.Product, bool) {
	if existing.ID == "" {
		incoming.Merged = true
		return incoming, false
	}
	merged := existing
	content, truncated := unionWikiMarkdown(existing.Content, incoming.Content)
	merged.Content = content
	merged.Vector = incoming.Vector
	merged.Meta = unionWikiProvenance(existing.Meta, incoming.Meta)
	merged.ID = existing.ID
	merged.DocID = existing.DocID
	merged.Merged = true
	return merged, truncated
}

// selectMergedWikiTopicPath chooses the materialized path with the strongest
// source support when document pages with the same canonical slug disagree.
// No additional metadata is persisted: the selected path remains the page's
// single topic value.
func selectMergedWikiTopicPath(products []kccommon.Product) string {
	type support struct {
		topic    string
		docs     map[string]struct{}
		chunks   map[string]struct{}
		products int
	}
	byKey := make(map[string]*support)
	for _, product := range products {
		topic := productTopic(product)
		key := topicKey(topic)
		if key == "" {
			continue
		}
		current := byKey[key]
		if current == nil {
			current = &support{topic: topic, docs: make(map[string]struct{}), chunks: make(map[string]struct{})}
			byKey[key] = current
		}
		current.products++
		docIDs := kccommon.MetaStringSlice(product.Meta, "source_doc_ids")
		if len(docIDs) == 0 && product.DocID != "" {
			docIDs = []string{product.DocID}
		}
		for _, docID := range docIDs {
			if docID = strings.TrimSpace(docID); docID != "" {
				current.docs[docID] = struct{}{}
			}
		}
		for _, chunkID := range kccommon.MetaStringSlice(product.Meta, "source_chunk_ids") {
			if chunkID = strings.TrimSpace(chunkID); chunkID != "" {
				current.chunks[chunkID] = struct{}{}
			}
		}
	}

	var best *support
	for _, candidate := range byKey {
		if best == nil || len(candidate.docs) > len(best.docs) ||
			(len(candidate.docs) == len(best.docs) && len(candidate.chunks) > len(best.chunks)) ||
			(len(candidate.docs) == len(best.docs) && len(candidate.chunks) == len(best.chunks) && candidate.products > best.products) ||
			(len(candidate.docs) == len(best.docs) && len(candidate.chunks) == len(best.chunks) && candidate.products == best.products && topicKey(candidate.topic) < topicKey(best.topic)) {
			best = candidate
		}
	}
	if best == nil {
		return ""
	}
	return best.topic
}

func unionWikiMarkdown(left, right string) (string, bool) {
	left, right = strings.TrimSpace(left), strings.TrimSpace(right)
	if left == "" {
		return right, false
	}
	if right == "" || left == right || strings.Contains(left, right) {
		return left, false
	}
	if strings.Contains(right, left) {
		return right, false
	}
	blocks := append(splitMarkdownBlocks(left), splitMarkdownBlocks(right)...)
	seen := map[string]struct{}{}
	unique := make([]string, 0, len(blocks))
	length := 0
	for _, block := range blocks {
		key := strings.TrimSpace(block)
		if key == "" {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		if length+len(block)+2 > maxMergedWikiMarkdownBytes {
			return strings.Join(unique, "\n\n"), true
		}
		seen[key] = struct{}{}
		unique = append(unique, key)
		length += len(block) + 2
	}
	return strings.Join(unique, "\n\n"), false
}

func splitMarkdownBlocks(markdown string) []string {
	lines := strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n")
	blocks := make([]string, 0)
	var current strings.Builder
	inFence := false
	flush := func() {
		if block := strings.TrimSpace(current.String()); block != "" {
			blocks = append(blocks, block)
		}
		current.Reset()
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
		}
		if trimmed == "" && !inFence {
			flush()
			continue
		}
		if current.Len() > 0 {
			current.WriteByte('\n')
		}
		current.WriteString(line)
	}
	flush()
	return blocks
}

// unionWikiProvenance returns a new Meta map based on a (the existing row). The
// candidate b contributes content metadata, while the existing page identity
// (slug/title/page_type) remains authoritative because pages are merged only
// when their canonical slug is equal. This prevents a retry or another
// document's equivalent page from renaming the dataset-level page.
// The candidate b overwrites kind / summary /
// entity_names / related_kb_pages / outlinks. Identity and creation time
// (created_at_unix, created_at) stay from a. Source provenance arrays
// (source_doc_ids, source_chunk_ids) are unioned and deduped.
func unionWikiProvenance(a, b map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range a {
		out[k] = v
	}
	// The incoming page replaces current page metadata. Identity and creation
	// time remain from the existing row.
	for _, key := range []string{"summary", "kind", "content_md_raw"} {
		if v, ok := b[key]; ok {
			out[key] = v
		}
	}
	out["source_doc_ids"] = unionStrs(kccommon.MetaStringSlice(a, "source_doc_ids"), kccommon.MetaStringSlice(b, "source_doc_ids"))
	out["source_chunk_ids"] = unionStrs(kccommon.MetaStringSlice(a, "source_chunk_ids"), kccommon.MetaStringSlice(b, "source_chunk_ids"))
	if v, ok := b["entity_names"]; ok {
		out["entity_names"] = v
	}
	if v, ok := b["related_kb_pages"]; ok {
		out["related_kb_pages"] = v
	}
	if v, ok := b["outlinks"]; ok {
		out["outlinks"] = v
	}
	return out
}

func unionStrs(a, b []string) []string {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	return common.Deduplicate(append(append([]string(nil), a...), b...))
}

// isWikiGroup reports whether a merge group targets the wiki variant and needs
// the page-specific Markdown merge instead of the generic JSON decider.
func isWikiGroup(g MergeGroup) bool {
	return g.Existing.Variant == kccommon.VariantWiki
}

// wikiMergeBatch folds every wiki-group candidate into its existing row while
// retaining Markdown evidence and source provenance. It fails when a union
// would drop distinct evidence blocks.
func wikiMergeBatch(_ context.Context, groups []MergeGroup) ([]MergeGroup, error) {
	for gi := range groups {
		existing := groups[gi].Existing
		var distinct []kccommon.Product
		duplicated := false
		for _, cand := range groups[gi].Candidates {
			var truncated bool
			if isTopicPage(existing) && isTopicPage(cand) {
				existing, truncated = mergeTopicPage(existing, cand)
			} else {
				existing, truncated = wikiEntityMerge(existing, cand)
			}
			if truncated {
				return nil, errWikiMarkdownTruncated
			}
			duplicated = true
		}
		groups[gi].Merged = existing
		groups[gi].Duplicate = duplicated
		groups[gi].Distinct = distinct
	}
	return groups, nil
}
