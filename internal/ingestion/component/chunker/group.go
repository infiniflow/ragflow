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

// Package chunker implements the GroupTitleChunker variant: aggregates adjacent
// SCOPE (honest) for group.go:
//
//   - Implements the GroupTitleChunker variant: aggregates adjacent
//     text records into chunks that span multiple body records while
//     staying inside one heading section.
//
//     Heading detection stays sequential; grouping work is local to
//     one invocation.
//
//   - MIRRORS `_build_section_ids` + `GroupTitleChunker.build_chunks`
//     consecutive records with the same (target_level-derived) sec_id
//     are merged up to MIN_GROUP_TOKENS / MAX_GROUP_TOKENS, then
//     emitted as one chunk per group.
//
//   - No PDF-position merge is performed (mirrors TokenChunker SCOPE
//     notes — those land with the deepdoc/parser port).
package chunker

import (
	"context"
	"encoding/json"
	"fmt"

	"sort"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/ingestion/component/globals"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/tokenizer"
)

// minGroupTokens is the minimum chunk size below which a chunk may absorb the
// next record even across a section change. The merge ceiling is not a constant
// here: the configured chunk_token_cap sets the ceiling, and a non-positive
// value means no ceiling.
const minGroupTokens = 32

// manualMergeCeiling is the grouping ceiling ManualChunker keeps: the value the
// shared body used before the ceiling became the configured chunk_token_cap.
// ManualChunker has no cap configuration of its own (it strips the field), so it
// keeps this fixed value instead of inheriting the schema default.
const manualMergeCeiling = 1024

// resolveTargetLevel picks the n-th smallest heading level from the
// per-line `levels` vector (n = hierarchy).
func resolveTargetLevel(levels []int, hierarchy int) int {
	tiers := make([]int, 0, len(levels))
	seen := make(map[int]bool)
	for _, l := range levels {
		if l > 0 && l < bodyLevel && !seen[l] {
			seen[l] = true
			tiers = append(tiers, l)
		}
	}
	if len(tiers) == 0 {
		return 0
	}
	// ascending
	for i := 1; i < len(tiers); i++ {
		for j := i; j > 0 && tiers[j-1] > tiers[j]; j-- {
			tiers[j-1], tiers[j] = tiers[j], tiers[j-1]
		}
	}
	if hierarchy < 1 {
		hierarchy = 1
	}
	if hierarchy > len(tiers) {
		hierarchy = len(tiers)
	}
	return tiers[hierarchy-1]
}

// _buildSectionIDs computes, for each input level, the section id
// (`sid`) under which that record falls. Each heading encounter
// increments sid by 1; body lines share the active sid.
func buildSectionIDs(levels []int, targetLevel int) []int {
	secIDs := make([]int, len(levels))
	sid := 0
	for i, lvl := range levels {
		if i > 0 && targetLevel > 0 && lvl <= targetLevel {
			sid++
		}
		secIDs[i] = sid
	}
	return secIDs
}

// invokeGroup runs the GroupTitleChunker strategy against the
// supplied inputs. It extracts the line records and defers to the
// shared chunkFromRecords pipeline (which ManualChunker also uses,
// after a physical-position resort).
func invokeGroup(parentCtx context.Context, db *gorm.DB, inputs map[string]any, p *titleChunkerParam) (map[string]any, error) {
	upstream, err := decodeChunkerFromUpstream(inputs)
	if err != nil {
		return inputErrorOutput(err), nil
	}
	records := p.titleRecords(parentCtx, upstream, false)
	common.Debug("chunker stage",
		zap.String("component", "Chunker"),
		zap.String("variant", "group"),
		zap.Int("records", len(records)),
	)
	if len(records) == 0 {
		return emptyOutputs(), nil
	}
	return chunkFromRecords(parentCtx, db, upstream, p, records, p.ChunkTokenCap)
}

func (p *titleChunkerParam) titleRecords(ctx context.Context, up schema.ChunkerFromUpstream, manual bool) []lineRecord {
	window := p.ImageContextSize
	if p.prepareBody(ctx, &up) {
		window = 0
	}
	records := extractLineRecords(up)
	if manual && hasPdfPositions(records) {
		sortRecordsByPosition(records)
	}
	attachTitleMediaContext(records, p.TableContextSize, window)
	return records
}

