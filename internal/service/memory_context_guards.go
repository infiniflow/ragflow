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

// memory_context_guards.go — optional cut-offs between fusion and the answer
// model.
//
// A fixed top-n always hands the model a full context, so "the memory has
// nothing on this" and "the memory has sixty rows about it" reach the answer
// prompt in exactly the same shape. These guards read the caller's per-arm
// signals or explicit budgets and stay off unless the caller asks for them, so
// the default ranking is still the one fusion and the reranker produced.

package service

import (
	"fmt"
	"strings"

	"ragflow/internal/common"
)

// applyMemoryContextGuards narrows a reranked candidate list with optional
// caller-supplied cut-offs. Every knob is opt-in; absent params change nothing.
//
//   - evidence_floor: the dense arm's best score must reach it. Below the floor
//     the memory holds nothing about the question and the caller gets no rows,
//     which is what turns an abstention question into an abstention answer.
//   - observation_quota: share of the *page* observation rows may occupy; 1
//     disables the cap. When the caller does not supply it the page order is
//     left untouched.
//
// The observation quota applies to the page the caller will return. Rows
// beyond it remain available for later pages.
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
	stage := append(page, rest...)
	trace.guardChanges(rows, stage, "observation_quota")
	trace.fused("guard_observation_quota", stage)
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
	if !ok || quota < 0 || quota >= 1 {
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
