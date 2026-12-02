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
// any one arm. Three multiplicative boosts then nudge rows that a plain score
// cannot express — near the question's clock, inside its time window, and
// backed by more than one source.

package service

import (
	"math"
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
	Row    map[string]interface{}
	Score  float64
	Arms   []string
	BestAt int
}

// fuseMemoryArms merges the arms with weighted reciprocal rank fusion, applies
// the boosts, drops rows an observation already covers, and caps the result by
// subject so one entity cannot fill the page.
func fuseMemoryArms(arms []memoryArmResult, k int, boosts memoryBoostSet, limit int) []*memoryFusionScore {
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
			if index < entry.BestAt {
				entry.BestAt = index
			}
		}
	}

	scores := make([]*memoryFusionScore, 0, len(order))
	for _, key := range order {
		entry := merged[key]
		entry.Score *= boosts.factor(entry.Row)
		scores = append(scores, entry)
	}
	sort.SliceStable(scores, func(i, j int) bool {
		if scores[i].Score != scores[j].Score {
			return scores[i].Score > scores[j].Score
		}
		return memoryRowSortKey(scores[i].Row) > memoryRowSortKey(scores[j].Row)
	})

	covered := observationIDs(scores)
	out := make([]*memoryFusionScore, 0, limit)
	for _, entry := range scores {
		if foldedIntoObservation(entry.Row, covered) {
			continue
		}
		out = append(out, entry)
		if limit > 0 && len(out) >= limit && !boosts.hasWindow {
			break
		}
	}
	if boosts.hasWindow && limit > 0 {
		out = memoryApplyScoreQuota(out, limit)
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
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

// memoryRowSortKey is the deterministic tiebreak: newest first, then the larger
// message id, so two rows with the same fused score never swap between runs.
func memoryRowSortKey(row map[string]interface{}) string {
	return memoryRowSortKeyOf(row)
}

func memoryRowSortKeyOf(row map[string]interface{}) string {
	validAt := strings.TrimSpace(memoryStringParam(row["valid_at"]))
	return validAt + "\x00" + memoryStringParam(row["message_id"])
}

// observationIDs is the set of observation rows present in the result. A source
// row whose observation_id points at one of them is the raw material of a
// statement the page already shows.
func observationIDs(scores []*memoryFusionScore) map[string]struct{} {
	ids := make(map[string]struct{})
	for _, entry := range scores {
		if !strings.EqualFold(memoryStringParam(entry.Row["message_type"]), memoryObservationType) {
			continue
		}
		if id := memoryRowKey(entry.Row); id != "" {
			ids[id] = struct{}{}
		}
	}
	return ids
}

// foldedIntoObservation reports whether a row was merged into an observation that
// the same page already carries.
func foldedIntoObservation(row map[string]interface{}, covered map[string]struct{}) bool {
	if len(covered) == 0 {
		return false
	}
	meta := decodeMemoryRowMeta(row["meta"])
	observationID := strings.TrimSpace(meta.ObservationID)
	if observationID == "" {
		return false
	}
	_, ok := covered[observationID]
	return ok
}

// memoryApplySubjectQuota caps how many rows one subject may take. Summarisation
// and ordering questions need breadth; a plain top-k on a long conversation is
// usually a dozen near-identical sentences about the same person.
func memoryApplyScoreQuota(scores []*memoryFusionScore, limit int) []*memoryFusionScore {
	perSubject := limit / 3
	if perSubject < 2 {
		perSubject = 2
	}
	counts := make(map[string]int, limit)
	picked := make([]*memoryFusionScore, 0, limit)
	overflow := make([]*memoryFusionScore, 0, len(scores))
	for _, entry := range scores {
		subject := memoryRowSubject(entry.Row)
		if subject == "" {
			picked = append(picked, entry)
			continue
		}
		if counts[subject] >= perSubject {
			overflow = append(overflow, entry)
			continue
		}
		counts[subject]++
		picked = append(picked, entry)
	}
	// Fill the remaining slots breadth-first: each round takes the leftover whose
	// subject is currently the least represented, so a page that must be full still
	// spreads across subjects instead of returning to the first one.
	for len(picked) < limit && len(overflow) > 0 {
		bestIndex := -1
		bestCount := 0
		for index, entry := range overflow {
			subject := memoryRowSubject(entry.Row)
			count := 0
			if subject != "" {
				count = counts[subject]
			}
			if bestIndex < 0 || count < bestCount {
				bestIndex, bestCount = index, count
			}
		}
		entry := overflow[bestIndex]
		overflow = append(overflow[:bestIndex], overflow[bestIndex+1:]...)
		subject := memoryRowSubject(entry.Row)
		if subject != "" {
			counts[subject]++
		}
		picked = append(picked, entry)
	}
	return picked
}

// memoryRowSubject is the row's primary subject: its first entity key, else its
// session. Rows without either are never capped.
func memoryRowSubject(row map[string]interface{}) string {
	meta := decodeMemoryRowMeta(row["meta"])
	if len(meta.EntityKeys) > 0 {
		return meta.EntityKeys[0]
	}
	if session := strings.TrimSpace(memoryStringParam(row["session_id"])); session != "" {
		return "session:" + session
	}
	return ""
}

// memoryBoostSet is the multiplicative correction applied on top of rank fusion.
// The zero value is neutral (every factor is 1).
type memoryBoostSet struct {
	// Reference is the clock recency is measured against (the question's date).
	Reference time.Time
	// hasReference turns recency on; without a question date there is nothing to
	// be recent relative to.
	hasReference bool
	// Window is the question's time window. hasWindow also turns on the subject
	// quota: a windowed question is usually the one that needs breadth.
	Window    memoryTimeWindow
	hasWindow bool
	// recency/temporal/proof/penalty are on by default and only switchable so an
	// ablation can isolate one correction; production never turns them off.
	recency  bool
	temporal bool
	proof    bool
	penalty  bool
	selected bool
}

// factor is the product of the enabled boosts for one row.
func (b memoryBoostSet) factor(row map[string]interface{}) float64 {
	factor := 1.0
	if b.hasReference && (!b.selected || b.recency) {
		factor *= memoryRecencyBoost(row, b.Reference)
	}
	if b.hasWindow && (!b.selected || b.temporal) {
		factor *= b.Window.tightness(row)
	}
	if !b.selected || b.proof {
		factor *= memoryProofBoost(row)
	}
	if (!b.selected || b.penalty) && memoryFactTypeOfRow(row) == memoryFactTypeAssistant {
		factor *= memoryAssistantPenalty
	}
	return factor
}

// memoryBoostNames lists the multiplicative corrections a request can enable.
func memoryBoostNames() []string {
	return []string{"recency", "temporal", "proof", "penalty"}
}

// applyBoostSelection restricts the set to the named corrections. It exists for
// offline ablations ("boosts=recency" or "boosts=none"); an empty value keeps
// every correction, and an unknown name is rejected by ValidateMemoryBoosts.
func (b *memoryBoostSet) applyBoostSelection(params map[string]interface{}) {
	requested := splitFilterValues(params["boosts"])
	if len(requested) == 0 {
		return
	}
	b.selected = true
	b.recency, b.temporal, b.proof, b.penalty = false, false, false, false
	for _, raw := range requested {
		switch strings.ToLower(strings.TrimSpace(raw)) {
		case "recency":
			b.recency = true
		case "temporal":
			b.temporal = true
		case "proof":
			b.proof = true
		case "penalty":
			b.penalty = true
		}
	}
}

// ValidateMemoryBoosts rejects an unknown boost name at the API boundary.
func ValidateMemoryBoosts(value interface{}) error {
	requested := splitFilterValues(value)
	known := make(map[string]struct{}, len(memoryBoostNames()))
	for _, name := range memoryBoostNames() {
		known[name] = struct{}{}
	}
	for _, raw := range requested {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" || name == "none" {
			continue
		}
		if _, ok := known[name]; !ok {
			return &memoryBoostError{name: raw}
		}
	}
	return nil
}

