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

package dataset

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/service"
)

// pipelineVersionOutdated reports whether a dataset pinned pipeline version is
// still the latest of its canvas. It is purely informational: a non-latest
// version remains fully usable. BuiltIn datasets or datasets without a pinned
// version are never outdated.
func pipelineVersionOutdated(ctx context.Context, pipelineID, versionID *string) bool {
	if pipelineID == nil || strings.TrimSpace(*pipelineID) == "" || versionID == nil {
		return false
	}
	latest, err := dao.NewUserCanvasVersionDAO().GetLatest(ctx, dao.DB, strings.TrimSpace(*pipelineID))
	if err != nil || latest == nil {
		return false
	}
	return latest.ID != *versionID
}

// pipelineVersionOutdatedBatch is the list-endpoint variant of
// pipelineVersionOutdated. It resolves the latest version id from a precomputed
// {canvasID: latestVersionID} map (one query for the whole page) instead of a
// GetLatest per row. A canvas absent from the map has no versions, so a pinned
// version there is treated as not-outdated (matches the single-row fallback,
// which returns false when GetLatest finds nothing).
func pipelineVersionOutdatedBatch(latestByCanvas map[string]string, pipelineID, versionID *string) bool {
	if pipelineID == nil || strings.TrimSpace(*pipelineID) == "" || versionID == nil {
		return false
	}
	latestID, ok := latestByCanvas[strings.TrimSpace(*pipelineID)]
	if !ok {
		return false
	}
	return latestID != *versionID
}

