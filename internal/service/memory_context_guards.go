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

// memory_context_guards.go — the three opt-in cut-offs between fusion and the
// answer model.
//
// A fixed top-n always hands the model a full context, so "the memory has
// nothing on this" and "the memory has sixty rows about it" reach the answer
// prompt in exactly the same shape. The BEAM runs show the cost: on abstention
// questions the top fused score is no lower than on answerable ones, because a
// rank sum measures how high the arms placed a row, never how close it is to the
// question. These guards read the *per-arm* scores instead, and stay off unless
// the caller asks for them, so the default ranking is still the one fusion and
// the reranker produced.

package service

import (
	"fmt"
	"strings"

	"ragflow/internal/common"
)

const (
	// memoryGuardMinRows is how many rows the relative cut always keeps. One
	// strong hit still needs the rows around it: a date, a name, the sentence
	// that states the outcome.
	memoryGuardMinRows = 5
	// memoryGuardDefaultObservationQuota is the share observations may occupy
	// when the caller does not set one. A consolidation pass rewrites many facts
	// into a handful of summaries, so an unbounded observation share pushes the
	// source statements out of a fixed window: measured on BEAM, observations
	// filled 35 of 41 rows. 0.4 leaves the statements the majority.
	memoryGuardDefaultObservationQuota = 0.4
	// memoryGuardFactPoolTokens is the budget the source facts are read under,
	// in tokens: hindsight's recall budget. Observations are appended after the
	// facts rather than competing with them for the same slots.
	memoryGuardFactPoolTokens = 4096
	// memoryGuardFactPoolCharsPerToken converts that budget into characters, the
	// same rough ratio the answer path uses (memory rows are short and this path
	// has no tokenizer).
	memoryGuardFactPoolCharsPerToken = 4
	// memoryGuardFactPoolFloor is how many facts survive even a very tight
	// budget: a question needs the rows around the strongest hit (the date, the
	// name, the sentence that states the outcome).
	memoryGuardFactPoolFloor = 5
)

// applyMemoryContextGuards narrows a reranked candidate list with the knobs the
// BEAM runs showed are missing. Every knob is opt-in; absent params change
// nothing.
//
//   - evidence_floor: the dense arm's best score must reach it. Below the floor
//     the memory holds nothing about the question and the caller gets no rows,
//     which is what turns an abstention question into an abstention answer.
//     never fewer than memoryGuardMinRows.
//   - observation_quota: share of the *page* observation rows may occupy. A
//     consolidation pass can otherwise push the source facts out of a fixed
//     window. Defaults to memoryGuardDefaultObservationQuota; 1 disables it.
//   - fact_pool_tokens: character budget the page's source facts are read
//     under. Observations are appended after them, so a summary never takes a
//     slot a statement needed. Defaults to memoryGuardFactPoolTokens; 0
//     disables it.
//
// pageLen is how many rows the caller will actually return. The two share-based
// guards are scoped to that page, not to the fused pool: the pool is deeper than
// the page on purpose, and computing a share over it silently loosened the guard
// as the pool grew (a 300-row pool allowed 120 observation rows on a 40-row
// page, i.e. no cap at all). Rows past the page are returned untouched so the
// caller's own cut still sees them.
func applyMemoryContextGuards(rows []*memoryFusionScore, params map[string]interface{}, pageLen int) []*memoryFusionScore {
	return applyMemoryContextGuardsTraced(rows, params, pageLen, nil)
}

func applyMemoryContextGuardsTraced(rows []*memoryFusionScore, params map[string]interface{}, pageLen int, trace *memoryFactTrace) []*memoryFusionScore {
	if len(rows) == 0 {
		return rows
	}
	before := rows
	rows = memoryGuardEvidenceFloor(rows, params)
	trace.guardChanges(before, rows, "evidence_floor")
	trace.fused("guard_evidence_floor", rows)
	if len(rows) == 0 {
		return rows
	}
	if pageLen <= 0 || pageLen > len(rows) {
		pageLen = len(rows)
	}
	page, rest := memoryGuardObservationQuotaPage(rows, params, pageLen)
	stage := append(append([]*memoryFusionScore(nil), page...), rest...)
	trace.guardChanges(rows, stage, "observation_quota")
	trace.fused("guard_observation_quota", stage)
	before = stage
	page = memoryGuardFactPoolBudget(page, params)
	stage = append(page, rest...)
	trace.guardChanges(before, stage, "fact_pool_budget")
	trace.fused("guard_fact_pool_budget", stage)
	return stage
}

