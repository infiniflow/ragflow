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

package esoscommon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/tokenizer"

	"go.uber.org/zap"
)

var queryStringOperators = map[string]bool{"AND": true, "OR": true, "NOT": true}

var memoryMessageVectorFieldRE = regexp.MustCompile(`^q_\d+_vec$`)

// VectorFieldSpec describes how a particular engine renders a dense/knn vector
// mapping property. Elasticsearch and OpenSearch use different mapping syntax,
// so the shared builders must be told which flavour to emit instead of
// hardcoding one engine's syntax (which silently breaks the other engine).
type VectorFieldSpec struct {
	Type         string // "dense_vector" (Elasticsearch) | "knn_vector" (OpenSearch)
	DimsKey      string // "dims" (Elasticsearch) | "dimension" (OpenSearch)
	SimKey       string // "similarity" (Elasticsearch) | "space_type" (OpenSearch)
	SimValue     string // "cosine" | "cosinesimil"
	IndexKnnbool bool   // OpenSearch sets settings.index.knn=true
}

var ESVectorField = VectorFieldSpec{
	Type:     "dense_vector",
	DimsKey:  "dims",
	SimKey:   "similarity",
	SimValue: "cosine",
}

var OSVectorField = VectorFieldSpec{
	Type:         "knn_vector",
	DimsKey:      "dimension",
	SimKey:       "space_type",
	SimValue:     "cosinesimil",
	IndexKnnbool: true,
}

func BuildQueryStringQuery(matchText *types.MatchTextExpr, isSkillIndex, isMemoryIndex bool) map[string]interface{} {
	if matchText == nil {
		return nil
	}

	minimumShouldMatch := "0%"
	if matchText.ExtraOptions != nil {
		if msm, ok := matchText.ExtraOptions["minimum_should_match"].(float64); ok {
			minimumShouldMatch = common.FormatMinimumShouldMatchPercent(msm)
		}
	}

	fields := matchText.Fields
	if fields == nil || len(fields) == 0 {
		if isSkillIndex {
			fields = []string{"name_tks^10", "tags_tks^5", "description_tks^3", "content_tks^1"}
		} else if isMemoryIndex {
			fields = []string{"tokenized_content_ltks"}
		} else {
			fields = []string{"title_tks^10", "title_sm_tks^5", "important_kwd^30", "important_tks^20", "question_tks^20", "content_ltks^2", "content_sm_ltks"}
		}
	}
	if isSkillIndex {
		fields = MapSkillSearchFields(fields)
	}
	if isMemoryIndex {
		fields = MapMemoryMessageESFields(fields, true)
	}

	boost := 1.0
	if matchText.ExtraOptions != nil {
		if b, ok := matchText.ExtraOptions["boost"].(float64); ok {
			boost = b
		}
	}

	query := matchText.MatchingText
	if !matchText.KeepCase {
		query = LowerCaseQueryText(matchText.MatchingText)
	}

	return map[string]interface{}{
		"query_string": map[string]interface{}{
			"fields":               fields,
			"type":                 "best_fields",
			"query":                query,
			"minimum_should_match": minimumShouldMatch,
			"boost":                boost,
		},
	}
}

// BuildRankFeatureQuery builds rank_feature clauses for learning-to-rank.
//
// emitPagerankRankFeature selects the engine flavour:
//   - Elasticsearch emits a top-level rank_feature clause for pagerank_fea and
//     then passes "" to CalculateScores, so pagerank is counted exactly once.
//   - OpenSearch keeps pagerank scoring in the secondary CalculateScores path
//     (it passes common.PAGERANK_FLD there) and must NOT also emit a
//     rank_feature boost here, otherwise pagerank is counted twice.
func BuildRankFeatureQuery(rankFeature map[string]float64, emitPagerankRankFeature bool) []map[string]interface{} {
	if rankFeature == nil || len(rankFeature) == 0 {
		return nil
	}

	// Sort keys for deterministic query order (Go map iteration is randomized)
	keys := make([]string, 0, len(rankFeature))
	for k := range rankFeature {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var queries []map[string]interface{}
	for _, fld := range keys {
		if fld == common.PAGERANK_FLD && !emitPagerankRankFeature {
			// OpenSearch scores pagerank via CalculateScores only; skip the
			// rank_feature boost to avoid double counting.
			continue
		}
		sc := rankFeature[fld]
		field := fmt.Sprintf("%s.%s", common.TAG_FLD, fld)
		if fld == common.PAGERANK_FLD {
			// pagerank_fea is a top-level rank_feature field (the "*_fea" dynamic
			// template), not one key inside the tag_feas map.
			field = common.PAGERANK_FLD
		}
		queries = append(queries, map[string]interface{}{
			"rank_feature": map[string]interface{}{
				"field":  field,
				"linear": map[string]interface{}{},
				"boost":  sc,
			},
		})
	}
	return queries
}

func CalculateScores(chunks []map[string]interface{}, scoreColumn, pagerankField string) []map[string]interface{} {
	for i := range chunks {
		score := 0.0
		if scoreVal, ok := chunks[i][scoreColumn]; ok {
			if f, ok := ToFloat64(scoreVal); ok {
				score += f
			}
		}
		if pagerankField != "" {
			if prVal, ok := chunks[i][pagerankField]; ok {
				if f, ok := ToFloat64(prVal); ok {
					score += f
				}
			}
		}
		chunks[i]["_score"] = score
	}
	return chunks
}

// ConditionTermsList accepts typed slices as well as decoded JSON arrays so query filters keep all terms.
func ConditionTermsList(value interface{}) ([]interface{}, bool) {
	items, ok := value.([]interface{})
	if ok {
		return items, true
	}
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	if rv.Type().Elem().Kind() == reflect.Uint8 {
		// []byte is a scalar blob, not a list of ids/keywords.
		return nil, false
	}
	out := make([]interface{}, 0, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		out = append(out, rv.Index(i).Interface())
	}
	return out, true
}

// TermsFilter keeps a document selection inside a single required filter.
// Both engines default to 65,536 terms per clause. Larger selections are a
// union, independent of any should clauses used for scoring.
func TermsFilter[T any](field string, values []T) map[string]any {
	const maxTerms = 65536
	terms := func(part []T) map[string]any {
		return map[string]any{"terms": map[string]any{field: part}}
	}
	if field != "doc_id" || len(values) <= maxTerms {
		return terms(values)
	}
	var parts []any
	for part := range slices.Chunk(values, maxTerms) {
		parts = append(parts, terms(part))
	}
	return map[string]any{"bool": map[string]any{"should": parts, "minimum_should_match": 1}}
}

func CopyFields(m map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{})
	for k, v := range m {
		result[k] = v
	}
	return result
}

