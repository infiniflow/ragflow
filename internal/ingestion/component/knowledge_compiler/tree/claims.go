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

package tree

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"go.uber.org/zap"

	"ragflow/internal/agent/runtime"
	rfcommon "ragflow/internal/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// claimBatchSize is how many chunks one extraction call covers. Every chunk in
// the batch is a TARGET and the model attributes each claim by chunk id.
const claimBatchSize = 4

// EvidenceGateMode decides what happens to a claim whose evidence all failed to
// locate.
type EvidenceGateMode string

const (
	// EvidenceGateSoft keeps the claim with its evidence dropped — the default,
	// because enumeration / multi-hop questions degrade badly when facts are
	// discarded (see claim_evidence.md §4.2).
	EvidenceGateSoft EvidenceGateMode = "soft"
	// EvidenceGateHard drops the claim along with its evidence, the behaviour
	// the ISC paper validated on single-document dialogue QA.
	EvidenceGateHard EvidenceGateMode = "hard"
)

// evidenceGateDefault is used when the configured mode is absent or unknown.
const evidenceGateDefault = EvidenceGateSoft

// ParseEvidenceGateMode maps a configured gate mode onto EvidenceGateMode,
// falling back to the default for anything unrecognised.
func ParseEvidenceGateMode(raw any) EvidenceGateMode {
	s, ok := raw.(string)
	if !ok {
		return evidenceGateDefault
	}
	switch EvidenceGateMode(strings.ToLower(strings.TrimSpace(s))) {
	case EvidenceGateSoft:
		return EvidenceGateSoft
	case EvidenceGateHard:
		return EvidenceGateHard
	}
	return evidenceGateDefault
}

// claimExtractionPrompt is the built-in claim-extraction prompt. It must stay in
// sync with the template-declared version; a divergence here silently changes
// what the tree is summarised from, making the built-in and template-declared
// versions' trees incomparable.
const claimExtractionPrompt = `## Task
You are a high-recall claim harvester for the TARGET chunks below. For EACH
TARGET chunk, extract EVERY explicit atomic claim that chunk supports: factual
assertions AND explicitly expressed opinions, beliefs, judgments, assessments,
recommendations, preferences, intentions, predictions, and hypotheses. Do not
rank claims, summarize, merge claims, or omit a claim because it seems minor.

A claim must be:
- Self-contained: readable without the surrounding text, with named subjects.
  Never write "the article", "the document", "it says", or a bare pronoun.
  Resolve the referent to its name when attribution makes the claim clearer.
- Faithful: stated only if that TARGET chunk supports it. Never invent,
  strengthen, or infer. Preserve modality, uncertainty, negation, and
  attribution exactly.
- Atomic: exactly one fact. Split compound sentences.

## Response Format
Reply with a single JSON object: {"items": [{"type": "claim", "name": "<the claim, one sentence>", "description": "<optional restatement for retrieval>", "source_chunk_ids": ["<CHUNK_ID it was taken from>"], "evidence": [{"quote": "<the verbatim source sentence>", "chunk_id": "<CHUNK_ID it was taken from>"}]}, ...]}.

Rules:
- ` + "`evidence.quote`" + ` MUST be a CONTIGUOUS verbatim substring of the chunk cited
  by ` + "`evidence.chunk_id`" + `: same words, same order, no paraphrase, no truncation,
  no added words. A quote that cannot be found verbatim is rejected downstream,
  so never restate.
- ` + "`evidence.chunk_id`" + ` and ` + "`source_chunk_ids`" + ` MUST identify the exact chunk the
  claim and quote came from. Never cross-attribute a quote to a different chunk.
- Keep each quote concise and under 240 characters.
- For tables, infoboxes and bullet lists, the quote MUST be the raw cell/row
  text exactly as it appears — keep its separators and order. Do NOT turn a
  table row like "Starring | Penn Badgley | Elizabeth Lail" into a sentence
  like "Starring Penn Badgley Elizabeth Lail"; that is a paraphrase and will
  be rejected.
- Preserve numbers, units, dates, names and qualifiers exactly.
- Distribute claims across all TARGET chunks; do not skip a chunk because you
  reached the cap — the cap is per chunk, not per batch.
- If a TARGET chunk contains no extractable assertion, emit no claim for it.
- Keep claims in the same language as the source.
Return JSON only, no commentary.`

// claimEntry is one (chunk id, text) pair in a claim-extraction batch.
type claimEntry struct {
	id   string
	text string
}

const claimProgressMilestones = 20

type claimProgressReporter struct {
	total      int
	step       int
	last       int
	nextTarget int
}