// chunkFromRecords runs the shared GroupTitle / Manual grouping pipeline over
// an already-extracted record list: resolve heading levels, split into
// sections, merge adjacent text records, build chunks, enforce the token cap
// (title family only), and perform on-demand PDF cropping. GroupTitleChunker
// feeds records in input order; ManualChunker feeds them after a (page, top,
// left) resort. Sharing this body keeps both strategies byte-identical for
// coordinate-free input as long as no built chunk exceeds the token cap
// (TestManualChunker_NoPositionsEqualsGroupChunker); once one does, only
// GroupTitleChunker re-splits it (ManualChunker is exempt).
//
// tokenCap is the title-family token ceiling (chunk_token_cap). ManualChunker
// must stay exempt from this cap, so it passes 0; GroupTitleChunker passes
// p.ChunkTokenCap. The cap is applied right after build_chunks and BEFORE the
// on-demand crop, mirroring invoke() order (build -> cap -> set_chunks)
func chunkFromRecords(parentCtx context.Context, db *gorm.DB, upstream schema.ChunkerFromUpstream, p *titleChunkerParam, records []lineRecord, tokenCap int) (map[string]any, error) {

	ctx := newLevelContext(records, outlineFromUpstream(upstream), p)
	levels := ctx.Levels()
	// Count heading level distribution for debugging.
	headingCounts := make(map[int]int)
	for _, lvl := range levels {
		if lvl < bodyLevel {
			headingCounts[lvl]++
		}
	}
	bodyCount := len(levels)
	for _, c := range headingCounts {
		bodyCount -= c
	}
	common.Debug("chunker stage",
		zap.String("component", "Chunker"),
		zap.String("variant", "group"),
		zap.Int("records", len(records)),
		zap.Int("body_level", bodyCount),
		zap.Any("heading_levels", headingCounts),
	)

	// Mirror group_chunker._resolve_group_target_level: when
	// `hierarchy` is unset the target level is `most_level` directly
	// (NOT resolve_target_level — that would re-rank the distinct
	// heading levels and pick the wrong depth when the heading levels
	// are not contiguous from 1). When `hierarchy` is set, it defers to
	// resolve_target_level.
	targetLevel := resolveGroupTargetLevel(levels, p, ctx.mostLevel)
	secIDs := buildSectionIDs(levels, targetLevel)

	groups := groupRecords(records, levels, secIDs, p)
	common.Debug("chunker stage",
		zap.String("component", "Chunker"),
		zap.String("variant", "group"),
		zap.Int("groups", len(groups)),
	)
	docID := globals.GlobalOrInput(parentCtx, nil, "doc_id", upstream.DocID)
	chunks, _ := buildChunksFromRecordGroups(groups, nil, p, false, docID)
	// Enforce the title-family token ceiling (chunk_token_cap) right after
	// build_chunks and BEFORE the on-demand crop, mirroring
	// invoke() order (build -> cap -> set_chunks). ManualChunker passes
	// tokenCap=0, so this is a no-op there.
	if tokenCap > 0 {
		chunks = enforceTitleTokenCap(chunks, nil, tokenCap)
	}
	common.Debug("chunker stage",
		zap.String("component", "Chunker"),
		zap.String("variant", "group"),
		zap.Int("chunks", len(chunks)),
		zap.Bool("plain_text", false),
	)

	chunks = cropTitlePreviews(parentCtx, db, upstream, chunks, "chunker")

	if len(chunks) == 0 {
		return emptyOutputs(), nil
	}
	out := map[string]any{
		"chunks": chunks,
	}
	return out, nil
}

type sectionGrouper struct {
	p                *titleChunkerParam
	records          []lineRecord
	levels           []int
	secIDs           []int
	recordGroups     [][]lineRecord
	currentGroup     []lineRecord
	deferredHeadings []lineRecord
	carriedRecs      []lineRecord
	carriedLevels    []int
	rootHeadingBound int
	tkCnt            int
	lastSID          int
	currentHeading   bool
	currentDeepest   int
	deferredDeepest  int
	interruptedMedia bool
	interruptedSID   int
}

// groupRecords merges adjacent text records while staying inside the same
// logical section (matching lastSID) and token-budget constraints.
//
// When a non-text media record (table/image) interrupts a section:
//   - If the buffered pre-media group holds only headings and the same section
//     continues with non-closing text after the media run, those headings are
//     deferred onto the post-media continuation instead of emitting an empty
//     heading-only stub chunk (unless root_chunk_as_heading needs the leading
//     group to stay as the root chunk).
//   - If the pre-media group already holds body text, it is emitted as usual
//     and the still-open ancestor headings (tracked via pushOpenHeading without
//     source positions, excluding headings already supplied by the root chunk
//     and bounded by ChunkTokenCap) are carried onto the post-media
//     continuation of the same section so text after a table or figure keeps
//     its governing headings.
func groupRecords(records []lineRecord, levels []int, secIDs []int, p *titleChunkerParam) [][]lineRecord {
	if len(records) == 0 {
		return nil
	}
	g := sectionGrouper{
		p:              p,
		records:        records,
		levels:         levels,
		secIDs:         secIDs,
		lastSID:        -2,
		interruptedSID: -2,
	}
	for i, rec := range records {
		if !rec.isText() {
			g.handleMedia(i, rec)
			continue
		}
		g.handleText(i, rec)
	}
	g.flushDeferred()
	g.emit(g.currentGroup)
	return g.recordGroups
}