// DefaultChunkMapping defines the fields that cannot rely on dynamic mapping.
func DefaultChunkMapping() map[string]any {
	mapping := map[string]any{
		"settings": map[string]any{
			"number_of_shards":   1,
			"number_of_replicas": 0,
		},
		"mappings": map[string]any{
			"properties": map[string]any{
				"extra":    map[string]any{"type": "text", "index": false},
				"tag_feas": map[string]any{"type": "rank_features"},
			},
		},
	}
	AddChunkObjectMappings(mapping)
	return mapping
}

// PrepareChunkBatch validates all rows before changing the index or flushing a bulk request.
// Only inserts into dataset indices may create a missing store.
func PrepareChunkBatch(
	ctx context.Context, chunks []map[string]any, index, datasetID string,
	mappings *ChunkMappings, perform func(*http.Request) (*http.Response, error), create func() error,
) ([]map[string]any, error) {
	if index == "" {
		return nil, fmt.Errorf("index name cannot be empty")
	}
	memory := strings.HasPrefix(index, "memory_")
	docs, hasObjects, err := prepareChunkDocs(chunks, datasetID, memory)
	if err != nil || !hasObjects || memory || datasetID == "skill" || strings.HasPrefix(index, "skill_") {
		return docs, err
	}
	err = mappings.Ensure(ctx, perform, index)
	if errors.Is(err, types.ErrIndexNotFound) && strings.HasPrefix(index, "ragflow_") {
		// Another writer can win the create. Recheck the actual mapping either way.
		createErr := create()
		err = mappings.Ensure(ctx, perform, index)
		if err != nil {
			return nil, errors.Join(createErr, err)
		}
	}
	return docs, err
}

// PrepareChunkUpdate verifies object mappings without creating missing indices.
func PrepareChunkUpdate(
	ctx context.Context, fields map[string]any, index string,
	mappings *ChunkMappings, perform func(*http.Request) (*http.Response, error),
) (map[string]any, error) {
	doc, hasObjects, err := CopyChunkFields(fields)
	if err == nil && hasObjects {
		err = mappings.Ensure(ctx, perform, index)
	}
	return doc, err
}

func prepareChunkDocs(chunks []map[string]any, datasetID string, memory bool) ([]map[string]any, bool, error) {
	var hasObjects bool
	docs := make([]map[string]any, 0, len(chunks))
	for i, row := range chunks {
		if memory {
			row = MapMemoryMessageToESDoc(row)
		}
		id, _ := row["id"].(string)
		docID, _ := row["doc_id"].(string)
		if id == "" || docID == "" {
			common.Warn("Skipping chunk without doc_id or id")
			continue
		}
		doc, rowHasObjects, err := CopyChunkFields(row)
		if err != nil {
			return nil, false, fmt.Errorf("chunk %d: %w", i, err)
		}
		hasObjects = hasObjects || rowHasObjects
		doc["kb_id"] = datasetID
		if !memory && doc["available_int"] == nil {
			doc["available_int"] = 1
		}
		docs = append(docs, doc)
	}
	return docs, hasObjects, nil
}

// CopyChunkFields prepares a private copy and reports whether it contains object columns.
func CopyChunkFields(fields map[string]any) (map[string]any, bool, error) {
	var hasObjects bool
	doc := CopyFields(fields)
	for _, key := range types.ChunkObjectColumns() {
		if value, ok := doc[key]; ok {
			data, err := entity.EncodeChunkObject(value)
			if err != nil {
				return nil, false, fmt.Errorf("chunk %s: %w", key, err)
			}
			doc[key] = data
			hasObjects = true
		}
	}
	if raw, ok := FormatOrderedTagFeas(doc["tag_feas"]); ok {
		doc["tag_feas"] = raw
	}
	if v, ok := doc["extra"]; ok {
		extra, err := entity.EncodeChunkExtra(v)
		if err != nil {
			return nil, false, err
		}
		doc["extra"] = extra
	}
	return doc, hasObjects, nil
}

// Scripted updates preserve partial-document merging for nested metadata.
// Rank features and opaque objects are replaced as a unit.
const chunkPatch = `
void mergeFields(Map target, Map patch) {
  for (def entry : patch.entrySet()) {
    def key = entry.getKey();
    def value = entry.getValue();
    if (value instanceof Map && target[key] instanceof Map) {
      mergeFields(target[key], value);
    } else {
      target[key] = value;
    }
  }
}
if (params.remove instanceof String) {
  ctx._source.remove(params.remove);
} else if (params.remove instanceof Map) {
  for (def entry : params.remove.entrySet()) {
    def values = ctx._source[entry.getKey()];
    if (values instanceof List) {
      int i = values.indexOf(entry.getValue());
      if (i >= 0) { values.remove(i); }
    }
  }
}
for (def entry : params.add.entrySet()) {
  ctx._source[entry.getKey()].add(entry.getValue());
}
for (def key : params.replace) { ctx._source.remove(key); }
mergeFields(ctx._source, params.fields);
`