type memoryBoostError struct{ name string }

func (e *memoryBoostError) Error() string {
	return "boosts: unknown boost '" + e.name + "', expected none or " + strings.Join(memoryBoostNames(), ", ")
}

const (
	// memoryAssistantPenalty keeps experiences from outranking world facts when
	// nothing else separates them; the benchmark's questions are about the world.
	memoryAssistantPenalty = 0.95
	// memoryRecencyHalfLifeDays is how long it takes for the "closer to the
	// question" bonus to fade to half. A year is long enough to matter inside one
	// benchmark conversation and short enough not to drown older context.
	memoryRecencyHalfLifeDays = 180.0
)

// memoryRecencyBoost favours rows whose window is close to the question's clock.
// It never goes below 0.5, so a clearly better lexical match still wins.
func memoryRecencyBoost(row map[string]interface{}, reference time.Time) float64 {
	anchor, ok := memoryRowAnchor(row)
	if !ok {
		return 1
	}
	days := math.Abs(reference.Sub(anchor).Hours()) / 24
	boost := 1 / (1 + days/memoryRecencyHalfLifeDays)
	if boost < 0.5 {
		return 0.5
	}
	return boost
}

// memoryProofBoost favours a statement more than one source supports. The log
// keeps a heavily repeated sentence from taking over the page.
func memoryProofBoost(row map[string]interface{}) float64 {
	meta := decodeMemoryRowMeta(row["meta"])
	proof := len(meta.SourceMessageIDs)
	if proof <= 1 {
		return 1
	}
	boost := 1 + 0.1*math.Log2(float64(proof))
	if boost > 1.3 {
		return 1.3
	}
	return boost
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

// memoryFactTypeOfRow reads the classification the row was written with.
func memoryFactTypeOfRow(row map[string]interface{}) string {
	if factType := strings.TrimSpace(memoryStringParam(row["fact_type"])); factType != "" {
		return strings.ToLower(factType)
	}
	return strings.ToLower(strings.TrimSpace(decodeMemoryRowMeta(row["meta"]).FactType))
}
