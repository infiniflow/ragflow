package graph

import (
	"context"
	"encoding/json"
	"fmt"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	modelModule "ragflow/internal/entity/models"
)

// NhopEntityNames extracts unique entity names from an n_hop_with_weight JSON string.
func NhopEntityNames(nHopJSON string) []string {
	if nHopJSON == "" {
		return nil
	}
	var nhopData []NhopEntity
	if err := json.Unmarshal([]byte(nHopJSON), &nhopData); err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	for _, item := range nhopData {
		for _, name := range item.Path {
			seen[name] = struct{}{}
		}
	}
	result := make([]string, 0, len(seen))
	for name := range seen {
		result = append(result, name)
	}
	return result
}

// SearchEntities searches for KG entities matching a question.
func SearchEntities(ctx context.Context, docEngine engine.DocEngine, kbIDs []string, question string, embModel *modelModule.EmbeddingModel, topN int) ([]KGEntity, error) {
	dense, err := buildDenseExpr(ctx, embModel, question, topN, defaultSimThreshold)
	if err != nil {
		return nil, err
	}
	searchReq := buildEntitySearchRequest(kbIDs, question, dense, topN)
	result, err := docEngine.Search(ctx, searchReq)
	if err != nil {
		return nil, fmt.Errorf("KG entity search failed: %w", err)
	}
	return ParseEntityChunks(result.Chunks), nil
}

// SearchEntitiesByTypes searches for KG entities by type keywords.
func SearchEntitiesByTypes(ctx context.Context, docEngine engine.DocEngine, kbIDs []string, typeKeywords []string, topN int) ([]KGEntity, error) {
	searchReq := buildEntityTypeSearchRequest(kbIDs, typeKeywords, topN)
	result, err := docEngine.Search(ctx, searchReq)
	if err != nil {
		return nil, fmt.Errorf("KG entity type search failed: %w", err)
	}
	return ParseEntityChunks(result.Chunks), nil
}

// SearchRelations searches for KG relations matching a question.
func SearchRelations(ctx context.Context, docEngine engine.DocEngine, kbIDs []string, question string, embModel *modelModule.EmbeddingModel, topN int) ([]KGRelation, error) {
	dense, err := buildDenseExpr(ctx, embModel, question, topN, defaultSimThreshold)
	if err != nil {
		return nil, err
	}
	searchReq := buildRelationSearchRequest(kbIDs, question, dense, topN)
	result, err := docEngine.Search(ctx, searchReq)
	if err != nil {
		return nil, fmt.Errorf("KG relation search failed: %w", err)
	}
	return ParseRelationChunks(result.Chunks), nil
}

// SearchCommunityReports searches for community reports related to given entities.
func SearchCommunityReports(ctx context.Context, docEngine engine.DocEngine, kbIDs []string, entityNames []string, topN int) ([]KGCommunityReport, error) {
	searchReq := buildCommunitySearchRequest(kbIDs, entityNames, topN)
	result, err := docEngine.Search(ctx, searchReq)
	if err != nil {
		return nil, fmt.Errorf("KG community search failed: %w", err)
	}
	return ParseCommunityReportChunks(result.Chunks), nil
}

// SearchTypeSamples retrieves the type-to-entities mapping from ES.
func SearchTypeSamples(ctx context.Context, docEngine engine.DocEngine, kbIDs []string) (map[string][]string, error) {
	searchReq := buildTypeSamplesSearchRequest(kbIDs)
	result, err := docEngine.Search(ctx, searchReq)
	if err != nil {
		return nil, err
	}
	return ParseTypeSamplesChunks(result.Chunks), nil
}

// buildDenseExpr computes the query vector and returns a MatchDenseExpr.
func buildDenseExpr(ctx context.Context, embModel *modelModule.EmbeddingModel, question string, topN int, similarity float64) (*types.MatchDenseExpr, error) {
	if embModel == nil || embModel.ModelDriver == nil || question == "" {
		return nil, nil
	}
	embCfg := &modelModule.EmbeddingConfig{Dimension: 0}
	// Query: true — the KG search embeds the user's question (Python
	// get_vector → encode_queries), not a document.
	embeddings, err := embModel.Embed(ctx, modelModule.EmbedRequest{Texts: []string{question}, Query: true}, embCfg, nil)
	if err != nil {
		return nil, fmt.Errorf("KG entity embed failed: %w", err)
	}
	if len(embeddings) == 0 || len(embeddings[0].Embedding) == 0 {
		return nil, nil
	}
	return buildMatchDenseExpr(embeddings[0].Embedding, topN, similarity), nil
}

// buildHybridExpr returns MatchExprs for hybrid search (text + dense + fusion).
func buildHybridExpr(dense *types.MatchDenseExpr, text *types.MatchTextExpr, topN int) []interface{} {
	if dense == nil {
		return []interface{}{text}
	}
	fusion := buildFusionExpr(defaultTextWeight, defaultVectorWeight, topN)
	return []interface{}{text, dense, fusion}
}

// All KG reads, including unscored type samples and reports, must respect
// the same document availability constraint as ordinary chat retrieval.
func graphFilter(role string) map[string]any {
	return map[string]any{"knowledge_graph_kwd": role, "available_int": 1}
}

func entityTextExpr(question string, topN int) *types.MatchTextExpr {
	return &types.MatchTextExpr{
		Fields:       []string{"name_kwd^10", "entity_kwd^10", "content_ltks^2"},
		MatchingText: question,
		TopN:         topN,
	}
}