func newClaimProgressReporter(total int) *claimProgressReporter {
	step := 1
	if total > 0 {
		step = (total + claimProgressMilestones - 1) / claimProgressMilestones
	}
	return &claimProgressReporter{total: total, step: step, nextTarget: step}
}

func (r *claimProgressReporter) shouldReport(completed int) bool {
	if r == nil || completed <= 0 {
		return false
	}
	if r.total > 0 && completed >= r.total {
		if r.last == r.total {
			return false
		}
		r.last = r.total
		return true
	}
	if r.last == 0 {
		r.last = completed
		return true
	}
	if completed >= r.nextTarget {
		r.last = completed
		r.nextTarget = (completed/r.step + 1) * r.step
		return true
	}
	return false
}

// renderClaimSource builds the user prompt body for one claim-extraction call.
// Every chunk in the batch is a TARGET, so the model harvests claims for all of
// them in one call. Each chunk carries its own id, which both pins the claim
// attribution and lets the validation gate check the quote against the right
// text.
func renderClaimSource(targets []claimEntry) string {
	var b strings.Builder
	b.WriteString("## Source Text\n")
	for _, t := range targets {
		fmt.Fprintf(&b, "[CHUNK_ID: %s (TARGET)]\n%s\n[END_CHUNK]\n", t.id, t.text)
	}
	b.WriteString("\n## Output (JSON only):")
	return b.String()
}

// Claim is one extracted claim with the verbatim evidence that backs it.
type Claim struct {
	Name           string        `json:"name"`
	Description    string        `json:"description"`
	Type           string        `json:"type"`
	SourceChunkIDs []string      `json:"source_chunk_ids"`
	Evidence       []EvidenceRef `json:"evidence,omitempty"`
}