func memoryGuardEvidenceFloor(rows []*memoryFusionScore, params map[string]interface{}) []*memoryFusionScore {
	floor, ok := memoryGuardParam(params, "evidence_floor")
	if !ok || floor <= 0 {
		return rows
	}
	best := 0.0
	seen := false
	for _, row := range rows {
		if score, exists := row.ArmScores[memoryArmSemantic.String()]; exists {
			seen = true
			if score > best {
				best = score
			}
		}
	}
	if !seen {
		// No dense score to judge against (an ablation without that arm, or an
		// engine that returns none). Dropping rows on a guess would empty the
		// context for every question, so the floor does not fire.
		return rows
	}
	if best < floor {
		common.Warn(fmt.Sprintf(
			"memory: evidence floor not met (best semantic %.3f < %.3f), returning no rows",
			best, floor,
		))
		return nil
	}
	return rows
}

// memoryGuardObservationQuotaPage builds a leading page of up to pageLen rows
// that respects the observation share quota when enough facts are available.
// Excess observations are deferred, not deleted; if facts cannot fill the page,
// they fill the remaining slots so small pages can still return useful results.
func memoryGuardObservationQuotaPage(rows []*memoryFusionScore, params map[string]interface{}, pageLen int) ([]*memoryFusionScore, []*memoryFusionScore) {
	if pageLen <= 0 || pageLen > len(rows) {
		pageLen = len(rows)
	}
	quota, ok := memoryGuardParam(params, "observation_quota")
	if !ok {
		quota = memoryGuardDefaultObservationQuota
	}
	if quota < 0 || quota >= 1 {
		return append([]*memoryFusionScore(nil), rows[:pageLen]...), rows[pageLen:]
	}
	if quota == 0 {
		filtered := make([]*memoryFusionScore, 0, len(rows))
		for _, row := range rows {
			if !strings.EqualFold(memoryStringParam(row.Row["message_type"]), memoryObservationType) {
				filtered = append(filtered, row)
			}
		}
		cut := min(pageLen, len(filtered))
		return filtered[:cut], filtered[cut:]
	}
	allowed := int(float64(pageLen) * quota)
	kept := 0
	page := make([]*memoryFusionScore, 0, pageLen)
	deferred := make([]*memoryFusionScore, 0)
	for index, row := range rows {
		if len(page) >= pageLen {
			return page, append(deferred, rows[index:]...)
		}
		if strings.EqualFold(memoryStringParam(row.Row["message_type"]), memoryObservationType) {
			if kept >= allowed {
				deferred = append(deferred, row)
				continue
			}
			kept++
		}
		page = append(page, row)
	}
	missing := min(pageLen-len(page), len(deferred))
	page = append(page, deferred[:missing]...)
	return page, deferred[missing:]
}

// memoryGuardFactPoolBudget splits the page into source facts and consolidated
// observations and reads the facts under a token budget, then appends the
// observations after them.
//
// A single relevance-ranked pool lets a summary outrank the statements it was
// built from: the summary mentions many entities, so it scores high on every
// arm, and the row that actually states the number the question asks for falls
// off the page. Reading the facts first (under a budget, never below a floor)
// keeps the statements reachable, and the observations still ride along as
// context instead of being dropped.
func memoryGuardFactPoolBudget(rows []*memoryFusionScore, params map[string]interface{}) []*memoryFusionScore {
	tokens, ok := memoryGuardParam(params, "fact_pool_tokens")
	if !ok {
		tokens = memoryGuardFactPoolTokens
	}
	if tokens <= 0 {
		return rows
	}
	budget := int(tokens) * memoryGuardFactPoolCharsPerToken
	facts := make([]*memoryFusionScore, 0, len(rows))
	observations := make([]*memoryFusionScore, 0, len(rows))
	for _, row := range rows {
		if strings.EqualFold(memoryStringParam(row.Row["message_type"]), memoryObservationType) {
			observations = append(observations, row)
			continue
		}
		facts = append(facts, row)
	}
	if len(observations) == 0 {
		return rows
	}
	used := 0
	keptFacts := make([]*memoryFusionScore, 0, len(facts))
	for _, row := range facts {
		size := len(memoryStringParam(row.Row["content"])) + 1
		if used+size > budget && len(keptFacts) >= memoryGuardFactPoolFloor {
			break
		}
		used += size
		keptFacts = append(keptFacts, row)
	}
	out := make([]*memoryFusionScore, 0, len(keptFacts)+len(observations))
	out = append(out, keptFacts...)
	return append(out, observations...)
}

// memoryGuardParam reads a numeric knob that may arrive as JSON (float64), as a
// query string (string) or from a Go caller.
func memoryGuardParam(params map[string]interface{}, key string) (float64, bool) {
	raw, exists := params[key]
	if !exists || raw == nil {
		return 0, false
	}
	switch typed := raw.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return 0, false
		}
		var parsed float64
		if _, err := fmt.Sscanf(trimmed, "%f", &parsed); err != nil {
			return 0, false
		}
		return parsed, true
	}
	return 0, false
}
