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

// memory_retrieval_rank.go — Go-side fusion for memory recall.
//
// The engines only implement weighted_sum, and a weighted sum of two scores
// whose scales differ (cosine vs lexical) is not comparable across engines or
// across candidate depths. Recall fuses with reciprocal rank fusion instead:
// what matters is how many arms put a row near the top, not the raw score of
// any one arm. After fusion, two corrections apply before the reranker: the
// per-row boosts below (recency, temporal, proof — hindsight's multipliers,
// each within a few percent so they break ties rather than reorder the page)
// and then the reranker's own probabilities (memory_rerank.go).

package service

import (
	"sort"
	"strings"
	"time"
)

// memoryRRFDefaultK is the rank-fusion constant. 60 is the value the RRF paper
// and hindsight's recall use: it flattens the difference between rank 1 and rank
// 2 enough that a row found by two arms outranks a row found by one.
const memoryRRFDefaultK = 60

// memoryArmResult is one arm's ranked contribution.
type memoryArmResult struct {
	// Name identifies the arm in logs and in the per-row explanation.
	Name string
	// Weight scales this arm's contribution. A lexical arm configured with
	// keywords_similarity_weight=0.7 contributes 70% of a full vote.
	Weight float64
	// Rows are the arm's hits, best first.
	Rows []map[string]interface{}
}

// memoryFusionScore is one merged row: the fused score plus the arms that found
// it, so a caller can explain why a row was returned.
type memoryFusionScore struct {
	Row   map[string]interface{}
	Score float64
	Arms  []string
	// ArmScores keeps each arm's own relevance for this row. The fused Score is
	// a rank sum — it says how many arms placed the row high, never how close it
	// is to the question — so it cannot answer "is there any evidence about this
	// at all". ArmScores can, and it is also what an evidence floor reads.
	ArmScores map[string]float64
	BestAt    int
	// RerankScore is the relevance the reranker gave the row, in [0,1] for the
	// decision model and the model's own score for a reranking model. Reranked
	// says whether it was set at all: 0 is a valid score.
	RerankScore float64
	Reranked    bool
	// FusionRank is the row's 1-based position in the fused list before the
	// page cut. It is what tells "the balance pulled this row out of the pool"
	// (rank 120 on a 40-row page) from "the arms already put it on the page"
	// (rank 3); without it a pool-depth experiment cannot explain its own
	// result. Only surfaced when the caller asks for debug output.
	FusionRank int
}

// fuseMemoryArms merges all arms by weighted reciprocal rank. Fact and
// observation candidates stay independent until the final page is selected.
func fuseMemoryArms(arms []memoryArmResult, k int, limit int, trace *memoryFactTrace) []*memoryFusionScore {
	if k <= 0 {
		k = memoryRRFDefaultK
	}
	merged := make(map[string]*memoryFusionScore)
	order := make([]string, 0, len(arms)*8)
	for _, arm := range arms {
		weight := arm.Weight
		if weight <= 0 {
			weight = 1
		}
		for index, row := range arm.Rows {
			key := memoryRowKey(row)
			if key == "" {
				continue
			}
			entry, ok := merged[key]
			if !ok {
				entry = &memoryFusionScore{Row: row, BestAt: index}
				merged[key] = entry
				order = append(order, key)
			}
			entry.Score += weight / float64(k+index+1)
			entry.Arms = append(entry.Arms, arm.Name)
			if raw := memoryRowRawScore(row); raw > 0 {
				if entry.ArmScores == nil {
					entry.ArmScores = make(map[string]float64, len(arms))
				}
				if raw > entry.ArmScores[arm.Name] {
					entry.ArmScores[arm.Name] = raw
				}
			}
			if index < entry.BestAt {
				entry.BestAt = index
			}
		}
	}

	scores := make([]*memoryFusionScore, 0, len(order))
	for _, key := range order {
		scores = append(scores, merged[key])
	}
	sort.SliceStable(scores, func(i, j int) bool {
		if scores[i].Score != scores[j].Score {
			return scores[i].Score > scores[j].Score
		}
		// Prefer the newest row on a tie.
		return memoryRowBefore(scores[j].Row, scores[i].Row)
	})

	out := memoryFusionPool(scores, limit, limit)
	trace.fusionDecisions(scores, out)

	return out
}