func (g *sectionGrouper) levelAt(i int) int {
	if i < len(g.levels) {
		return g.levels[i]
	}
	return bodyLevel
}

func (g *sectionGrouper) emit(grp []lineRecord) {
	if len(grp) == 0 {
		return
	}
	isRoot := len(g.recordGroups) == 0
	g.recordGroups = append(g.recordGroups, append([]lineRecord(nil), grp...))
	if isRoot && g.p.RootChunkAsHeading {
		g.rootHeadingBound = len(g.carriedRecs)
	}
}

func (g *sectionGrouper) flushDeferred() {
	if len(g.deferredHeadings) == 0 {
		return
	}
	g.emit(g.deferredHeadings)
	g.deferredHeadings = g.deferredHeadings[:0]
	g.deferredDeepest = 0
}

func (g *sectionGrouper) shouldDeferHeadings(mediaIdx int) bool {
	if !g.currentHeading || (g.p.RootChunkAsHeading && len(g.recordGroups) == 0) {
		return false
	}
	if g.tkCnt >= minGroupTokens && g.p.ChunkTokenCap > 0 && g.tkCnt >= g.p.ChunkTokenCap {
		return false
	}
	return hasFollowingSameSectionContinuation(
		g.records, g.levels, g.secIDs, mediaIdx, g.lastSID, g.currentDeepest, g.currentGroup[0],
	)
}

func (g *sectionGrouper) handleMedia(i int, rec lineRecord) {
	if len(g.currentGroup) > 0 {
		if g.shouldDeferHeadings(i) {
			g.deferredHeadings = append(g.deferredHeadings, g.currentGroup...)
			if g.currentDeepest > g.deferredDeepest {
				g.deferredDeepest = g.currentDeepest
			}
		} else {
			g.emit(g.currentGroup)
		}
		g.interruptedMedia = true
		g.interruptedSID = g.lastSID
	}
	g.recordGroups = append(g.recordGroups, []lineRecord{rec})
	g.currentGroup = g.currentGroup[:0]
	g.tkCnt = 0
	g.lastSID = -2
	g.currentHeading = false
	g.currentDeepest = 0
}

func (g *sectionGrouper) restoreAfterMedia(rec lineRecord, secID, lvl int) {
	if len(g.currentGroup) > 0 || !g.interruptedMedia {
		return
	}
	sameSection := secID == g.interruptedSID
	g.interruptedMedia = false
	g.interruptedSID = -2
	if !sameSection {
		g.flushDeferred()
		return
	}
	if len(g.deferredHeadings) > 0 && sameSheetMeta(rec, g.deferredHeadings[0]) {
		g.currentGroup = append(g.currentGroup, g.deferredHeadings...)
		for _, h := range g.deferredHeadings {
			g.tkCnt += tokenizer.NumTokensFromString(trim(h.text))
		}
		g.currentHeading = true
		g.currentDeepest = g.deferredDeepest
		g.deferredHeadings = g.deferredHeadings[:0]
		g.deferredDeepest = 0
		g.lastSID = secID
		return
	}
	g.flushDeferred()
	if len(g.carriedRecs) == 0 {
		return
	}
	prefix, prefixTokens, prefixDeepest := selectCarriedHeadings(
		g.carriedRecs, g.carriedLevels, g.rootHeadingBound, lvl, g.p.ChunkTokenCap, g.p.RootChunkAsHeading, rec,
	)
	if len(prefix) == 0 {
		return
	}
	g.currentGroup = append(g.currentGroup, prefix...)
	g.tkCnt = prefixTokens
	g.currentHeading = true
	g.currentDeepest = prefixDeepest
	g.lastSID = secID
}

// canMergeText checks group_chunker's section and token-cap rules.
// A non-positive ChunkTokenCap disables the ceiling instead of falling back to a default.
func (g *sectionGrouper) canMergeText(secID int) bool {
	if len(g.currentGroup) == 0 || !g.currentGroup[0].isText() {
		return false
	}
	if g.tkCnt < minGroupTokens {
		return true
	}
	mergeCeilingOK := g.p.ChunkTokenCap <= 0 || g.tkCnt < g.p.ChunkTokenCap
	return mergeCeilingOK && secID == g.lastSID
}

