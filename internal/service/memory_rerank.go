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
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"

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
	// A reranker's score is a ranking, not a gate: it is normalised inside the
	// pool and ordered, so no absolute floor is applied. The old floor — a
	// probability borrowed from another calibration — split the page into two
	// bands and handed every tie inside a band to a date sort.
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
// memoryRerankTemplates are the four relevance phrasings the decision head is
// calibrated on, asked per row and mean averaged. The earlier version asked
// only the first: a single phrasing leaves its own wording bias in the score,
// which is tolerable when the score is only compared against a fixed floor but
// not when it decides the order of a page — a row can win by matching the
// phrasing rather than the question.
//
// Verbatim from internal/agentic_rag/decisionhead/contract.go
// relevanceTemplates["en"]; duplicated rather than loaded because this path
// runs per request and must not read a contract file to rank a page.
var memoryRerankTemplates = []string{
	"Is the provided evidence relevant to the question: %s?",
	"Does the evidence have anything to do with the question: %s?",
	"Is the evidence on-topic for the question: %s?",
	"Is the evidence related to the question: %s?",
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
	// A rerank model ranks; the decision head gates. They are not interchangeable
	// and the order below is deliberate: ranking the page by the decision head's
	// probability was measured on forty contradiction questions at 0.441 against
	// the cross-encoder's 0.769, and even using it only to move rows it rejects
	// to the back scored 0.609 — the rows it rejects are the denials and the
	// older statements the page needs. So the ranker ranks, and the head stays
	// with its own job (deciding what to show the answer model).
	if ref := memoryRerankRef(mem); ref != "" {
		reranked, err := s.rerankWithModel(ctx, mem, ref, question, rows)
		if err == nil {
			return reranked
		}
		common.Warn("memory: rerank model unavailable, falling back: " + err.Error())
	}
	if ref := memoryDecisionRef(mem); ref != "" {
		reranked, err := s.rerankWithDecisionModel(ctx, mem, ref, question, rows)
		if err == nil {
			return reranked
		}
		common.Warn("memory: decision rerank unavailable, keeping the fused order: " + err.Error())
	}
	return rows
}

// memoryRerankDecisionConcurrency is how many decision requests may be in flight.
//
// Four relevance phrasings per row cost four questions each, and the endpoint
// accepts sixteen per request, so a two-hundred-row pool is fifty requests.
// Asking them one after another made the decision reranker slower than the
// answer it was ranking; asking four at a time keeps the phrasings and the
// pool without turning a page into a queue.
const memoryRerankDecisionConcurrency = 4