// memoryRowRawScore is the arm's own relevance for the row: ES leaves the hit
// score in "_score" (the cosine similarity for a dense-only search) and
// Infinity reports "SCORE". The scale differs per arm, which is why the value is
// kept per arm and never summed.
func memoryRowRawScore(row map[string]interface{}) float64 {
	for _, field := range []string{"_score", "SCORE", "score"} {
		if value, ok := row[field]; ok {
			if score := memoryNumberParam(value); score != 0 {
				return score
			}
		}
	}
	return 0
}

// memoryRowKey identifies a row across arms: the stored id when present, the
// message id otherwise. Both arms read the same store, so one of them is set.
func memoryRowKey(row map[string]interface{}) string {
	if id := strings.TrimSpace(memoryStringParam(row["id"])); id != "" {
		return id
	}
	if id := memoryStringParam(row["message_id"]); id != "" && id != "0" {
		return id
	}
	return ""
}

// memoryRowBefore orders rows sharing a timestamp by numeric write order.
func memoryRowBefore(left, right map[string]interface{}) bool {
	leftAt := strings.TrimSpace(memoryStringParam(left["valid_at"]))
	rightAt := strings.TrimSpace(memoryStringParam(right["valid_at"]))
	if leftAt != rightAt {
		return leftAt < rightAt
	}
	leftID, rightID := memoryInt64Param(left["message_id"]), memoryInt64Param(right["message_id"])
	if leftID != rightID {
		return leftID < rightID
	}
	// Keep the previous deterministic order for non-numeric IDs.
	return memoryStringParam(left["message_id"]) < memoryStringParam(right["message_id"])
}

// memoryRowAnchor is when the row happened: valid_at, else mentioned_at.
func memoryRowAnchor(row map[string]interface{}) (time.Time, bool) {
	for _, field := range []string{"valid_at", "mentioned_at"} {
		value := strings.TrimSpace(memoryStringParam(row[field]))
		if value == "" {
			continue
		}
		if parsed, err := time.ParseInLocation(memoryTimeLayout, value, time.Local); err == nil {
			return parsed, true
		}
	}
	return time.Time{}, false
}

// The post-fusion multipliers. Each is small on purpose: hindsight's boosts are
// ±10% / ±10% / ±5%, which reorders rows the arms already ranked close and never
// lifts an irrelevant row over a relevant one.
const (
	memoryRecencyAlpha  = 0.10
	memoryTemporalAlpha = 0.05
	memoryProofAlpha    = 0.05
	memoryRecencyWindow = 365 * 24 * time.Hour
	memoryProofCap      = 4
)

// memoryBoostSet is which post-fusion corrections apply to a request.
type memoryBoostSet struct {
	recency  bool
	temporal bool
	proof    bool
	penalty  bool
}

func (set memoryBoostSet) any() bool {
	return set.recency || set.temporal || set.proof || set.penalty
}

// memoryBoostSelection reads the request's `boosts` list: an explicit comma list
// enables exactly what it names, and anything else ("none" or empty) leaves the
// fused order alone.
//
// The multipliers are off by default because they were measured to cost more
// than they earn here: with recency on, temporal reasoning fell 6/10 → 4/10 and
// multi-session 3/10 → 2/10, since a question about an earlier period is
// answered from the rows recency demoted. Kept as an ablation knob rather than a
// default, and the story is in memory_rerank.go's history inlining, not here.
func memoryBoostSelection(params map[string]interface{}) memoryBoostSet {
	raw := strings.TrimSpace(memoryStringParam(params["boosts"]))
	if raw == "" || strings.EqualFold(raw, "none") {
		return memoryBoostSet{}
	}
	set := memoryBoostSet{}
	for _, name := range strings.Split(raw, ",") {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "recency":
			set.recency = true
		case "temporal":
			set.temporal = true
		case "proof":
			set.proof = true
		case "penalty":
			set.penalty = true
		case "all":
			set = memoryBoostSet{recency: true, temporal: true, proof: true, penalty: true}
		}
	}
	return set
}