// buildEntitySearchRequest constructs a SearchRequest for KG entities.
func buildEntitySearchRequest(kbIDs []string, question string, dense *types.MatchDenseExpr, topN int) *types.SearchRequest {
	req := &types.SearchRequest{
		KbIDs:        kbIDs,
		SelectFields: []string{"kb_id", "name_kwd", "entity_kwd", "entity_type_kwd", "rank_flt", "content_with_weight", "n_hop_with_weight", "_score"},
		Limit:        topN,
		Filter:       graphFilter("entity"),
	}
	if question != "" {
		req.MatchExprs = buildHybridExpr(dense, entityTextExpr(question, topN), topN)
	}
	return req
}

// buildEntityTypeSearchRequest constructs a SearchRequest for KG entities by type.
func buildEntityTypeSearchRequest(kbIDs []string, typeKeywords []string, topN int) *types.SearchRequest {
	req := &types.SearchRequest{
		KbIDs:        kbIDs,
		SelectFields: []string{"kb_id", "name_kwd", "entity_kwd", "entity_type_kwd"},
		Limit:        topN,
		Filter:       graphFilter("entity"),
	}
	if len(typeKeywords) > 0 {
		filters := make([]interface{}, len(typeKeywords))
		for i, t := range typeKeywords {
			filters[i] = t
		}
		req.Filter["entity_type_kwd"] = filters
	}
	return req
}

// buildRelationSearchRequest constructs a SearchRequest for KG relations.
func buildRelationSearchRequest(kbIDs []string, question string, dense *types.MatchDenseExpr, topN int) *types.SearchRequest {
	req := &types.SearchRequest{
		KbIDs:        kbIDs,
		SelectFields: []string{"kb_id", "from_entity_kwd", "to_entity_kwd", "weight_int", "content_with_weight", "_score"},
		Limit:        topN,
		Filter:       graphFilter("relation"),
	}
	if question != "" {
		textExpr := &types.MatchTextExpr{
			Fields:       []string{"content_ltks", "from_entity_kwd", "to_entity_kwd"},
			MatchingText: question,
			TopN:         topN,
		}
		req.MatchExprs = buildHybridExpr(dense, textExpr, topN)
	}
	return req
}

// buildCommunitySearchRequest constructs a SearchRequest for KG community reports.
func buildCommunitySearchRequest(kbIDs []string, entityNames []string, topN int) *types.SearchRequest {
	req := &types.SearchRequest{
		KbIDs:        kbIDs,
		SelectFields: []string{"docnm_kwd", "content_with_weight", "weight_flt", "entities_kwd"},
		Limit:        topN,
		Filter:       graphFilter("community_report"),
		OrderBy:      (&types.OrderByExpr{}).Desc("weight_flt"),
	}
	if len(entityNames) > 0 {
		filters := make([]interface{}, len(entityNames))
		for i, name := range entityNames {
			filters[i] = name
		}
		req.Filter["entities_kwd"] = filters
	}
	return req
}

// buildTypeSamplesSearchRequest constructs a SearchRequest for type samples.
func buildTypeSamplesSearchRequest(kbIDs []string) *types.SearchRequest {
	return &types.SearchRequest{
		KbIDs:        kbIDs,
		SelectFields: []string{"content_with_weight"},
		Limit:        10000,
		Filter:       graphFilter("ty2ents"),
	}
}

// ParseEntityChunks converts raw search result chunks into KGEntity slices.
func ParseEntityChunks(chunks []map[string]interface{}) []KGEntity {
	var entities []KGEntity
	for _, chunk := range chunks {
		name := entityName(chunk)
		if name == "" {
			continue
		}
		e := entityFromChunk(name, chunk)
		entities = append(entities, e)
	}
	return entities
}

// ParseRelationChunks converts raw search result chunks into KGRelation slices.
func ParseRelationChunks(chunks []map[string]interface{}) []KGRelation {
	var relations []KGRelation
	for _, chunk := range chunks {
		r := relationFromChunk(chunk)
		if r.From == "" || r.To == "" {
			continue
		}
		relations = append(relations, r)
	}
	return relations
}

// ParseCommunityReportChunks converts raw search result chunks into KGCommunityReport slices.
func ParseCommunityReportChunks(chunks []map[string]interface{}) []KGCommunityReport {
	var reports []KGCommunityReport
	for _, chunk := range chunks {
		title, _ := chunk["docnm_kwd"].(string)
		content, _ := chunk["content_with_weight"].(string)
		if title == "" && content == "" {
			continue
		}
		r := KGCommunityReport{Title: title, Content: content}
		r.Weight, _ = common.ToFloat(chunk["weight_flt"])
		r.Entities, _ = chunk["entities_kwd"].(string)
		reports = append(reports, r)
	}
	return reports
}

// ParseTypeSamplesChunks converts raw search result chunks into a type-to-entities map.
func ParseTypeSamplesChunks(chunks []map[string]interface{}) map[string][]string {
	typeMap := make(map[string][]string)
	for _, chunk := range chunks {
		content, ok := chunk["content_with_weight"].(string)
		if !ok || content == "" {
			continue
		}
		var parsed map[string][]string
		if err := json.Unmarshal([]byte(content), &parsed); err != nil {
			continue
		}
		for typ, entities := range parsed {
			typeMap[typ] = append(typeMap[typ], entities...)
		}
	}
	return typeMap
}