func (g *sectionGrouper) handleText(i int, rec lineRecord) {
	text := trim(rec.text)
	if text == "" {
		return
	}
	secID := g.secIDs[i]
	lvl := g.levelAt(i)
	g.restoreAfterMedia(rec, secID, lvl)

	tokenCount := tokenizer.NumTokensFromString(text)
	isHeading := lvl > 0 && lvl < bodyLevel
	if g.canMergeText(secID) {
		g.currentGroup = append(g.currentGroup, rec)
		g.tkCnt += tokenCount
		if !isHeading {
			g.currentHeading = false
		} else if lvl > g.currentDeepest {
			g.currentDeepest = lvl
		}
	} else {
		g.emit(g.currentGroup)
		g.currentGroup = []lineRecord{rec}
		g.tkCnt = tokenCount
		g.currentHeading = isHeading
		g.currentDeepest = 0
		if isHeading {
			g.currentDeepest = lvl
		}
	}
	if isHeading {
		g.carriedRecs, g.carriedLevels = pushOpenHeading(g.carriedRecs, g.carriedLevels, rec, lvl)
		if g.rootHeadingBound > len(g.carriedRecs)-1 {
			g.rootHeadingBound = len(g.carriedRecs) - 1
		}
	}
	g.lastSID = secID
}

// sameSheetMeta reports whether two records share the same spreadsheet sheet
// identity, so heading deferral/carry never mixes sheet metadata across sheets.
func sameSheetMeta(a, b lineRecord) bool {
	if a.sheet != b.sheet {
		return false
	}
	if a.sheetIndex == nil && b.sheetIndex == nil {
		return true
	}
	if a.sheetIndex == nil || b.sheetIndex == nil {
		return false
	}
	return *a.sheetIndex == *b.sheetIndex
}

// selectCarriedHeadings picks the open ancestor headings strictly above lvl
// within the same sheet, skipping entries already supplied by
// root_chunk_as_heading and trimming shallowest ancestors when the copied
// prefix would meet or exceed tokenCap (so copied context never forces a
// standalone heading-only chunk).
func selectCarriedHeadings(recs []lineRecord, levels []int, rootBound, lvl, tokenCap int, skipRoot bool, target lineRecord) ([]lineRecord, int, int) {
	startIdx := 0
	if skipRoot && rootBound > startIdx {
		startIdx = rootBound
	}
	var out []lineRecord
	var tokens []int
	total := 0
	deepest := 0
	for i := startIdx; i < len(recs); i++ {
		if levels[i] >= lvl {
			break
		}
		if !sameSheetMeta(recs[i], target) {
			continue
		}
		tok := tokenizer.NumTokensFromString(trim(recs[i].text))
		out = append(out, recs[i])
		tokens = append(tokens, tok)
		total += tok
		if levels[i] > deepest {
			deepest = levels[i]
		}
	}
	trimStart := 0
	for tokenCap > 0 && trimStart < len(out) && total >= tokenCap {
		total -= tokens[trimStart]
		trimStart++
	}
	if trimStart >= len(out) {
		return nil, 0, 0
	}
	return out[trimStart:], total, deepest
}

// hasFollowingSameSectionContinuation reports whether the first non-empty text
// record after a media run stays in the same section and sheet without closing
// the deepest heading currently buffered before the media.
func hasFollowingSameSectionContinuation(records []lineRecord, levels []int, secIDs []int, mediaIdx, sectionID, deepestHeading int, sheetRef lineRecord) bool {
	for j := mediaIdx + 1; j < len(records); j++ {
		if !records[j].isText() {
			continue
		}
		if trim(records[j].text) == "" {
			continue
		}
		if secIDs[j] != sectionID || !sameSheetMeta(records[j], sheetRef) {
			return false
		}
		nextLvl := bodyLevel
		if j < len(levels) {
			nextLvl = levels[j]
		}
		return nextLvl > deepestHeading
	}
	return false
}

// joinGroupText mirrors `"".join(record["text"] + "\n" for
// record in records)` — every record's text followed by a newline
// (including the last), matching the text join exactly
func joinGroupText(g []lineRecord, seen map[int]bool) (string, []schema.ChunkFigure) {
	var figures []schema.ChunkFigure
	var sb strings.Builder
	cursor, offset := 0, 0
	for _, r := range g {
		if len(r.figures) > 0 {
			offset += visibleLength(sb.String()[cursor:])
			cursor = sb.Len()
			for _, f := range r.figures {
				if !seen[f.Index] {
					seen[f.Index] = true
					f.Offset += offset
					figures = append(figures, f)
				}
			}
		}
		sb.WriteString(r.text)
		sb.WriteByte('\n')
	}
	return sb.String(), figures
}

