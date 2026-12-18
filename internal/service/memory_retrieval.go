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
	"ragflow/internal/engine"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"ragflow/internal/common"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

const (
	// memoryArmCandidateCap bounds one arm. The pool has to be deep enough that a
	// row from an earlier session can still reach the page: at 40 a single
	// session's newest rows filled the whole arm and rows the question actually
	// matched were never seen by the fusion (measured on BEAM: 49 of 60 retrieved
	// rows came from the last session). 120 per arm is 480 fused candidates, from
	// which the page and the reranker pool are cut.
	memoryArmCandidateCap = 120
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

// memoryArmExplicitlyRequested reports whether the caller named this arm.
//
// It separates "the caller asked for it" from "it is on because no list was
// given": the temporal arm is gated behind a question window in the latter case
// only, so an ablation that asks for `temporal` alone still gets it.
func memoryArmExplicitlyRequested(params map[string]interface{}, arm memoryRetrievalArm) bool {
	for _, raw := range splitFilterValues(params["arms"]) {
		if strings.EqualFold(strings.TrimSpace(raw), arm.String()) {
			return true
		}
	}
	return false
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
// memorySupersededLastOn reports whether the page should lead with the
// statements that are still in force.
func memorySupersededLastOn(params map[string]interface{}) bool {
	return strings.EqualFold(memoryStringParam(params["superseded_last"]), "on")
}

// orderSupersededLast moves rows the memory closed behind the ones still in
// force, keeping every other order intact.
//
// invalid_at is the memory's own verdict that a later statement replaced this
// one: consolidation closes the old row when it folds in the new value. The
// retriever ignores that verdict today, so a page can lead with a value the
// conversation abandoned. A stable partition is enough to fix it and cannot
// reorder rows the memory never closed.
func orderSupersededLast(rows []*memoryFusionScore) []*memoryFusionScore {
	current := make([]*memoryFusionScore, 0, len(rows))
	superseded := make([]*memoryFusionScore, 0, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(memoryStringParam(row.Row["invalid_at"])) != "" {
			superseded = append(superseded, row)
			continue
		}
		current = append(current, row)
	}
	return append(current, superseded...)
}

// memoryFusionDepth is how many fused rows survive truncation.
//
// It is deeper than the page on purpose: the pool is what the date balance can
// cut from and what a reranker can reorder. Without a reranker the old code used
// offset+topN, which made balanceMemoryPageByDate a no-op on the default
// configuration because it never saw a pool deeper than the page.
// memoryValidityPushdownSupported reports whether the backing engine stores
// the numeric timestamp companions the as-of / window pushdown filters on.
func memoryValidityPushdownSupported(docEngine engine.DocEngine) bool {
	if docEngine == nil {
		return false
	}
	switch engine.Type(docEngine) {
	case engine.EngineElasticsearch, engine.EngineOpenSearch:
		return true
	default:
		return false
	}
}

// memoryFetchLimitForValidity bounds the pre-filter over-fetch: the engine is
// asked for enough rows to cover the page after the Go post-filter drops rows,
// without the fixed 100-row ceiling that made any page past 100 unreachable.
func memoryFetchLimitForValidity(offset, topN int) int {
	want := (offset + topN) * 2
	if want < maxMessageLimit {
		want = maxMessageLimit
	}
	return want
}

func memoryFusionDepth(offset, topN int, reranked bool) int {
	depth := offset + topN
	factor := memoryNoRerankDepthFactor
	if reranked {
		factor = memoryRerankDepthFactor
	}
	if deeper := offset + topN*factor; deeper > depth {
		depth = deeper
	}
	if depth > memoryRerankPoolCap {
		depth = memoryRerankPoolCap
	}
	return depth
}

func (s *MemoryService) searchFactsWithArms(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, validity memoryValidityFilter, question string, topN, offset int, params map[string]interface{}) ([]map[string]interface{}, common.ErrorCode, error) {
	if len(memories) == 0 || memories[0] == nil {
		return []map[string]interface{}{}, common.CodeSuccess, nil
	}
	trace := startMemoryFactTrace(params, topN, offset)
	defer trace.write()
	keywordsWeight := memoryFloatParam(params["keywords_similarity_weight"], 0.7)
	threshold := memoryFloatParam(params["similarity_threshold"], 0.2)
	limit := memoryArmCandidateCap
	enabled := memoryArmSelection(params)
	// The temporal arm is not a relevance arm: it returns the newest rows in the
	// window without reading the question, so on a static "what is the value of
	// X" question it votes for whichever session happened last. Measured on
	// BEAM, 42.9% of the rows it contributed carried the newest date while the
	// older dates carried none. It only earns a vote when the question or the
	// caller's filter actually names a time window; an explicit `arms=...` still
	// wins, which is what the ablation runs and the integration tests rely on.
	if enabled[memoryArmTemporal] && !memoryArmExplicitlyRequested(params, memoryArmTemporal) {
		if _, hasWindow := memoryQuestionWindow(question, validity); !hasWindow {
			delete(enabled, memoryArmTemporal)
		}
	}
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
	var semanticDenseExpr *enginetypes.MatchDenseExpr
	if enabled[memoryArmSemantic] {
		attempted++
		if denseExpr, err := s.memoryMessageDenseExpr(ctx, question, memories[0], limit, threshold); err != nil {
			noteArmError(err)
		} else {
			semanticDenseExpr = denseExpr
			if rows, err := s.searchMemoryArm(ctx, memories, conditionDict, []interface{}{denseExpr}, limit, nil); err != nil {
				noteArmError(err)
			} else {
				succeeded++
				arms = append(arms, memoryArmResult{Name: memoryArmSemantic.String(), Weight: 1, Rows: rows})
			}
		}
	}
	if enabled[memoryArmBm25] {
		attempted++
		if rows, err := s.searchMemoryArm(ctx, memories, conditionDict, []interface{}{memoryMessageTextExpr(question, threshold)}, limit, nil); err != nil {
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
		// The temporal arm is the only one ordered by time: it answers "what
		// happened around this window", so its newest rows ARE its ranking. The
		// other three are ordered by their own relevance; sorting them by
		// valid_at made every arm return "the newest rows that matched", which
		// the fusion then read as the ranking (see searchMemoryArm).
		orderBy := (&enginetypes.OrderByExpr{}).Desc("valid_at")
		if rows, err := s.searchMemoryArm(ctx, memories, conditionDict, nil, limit, orderBy); err != nil {
			noteArmError(err)
		} else {
			succeeded++
			arms = append(arms, memoryArmResult{Name: memoryArmTemporal.String(), Weight: memoryTemporalArmWeight, Rows: rows})
		}
	}
	if trace != nil {
		for _, arm := range arms {
			trace.rows(arm.Name, arm.Rows)
		}
	}
	if attempted > 0 && succeeded == 0 {
		return nil, common.CodeServerError, firstErr
	}

	// The pool handed to the reranker is deeper than the page: a reranker that
	// only sees the rows RRF already chose for the page cannot change the page.
	//
	// The depth is also what the date balance can cut from. Without a reranker
	// the pool used to equal the page, and balanceMemoryPageByDate returned early
	// on "no deeper than the page", so the balance never ran on the default
	// configuration. Both paths therefore fetch past the page; the arms already
	// cap at memoryArmCandidateCap, so this only moves the truncation point.
	// The depth has to include the offset: with depth computed for page one only,
	// everything after the fixed head was sliced away and any page past it came
	// back empty.
	depth := memoryFusionDepth(offset, topN, memoryRerankEnabled(memories[0]))

	// Keep the fused tail for later offsets, but rerank only the same bounded
	// head on every request for a given page size.
	fused := fuseMemoryArms(arms, memoryRRFDefaultK, memoryRerankPoolCap, trace)
	trace.fused("rrf", fused)
	head := memoryFusionPool(fused, depth)
	candidates := make([]*memoryFusionScore, 0, len(head))
	tail := make([]*memoryFusionScore, 0, len(fused)-len(head))
	for i, entry := range fused {
		if validity.active() && !validity.matches(entry.Row) {
			continue
		}
		if i < len(head) {
			candidates = append(candidates, entry)
		} else {
			tail = append(tail, entry)
		}
	}
	trace.fused("validity", candidates)
	candidates = s.rerankMemoryRows(ctx, memories[0], question, candidates)
	// The boosts correct the probability a row already has: recency, a closed
	// validity, and how many statements agree. They are small multipliers, so
	// they reorder near-ties and never lift an unjudged row over a judged one.
	applyMemoryRowBoosts(candidates, params)
	trace.fused("after_ranking", candidates)
	// After the boosts, not before: applyMemoryRowBoosts re-sorts the list by
	// score, which undid the partition whenever it ran last. The pass is
	// opt-in because a contradiction question needs the closed row.
	if memorySupersededLastOn(params) {
		candidates = orderSupersededLast(candidates)
		trace.fused("superseded_last", candidates)
	}
	prefix := s.fetchMemoryPrefixChannels(ctx, memories, conditionDict, validity, question, semanticDenseExpr, threshold, 0, params)
	prefix.capAutoBudget(topN, 0, len(candidates))
	if len(prefix.rules) > 0 {
		candidates = excludeMemoryRowsByKey(candidates, prefix.rules)
		tail = excludeMemoryRowsByKey(tail, prefix.rules)
	}

	// Deduct prefix channel slots before shaping the candidate page so prepending
	// rule, transcript, entity, or topic rows never slices tail date buckets or
	// observations off the end of the returned page.
	factLimit := topN - prefix.count()
	if factLimit < 0 {
		factLimit = 0
	}
	if factLimit > 0 {
		// Relevance orders the pool; it does not decide how much of the page one
		// session may take. Balancing here, before the page is cut, is what keeps a
		// timeline question from being answered out of the last session only.
		candidates = balanceMemoryPageByDate(candidates, factLimit)
		trace.fused("date_balance", candidates)
		// Relevance decided which rows are on the page; chronology decides how they
		// are read. Without this the page is a relevance-sorted sample whose
		// neighbours come from different sessions, and summary-style questions lose
		// the narrative a session carries (see groupMemoryPageByChronology).
		candidates = groupMemoryPageByChronology(candidates, factLimit)
		trace.fused("chronology", candidates)
		// A denial and the claim it contradicts are ranked on their own merits, so
		// relevance separates them; pairing them is what lets the answer report the
		// conflict instead of quoting only the half that ranked first.
		candidates = pairMemoryConflicts(candidates, factLimit)
		trace.fused("conflict_pairing", candidates)
		// The guard can backfill from the entire pool, including the unranked
		// tail, while the expensive reranking and page shaping stay bounded.
		candidates = append(candidates, tail...)
		tail = nil
		candidates = applyMemoryContextGuardsTraced(candidates, params, factLimit, trace)
		trace.fused("context_guards", candidates)
	}
	candidates = append(candidates, tail...)

	page := candidates
	if len(prefix.rules) > 0 {
		page = append(prefix.rules, page...)
		trace.fused("after_rules", page)
	}
	if len(prefix.transcript) > 0 {
		// A retrieved raw passage may not fit in the answer context. Keep its
		// facts until the actual context has been assembled.
		page = append(prefix.transcript, page...)
		trace.fused("after_raw_passages", page)
	}
	if len(prefix.entities) > 0 {
		page = append(prefix.entities, page...)
		trace.fused("after_entities", page)
	}
	if len(prefix.sequence) > 0 {
		// Appended onto the page, not onto the fusion: a channel placed ahead
		// of this block (the verbatim transcript) would be dropped when the
		// page was rebuilt from `candidates`.
		page = append(prefix.sequence, page...)
		trace.fused("after_topics", page)
	}

	trace.fused("before_page", page)
	beforeDedup := page
	page = dedupMemoryPage(page, trace)
	trace.pageBackfills(beforeDedup, page, offset, topN)
	trace.fused("after_dedup", page)
	messages := make([]map[string]interface{}, 0, topN)
	for index, entry := range page {
		if index < offset {
			continue
		}
		messages = append(messages, projectMemoryRow(entry))
		if len(messages) >= topN {
			break
		}
	}
	trace.finalizeFusionDecisions(messages)
	trace.rows("returned", messages)
	return common.ConvertFloatsToPyFormat(messages).([]map[string]interface{}), common.CodeSuccess, nil
}

// memoryPrefixChannels holds non-fact rows (topics, entity names, verbatim
// transcript passages) and protected standing user rules prepended ahead of the
// ranked facts.
type memoryPrefixChannels struct {
	rules            []*memoryFusionScore
	transcript       []*memoryFusionScore
	entities         []*memoryFusionScore
	sequence         []*memoryFusionScore
	transcriptRaw    []map[string]interface{}
	explicitRules    bool
	explicitRaw      bool
	explicitEntities bool
	explicitTopics   bool
}

func (p *memoryPrefixChannels) count() int {
	return len(p.sequence) + len(p.entities) + len(p.transcript) + len(p.rules)
}

// capAutoBudget keeps auto-selected prefix channels from crowding out fact
// candidates when topN is small (for example AnswerMemory's default top_n=8),
// while leaving caller-supplied quotas intact.
func (p *memoryPrefixChannels) capAutoBudget(topN, offset, candidateCount int) {
	if offset != 0 || topN <= 0 || candidateCount <= 0 {
		return
	}
	autoCeiling := topN - min(candidateCount, topN-topN/2)
	explicitCount := 0
	if p.explicitTopics {
		explicitCount += len(p.sequence)
	}
	if p.explicitEntities {
		explicitCount += len(p.entities)
	}
	if p.explicitRules {
		explicitCount += len(p.rules)
	}
	if p.explicitRaw {
		explicitCount += len(p.transcript)
	}
	autoBudget := autoCeiling - explicitCount
	if autoBudget < 0 {
		autoBudget = 0
	}
	if !p.explicitTopics {
		if len(p.sequence) > autoBudget {
			p.sequence = p.sequence[:autoBudget]
		}
		autoBudget -= len(p.sequence)
	}
	if !p.explicitEntities {
		if len(p.entities) > autoBudget {
			p.entities = p.entities[:autoBudget]
		}
		autoBudget -= len(p.entities)
	}
	if !p.explicitRules {
		if len(p.rules) > autoBudget {
			p.rules = p.rules[:autoBudget]
		}
		autoBudget -= len(p.rules)
	}
	if !p.explicitRaw && len(p.transcript) > autoBudget {
		if autoBudget <= 0 {
			p.transcript = nil
			return
		}
		p.transcript = wrapMemoryChannelRows(interleaveRowsBySession(p.transcriptRaw, autoBudget))
	}
}

func wrapMemoryChannelRows(rows []map[string]interface{}) []*memoryFusionScore {
	if len(rows) == 0 {
		return nil
	}
	wrapped := make([]*memoryFusionScore, 0, len(rows))
	for _, row := range rows {
		wrapped = append(wrapped, &memoryFusionScore{Row: row})
	}
	return wrapped
}

func wrapMemoryRuleRows(rows []map[string]interface{}) []*memoryFusionScore {
	if len(rows) == 0 {
		return nil
	}
	wrapped := make([]*memoryFusionScore, 0, len(rows))
	for _, row := range rows {
		wrapped = append(wrapped, &memoryFusionScore{
			Row:  row,
			Arms: []string{"rule"},
		})
	}
	return wrapped
}

func excludeMemoryRowsByKey(rows, excluded []*memoryFusionScore) []*memoryFusionScore {
	if len(rows) == 0 || len(excluded) == 0 {
		return rows
	}
	drop := make(map[string]struct{}, len(excluded))
	for _, entry := range excluded {
		if key := memoryRowKey(entry.Row); key != "" {
			drop[key] = struct{}{}
		}
	}
	if len(drop) == 0 {
		return rows
	}
	kept := make([]*memoryFusionScore, 0, len(rows))
	for _, entry := range rows {
		if key := memoryRowKey(entry.Row); key != "" {
			if _, ok := drop[key]; ok {
				continue
			}
		}
		kept = append(kept, entry)
	}
	return kept
}

// fetchMemoryPrefixChannels reads the channel rows that relevance arms cannot
// reliably rank onto a fact page (standing user rules, transcript, entity names,
// and ordered aspects).
func (s *MemoryService) fetchMemoryPrefixChannels(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, validity memoryValidityFilter, question string, denseExpr *enginetypes.MatchDenseExpr, threshold float64, offset int, params map[string]interface{}) memoryPrefixChannels {
	var prefix memoryPrefixChannels
	var ruleQuota int
	ruleQuota, prefix.explicitRules = memoryRuleQuotaFor(question, params, offset)
	if ruleQuota > 0 && offset == 0 {
		if rules, err := s.searchMemoryRules(ctx, memories, conditionDict, validity, question, denseExpr, ruleQuota); err != nil {
			common.Warn("memory: standing rule channel unavailable: " + err.Error())
		} else {
			prefix.rules = wrapMemoryRuleRows(rules)
		}
	}

	rawQuota := memoryRawQuotaFor(question, params, offset)
	_, prefix.explicitRaw = params["raw_quota"]
	if rawQuota > 0 && offset == 0 {
		preferChunks := !(memorySummaryIntent(question) || memoryOrderingIntent(question)) || prefix.explicitRaw
		if raw, err := s.searchMemoryRaw(ctx, memories, conditionDict, question, threshold, rawQuota, preferChunks); err != nil {
			common.Warn("memory: verbatim transcript unavailable: " + err.Error())
		} else if len(raw) > 0 {
			if len(raw) > rawQuota {
				raw = interleaveRowsBySession(raw, rawQuota)
			}
			prefix.transcriptRaw = raw
			prefix.transcript = wrapMemoryChannelRows(raw)
		}
	}

	var entityQuota int
	entityQuota, prefix.explicitEntities = memoryEntityQuotaFor(question, params, offset)
	if entityQuota > 0 && offset == 0 {
		if entities, err := s.searchMemoryEntities(ctx, memories, conditionDict, question, threshold, entityQuota); err != nil {
			common.Warn("memory: entity channel unavailable: " + err.Error())
		} else {
			prefix.entities = wrapMemoryChannelRows(entities)
		}
	}

	_, prefix.explicitTopics = params["topic_quota"]
	if quota := memoryTopicQuotaFor(question, params, offset); quota > 0 {
		scanSessions := memoryTopicScanSessions
		if prefix.explicitTopics && quota > scanSessions {
			scanSessions = quota
		}
		summaryTopics := !prefix.explicitTopics && memorySummaryIntent(question)
		limit := memorySessionTopicMaxRows * scanSessions
		if summaryTopics {
			limit = (memorySessionTopicMaxRows + 1) * scanSessions
		}
		if topics, err := s.searchMemoryTopics(ctx, memories, conditionDict, limit); err != nil {
			common.Warn("memory: ordered topics unavailable: " + err.Error())
		} else if prefix.explicitTopics {
			prefix.sequence = memoryTopicPage(topics, quota)
		} else if summaryTopics {
			prefix.sequence = memoryTopicOutlines(topics, quota)
		} else {
			prefix.sequence = memoryTopicHeadlines(topics, quota)
		}
	}
	return prefix
}

const (
	memoryRuleDefaultQuota = 4
	memoryRuleScanLimit    = 96
	memoryRuleCueQuery     = "prefer prefers preferred preference preferences " +
		"instruct instructs instructed requires require " +
		"always never whenever format formatted formatting " +
		"avoid avoids dislike dislikes allergic allergy " +
		"requested wants 偏好 规则 要求 指令 总是 从不 避免 格式"
)

var (
	memoryRuleAdviceQuestion = regexp.MustCompile(`(?i)(` +
		`\bhow\s+(should|would|can|could|do)\s+i\b` +
		`|\b(can|could|would)\s+you\s+(please\s+)?(suggest|recommend|advise|help\s+me|draft|write|create|plan|outline|prepare|design|provide\s+(me\s+)?(with\s+)?(some\s+)?(tips|advice|recommendations|suggestions|guidance|a\s+plan|a\s+guide|a\s+list\s+of|examples))\b` +
		`|\bwhat\s+[^?]{0,60}\b(do\s+you\s+(recommend|suggest)|would\s+you\s+(recommend|suggest)|should\s+i|do\s+i\s+need\s+to)\b` +
		`|\b(recommend|suggest)\s+(some|a|an|me|us|the\s+best)\b` +
		`|\b(any\s+)?(advice|recommendations?|suggestions?|tips)\s+(for|on|about|to)\b` +
		`|(怎么|如何|建议|推荐|帮我|规划|安排)` +
		`)`)
	memoryRuleScheduleQuestion = regexp.MustCompile(`(?i)(` +
		`\bwhen\s+(is|was|are|were)\s+(my|our|the\s+next|the\s+upcoming)\b[^?]{0,60}\b(meeting|meetings|appointment|appointments|call|calls|session|sessions|schedule|event|events|deadline|deadlines|interview|class|trip|flight|checkup|consultation)\b` +
		`|(什么时候|几点|哪天).{0,20}(会议|日程|预约|截止|安排)` +
		`)`)
	memoryRuleNonUserRow      = regexp.MustCompile(`(?i)(^(the\s+)?(assistant|ai|agent|model|bot|chatbot|system)\b|^illustrative\s+example\b|\bthe\s+(assistant|agent)\s+(recommended|suggested|provided|gave|explained)\b|\bthe\s+agent's\b)`)
	memoryRuleDirectSignal    = regexp.MustCompile(`(?i)\b(prefer|prefers|preferred|preference|preferences|dislike|dislikes|hate|hates|allergic|allergy|instruct|instructs|instructed|requires|require\s+that)\b|(偏好|喜好|不喜欢|总是|从不|不要|避免|要求|指令|规则|必须|格式)`)
	memoryRuleFrequencyCue    = regexp.MustCompile(`(?i)\b(always|never|whenever|every\s+time|by\s+default)\b`)
	memoryRuleActionContext   = regexp.MustCompile(`(?i)\b(user|prefer|instruct|require|request|requested|want|wants|include|included|use|format|formatted|provide|avoid|ask|asks|asked)\b`)
	memoryRuleConditionalWant = regexp.MustCompile(`(?i)\b(requested|requests|wants|want)\b.*\b(when|whenever|always|never|format|formatted|formatting|include|included|less\s+than|at\s+least|no\s+more\s+than|instead\s+of|without|only)\b`)
	memoryRuleTokenPattern    = regexp.MustCompile(`[a-z0-9]+|[\p{Han}]`)
	memoryRuleStopTokens      = map[string]struct{}{
		"the": {}, "user": {}, "they": {}, "their": {}, "them": {},
		"she": {}, "her": {}, "him": {}, "his": {}, "that": {}, "this": {},
		"when": {}, "whenever": {}, "about": {}, "with": {}, "for": {}, "and": {},
		"from": {}, "into": {}, "ask": {}, "asks": {}, "asked": {}, "should": {},
		"always": {}, "wants": {}, "want": {}, "prefers": {}, "prefer": {},
		"requires": {}, "instructed": {}, "instructs": {}, "requested": {},
	}
)

func memoryRuleIntent(question string) bool {
	question = strings.TrimSpace(question)
	if question == "" || memorySummaryIntent(question) || memoryOrderingIntent(question) {
		return false
	}
	return memoryRuleAdviceQuestion.MatchString(question) || memoryRuleScheduleQuestion.MatchString(question)
}

func memoryRuleQuotaParam(params map[string]interface{}) int {
	if value, ok := memoryGuardParam(params, "rule_quota"); ok && value > 0 {
		return int(value)
	}
	return 0
}

func memoryRuleQuotaFor(question string, params map[string]interface{}, offset int) (int, bool) {
	if _, explicit := params["rule_quota"]; explicit {
		return memoryRuleQuotaParam(params), true
	}
	if offset != 0 || !memoryRuleIntent(question) {
		return 0, false
	}
	return memoryRuleDefaultQuota, false
}

func isStandingUserRule(row map[string]interface{}) bool {
	if row == nil {
		return false
	}
	if strings.TrimSpace(memoryStringParam(row["invalid_at"])) != "" {
		return false
	}
	kind := strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"])))
	if kind != "memory_facts" && kind != memoryObservationType {
		return false
	}
	statement := memoryDuplicateStatement(memoryStringParam(row["content"]), kind == "memory_facts")
	if statement == "" || memoryRuleNonUserRow.MatchString(statement) {
		return false
	}
	if memoryRuleDirectSignal.MatchString(statement) {
		return true
	}
	if memoryRuleFrequencyCue.MatchString(statement) && memoryRuleActionContext.MatchString(statement) {
		return true
	}
	return memoryRuleConditionalWant.MatchString(statement)
}

func memoryRuleScope(conditionDict map[string]interface{}) (map[string]interface{}, bool) {
	allowed := []string{"memory_facts", memoryObservationType}
	if existing := splitFilterValues(conditionDict["message_type"]); len(existing) > 0 {
		filtered := make([]string, 0, 2)
		for _, item := range existing {
			lower := strings.ToLower(strings.TrimSpace(item))
			if lower == "memory_facts" || lower == memoryObservationType {
				filtered = append(filtered, lower)
			}
		}
		if len(filtered) == 0 {
			return nil, false
		}
		allowed = filtered
	}
	return memoryScopeWithMessageTypes(conditionDict, allowed), true
}

func memoryRuleContentTokens(statement string) map[string]struct{} {
	raw := memoryRuleTokenPattern.FindAllString(strings.ToLower(statement), -1)
	tokens := make(map[string]struct{}, len(raw))
	for _, tok := range raw {
		if len(tok) < 3 && tok[0] < 128 {
			continue
		}
		if _, stop := memoryRuleStopTokens[tok]; stop {
			continue
		}
		tokens[tok] = struct{}{}
	}
	return tokens
}

func memoryRuleNearDuplicate(a, b map[string]struct{}) bool {
	smaller := len(a)
	if len(b) < smaller {
		smaller = len(b)
	}
	if smaller < 3 {
		return false
	}
	overlap := 0
	for tok := range a {
		if _, ok := b[tok]; ok {
			overlap++
		}
	}
	return overlap*100 >= smaller*65
}

func dedupMemoryRuleRows(rows []map[string]interface{}, quota int) []map[string]interface{} {
	if len(rows) == 0 || quota <= 0 {
		return nil
	}
	type keptRule struct {
		statement string
		tokens    map[string]struct{}
		fact      bool
	}
	seenID := make(map[string]struct{}, len(rows))
	keptMeta := make([]keptRule, 0, min(len(rows), quota))
	out := make([]map[string]interface{}, 0, min(len(rows), quota))
	for _, row := range rows {
		if id := memoryRowKey(row); id != "" {
			if _, ok := seenID[id]; ok {
				continue
			}
			seenID[id] = struct{}{}
		}
		kind := strings.ToLower(strings.TrimSpace(memoryStringParam(row["message_type"])))
		fact := kind == "memory_facts"
		statementKey := strings.ToLower(strings.TrimSpace(memoryDuplicateStatement(memoryStringParam(row["content"]), fact)))
		tokens := memoryRuleContentTokens(statementKey)
		duplicateIdx := -1
		exactMatch := false
		for i, prior := range keptMeta {
			if statementKey != "" && prior.statement == statementKey {
				duplicateIdx = i
				exactMatch = true
				break
			}
			if memoryRuleNearDuplicate(tokens, prior.tokens) {
				duplicateIdx = i
				break
			}
		}
		if duplicateIdx >= 0 {
			if exactMatch && fact && !keptMeta[duplicateIdx].fact {
				out[duplicateIdx] = row
				keptMeta[duplicateIdx].fact = true
			}
			continue
		}
		if len(out) >= quota {
			continue
		}
		out = append(out, row)
		keptMeta = append(keptMeta, keptRule{statement: statementKey, tokens: tokens, fact: fact})
	}
	return out
}

// searchMemoryRules recalls active standing user preferences/instructions via a
// two-step cue-fetch + question-relevance pass, reusing the semantic arm's
// dense vector with similarity=0 so low-overlap rules still rank onto the page.
func (s *MemoryService) searchMemoryRules(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, validity memoryValidityFilter, question string, denseExpr *enginetypes.MatchDenseExpr, quota int) ([]map[string]interface{}, error) {
	if quota <= 0 {
		return nil, nil
	}
	ruleScope, ok := memoryRuleScope(conditionDict)
	if !ok {
		return nil, nil
	}
	raw, err := s.searchMemoryArm(ctx, memories, ruleScope, []interface{}{memoryMessageTextExpr(memoryRuleCueQuery, 0)}, memoryRuleScanLimit, nil)
	if err != nil {
		return nil, err
	}
	filtered := make([]map[string]interface{}, 0, len(raw))
	ids := make([]int64, 0, len(raw))
	seenID := make(map[int64]struct{}, len(raw))
	for _, row := range raw {
		if validity.active() && !validity.matches(row) {
			continue
		}
		if !isStandingUserRule(row) {
			continue
		}
		filtered = append(filtered, row)
		if id := memoryMessageIDSortKey(row["message_id"]); id >= 0 {
			if _, dup := seenID[id]; !dup {
				seenID[id] = struct{}{}
				ids = append(ids, id)
			}
		}
	}
	if len(filtered) == 0 {
		return nil, nil
	}
	ranked := filtered
	if len(ids) > 1 {
		idScope := memoryScopeWithMessageIDs(ruleScope, ids)
		var rankExpr interface{}
		if denseExpr != nil {
			cloned := *denseExpr
			cloned.TopN = len(ids)
			cloned.ExtraOptions = map[string]interface{}{"similarity": 0.0}
			rankExpr = &cloned
		} else if strings.TrimSpace(question) != "" {
			rankExpr = memoryMessageTextExpr(question, 0)
		}
		if rankExpr != nil {
			if scored, rankErr := s.searchMemoryArm(ctx, memories, idScope, []interface{}{rankExpr}, len(ids), nil); rankErr == nil && len(scored) > 0 {
				ranked = append(scored, filtered...)
			}
		}
	}
	return dedupMemoryRuleRows(ranked, quota), nil
}

func memoryEntityQuotaFor(question string, params map[string]interface{}, offset int) (int, bool) {
	if _, explicit := params["entity_quota"]; explicit {
		return memoryEntityQuotaParam(params), true
	}
	if offset != 0 || !memoryYesNoIntent(question) {
		return 0, false
	}
	return memoryYesNoEntityQuota, false
}

// memorySummaryQuestion matches a question that asks for the whole conversation
// rather than a fact out of it. The transcript is what answers it: measured on
// BEAM, forty fact rows scored 0.666 on the rubric and the same page with three
// session transcripts scored 0.831. A fact question does not want a transcript —
// it dilutes the page — so the quota is applied by intent, not by default.
var (
	// Only explicit summary wording. A phrase like "across our conversations"
	// reads like a summary but is how a multi-session question is asked, and
	// giving that question the transcript instead of the facts costs it its
	// evidence (measured: multi-session reasoning 0.700 -> 0.463 when the
	// broader pattern was matched).
	memorySummaryQuestion  = regexp.MustCompile(`(?i)(summar|overview|recap|comprehensive)`)
	memoryOrderingQuestion = regexp.MustCompile(`(?i)\b(chronologic(al(ly)?)?|in\s+(what|which)\s+order|the\s+order\s+in\s+which|order\s+of\s+(events|topics|steps)|sequence\s+of|timeline)\b`)
)

func memorySummaryIntent(question string) bool {
	question = strings.TrimSpace(question)
	if question == "" || memoryOrderingQuestion.MatchString(question) {
		return false
	}
	return memorySummaryQuestion.MatchString(question)
}

// memorySummaryRawQuota bounds whole sessions on summary and ordering pages.
const memorySummaryRawQuota = memoryTopicPageSessions

// memoryPassageRawQuota is how much of an ordinary page the transcript takes.
// Six chunks is about eighteen thousand characters, which fits beside the fact
// rows instead of replacing them (measured page growth: 9.2k -> 9.6k).
const memoryPassageRawQuota = 6

// memoryYesNoQuestion matches a question that opens with an auxiliary verb. The
// shape alone is not enough: "Can you list the order in which ..." opens the same
// way and is an ordering question, so an enumeration is excluded before the
// yes/no page is chosen. Measured: a yes/no page answers contradiction best, and
// an enumeration wants the passages.
var (
	memoryYesNoQuestion = regexp.MustCompile(`(?i)^\s*(have|has|had|did|do|does|is|are|was|were|am|can|could|will|would|should|shall|may|might)\b`)
	// "tell me about" and "describe" open with an auxiliary verb too, and they are
	// the shape of a question about something the memory may not hold — the one
	// kind that must keep a facts-only page, because a page of names reads as
	// evidence to a model that should have said so.
	memoryEnumerationQuestion = regexp.MustCompile(`(?i)\b(list|enumerate|walk me through|name (?:all|each)|how many|tell me about|describe|what do you know)\b`)
)

// memoryYesNoIntent reports whether the question is answered with a yes or a no.
func memoryYesNoIntent(question string) bool {
	question = strings.TrimSpace(question)
	if question == "" || !memoryYesNoQuestion.MatchString(question) {
		return false
	}
	return !memoryEnumerationQuestion.MatchString(question) && !memoryOrderingQuestion.MatchString(question)
}

func memoryRawQuotaFor(question string, params map[string]interface{}, offset int) int {
	if _, explicit := params["raw_quota"]; explicit {
		return memoryRawQuotaParam(params)
	}
	if offset != 0 {
		return 0
	}
	// Summary first: "Can you summarize ..." opens with a yes/no auxiliary and is
	// not a yes/no question.
	if memorySummaryIntent(question) || memoryOrderingIntent(question) {
		return memorySummaryRawQuota
	}
	if memoryYesNoIntent(question) {
		return 0
	}
	return memoryPassageRawQuota
}

// memoryEntityQuotaParam reads `entity_quota`: how many of the page's rows the
// caller is willing to spend on the entity names the memory holds. 0 keeps the
// page exactly as before.
func memoryEntityQuotaParam(params map[string]interface{}) int {
	if value, ok := memoryGuardParam(params, "entity_quota"); ok && value > 0 {
		return int(value)
	}
	return 0
}

// memoryYesNoEntityQuota is how many entity rows a yes/no question spends. It is
// deliberately absent: two hundred-question runs measured the entity channel as a
// wash (contradiction +0.100 then +0.025, abstention -0.200 both times), and a
// yes/no question cannot be told from the abstention question that shares its
// shape — "have I ever used X" is both. The channel stays available through the
// `entity_quota` parameter and spends nothing by default.
const memoryYesNoEntityQuota = 0

// searchMemoryEntities reads the memory's entity rows by type.
//
// An entity row is not evidence: it carries a name, its aliases and the ids of
// the rows that mention it. Relevance never ranks it onto a page for the same
// reason a topic row never wins — a few words against thousands of facts. It is
// read separately and placed before the facts, which is where a reader looks for
// "what things exist here" before it looks for "what was said about them".
func (s *MemoryService) searchMemoryEntities(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, question string, threshold float64, limit int) ([]map[string]interface{}, error) {
	scope := make(map[string]interface{}, len(conditionDict)+1)
	for key, value := range conditionDict {
		scope[key] = value
	}
	scope["message_type"] = []string{memoryEntityMessageType}
	var matchExprs []interface{}
	if strings.TrimSpace(question) != "" {
		matchExprs = []interface{}{memoryMessageTextExpr(question, threshold)}
	}
	return s.searchMemoryArm(ctx, memories, scope, matchExprs, limit, nil)
}

// memoryRawQuotaParam reads `raw_quota`: how many of the page's rows the caller
// is willing to spend on verbatim transcript rows. 0 keeps the page facts-only,
// which is the shape every caller had before the quota existed.
func memoryRawQuotaParam(params map[string]interface{}) int {
	if value, ok := memoryGuardParam(params, "raw_quota"); ok && value > 0 {
		return int(value)
	}
	return 0
}

// memorySessions lists the memory's sessions in the order its topic sequence
// stores them: one topic row per session is enough to name it, and the sequence
// is written at ingest so it exists before any transcript chunk is read.
func (s *MemoryService) memorySessions(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, limit int) []string {
	topics, err := s.searchMemoryTopics(ctx, memories, conditionDict, memorySessionTopicMaxRows*limit)
	if err != nil {
		common.Warn("memory: cannot read the session list: " + err.Error())
		return nil
	}
	sessions := make([]string, 0, limit)
	seen := make(map[string]struct{}, limit)
	for _, topic := range topics {
		session := strings.TrimSpace(memoryStringParam(topic["session_id"]))
		if session == "" {
			continue
		}
		if _, dup := seen[session]; dup {
			continue
		}
		seen[session] = struct{}{}
		sessions = append(sessions, session)
		if len(sessions) == limit {
			break
		}
	}
	return sessions
}

// memoryTranscriptSessionCap bounds how many sessions one transcript read covers.
const memoryTranscriptSessionCap = 6

// memorySummarySessionCap bounds how many sessions a summary scan inspects
// before strided sampling down to limit.
const memorySummarySessionCap = 32

func groupMemoryRowsBySession(rows []map[string]interface{}) ([]string, map[string][]map[string]interface{}) {
	bySession := make(map[string][]map[string]interface{}, 4)
	order := make([]string, 0, 4)
	for _, row := range rows {
		session := strings.TrimSpace(memoryStringParam(row["session_id"]))
		if _, seen := bySession[session]; !seen {
			order = append(order, session)
		}
		bySession[session] = append(bySession[session], row)
	}
	return order, bySession
}

func sampleStridedStrings(items []string, limit int) []string {
	if limit <= 0 || len(items) == 0 {
		return nil
	}
	if len(items) <= limit {
		return items
	}
	if limit == 1 {
		return items[:1]
	}
	sampled := make([]string, 0, limit)
	last := len(items) - 1
	for i := 0; i < limit; i++ {
		idx := i * last / (limit - 1)
		sampled = append(sampled, items[idx])
	}
	return sampled
}

func scopeWithSession(base map[string]interface{}, session string) map[string]interface{} {
	narrowed := make(map[string]interface{}, len(base)+1)
	for key, value := range base {
		narrowed[key] = value
	}
	narrowed["session_id"] = session
	return narrowed
}

// interleaveRowsBySession takes at most `limit` rows, one per session per round,
// so every session the read covered is represented before any session repeats.
func interleaveRowsBySession(rows []map[string]interface{}, limit int) []map[string]interface{} {
	if limit <= 0 || len(rows) <= limit {
		return rows
	}
	order, bySession := groupMemoryRowsBySession(rows)
	if len(order) < 2 {
		return rows[:limit]
	}
	page := make([]map[string]interface{}, 0, limit)
	for round := 0; len(page) < limit; round++ {
		progressed := false
		for _, session := range order {
			sessionRows := bySession[session]
			if round >= len(sessionRows) {
				continue
			}
			page = append(page, sessionRows[round])
			progressed = true
			if len(page) >= limit {
				break
			}
		}
		if !progressed {
			break
		}
	}
	return page
}

func (s *MemoryService) searchSummaryRawSessions(ctx context.Context, memories []*entity.Memory, baseScope map[string]interface{}, limit int, orderBy *enginetypes.OrderByExpr) ([]map[string]interface{}, error) {
	sessions := s.memorySessions(ctx, memories, baseScope, memorySummarySessionCap)
	if len(sessions) <= limit {
		return s.searchMemoryArm(ctx, memories, baseScope, nil, limit, orderBy)
	}
	sampled := sampleStridedStrings(sessions, limit)
	rows := make([]map[string]interface{}, 0, len(sampled))
	for _, session := range sampled {
		sessionRows, err := s.searchMemoryArm(ctx, memories, scopeWithSession(baseScope, session), nil, 1, orderBy)
		if err != nil {
			common.Warn("memory: summary raw read for one session failed: " + err.Error())
			continue
		}
		rows = append(rows, sessionRows...)
	}
	return rows, nil
}

func (s *MemoryService) searchMemoryRaw(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, question string, threshold float64, limit int, preferChunks bool) ([]map[string]interface{}, error) {
	scope := make(map[string]interface{}, len(conditionDict)+1)
	for key, value := range conditionDict {
		scope[key] = value
	}
	orderBy := (&enginetypes.OrderByExpr{}).Asc("valid_at")
	if !preferChunks {
		scope["message_type"] = []string{"raw"}
		return s.searchSummaryRawSessions(ctx, memories, scope, limit, orderBy)
	}
	// One read per session, because chunks are stored oldest first: a single
	// read spends its whole limit on the earliest session (measured: twelve
	// chunks came back as six from session 1 and six from session 2, with the
	// last session missing entirely). The sessions come from the stored topic
	// sequence, and a memory without one falls back to a single read.
	sessions := s.memorySessions(ctx, memories, conditionDict, memoryTranscriptSessionCap)
	if len(sessions) == 0 {
		// A memory ingested before chunks existed has only the whole-session row,
		// which is a hundred and sixty thousand characters: paging several of
		// those would spend the entire context on one question. It gets no
		// passages and keeps the facts page it has always had.
		return nil, nil
	}
	perSession := limit / len(sessions)
	if perSession < 1 {
		perSession = 1
	}
	page := make([]map[string]interface{}, 0, limit)
	scope["message_type"] = []string{memoryTranscriptMessageType}
	for _, session := range sessions {
		narrowed := scopeWithSession(scope, session)
		// Relevance within the session, not its opening: a chunk read oldest
		// first spends the session's whole share on the first turns, and a
		// summary of the session's work is not there.
		var matchExprs []interface{}
		if strings.TrimSpace(question) != "" {
			matchExprs = []interface{}{memoryMessageTextExpr(question, threshold)}
		}
		rows, err := s.searchMemoryArm(ctx, memories, narrowed, matchExprs, perSession, nil)
		if err != nil {
			common.Warn("memory: transcript read for one session failed: " + err.Error())
			continue
		}
		page = append(page, rows...)
	}
	return page, nil
}

// memoryTopicQuotaParam reads `topic_quota`: how many of the page's rows the
// caller is willing to spend on the ordered-aspect sequence. 0 keeps the page
// exactly as it was (relevance only).
// memoryTopicQuotaFor resolves how many of the page's rows the ordered-aspect
// sequence may take.
//
// An explicit `topic_quota` wins. Otherwise an ordering question gets one line
// per session: measured on BEAM, those rows are what lifts event ordering from
// 0.527 to 0.607 on the rubric, and they cannot win a place on their own — a
// topic line carries none of the question's keywords, so every arm ranks it
// below the fusion depth. A fact question keeps the page it had.
func memoryTopicQuotaFor(question string, params map[string]interface{}, offset int) int {
	if _, explicit := params["topic_quota"]; explicit {
		return memoryTopicQuotaParam(params)
	}
	if offset != 0 || !(memoryOrderingIntent(question) || memorySummaryIntent(question)) {
		return 0
	}
	return memoryOrderingTopicQuota
}

// memoryOrderingTopicQuota caps auto-selected session headlines on an ordering page.
const memoryOrderingTopicQuota = memoryTopicPageSessions

func memoryOrderingIntent(question string) bool {
	return memoryOrderingQuestion.MatchString(strings.TrimSpace(question))
}

func memoryTopicQuotaParam(params map[string]interface{}) int {
	if value, ok := memoryGuardParam(params, "topic_quota"); ok && value > 0 {
		return int(value)
	}
	return 0
}

// searchMemoryTopics reads a memory's ordered-aspect rows by type.
//
// Ordering is the only thing these rows are for: the writer derived them from
// the transcript, where "which aspect came first" still existed, and stored one
// row per aspect per session. Reading them through the relevance arms would
// lose them (see the caller), so this reads the type directly, oldest session
// first and write order inside a session.
func (s *MemoryService) searchMemoryTopics(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, limit int) ([]map[string]interface{}, error) {
	scope := make(map[string]interface{}, len(conditionDict)+1)
	for key, value := range conditionDict {
		scope[key] = value
	}
	scope["message_type"] = []string{memoryTopicsMessageType}
	// One sort field: the engine's order builder takes a list, but two fields on
	// this index path made the request hang (context canceled after the client's
	// timeout while a direct ES query with the same two sorts returned in 80ms).
	// The write order is what breaks ties inside a session, and sorting 160 rows
	// in Go keeps that deterministic without depending on the builder.
	orderBy := (&enginetypes.OrderByExpr{}).Asc("valid_at")
	rows, err := s.searchMemoryArm(ctx, memories, scope, nil, limit, orderBy)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(rows, func(i, j int) bool {
		leftAt, rightAt := memoryStringParam(rows[i]["valid_at"]), memoryStringParam(rows[j]["valid_at"])
		if leftAt != rightAt {
			return leftAt < rightAt
		}
		return memoryFloatParam(rows[i]["message_id"], 0) < memoryFloatParam(rows[j]["message_id"], 0)
	})
	return rows, nil
}

// memoryTopicPageSessions bounds how many sessions one auto-selected topic read covers.
const memoryTopicPageSessions = 8

// memoryTopicScanSessions bounds how many sessions searchMemoryTopics inspects so
// long histories can still be strided from earliest to latest.
const memoryTopicScanSessions = 32

// memoryTopicHeadlines picks one TopicSeq=0 headline per session (up to quota
// sessions, strided across the full timeline when sessions exceed quota).
func memoryTopicHeadlines(rows []map[string]interface{}, quota int) []*memoryFusionScore {
	if quota <= 0 || len(rows) == 0 {
		return nil
	}
	order, bySession := groupMemoryRowsBySession(rows)
	order = sampleStridedStrings(order, quota)
	page := make([]*memoryFusionScore, 0, len(order))
	for _, session := range order {
		sessionRows := bySession[session]
		if len(sessionRows) > 0 {
			page = append(page, &memoryFusionScore{Row: sessionRows[0]})
		}
	}
	return page
}

// memoryTopicOutlines aggregates each session's headline (TopicSeq=0) and
// ordered subtopics (TopicSeq=1..N) into one compact outline row per session
// for summary queries without expanding the slot budget.
func memoryTopicOutlines(rows []map[string]interface{}, quota int) []*memoryFusionScore {
	if quota <= 0 || len(rows) == 0 {
		return nil
	}
	order, bySession := groupMemoryRowsBySession(rows)
	order = sampleStridedStrings(order, quota)
	page := make([]*memoryFusionScore, 0, len(order))
	for _, session := range order {
		sessionRows := bySession[session]
		if len(sessionRows) == 0 {
			continue
		}
		ordered := append([]map[string]interface{}(nil), sessionRows...)
		sort.SliceStable(ordered, func(i, j int) bool {
			return decodeMemoryRowMeta(ordered[i]["meta"]).TopicSeq < decodeMemoryRowMeta(ordered[j]["meta"]).TopicSeq
		})
		cloned := make(map[string]interface{}, len(ordered[0]))
		for key, value := range ordered[0] {
			cloned[key] = value
		}
		if len(ordered) > 1 {
			var b strings.Builder
			b.WriteString(strings.TrimSpace(memoryStringParam(ordered[0]["content"])))
			step := 0
			for _, sub := range ordered[1:] {
				text := strings.TrimSpace(memoryStringParam(sub["content"]))
				if text == "" {
					continue
				}
				step++
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(strconv.Itoa(step))
				b.WriteString(". ")
				b.WriteString(text)
			}
			cloned["content"] = b.String()
		}
		page = append(page, &memoryFusionScore{Row: cloned})
	}
	return page
}

// memoryTopicPage distributes the sequence across the sessions it holds.
//
// Taking the first N rows in order would spend the whole quota on the earliest
// session, which is the same failure as a relevance page: the aspects raised
// later never appear. One line per session, round-robin, keeps every session of
// the sequence represented while the order inside a session is preserved.
func memoryTopicPage(rows []map[string]interface{}, quota int) []*memoryFusionScore {
	if quota <= 0 || len(rows) == 0 {
		return nil
	}
	order, bySession := groupMemoryRowsBySession(rows)
	page := make([]*memoryFusionScore, 0, quota)
	for round := 0; len(page) < quota; round++ {
		progressed := false
		for _, session := range order {
			sessionRows := bySession[session]
			if round >= len(sessionRows) {
				continue
			}
			page = append(page, &memoryFusionScore{Row: sessionRows[round]})
			progressed = true
			if len(page) >= quota {
				break
			}
		}
		if !progressed {
			break
		}
	}
	return page
}

// searchMemoryArm runs one retrieval with the shared scope, projecting the rows
// the fusion needs (meta and fact_type are never returned to the caller).
//
// “orderBy“ is pass-through and MUST stay nil for a relevance arm. The engine
// applies an explicit order as the top-level sort over the matched set, so a
// valid_at sort turns "the rows this question matched" into "the newest rows
// that matched": the arm returns one session's tail and the fusion reads that
// order as the ranking. That is what put every early-session row out of reach
// (BEAM: 49 of 60 retrieved rows came from the last session). Only the temporal
// arm, whose ranking IS recency, passes a sort.
func (s *MemoryService) searchMemoryArm(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, matchExprs []interface{}, limit int, orderBy *enginetypes.OrderByExpr) ([]map[string]interface{}, error) {
	request := &enginetypes.SearchRequest{
		IndexNames:   memorySearchIndexNames(memories, s.docEngine),
		Limit:        limit,
		SelectFields: memoryArmSelectFields(),
		Filter:       conditionDict,
		MatchExprs:   matchExprs,
		OrderBy:      orderBy,
		// A sorted arm reports _score as null, so ArmScores and the evidence
		// floor read this. It is harmless (and required) for the unsorted arms
		// too: their score IS the ranking the fusion consumes.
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
	// The seeds are ranked by how well the entity name matches the question, so
	// no recency sort here either.
	entityRows, err := s.searchMemoryArm(ctx, memories, entityScope, []interface{}{memoryMessageTextExpr(question, 0)}, memoryGraphEntityLimit, nil)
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
	// These rows were selected by entity reachability, not by the question's own
	// text, so there is no relevance score to rank them by. Newest first is the
	// only meaningful order left; the fusion keeps them below the arms that
	// actually matched the question.
	return s.searchMemoryArm(ctx, memories, factScope, nil, limit, (&enginetypes.OrderByExpr{}).Desc("valid_at"))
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
	// meta is decoded once here: both the row's scope and the wording it
	// replaced live in it, and decoding per field would parse the same JSON
	// twice for every returned row.
	meta := decodeMemoryRowMeta(entry.Row["meta"])
	if len(meta.Sources) > 0 {
		message["sources"] = meta.Sources
	}
	if meta.Evidence != "" {
		message["extraction_description"] = meta.Evidence
	}
	// context is the memory's own scope as the row was written. hindsight
	// returns the per-fact `context` for the same purpose: "in this project"
	// names nothing to a reader who cannot see which project the bank holds.
	if meta.Context != "" {
		message["context"] = meta.Context
	}
	// fact_kind separates "an event with no date" from "a preference": the two
	// are otherwise the same shape on the page, and only the first is a gap the
	// write side can still close.
	if meta.FactKind != "" {
		message["fact_kind"] = meta.FactKind
	}
	// An observation keeps the wording it replaced. Inlining it reads as "this is
	// the current value; here is what it was", which is how an update stays
	// readable without the reader having to find the superseded row — and that
	// row is usually not on the page at all.
	if content, ok := message["content"].(string); ok && content != "" {
		if earlier := memoryEarlierStates(meta); earlier != "" {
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