// prepareUpdateFields returns columns that must be replaced in full.
func prepareUpdateFields(fields map[string]any, byQuery bool) ([]string, error) {
	replace := []string{}
	for k, v := range fields {
		if slices.Contains(types.ChunkObjectColumns(), k) {
			// Validate direct patches before the generic nil filtering below.
			raw, err := entity.EncodeChunkObject(v)
			if err != nil {
				return nil, fmt.Errorf("chunk %s: %w", k, err)
			}
			fields[k] = raw
			replace = append(replace, k)
			continue
		}
		if byQuery {
			if k == "" || v == nil {
				delete(fields, k)
				continue
			}
			// Sanitizing serialized JSON would change apostrophes in metadata.
			if text, ok := v.(string); ok && k != "extra" {
				fields[k] = SanitizeString(text)
			}
		}
		if strings.HasSuffix(k, "feas") {
			replace = append(replace, k)
		}
	}
	return replace, nil
}

// ChunkUpdate consumes the private field copy prepared for a single update or a filtered query.
func ChunkUpdate(fields, query map[string]any) ([]byte, error) {
	remove := fields["remove"]
	delete(fields, "remove")
	add := map[string]string{}
	if query != nil {
		values, _ := fields["add"].(map[string]any)
		delete(fields, "add")
		for key, item := range values {
			if text, ok := item.(string); ok {
				add[key] = strings.TrimSpace(text)
			}
		}
	}
	replace, err := prepareUpdateFields(fields, query != nil)
	if err != nil {
		return nil, err
	}
	if query == nil && len(replace) == 0 && remove == nil {
		return json.Marshal(map[string]any{"doc": fields})
	}
	if len(fields) == 0 && len(add) == 0 && remove == nil {
		return nil, fmt.Errorf("no supported update fields")
	}
	params := map[string]any{"fields": fields, "replace": replace, "remove": remove, "add": add}
	body := map[string]any{"script": map[string]any{"source": chunkPatch, "params": params}}
	if query != nil {
		body["query"] = query
	}
	return json.Marshal(body)
}

// UpdateChunksByQuery checks item-level results even when HTTP reports success.
func UpdateChunksByQuery(ctx context.Context, perform func(*http.Request) (*http.Response, error), index string, query, doc map[string]any) error {
	body, err := ChunkUpdate(doc, query)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/"+url.PathEscape(index)+"/_update_by_query?refresh=true&slices=5&conflicts=proceed", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := perform(req)
	if err != nil {
		return fmt.Errorf("update chunks in %s: %w", index, err)
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("update chunks in %s: %s: %s", index, res.Status, data)
	}
	var result map[string]interface{}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return fmt.Errorf("decode update result for %s: %w", index, err)
	}
	return ValidateUpdateByQueryResult(index, result)
}

// ValidateUpdateByQueryResult checks an update_by_query response for a missing
// updated count, timeout, version conflicts, or per-document failures.
func ValidateUpdateByQueryResult(index string, result map[string]interface{}) error {
	rawUpdated, ok := result["updated"]
	if !ok || rawUpdated == nil {
		return fmt.Errorf("update result for %s missing updated count", index)
	}
	switch rawUpdated.(type) {
	case float64, int, int64, json.Number:
	default:
		return fmt.Errorf("update result for %s has invalid updated count %v", index, rawUpdated)
	}
	timedOut, _ := result["timed_out"].(bool)
	conflicts := 0
	switch c := result["version_conflicts"].(type) {
	case float64:
		conflicts = int(c)
	case int:
		conflicts = c
	case int64:
		conflicts = int(c)
	case json.Number:
		if n, err := c.Int64(); err == nil {
			conflicts = int(n)
		}
	}
	failures, _ := result["failures"].([]interface{})
	if timedOut || conflicts != 0 || len(failures) > 0 {
		return fmt.Errorf("incomplete update for %s: updated=%v timed_out=%t version_conflicts=%d failures=%d", index, rawUpdated, timedOut, conflicts, len(failures))
	}
	return nil
}

// ChunkSource preserves integer identifiers inside metadata while keeping the
// existing numeric types for scores, vectors and other dynamic columns.
type ChunkSource map[string]any

func (s *ChunkSource) UnmarshalJSON(data []byte) error {
	var row map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(&row); err != nil {
		return err
	}
	for k, v := range row {
		if entity.IsChunkObject(k) {
			obj, err := entity.DecodeChunkObject(k, v)
			if err != nil {
				return fmt.Errorf("chunk %s: %w", k, err)
			}
			if obj == nil {
				delete(row, k)
			} else {
				row[k] = obj
			}
		} else if k != "message_id" && k != "source_id" {
			row[k] = chunkJSONValue(v)
		}
	}
	*s = row
	return nil
}