// "text"-only payload branch (markdown, text, or html). Plain payloads
// emit only "text"; structured payloads (chunks/json) also carry
// doc_type_kwd and img_id.

// buildChunksFromRecordGroups assembles the final chunks from each record
// group (minus the deepdoc-only remove_tag / merge_pdf_positions steps):
//   - plain payloads: {"text": joined}
//   - structured payloads: text plus doc_type_kwd / img_id from the
//     group's leading record.
//
// root_chunk_as_heading is applied here, exactly as does (post
// materialisation): the root chunk's text is prepended to every
// following chunk and the root chunk is dropped.
//
// prefixes is optional and, when non-nil, is aligned 1:1 with groups:
// prefixes[i] is the ancestor heading chain group i starts with (the
// hierarchy strategy sets it; group/manual pass nil). The returned prefixes
// stay aligned with the returned chunks after empty groups are dropped and
// root_chunk_as_heading is applied, so the token-cap pass can re-prepend a
// chunk's chain to every piece it splits off.
// docID scopes contextual captionless media identities to their source document.
func buildChunksFromRecordGroups(groups [][]lineRecord, prefixes []string, p *titleChunkerParam, plain bool, docID string) ([]map[string]any, []string) {
	chunks := make([]map[string]any, 0, len(groups))
	var mediaIdentities []string
	if p.TableContextSize > 0 || p.ImageContextSize > 0 {
		mediaIdentities = make([]string, 0, len(groups))
	}
	var outPrefixes []string
	if prefixes != nil {
		outPrefixes = make([]string, 0, len(groups))
	}
	seen := map[int]bool{}
	for i, g := range groups {
		if len(g) == 0 {
			continue
		}
		// Strip parser-emitted position tags (`@@...##`) from the joined text
		// (diff 1.6 / 2.8), mirroring `RAGFlowPdfParser.remove_tag("".join(...))`.
		// A non-text group is a single atomic record (table/image): its text is
		// taken verbatim — it emits records[0]["text"] unchanged instead of the
		// group join, which would append a trailing newline.
		first := g[0]
		joined, figures := joinGroupText(g, seen)
		chunkText := removeTag(joined)
		if !first.isText() {
			chunkText = removeTag(first.text)
		}
		chunk := map[string]any{"text": chunkText}
		// A generated preview belongs to the region. Its pixels do not
		// determine the identity of the source item.
		sourceRef := first.mediaRef
		if string(first.extra["media_preview"]) == "true" {
			chunk["media_preview"] = true
			sourceRef = nil
		}
		mediaIdentity := ""
		if !first.isText() && (first.contextAbove != "" || first.contextBelow != "") {
			media := materializeMediaContext(schema.ChunkDoc{
				Text: chunkText, ContextAbove: first.contextAbove, ContextBelow: first.contextBelow,
			})
			chunk["text"] = media.Text
			chunk["tk_nums"] = intValue(media.TKNums)
			if chunkText == "" {
				imgID := ""
				if first.imgID != nil {
					imgID = *first.imgID
				}
				mediaIdentity = mediaTextIdentity(mediaChunkIdentity(first.image, imgID, sourceRef), true, mergePositionMatrix(first.pdfPositions, first.positions))
			}
		}
		if len(figures) > 0 {
			chunk[schema.ChunkFiguresKey] = shiftFigures(figures, visibleLength(first.contextAbove))
		}
		if first.preserveOrder {
			chunk["_preserve_order"] = true
		}
		if !plain {
			if first.docType != "" {
				chunk["doc_type_kwd"] = first.docType
			}
			if first.imgID != nil {
				chunk["img_id"] = *first.imgID
			}
			if first.image != "" {
				chunk["image"] = first.image
			}
			if omitted := first.extra["media_omitted"]; omitted != nil {
				chunk["media_omitted"] = omitted
			}
			if first.mediaRef != nil {
				chunk["media_ref"] = first.mediaRef
			}
			if first.sheet != "" {
				chunk["sheet"] = first.sheet
			}
			if first.sheetIndex != nil {
				// Numbers on the chunk wire are float64 (every other
				// chunker's maps pass through a JSON round trip);
				// indexdoc.isSpreadsheetChunk keys on presence, not type.
				chunk["sheet_index"] = float64(*first.sheetIndex)
			}
		}
		// Merge PDF coordinate matrices across the merged records
		// instead of keeping only the leading record's (diff 1.6).
		// Mirrors merge_pdf_positions
		var pdfSrc, posSrc []json.RawMessage
		for _, r := range g {
			if len(r.pdfPositions) > 0 {
				pdfSrc = append(pdfSrc, r.pdfPositions)
			}
			if len(r.positions) > 0 {
				posSrc = append(posSrc, r.positions)
			}
		}
		if m := mergePositionMatrix(pdfSrc...); m != nil {
			chunk["_pdf_positions"] = m
		}
		if m := mergePositionMatrix(posSrc...); m != nil {
			chunk["positions"] = m
		}
		if !plain && (first.docType == "image" || first.docType == "table") &&
			chunkText == "" && first.image == "" && first.imgID == nil {
			if positions := mergePositionMatrix(first.pdfPositions, first.positions); positions != nil {
				// Seed position-only media identity with coordinates so figures
				// sharing a root heading stay distinct. The heading text is folded
				// in below before cropping. These decoded JSON rows always marshal.
				identity, _ := json.Marshal(positions)
				chunk["id"] = common.ChunkID(docID, mediaChunkIDPrefix+first.docType+":"+string(identity))
			}
		}
		chunks = append(chunks, chunk)
		if mediaIdentities != nil {
			mediaIdentities = append(mediaIdentities, mediaIdentity)
		}
		if prefixes != nil {
			outPrefixes = append(outPrefixes, prefixes[i])
		}
	}
	if p.RootChunkAsHeading && len(chunks) > 1 {
		rootText := toString(chunks[0]["text"])
		for i := 1; i < len(chunks); i++ {
			figures, _ := chunks[i][schema.ChunkFiguresKey].([]schema.ChunkFigure)
			if len(figures) > 0 {
				figures = shiftFigures(figures, visibleLength(rootText)+1)
			}
			if i == 1 {
				if root, ok := chunks[0][schema.ChunkFiguresKey].([]schema.ChunkFigure); ok {
					figures = append(root, figures...)
				}
			}
			if len(figures) > 0 {
				chunks[i][schema.ChunkFiguresKey] = figures
			}
			chunks[i]["text"] = rootText + "\n" + toString(chunks[i]["text"])
			if _, contextual := chunks[i]["tk_nums"]; contextual {
				chunks[i]["tk_nums"] = tokenizeStr(toString(chunks[i]["text"]))
			}
			if id := toString(chunks[i]["id"]); id != "" {
				// Extractor caches key on id, so it must also identify the final text.
				chunks[i]["id"] = common.ChunkID(docID, mediaChunkIDPrefix+id+":"+toString(chunks[i]["text"]))
			}
			if prefixes != nil {
				outPrefixes[i] = rootText + "\n" + outPrefixes[i]
			}
		}
		chunks = chunks[1:]
		if mediaIdentities != nil {
			mediaIdentities = mediaIdentities[1:]
		}
		if prefixes != nil {
			outPrefixes = outPrefixes[1:]
		}
	}
	for i, identity := range mediaIdentities {
		if identity != "" {
			// Context can give two distinct captionless images identical
			// bodies. Keep their payload identity as well as the final body
			// in the key, before either crop or decorator upload can run.
			chunks[i]["id"] = common.ChunkID(docID, identity+"\x00"+toString(chunks[i]["text"]))
		}
	}
	return chunks, outPrefixes
}

