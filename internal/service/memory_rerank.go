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

package service

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/permission"
)

// Memory recall reranks after fusion, the way hindsight's recall does: the four
// arms decide what is a candidate, one relevance model decides the order.
//
// The decision model comes first because it is the sharper judge — it answers
// "is this evidence relevant to the question" with a calibrated probability
// instead of a similarity score — and it is already configured for consolidation
// triage, so a memory that has one gets reranking for free. A reranking model is
// the fallback for deployments that only configured one. Neither is an error:
// without both the fused order stands, which is what memory recall was before
// this stage existed.
const (
	// memoryRerankDepthFactor is how much deeper than the page the fused pool
	// goes. A reranker that only sees the rows RRF already picked for the page
	// cannot change the page, and the arms are now deep enough that a second
	// session's rows can appear below the page's head: on BEAM the evidence for
	// many questions sat at rank 60-200 of the fused list, which a 3x pool never
	// showed the judge.
	memoryRerankDepthFactor = 5
	// memoryNoRerankDepthFactor is the same idea for a memory with no decision
	// model. Nothing reorders the pool there, but the date balance still has to
	// cut from something deeper than the page or it has nothing to cut. Three
	// times the page leaves room to backfill exact fact/observation duplicates.
	memoryNoRerankDepthFactor = 3
	// memoryRerankPoolCap bounds that pool. It is a fixed number rather than
	// memoryArmCandidateCap*4 (480): every judged row is one decision-model
	// question, so the cap is a cost ceiling, not a free depth increase.
	memoryRerankPoolCap = 300
	// memoryRerankMinProb is hindsight's relevance floor, from the calibration in
	// internal/agentic_rag/decision_judge.go (0.80/0.71 relevance separation at
	// this operating point). It separates the page's head from its tail; it does
	// not delete: a row under the floor still follows the rows above it, because
	// a judge that calls a stale value irrelevant would otherwise drop the one
	// row a "what is it now" question needs.
	memoryRerankMinProb = 0.30
	// memoryRerankTimeTieWindow is how close two probabilities must be before
	// "which row is newer" decides their order. The judge scores a superseded
	// value and its replacement almost identically — they are the same statement
	// with a different number — so on BEAM the older wording won on a few
	// thousandths. Within this window the newer row leads, which is what makes an
	// update read as the current value instead of its history.
	memoryRerankTimeTieWindow = 0.05
	// memoryRerankMaxChars caps the passage sent to the judge. The calibration
	// judged passages up to 6000 characters, so a longer row must be cut to the
	// same span rather than judged on a different one.
	memoryRerankMaxChars = 6000
)

// memoryRerankTemplates is the relevance question, verbatim from
// internal/agentic_rag/decision_judge.go:decisionRelevanceTemplates. It is one
// phrasing, not four, because the floor below was calibrated on a single
// phrasing: averaging four phrasings shifts the mean down by roughly 0.15, so
// reusing the single-phrasing floor with four would reject rows the calibration
// says are relevant. The sentence is copied rather than imported because that
// package owns the agentic gate; it is the contract with the endpoint, not code.
var memoryRerankTemplates = []string{
	"Is the provided evidence relevant to the question: %s?",
}

// memoryRerankBatchPassages is how many rows one decision request carries: one
// question per row, up to what the endpoint accepts.
var memoryRerankBatchPassages = modelModule.MaxDecisionQuestions / len(memoryRerankTemplates)

// memoryRerankEnabled reports whether the memory configures any reranker. It is
// also what decides the fusion depth, so an unconfigured memory keeps the
// shallower pool it had before.
func memoryRerankEnabled(mem *entity.Memory) bool {
	return memoryDecisionRef(mem) != "" || memoryRerankRef(mem) != ""
}

// memoryDecisionRef is the decision model the memory named, preferring the
// resolved row id (TenantDecisionID) over the reference the operator typed, in
// the same order as internal/agentic_rag's resolver.
func memoryDecisionRef(mem *entity.Memory) string {
	if mem == nil {
		return ""
	}
	if mem.TenantDecisionID != nil {
		if id := strings.TrimSpace(*mem.TenantDecisionID); id != "" {
			return id
		}
	}
	if mem.DecisionID != nil {
		return strings.TrimSpace(*mem.DecisionID)
	}
	return ""
}