func FormatOrderedTagFeas(v any) (json.RawMessage, bool) {
	if v == nil {
		return nil, false
	}
	if raw, ok := v.(json.RawMessage); ok {
		return raw, true
	}
	if marshaler, ok := v.(json.Marshaler); ok {
		b, err := marshaler.MarshalJSON()
		if err == nil {
			return json.RawMessage(b), true
		}
	}
	type tagWeight struct {
		name  string
		score float64
		value any // Marshal the original number to preserve integer precision.
	}
	var weights []tagWeight
	switch m := v.(type) {
	case map[string]int:
		weights = make([]tagWeight, 0, len(m))
		for name, value := range m {
			weights = append(weights, tagWeight{name, float64(value), value})
		}
	case map[string]float64:
		weights = make([]tagWeight, 0, len(m))
		for name, value := range m {
			weights = append(weights, tagWeight{name, value, value})
		}
	case map[string]any:
		weights = make([]tagWeight, 0, len(m))
		for name, value := range m {
			if n, ok := value.(json.Number); ok {
				if score, err := n.Float64(); err == nil {
					weights = append(weights, tagWeight{name, score, n})
				}
			} else if score, ok := ToFloat64(value); ok {
				weights = append(weights, tagWeight{name, score, value})
			}
		}
	default:
		return nil, false
	}

	sort.Slice(weights, func(i, j int) bool {
		if weights[i].score != weights[j].score {
			return weights[i].score > weights[j].score
		}
		return weights[i].name < weights[j].name
	})

	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, weight := range weights {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, _ := json.Marshal(weight.name)
		value, err := json.Marshal(weight.value)
		if err != nil {
			return nil, false
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(value)
	}
	buf.WriteByte('}')
	return json.RawMessage(buf.Bytes()), true
}

func GetChunkScore(chunk map[string]interface{}) float64 {
	if v, ok := chunk["_score"].(float64); ok {
		return v
	}
	if v, ok := chunk["SCORE"].(float64); ok {
		return v
	}
	if v, ok := chunk["SIMILARITY"].(float64); ok {
		return v
	}
	return 0.0
}

// GetDefaultSkillMapping returns the fallback skill-index mapping. vf selects
// the vector flavour: Elasticsearch uses dense_vector/dims/similarity with no
// index.knn setting, OpenSearch uses knn_vector/dimension/space_type and sets
// index.knn=true (OpenSearch rejects dense_vector mappings).
func GetDefaultSkillMapping(vf VectorFieldSpec) map[string]interface{} {
	settings := map[string]interface{}{
		"number_of_shards":   1,
		"number_of_replicas": 0,
		"refresh_interval":   "1000ms",
	}
	if vf.IndexKnnbool {
		// OpenSearch requires index.knn=true for knn_vector; the original
		// per-engine mapping nested every index setting under settings.index.
		settings = map[string]interface{}{
			"index": map[string]interface{}{
				"number_of_shards":   1,
				"number_of_replicas": 0,
				"refresh_interval":   "1000ms",
				"knn":                true,
			},
		}
	}

	// Vector columns follow the shared "q_<dim>_vec" convention. The only
	// engine-specific part is the mapping syntax, injected through vf.
	vectorDims := []int{4096, 3584, 3072, 2560, 2048, 1536, 1024, 768, 512, 384, 256}
	properties := map[string]interface{}{
		"skill_id": map[string]interface{}{
			"type":  "keyword",
			"store": true,
		},
		"name": map[string]interface{}{
			"type":  "text",
			"index": false,
			"store": true,
		},
		"name_tks": map[string]interface{}{
			"type":     "text",
			"analyzer": "whitespace",
			"store":    true,
		},
		"tags": map[string]interface{}{
			"type":  "text",
			"index": false,
			"store": true,
		},
		"tags_tks": map[string]interface{}{
			"type":     "text",
			"analyzer": "whitespace",
			"store":    true,
		},
		"description": map[string]interface{}{
			"type":  "text",
			"index": false,
			"store": true,
		},
		"description_tks": map[string]interface{}{
			"type":     "text",
			"analyzer": "whitespace",
			"store":    true,
		},
		"content": map[string]interface{}{
			"type":  "text",
			"index": false,
			"store": true,
		},
		"content_tks": map[string]interface{}{
			"type":     "text",
			"analyzer": "whitespace",
			"store":    true,
		},
		"version": map[string]interface{}{
			"type":  "keyword",
			"store": true,
		},
		"status": map[string]interface{}{
			"type":  "keyword",
			"store": true,
		},
		"create_time": map[string]interface{}{
			"type":  "long",
			"store": true,
		},
		"update_time": map[string]interface{}{
			"type":  "long",
			"store": true,
		},
	}
	for _, dim := range vectorDims {
		properties[common.VectorColumnName(dim)] = map[string]interface{}{
			"type":     vf.Type,
			vf.DimsKey: dim,
			"index":    true,
			vf.SimKey:  vf.SimValue,
		}
	}

	return map[string]interface{}{
		"settings": settings,
		"mappings": map[string]interface{}{
			"dynamic":    false,
			"properties": properties,
		},
	}
}

// GetMemoryMessageMapping returns the memory-message index mapping. vf selects
// the vector flavour: Elasticsearch uses dense_vector with no index.knn setting,
// OpenSearch uses knn_vector and must set settings.index.knn=true (otherwise
// the knn_vector field cannot be created).
func GetMemoryMessageMapping(vectorSize int, vf VectorFieldSpec) map[string]interface{} {
	vectorField := MemoryMessageVectorField(vectorSize)
	settings := map[string]interface{}{
		"number_of_shards":   1,
		"number_of_replicas": 0,
	}
	if vf.IndexKnnbool {
		settings["index"] = map[string]interface{}{
			"knn": true,
		}
	}
	properties := MemoryMessageBaseProperties()
	properties[vectorField] = MemoryMessageVectorProperty(vectorSize, vf)
	for name, property := range MemoryMessageExtraProperties() {
		properties[name] = property
	}
	return map[string]interface{}{
		"settings": settings,
		"mappings": map[string]interface{}{
			"properties": properties,
		},
	}
}

// MemoryMessageBaseProperties is the conversation envelope every memory row
// carries, independent of the vector width. It is separate from the mapping
// factory so an index that already exists can be told which of these columns it
// is missing: a memory index created before a column joined the envelope
// otherwise never gains it, and the first write leaves the type to dynamic
// mapping (a date string with a space becomes text, which then cannot be turned
// into a date in place). The vector field and MemoryMessageExtraProperties are
// added by the callers that own them.
func MemoryMessageBaseProperties() map[string]interface{} {
	return map[string]interface{}{
		"id": map[string]interface{}{
			"type": "keyword",
		},
		"doc_id": map[string]interface{}{
			"type": "keyword",
		},
		"kb_id": map[string]interface{}{
			"type": "keyword",
		},
		"memory_id": map[string]interface{}{
			"type": "keyword",
		},
		"user_id": map[string]interface{}{
			"type": "keyword",
		},
		"agent_id": map[string]interface{}{
			"type": "keyword",
		},
		"session_id": map[string]interface{}{
			"type": "keyword",
		},
		"message_id": map[string]interface{}{
			"type": "long",
		},
		"source_id": map[string]interface{}{
			"type": "long",
		},
		"message_type_kwd": map[string]interface{}{
			"type": "keyword",
		},
		"status_int": map[string]interface{}{
			"type": "integer",
		},
		"content_ltks": map[string]interface{}{
			"type":     "text",
			"analyzer": "whitespace",
		},
		"tokenized_content_ltks": map[string]interface{}{
			"type":     "text",
			"analyzer": "whitespace",
		},
		"valid_at": map[string]interface{}{
			"type":   "date",
			"format": "yyyy-MM-dd HH:mm:ss||strict_date_optional_time||epoch_millis",
		},
		"invalid_at": map[string]interface{}{
			"type":   "date",
			"format": "yyyy-MM-dd HH:mm:ss||strict_date_optional_time||epoch_millis",
		},
		// When the conversation said the row, as opposed to valid_at, which is
		// when the statement happened.
		"mentioned_at": map[string]interface{}{
			"type":   "date",
			"format": "yyyy-MM-dd HH:mm:ss||strict_date_optional_time||epoch_millis",
		},

		"forget_at": map[string]interface{}{
			"type":   "date",
			"format": "yyyy-MM-dd HH:mm:ss||strict_date_optional_time||epoch_millis",
		},
	}
}

// MemoryMessageExtraProperties are the scheme-neutral storage fields a memory
// row carries beyond the conversation envelope. Every memory pipeline and the
// consolidation pass that merges its rows share them:
//
//	consolidated_at  when the consolidation pass processed the row.
//	fact_type_kwd    world | experience | observation, written once by the
//	                 writer instead of being re-derived from meta.
//	meta             JSON state of the row (observation id/key/evidence and
//	                 whatever a future pipeline needs). It is never filtered
//	                 server-side, so it never needs a column of its own.
//
// fact_type_kwd is a column because it is the first axis of the consolidation
// merge partition: with it, a pass can ask the engine for one partition instead
// of reading every row and filtering in Go. The partition's second axis (the
// statement/procedure shape) rides on message_type, which is a column too.
//
// They are declared once here so the index mapping and the incremental mapping
// update of an existing memory index cannot drift apart.
func MemoryMessageExtraProperties() map[string]interface{} {
	dateField := func() map[string]interface{} {
		return map[string]interface{}{
			"type":   "date",
			"format": "yyyy-MM-dd HH:mm:ss||strict_date_optional_time||epoch_millis",
		}
	}
	return map[string]interface{}{
		"meta": map[string]interface{}{
			"doc_values": false, // Long turn offsets are read only from _source.
			"type":       "keyword",
			"index":      false,
		},
		"fact_type_kwd": map[string]interface{}{
			"type": "keyword",
		},
		"consolidated_at": dateField(),
		// consolidation_failed_at marks a row the pass could not merge, so a
		// retry skips it and an operator can find it. One column carries the mark
		// because existence is the whole signal: counting uses `exists` and the
		// reset clears by `must_not exists`, so no numeric companion is kept.
		"consolidation_failed_at": dateField(),
		// Numeric companions of valid_at / invalid_at. They exist so an as-of or
		// window query is a range on a number, which every engine can push down;
		// the display strings need a date parser on one engine and nothing on
		// another. A row that never expires carries the far-future sentinel.
		"valid_at_flt":   map[string]interface{}{"type": "double"},
		"invalid_at_flt": map[string]interface{}{"type": "double"},
		// The event's own window, kept apart from valid_at/invalid_at: those
		// answer "is this still the current state", these answer "when did it
		// happen" (an ended event is still a true statement about the past). They
		// are declared here rather than in the envelope so an existing memory
		// index gains them through the incremental mapping update, not only a
		// freshly created one.
		"occurred_start": dateField(),
		"occurred_end":   dateField(),
		// Numeric companions of the occurrence window, for the same reason: a
		// "what happened between X and Y" question is a range pushdown.
		"occurred_start_flt": map[string]interface{}{"type": "double"},
		"occurred_end_flt":   map[string]interface{}{"type": "double"},
	}
}

func IsASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func IsLatinKeyword(keyword string) bool {
	for _, r := range keyword {
		if !unicode.In(r, unicode.Latin) {
			return false
		}
	}
	return keyword != ""
}

// LoadSkillMapping reads the engine-specific skill-index mapping file. The
// caller must pass the correct file for its engine (conf/skill_es_mapping.json
// for Elasticsearch, conf/skill_os_mapping.json for OpenSearch) together with
// the matching vf: OpenSearch rejects the dense_vector syntax in the ES file,
// so the loader must never silently substitute one engine's file or default
// for the other. When the file is missing the engine-correct default mapping
// (built from vf) is returned as a graceful fallback, preserving the original
// per-engine behaviour; a parse error is still surfaced as an error.
func LoadSkillMapping(filename string, vf VectorFieldSpec) (map[string]interface{}, error) {
	base := filepath.Base(filename)
	possiblePaths := []string{
		filename,
		"../conf/" + base,
		"/app/conf/" + base,
	}

	var data []byte
	var err error
	for _, path := range possiblePaths {
		data, err = os.ReadFile(path)
		if err == nil {
			break
		}
	}

	if err != nil {
		// File missing: fall back to the engine-correct default rather than
		// erroring, matching the original per-engine behaviour. The default is
		// built from vf so it carries the correct vector flavour.
		return GetDefaultSkillMapping(vf), nil
	}

	var mapping map[string]interface{}
	if err := json.Unmarshal(data, &mapping); err != nil {
		return nil, fmt.Errorf("failed to parse skill mapping %q: %w", filename, err)
	}

	return mapping, nil
}

func LowerCaseQueryText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	inQuote := false
	escaped := false
	for i := 0; i < len(text); {
		c := text[i]
		if escaped {
			b.WriteByte(c)
			escaped = false
			i++
			continue
		}
		switch {
		case c == '\\':
			b.WriteByte(c)
			escaped = true
			i++
		case c == '"':
			inQuote = !inQuote
			b.WriteByte(c)
			i++
		case IsASCIILetter(c):
			j := i
			for j < len(text) && IsASCIILetter(text[j]) {
				j++
			}
			word := text[i:j]
			if !inQuote && queryStringOperators[word] {
				b.WriteString(word)
			} else {
				b.WriteString(strings.ToLower(word))
			}
			i = j
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String()
}

func MapMemoryMessageESConditionFields(condition map[string]interface{}) map[string]interface{} {
	mapped := make(map[string]interface{}, len(condition))
	for k, v := range condition {
		mapped[MapMemoryMessageESField(k, false)] = v
	}
	return mapped
}

// MapMemoryMessageESExclusions maps the logical field names inside a must_not
// value onto the memory message index's stored names. The value is either one
// condition map or the list form, whose elements are negated independently; the
// exists operand names a field, so it is mapped as well.
func MapMemoryMessageESExclusions(value interface{}) interface{} {
	switch exclusions := value.(type) {
	case map[string]interface{}:
		mapped := make(map[string]interface{}, len(exclusions))
		for k, operand := range exclusions {
			if field, ok := operand.(string); ok && k == "exists" {
				mapped[k] = MapMemoryMessageESField(field, false)
				continue
			}
			mapped[MapMemoryMessageESField(k, false)] = operand
		}
		return mapped
	case []interface{}:
		mapped := make([]interface{}, len(exclusions))
		for i, item := range exclusions {
			mapped[i] = MapMemoryMessageESExclusions(item)
		}
		return mapped
	case []map[string]interface{}:
		mapped := make([]interface{}, len(exclusions))
		for i, item := range exclusions {
			mapped[i] = MapMemoryMessageESExclusions(item)
		}
		return mapped
	}
	return value
}

// NumericRangeClause turns {"field": {"gte": x, "lt": y}} into the range clause
// both document engines accept. Only the comparison operators are rendered, so a
// filter carrying anything else cannot silently turn into a match-all. Callers
// pass the already-mapped storage field name.
func NumericRangeClause(field string, value interface{}) (map[string]interface{}, bool) {
	bounds, ok := value.(map[string]interface{})
	if !ok || len(bounds) == 0 {
		return nil, false
	}
	body := make(map[string]interface{}, len(bounds))
	for op, raw := range bounds {
		switch op {
		case "gte", "gt", "lte", "lt":
			if number, ok := RangeBoundNumber(raw); ok {
				body[op] = number
			}
		}
	}
	if len(body) == 0 {
		return nil, false
	}
	return map[string]interface{}{"range": map[string]interface{}{field: body}}, true
}

// RangeBoundNumber reads one comparison bound. Integers arrive as float64 from
// JSON, but service callers pass Go ints too.
func RangeBoundNumber(value interface{}) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int32:
		return float64(typed), true
	case int64:
		return float64(typed), true
	}
	return 0, false
}

