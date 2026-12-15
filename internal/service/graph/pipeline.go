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

package graph

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	modelModule "ragflow/internal/entity/models"

	"go.uber.org/zap"
)

// Pipeline encapsulates the knowledge graph retrieval pipeline.
// Matches Python: rag/graphrag/search.py::KGSearch
type Pipeline struct {
	docEngine engine.DocEngine
	chatModel *modelModule.ChatModel
	embModel  *modelModule.EmbeddingModel
	kbIDs     []string
	idxnms    []string
	question  string

	// Configurable parameters (defaults match Python)
	simThreshold float64
	denseTopK    int
	entTopN      int
	relTopN      int
	commTopN     int
	maxToken     int
}

// Option configures a Pipeline.
type Option func(*Pipeline)

// WithSimThreshold sets the similarity threshold for entity and relation search.
// Default: 0.3 (matches Python ent_sim_threshold, rel_sim_threshold).
func WithSimThreshold(v float64) Option {
	return func(p *Pipeline) { p.simThreshold = v }
}

// WithDenseTopK sets the TopK for dense vector search.
// Default: 1024 (matches Python get_vector topk).
func WithDenseTopK(v int) Option {
	return func(p *Pipeline) { p.denseTopK = v }
}

// NewPipeline creates a KG search pipeline with the given dependencies.
//
//	docEngine: search engine backend
//	kbIDs:     knowledge base IDs to search
//	tenantIDs: tenant IDs (converted to index names internally)
//	question:  user query string
//	opts:      optional configuration (WithSimThreshold, WithDenseTopK)
//
// Use SetChatModel and SetEmbModel to enable query rewriting and hybrid search.
func NewPipeline(
	docEngine engine.DocEngine,
	kbIDs []string,
	tenantIDs []string,
	question string,
	opts ...Option,
) *Pipeline {
	p := &Pipeline{
		docEngine: docEngine,
		kbIDs:     kbIDs,
		idxnms:    makeIndexNames(tenantIDs),
		question:  question,

		simThreshold: defaultSimThreshold,
		denseTopK:    defaultDenseTopK,
		entTopN:      6,
		relTopN:      6,
		commTopN:     1,
		maxToken:     8196,
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// SetChatModel sets the chat model for LLM-based query rewrite.
func (p *Pipeline) SetChatModel(chatModel *modelModule.ChatModel) {
	p.chatModel = chatModel
}

// SetEmbModel sets the embedding model for dense/hybrid search.
func (p *Pipeline) SetEmbModel(embModel *modelModule.EmbeddingModel) {
	p.embModel = embModel
}

// Retrieval runs the full KG retrieval pipeline and returns a synthetic chunk.
func (p *Pipeline) Retrieval(ctx context.Context) (map[string]interface{}, error) {
	// Query rewrite via LLM, or fall back to raw question
	ty2entsJSON := ""
	if p.chatModel != nil {
		typeSamples, err := searchTypeSamples(ctx, p.docEngine, p.idxnms, p.kbIDs)
		if err != nil {
			common.Warn("KG type samples search failed", zap.String("kbIDs", fmt.Sprint(p.kbIDs)))
		}
		if typeSamples == nil {
			typeSamples = make(map[string][]string)
		}
		data, _ := json.Marshal(typeSamples)
		ty2entsJSON = string(data)
	}
	typeKeywords, entities := queryRewrite(ctx, p.chatModel, p.question, ty2entsJSON)

	// The entity and relation searches embed the same rewritten question.
	// If embedding is unavailable, both fall back to keyword matching.
	query := strings.Join(entities, " ")
	dense, err := buildDenseExpr(ctx, p.embModel, query, p.denseTopK, p.simThreshold)
	if err != nil {
		common.Warn("KG embedding failed; using text search", zap.Error(err))
	}

	var (
		entityHits   []KGEntity
		relationHits []KGRelation
		matches      typeHits
		entsErr      error
	)
	var wg sync.WaitGroup
	wg.Go(func() { entityHits, entsErr = p.searchEntities(ctx, query, dense) })
	wg.Go(func() { matches = p.searchEntityTypes(ctx, typeKeywords) })
	wg.Go(func() { relationHits = p.searchRelations(ctx, query, dense) })
	wg.Wait()
	if entsErr != nil {
		return nil, entsErr
	}

	scoredEnts, scoredRels := rankGraph(entityHits, relationHits, matches, p.entTopN, p.relTopN)

	// Build KG content with token budget
	entsRelsContent := BuildContent(scoredEnts, scoredRels, p.maxToken)
	used := NumTokensFromString(entsRelsContent)
	remaining := p.maxToken - used
	// Search community reports with remaining token budget
	communityContent := searchCommunityContent(ctx, p.docEngine, p.idxnms, p.kbIDs, scoredEnts, p.commTopN, &remaining)

	// Build synthetic chunk
	return map[string]interface{}{
		"chunk_id":            "",
		"content_ltks":        "",
		"content_with_weight": entsRelsContent + communityContent,
		"doc_id":              "",
		"docnm_kwd":           "Related content in Knowledge Graph",
		"kb_id":               p.kbIDs,
		"important_kwd":       []string{},
		"image_id":            "",
		"similarity":          1.0,
		"vector_similarity":   1.0,
		"term_similarity":     0,
		"vector":              []float64{},
		"positions":           []interface{}{},
	}, nil
}

func (p *Pipeline) searchEntities(ctx context.Context, query string, dense *types.MatchDenseExpr) ([]KGEntity, error) {
	req := buildEntitySearchRequest(p.kbIDs, query, dense, 50)
	req.IndexNames = p.idxnms
	result, err := p.docEngine.Search(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("KG entity search failed: %w", err)
	}
	return ParseEntityChunks(FilterChunksByScore(result.Chunks, p.simThreshold)), nil
}

// searchEntityTypes searches KG entities by type keywords.
func (p *Pipeline) searchEntityTypes(ctx context.Context, typeKeywords []string) typeHits {
	// Without a type filter the lookup would boost every entity in the dataset.
	if len(typeKeywords) == 0 {
		return nil
	}
	typesReq := buildEntityTypeSearchRequest(p.kbIDs, typeKeywords, 10000)
	typesReq.IndexNames = p.idxnms
	typesResult, err := p.docEngine.Search(ctx, typesReq)
	if err != nil {
		common.Warn("KG types search failed", zap.Error(err))
		return nil
	}
	result := make(typeHits, len(typesResult.Chunks))
	for _, chunk := range typesResult.Chunks {
		if name := entityName(chunk); name != "" {
			result[entityKey{common.FirstEngineString(chunk["kb_id"]), common.NormalizeGraphName(name)}] = struct{}{}
		}
	}
	return result
}

func (p *Pipeline) searchRelations(ctx context.Context, query string, dense *types.MatchDenseExpr) []KGRelation {
	req := buildRelationSearchRequest(p.kbIDs, query, dense, 50)
	req.IndexNames = p.idxnms
	result, err := p.docEngine.Search(ctx, req)
	if err != nil {
		common.Warn("KG relations search failed", zap.Error(err))
		return nil
	}
	return ParseRelationChunks(FilterChunksByScore(result.Chunks, p.simThreshold))
}
