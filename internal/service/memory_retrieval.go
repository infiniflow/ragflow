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
	"maps"
	"sort"
	"strconv"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/server/config"
)

const (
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

// memoryScopeWithRelativeWindow adds a Temporal-only prefilter without
// changing the shared scope or its explicit validity clauses.
func memoryScopeWithRelativeWindow(scope map[string]interface{}, window memoryRelativeWindow) map[string]interface{} {
	keepStartSentinel := memoryLocalSentinelDiffers() && window.contains(map[string]interface{}{"valid_at": memoryOpenEndText})
	arms := memoryNumericTimeArms("valid_at_flt", map[string]interface{}{
		"gte": float64(window.Start.Unix()),
		"lt":  float64(window.End.Unix()),
	}, true, "valid_at", keepStartSentinel)
	out := maps.Clone(scope)
	clauses := append([]map[string]any(nil), enginetypes.FilterClauses(scope["and"])...)
	out["and"] = append(clauses, map[string]interface{}{"or": arms})
	return out
}

// filterMemoryRowsByValidity applies the caller's explicit validity predicate to
// rows returned by a supplemental channel before quota allocation and assembly.
func filterMemoryRowsByValidity(rows []map[string]interface{}, validity memoryValidityFilter) []map[string]interface{} {
	if !validity.active() {
		return rows
	}
	kept := make([]map[string]interface{}, 0, len(rows))
	for _, row := range rows {
		if validity.matches(row) {
			kept = append(kept, row)
		}
	}
	return kept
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

func (s *MemoryService) memoryArmLimit(topN int) int {
	capLimit := s.effectiveRetrievalConfig().ArmCandidateCap
	want := topN * memoryArmLimitFactor
	if want < memoryMinArmCandidateLimit {
		want = memoryMinArmCandidateLimit
	}
	if want > capLimit {
		return capLimit
	}
	return want
}

func memoryHeadDepth(topN int, reranked bool, cfg config.MemoryRetrievalConfig) int {
	if topN <= 0 {
		return 0
	}
	factor := memoryNoRerankDepthFactor
	capLimit := cfg.FusionPoolCap
	if reranked {
		factor = memoryRerankDepthFactor
		capLimit = cfg.RerankPoolCap
	}
	depth := topN * factor
	if depth < topN {
		depth = topN
	}
	if depth > capLimit {
		depth = capLimit
	}
	return depth
}

func memoryRowAllowedByTypes(row map[string]interface{}, allowedTypes map[string]struct{}) bool {
	if len(allowedTypes) == 0 {
		return true
	}
	_, ok := allowedTypes[memoryStringParam(row["message_type"])]
	return ok
}

type memoryRerankMode int

const (
	// memoryRerankSingle keeps the original single-memory behavior, including
	// the Decision fallback when the Reranker call fails.
	memoryRerankSingle memoryRerankMode = iota
	// memoryRerankDisabled skips reranking entirely for this request.
	memoryRerankDisabled
	// memoryRerankShared uses one explicitly selected Reranker across memories.
	memoryRerankShared
)

type memoryFactsRerankOption struct {
	mode    memoryRerankMode
	carrier *entity.Memory
	ref     string
}

type memoryFactsSearchOptions struct {
	rerank memoryFactsRerankOption
	trace  *memoryFactTrace
}

type memoryFactsRecall struct {
	head      []*memoryFusionScore
	tail      []*memoryFusionScore
	threshold float64
}

func (s *MemoryService) searchFactsWithArms(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, allowedTypes map[string]struct{}, validity memoryValidityFilter, question string, topN, offset int, params map[string]interface{}) ([]map[string]interface{}, common.ErrorCode, error) {
	return s.searchFactsWithArmsWithOptions(ctx, memories, conditionDict, allowedTypes, validity, question, topN, offset, params, memoryFactsSearchOptions{})
}

func (s *MemoryService) searchFactsWithArmsWithOptions(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, allowedTypes map[string]struct{}, validity memoryValidityFilter, question string, topN, offset int, params map[string]interface{}, opts memoryFactsSearchOptions) ([]map[string]interface{}, common.ErrorCode, error) {
	if len(memories) == 0 || memories[0] == nil {
		return []map[string]interface{}{}, common.CodeSuccess, nil
	}
	trace := opts.trace
	if trace == nil {
		trace = startMemoryFactTrace(s.config.TraceDir, params, topN, offset)
		defer trace.write()
	}
	reranked := false
	switch opts.rerank.mode {
	case memoryRerankSingle:
		reranked = memoryRerankEnabled(memories[0])
	case memoryRerankShared:
		reranked = true
	}
	recall, code, err := s.recallFactsWithArms(ctx, memories, conditionDict, allowedTypes, validity, question, topN, params, reranked, trace)
	if code != common.CodeSuccess || err != nil {
		return nil, code, err
	}
	candidates := append([]*memoryFusionScore(nil), recall.head...)
	tail := append([]*memoryFusionScore(nil), recall.tail...)
	switch opts.rerank.mode {
	case memoryRerankSingle:
		candidates = s.rerankMemoryRows(ctx, memories[0], question, candidates)
	case memoryRerankShared:
		if question != "" && len(candidates) >= 2 {
			rerankedRows, err := s.rerankWithModel(ctx, opts.rerank.carrier, opts.rerank.ref, question, candidates)
			if err != nil {
				if ctxErr := ctx.Err(); ctxErr != nil {
					return nil, common.CodeServerError, ctxErr
				}
				common.Warn("memory: shared rerank unavailable, keeping fused order: " + err.Error())
			} else {
				candidates = rerankedRows
			}
		}
	}
	return s.finalizeFactsWithArmsPage(ctx, memories, conditionDict, allowedTypes, validity, question, topN, offset, params, trace, candidates, tail, recall.threshold)
}

// recallFactsWithArms runs the four arms, fuses them, and cuts the bounded
// rerank/shaping head plus its tail. It stops before ranking so single-library
// recall and cross-library collection can share the exact same recall path.
func (s *MemoryService) recallFactsWithArms(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, allowedTypes map[string]struct{}, validity memoryValidityFilter, question string, topN int, params map[string]interface{}, reranked bool, trace *memoryFactTrace) (*memoryFactsRecall, common.ErrorCode, error) {
	if err := ctx.Err(); err != nil {
		return nil, common.CodeServerError, err
	}
	cfg := s.effectiveRetrievalConfig()
	keywordsWeight := memoryFloatParam(params["keywords_similarity_weight"], 0.7)
	threshold := memoryFloatParam(params["similarity_threshold"], 0.2)
	limit := s.memoryArmLimit(topN)
	enabled := memoryArmSelection(params)
	var relativeWindow memoryRelativeWindow
	if enabled[memoryArmTemporal] {
		relativeWindow = memoryQuestionRelativeWindow(question, memoryStringParam(params["query_date"]), validity)
	}
	// The temporal arm is not a relevance arm: it returns the newest rows in the
	// window without reading the question, so on a static "what is the value of
	// X" question it votes for whichever session happened last. Measured on
	// BEAM, 42.9% of the rows it contributed carried the newest date while the
	// older dates carried none. It only earns a vote when the question or the
	// caller's filter actually names a time window; an explicit `arms=...` still
	// wins, which is what the ablation runs and the integration tests rely on.
	if enabled[memoryArmTemporal] && !memoryArmExplicitlyRequested(params, memoryArmTemporal) {
		if _, hasWindow := memoryQuestionWindow(question, validity); !hasWindow && !relativeWindow.active() {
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
	if enabled[memoryArmSemantic] {
		attempted++
		if denseExpr, err := s.memoryMessageDenseExpr(ctx, question, memories[0], limit, threshold); err != nil {
			noteArmError(err)
		} else if rows, err := s.searchMemoryArm(ctx, memories, conditionDict, []interface{}{denseExpr}, limit, nil); err != nil {
			noteArmError(err)
		} else {
			succeeded++
			arms = append(arms, memoryArmResult{Name: memoryArmSemantic.String(), Weight: 1, Rows: rows})
		}
	}
	if enabled[memoryArmBm25] {
		attempted++
		if rows, err := s.searchMemoryArm(ctx, memories, conditionDict, []interface{}{memoryMessageTextExpr(question, threshold, limit)}, limit, nil); err != nil {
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
		temporalScope := conditionDict
		if relativeWindow.active() && memoryValidityPushdownSupported(s.docEngine) {
			temporalScope = memoryScopeWithRelativeWindow(conditionDict, relativeWindow)
		}
		if rows, err := s.searchMemoryArm(ctx, memories, temporalScope, nil, limit, orderBy); err != nil {
			noteArmError(err)
		} else {
			if relativeWindow.active() {
				windowRows := rows[:0]
				for _, row := range rows {
					if relativeWindow.contains(row) && (!validity.active() || validity.matches(row)) {
						windowRows = append(windowRows, row)
					}
				}
				rows = windowRows
			}
			succeeded++
			arms = append(arms, memoryArmResult{Name: memoryArmTemporal.String(), Weight: memoryTemporalArmWeight, Rows: rows})
		}
	}
	if trace != nil {
		for _, arm := range arms {
			trace.rows(arm.Name, arm.Rows)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, common.CodeServerError, err
	}
	if attempted > 0 && succeeded == 0 {
		return nil, common.CodeServerError, firstErr
	}

	// Fix the reranked and shaped head to page-one depth so changing offset
	// always slices the same bounded sequence, while keeping the fused tail for
	// deeper pages.
	headDepth := memoryHeadDepth(topN, reranked, cfg)
	headCap := cfg.FusionPoolCap
	if reranked {
		headCap = cfg.RerankPoolCap
	}
	fused := fuseMemoryArms(arms, memoryRRFDefaultK, cfg.FusionPoolCap, trace)
	trace.fused("rrf", fused)
	eligible := make([]*memoryFusionScore, 0, len(fused))
	for _, entry := range fused {
		if !memoryRowAllowedByTypes(entry.Row, allowedTypes) {
			continue
		}
		if validity.active() && !validity.matches(entry.Row) {
			continue
		}
		eligible = append(eligible, entry)
	}
	head := memoryFusionPool(eligible, headDepth, headCap)
	trace.fused("validity", head)
	return &memoryFactsRecall{
		head:      head,
		tail:      append([]*memoryFusionScore(nil), eligible[len(head):]...),
		threshold: threshold,
	}, common.CodeSuccess, nil
}

// collectFactsWithArmsCandidates returns one group's fused head without
// reranking, shaping, or paging. The heterogeneous grouping path merges these
// candidates and ranks them once.
func (s *MemoryService) collectFactsWithArmsCandidates(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, allowedTypes map[string]struct{}, validity memoryValidityFilter, question string, topN int, params map[string]interface{}, trace *memoryFactTrace) ([]*memoryFusionScore, common.ErrorCode, error) {
	recall, code, err := s.recallFactsWithArms(ctx, memories, conditionDict, allowedTypes, validity, question, topN, params, true, trace)
	if code != common.CodeSuccess || err != nil {
		return nil, code, err
	}
	return recall.head, common.CodeSuccess, nil
}

func (s *MemoryService) finalizeFactsWithArmsPage(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, allowedTypes map[string]struct{}, validity memoryValidityFilter, question string, topN, offset int, params map[string]interface{}, trace *memoryFactTrace, candidates, tail []*memoryFusionScore, threshold float64) ([]map[string]interface{}, common.ErrorCode, error) {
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
	prefix := s.fetchMemoryPrefixChannels(ctx, memories, conditionDict, allowedTypes, validity, question, threshold, params)
	// Deduct prefix channel slots before shaping the candidate page so prepending
	// explicit transcript, entity, or topic rows never slices tail date buckets or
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
		// A page that carries paired conflicting statements must lead with the
		// facts themselves. Supplement session outlines would otherwise compete
		// with the two sides of the conflict for the model's attention.
		if len(prefix.sequence) > 0 {
			for i := 0; i < factLimit && i < len(candidates); i++ {
				if memoryStringParam(candidates[i].Row["conflict_of"]) != "" {
					prefix.sequence = nil
					break
				}
			}
		}
		// The guard can backfill from the entire pool, including the unranked
		// tail, while the expensive reranking and page shaping stay bounded.
		candidates = append(candidates, tail...)
		tail = nil
		candidates = applyMemoryContextGuardsTraced(candidates, params, factLimit, trace)
		trace.fused("context_guards", candidates)
	}
	candidates = append(candidates, tail...)

	page := candidates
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
		page = append(prefix.sequence, page...)
		trace.fused("after_topics", page)
	}

	trace.fused("before_page", page)
	beforeDedup := page
	page = dedupMemoryPage(page, trace)
	trace.pageBackfills(beforeDedup, page, offset, topN)
	trace.fused("after_dedup", page)
	var window []*memoryFusionScore
	if offset < len(page) {
		end := offset + topN
		if end > len(page) {
			end = len(page)
		}
		window = page[offset:end]
	}
	// Fetch raw session-lead excerpts only for overview rows that survived
	// conflict clearing and actually fall inside the returned page window.
	if prefix.overview && len(prefix.sequence) > 0 && len(window) > 0 {
		outlineSet := make(map[*memoryFusionScore]struct{}, len(prefix.sequence))
		for _, outline := range prefix.sequence {
			outlineSet[outline] = struct{}{}
		}
		visibleOutlines := make([]*memoryFusionScore, 0, len(window))
		for _, entry := range window {
			if _, ok := outlineSet[entry]; ok {
				visibleOutlines = append(visibleOutlines, entry)
			}
		}
		if len(visibleOutlines) > 0 {
			leads := filterMemoryRowsByValidity(s.searchMemorySessionLeads(ctx, memories, conditionDict, visibleOutlines), validity)
			if len(leads) > 0 {
				attachSessionLeadExcerpts(visibleOutlines, leads, memorySessionLeadExcerptChars)
			}
		}
	}
	messages := make([]map[string]interface{}, 0, len(window))
	for _, entry := range window {
		messages = append(messages, projectMemoryRow(entry))
	}
	trace.finalizeFusionDecisions(messages)
	trace.rows("returned", messages)
	return common.ConvertFloatsToPyFormat(messages).([]map[string]interface{}), common.CodeSuccess, nil
}

// memoryPrefixChannels holds non-fact rows explicitly requested via internal
// overrides (topic/overview, entity, and transcript channels) ahead of facts.
type memoryPrefixChannels struct {
	transcript []*memoryFusionScore
	entities   []*memoryFusionScore
	sequence   []*memoryFusionScore
	overview   bool
}

func (p *memoryPrefixChannels) count() int {
	return len(p.sequence) + len(p.entities) + len(p.transcript)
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

// fetchMemoryPrefixChannels reads explicitly requested supplemental channels.
// When no quota is > 0 it issues no queries. Topic, overview, and transcript
// requests share one bounded ordered read of memory_topics.
func (s *MemoryService) fetchMemoryPrefixChannels(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, allowedTypes map[string]struct{}, validity memoryValidityFilter, question string, threshold float64, params map[string]interface{}) memoryPrefixChannels {
	var prefix memoryPrefixChannels

	allowTopics := len(allowedTypes) == 0 || allowedTypesContains(allowedTypes, memoryTopicsMessageType)
	allowTranscript := len(allowedTypes) == 0 || allowedTypesContains(allowedTypes, memoryTranscriptMessageType)
	allowEntities := len(allowedTypes) == 0 || allowedTypesContains(allowedTypes, memoryEntityMessageType)

	rawQuota := memoryTranscriptQuotaParam(params)
	if !allowTranscript {
		rawQuota = 0
	}
	entityQuota := memoryEntityQuotaParam(params)
	if !allowEntities {
		entityQuota = 0
	}
	topicQuota := memoryTopicQuotaParam(params)
	if !allowTopics {
		topicQuota = 0
	}
	overviewQuota := memoryOverviewQuotaParam(params)
	if !allowTopics {
		overviewQuota = 0
	}
	if topicQuota > 0 && overviewQuota > 0 {
		overviewQuota = 0
	}

	var topics []map[string]interface{}
	if rawQuota > 0 || topicQuota > 0 || overviewQuota > 0 {
		var topicLimit int
		switch {
		case overviewQuota > 0:
			topicLimit = (memorySessionTopicMaxRows + 1) * memoryTopicScanSessions
		case topicQuota > 0:
			topicLimit = memorySessionTopicMaxRows * memoryTopicScanSessions
		default:
			topicLimit = memorySessionTopicMaxRows * memoryTranscriptSessionCap
		}
		if rows, err := s.searchMemoryTopics(ctx, memories, conditionDict, topicLimit); err != nil {
			common.Warn("memory: ordered topics unavailable: " + err.Error())
		} else {
			topics = rows
		}
	}

	if rawQuota > 0 && len(topics) > 0 {
		sessions := memorySessionsFromTopics(topics, memoryTranscriptSessionCap)
		if raw, err := s.searchMemoryRaw(ctx, memories, conditionDict, sessions, question, threshold, rawQuota); err != nil {
			common.Warn("memory: verbatim transcript unavailable: " + err.Error())
		} else {
			raw = filterMemoryRowsByValidity(raw, validity)
			if len(raw) > rawQuota {
				raw = interleaveRowsBySession(raw, rawQuota)
			}
			prefix.transcript = wrapMemoryChannelRows(raw)
		}
	}

	if entityQuota > 0 {
		if entities, err := s.searchMemoryEntities(ctx, memories, conditionDict, question, threshold, entityQuota); err != nil {
			common.Warn("memory: entity channel unavailable: " + err.Error())
		} else {
			prefix.entities = wrapMemoryChannelRows(filterMemoryRowsByValidity(entities, validity))
		}
	}

	if topicQuota > 0 && len(topics) > 0 {
		prefix.sequence = memoryTopicPage(filterMemoryRowsByValidity(topics, validity), topicQuota)
	} else if overviewQuota > 0 && len(topics) > 0 {
		prefix.sequence = memoryTopicOutlines(filterMemoryRowsByValidity(topics, validity), overviewQuota)
		prefix.overview = len(prefix.sequence) > 0
	}
	return prefix
}

func allowedTypesContains(allowedTypes map[string]struct{}, name string) bool {
	_, ok := allowedTypes[name]
	return ok
}

// memoryOverviewQuotaParam reads `overview_quota`: how many session overview
// rows (headline + ordered topics + lazy raw lead excerpt) to prepend. 0 keeps
// the overview channel off.
func memoryOverviewQuotaParam(params map[string]interface{}) int {
	if value, ok := memoryGuardParam(params, "overview_quota"); ok && value > 0 {
		return int(value)
	}
	return 0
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
		matchExprs = []interface{}{memoryMessageTextExpr(question, threshold, limit)}
	}
	return s.searchMemoryArm(ctx, memories, scope, matchExprs, limit, nil)
}

// memoryTranscriptQuotaParam reads `transcript_quota`: how many of the page's rows the caller
// is willing to spend on verbatim transcript rows. 0 keeps the page facts-only,
// which is the shape every caller had before the quota existed.
func memoryTranscriptQuotaParam(params map[string]interface{}) int {
	if value, ok := memoryGuardParam(params, "transcript_quota"); ok && value > 0 {
		return int(value)
	}
	return 0
}

// memorySessionsFromTopics extracts distinct sessions in topic-sequence order
// without issuing an extra index query.
func memorySessionsFromTopics(topics []map[string]interface{}, limit int) []string {
	if limit <= 0 || len(topics) == 0 {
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

func (s *MemoryService) searchMemoryRaw(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, sessions []string, question string, threshold float64, limit int) ([]map[string]interface{}, error) {
	if len(sessions) == 0 {
		// A memory ingested before chunks existed has only the whole-session row,
		// which is a hundred and sixty thousand characters: paging several of
		// those would spend the entire context on one question. It gets no
		// passages and keeps the facts page it has always had.
		return nil, nil
	}
	scope := make(map[string]interface{}, len(conditionDict)+1)
	for key, value := range conditionDict {
		scope[key] = value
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
			matchExprs = []interface{}{memoryMessageTextExpr(question, threshold, perSession)}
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
// relevance-only.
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
		return memoryInt64Param(rows[i]["message_id"]) < memoryInt64Param(rows[j]["message_id"])
	})
	return rows, nil
}

// memoryTopicScanSessions bounds how many sessions searchMemoryTopics inspects so
// explicit topic/overview reads can still stride from earliest to latest.
const memoryTopicScanSessions = 32

// memorySessionLeadExcerptChars bounds how much of a session's raw lead is
// folded into its overview row. The raw row is a whole session transcript
// (often >100k characters); bounded strided excerpts keep a timeline of the
// session's opening, middle, and latest state without spending the model
// context on verbatim turns.
const memorySessionLeadExcerptChars = 3000

// searchMemorySessionLeads reads one raw lead per overview session. It is a
// generic overview source: the session's own transcript names the goals and
// progression a whole-conversation question asks about, independent of any
// question wording.
func (s *MemoryService) searchMemorySessionLeads(ctx context.Context, memories []*entity.Memory, conditionDict map[string]interface{}, outlines []*memoryFusionScore) []map[string]interface{} {
	if len(outlines) == 0 {
		return nil
	}
	scope := make(map[string]interface{}, len(conditionDict)+1)
	for key, value := range conditionDict {
		scope[key] = value
	}
	scope["message_type"] = []string{"raw"}
	orderBy := (&enginetypes.OrderByExpr{}).Asc("valid_at")
	rows := make([]map[string]interface{}, 0, len(outlines))
	seen := make(map[string]struct{}, len(outlines))
	for _, outline := range outlines {
		session := strings.TrimSpace(memoryStringParam(outline.Row["session_id"]))
		if session == "" {
			continue
		}
		if _, duplicate := seen[session]; duplicate {
			continue
		}
		seen[session] = struct{}{}
		narrowed := scopeWithSession(scope, session)
		sessionRows, err := s.searchMemoryArm(ctx, memories, narrowed, nil, 1, orderBy)
		if err != nil {
			common.Warn("memory: session lead unavailable: " + err.Error())
			continue
		}
		rows = append(rows, sessionRows...)
	}
	return rows
}

// memoryLeadExcerpt samples bounded pieces across a long session lead: the
// opening states the session's goal, the tail its latest state, and the strided
// middle blocks keep the path between them. This stays bounded regardless of
// session length instead of injecting a whole verbatim transcript.
func memoryLeadExcerpt(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if limit <= 0 || len(runes) == 0 {
		return ""
	}
	if len(runes) <= limit {
		return string(runes)
	}
	const blockRunes = 300
	blocks := limit / blockRunes
	if blocks < 2 {
		blocks = 2
	}
	if blocks > 12 {
		blocks = 12
	}
	block := limit / blocks
	if block < 1 {
		block = 1
	}
	if block > len(runes) {
		block = len(runes)
	}
	maxStart := len(runes) - block
	var b strings.Builder
	for i := 0; i < blocks; i++ {
		pos := 0
		if blocks > 1 {
			pos = i * maxStart / (blocks - 1)
		}
		if i > 0 {
			b.WriteString(" ... ")
		}
		b.WriteString(string(runes[pos : pos+block]))
	}
	return b.String()
}

// attachSessionLeadExcerpts appends a bounded session lead excerpt to its
// overview outline, so broad questions see where each session started and ended
// without extra page slots or a full verbatim transcript in the prompt.
func attachSessionLeadExcerpts(outlines []*memoryFusionScore, leads []map[string]interface{}, limit int) {
	bySession := make(map[string]string, len(leads))
	for _, row := range leads {
		session := strings.TrimSpace(memoryStringParam(row["session_id"]))
		text := memoryLeadExcerpt(memoryStringParam(row["content"]), limit)
		if session == "" || text == "" {
			continue
		}
		if prev := bySession[session]; prev != "" {
			bySession[session] = prev + "\n" + text
		} else {
			bySession[session] = text
		}
	}
	for _, outline := range outlines {
		session := strings.TrimSpace(memoryStringParam(outline.Row["session_id"]))
		text := strings.TrimSpace(bySession[session])
		if text == "" {
			continue
		}
		body := strings.TrimSpace(memoryStringParam(outline.Row["content"]))
		if body == "" {
			outline.Row["content"] = text
		} else {
			outline.Row["content"] = body + "\n" + text
		}
	}
}

// memoryTopicOutlines aggregates each session's headline (TopicSeq=0) and
// ordered subtopics into one compact outline row per session. It is a generic
// conversation overview channel, available to every query without question
// wording rules.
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
		// Mock/legacy sources can return non-topic rows when asked for topics;
		// only real topic rows form an outline.
		usable := sessionRows[:0]
		for _, row := range sessionRows {
			if memoryStringParam(row["message_type"]) == memoryTopicsMessageType && strings.TrimSpace(memoryStringParam(row["content"])) != "" {
				usable = append(usable, row)
			}
		}
		if len(usable) == 0 {
			continue
		}
		ordered := append([]map[string]interface{}(nil), usable...)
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
	entityRows, err := s.searchMemoryArm(ctx, memories, entityScope, []interface{}{memoryMessageTextExpr(question, 0, memoryGraphEntityLimit)}, memoryGraphEntityLimit, nil)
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
	keys := memoryQuestionEntityKeys(question)
	normalizedQuestion := entityKeyNormalized(question)
	if len(keys) > 0 || normalizedQuestion != "" {
		wanted := memoryNormalizedEntityKeySet(keys)
		named := make([]map[string]interface{}, 0, len(entityRows))
		for _, row := range entityRows {
			if memoryQuestionMatchesEntity(row, normalizedQuestion, wanted) {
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
	} else if sources, ok := entry.Row["sources"]; ok {
		message["sources"] = sources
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