func MapMemoryMessageESField(field string, useTokenizedContent bool) string {
	name := field
	boost := ""
	if base, suffix, ok := strings.Cut(field, "^"); ok {
		name = base
		boost = "^" + suffix
	}

	switch name {
	case "message_type":
		name = "message_type_kwd"
	case "fact_type":
		name = "fact_type_kwd"
	case "status":
		name = "status_int"
	case "content":
		if useTokenizedContent {
			name = "tokenized_content_ltks"
		} else {
			name = "content_ltks"
		}
	}
	return name + boost
}

func MapMemoryMessageESFields(fields []string, useTokenizedContent bool) []string {
	if len(fields) == 0 {
		return fields
	}
	mapped := make([]string, 0, len(fields))
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		mappedField := MapMemoryMessageESField(field, useTokenizedContent)
		if _, ok := seen[mappedField]; ok {
			continue
		}
		seen[mappedField] = struct{}{}
		mapped = append(mapped, mappedField)
	}
	return mapped
}

func MapMemoryMessageESUpdateFields(newValue map[string]interface{}) map[string]interface{} {
	doc := make(map[string]interface{}, len(newValue))
	for k, v := range newValue {
		switch k {
		case "remove", "add":
			doc[k] = v
		default:
			doc[MapMemoryMessageESField(k, false)] = v
		}
	}
	// Writing content must refresh tokenized_content_ltks before the update.
	if content, ok := newValue["content"].(string); ok {
		doc["tokenized_content_ltks"] = TokenizeMemoryMessageContent(content)
	}
	return doc
}