// memoryRerankRef is the reranking model the memory named.
func memoryRerankRef(mem *entity.Memory) string {
	if mem == nil {
		return ""
	}
	if mem.RerankID != nil {
		if ref := strings.TrimSpace(*mem.RerankID); ref != "" {
			return ref
		}
	}
	if mem.TenantRerankID != nil {
		return strings.TrimSpace(*mem.TenantRerankID)
	}
	return ""
}

// rerankMemoryRows orders the fused candidates by relevance. A failure of the
// configured judge leaves the fused order untouched and is logged: reranking is
// an improvement over RRF, not a precondition for returning anything.
func (s *MemoryService) rerankMemoryRows(ctx context.Context, mem *entity.Memory, question string, rows []*memoryFusionScore) []*memoryFusionScore {
	question = strings.TrimSpace(question)
	if len(rows) < 2 || question == "" {
		return rows
	}
	if ref := memoryDecisionRef(mem); ref != "" {
		reranked, err := s.rerankWithDecisionModel(ctx, mem, ref, question, rows)
		if err == nil {
			return reranked
		}
		common.Warn("memory: decision rerank unavailable, falling back: " + err.Error())
	}
	if ref := memoryRerankRef(mem); ref != "" {
		reranked, err := s.rerankWithModel(ctx, mem, ref, question, rows)
		if err == nil {
			return reranked
		}
		common.Warn("memory: rerank model unavailable, keeping the fused order: " + err.Error())
	}
	return rows
}

// rerankWithDecisionModel asks the decision model whether each row is relevant.
// Rows are judged in batches — the endpoint takes several questions in one
// request — and the templates are asked per row, mean averaged, exactly as the
// agentic gate asks them.
func (s *MemoryService) rerankWithDecisionModel(ctx context.Context, mem *entity.Memory, ref, question string, rows []*memoryFusionScore) ([]*memoryFusionScore, error) {
	target, err := NewModelFactory().resolveConfig(permission.WithTenantID(ctx, mem.TenantID), entity.ModelTypeDecision, ref)
	if err != nil {
		return nil, err
	}
	name := target.ModelName
	probs := make([]float64, len(rows))
	judged := make([]bool, len(rows))
	for start := 0; start < len(rows); start += memoryRerankBatchPassages {
		end := start + memoryRerankBatchPassages
		if end > len(rows) {
			end = len(rows)
		}
		questions := make(map[string]modelModule.Question, (end-start)*len(memoryRerankTemplates))
		for i := start; i < end; i++ {
			passage := memoryRerankPassage(memoryRowText(rows[i].Row))
			if passage == "" {
				continue
			}
			for j, template := range memoryRerankTemplates {
				questions[fmt.Sprintf("p%d_t%d", i, j)] = modelModule.Noul{
					Instructions: fmt.Sprintf(template, question) + "\n\nEvidence:\n" + passage,
				}
			}
		}
		if len(questions) == 0 {
			continue
		}
		response, decideErr := target.Driver.Decide(ctx, &name, &modelModule.DecideRequest{
			State:     map[string]string{"passage": ""},
			Questions: questions,
		}, target.APIConfig, nil)
		if decideErr != nil {
			return nil, decideErr
		}
		if response == nil {
			continue
		}
		sums := make([]float64, len(rows))
		counts := make([]int, len(rows))
		for key, answer := range response.Answers {
			if answer.Noul == nil {
				continue
			}
			var index, phrasing int
			if _, scanErr := fmt.Sscanf(key, "p%d_t%d", &index, &phrasing); scanErr != nil {
				continue
			}
			if index < 0 || index >= len(rows) {
				continue
			}
			sums[index] += *answer.Noul
			counts[index]++
		}
		for i := range rows {
			if counts[i] > 0 {
				probs[i] = sums[i] / float64(counts[i])
				judged[i] = true
			}
		}
	}
	return orderMemoryRerank(rows, probs, judged), nil
}