func removeTag(text string) string {
	return schema.StripPositionTags(text)
}

// pdfPosRowLess orders two PDF coordinate 5-tuples [page,left,right,top,bottom]
// by (page, top, left) — i.e. by indices (0, 3, 1). It is the single shared
// (page, top, left) comparator used both when re-sorting chunker records
// (ManualChunker) and when de-duplicating/merging position matrices
// (mergePositionMatrix). Both rows must have length >= 5.
func pdfPosRowLess(a, b []float64) bool {
	if a[0] != b[0] {
		return a[0] < b[0]
	}
	if a[3] != b[3] {
		return a[3] < b[3]
	}
	return a[1] < b[1]
}

// mergePositionMatrix aggregates multiple PDF coordinate matrices into a
// single de-duplicated, sorted matrix. Rows are 5-tuples
// [page,left,right,top,bottom]; duplicates (by the first five columns)
// are dropped and rows are sorted by (page, top, left). Returns nil when
// no source carries any usable coordinates.
//
// The page cell may be a scalar (deepdoc's normalized form) or a list (the
// raw layout.SectionsToJSON form, also seen in external/historical payloads);
// both are preserved verbatim so the downstream PositionsFromMatrix can decode
// either. A source may also be a single flat 5-tuple rather than a list of
// rows (TCADP and some external producers emit that shape).
//
// Rows stay []any because a page cell may itself be a list; the generic shape
// is what ChunkDoc.ToMap emits for such a matrix, so one representation flows
// through the chunker and the index boundary.
func mergePositionMatrix(sources ...json.RawMessage) [][]any {
	return mergePositionRows(sources, nil)
}