func MapMemoryMessageToESDoc(message map[string]interface{}) map[string]interface{} {
	doc := make(map[string]interface{}, len(message)+2)
	for k, v := range message {
		switch k {
		case "message_type":
			doc["message_type_kwd"] = v
		case "fact_type":
			doc["fact_type_kwd"] = v
		case "status":
			doc["status_int"] = MemoryMessageStatusInt(v)
		case "content":
			content, _ := v.(string)
			doc["content_ltks"] = content
			doc["tokenized_content_ltks"] = TokenizeMemoryMessageContent(content)
		default:
			doc[k] = v
		}
	}
	return doc
}

func MapSkillSearchFields(fields []string) []string {
	mapped := make([]string, 0, len(fields))
	for _, field := range fields {
		name, boost, hasBoost := strings.Cut(field, "^")
		switch name {
		case "name":
			name = "name_tks"
		case "tags":
			name = "tags_tks"
		case "description":
			name = "description_tks"
		case "content":
			name = "content_tks"
		}
		if hasBoost {
			mapped = append(mapped, name+"^"+boost)
		} else {
			mapped = append(mapped, name)
		}
	}
	return mapped
}

func MemoryMessageStatusBool(value interface{}) bool {
	switch v := value.(type) {
	case bool:
		return v
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	case json.Number:
		n, err := v.Int64()
		return err == nil && n != 0
	case string:
		return v != "" && v != "0" && !strings.EqualFold(v, "false")
	default:
		return false
	}
}

func MemoryMessageStatusInt(value interface{}) int {
	if MemoryMessageStatusBool(value) {
		return 1
	}
	return 0
}

