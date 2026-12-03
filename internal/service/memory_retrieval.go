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

// memory_retrieval.go — four-arm fact recall.
//
// One hybrid query (BM25 + dense, fused inside the engine) misses what a long
// conversation needs: a subject reached through the entity network, and a period
// reached through the time window. Recall therefore runs four independent arms —
// semantic, bm25, graph (entities the question names) and temporal (the window it
// names) — and fuses them in Go with RRF. Each arm is a plain SearchRequest, so
// both engines serve it without new capabilities. The fused order is then handed
// to the reranker (memory_rerank.go); nothing between fusion and that call
// reorders rows.

package service

import (
	"context"
	"strings"

	"ragflow/internal/common"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

const (
	// memoryArmCandidateCap bounds one arm. Four arms at 40 candidates is 160
	// rows fused per query; deeper arms stop paying for themselves because the
	// page is at most maxMessageLimit.
	memoryArmCandidateCap = 40
	// memoryGraphEntityLimit is how many entity rows the graph arm may start
	// from. Entity matching is lexical and noisy, so a few seeds are enough.
	memoryGraphEntityLimit = 5
	// memoryTemporalArmWeight keeps the recency arm from outvoting a real match.
	memoryTemporalArmWeight = 0.8
)

// memoryRetrievalArm names one recall route. The names are also the values the
// `arms` request parameter accepts, so offline ablations can run any subset.
type memoryRetrievalArm int

const (
	memoryArmSemantic memoryRetrievalArm = iota
	memoryArmBm25
	memoryArmGraph
	memoryArmTemporal
)

func (a memoryRetrievalArm) String() string {
	switch a {
	case memoryArmSemantic:
		return "semantic"
	case memoryArmBm25:
		return "bm25"
	case memoryArmGraph:
		return "graph"
	case memoryArmTemporal:
		return "temporal"
	default:
		return "unknown"
	}
}

// memoryArmNames lists every arm in fusion order.
func memoryArmNames() []string {
	return []string{
		memoryArmSemantic.String(),
		memoryArmBm25.String(),
		memoryArmGraph.String(),
		memoryArmTemporal.String(),
	}
}

// memoryArmSelection reads the `arms` knob. No value means every arm runs; a
// list (or a comma-separated string) restricts the run to the named arms. Names
// are validated by the caller, so an unknown value here only means "not this
// arm" and can never make the request fail after validation.
func memoryArmSelection(params map[string]interface{}) map[memoryRetrievalArm]bool {
	enabled := make(map[memoryRetrievalArm]bool, 4)
	requested := splitFilterValues(params["arms"])
	if len(requested) == 0 {
		for _, arm := range []memoryRetrievalArm{memoryArmSemantic, memoryArmBm25, memoryArmGraph, memoryArmTemporal} {
			enabled[arm] = true
		}
		return enabled
	}
	for _, raw := range requested {
		name := strings.ToLower(strings.TrimSpace(raw))
		switch name {
		case memoryArmSemantic.String():
			enabled[memoryArmSemantic] = true
		case memoryArmBm25.String():
			enabled[memoryArmBm25] = true
		case memoryArmGraph.String():
			enabled[memoryArmGraph] = true
		case memoryArmTemporal.String():
			enabled[memoryArmTemporal] = true
		}
	}
	return enabled
}

// ValidateMemoryArms rejects an unknown arm name at the API boundary, so a typo
// never silently narrows recall to fewer arms than the caller asked for.
func ValidateMemoryArms(value interface{}) error {
	names := splitFilterValues(value)
	known := make(map[string]struct{}, 4)
	for _, name := range memoryArmNames() {
		known[name] = struct{}{}
	}
	for _, raw := range names {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		if _, ok := known[name]; !ok {
			return &memoryArmError{name: raw}
		}
	}
	return nil
}

type memoryArmError struct{ name string }

func (e *memoryArmError) Error() string {
	return "arms: unknown arm '" + e.name + "', expected " + strings.Join(memoryArmNames(), ", ")
}

// Code marks an unknown arm as a caller mistake rather than a server failure,
// so endpoints that surface the error through service.ErrorCoder answer 400.
func (e *memoryArmError) Code() common.ErrorCode { return common.CodeArgumentError }

// searchFactsWithArms is the four-arm recall path. It assumes the caller has
// already normalised the scope (memory ids, message types, exclusions) and the
// validity filter; it only adds the arms and the Go-side fusion.
func (s *MemoryService) searchFactsWithArms(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, validity memoryValidityFilter, question string, topN, offset int, params map[string]interface{}) ([]map[string]interface{}, common.ErrorCode, error) {
	if len(memories) == 0 || memories[0] == nil {
		return []map[string]interface{}{}, common.CodeSuccess, nil
	}
	keywordsWeight := memoryFloatParam(params["keywords_similarity_weight"], 0.7)
	threshold := memoryFloatParam(params["similarity_threshold"], 0.2)
	limit := memoryArmCandidateCap
	enabled := memoryArmSelection(params)
	arms := make([]memoryArmResult, 0, 4)
	// attempted/succeeded drive the fail-open rule: one unavailable arm costs its
	// own recall only, while every arm failing means the query could not run.
	attempted, succeeded := 0, 0
	var firstErr error
	noteArmError := func(err error) {
		if err == nil {
			return
		}
		if firstErr == nil {
			firstErr = err
		}
		common.Warn("memory: recall arm unavailable, continuing without it: " + err.Error())
	}

	// semantic + bm25: one search each, no fusion at the engine. An embedding
	// provider that cannot answer the question costs the dense arm only; the
	// bm25 arm still searches, and vice versa.
	if enabled[memoryArmSemantic] {
		attempted++
		if denseExpr, err := s.memoryMessageDenseExpr(ctx, question, memories[0], limit, threshold); err != nil {
			noteArmError(err)
		} else if rows, err := s.searchMemoryArm(ctx, memories, conditionDict, []interface{}{denseExpr}, limit); err != nil {
			noteArmError(err)
		} else {
			succeeded++
			arms = append(arms, memoryArmResult{Name: memoryArmSemantic.String(), Weight: 1, Rows: rows})
		}
	}
	if enabled[memoryArmBm25] {
		attempted++
		if rows, err := s.searchMemoryArm(ctx, memories, conditionDict, []interface{}{memoryMessageTextExpr(question, threshold)}, limit); err != nil {
			noteArmError(err)
		} else {
			succeeded++
			arms = append(arms, memoryArmResult{Name: memoryArmBm25.String(), Weight: 0.5 + keywordsWeight, Rows: rows})
		}
	}

	if enabled[memoryArmGraph] {
		attempted++
		if rows, err := s.memoryGraphArm(ctx, memories, conditionDict, question, limit); err != nil {
			noteArmError(err)
		} else {
			succeeded++
			if len(rows) > 0 {
				arms = append(arms, memoryArmResult{Name: memoryArmGraph.String(), Weight: 1, Rows: rows})
			}
		}
	}
	if enabled[memoryArmTemporal] {
		attempted++
		if rows, err := s.searchMemoryArm(ctx, memories, conditionDict, nil, limit); err != nil {
			noteArmError(err)
		} else {
			succeeded++
			arms = append(arms, memoryArmResult{Name: memoryArmTemporal.String(), Weight: memoryTemporalArmWeight, Rows: rows})
		}
	}
	if attempted > 0 && succeeded == 0 {
		return nil, common.CodeServerError, firstErr
	}

	// The pool handed to the reranker is deeper than the page: a reranker that
	// only sees the rows RRF already chose for the page cannot change the page.
	depth := offset + topN
	if memoryRerankEnabled(memories[0]) {
		if deeper := offset + topN*memoryRerankDepthFactor; deeper > depth {
			depth = deeper
		}
		if depth > memoryRerankPoolCap {
			depth = memoryRerankPoolCap
		}
	}

	fused := fuseMemoryArms(arms, memoryRRFDefaultK, depth)
	candidates := make([]*memoryFusionScore, 0, len(fused))
	for _, entry := range fused {
		if validity.active() && !validity.matches(entry.Row) {
			continue
		}
		candidates = append(candidates, entry)
	}
	candidates = s.rerankMemoryRows(ctx, memories[0], question, candidates)
	// The boosts correct the probability a row already has: recency, a closed
	// validity, and how many statements agree. They are small multipliers, so
	// they reorder near-ties and never lift an unjudged row over a judged one.
	applyMemoryRowBoosts(candidates, params)
	// Relevance orders the pool; it does not decide how much of the page one
	// session may take. Balancing here, before the page is cut, is what keeps a
	// timeline question from being answered out of the last session only.
	candidates = balanceMemoryPageByDate(candidates, offset+topN)
	// A denial and the claim it contradicts are ranked on their own merits, so
	// relevance separates them; pairing them is what lets the answer report the
	// conflict instead of quoting only the half that ranked first.
	candidates = pairMemoryConflicts(candidates, offset+topN)
	candidates = applyMemoryContextGuards(candidates, params)

	messages := make([]map[string]interface{}, 0, topN)
	for index, entry := range candidates {
		if index < offset {
			continue
		}
		messages = append(messages, projectMemoryRow(entry))
		if len(messages) >= topN {
			break
		}
	}
	return common.ConvertFloatsToPyFormat(messages).([]map[string]interface{}), common.CodeSuccess, nil
}

// searchMemoryArm runs one retrieval with the shared scope, projecting the rows
// the fusion needs (meta and fact_type are never returned to the caller).
func (s *MemoryService) searchMemoryArm(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, matchExprs []interface{}, limit int) ([]map[string]interface{}, error) {
	request := &enginetypes.SearchRequest{
		IndexNames:   memorySearchIndexNames(memories, s.docEngine),
		Limit:        limit,
		SelectFields: memoryArmSelectFields(),
		Filter:       conditionDict,
		MatchExprs:   matchExprs,
		OrderBy:      (&enginetypes.OrderByExpr{}).Desc("valid_at"),
		// The arm is sorted by valid_at, so the engine would report _score as
		// null and every row would look equally (ir)relevant. ArmScores and the
		// evidence floor read this score; without tracking they never fire.
		TrackScores: true,
	}
	result, err := s.docEngine.Search(ctx, request)
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, nil
	}
	rows := make([]map[string]interface{}, 0, len(result.Chunks))
	for _, chunk := range result.Chunks {
		if row := memoryArmRow(chunk); row != nil {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

// memoryGraphArm reaches facts through the entities they mention: match the
// question against the entity rows, take the message ids each entity carries as
// its reverse index, and read those facts. It is the one arm that uses the graph
// the extraction already wrote.
func (s *MemoryService) memoryGraphArm(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, question string, limit int) ([]map[string]interface{}, error) {
	if strings.TrimSpace(question) == "" {
		return nil, nil
	}
	entityScope := memoryEntitySeedScope(conditionDict)
	entityRows, err := s.searchMemoryArm(ctx, memories, entityScope, []interface{}{memoryMessageTextExpr(question, 0)}, memoryGraphEntityLimit)
	if err != nil {
		return nil, err
	}
	if len(entityRows) == 0 {
		return nil, nil
	}
	// Prefer the seeds the question actually names. Lexical entity matching is
	// noisy, and a second-hop fact reached through an entity nobody asked about
	// costs a slot the real answer needed. When no seed matches, every seed is
	// used: a missed name must not empty the arm.
	if keys := memoryQuestionEntityKeys(question); len(keys) > 0 {
		named := make([]map[string]interface{}, 0, len(entityRows))
		for _, row := range entityRows {
			if memoryQuestionNamesEntity(row, keys) {
				named = append(named, row)
			}
		}
		if len(named) > 0 {
			entityRows = named
		}
	}
	ids := make([]int64, 0, len(entityRows)*8)
	seen := make(map[int64]struct{}, len(entityRows)*8)
	for _, row := range entityRows {
		meta := decodeMemoryRowMeta(row["meta"])
		for _, id := range meta.SourceMessageIDs {
			if _, duplicate := seen[id]; duplicate {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	factScope := memoryScopeWithMessageIDs(conditionDict, ids)
	return s.searchMemoryArm(ctx, memories, factScope, nil, limit)
}

// memoryScopeWithMessageTypes clones the scope and swaps the row types. The
// must_not list is kept: forgotten rows stay hidden whatever arm reads them.
func memoryScopeWithMessageTypes(scope map[string]interface{}, messageTypes []string) map[string]interface{} {
	out := make(map[string]interface{}, len(scope)+1)
	for key, value := range scope {
		out[key] = value
	}
	out["message_type"] = messageTypes
	return out
}

// memoryEntitySeedScope narrows the scope to entity rows. The ordinary recall
// scope excludes entity/link rows (they are graph scaffolding, never an answer),
// so the exclusion has to be lifted here — otherwise the graph arm cannot read
// the very rows it starts from. Every other exclusion, notably the forgotten-row
// one, is kept.
func memoryEntitySeedScope(scope map[string]interface{}) map[string]interface{} {
	out := memoryScopeWithMessageTypes(scope, []string{memoryEntityMessageType})
	exclusions, present := scope["must_not"]
	if !present {
		return out
	}
	if list, ok := exclusions.([]interface{}); ok {
		kept := make([]interface{}, 0, len(list))
		for _, item := range list {
			if memoryExclusionHidesGraphScaffolding(item) {
				continue
			}
			kept = append(kept, item)
		}
		if len(kept) == 0 {
			delete(out, "must_not")
			return out
		}
		out["must_not"] = kept
		return out
	}
	if memoryExclusionHidesGraphScaffolding(exclusions) {
		delete(out, "must_not")
	}
	return out
}

// memoryExclusionHidesGraphScaffolding reports whether one must_not element
// excludes entity/link rows by message type.
func memoryExclusionHidesGraphScaffolding(exclusion interface{}) bool {
	condition, ok := exclusion.(map[string]interface{})
	if !ok {
		return false
	}
	for _, name := range splitFilterValues(condition["message_type"]) {
		if name == memoryEntityMessageType || name == memoryLinkMessageType {
			return true
		}
	}
	return false
}

// memoryScopeWithMessageIDs clones the scope and narrows it to one id list.
//
// The ids stay numeric on purpose: message_id is an indexed integer, so ES
// renders a terms query and Infinity renders `message_id IN (1, 2)`. Handing
// over quoted strings would compare a number column against text on Infinity.
func memoryScopeWithMessageIDs(scope map[string]interface{}, messageIDs []int64) map[string]interface{} {
	out := make(map[string]interface{}, len(scope)+1)
	for key, value := range scope {
		out[key] = value
	}
	values := make([]interface{}, 0, len(messageIDs))
	for _, id := range messageIDs {
		values = append(values, id)
	}
	out["message_id"] = values
	return out
}

// memoryArmSelectFields is the stored field set one arm needs. It is wider than
// the response because fusion reads meta (observation folding, proof count) and
// fact_type (the experience penalty).
func memoryArmSelectFields() []string {
	return append(memoryMessageSelectFields(), "id", "meta", "fact_type")
}

// memoryArmRow copies one stored row into the shape fusion works on.
func memoryArmRow(chunk map[string]interface{}) map[string]interface{} {
	if chunk == nil {
		return nil
	}
	row := make(map[string]interface{}, len(chunk))
	for key, value := range chunk {
		row[key] = value
	}
	return row
}

// projectMemoryRow keeps the response shape callers already get and adds the
// fusion explanation: the fused score and the arms that returned the row.
func projectMemoryRow(entry *memoryFusionScore) map[string]interface{} {
	message := make(map[string]interface{}, len(memoryMessageSelectFields())+2)
	for _, field := range memoryMessageSelectFields() {
		if value, ok := entry.Row[field]; ok {
			message[field] = value
		}
	}
	message["score"] = entry.Score
	if entry.Reranked {
		message["rerank_score"] = entry.RerankScore
	}
	if len(entry.Arms) > 0 {
		message["retrieval"] = strings.Join(entry.Arms, ",")
	}
	// conflict_of names the row this one argues with, so a caller can show the
	// pair together (and an answer can cite both) instead of quoting one side.
	if conflict, ok := entry.Row["conflict_of"]; ok {
		message["conflict_of"] = conflict
	}
	// An observation keeps the wording it replaced. Inlining it reads as "this is
	// the current value; here is what it was", which is how an update stays
	// readable without the reader having to find the superseded row — and that
	// row is usually not on the page at all.
	if content, ok := message["content"].(string); ok && content != "" {
		if earlier := memoryEarlierStates(entry.Row); earlier != "" {
			message["content"] = content + " (earlier: " + earlier + ")"
		}
	}
	// arm_scores is the per-arm relevance the fused score hides. Callers need it
	// to tell "no arm matched this question" from "several arms ranked it high":
	// a rank sum is identical in both cases once the arms are shallow.
	if len(entry.ArmScores) > 0 {
		armScores := make(map[string]interface{}, len(entry.ArmScores))
		for arm, score := range entry.ArmScores {
			armScores[arm] = score
		}
		message["arm_scores"] = armScores
	}
	return message
}

// memorySearchFusionMode reads the fusion knob. The zero value keeps the
// existing engine-side weighted_sum so an unmodified caller sees no change; the
// facts entry point opts into "rrf" itself.
func memorySearchFusionMode(params map[string]interface{}) string {
	mode := strings.ToLower(strings.TrimSpace(memoryStringParam(params["fusion"])))
	if mode == "" {
		return "weighted_sum"
	}
	return mode
}