// rerankWithModel asks a reranking model for a relevance score per row.
func (s *MemoryService) rerankWithModel(ctx context.Context, mem *entity.Memory, ref, question string, rows []*memoryFusionScore) ([]*memoryFusionScore, error) {
	model, err := NewModelFactory().NewRerankModel(permission.WithTenantID(ctx, mem.TenantID), ref)
	if err != nil {
		return nil, err
	}
	documents := make([]string, len(rows))
	for i, entry := range rows {
		documents[i] = memoryRowText(entry.Row)
	}
	response, err := model.ModelDriver.Rerank(ctx, model.ModelName, modelModule.RerankRequest{
		Query:     question,
		Documents: documents,
	}, model.APIConfig, &modelModule.RerankConfig{TopN: len(rows)}, nil)
	if err != nil {
		return nil, err
	}
	if response == nil {
		return nil, fmt.Errorf("memory: rerank model returned no result")
	}
	probs := make([]float64, len(rows))
	judged := make([]bool, len(rows))
	for _, item := range response.Data {
		if item.Index < 0 || item.Index >= len(rows) {
			continue
		}
		probs[item.Index] = item.RelevanceScore
		judged[item.Index] = true
	}
	return orderMemoryRerank(rows, probs, judged), nil
}

// orderMemoryRerank turns per-row relevance into an order.
//
// Rows are ordered by probability, near-identical text collapses to one row, and
// rows under the floor follow the relevant ones instead of being dropped: the
// pool is what the arms found, and a judge's "not relevant to this question" is
// not evidence that the row is wrong. Dropping it is how the newer value of an
// attribute disappeared from the page while its stale copy stayed.
//
// Rows the judge never ruled on are kept and appended in their fused order: a
// judge outage must not delete evidence.
func orderMemoryRerank(rows []*memoryFusionScore, probs []float64, judged []bool) []*memoryFusionScore {
	strong := make([]memoryRerankRanked, 0, len(rows))
	weak := make([]memoryRerankRanked, 0, len(rows))
	unjudged := make([]int, 0, len(rows))
	for i := range rows {
		if !judged[i] {
			unjudged = append(unjudged, i)
			continue
		}
		rows[i].RerankScore, rows[i].Reranked = probs[i], true
		ranked := memoryRerankRanked{index: i, prob: probs[i]}
		if probs[i] >= memoryRerankMinProb {
			strong = append(strong, ranked)
			continue
		}
		weak = append(weak, ranked)
	}

	out := make([]*memoryFusionScore, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	appendRow := func(index int) {
		if fingerprint := memoryRowFingerprint(rows[index].Row); fingerprint != "" {
			if _, duplicate := seen[fingerprint]; duplicate {
				return
			}
			seen[fingerprint] = struct{}{}
		}
		out = append(out, rows[index])
	}
	for _, band := range [][]memoryRerankRanked{strong, weak} {
		orderMemoryRerankBand(rows, band)
		for _, entry := range band {
			appendRow(entry.index)
		}
	}
	for _, index := range unjudged {
		appendRow(index)
	}
	return out
}

// memoryRerankRanked is one judged row's relevance, kept beside its index so a
// band can be ordered without copying the rows themselves.
type memoryRerankRanked struct {
	index int
	prob  float64
}

// orderMemoryRerankBand orders one relevance band: highest probability first,
// and where two rows are too close for the judge to tell apart, the newer row
// first. A superseded value and its replacement are the same statement with a
// different number, so a judge scores them within noise of each other and the
// order between them has to come from time, not from a few thousandths.
func orderMemoryRerankBand(rows []*memoryFusionScore, band []memoryRerankRanked) {
	sort.SliceStable(band, func(a, b int) bool { return band[a].prob > band[b].prob })
	for start := 0; start < len(band); {
		end := start + 1
		for end < len(band) && band[start].prob-band[end].prob <= memoryRerankTimeTieWindow {
			end++
		}
		if end-start > 1 {
			sort.SliceStable(band[start:end], func(a, b int) bool {
				return memoryRowNewer(rows[band[start+a].index].Row, rows[band[start+b].index].Row)
			})
		}
		start = end
	}
}

// memoryRowNewer reports whether the left row happened later than the right one.
// A row with no usable timestamp counts as the oldest, so the rows that carry one
// lead the tie. Timestamps are day-granular, so two statements from the same
// session tie; the message id breaks that tie, because rows are written in the
// order the conversation produced them.
func memoryRowNewer(left, right map[string]interface{}) bool {
	leftAt, leftOK := memoryRowAnchor(left)
	rightAt, rightOK := memoryRowAnchor(right)
	if !leftOK || !rightOK {
		return leftOK && !rightOK
	}
	if leftAt.Equal(rightAt) {
		return memoryRowSequence(left) > memoryRowSequence(right)
	}
	return leftAt.After(rightAt)
}

// memoryRowSequence is the message id as a number: the row's place in the
// conversation. Anything unparsable counts as zero, which keeps rows without an
// id ordered as before.
func memoryRowSequence(row map[string]interface{}) float64 {
	sequence, err := strconv.ParseFloat(strings.TrimSpace(memoryStringParam(row["message_id"])), 64)
	if err != nil {
		return 0
	}
	return sequence
}

// memoryDateBalanceFloor caps how many slots per session are reserved during
// date balancing; total reserved slots stay within half the page so high-ranked
// rows from a dominant session are not displaced by an equal per-date ceiling.
const memoryDateBalanceFloor = 6

// memoryDateBalanceMinRerankRatio gates cross-boundary promotions (i >= limit)
// against the page cutoff's rerank score when rows were reranked.
const memoryDateBalanceMinRerankRatio = 0.5

// memoryDateCoverage is how much of the page's rows the "sessions" must hold:
// dates are taken from the largest downwards until this share of the pool is
// covered, which separates real sessions from the handful of rows that carry an
// incidental date (a relative-time mention, a stray anchor).
const memoryDateCoverage = 0.9

// balanceMemoryPageByDate reserves a small per-session floor so multi-session
// queries keep every represented session on the page, then fills the remaining
// slots in original ranked order without an equal per-date ceiling.
func balanceMemoryPageByDate(rows []*memoryFusionScore, limit int) []*memoryFusionScore {
	if limit <= 0 || len(rows) < 2 {
		return rows
	}
	counts := make(map[string]int, len(rows))
	total := 0
	for _, row := range rows {
		key := memoryRowDateKey(row.Row)
		if key == "" {
			continue
		}
		counts[key]++
		total++
	}
	if len(counts) < 2 {
		return rows
	}

	type dateCount struct {
		key   string
		count int
	}
	ranked := make([]dateCount, 0, len(counts))
	for key, count := range counts {
		ranked = append(ranked, dateCount{key: key, count: count})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].count != ranked[j].count {
			return ranked[i].count > ranked[j].count
		}
		return ranked[i].key > ranked[j].key
	})
	sessions := make(map[string]struct{}, len(ranked))
	covered := 0
	for _, entry := range ranked {
		sessions[entry.key] = struct{}{}
		covered += entry.count
		if float64(covered) >= float64(total)*memoryDateCoverage {
			break
		}
	}
	if len(sessions) < 2 {
		return rows
	}

	floorPerDate := limit / (2 * len(sessions))
	if floorPerDate > memoryDateBalanceFloor {
		floorPerDate = memoryDateBalanceFloor
	}
	if floorPerDate < 1 {
		floorPerDate = 1
	}

	var minPromotionRerank float64
	if limit <= len(rows) && rows[limit-1].Reranked {
		minPromotionRerank = rows[limit-1].RerankScore * memoryDateBalanceMinRerankRatio
	}

	chosen := make([]bool, len(rows))
	taken := make(map[string]int, len(sessions))
	selected := 0

	// Pass 1: guarantee each session date up to floorPerDate slots, gating tail
	// promotions (i >= limit) on rerank relevance when reranked scores exist.
	for i, row := range rows {
		if selected >= limit {
			break
		}
		key := memoryRowDateKey(row.Row)
		if _, inSession := sessions[key]; !inSession || taken[key] >= floorPerDate {
			continue
		}
		if i >= limit && row.Reranked && row.RerankScore < minPromotionRerank {
			continue
		}
		chosen[i] = true
		taken[key]++
		selected++
	}

	// Pass 2: fill remaining page slots strictly by rank, keeping undated rows
	// and far-tail incidental dates in rest while preserving high-ranked
	// minority event dates already inside the page.
	for i, row := range rows {
		if selected >= limit {
			break
		}
		if chosen[i] {
			continue
		}
		key := memoryRowDateKey(row.Row)
		_, inSession := sessions[key]
		if key == "" || (!inSession && i >= limit) {
			continue
		}
		chosen[i] = true
		selected++
	}

	page := make([]*memoryFusionScore, 0, selected)
	rest := make([]*memoryFusionScore, 0, len(rows)-selected)
	for i, row := range rows {
		if chosen[i] {
			page = append(page, row)
		} else {
			rest = append(rest, row)
		}
	}
	return append(page, rest...)
}