func MemoryMessageVectorField(vectorSize int) string {
	return common.VectorColumnName(vectorSize)
}

// MemoryMessageVectorProperty returns the vector mapping property for the
// memory-message index. vf selects the engine flavour (dense_vector for
// Elasticsearch, knn_vector for OpenSearch).
func MemoryMessageVectorProperty(vectorSize int, vf VectorFieldSpec) map[string]interface{} {
	return map[string]interface{}{
		"type":     vf.Type,
		vf.DimsKey: vectorSize,
		"index":    true,
		vf.SimKey:  vf.SimValue,
	}
}

// SkillVectorProperty returns the vector mapping property for a skill index.
func SkillVectorProperty(vectorSize int, vf VectorFieldSpec) map[string]interface{} {
	return MemoryMessageVectorProperty(vectorSize, vf)
}

// DecodeChunkResponse preserves the JSON digits of memory IDs until the
// source fields can be normalized as integers.
func DecodeChunkResponse(r io.Reader, dst any, indices []string) error {
	decoder := json.NewDecoder(r)
	for _, index := range indices {
		if strings.HasPrefix(index, "memory_") {
			decoder.UseNumber()
			break
		}
	}
	return decoder.Decode(dst)
}

func NormalizeMemoryMessageChunks(chunks []map[string]interface{}) {
	for _, chunk := range chunks {
		for key, val := range chunk {
			if key == "message_id" || key == "source_id" {
				if number, ok := val.(json.Number); ok {
					if id, err := number.Int64(); err == nil {
						chunk[key] = id
						continue
					}
				}
			}
			val = chunkJSONValue(val)
			if memoryMessageVectorFieldRE.MatchString(key) {
				chunk["content_embed"] = val
				delete(chunk, key)
			} else {
				chunk[key] = val
			}
		}
		if val, ok := chunk["message_type_kwd"]; ok {
			chunk["message_type"] = val
			delete(chunk, "message_type_kwd")
		}
		if val, ok := chunk["fact_type_kwd"]; ok {
			chunk["fact_type"] = val
			delete(chunk, "fact_type_kwd")
		}
		if val, ok := chunk["status_int"]; ok {
			chunk["status"] = MemoryMessageStatusBool(val)
			delete(chunk, "status_int")
		}
		if val, ok := chunk["content_ltks"]; ok {
			chunk["content"] = val
			delete(chunk, "content_ltks")
		}
	}
}

// chunkJSONValue keeps the usual float64 representation for non-ID
// numbers, including vector components and numeric validity companions.
func chunkJSONValue(value any) any {
	switch val := value.(type) {
	case json.Number:
		if number, err := val.Float64(); err == nil {
			return number
		}
	case []interface{}:
		for i, item := range val {
			val[i] = chunkJSONValue(item)
		}
	case map[string]interface{}:
		for key, item := range val {
			val[key] = chunkJSONValue(item)
		}
	}
	return value
}

func ParseMemoryMessageVectorSize(field string) (int, bool) {
	if !memoryMessageVectorFieldRE.MatchString(field) {
		return 0, false
	}
	dim, ok := common.VectorColumnDim(field)
	if !ok || dim <= 0 {
		return 0, false
	}
	return dim, true
}

// MapMemoryMentionedAtSort uses the sortable subfield in older memory indices
// that dynamically mapped mentioned_at as text. The date mapping in new
// indices already has doc values on the field itself.
func MapMemoryMentionedAtSort(ctx context.Context, index string, sortFields []map[string]interface{}, properties func(context.Context, string) (map[string]interface{}, error)) error {
	for _, field := range sortFields {
		sortOrder, ok := field["mentioned_at"]
		if !ok {
			continue
		}
		mapping, err := properties(ctx, index)
		if err != nil {
			return err
		}
		mentionedAt, _ := mapping["mentioned_at"].(map[string]interface{})
		if mentionedAt["type"] != "text" {
			return nil
		}
		fields, _ := mentionedAt["fields"].(map[string]interface{})
		keyword, _ := fields["keyword"].(map[string]interface{})
		if keyword["type"] != "keyword" {
			return fmt.Errorf("memory index %s maps mentioned_at as text without a keyword subfield", index)
		}
		delete(field, "mentioned_at")
		field["mentioned_at.keyword"] = sortOrder
		return nil
	}
	return nil
}

func ParseOrderByExpr(orderBy *types.OrderByExpr) []map[string]interface{} {
	if orderBy == nil || len(orderBy.Fields) == 0 {
		return nil
	}

	var result []map[string]interface{}
	for _, field := range orderBy.Fields {
		direction := "asc"
		if field.Type == types.SortDesc {
			direction = "desc"
		}

		// The logical id is supplied by _id, which Elasticsearch cannot sort
		// on by default. The stored id can be sorted when the caller explicitly
		// requests it for an index that maps id as a keyword.
		if field.Field == "id" && !field.Stored {
			continue
		}

		// Special handling for page_num_int and top_int
		if field.Field == "page_num_int" || field.Field == "top_int" {
			result = append(result, map[string]interface{}{
				field.Field: map[string]interface{}{
					"order":         direction,
					"unmapped_type": "float",
					"mode":          "avg",
					"numeric_type":  "double",
				},
			})
		} else if strings.HasSuffix(field.Field, "_int") || strings.HasSuffix(field.Field, "_flt") {
			// Fields ending with _int or _flt
			result = append(result, map[string]interface{}{
				field.Field: map[string]interface{}{
					"order":         direction,
					"unmapped_type": "float",
				},
			})
		} else if field.Field == "_score" || field.Field == "score" {
			result = append(result, map[string]interface{}{
				"_score": direction,
			})
		} else {
			// Default: unmapped_type = keyword
			result = append(result, map[string]interface{}{
				field.Field: map[string]interface{}{
					"order":         direction,
					"unmapped_type": "keyword",
				},
			})
		}
	}

	return result
}

