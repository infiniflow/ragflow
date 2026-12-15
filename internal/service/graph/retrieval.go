package graph

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	modelModule "ragflow/internal/entity/models"
)

// Retrieval performs a full knowledge graph retrieval and returns
// a synthetic chunk. Convenience wrapper around Pipeline.
func Retrieval(
	ctx context.Context,
	docEngine engine.DocEngine,
	chatModel *modelModule.ChatModel,
	embModel *modelModule.EmbeddingModel,
	kbIDs []string,
	tenantIDs []string,
	question string,
) (map[string]interface{}, error) {
	p := NewPipeline(docEngine, kbIDs, tenantIDs, question)
	p.SetChatModel(chatModel)
	p.SetEmbModel(embModel)
	return p.Retrieval(ctx)
}

// makeIndexNames converts tenant IDs to search index names.
func makeIndexNames(tenantIDs []string) []string {
	idxnms := make([]string, len(tenantIDs))
	for i, tid := range tenantIDs {
		idxnms[i] = indexName(tid)
	}
	return idxnms
}

// indexName builds the search index name from a tenant ID.
func indexName(tenantID string) string {
	return "ragflow_" + tenantID
}

// searchTypeSamples searches for ty2ents data.
func searchTypeSamples(ctx context.Context, docEngine engine.DocEngine, idxnms []string, kbIDs []string) (map[string][]string, error) {
	req := buildTypeSamplesSearchRequest(kbIDs)
	req.IndexNames = idxnms
	result, err := docEngine.Search(ctx, req)
	if err != nil {
		return nil, err
	}
	return ParseTypeSamplesChunks(result.Chunks), nil
}

// searchCommunityContent searches for community reports and formats them.
func searchCommunityContent(ctx context.Context, docEngine engine.DocEngine, idxnms []string, kbIDs []string, scoredEnts []ScoredEntity, topN int, maxToken *int) string {
	if maxToken == nil || len(scoredEnts) == 0 || *maxToken <= 0 || topN <= 0 {
		return ""
	}
	// A flat (KBs x names) filter would match reports from a different KB.
	// Only query datasets represented in the final entity shortlist.
	byKB := make(map[string][]string)
	for _, e := range scoredEnts {
		kb := e.KBID
		if kb == "" && len(kbIDs) == 1 {
			kb = kbIDs[0]
		}
		byKB[kb] = append(byKB[kb], e.Entity)
	}
	var reports []KGCommunityReport
	for _, kb := range kbIDs {
		names := byKB[kb]
		if len(names) == 0 {
			continue
		}
		req := buildCommunitySearchRequest([]string{kb}, names, topN)
		req.IndexNames = idxnms
		result, err := docEngine.Search(ctx, req)
		if err == nil {
			reports = append(reports, ParseCommunityReportChunks(result.Chunks)...)
		}
	}
	slices.SortFunc(reports, func(a, b KGCommunityReport) int {
		return cmp.Or(cmp.Compare(b.Weight, a.Weight), cmp.Compare(a.Title, b.Title), cmp.Compare(a.Content, b.Content))
	})
	var bld string
	for idx, r := range reports[:min(topN, len(reports))] {
		title, raw := r.Title, r.Content
		report := raw
		evidence := ""
		var parsed map[string]interface{}
		if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
			if r, ok := parsed["report"].(string); ok {
				report = r
			}
			if e, ok := parsed["evidences"].(string); ok {
				evidence = e
			}
		}
		section := fmt.Sprintf("\n# %d. %s\n## Content\n%s\n## Evidences\n%s\n", idx+1, title, report, evidence)
		tokens := NumTokensFromString(section)
		if *maxToken-tokens <= 0 {
			break
		}
		bld += section
		*maxToken -= tokens
	}
	return bld
}