// applyMemoryRowBoosts multiplies each row's ranking score and re-sorts within
// the rerank bands. The multipliers correct a score rather than replace a sort
// key, and they never cross the reranked/unjudged boundary: a row the judge
// ranked has its probability adjusted, a row it never saw keeps its fused score,
// and neither is promoted over the other by recency alone.
func applyMemoryRowBoosts(rows []*memoryFusionScore, params map[string]interface{}) {
	selection := memoryBoostSelection(params)
	if !selection.any() || len(rows) == 0 {
		return
	}
	reference := memoryQueryReference(params)
	factorOf := func(row map[string]interface{}) float64 {
		factor := 1.0
		if selection.recency {
			factor *= memoryRecencyFactor(row, reference)
		}
		if selection.temporal {
			factor *= memoryTemporalFactor(row)
		}
		if selection.proof {
			factor *= memoryProofFactor(row)
		}
		if selection.penalty && !memoryRowHasTime(row) {
			factor *= 1 - memoryTemporalAlpha
		}
		return factor
	}
	for _, row := range rows {
		factor := factorOf(row.Row)
		if row.Reranked {
			row.RerankScore *= factor
			continue
		}
		row.Score *= factor
	}
	sort.SliceStable(rows, func(a, b int) bool {
		left, right := rows[a], rows[b]
		if left.Reranked != right.Reranked {
			return left.Reranked
		}
		if left.Reranked {
			return left.RerankScore > right.RerankScore
		}
		return left.Score > right.Score
	})
}

// memoryQueryReference is the moment the question is asked, which is what recency
// is measured against. Without it the boost is skipped: measuring age against the
// wall clock would make the same request rank differently tomorrow.
func memoryQueryReference(params map[string]interface{}) time.Time {
	for _, field := range []string{"query_date", "as_of"} {
		value := strings.TrimSpace(memoryStringParam(params[field]))
		if value == "" {
			continue
		}
		if parsed, err := time.ParseInLocation(memoryTimeLayout, value, time.Local); err == nil {
			return parsed
		}
	}
	return time.Time{}
}

// memoryRecencyFactor is 1+alpha for a row from the reference moment, 1-alpha at
// the end of the window, and linear in between.
func memoryRecencyFactor(row map[string]interface{}, reference time.Time) float64 {
	if reference.IsZero() {
		return 1
	}
	at, ok := memoryRowAnchor(row)
	if !ok {
		return 1
	}
	age := reference.Sub(at)
	if age < 0 {
		age = 0
	}
	if age >= memoryRecencyWindow {
		return 1 - memoryRecencyAlpha
	}
	position := float64(age) / float64(memoryRecencyWindow)
	return 1 + memoryRecencyAlpha*(1-2*position)
}

// memoryTemporalFactor discounts a row whose validity has closed: it is history,
// and history should not outrank the current statement it was replaced by.
func memoryTemporalFactor(row map[string]interface{}) float64 {
	if strings.TrimSpace(memoryStringParam(row["invalid_at"])) == "" {
		return 1
	}
	return 1 - memoryTemporalAlpha
}

// memoryProofFactor lifts a row that several statements agree on. Only
// observations carry the evidence ids, so this is the multiplier that lets a
// consolidated observation edge out one of its own source facts.
func memoryProofFactor(row map[string]interface{}) float64 {
	count := len(decodeMemoryRowMeta(row["meta"]).SourceMessageIDs)
	if count <= 0 {
		return 1
	}
	if count > memoryProofCap {
		count = memoryProofCap
	}
	return 1 + memoryProofAlpha*float64(count)/float64(memoryProofCap)
}

func memoryRowHasTime(row map[string]interface{}) bool {
	_, ok := memoryRowAnchor(row)
	return ok
}

// memoryDuplicateKey marks potential exact duplicates without deleting either
// candidate. Timing and lineage are part of the key, and an observation with
// earlier states cannot be represented by the current fact alone. Compiled
// fact facets (" | When:/Where:/Involving:") and fact-only taxonomy fields are
// excluded because consolidated observations do not carry them.
type memoryDuplicateKey struct {
	observationID, content, validAt, invalidAt string
}