func SortByFields(chunks []map[string]interface{}, expr *types.OrderByExpr) []map[string]interface{} {
	if expr == nil || len(expr.Fields) == 0 {
		return chunks
	}
	sort.SliceStable(chunks, func(i, j int) bool {
		for _, field := range expr.Fields {
			vi, oki := chunks[i][field.Field]
			vj, okj := chunks[j][field.Field]
			if !oki || !okj {
				// Missing field sorts before a present one.
				if !oki && !okj {
					continue
				}
				return !oki
			}
			// Compare the two values and derive a stable equality key. The raw
			// interface{} equality test below would panic on uncomparable types
			// ([]interface{}, map from ES source), so the equality check always
			// runs on string forms instead.
			var less bool
			var keyI, keyJ string
			if fi, ei := ToFloat64(vi); ei {
				if fj, ej := ToFloat64(vj); ej {
					less = fi < fj
				} else {
					less = false // numeric before non-numeric
				}
				keyI, keyJ = fmt.Sprintf("%v", vi), fmt.Sprintf("%v", vj)
			} else {
				si, siOk := vi.(string)
				sj, sjOk := vj.(string)
				if siOk && sjOk {
					less = si < sj
					keyI, keyJ = si, sj
				} else {
					keyI, keyJ = fmt.Sprintf("%v", vi), fmt.Sprintf("%v", vj)
					less = keyI < keyJ
				}
			}
			if keyI != keyJ {
				if field.Type == types.SortDesc {
					return !less
				}
				return less
			}
		}
		return false
	})
	return chunks
}

func MergeRegexpHits(perIndex [][]map[string]interface{}, maxResults int, sortExpr *types.OrderByExpr) []map[string]interface{} {
	if sortExpr != nil && len(sortExpr.Fields) > 0 {
		merged := make([]map[string]interface{}, 0, maxResults)
		for _, chunks := range perIndex {
			merged = append(merged, chunks...)
		}
		merged = SortByFields(merged, sortExpr)
		if len(merged) > maxResults {
			merged = merged[:maxResults]
		}
		return merged
	}
	merged := make([]map[string]interface{}, 0, maxResults)
	for i := 0; len(merged) < maxResults; i++ {
		advanced := false
		for _, chunks := range perIndex {
			if i >= len(chunks) {
				continue
			}
			advanced = true
			merged = append(merged, chunks[i])
			if len(merged) == maxResults {
				return merged
			}
		}
		if !advanced {
			break
		}
	}
	return merged
}

func SortByScore(chunks []map[string]interface{}, limit int) []map[string]interface{} {
	if len(chunks) == 0 {
		return chunks
	}

	// Stable: the reference does not re-sort at all, so ties keep the order ES
	// returned them in.
	sort.SliceStable(chunks, func(i, j int) bool {
		scoreI := GetChunkScore(chunks[i])
		scoreJ := GetChunkScore(chunks[j])
		return scoreI > scoreJ
	})

	// Limit
	if len(chunks) > limit && limit > 0 {
		chunks = chunks[:limit]
	}

	return chunks
}

func SortValuesEqual(a, b []interface{}) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func ToFloat64(v interface{}) (float64, bool) {
	switch val := v.(type) {
	case float64:
		return val, true
	case float32:
		return float64(val), true
	case int:
		return float64(val), true
	case int64:
		return float64(val), true
	}
	return 0, false
}

func TokenizeMemoryMessageContent(content string) string {
	tokenized, err := tokenizer.Tokenize(content)
	if err != nil {
		// The field is searched with whitespace analysis and the query side is
		// lower-cased before it reaches the engine, so the fallback has to be
		// lower-cased too: storing the raw sentence silently made every
		// capitalised token unmatchable.
		common.Warn("memory message tokenize failed, storing lower-cased content", zap.Error(err))
		return strings.ToLower(strings.Join(strings.Fields(content), " "))
	}
	fine, err := tokenizer.FineGrainedTokenize(tokenized)
	if err != nil {
		common.Warn("memory message fine-grained tokenize failed, storing coarse tokens", zap.Error(err))
		return tokenized
	}
	return fine
}

type shardStatus struct {
	Failed *int `json:"failed"`
}

// RefreshChunkIndex makes pending bulk writes visible to snapshots and cleanup.
func RefreshChunkIndex(ctx context.Context, perform func(*http.Request) (*http.Response, error), index string) error {
	if index == "" {
		return fmt.Errorf("missing chunk index")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/"+url.PathEscape(index)+"/_refresh", nil)
	if err != nil {
		return err
	}
	res, err := perform(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var result struct {
		Shards shardStatus `json:"_shards"`
		Error  struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return fmt.Errorf("refresh chunk index %s: %w", index, err)
	}
	if res.StatusCode == http.StatusNotFound && result.Error.Type == "index_not_found_exception" {
		return nil
	}
	if res.StatusCode != http.StatusOK || result.Shards.Failed == nil || *result.Shards.Failed != 0 {
		return fmt.Errorf("incomplete refresh of chunk index %s (HTTP %d)", index, res.StatusCode)
	}
	return nil
}

// IsIndexNotFoundBody reports whether a 404 search error body carries an
// index_not_found_exception (as opposed to an unrelated 404).
func IsIndexNotFoundBody(body []byte) bool {
	var failure struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	return json.Unmarshal(body, &failure) == nil && failure.Error.Type == "index_not_found_exception"
}

// MergeHitFields copies values Elasticsearch returns only under the hit's
// `fields` projection (dense_vector on ES 9.x, where _source drops them) into
// the chunk. _source wins on duplicate keys, and the extra array level around
// a vector value ([[v1, v2, ...]]) is unwrapped.
func MergeHitFields(chunk, fields map[string]interface{}) {
	for name, value := range fields {
		if _, ok := chunk[name]; ok {
			continue
		}
		if values, ok := value.([]interface{}); ok && len(values) == 1 {
			if _, nested := values[0].([]interface{}); nested {
				value = values[0]
			}
		}
		chunk[name] = value
	}
}