// groupMemoryPageByChronology keeps the page's selection relevance-driven but
// its presentation chronological inside a session.
//
// Relevance alone picks the right rows and the wrong order: adjacent rows then
// come from different sessions, and a summarization or "did this ever happen"
// question reads a discontinuous page. Measured on BEAM, the share of adjacent
// rows that shared a day fell from 0.72 to 0.53 when the arms stopped sorting by
// time, and summarization/abstention/knowledge_update lost 7 questions between
// them while page-head evidence density rose 41%. The page therefore keeps the
// rows relevance chose, groups them by session and day, orders the groups by
// their best fused score (so the most relevant session still leads) and the rows
// inside a group by time.
func groupMemoryPageByChronology(rows []*memoryFusionScore, limit int) []*memoryFusionScore {
	if limit < 2 || len(rows) < 2 {
		return rows
	}
	if limit > len(rows) {
		limit = len(rows)
	}
	page := rows[:limit]
	buckets := make(map[string][]*memoryFusionScore, len(page))
	order := make([]string, 0, len(page))
	best := make(map[string]float64, len(page))
	for _, row := range page {
		key := memoryRowChronologyKey(row.Row)
		if _, ok := buckets[key]; !ok {
			order = append(order, key)
			best[key] = row.Score
		}
		if row.Score > best[key] {
			best[key] = row.Score
		}
		buckets[key] = append(buckets[key], row)
	}
	sort.SliceStable(order, func(i, j int) bool {
		if best[order[i]] != best[order[j]] {
			return best[order[i]] > best[order[j]]
		}
		return order[i] < order[j]
	})
	grouped := make([]*memoryFusionScore, 0, len(page))
	for _, key := range order {
		bucket := buckets[key]
		sort.SliceStable(bucket, func(i, j int) bool {
			return memoryRowSortKey(bucket[i].Row) < memoryRowSortKey(bucket[j].Row)
		})
		grouped = append(grouped, bucket...)
	}
	return append(grouped, rows[limit:]...)
}