func mergePositionRows(sources []json.RawMessage, accept func([]any) bool) [][]any {
	var out [][]any
	seen := make(map[string]bool)
	for _, src := range sources {
		rows, ok := decodePositionRows(src)
		if !ok {
			continue
		}
		for _, row := range rows {
			if len(row) < 5 || (accept != nil && !accept(row)) {
				continue
			}
			key := fmt.Sprint(row[:5])
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, row)
		}
	}
	if len(out) == 0 {
		return nil
	}
	sort.SliceStable(out, func(i, j int) bool {
		return positionRowLess(out[i], out[j])
	})
	return out
}

// decodePositionRows accepts the nested matrix form, a single flat 5-tuple,
// and a flat sequence of multiple 5-tuples (TCADP/external producers emit a
// flat array). JSON-decoded numbers are float64, and a page cell may itself
// be a list, so the rows stay []any rather than being coerced to [][]float64.
//
// A flat sequence whose length is a multiple of five is grouped by five so
// every tuple survives; a flat length that is not a multiple of five has
// ambiguous tuple boundaries and is preserved verbatim as one row so the
// first tuple still reaches cropping (sorting abstains via firstPositionRow).
func decodePositionRows(src json.RawMessage) ([][]any, bool) {
	if len(src) == 0 {
		return nil, false
	}
	var rows [][]any
	if err := json.Unmarshal(src, &rows); err == nil {
		return rows, true
	}
	var flat []any
	if err := json.Unmarshal(src, &flat); err != nil || len(flat) < 5 {
		return nil, false
	}
	if len(flat)%5 != 0 {
		return [][]any{flat}, true
	}
	grouped := make([][]any, 0, len(flat)/5)
	for i := 0; i < len(flat); i += 5 {
		grouped = append(grouped, flat[i:i+5])
	}
	return grouped, true
}

// positionRowLess orders rows by (first page, top, left), matching
// pdfPosRowLess for scalar page numbers while tolerating a list page cell.
func positionRowLess(a, b []any) bool {
	ap, bp := positionRowPage(a), positionRowPage(b)
	if ap != bp {
		return ap < bp
	}
	at, bt := positionRowFloat(a, 3), positionRowFloat(b, 3)
	if at != bt {
		return at < bt
	}
	return positionRowFloat(a, 1) < positionRowFloat(b, 1)
}

// positionRowPage decodes the page cell for ordering only; the original cell
// is kept in the emitted row. A list page uses its first entry.
func positionRowPage(row []any) float64 {
	if len(row) == 0 {
		return 0
	}
	switch v := row[0].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case []any:
		if len(v) == 0 {
			return 0
		}
		return positionRowPage([]any{v[0]})
	default:
		return 0
	}
}

func positionRowFloat(row []any, index int) float64 {
	if index >= len(row) {
		return 0
	}
	value, _ := positionRowNumber(row[index])
	return value
}

// positionRowNumber decodes one numeric matrix element. JSON-decoded numbers
// are float64; Go-constructed callers may use int/int64.
func positionRowNumber(raw any) (float64, bool) {
	switch v := raw.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	default:
		return 0, false
	}
}

// extractLineRecords converts the decoded upstream payload into records in the
// same order the BaseTitleChunker.extract_line_records uses. The active payload
// is selected by data shape via PickChunks: the chunker-produced `chunks` win
// over the parser-produced `json`. The payload is read from the decoded upstream
// (never the raw inputs) so every chunker variant shares one normalization path.
//
// The payload is consumed from the decoded upstream — never from the raw
// inputs — so every chunker variant shares the one normalization entry
// (decodeChunkerFromUpstream).
func extractLineRecords(upstream schema.ChunkerFromUpstream) []lineRecord {
	return recordsFromStructured(schema.PickChunks(upstream.Chunks, upstream.JSONResult))
}

// lineRecordsFromPayload splits a plain-text payload into one record per line.
// An absent or empty payload yields no records.