// EvidenceRef is a verbatim quote plus where it was located. Offsets are only
// known after validation, so a claim parsed from the model carries a zero span
// until ValidateClaims resolves it against the source text.
type EvidenceRef struct {
	Quote   string `json:"quote"`
	ChunkID string `json:"chunk_id"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
}

// ExtractClaimsForChunks extracts claim/evidence pairs for the layer-0 chunks
// about to be clustered.
//
// It returns claims keyed by the chunk they came from, so the tree builder can
// look up a cluster's claims by its member chunk ids and summarise from those
// instead of from truncated raw text (see buildClusterContent vs
// buildClaimContent).
//
// Chunks are packed into batches of claimBatchSize and each batch is harvested
// by one LLM call. Every chunk in
// a batch is a TARGET and the model reports which chunk each claim came from
// through source_chunk_ids; the validation gate then checks each quote against
// that chunk's text.
//
// The calls are independent, so the batches are submitted to the shared
// knowledge-compilation pool. This keeps Tree's LLM fan-out bounded together
// with the other compiler variants instead of maintaining a second,
// document-local semaphore.
//
// claimPrompt is the template-declared extraction contract (supplied via
// tree.yaml's raptor section); an empty value falls back to the built-in
// claimExtractionPrompt.
//
// Extraction is best-effort: a failing batch is skipped and simply contributes
// no claims, which makes the tree fall back to raw text for it. A missing LLM
// client disables extraction entirely.
func ExtractClaimsForChunks(ctx context.Context, deps common.Deps, llmID string, chunks []common.Chunk, mode EvidenceGateMode, claimPrompt string) map[string][]Claim {
	if deps.Chat == nil || len(chunks) == 0 {
		return nil
	}

	prompt := strings.TrimSpace(claimPrompt)
	if prompt == "" {
		prompt = claimExtractionPrompt
	}

	var entries []claimEntry
	for _, c := range chunks {
		if c.ID == "" || strings.TrimSpace(c.Text) == "" {
			continue
		}
		entries = append(entries, claimEntry{id: c.ID, text: c.Text})
	}
	if len(entries) == 0 {
		return nil
	}

	batches := packClaimBatches(entries)
	total := len(entries)

	// Announce the fan-out shape before the first LLM call: the batches take
	// model latency, so without this line the log would sit silent on
	// "building tree" for tens of seconds.
	runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf("tree-template: claim extraction start: %d chunk(s) -> %d batch(es)", total, len(batches)))

	results := make([]map[string][]Claim, len(batches))
	jobs := make([]func() error, 0, len(batches))
	var (
		// mu serialises the progress callback, which is supplied by the caller
		// and is not required to be goroutine-safe.
		mu        sync.Mutex
		completed int
		reporter  = newClaimProgressReporter(total)
	)
	for i := range batches {
		i := i
		jobs = append(jobs, func() error {
			batch := batches[i]
			results[i] = extractClaimsForBatch(ctx, deps, llmID, prompt, batch, mode)

			mu.Lock()
			// Report progress *after* the batch completes, counting the chunks
			// the user-visible unit covers; the counter advances only for finished
			// batches, and since workers finish out of order the figure jumps by
			// batch size.
			completed += len(batch)
			deps.Progress.Sub(1, 5).WithPhase("chunk:claim").ReportPosition(ctx, uint32(completed), uint32(total))
			if reporter.shouldReport(completed) {
				runtime.ReportProgressMessage(ctx, "Compiler", fmt.Sprintf("tree-template: extracting claims for chunk %d/%d", completed, total))
			}
			mu.Unlock()
			return nil
		})
	}
	if err := runBatches(ctx, jobs); err != nil {
		return nil
	}

	claimsByChunk := make(map[string][]Claim)
	for _, batchClaims := range results {
		for id, claims := range batchClaims {
			claimsByChunk[id] = append(claimsByChunk[id], claims...)
		}
	}
	if len(claimsByChunk) == 0 {
		return nil
	}
	return claimsByChunk
}

// extractClaimsForBatch runs one claim-extraction call for a batch of chunks and
// returns the surviving claims keyed by the chunk they came from.
//
// It is safe for concurrent use: all state is local, and the caller owns the map
// the results are merged into. A batch that fails after its retries, yields no
// parseable items, or yields nothing attributable contributes no claims, which
// makes the tree fall back to raw text for it.
func extractClaimsForBatch(ctx context.Context, deps common.Deps, llmID, claimPrompt string, batch []claimEntry, mode EvidenceGateMode) map[string][]Claim {
	batchIDs := make(map[string]bool, len(batch))
	textByID := make(map[string]string, len(batch))
	for _, t := range batch {
		batchIDs[t.id] = true
		textByID[t.id] = t.text
	}

	req := common.ChatRequest{
		LLMID:           llmID,
		SystemPrompt:    claimPrompt,
		UserPrompt:      renderClaimSource(batch),
		JSONMode:        true,
		DisableThinking: true,
	}
	raw, err := common.GenJSON(ctx, deps.Chat, req)
	if err != nil {
		rfcommon.Warn("tree: claim extraction skipped for batch", zap.String("batch", claimBatchLabel(batch)), zap.Error(err))
		return nil
	}

	items, err := parseClaimItemsMap(raw)
	if err != nil {
		rfcommon.Warn("tree: claim extraction skipped for batch", zap.String("batch", claimBatchLabel(batch)), zap.Error(err))
		return nil
	}
	if len(items) == 0 {
		return nil
	}

	claims := make([]Claim, 0, len(items))
	for _, it := range items {
		it.Type = "claim"
		// Keep only ids that are actually in this batch: a hallucinated id
		// points at text the model never saw, so its quote could never be
		// validated. Missing attribution is recovered from the verified
		// evidence below rather than guessed here.
		src := make([]string, 0, len(it.SourceChunkIDs))
		for _, id := range it.SourceChunkIDs {
			if batchIDs[id] {
				src = append(src, id)
			}
		}
		it.SourceChunkIDs = src
		if strings.TrimSpace(it.Description) == "" {
			it.Description = it.Name
		}
		claims = append(claims, it)
	}

	emitted := 0
	for _, c := range claims {
		if len(c.Evidence) > 0 {
			emitted++
		}
	}
	// Validate only against this batch's text: a gate that could scan the whole
	// document would let a quote match an unrelated chunk that merely happens to
	// contain the same sentence, and would then attribute the claim to it.
	claims, verified, rejected := ValidateClaims(claims, textByID, mode)
	rfcommon.Info("tree: claim extraction",
		zap.String("batch", claimBatchLabel(batch)), zap.Int("chunks", len(batch)), zap.Int("claims", len(claims)),
		zap.Int("emitted_evidence", emitted), zap.Int("verified", verified), zap.Int("rejected", rejected))

	// Recover attribution from the evidence that survived the gate: the chunk a
	// quote was located in IS where the claim came from. A claim that neither the
	// model nor its evidence can place is dropped — filing it under an arbitrary
	// chunk would cite text it never came from.
	out := make(map[string][]Claim)
	for _, c := range claims {
		id := ""
		if len(c.SourceChunkIDs) > 0 {
			id = c.SourceChunkIDs[0]
		} else {
			for _, e := range c.Evidence {
				if batchIDs[e.ChunkID] {
					id = e.ChunkID
					break
				}
			}
		}
		if id == "" {
			rfcommon.Warn("tree: dropped claim with no attributable source", zap.String("claim", c.Name))
			continue
		}
		c.SourceChunkIDs = []string{id}
		out[id] = append(out[id], c)
	}
	return out
}

// packClaimBatches groups chunks into fixed-size batches.
func packClaimBatches(entries []claimEntry) [][]claimEntry {
	bs := claimBatchSize
	if bs < 1 {
		bs = 1
	}
	out := make([][]claimEntry, 0, (len(entries)+bs-1)/bs)
	for i := 0; i < len(entries); i += bs {
		end := i + bs
		if end > len(entries) {
			end = len(entries)
		}
		out = append(out, entries[i:end])
	}
	return out
}

// claimBatchLabel renders a batch's chunk ids for logs.
func claimBatchLabel(batch []claimEntry) string {
	ids := make([]string, 0, len(batch))
	for _, t := range batch {
		ids = append(ids, t.id)
	}
	return strings.Join(ids, ",")
}

// parseClaimItems tolerates the model wrapping JSON in prose or fences.
func parseClaimItems(raw string) []Claim {
	s, err := common.RepairJSONText(raw)
	if err != nil {
		return nil
	}

	var payload map[string]any
	if err := json.Unmarshal([]byte(s), &payload); err != nil {
		return nil
	}
	items, err := parseClaimItemsMap(payload)
	if err != nil {
		return nil
	}
	return items
}

func parseClaimItemsMap(raw map[string]any) ([]Claim, error) {
	itemsRaw, ok := raw["items"]
	if !ok {
		return nil, fmt.Errorf(`claim response is missing "items"`)
	}
	b, err := json.Marshal(itemsRaw)
	if err != nil {
		return nil, fmt.Errorf("claim items cannot be encoded: %w", err)
	}
	var items []Claim
	if err := json.Unmarshal(b, &items); err != nil {
		return nil, fmt.Errorf("claim items are invalid: %w", err)
	}
	filtered := make([]Claim, 0, len(items))
	for _, it := range items {
		if strings.TrimSpace(it.Name) == "" {
			continue
		}
		filtered = append(filtered, it)
	}
	return filtered, nil
}

// ValidateClaims locates every quote in the chunk it cites and drops the ones
// that cannot be found. mode decides what happens to a claim left with no
// verified evidence: soft keeps it with the evidence removed (discarding the
// claim too would silently lose facts, which hurts enumeration-style
// questions), hard drops the claim.
//
// Returns the surviving claims plus (verified, rejected) counts for the gate
// log.
func ValidateClaims(claims []Claim, textByID map[string]string, mode EvidenceGateMode) ([]Claim, int, int) {
	verified, rejected := 0, 0
	if mode != EvidenceGateSoft && mode != EvidenceGateHard {
		mode = evidenceGateDefault
	}
	if len(textByID) == 0 {
		return claims, verified, rejected
	}
	survivors := make([]Claim, 0, len(claims))
	for i := range claims {
		c := &claims[i]
		if len(c.Evidence) == 0 {
			survivors = append(survivors, *c)
			continue
		}
		kept := make([]EvidenceRef, 0, len(c.Evidence))
		for _, e := range c.Evidence {
			if strings.TrimSpace(e.Quote) == "" {
				continue
			}
			// Prefer the cited chunk; fall back to scanning the batch when the
			// model cited nothing (or something outside it).
			candidates := []string{e.ChunkID}
			if textByID[e.ChunkID] == "" {
				candidates = make([]string, 0, len(textByID))
				for id := range textByID {
					candidates = append(candidates, id)
				}
				// Map iteration order is random, so sort: with two chunks
				// holding the same sentence the gate must pick the same one on
				// every run, otherwise a recompile repoints the quote.
				sort.Strings(candidates)
			}
			for _, id := range candidates {
				start, end, ok := LocateEvidence(e.Quote, textByID[id])
				if !ok {
					continue
				}
				kept = append(kept, EvidenceRef{Quote: e.Quote, ChunkID: id, Start: start, End: end})
				break
			}
		}
		if len(kept) > 0 {
			verified += len(kept)
			c.Evidence = kept
			survivors = append(survivors, *c)
			continue
		}
		rejected++
		c.Evidence = nil
		if mode == EvidenceGateSoft {
			survivors = append(survivors, *c)
		}
	}
	return survivors, verified, rejected
}

// LocateEvidence finds quote in text using whitespace-normalized matching,
// returning offsets against the ORIGINAL text so the span can be sliced back
// out. Normalizing tolerates the reflowing a model introduces when it copies a
// sentence across a line break.
func LocateEvidence(quote, text string) (int, int, bool) {
	if quote == "" || text == "" {
		return 0, 0, false
	}
	nText, idxMap := normalizeForMatch(text)
	nQuote, _ := normalizeForMatch(quote)
	if nQuote == "" {
		return 0, 0, false
	}
	pos := strings.Index(nText, nQuote)
	if pos < 0 {
		return 0, 0, false
	}
	endNorm := pos + len(nQuote) - 1
	if endNorm >= len(idxMap) {
		return 0, 0, false
	}
	// End is the original offset just past the match: the offset of the next
	// normalized byte, or the text length when the match runs to the end.
	// Adding 1 to the last matched byte instead would cut a multi-byte rune in
	// half whenever the match ends inside one.
	end := len(text)
	if endNorm+1 < len(idxMap) {
		end = idxMap[endNorm+1]
	}
	return idxMap[pos], end, true
}

// normalizeForMatch collapses whitespace runs, returning the normalized text
// and a byte-aligned map: idxMap[j] is the offset in the original text of byte
// j of the normalized text.
//
// The map is indexed with byte offsets, because that is what strings.Index
// returns. Recording one entry per rune misaligned every lookup as soon as the
// text held a multi-byte rune, so CJK quotes resolved to the wrong span — or
// failed to match at all.
func normalizeForMatch(text string) (string, []int) {
	var b strings.Builder
	b.Grow(len(text))
	idxMap := make([]int, 0, len(text))
	prevSpace := false
	for i := 0; i < len(text); {
		c := text[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			if !prevSpace {
				b.WriteByte(' ')
				idxMap = append(idxMap, i)
			}
			prevSpace = true
			i++
			continue
		}
		// Copy the rune byte for byte and record one entry per byte, so idxMap
		// stays byte-aligned with the normalized string even for multi-byte
		// runes (CJK, emoji, accented characters).
		_, size := utf8.DecodeRuneInString(text[i:])
		if size <= 0 {
			size = 1
		}
		for k := 0; k < size; k++ {
			b.WriteByte(text[i+k])
			idxMap = append(idxMap, i+k)
		}
		i += size
		prevSpace = false
	}
	return b.String(), idxMap
}

// ClaimDigest renders one chunk's claims for embedding as the chunk's claim-view
// clustering vector. Each claim may carry the verbatim quote that backs it
// (claims without evidence are rendered by name alone), so the embedding sees
// the facts AND their grounding.
func ClaimDigest(claims []Claim) string {
	var lines []string
	for _, c := range claims {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		if len(c.Evidence) > 0 && strings.TrimSpace(c.Evidence[0].Quote) != "" {
			lines = append(lines, fmt.Sprintf("- %s\n  Evidence: \"%s\"", name, c.Evidence[0].Quote))
		} else {
			lines = append(lines, "- "+name)
		}
	}
	return strings.Join(lines, "\n")
}

// BuildClaimContent renders a cluster's member claims as the summary input.
//
// Each claim is rendered with the verbatim quote that backs it, so the
// abstraction above sees the facts AND their grounding rather than a reflowed
// paraphrase. Chunks without claims contribute their own text, so a cluster is
// never left empty just because extraction produced nothing.
func BuildClaimContent(texts []string, chunkIDs []string, pointIdxs []int, claimsByChunk map[string][]Claim) string {
	if len(claimsByChunk) == 0 {
		return ""
	}
	var parts []string
	for _, idx := range pointIdxs {
		if idx < 0 || idx >= len(chunkIDs) {
			continue
		}
		var rendered string
		if claims, ok := claimsByChunk[chunkIDs[idx]]; ok && len(claims) > 0 {
			var lines []string
			for _, c := range claims {
				name := strings.TrimSpace(c.Name)
				if name == "" {
					continue
				}
				if len(c.Evidence) > 0 && strings.TrimSpace(c.Evidence[0].Quote) != "" {
					// Plain quotes, not %q: Go's %q escapes embedded quotes and
					// non-printables, which the template-declared formatter does not
					// — the two variants would feed the abstraction layer
					// different text for the same claim.
					lines = append(lines, fmt.Sprintf("- %s\n  Evidence: \"%s\"", name, c.Evidence[0].Quote))
				} else {
					lines = append(lines, "- "+name)
				}
			}
			rendered = strings.Join(lines, "\n")
		}
		if rendered == "" {
			if idx < len(texts) {
				rendered = texts[idx]
			}
		}
		if rendered != "" {
			parts = append(parts, rendered)
		}
	}
	return strings.Join(parts, "\n")
}