// memoryRowChronologyKey is the group a row is presented in: the session that
// recorded it plus the day it happened. The session is the stronger signal
// because one conversation's statements share a narrative; the day splits a
// long session into the pieces it was told in.
func memoryRowChronologyKey(row map[string]interface{}) string {
	session := strings.TrimSpace(memoryStringParam(row["session_id"]))
	return session + "\x00" + memoryRowDateKey(row)
}

// memoryRowDateKey is the day a row belongs to for balancing: when it happened,
// else when it was said. A row with neither has no day and is never counted as
// a session.
func memoryRowDateKey(row map[string]interface{}) string {
	anchor, ok := memoryRowAnchor(row)
	if !ok {
		return ""
	}
	return anchor.Format("2006-01-02")
}

// memoryRowText is the row's searchable text: the stored content of a fact or
// message row.
func memoryRowText(row map[string]interface{}) string {
	return strings.TrimSpace(memoryStringParam(row["content"]))
}

// memoryRerankPassage cuts a passage to the span the relevance calibration used,
// on a rune boundary so a multi-byte character is never halved.
func memoryRerankPassage(text string) string {
	runes := []rune(text)
	if len(runes) <= memoryRerankMaxChars {
		return text
	}
	return string(runes[:memoryRerankMaxChars])
}

// memoryRowFingerprint is the text two rows must share to count as the same
// statement once relevance orders them: case and whitespace do not distinguish
// a memory worth showing twice.
func memoryRowFingerprint(row map[string]interface{}) string {
	text := strings.ToLower(memoryRowText(row))
	if text == "" {
		return ""
	}
	return strings.Join(strings.Fields(text), " ")
}