// rerankWithDecisionModel asks the decision model whether each row is relevant.
// Each row is asked every relevance phrasing (mean averaged, as the gate does)
// and the batches run concurrently: a serial loop of fifty requests spent more
// time than the answer it orders.
func (s *MemoryService) rerankWithDecisionModel(ctx context.Context, mem *entity.Memory, ref, question string, rows []*memoryFusionScore) ([]*memoryFusionScore, error) {
	target, err := NewModelFactory().resolveConfig(permission.WithTenantID(ctx, mem.TenantID), entity.ModelTypeDecision, ref)
	if err != nil {
		return nil, err
	}
	name := target.ModelName
	batchRows := memoryRerankBatchPassages
	if batchRows <= 0 {
		batchRows = 1
	}
	type batch struct{ start, end int }
	batches := make([]batch, 0, (len(rows)+batchRows-1)/batchRows)
	for start := 0; start < len(rows); start += batchRows {
		end := start + batchRows
		if end > len(rows) {
			end = len(rows)
		}
		batches = append(batches, batch{start: start, end: end})
	}

	// Indexed results merged on this goroutine only: no lock is needed and the
	// race detector stays clean.
	type outcome struct {
		scores map[int]float64
		counts map[int]int
		err    error
	}
	results := make([]outcome, len(batches))
	workers := memoryRerankDecisionConcurrency
	if workers > len(batches) {
		workers = len(batches)
	}
	var wg sync.WaitGroup
	next := make(chan int, len(batches))
	for i := range batches {
		next <- i
	}
	close(next)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range next {
				current := batches[index]
				scores := make(map[int]float64, current.end-current.start)
				counts := make(map[int]int, current.end-current.start)
				questions := make(map[string]modelModule.Question, (current.end-current.start)*len(memoryRerankTemplates))
				for i := current.start; i < current.end; i++ {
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
					results[index] = outcome{}
					continue
				}
				response, decideErr := target.Driver.Decide(ctx, &name, &modelModule.DecideRequest{
					State:     map[string]string{"passage": ""},
					Questions: questions,
				}, target.APIConfig, nil)
				if decideErr != nil {
					results[index] = outcome{err: decideErr}
					continue
				}
				if response != nil {
					for key, answer := range response.Answers {
						if answer.Noul == nil {
							continue
						}
						var index2, phrasing int
						if _, scanErr := fmt.Sscanf(key, "p%d_t%d", &index2, &phrasing); scanErr != nil {
							continue
						}
						if index2 < 0 || index2 >= len(rows) {
							continue
						}
						scores[index2] += *answer.Noul
						counts[index2]++
					}
				}
				results[index] = outcome{scores: scores, counts: counts}
			}
		}()
	}
	wg.Wait()

	probs := make([]float64, len(rows))
	judged := make([]bool, len(rows))
	for _, result := range results {
		if result.err != nil {
			// A failed batch leaves its rows unjudged rather than scored zero:
			// an outage must not delete evidence, and orderMemoryRerank keeps
			// unjudged rows after the judged ones in fused order.
			continue
		}
		for index, sum := range result.scores {
			if result.counts[index] > 0 {
				probs[index] = sum / float64(result.counts[index])
				judged[index] = true
			}
		}
	}
	return orderMemoryRerankByGate(rows, probs, judged, memoryDecisionGateProb), nil
}

// memoryDecisionGateProb is the decision head's calibrated operating point: the
// probability at which the gate says a passage is worth showing. It is a GATE
// threshold, not a relevance score, and the difference is the whole reason this
// path orders by confidence groups instead of by value.
//
// Measured on forty contradiction questions, ordering the page by the decision
// head's probability scored 0.444 against the cross-encoder's 0.769 (25 of 36
// questions worse): the head answers "is this passage needed", which is near-1
// for anything on topic, so the spread it produces is mostly noise and sorting
// on it replaces a real ranking with that noise. Grouping by its confident
// verdict and keeping the fused order inside each group lets the gate move a
// row only when it is sure, which is what a gate is calibrated for.
const memoryDecisionGateProb = 0.80