// latestVersionIDsByCanvas resolves the latest version id per canvas for the
// given knowledgebases in one query, so a dataset list page computes every
// row's outdated flag without an N+1 of GetLatest calls. Returns nil on error
// or when no dataset pins a pipeline, letting the mapper treat everything as
// not-outdated.
func latestVersionIDsByCanvas(ctx context.Context, kbs []*entity.KnowledgebaseListItem) map[string]string {
	ids := make([]string, 0, len(kbs))
	seen := make(map[string]struct{}, len(kbs))
	for _, kb := range kbs {
		if kb == nil || kb.PipelineID == nil {
			continue
		}
		id := strings.TrimSpace(*kb.PipelineID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	m, err := dao.NewUserCanvasVersionDAO().LatestIDsByCanvasIDs(ctx, dao.DB, ids)
	if err != nil {
		return nil
	}
	return m
}

func datasetListItemToMap(latestByCanvas map[string]string, kb *entity.KnowledgebaseListItem) map[string]interface{} {
	// avatar/language/description keys are always present (null when unset)
	// to preserve the full-row response contract.
	item := map[string]interface{}{
		"id":                         kb.ID,
		"user_id":                    kb.UserID,
		"name":                       kb.Name,
		"avatar":                     stringPointerValue(kb.Avatar),
		"language":                   stringPointerValue(kb.Language),
		"description":                stringPointerValue(kb.Description),
		"tenant_id":                  kb.TenantID,
		"permission":                 kb.Permission,
		"document_count":             kb.DocNum,
		"token_num":                  kb.TokenNum,
		"chunk_count":                kb.ChunkNum,
		"similarity_threshold":       kb.SimilarityThreshold,
		"keywords_similarity_weight": 1 - kb.VectorSimilarityWeight,
		"parser_id":                  datasetParserIDForResponse(kb.ParserID),
		"parser_config":              jsonMapValue(kb.ParserConfig),
		"pagerank":                   kb.Pagerank,
		"embedding_model":            kb.EmbdID,
		"nickname":                   kb.Nickname,
	}
	if kb.TenantAvatar != nil {
		item["tenant_avatar"] = *kb.TenantAvatar
	}
	if kb.UpdateTime != nil {
		item["update_time"] = *kb.UpdateTime
	}
	if kb.PipelineID != nil {
		item["pipeline_id"] = *kb.PipelineID
	}
	if kb.PipelineVersionID != nil {
		item["pipeline_version_id"] = *kb.PipelineVersionID
	}
	// True when a pinned version is no longer the latest of its canvas. Purely
	// informational; never blocks parsing.
	item["pipeline_version_outdated"] = pipelineVersionOutdatedBatch(latestByCanvas, kb.PipelineID, kb.PipelineVersionID)
	return item
}

func datasetToMap(ctx context.Context, kb *entity.Knowledgebase) map[string]interface{} {
	// embd_id is authoritative: it already holds the tenant_model row id (or
	// gp- reference). Return it as stored without resolving it back to a
	// display name.
	item := map[string]interface{}{
		"id":                         kb.ID,
		"user_id":                    kb.UserID,
		"tenant_id":                  kb.TenantID,
		"name":                       kb.Name,
		"embedding_model":            kb.EmbdID,
		"permission":                 kb.Permission,
		"created_by":                 kb.CreatedBy,
		"document_count":             kb.DocNum,
		"token_num":                  kb.TokenNum,
		"chunk_count":                kb.ChunkNum,
		"similarity_threshold":       kb.SimilarityThreshold,
		"keywords_similarity_weight": 1 - kb.VectorSimilarityWeight,
		"parser_id":                  datasetParserIDForResponse(kb.ParserID),
		"parser_config":              kb.ParserConfig,
		"pagerank":                   kb.Pagerank,
		"create_time":                kb.CreateTime,
		// The dataset header shows "Updated <date> · v<version>"; the version is
		// the dataset's own sequence, advanced by every recorded change.
		"version": kb.Version,
	}
	if kb.UpdateTime != nil {
		item["update_time"] = *kb.UpdateTime
	}
	if kb.UpdateDate != nil {
		item["update_date"] = kb.UpdateDate.Format("2006-01-02 15:04:05")
	}
	if kb.Avatar != nil {
		item["avatar"] = *kb.Avatar
	}
	if kb.Language != nil {
		item["language"] = *kb.Language
	}
	if kb.Description != nil {
		item["description"] = *kb.Description
	}
	if kb.PipelineID != nil {
		item["pipeline_id"] = *kb.PipelineID
	}
	if kb.PipelineVersionID != nil {
		item["pipeline_version_id"] = *kb.PipelineVersionID
	}
	// True when a pinned version is no longer the latest of its canvas. Purely
	// informational; never blocks parsing.
	item["pipeline_version_outdated"] = pipelineVersionOutdated(ctx, kb.PipelineID, kb.PipelineVersionID)
	if kb.GraphragTaskID != nil {
		item["graphrag_task_id"] = *kb.GraphragTaskID
	}
	if kb.GraphragTaskFinishAt != nil {
		item["graphrag_task_finish_at"] = kb.GraphragTaskFinishAt.Format("2006-01-02 15:04:05")
	}
	if kb.RaptorTaskID != nil {
		item["raptor_task_id"] = *kb.RaptorTaskID
	}
	if kb.RaptorTaskFinishAt != nil {
		item["raptor_task_finish_at"] = kb.RaptorTaskFinishAt.Format("2006-01-02 15:04:05")
	}
	if kb.MindmapTaskID != nil {
		item["mindmap_task_id"] = *kb.MindmapTaskID
	}
	if kb.MindmapTaskFinishAt != nil {
		item["mindmap_task_finish_at"] = kb.MindmapTaskFinishAt.Format("2006-01-02 15:04:05")
	}
	if kb.UpdateTime != nil {
		item["update_time"] = *kb.UpdateTime
	}
	return item
}

func limitStrings(values []string, limit int) []string {
	if len(values) <= limit {
		return values
	}
	return values[:limit]
}

func stringPointerValue(s *string) interface{} {
	if s == nil {
		return nil
	}
	return *s
}

func int64PointerValue(i *int64) interface{} {
	if i == nil {
		return nil
	}
	return *i
}

func timePointerValue(t *time.Time) interface{} {
	if t == nil {
		return nil
	}
	return t.Format("2006-01-02 15:04:05")
}

func jsonMapValue(m entity.JSONMap) interface{} {
	if m == nil {
		return nil
	}
	return map[string]interface{}(m)
}

func datasetMap(value interface{}) map[string]interface{} {
	if m, ok := value.(map[string]interface{}); ok {
		return m
	}
	return nil
}

func datasetString(value interface{}) string {
	if s, ok := value.(string); ok {
		return s
	}
	return ""
}

func datasetStringSlice(value interface{}) []string {
	if sl, ok := value.([]string); ok {
		return sl
	}
	if raw, ok := value.([]interface{}); ok {
		result := make([]string, 0, len(raw))
		for _, v := range raw {
			if s, ok := v.(string); ok {
				result = append(result, s)
			}
		}
		return result
	}
	return nil
}

func datasetGuessVecField(src map[string]interface{}) string {
	for k, value := range src {
		if value != nil && common.IsVectorColumn(k) {
			return k
		}
	}
	return ""
}

func datasetAsFloatVec(v interface{}) []float64 {
	switch val := v.(type) {
	case []float64:
		return val
	case []float32:
		vec := make([]float64, len(val))
		for i, n := range val {
			vec[i] = float64(n)
		}
		return vec
	case []interface{}:
		vec := make([]float64, 0, len(val))
		for _, item := range val {
			switch n := item.(type) {
			case float64:
				vec = append(vec, n)
			case float32:
				vec = append(vec, float64(n))
			case int:
				vec = append(vec, float64(n))
			case int64:
				vec = append(vec, float64(n))
			case json.Number:
				f, err := n.Float64()
				if err != nil {
					return nil
				}
				vec = append(vec, f)
			case string:
				f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
				if err != nil {
					return nil
				}
				vec = append(vec, f)
			default:
				return nil
			}
		}
		return vec
	case string:
		parts := strings.FieldsFunc(strings.Trim(val, "[]{}"), func(r rune) bool { return r == '\t' || r == ',' })
		vec := make([]float64, 0, len(parts))
		for _, part := range parts {
			f, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
			if err != nil {
				return nil
			}
			vec = append(vec, f)
		}
		return vec
	}
	return nil
}

func datasetCosSim(a, b []float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

var htmlTagRe = regexp.MustCompile(`<[^>]*>`)

func datasetCleanEmbeddingText(s string) string {
	return htmlTagRe.ReplaceAllString(s, "")
}

func datasetEncodeEmbedding(ctx context.Context, embeddingModel *modelModule.EmbeddingModel, texts []string) ([][]float64, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	cleaned := make([]string, len(texts))
	for i, t := range texts {
		cleaned[i] = datasetCleanEmbeddingText(t)
	}
	embeddingConfig := &modelModule.EmbeddingConfig{Dimension: 0}
	// Embed inside the model's window: this path takes whatever text the API handed
	// it, and the provider rejects an over-window input with 400/20015 instead of
	// truncating it.
	embeddings, err := embeddingModel.Embed(ctx, modelModule.EmbedRequest{Texts: cleaned}, embeddingConfig, nil)
	if err != nil {
		return nil, err
	}
	vectors := make([][]float64, len(embeddings))
	for i, embedding := range embeddings {
		vectors[i] = embedding.Embedding
	}
	return vectors, nil
}

func datasetEmbeddingCheckSummary(datasetID, embeddingID string, sampled int, similarities []float64, matchMode string) service.EmbeddingCheckSummary {
	if len(similarities) == 0 {
		return service.EmbeddingCheckSummary{
			KbID:      datasetID,
			Model:     embeddingID,
			Sampled:   sampled,
			Valid:     0,
			AvgCosSim: 0,
			MinCosSim: 0,
			MaxCosSim: 0,
			MatchMode: matchMode,
		}
	}
	sort.Float64s(similarities)
	var sum float64
	for _, v := range similarities {
		sum += v
	}
	return service.EmbeddingCheckSummary{
		KbID:      datasetID,
		Model:     embeddingID,
		Sampled:   sampled,
		Valid:     len(similarities),
		AvgCosSim: datasetRoundFloat(sum/float64(len(similarities)), 4),
		MinCosSim: datasetRoundFloat(similarities[0], 4),
		MaxCosSim: datasetRoundFloat(similarities[len(similarities)-1], 4),
		MatchMode: matchMode,
	}
}

func datasetRoundFloat(value float64, places int) float64 {
	shift := math.Pow(10, float64(places))
	return math.Round(value*shift) / shift
}

// datasetChunkImageKey names the object that holds a chunk's image.
//
// DefaultImageUploader stores the bytes at (bucket=datasetID, key=chunkID) and
// returns img_id "<datasetID>-<chunkID>". The document service derives the same
// key in chunkImageStorageKey; the two must agree or an image is left behind.
func datasetChunkImageKey(datasetID string, chunk map[string]interface{}) (string, bool) {
	if imgID := datasetChunkField(chunk, "img_id"); imgID != "" {
		prefix := datasetID + "-"
		if strings.HasPrefix(imgID, prefix) && len(imgID) > len(prefix) {
			return strings.TrimPrefix(imgID, prefix), true
		}
		return imgID, true
	}

	id := datasetChunkField(chunk, "id", "_id")
	return id, id != ""
}

// datasetChunkField returns the first of names the chunk holds as a non-blank string.
func datasetChunkField(chunk map[string]interface{}, names ...string) string {
	for _, name := range names {
		text, ok := chunk[name].(string)
		if ok && strings.TrimSpace(text) != "" {
			return strings.TrimSpace(text)
		}
	}
	return ""
}

func datasetChunkID(chunk map[string]interface{}) string {
	if id, ok := chunk["chunk_id"]; ok {
		if s, ok := id.(string); ok {
			return s
		}
	}
	if id, ok := chunk["id"]; ok {
		if s, ok := id.(string); ok {
			return s
		}
	}
	return ""
}

func interfaceSlice(items ...string) []interface{} {
	result := make([]interface{}, len(items))
	for i, v := range items {
		result[i] = v
	}
	return result
}