// recordsFromStructured converts parser-shaped items into records: text items
// keep their text, and media items — tables whose TableData has already been
// rendered to HTML by materializeTableText, images carrying an image payload,
// reference or positions for on-demand cropping — pass through as single
// records. Only an item with no text, image, img_id or retained position rows
// is dropped.
func recordsFromStructured(items []schema.ChunkDoc) []lineRecord {
	out := make([]lineRecord, 0, len(items))
	for _, it := range items {
		text := itemTextOrFallback(it)
		// A structured table arrives with Text already rendered from TableData
		// (materializeTableText); an image item legitimately carries no text —
		// its payload may be positions for on-demand cropping rather than inline
		// image bytes. Only a truly empty item is skipped.
		if text == "" && !hasMediaPayload(it) &&
			mergePositionMatrix(it.PDFPositions, it.Positions) == nil {
			continue
		}
		dt := it.DocType
		if dt == "" {
			dt = "text"
		}
		appendRecord := func(recordText, image string) {
			var imgID *string
			if it.ImgID != "" {
				img := it.ImgID
				imgID = &img
			}
			out = append(out, lineRecord{
				text:          recordText,
				docType:       dt,
				imgID:         imgID,
				image:         image,
				mediaRef:      it.MediaRef,
				extra:         it.Extra,
				layout:        it.Layout,
				pdfPositions:  it.PDFPositions,
				positions:     it.Positions,
				preserveOrder: it.PreserveOrder,
				sheet:         it.Sheet,
				sheetIndex:    it.SheetIndex,
				figures:       it.Figures,
			})
		}
		// TextParser intentionally emits one coordinate-free text item for the
		// whole document. Title-family chunkers still need one record per line
		// so heading regexes can see headings after the first line. Structured
		// media/table items and positioned text remain atomic, and the image
		// payload stays out of per-line records so a blob is never duplicated.
		plainText := itemDocType(it) == "text" && !isStructuralLayout(it.Layout)
		unpositioned := len(it.PDFPositions) == 0 && len(it.Positions) == 0
		if plainText && unpositioned && strings.Contains(text, "\n") {
			remaining := it.Figures
			cursor := 0
			lines := strings.Split(normalizeGeneralNewlines(text), "\n")
			for len(lines) > 0 && trim(lines[len(lines)-1]) == "" {
				lines = lines[:len(lines)-1]
			}
			for i, line := range lines {
				if trim(line) != "" {
					appendRecord(line, "")
					if len(it.Figures) > 0 {
						out[len(out)-1].figures = takeFigures(&remaining, cursor, visibleLength(line), i == len(lines)-1)
					}
				}
				if len(remaining) > 0 {
					cursor += visibleLength(line) + 1
				}
			}
			continue
		}
		appendRecord(text, it.Image)
	}
	return out
}

// resolveGroupTargetLevel mirrors group_chunker._resolve_group_target_level:
// when `hierarchy` is set (>0) the target depth is resolve_target_level,
// otherwise it is the frequency-derived `most_level` directly.
func resolveGroupTargetLevel(levels []int, p *titleChunkerParam, mostLevel int) int {
	if p.Hierarchy != nil && *p.Hierarchy > 0 {
		return resolveTargetLevel(levels, *p.Hierarchy)
	}
	return mostLevel
}

// GroupTitleChunkerComponent is the standalone variant entry point.
// It is registered separately so canvas authors can pick the strategy
// directly. TitleChunker's dispatcher routes to invokeGroup /
// invokeHierarchy as well.
type GroupTitleChunkerComponent struct {
	name  string
	param titleChunkerParam
}

// NewGroupTitleChunker constructs the variant component with method
// pre-set to "group".
func NewGroupTitleChunker(params map[string]any) (runtime.Component, error) {
	conf := map[string]any{"method": "group"}
	for k, v := range params {
		conf[k] = v
	}
	p := defaultsTitle()
	if err := p.Update(conf); err != nil {
		return nil, fmt.Errorf("GroupTitleChunker: %w", err)
	}
	if err := p.TitleChunkerParam.Validate(); err != nil {
		return nil, fmt.Errorf("GroupTitleChunker: %w", err)
	}
	return &GroupTitleChunkerComponent{
		name:  ComponentNameGroupTitleChunker,
		param: p,
	}, nil
}

func (c *GroupTitleChunkerComponent) Inputs() map[string]string {
	return ChunkerInputs
}
func (c *GroupTitleChunkerComponent) Outputs() map[string]string {
	return ChunkerOutputs
}

func (c *GroupTitleChunkerComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	if inputs == nil {
		inputs = map[string]any{}
	}
	// `name` is read from the workflow-wide Globals bag (seeded at
	// pipeline start, published by the File component), not from the
	// upstream output map.
	name := globals.GlobalOrInput(ctx, inputs, "name", "")
	if name == "" {
		return map[string]any{
			"chunks": []map[string]any{},
			"_ERROR": "GroupTitleChunker: missing required upstream field \"name\"",
		}, nil
	}
	return invokeGroup(ctx, db, withName(inputs, name), &c.param)
}

// init registers GroupTitleChunker under CategoryIngestion.
func init() {
	MustRegisterChunker(ComponentNameGroupTitleChunker)
}