// orderMemoryRerankByGate keeps the fused order and uses the judge's confidence
// only to decide which rows lead. Rows the gate passes keep the order the arms
// fused them in; rows it rejects follow, also in fused order. A judge that is
// confident about everything (or nothing) therefore changes nothing, which is
// the correct outcome for a scorer that cannot rank.
func orderMemoryRerankByGate(rows []*memoryFusionScore, probs []float64, judged []bool, threshold float64) []*memoryFusionScore {
	kept := make([]*memoryFusionScore, 0, len(rows))
	deferred := make([]*memoryFusionScore, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	appendRow := func(target *[]*memoryFusionScore, row *memoryFusionScore) {
		if fingerprint := memoryRowFingerprint(row.Row); fingerprint != "" {
			if _, duplicate := seen[fingerprint]; duplicate {
				return
			}
			seen[fingerprint] = struct{}{}
		}
		*target = append(*target, row)
	}
	for i, row := range rows {
		row.RerankScore, row.Reranked = probs[i], judged[i]
		if judged[i] && probs[i] >= threshold {
			appendRow(&kept, row)
			continue
		}
		appendRow(&deferred, row)
	}
	return append(kept, deferred...)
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
	normaliseRerankScores(probs, judged)
	return orderMemoryRerank(rows, probs, judged), nil
}

// normaliseRerankScores maps the judged scores onto 0..1 within the pool.
//
// Every rerank provider answers on its own scale: a cross-encoder returns a
// score, another returns a logit or a 0..100 number, and the decision head
// returns a probability. The ordering rules are written in 0..1 terms, so a
// provider answering in logits left every row above the floor, made the tie
// window meaningless and handed the order to the tie-break instead of the
// reranker. Relative scores are what a reranker is for: it competes within one
// pool, never across pools.
func normaliseRerankScores(probs []float64, judged []bool) {
	smallest := math.Inf(1)
	largest := math.Inf(-1)
	for i := range probs {
		if !judged[i] {
			continue
		}
		if probs[i] < smallest {
			smallest = probs[i]
		}
		if probs[i] > largest {
			largest = probs[i]
		}
	}
	if math.IsInf(smallest, 1) {
		return
	}
	span := largest - smallest
	for i := range probs {
		if !judged[i] {
			continue
		}
		if span <= 1e-9 {
			// No discrimination in this pool: every score is the same, so the
			// order has to come from the arms that did rank the rows.
			probs[i] = 0.5
			continue
		}
		probs[i] = (probs[i] - smallest) / span
	}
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
	judgedOrder := make([]int, 0, len(rows))
	unjudged := make([]int, 0, len(rows))
	for i := range rows {
		if !judged[i] {
			unjudged = append(unjudged, i)
			continue
		}
		rows[i].RerankScore, rows[i].Reranked = probs[i], true
		judgedOrder = append(judgedOrder, i)
	}
	// Highest probability first, and everything the judge could not separate
	// keeps the order the recall arms fused. The earlier version broke those
	// ties by recency, which on a coarse judge score moved whole pages onto
	// "newest first": it replaced a ranking with a date sort, and the page lost
	// the topical order the arms had found. A tie means the judge has no
	// opinion, so the arms' opinion is the one to keep; recency still nudges
	// near ties, but in applyMemoryRowBoosts, after the rerank.
	sort.SliceStable(judgedOrder, func(a, b int) bool {
		return probs[judgedOrder[a]] > probs[judgedOrder[b]]
	})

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
	for _, index := range judgedOrder {
		appendRow(index)
	}
	// Rows the judge never ruled on are kept in their fused order: an outage
	// must not delete evidence.
	for _, index := range unjudged {
		appendRow(index)
	}
	return out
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

// memoryDateBalanceFloor is the smallest share of the page a session keeps once
// the page is balanced, so a page of six dates does not leave a session with a
// single row.
const memoryDateBalanceFloor = 8

// memoryDateCoverage is how much of the page's rows the "sessions" must hold:
// dates are taken from the largest downwards until this share of the pool is
// covered, which separates real sessions from the handful of rows that carry an
// incidental date (a relative-time mention, a stray anchor).
const memoryDateCoverage = 0.9

// balanceMemoryPageByDate caps how much of the page one session may take.
//
// Relevance answers "which rows are about this", and a conversation's last
// session restates what came before it, so the most relevant rows cluster on it:
// measured on BEAM, 46 of 60 rows came from the last session while the corpus
// holds only 38% of its rows there. A question that asks for an order, a count
// across time, or a summary then has nothing to order or count, and the newest
// value of an attribute loses to an older restatement of it. The cap keeps every
// session that has evidence represented; the rows it holds back still follow, so
// an offset past the page keeps walking the same order.
//
// A pool no deeper than the page is still balanced. The early return used to
// skip it on the grounds that nothing had been fetched from the other sessions,
// but the cap is a per-date share of the page, not of the pool: a pool of
// exactly one page with 40 rows on its newest date still has to give the older
// dates their share, and skipping it made the balance a no-op on every memory
// without a reranker.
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

	capPerDate := limit / len(sessions)
	if capPerDate < memoryDateBalanceFloor {
		capPerDate = memoryDateBalanceFloor
	}
	taken := make(map[string]int, len(sessions))
	page := make([]*memoryFusionScore, 0, len(rows))
	rest := make([]*memoryFusionScore, 0, len(rows))
	for i, row := range rows {
		key := memoryRowDateKey(row.Row)
		_, inSession := sessions[key]
		// Keep undated rows and low-rank incidental dates in rest so they are never
		// promoted ahead of real session rows, but preserve rare event dates that
		// already ranked inside the page instead of kicking RRF/rerank leaders past
		// the page boundary.
		if key == "" || len(page) >= limit || (!inSession && i >= limit) || taken[key] >= capPerDate {
			rest = append(rest, row)
			continue
		}
		taken[key]++
		page = append(page, row)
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
