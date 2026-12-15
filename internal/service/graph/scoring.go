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
	"bytes"
	"cmp"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/tokenizer"
)

// Only the final top-N spans knowledge bases. Choose display rows and
// collect path evidence independently: a winning row may have no paths.
func rankGraph(entities []KGEntity, relations []KGRelation, types typeHits, entTopN, relTopN int) ([]ScoredEntity, []ScoredRelation) {
	paths := AnalyzeNHopPaths(entities)
	return rankEntities(entities, types, entTopN), rankRelations(relations, types, paths, relTopN)
}

type typeHits map[entityKey]struct{}

func (hits typeHits) contains(key entityKey) bool {
	_, ok := hits[key]
	return ok
}

func rankEntities(entities []KGEntity, types typeHits, topN int) []ScoredEntity {
	best := make(map[entityKey]ScoredEntity)
	for _, e := range entities {
		key := entityKey{e.KBID, common.NormalizeGraphName(e.Name)}
		score := graphScore(e.Similarity, e.PageRank)
		if types.contains(key) {
			score *= 2
		}
		if prev, ok := best[key]; ok {
			order := cmp.Or(compareHits(score, prev.Score, e.Description, prev.Description), cmp.Compare(e.Name, prev.Entity))
			if order >= 0 {
				continue
			}
		}
		best[key] = ScoredEntity{KBID: e.KBID, Entity: e.Name, Score: score, Description: e.Description}
	}
	ranked := slices.SortedFunc(maps.Values(best), func(a, b ScoredEntity) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Entity, b.Entity), cmp.Compare(a.KBID, b.KBID))
	})
	return ranked[:min(topN, len(ranked))]
}

func (hits typeHits) relationFactor(edge Edge) float64 {
	factor := 1.0
	if hits.contains(entityKey{edge.KBID, edge.From}) {
		factor++
	}
	if hits.contains(entityKey{edge.KBID, edge.To}) {
		factor++
	}
	return factor
}

func rankRelations(relations []KGRelation, types typeHits, paths map[Edge]KGRelation, topN int) []ScoredRelation {
	best := make(map[Edge]ScoredRelation)
	for _, r := range relations {
		edge := Edge{KBID: r.KBID, From: common.NormalizeGraphName(r.From), To: common.NormalizeGraphName(r.To)}
		score := graphScore(r.Sim, r.PageRank) * (types.relationFactor(edge) + paths[edge].Sim)
		if prev, ok := best[edge]; ok {
			order := cmp.Or(compareHits(score, prev.Score, r.Description, prev.Description), cmp.Compare(r.From, prev.From), cmp.Compare(r.To, prev.To))
			if order >= 0 {
				continue
			}
		}
		best[edge] = ScoredRelation{KBID: r.KBID, From: r.From, To: r.To, Score: score, Description: r.Description}
	}
	// Path-only edges start with the decayed similarity; a path must not
	// also boost its own score.
	for edge, path := range paths {
		if _, ok := best[edge]; !ok {
			score := graphScore(path.Sim, path.PageRank) * types.relationFactor(edge)
			best[edge] = ScoredRelation{KBID: edge.KBID, From: path.From, To: path.To, Score: score}
		}
	}
	ranked := slices.SortedFunc(maps.Values(best), func(a, b ScoredRelation) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To), cmp.Compare(a.KBID, b.KBID))
	})
	return ranked[:min(topN, len(ranked))]
}

// Prefer higher scores, then nonempty descriptions. Break remaining ties
// lexically so backend row order cannot change the summary.
func compareHits(a, b float64, descA, descB string) int {
	if a != b {
		return cmp.Compare(b, a)
	}
	emptyA := strings.TrimSpace(extractDescription(descA)) == ""
	emptyB := strings.TrimSpace(extractDescription(descB)) == ""
	if emptyA != emptyB {
		if emptyA {
			return 1
		}
		return -1
	}
	return strings.Compare(descA, descB)
}

// AnalyzeNHopPaths counts a path once per source entity, using the best
// similarity of the rows carrying it and the maximum weight at each hop.
// Different paths sharing a prefix still contribute independently.
func AnalyzeNHopPaths(entities []KGEntity) map[Edge]KGRelation {
	type pathHit struct {
		source entityKey
		names  []string
		NhopEntity
		sim float64
	}
	var paths []pathHit
	for _, e := range entities {
		if len(e.NhopEnts) == 0 {
			continue
		}
		key := entityKey{e.KBID, common.NormalizeGraphName(e.Name)}
		for _, path := range e.NhopEnts {
			if len(path.Path) > 1 {
				names := make([]string, len(path.Path))
				for i, name := range path.Path {
					names[i] = common.NormalizeGraphName(name)
				}
				paths = append(paths, pathHit{key, names, path, e.Similarity})
			}
		}
	}
	// Group identical paths, strongest first. A stable traversal also keeps
	// floating-point sums independent of the engine's ordering.
	slices.SortFunc(paths, func(a, b pathHit) int {
		return cmp.Or(
			cmp.Compare(a.source.KBID, b.source.KBID), cmp.Compare(a.source.Name, b.source.Name),
			slices.Compare(a.names, b.names), cmp.Compare(b.sim, a.sim), slices.Compare(a.Path, b.Path),
		)
	})
	scores := make(map[Edge]KGRelation)
	for n, path := range paths {
		duplicate := n > 0 && path.source == paths[n-1].source && slices.Equal(path.names, paths[n-1].names)
		for i := 0; i+1 < len(path.Path); i++ {
			edge := Edge{KBID: path.source.KBID, From: path.names[i], To: path.names[i+1]}
			if edge.From == "" || edge.To == "" {
				continue
			}
			score, exists := scores[edge]
			if !exists {
				score.KBID, score.From, score.To = edge.KBID, path.Path[i], path.Path[i+1]
			}
			if !duplicate {
				score.Sim += path.sim / (2 + float64(i))
			}
			if i < len(path.Weights) {
				score.PageRank = max(score.PageRank, path.Weights[i])
			}
			scores[edge] = score
		}
	}
	return scores
}

