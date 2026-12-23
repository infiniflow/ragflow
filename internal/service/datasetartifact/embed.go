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

package datasetartifact

import (
	"context"
	"fmt"
	"strings"

	"ragflow/internal/common"
	componentpkg "ragflow/internal/ingestion/component"
)

// wikiPageEmbedding computes the vector a page body must be stored with, and the
// engine column it belongs in ("q_<dim>_vec").
//
// A merged page is put in the index beside the chunks, and the compile pass reads
// its vector back to decide whether a new wiki product is the same page
// (knowledge_compile reader SearchSimilar, a KNN query over that column). Every
// writer that changes a page body therefore has to move the vector with it: a row
// that keeps the vector of the text it used to hold is matched against the page's
// old topic, so a hand edit or a version restore that only rewrote
// content_with_weight would quietly pull the wrong candidates into the wrong page.
//
// The body is embedded as the compiler embeds it - the page text on its own, no
// document title weighting - because the two vectors are compared with each other.
// Resolution goes through the same dataset-scoped resolver the tokenizer uses, so
// a page never lands in an index whose chunk vectors came from another model.
//
// An empty column name means there is nothing to write: the body is blank, or the
// dataset has no embedding model, or this assembly wired no resolver. That is not
// an error - a dataset without an embedding model stores its pages as text - and
// the caller writes its fields without a vector.
func wikiPageEmbedding(ctx context.Context, tenantID, datasetID, content string) (string, []float64, error) {
	text := strings.TrimSpace(content)
	if text == "" {
		return "", nil, nil
	}
	// The model is the dataset's - the one its embd_id names, chosen by whoever
	// configured the dataset - and never a model of the caller's own. A caller who
	// cannot use it is refused rather than embedded under someone else's
	// configuration: the vector has to come from the model the row is indexed
	// under. A restore copies its snapshot's vector and only reaches here when the
	// snapshot carries none.
	embedder, embdID, err := wikiPageEmbedder(ctx, tenantID, datasetID)
	if err != nil {
		return "", nil, err
	}
	if embedder == nil || strings.TrimSpace(embdID) == "" {
		// The dataset has no embedding model: there is no vector to write and
		// nothing to report as a failure.
		return "", nil, nil
	}
	results, err := embedder.Encode(ctx, []string{text})
	if err != nil {
		return "", nil, fmt.Errorf("wiki page embedding: encode: %w", err)
	}
	if len(results) != 1 {
		return "", nil, fmt.Errorf("wiki page embedding: encode returned %d vectors for 1 input", len(results))
	}
	vector := results[0].Vector
	if len(vector) == 0 {
		return "", nil, fmt.Errorf("wiki page embedding: empty vector")
	}
	return common.VectorColumnName(len(vector)), vector, nil
}

// wikiPageEmbedder resolves the model the dataset is configured with, under the
// caller's identity: the model factory answers a request whose user cannot reach
// the provider with a refusal, and that refusal is what keeps a page from being
// written under a model its chunks were not embedded with.
func wikiPageEmbedder(ctx context.Context, tenantID, datasetID string) (componentpkg.Embedder, string, error) {
	resolver := componentpkg.DefaultEmbedderResolver
	if resolver == nil {
		// No resolver wired in this assembly: pages are stored without vectors.
		return nil, "", nil
	}
	embedder, embdID, err := resolver(ctx, tenantID, datasetID)
	if err != nil {
		return nil, "", fmt.Errorf("wiki page embedding: resolve model: %w", err)
	}
	return embedder, embdID, nil
}