// pairMemoryConflicts moves a denial next to the claim it contradicts, so the
// two statements reach the model together instead of 40 rows apart.
//
// Measured on BEAM: the denial was already in the page ("the user has never
// implemented Bootstrap components", index 55 of 60) but the model answered from
// the affirmative rows near the top and never reported the conflict. Relevance
// ranks each row on its own, so nothing puts a contradiction beside its other
// half; this pass does, and it tags both rows with the other's id so the answer
// can name them.
//
// Two rows are about the same thing when they share a term that is not already
// everywhere in the page: "flask" identifies a topic, "the"/"user"/"project" do
// not (they are stop words) and neither does a word half the page repeats.
func pairMemoryConflicts(rows []*memoryFusionScore, limit int) []*memoryFusionScore {
	if limit <= 0 || len(rows) < 2 {
		return rows
	}
	if limit > len(rows) {
		limit = len(rows)
	}
	terms := make([]map[string]struct{}, limit)
	denied := make([]bool, limit)
	docFreq := make(map[string]int, 64)
	for i := 0; i < limit; i++ {
		text := memoryRowText(rows[i].Row)
		terms[i] = memoryRowTerms(text)
		denied[i] = memoryRowDenied(text)
		for term := range terms[i] {
			docFreq[term]++
		}
	}
	// A term repeated across the page says nothing about which rows match:
	// "probability" appears in half of a maths conversation, "flask" in a few.
	// A twentieth (with a floor of two) is tight enough that a topic word
	// survives while a conversation-wide one does not — at a tenth, rows about
	// two unrelated topics still shared a word often enough to pair them, and a
	// wrongly paired conflict made the answer about the conflict instead.
	rare := limit / 20
	if rare < 2 {
		rare = 2
	}
	distinctive := func(term string) bool { return docFreq[term] <= rare }

	// anchored[anchor] lists the denials that belong right after it; a moved row
	// is skipped where it used to sit, so nothing is duplicated.
	anchored := make(map[int][]int, limit)
	moved := make([]bool, limit)
	for i := 0; i < limit; i++ {
		if !denied[i] {
			continue
		}
		for j := 0; j < i; j++ {
			if denied[j] {
				continue
			}
			if !memoryRowsShareTerms(terms[i], terms[j], distinctive) {
				continue
			}
			anchored[j] = append(anchored[j], i)
			moved[i] = true
			memoryRowMarkConflict(rows[j].Row, memoryRowID(rows[i].Row))
			memoryRowMarkConflict(rows[i].Row, memoryRowID(rows[j].Row))
			break
		}
	}
	if len(anchored) == 0 {
		return rows
	}

	out := make([]*memoryFusionScore, 0, len(rows))
	for i := 0; i < limit; i++ {
		if moved[i] {
			continue
		}
		out = append(out, rows[i])
		for _, index := range anchored[i] {
			out = append(out, rows[index])
		}
	}
	return append(out, rows[limit:]...)
}

// memoryRowMarkConflict tags a row with the id of the row it argues with. The
// tag rides on the row rather than in its text: the text is what the answer
// quotes, and a marker inside it would be quoted too.
func memoryRowMarkConflict(row map[string]interface{}, otherID string) {
	if otherID == "" || row == nil {
		return
	}
	if _, exists := row["conflict_of"]; exists {
		return
	}
	row["conflict_of"] = otherID
}

// memoryRowID is the row's identity as the answer cites it: the message id the
// rows are keyed by.
func memoryRowID(row map[string]interface{}) string {
	return strings.TrimSpace(memoryStringParam(row["message_id"]))
}

// memoryRowDenied reports whether the row states that something is not the case.
// Only the leading negations matter: a row that says "the user has never written
// Flask routes" denies, one that says "no errors were found" is a result, not a
// denial of the topic, and the shared-term test keeps the two apart.
func memoryRowDenied(text string) bool {
	if text == "" {
		return false
	}
	lower := strings.ToLower(text)
	for _, denial := range memoryDenialWords {
		if denial.hasSpace {
			if strings.Contains(lower, denial.word) {
				return true
			}
			continue
		}
		for _, term := range memoryTextTerms(lower) {
			if term == denial.word {
				return true
			}
		}
	}
	return false
}

// memoryDenial is one way a sentence says "not": a word, or a phrase that only
// means denial when its parts stay together ("no longer", "没有").
type memoryDenial struct {
	word     string
	hasSpace bool
}

var memoryDenialWords = []memoryDenial{
	// A bare "not" is left out on purpose: "does not affect" and "not
	// necessarily" are statements about a detail, not denials of the topic, and
	// a maths conversation is full of them.
	{word: "never"},
	{word: "cannot"},
	{word: "haven't"},
	{word: "hasn't"},
	{word: "hadn't"},
	{word: "didn't"},
	{word: "doesn't"},
	{word: "don't"},
	{word: "wasn't"},
	{word: "isn't"},
	{word: "aren't"},
	{word: "no longer", hasSpace: true},
	{word: "没有", hasSpace: true},
	{word: "从未", hasSpace: true},
	{word: "未曾", hasSpace: true},
	{word: "不曾", hasSpace: true},
}