// Compiled graph rows omit rank_flt and weight_int. Some engines return
// zero for those columns. Only a positive weight should scale similarity.
func graphScore(similarity, weight float64) float64 {
	if weight > 0 {
		return similarity * weight
	}
	return similarity
}

// NumTokensFromString estimates the number of tokens in a string.
// Delegates to the shared implementation in the parent service package.
func NumTokensFromString(s string) int {
	return tokenizer.NumTokensFromString(s)
}

// TrimContentToTokenLimit truncates s to at most limit tokens.
// Delegates to the shared implementation in the tokenizer package.
func TrimContentToTokenLimit(s string, limit int) string {
	return tokenizer.TrimContentToTokenLimit(s, limit)
}

// formatCSVLine formats fields as a single CSV record with trailing newline.
// Handles commas, quotes, and newlines in field values correctly — unlike fmt.Sprintf.
// Matches Python: pd.DataFrame(...).to_csv() quoting behavior.
func formatCSVLine(fields ...string) string {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write(fields)
	w.Flush()
	return buf.String()
}

func chunkScore(chunk map[string]any) float64 {
	if score, ok := common.ToFloat(chunk["_score"]); ok {
		return score
	}
	score, _ := common.ToFloat(chunk["score"])
	return score
}

// FilterChunksByScore filters chunks where _score >= threshold.
// Chunks missing _score are treated as score=0.
// Pure function — no I/O, no external dependencies.
// Matches Python: _ent_info_from_ and _relation_info_from_ sim_thr filtering.
func FilterChunksByScore(chunks []map[string]interface{}, threshold float64) []map[string]interface{} {
	if threshold <= 0 || len(chunks) == 0 {
		return chunks
	}
	result := make([]map[string]interface{}, 0, len(chunks))
	for _, chunk := range chunks {
		if chunkScore(chunk) >= threshold {
			result = append(result, chunk)
		}
	}
	return result
}

// FormatEntitiesToCSV formats scored entities as a CSV string and tracks token count.
func FormatEntitiesToCSV(entities []ScoredEntity, maxToken int) (csv string, remainingToken int) {
	if len(entities) == 0 {
		return "", maxToken
	}
	var b strings.Builder
	b.WriteString("---- Entities ----\n")
	b.WriteString("Entity,Score,Description\n")
	for _, ent := range entities {
		desc := extractDescription(ent.Description)
		line := formatCSVLine(ent.Entity, fmt.Sprintf("%.2f", ent.Score), desc)
		tokens := NumTokensFromString(line)
		if maxToken-tokens <= 0 {
			break
		}
		b.WriteString(line)
		maxToken -= tokens
	}
	return b.String(), maxToken
}

// FormatRelationsToCSV formats scored relations as a CSV string and tracks token count.
func FormatRelationsToCSV(relations []ScoredRelation, maxToken int) (csv string, remainingToken int) {
	if len(relations) == 0 {
		return "", maxToken
	}
	var b strings.Builder
	b.WriteString("---- Relations ----\n")
	b.WriteString("From Entity,To Entity,Score,Description\n")
	for _, rel := range relations {
		desc := extractDescription(rel.Description)
		line := formatCSVLine(rel.From, rel.To, fmt.Sprintf("%.2f", rel.Score), desc)
		tokens := NumTokensFromString(line)
		if maxToken-tokens <= 0 {
			break
		}
		b.WriteString(line)
		maxToken -= tokens
	}
	return b.String(), maxToken
}

// BuildContent assembles the final knowledge graph content string.
// Python equivalent: lines 267-291
func BuildContent(
	entities []ScoredEntity,
	relations []ScoredRelation,
	maxToken int,
) string {
	entityCSV, remaining := FormatEntitiesToCSV(entities, maxToken)
	relCSV, _ := FormatRelationsToCSV(relations, remaining)
	return entityCSV + relCSV
}

// extractDescription tries to parse a description from a JSON-like string.
// Python equivalent: json.loads(desc).get("description", "")
func extractDescription(desc string) string {
	if desc == "" {
		return ""
	}
	// Try to parse as JSON and extract the "description" field.
	var data map[string]interface{}
	if err := json.Unmarshal([]byte(desc), &data); err == nil {
		if v, ok := data["description"]; ok {
			if s, ok := v.(string); ok {
				return s
			}
		}
	}
	return desc
}