func memoryPageDuplicateKey(row map[string]interface{}) (memoryDuplicateKey, bool, bool) {
	kind := strings.ToLower(memoryStringParam(row["message_type"]))
	meta := decodeMemoryRowMeta(row["meta"])
	fact := kind == "memory_facts"
	id := ""
	switch {
	case fact:
		id = strings.TrimSpace(meta.ObservationID)
	case kind == memoryObservationType && memoryEarlierStates(meta) == "":
		// Current observations do not store an occurrence window. If one does,
		// retain it: it may carry information absent from the linked fact.
		if strings.TrimSpace(memoryStringParam(row["occurred_start"])) != "" || strings.TrimSpace(memoryStringParam(row["occurred_end"])) != "" {
			break
		}
		id = memoryRowKey(row)
	}
	content := memoryDuplicateStatement(memoryStringParam(row["content"]), fact)
	if id == "" || content == "" {
		return memoryDuplicateKey{}, false, fact
	}
	return memoryDuplicateKey{id, content, memoryStringParam(row["valid_at"]), memoryStringParam(row["invalid_at"])}, true, fact
}

// memoryDuplicateStatement strips the compiled facet suffix (" | When: ...",
// " | Where: ...", " | Involving: ...", and any trailing why) from memory_facts
// while keeping inline pipes inside the statement itself intact.
func memoryDuplicateStatement(content string, fact bool) string {
	trimmed := strings.TrimSpace(content)
	if !fact || trimmed == "" {
		return trimmed
	}
	cut := len(trimmed)
	for _, marker := range []string{" | When: ", " | Where: ", " | Involving: "} {
		if idx := strings.Index(trimmed, marker); idx >= 0 && idx < cut {
			cut = idx
		}
	}
	return strings.TrimSpace(trimmed[:cut])
}

// memoryFusionPool reserves slots for potential duplicates and keeps looking
// for unique candidates. Nothing is removed at this stage; the reranker sees
// both rows. capLimit bounds physical rows inspected.
func memoryFusionPool(scores []*memoryFusionScore, limit, capLimit int) []*memoryFusionScore {
	if limit <= 0 {
		return scores
	}
	if capLimit <= 0 {
		capLimit = len(scores)
	}
	type pair struct{ fact, observation bool }
	seen := make(map[memoryDuplicateKey]pair)
	unique := 0
	end := 0
	for _, entry := range scores {
		if unique >= limit || end >= capLimit {
			break
		}
		k, grouped, fact := memoryPageDuplicateKey(entry.Row)
		increment := true
		if grouped {
			p := seen[k]
			if fact {
				if p.observation && !p.fact {
					increment = false
				}
				p.fact = true
			} else {
				if p.fact && !p.observation {
					increment = false
				}
				p.observation = true
			}
			seen[k] = p
		}
		if increment {
			unique++
		}
		end++
	}
	return scores[:end]
}

// dedupMemoryPage groups linked fact/observation rows only when their exact
// wording, scope and event validity are equal. The fact is the representative
// because it carries extraction provenance. Replacing the earlier position
// preserves the best-ranked group position and allows page selection to backfill.
func dedupMemoryPage(rows []*memoryFusionScore, trace *memoryFactTrace) []*memoryFusionScore {
	type position struct {
		index int
		fact  bool
	}
	seen := make(map[memoryDuplicateKey]position)
	out := make([]*memoryFusionScore, 0, len(rows))
	for _, entry := range rows {
		k, grouped, fact := memoryPageDuplicateKey(entry.Row)
		if !grouped {
			out = append(out, entry)
			continue
		}
		prior, exists := seen[k]
		if !exists {
			seen[k] = position{len(out), fact}
			out = append(out, entry)
			continue
		}
		// Never deduplicate two facts, or two observations, with each other.
		if fact == prior.fact {
			out = append(out, entry)
			continue
		}
		kept, removed := out[prior.index], entry
		if fact {
			out[prior.index] = entry
			seen[k] = position{prior.index, true}
			kept, removed = entry, kept
		}
		if trace != nil {
			trace.DedupDecisions = append(trace.DedupDecisions, memoryFactDedupDecision{
				RemovedID: memoryRowKey(removed.Row), KeptID: memoryRowKey(kept.Row),
				Reason: "linked_exact_content_and_time",
			})
		}
	}
	return out
}