// memoryStopWords are the words that say nothing about the topic: function words
// plus the vocabulary every memory row shares (user, project, app), which would
// otherwise pair any denial with any claim in the same conversation.
var memoryStopWords = map[string]struct{}{}

func init() {
	for _, word := range []string{
		"the", "a", "an", "and", "or", "but", "if", "of", "to", "in", "on", "at",
		"for", "with", "from", "by", "as", "is", "are", "was", "were", "be", "been",
		"being", "has", "have", "had", "do", "does", "did", "will", "would", "can",
		"could", "should", "may", "might", "must", "this", "that", "these", "those",
		"it", "its", "they", "them", "their", "he", "she", "his", "her", "him",
		"you", "your", "i", "me", "my", "we", "our", "us", "there", "here", "what",
		"which", "who", "when", "where", "why", "how", "all", "any", "both", "each",
		"more", "most", "other", "some", "such", "than", "then", "too", "very",
		"also", "just", "only", "into", "over", "under", "about", "after", "before",
		"during", "while", "until", "since", "so", "up", "out", "off", "again",
		"user", "users", "project", "projects", "app", "application", "agent",
		"assistant", "conversation", "memory", "stated", "mentioned", "said",
		"has", "been", "now", "still", "yet", "already", "one", "two",
	} {
		memoryStopWords[word] = struct{}{}
	}
}

// memoryRowTerms is the row's content words: lowercased words for space-
// separated text, adjacent-character pairs for CJK. Pairs are enough to compare
// two sentences without a tokenizer, and they never cross a punctuation boundary
// because punctuation breaks the run.
func memoryRowTerms(text string) map[string]struct{} {
	terms := make(map[string]struct{}, 16)
	for _, term := range memoryTextTerms(strings.ToLower(text)) {
		terms[term] = struct{}{}
	}
	return terms
}

// memoryTextTerms splits lowercased text into comparable terms.
func memoryTextTerms(text string) []string {
	terms := make([]string, 0, 32)
	word := make([]rune, 0, 16)
	flushWord := func() {
		if len(word) >= 3 {
			candidate := string(word)
			if _, stop := memoryStopWords[candidate]; !stop {
				terms = append(terms, candidate)
			}
		}
		word = word[:0]
	}
	var previousCJK rune
	for _, r := range text {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			// A Latin word ends any CJK run, so a pair is never built across the
			// two scripts.
			previousCJK = 0
			word = append(word, r)
		case r >= 0x4E00 && r <= 0x9FFF:
			flushWord()
			if previousCJK != 0 {
				terms = append(terms, string([]rune{previousCJK, r}))
			}
			previousCJK = r
		default:
			flushWord()
			previousCJK = 0
		}
	}
	flushWord()
	return terms
}

// memoryRowsShareTerms reports whether two term sets overlap on a term that
// distinguishes them from the rest of the page.
func memoryRowsShareTerms(left, right map[string]struct{}, distinctive func(string) bool) bool {
	if len(left) == 0 || len(right) == 0 {
		return false
	}
	if len(left) > len(right) {
		left, right = right, left
	}
	for term := range left {
		if _, ok := right[term]; ok && distinctive(term) {
			return true
		}
	}
	return false
}

// memoryEarlierStateLimit / memoryEarlierStateChars bound what an observation's
// history contributes: the previous value is what a reader needs, the whole edit
// history is not.
const (
	memoryEarlierStateLimit = 3
	memoryEarlierStateChars = 160
)

// memoryEarlierStates renders the wording an observation replaced, newest first.
// A consolidated observation says "templates include register, login, dashboard
// and transactions"; without its history a reader cannot tell that dashboard was
// there before and transactions was added, which is exactly the update a
// knowledge-update question asks about.
func memoryEarlierStates(meta memoryRowMeta) string {
	history := meta.History
	if len(history) == 0 {
		return ""
	}
	keep := memoryEarlierStateLimit
	if len(history) < keep {
		keep = len(history)
	}
	parts := make([]string, 0, keep)
	for index := 0; index < keep; index++ {
		text := strings.TrimSpace(history[len(history)-1-index])
		if text == "" {
			continue
		}
		if runes := []rune(text); len(runes) > memoryEarlierStateChars {
			text = string(runes[:memoryEarlierStateChars]) + "…"
		}
		parts = append(parts, text)
	}
	return strings.Join(parts, " / ")
}
