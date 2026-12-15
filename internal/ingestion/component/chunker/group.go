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
	"maps"
	"regexp"
	"slices"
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

// minGroupTokens mirrors MIN_GROUP_TOKENS in group_chunker.py: a chunk smaller
// than this is allowed to absorb the next record even across a section change.
// The merge ceiling is NOT a constant here: group_chunker.build_chunks uses
// `cap = self.param.chunk_token_cap or 0`, so the configured chunk_token_cap is
// the ceiling and a non-positive value means no ceiling.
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
	records := extractLineRecords(upstream)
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

func (p *titleChunkerParam) prepareTitleRecords(ctx context.Context, up schema.ChunkerFromUpstream, records []lineRecord) ([]lineRecord, titleFigures) {
	records, images := p.titleFigures(ctx, up, records)
	window := p.ImageContextSize
	if images != nil {
		window = 0
	}
	attachTitleMediaContext(records, p.TableContextSize, window)
	return records, images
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
// must stay exempt from #18455's cap, so it passes 0; GroupTitleChunker passes
// p.ChunkTokenCap. The cap is applied right after build_chunks and BEFORE the
// on-demand crop, mirroring invoke() order (build -> cap -> set_chunks)
func chunkFromRecords(parentCtx context.Context, db *gorm.DB, upstream schema.ChunkerFromUpstream, p *titleChunkerParam, records []lineRecord, tokenCap int) (map[string]any, error) {
	records, images := p.prepareTitleRecords(parentCtx, upstream, records)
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

	groups := groupRecords(records, secIDs, p)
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
	if len(images) > 0 {
		return images.publish(parentCtx, db, upstream, groups, chunks, nil, tokenCap)
	}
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

// groupRecords mirrors `GroupTitleChunker.build_chunks`: merges
// adjacent text records while staying inside the same logical section
// (matching last_sid) and token-budget constraints.
func groupRecords(records []lineRecord, secIDs []int, p *titleChunkerParam) [][]lineRecord {
	if len(records) == 0 {
		return nil
	}
	var recordGroups [][]lineRecord
	var currentGroup []lineRecord
	tkCnt := 0
	lastSID := -2

	for i, rec := range records {
		secID := secIDs[i]
		if !rec.isText() {
			if len(currentGroup) > 0 {
				recordGroups = append(recordGroups, append([]lineRecord(nil), currentGroup...))
			}
			recordGroups = append(recordGroups, []lineRecord{rec})
			currentGroup = currentGroup[:0]
			tkCnt = 0
			lastSID = -2
			continue
		}
		text := trim(rec.text)
		if text == "" {
			continue
		}
		tokenCount := tokenizer.NumTokensFromString(text)
		// group_chunker.build_chunks: `cap = self.param.chunk_token_cap or 0`,
		// then `merge_ceiling_ok = cap <= 0 or tk_cnt < cap`. A non-positive cap
		// therefore disables the ceiling instead of falling back to some default.
		cap := p.ChunkTokenCap
		mergeCeilingOK := cap <= 0 || tkCnt < cap
		shouldMerge := len(currentGroup) > 0 &&
			currentGroup[0].isText() &&
			(tkCnt < minGroupTokens || (mergeCeilingOK && secID == lastSID))
		if shouldMerge {
			currentGroup = append(currentGroup, rec)
			tkCnt += tokenCount
		} else {
			if len(currentGroup) > 0 {
				recordGroups = append(recordGroups, append([]lineRecord(nil), currentGroup...))
			}
			currentGroup = []lineRecord{rec}
			tkCnt = tokenCount
		}
		lastSID = secID
	}
	if len(currentGroup) > 0 {
		recordGroups = append(recordGroups, currentGroup)
	}
	return recordGroups
}

// joinGroupText mirrors `"".join(record["text"] + "\n" for
// record in records)` — every record's text followed by a newline
// (including the last), matching the text join exactly
func joinGroupText(g []lineRecord) string {
	var sb strings.Builder
	for _, r := range g {
		sb.WriteString(r.text)
		sb.WriteByte('\n')
	}
	return sb.String()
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
		chunkText := removeTag(joinGroupText(g))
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

// posTagRemove matches parser-emitted position tags of the form
// `@@<page>\t<left>\t<right>\t<top>\t<bottom>##`, mirroring
// `re.sub(r"@@[\t0-9.-]+?##", "", txt)`.
var posTagRemove = regexp.MustCompile(`@@[\t0-9.-]+?##`)

// removeTag strips parser-emitted position tags from a chunk's text.
// Mirrors deepdoc RAGFlowPdfParser.remove_tag.
func removeTag(text string) string {
	return posTagRemove.ReplaceAllString(text, "")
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
	for index, it := range items {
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
				sourceIndex:   index,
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
			for _, line := range strings.Split(normalizeGeneralNewlines(text), "\n") {
				if trim(line) != "" {
					appendRecord(line, "")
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

// Key by retained line, since one parser item can span several sections.
// Only the first copy of a repeated heading consumes its figures.
type titleFigures map[int][]imageAttachment

func (p chunkerImageParam) titleFigures(ctx context.Context, up schema.ChunkerFromUpstream, records []lineRecord) ([]lineRecord, titleFigures) {
	if !p.enabled(ctx, up) {
		return records, nil
	}
	if !slices.ContainsFunc(records, func(record lineRecord) bool { return record.docType == "image" }) {
		return records, nil
	}
	if isPDFSource(up) {
		sortRecordsByPosition(records)
	}
	items := schema.PickChunks(up.Chunks, up.JSONResult)
	images := titleFigures{}
	kept := records[:0]
	for i := 0; i < len(records); {
		rec := records[i]
		if rec.docType != "image" {
			kept = append(kept, rec)
			i++
			continue
		}
		if parent, _ := items[rec.sourceIndex].GetExtraString("parent_table_id"); parent != "" {
			owner := len(kept) - 1
			if owner >= 0 && kept[owner].docType == "table" {
				if id, _ := items[kept[owner].sourceIndex].GetExtraString("source_table_id"); id == parent {
					images[owner] = append(images[owner], imageAttachment{figure: &items[rec.sourceIndex], occurrence: rec.sourceIndex, offset: -1})
					i++
					continue
				}
			}
			kept = append(kept, rec)
			i++
			continue
		}
		page := imagePage(items[rec.sourceIndex])
		end := i + 1
		for end < len(records) && records[end].docType == "image" && imagePage(items[records[end].sourceIndex]) == page && len(records[end].extra["parent_table_id"]) == 0 {
			end++
		}
		owner := -1
		for _, j := range []int{i - 1, end} {
			if j < 0 || j >= len(records) || !records[j].isText() {
				continue
			}
			other := imagePage(items[records[j].sourceIndex])
			if page > 0 && other > 0 && page != other {
				continue
			}
			owner = len(kept)
			if j < i {
				owner--
			}
			break
		}
		if owner < 0 {
			kept = append(kept, records[i:end]...)
		} else {
			for _, figure := range records[i:end] {
				id := figure.sourceIndex
				offset := -1
				if owner == len(kept) {
					offset = 0
				}
				images[owner] = append(images[owner], imageAttachment{figure: &items[id], occurrence: id, offset: offset})
			}
		}
		i = end
	}
	for i := range kept {
		kept[i].sourceIndex = i
	}
	return kept, images
}

func (images titleFigures) publish(ctx context.Context, db *gorm.DB, up schema.ChunkerFromUpstream, groups [][]lineRecord, chunks []map[string]any, prefixes []string, cap int) (map[string]any, error) {
	var blocks []imageBlock
	// Root-as-heading removes the first group and prefixes it to the rest.
	root := len(groups) - len(chunks)
	for i, row := range chunks {
		prefix := ""
		if prefixes != nil {
			prefix = prefixes[i]
		}
		text := toString(row["text"])
		group := groups[i+root]
		var anchors []imageAttachment
		offset := 0
		collect := func(records []lineRecord) {
			for _, record := range records {
				end := offset + len(removeTag(record.text))

				for _, image := range images[record.sourceIndex] {
					if image.offset < 0 {
						image.offset = end
					} else {
						image.offset = offset
					}
					anchors = append(anchors, image)
				}
				delete(images, record.sourceIndex)
				offset = end + 1
			}
		}
		if root == 1 {
			collect(groups[0])
			offset++
		}
		collect(group)
		parts := enforceTitleTokenCap([]map[string]any{row}, []string{prefix}, cap)
		if len(parts) < 2 || !strings.HasPrefix(text, prefix) || titleTokenCount(prefix) > cap/2 {
			prefix = ""
		}
		cursor := 0
		for j, part := range parts {
			chunk, err := schema.ChunkDocFromMap(part)
			if err != nil {
				return nil, err
			}
			block := imageBlock{chunk: chunk}
			repeat := 0
			if j > 0 {
				repeat = len(prefix)
			}
			end := cursor + len(chunk.Text) - repeat
			for len(anchors) > 0 && (anchors[0].offset <= end || j == len(parts)-1) {
				img := anchors[0]
				anchors = anchors[1:]
				img.offset = min(len(chunk.Text), max(0, img.offset-cursor+repeat))
				block.images = append(block.images, img)
			}
			blocks = append(blocks, block)
			cursor = end
		}
	}
	// A hierarchy can omit ancestor body lines. Keep their figures independent.
	for _, index := range slices.Sorted(maps.Keys(images)) {
		for _, image := range images[index] {
			blocks = append(blocks, imageBlock{chunk: *image.figure})
		}
	}
	return publishImageBlocks(ctx, db, up, blocks, nil)
}