// Compiled entities are indexed by a lowercased name_kwd. Recover the
// original spelling from the payload when it identifies the same entity.
func entityName(chunk map[string]any) string {
	name := strings.TrimSpace(common.FirstEngineString(chunk["name_kwd"]))
	if name == "" {
		return strings.TrimSpace(common.FirstEngineString(chunk["entity_kwd"]))
	}
	if raw, ok := chunk["content_with_weight"].(string); ok {
		var payload map[string]any
		if json.Unmarshal([]byte(raw), &payload) == nil {
			original := common.GraphEntityName(payload)
			if common.NormalizeGraphName(original) == common.NormalizeGraphName(name) {
				return original
			}
		}
	}
	return name
}

// entityFromChunk parses a single entity chunk into a KGEntity.
func entityFromChunk(name string, chunk map[string]interface{}) KGEntity {
	e := KGEntity{
		KBID:       common.FirstEngineString(chunk["kb_id"]),
		Name:       name,
		Type:       common.FirstEngineString(chunk["entity_type_kwd"]),
		Similarity: chunkScore(chunk),
	}
	e.PageRank, _ = common.ToFloat(chunk["rank_flt"])
	e.Description, _ = chunk["content_with_weight"].(string)
	if raw, ok := chunk["n_hop_with_weight"].(string); ok && raw != "" {
		if err := json.Unmarshal([]byte(raw), &e.NhopEnts); err != nil {
			e.NhopEnts = nil
		}
	}
	return e
}

func relationFromChunk(chunk map[string]any) KGRelation {
	r := KGRelation{
		KBID: common.FirstEngineString(chunk["kb_id"]),
		From: strings.TrimSpace(common.FirstEngineString(chunk["from_entity_kwd"])),
		To:   strings.TrimSpace(common.FirstEngineString(chunk["to_entity_kwd"])),
		Sim:  chunkScore(chunk),
	}
	r.Description, _ = chunk["content_with_weight"].(string)
	r.PageRank, _ = common.ToFloat(chunk["weight_int"])
	return r
}

// buildMatchDenseExpr constructs a MatchDenseExpr from an embedding vector.
func buildMatchDenseExpr(vector []float64, topN int, similarity float64) *types.MatchDenseExpr {
	vectorColumnName := common.VectorColumnName(len(vector))
	return &types.MatchDenseExpr{
		VectorColumnName:  vectorColumnName,
		EmbeddingData:     vector,
		EmbeddingDataType: "float",
		DistanceType:      "cosine",
		TopN:              topN,
		ExtraOptions:      map[string]interface{}{"similarity": similarity},
	}
}

// buildFusionExpr constructs a FusionExpr for weighted-sum hybrid search.
func buildFusionExpr(textWeight, vectorWeight float64, topN int) *types.FusionExpr {
	return &types.FusionExpr{
		Method: "weighted_sum",
		TopN:   topN,
		FusionParams: map[string]interface{}{
			"weights": fmt.Sprintf("%.2f,%.2f", textWeight, vectorWeight),
		},
	}
}

// queryRewrite attempts LLM-based query rewrite, falling back to raw question.
func queryRewrite(ctx context.Context, chatModel *modelModule.ChatModel, question string, ty2entsJSON string) (typeKeywords, entities []string) {
	if question == "" {
		return nil, nil
	}
	if chatModel != nil && chatModel.ModelName != nil && chatModel.APIConfig != nil {
		prompt := common.BuildQueryRewritePrompt(question, ty2entsJSON)
		messages := []modelModule.Message{
			{Role: "system", Content: prompt},
			{Role: "user", Content: "Output:"},
		}
		response, err := chatModel.ChatWithMessages(ctx, messages, nil, nil)
		if err == nil && response != nil && response.Answer != nil {
			result, parseErr := common.ParseQueryRewriteResponse(*response.Answer)
			if parseErr == nil && result != nil {
				return result.TypeKeywords, result.Entities
			}
		}
	}
	return nil, []string{question}
}

// Python alignment defaults
const (
	defaultSimThreshold = 0.3
	defaultDenseTopK    = 1024
	// defaultTextWeight / defaultVectorWeight are fusion weights for hybrid search (equal by default).
	defaultTextWeight   = 0.5
	defaultVectorWeight = 0.5
)
