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

package wiki

import (
	"fmt"
	"sort"
	"strings"

	appcommon "ragflow/internal/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// Leave room for chat framing in addition to the configured output allowance.
const wikiRefineSafetyTokens = 64

type wikiRefineTokenizer struct{ common.Tokenizer }

func (t wikiRefineTokenizer) NumTokens(text string) int {
	if t.Tokenizer != nil {
		return t.Tokenizer.NumTokens(text)
	}
	return estimateTextTokens(text)
}

// estimateTextTokens approximates token counts without a model tokenizer:
// non-ASCII runes (CJK etc.) count as one token each, ASCII bytes as four per
// token. This avoids the ~4x overestimate of len(text) bytes on English and
// the severe undercount of a flat bytes/4 ratio on CJK.
func estimateTextTokens(text string) int {
	if text == "" {
		return 0
	}
	ascii, other := 0, 0
	for _, r := range text {
		if r < 128 {
			ascii++
		} else {
			other++
		}
	}
	tokens := other + (ascii+3)/4
	if tokens == 0 {
		tokens = 1
	}
	return tokens
}

func (p *wikiPipeline) wikiRefineTokenCount(text string) int {
	return (wikiRefineTokenizer{p.deps.Tokenizer}).NumTokens(text)
}

func (p *wikiPipeline) wikiRefineTokenBudget() (input, output int) {
	output = p.deps.ModelMaxOutput
	if p.param.ChatSettings.MaxTokens != nil {
		output = *p.param.ChatSettings.MaxTokens
	}
	if output <= 0 {
		output = wikiPlanDefaultOutputTokens
		// Never reserve the whole context (or almost all of an 8K fallback
		// window) for an unknown output cap.
		if p.deps.ModelContextLen > 0 && output > p.deps.ModelContextLen/4 {
			output = p.deps.ModelContextLen / 4
		}
		if output < 256 {
			output = 256
		}
	}
	return p.deps.ModelContextLen - output - wikiRefineSafetyTokens, output
}

func (p *wikiPipeline) checkWikiRefineBudget(req common.ChatRequest) error {
	budget, output := p.wikiRefineTokenBudget()
	estimated := p.wikiRefineTokenCount(req.SystemPrompt + "\n" + req.UserPrompt)
	if p.deps.ModelContextLen <= 0 || budget <= 0 || estimated > budget {
		return fmt.Errorf("knowledge_compiler: wiki REFINE token budget exceeded or unavailable: estimated_tokens=%d input_budget=%d context_window=%d output_reserve=%d", estimated, budget, p.deps.ModelContextLen, output)
	}
	return nil
}

// truncateTextToTokenBudget trims text to at most budget tokens (as measured by
// tok, or the fallback estimate) at a rune boundary, appending a marker when
// truncation happened.
func truncateTextToTokenBudget(text string, budget int, tok common.Tokenizer) string {
	if text == "" {
		return ""
	}
	tokenizer := wikiRefineTokenizer{Tokenizer: tok}
	if budget <= 0 {
		return ""
	}
	if tokenizer.NumTokens(text) <= budget {
		return text
	}
	const marker = "\n[…truncated]"
	runes := []rune(text)
	markerTokens := tokenizer.NumTokens(marker)
	useMarker := markerTokens < budget
	fitBudget := budget
	if useMarker {
		fitBudget = budget - markerTokens
	}
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if tokenizer.NumTokens(string(runes[:mid])) <= fitBudget {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo == 0 {
		return ""
	}
	if !useMarker {
		return string(runes[:lo])
	}
	return string(runes[:lo]) + marker
}

// Keep source blocks intact, including chunk markers and separators. Each
// complete prompt is checked against the current draft before dispatch.
func wikiRefineSourceBlocks(chunks []common.Chunk, ids []string) []common.Chunk {
	var blocks []common.Chunk
	if len(ids) == 0 {
		for _, ch := range chunks {
			if text := common.FirstNonEmpty(ch.Text, ch.Content); text != "" {
				blocks = append(blocks, common.Chunk{Text: text + "\n\n"})
			}
		}
	} else {
		lookup := make(map[string]common.Chunk, len(chunks))
		for i, ch := range chunks {
			id := strings.TrimSpace(ch.ID)
			if id == "" {
				id = fmt.Sprintf("chunk-%d", i+1)
			}
			ch.ID = id
			lookup[id] = ch
		}
		for _, id := range ids {
			if ch, ok := lookup[id]; ok {
				if text := buildSourceContext([]common.Chunk{ch}, []string{id}); text != "" {
					blocks = append(blocks, common.Chunk{Text: text})
				}
			}
		}
	}
	return blocks
}

// Select only the next greedy prefix, without tokenizing the remaining suffix.
// Always keep the first block for the full-prompt check, even when the separate
// source allowance is exhausted: tokenizer counts need not be additive.
func wikiRefineSourcePrefix(pending []common.Chunk, budget int, tok common.Tokenizer) []common.Chunk {
	if len(pending) == 0 || budget <= 0 {
		return pending[:min(len(pending), 1)]
	}
	count := 1
	remaining := budget
	for i, block := range pending {
		tokens := tok.NumTokens(block.Text)
		if tokens > remaining {
			break
		}
		remaining -= tokens
		count = i + 1
	}
	return pending[:count]
}

func joinWikiRefineSources(batch []common.Chunk) string {
	var source strings.Builder
	for _, ch := range batch {
		source.WriteString(ch.Text)
	}
	return source.String()
}

// Replace placeholders once so literal placeholders inside a draft or source
// cannot become new substitutions in the rendered prompt.
func renderWikiRefineTemplate(template string, fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, 2*len(keys))
	for _, key := range keys {
		pairs = append(pairs, "{"+key+"}", fields[key])
	}
	return strings.NewReplacer(pairs...).Replace(template)
}

// The PLAN-stage page-budget controls below implement:
//
//   - a global target_page_count derived from item count (clamp(8, total//3, 60));
//   - a dynamic max_page_count derived from the model's configured output cap that acts
//     as an unbreakable hard cap (output-token capacity vs page-token estimate);
//   - per-batch page quotas distributed by largest-remainder so the quota sum
//     equals the global target and no batch silently multiplies the page count;
//   - a deterministic, mention-grounded truncation that selects the top pages
//     under the global cap and reports how many were excluded.
//
// The LLM request uses the selected model's max_output configuration. This
// budget only uses that same value to keep the requested page count within the
// configured output capacity.

// Plan-stage page-budget constants: default output tokens, a safety reserve,
// a per-page token estimate, and the min/max target page counts.
const (
	wikiPlanDefaultOutputTokens = 4096
	wikiPlanOutputSafetyTokens  = 256
	wikiPlanPageTokenEstimate   = 48
	wikiPlanTargetPageCountMin  = 8
	wikiPlanTargetPageCountMax  = 60
)

// wikiTargetPageCount mirrors _wiki_target_page_count
// clamp(8, total//3, 60).
func wikiTargetPageCount(totalItems int) int {
	if totalItems <= 0 {
		return wikiPlanTargetPageCountMin
	}
	if n := totalItems / 3; n < wikiPlanTargetPageCountMin {
		return wikiPlanTargetPageCountMin
	} else if n > wikiPlanTargetPageCountMax {
		return wikiPlanTargetPageCountMax
	} else {
		return n
	}
}

// wikiPlanBudget is the resolved page budget for one planning run.
type wikiPlanBudget struct {
	// Target is the approximate page count the planner should aim for. It is
	// only approximate: batches are allocated quotas that sum to it, but the
	// merged result may differ slightly. Target is NOT a capacity guarantee.
	Target int
	// Max is the unbreakable global hard cap derived from output-token
	// capacity. The merged, slug-deduped page list is truncated to at most Max
	// pages regardless of what the batches produced. Max may be below Target
	// when the model's output capacity is smaller than the item-count-derived
	// target; that is deliberate (never ask a small-window model for more pages
	// than its output can hold).
	Max int
}

// Cap is the page budget the planner is actually allowed to emit. It is the
// achievable bound min(Target, Max): a capacity-limited model must never be
// asked for more pages than its output can hold, so the cap (not the
// item-count-derived Target) drives per-batch quota allocation.
func (b wikiPlanBudget) Cap() int {
	if b.Max < b.Target {
		return b.Max
	}
	return b.Target
}

// deriveWikiPlanBudget computes the global page budget from the model's
// configured generation cap and the reduced item count. A missing generation
// cap uses a conservative internal estimate without changing the LLM request.
func deriveWikiPlanBudget(modelMaxOutput, totalItems int) wikiPlanBudget {
	target := wikiTargetPageCount(totalItems)

	outputTokens := modelMaxOutput
	if outputTokens <= 0 {
		outputTokens = wikiPlanDefaultOutputTokens
	}

	capacity := (outputTokens - wikiPlanOutputSafetyTokens) / wikiPlanPageTokenEstimate
	if capacity < 1 {
		capacity = 1
	}
	maxCount := capacity
	if n := target + 8; n < maxCount {
		maxCount = n
	}
	if n := target * 2; n < maxCount {
		maxCount = n
	}
	// Max is the unbreakable global hard cap. It is NOT raised back up to
	// Target when output-token capacity is small: a small-window model must
	// never be asked to emit more pages than its output capacity permits, or we
	// reintroduce truncated-JSON risk. When capacity < Target, Max simply lands
	// below Target and the achievable page count is capacity-bound.
	return wikiPlanBudget{Target: target, Max: maxCount}
}

// wikiExtractItemCount counts the planning items in one reduced extract. It is
// the unit used for proportional quota allocation.
func wikiExtractItemCount(e wikiExtract) int {
	return len(e.Entities) + len(e.Concepts) + len(e.Claims) + len(e.Relations) + len(e.Topics)
}

// wikiExtractIdentityCount counts the entity/concept identities a plan must
// cover. Target page budgets derive from identities, not from claims/relations
// (which inflated the old budget and starved coverage without adding pages).
func wikiExtractIdentityCount(e wikiExtract) int {
	return len(e.Entities) + len(e.Concepts)
}

// allocatePlanQuotas distributes totalTarget pages across batches proportionally
// to each batch's item count using the largest-remainder method. Every batch
// receives at least one page: zero-quota batches used to be skipped outright,
// silently dropping every identity they carried. Callers that need to respect
// a global page cap first merge batches with foldPlanBatchesToCap.
func allocatePlanQuotas(batches []wikiExtract, totalTarget int) []int {
	if len(batches) == 0 {
		return nil
	}
	n := len(batches)
	if totalTarget < n {
		totalTarget = n
	}
	quotas := make([]int, n)
	for i := range quotas {
		quotas[i] = 1
	}
	remaining := totalTarget - n
	if remaining <= 0 {
		return quotas
	}
	items := make([]int, n)
	total := 0
	for i, b := range batches {
		items[i] = wikiExtractItemCount(b)
		total += items[i]
	}
	if total <= 0 {
		items = make([]int, n)
		for i := range items {
			items[i] = 1
		}
		total = n
	}
	type remItem struct {
		remainder int
		idx       int
	}
	rems := make([]remItem, n)
	used := 0
	for i := range batches {
		extra := items[i] * remaining / total
		quotas[i] += extra
		used += extra
		rems[i] = remItem{remainder: items[i] * remaining % total, idx: i}
	}
	sort.SliceStable(rems, func(a, b int) bool {
		if rems[a].remainder == rems[b].remainder {
			return rems[a].idx < rems[b].idx
		}
		return rems[a].remainder > rems[b].remainder
	})
	left := remaining - used
	for i := 0; i < n && left > 0; i++ {
		quotas[rems[i].idx]++
		left--
	}
	return quotas
}

// foldPlanBatchesToCap deterministically merges contiguous batches until at
// most cap batches remain, so the per-batch minimum quota of one still fits the
// global page budget. Merging preserves every identity.
func foldPlanBatchesToCap(batches []wikiExtract, capCount int) []wikiExtract {
	if len(batches) <= capCount && capCount > 0 {
		return batches
	}
	if capCount < 1 {
		capCount = 1
	}
	out := make([]wikiExtract, 0, capCount)
	n := len(batches)
	for b := 0; b < capCount; b++ {
		start := b * n / capCount
		end := (b + 1) * n / capCount
		if end <= start {
			continue
		}
		out = append(out, reduceExtracts(batches[start:end]))
	}
	return out
}

// pageMentionCount estimates how strongly a planned page is grounded in the
// reduced extract by counting the distinct source chunks that mention its
// entities, concepts, or subject claims. It is used as the deterministic
// priority when pages must be folded into the global hard cap.
func pageMentionCount(page wikiPlanPage, reduced wikiExtract) int {
	names := map[string]bool{}
	for _, n := range page.EntityNames {
		if k := normKey(n); k != "" {
			names[k] = true
		}
	}
	if len(names) == 0 {
		if t := normKey(page.Title); t != "" {
			names[t] = true
		}
		if topic := normKey(page.Topic); topic != "" {
			names[topic] = true
		}
	}
	chunks := map[string]bool{}
	for _, e := range reduced.Entities {
		if !names[normKey(e.Name)] {
			continue
		}
		for _, c := range e.SourceChunkIDs {
			chunks[c] = true
		}
	}
	for _, c := range reduced.Concepts {
		if !names[normKey(c.Term)] {
			continue
		}
		for _, cid := range c.SourceChunkIDs {
			chunks[cid] = true
		}
	}
	for _, c := range reduced.Claims {
		if !names[normKey(c.Subject)] {
			continue
		}
		for _, cid := range c.SourceChunkIDs {
			chunks[cid] = true
		}
	}
	return len(chunks)
}

// foldPlanPagesByCap keeps at most maxPageCount planned pages (by deterministic
// mention/priority/slug order) and folds every dropped page's identities and
// related-page links into a kept page with the same topic (or the highest
// priority kept page). No identity is silently dropped: downstream evidence
// assembly is driven by EntityNames, so folded identities keep their claims.
func foldPlanPagesByCap(pages []wikiPlanPage, maxPageCount int, reduced wikiExtract) ([]wikiPlanPage, int) {
	if len(pages) == 0 {
		return pages, 0
	}
	if maxPageCount < 1 {
		maxPageCount = 1
	}
	if len(pages) <= maxPageCount {
		return pages, 0
	}
	type scored struct {
		idx int
		pg  wikiPlanPage
		mc  int
	}
	scoredPages := make([]scored, len(pages))
	for i, pg := range pages {
		scoredPages[i] = scored{idx: i, pg: pg, mc: pageMentionCount(pg, reduced)}
	}
	sort.SliceStable(scoredPages, func(a, b int) bool {
		if scoredPages[a].mc != scoredPages[b].mc {
			return scoredPages[a].mc > scoredPages[b].mc
		}
		if scoredPages[a].pg.Priority != scoredPages[b].pg.Priority {
			return scoredPages[a].pg.Priority < scoredPages[b].pg.Priority
		}
		return scoredPages[a].pg.Slug < scoredPages[b].pg.Slug
	})
	kept := scoredPages[:maxPageCount]
	dropped := scoredPages[maxPageCount:]
	sort.SliceStable(kept, func(a, b int) bool { return kept[a].idx < kept[b].idx })
	out := make([]wikiPlanPage, 0, maxPageCount)
	keptIdxByTopic := map[string]int{}
	for _, s := range kept {
		out = append(out, s.pg)
		if topic := wikiTopicKey(s.pg.Topic); topic != "" {
			if _, exists := keptIdxByTopic[topic]; !exists {
				keptIdxByTopic[topic] = len(out) - 1
			}
		}
	}
	foldInto := func(droppedPage wikiPlanPage) {
		target := 0
		if idx, ok := keptIdxByTopic[wikiTopicKey(droppedPage.Topic)]; ok {
			target = idx
		}
		out[target].EntityNames = appcommon.DeduplicateTrimmed(append(out[target].EntityNames, droppedPage.EntityNames...))
		out[target].RelatedKB = appcommon.DeduplicateTrimmed(append(out[target].RelatedKB, droppedPage.RelatedKB...))
	}
	for _, s := range dropped {
		foldInto(s.pg)
	}
	return out, len(pages) - maxPageCount
}

// identityChunkIndex maps a normalized identity name to every source chunk
// that mentions it (entity/concept/claim subject/relation endpoints).
func identityChunkIndex(reduced wikiExtract) map[string][]string {
	out := map[string][]string{}
	add := func(name string, chunkIDs []string) {
		if key := normKey(name); key != "" && len(chunkIDs) > 0 {
			out[key] = append(out[key], chunkIDs...)
		}
	}
	for _, e := range reduced.Entities {
		add(e.Name, e.SourceChunkIDs)
	}
	for _, c := range reduced.Concepts {
		add(c.Term, c.SourceChunkIDs)
	}
	for _, c := range reduced.Claims {
		add(c.Subject, c.SourceChunkIDs)
	}
	for _, r := range reduced.Relations {
		add(r.From, r.SourceChunkIDs)
		add(r.To, r.SourceChunkIDs)
	}
	return out
}

func pageChunkSetFromIndex(page wikiPlanPage, index map[string][]string) map[string]struct{} {
	set := map[string]struct{}{}
	for _, name := range append([]string{page.Title, page.Topic, common.WikiTopicLeaf(page.Topic)}, page.EntityNames...) {
		if key := normKey(name); key != "" {
			for _, id := range index[key] {
				set[id] = struct{}{}
			}
		}
	}
	return set
}

// ensureWikiPlanCoversIdentities guarantees every entity/concept identity in
// the reduced extract is represented by some planned page's EntityNames. It
// first checks alias coverage, then folds a missing identity into the page
// sharing the most source chunks with it, and finally creates a deterministic
// page for identities no existing page can absorb.
func ensureWikiPlanCoversIdentities(pages []wikiPlanPage, reduced wikiExtract) ([]wikiPlanPage, int) {
	if len(reduced.Entities) == 0 && len(reduced.Concepts) == 0 {
		return pages, 0
	}
	index := identityChunkIndex(reduced)
	covered := map[string]struct{}{}
	pageHasKey := map[string]int{}
	for pi, page := range pages {
		for _, name := range page.EntityNames {
			if key := normKey(name); key != "" {
				covered[key] = struct{}{}
				if _, exists := pageHasKey[key]; !exists {
					pageHasKey[key] = pi
				}
			}
		}
	}
	pageChunks := make(map[int]map[string]struct{}, len(pages))
	for pi, page := range pages {
		pageChunks[pi] = pageChunkSetFromIndex(page, index)
	}
	backfilled := 0
	ensureOne := func(name string, aliases []string, chunks []string, concept bool) {
		canonical := normKey(name)
		if canonical == "" {
			return
		}
		if _, ok := covered[canonical]; ok {
			return
		}
		keys := append([]string{name}, aliases...)
		// An alias already on a page covers the identity; add the canonical
		// name there so evidence matching finds it.
		for _, key := range keys {
			if pi, ok := pageHasKey[normKey(key)]; ok {
				pages[pi].EntityNames = appcommon.DeduplicateTrimmed(append(pages[pi].EntityNames, name))
				for _, id := range index[canonical] {
					pageChunks[pi][id] = struct{}{}
				}
				covered[canonical] = struct{}{}
				backfilled++
				return
			}
		}
		if len(chunks) > 0 && len(pages) > 0 {
			bestPage, bestOverlap := -1, 0
			for pi := range pages {
				overlap := 0
				for _, id := range chunks {
					if _, ok := pageChunks[pi][id]; ok {
						overlap++
					}
				}
				if overlap > bestOverlap {
					bestOverlap, bestPage = overlap, pi
				}
			}
			if bestPage >= 0 {
				pages[bestPage].EntityNames = appcommon.DeduplicateTrimmed(append(pages[bestPage].EntityNames, name))
				for _, id := range chunks {
					pageChunks[bestPage][id] = struct{}{}
				}
				pageHasKey[canonical] = bestPage
				covered[canonical] = struct{}{}
				backfilled++
				return
			}
		}
		var fallback []wikiPlanPage
		if concept {
			fallback = buildWikiFallbackPages(wikiExtract{Concepts: []wikiConcept{{Term: name, SourceChunkIDs: chunks}}})
		} else {
			fallback = buildWikiFallbackPages(wikiExtract{Entities: []wikiEntity{{Name: name, Aliases: aliases, SourceChunkIDs: chunks}}})
		}
		if len(fallback) > 0 {
			pg := normalizeWikiPlanPage(fallback[0])
			pg.Topic = common.GeneralWikiTopic
			pg.Priority = len(pages) + 1
			pages = append(pages, pg)
			pageHasKey[canonical] = len(pages) - 1
			pageChunks[len(pages)-1] = pageChunkSetFromIndex(pg, index)
			covered[canonical] = struct{}{}
			backfilled++
		}
	}
	for _, entity := range reduced.Entities {
		chunks := index[normKey(entity.Name)]
		ensureOne(entity.Name, entity.Aliases, chunks, false)
	}
	for _, concept := range reduced.Concepts {
		chunks := index[normKey(concept.Term)]
		ensureOne(concept.Term, nil, chunks, true)
	}
	return pages, backfilled
}
