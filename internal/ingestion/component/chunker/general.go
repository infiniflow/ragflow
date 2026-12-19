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

package chunker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/chunk"
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/tokenizer"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

var contextSentencePattern = regexp.MustCompile(`([。!?？；！\n]|\. )`)

type generalChunkerParam struct {
	chunkerImageParam
	ChunkTokenSize     int
	Delimiters         []string
	OverlappedPercent  float64
	ChildrenDelimiters []string
	TableContextSize   int
	ImageContextSize   int
}

func (generalChunkerParam) Defaults() generalChunkerParam {
	return generalChunkerParam{
		ChunkTokenSize:     512,
		Delimiters:         []string{"\n"},
		ChildrenDelimiters: []string{},
	}
}

func (p *generalChunkerParam) Update(conf map[string]any) {
	p.updateImageOptions(conf)
	if value, ok := schema.NumericFromAny(conf["chunk_token_size"]); ok {
		p.ChunkTokenSize = int(value)
	}
	if value, ok := conf["delimiters"]; ok {
		if delimiters, recognized := normalizeGeneralDelimiterValue(value); recognized {
			p.Delimiters = delimiters
		}
	} else if value, ok := conf["delimiter"]; ok {
		if delimiters, recognized := normalizeGeneralDelimiterValue(value); recognized {
			p.Delimiters = delimiters
		}
	}
	if value, ok := conf["overlapped_percent"]; ok {
		p.OverlappedPercent = schema.NormalizeOverlappedPercent(value)
	}
	if value, ok := conf["children_delimiters"]; ok {
		if delimiters, recognized := normalizeGeneralDelimiterValue(value); recognized {
			p.ChildrenDelimiters = delimiters
		}
	}
	if value, ok := schema.NumericFromAny(conf["table_context_size"]); ok {
		p.TableContextSize = max(0, int(value))
	}
	if value, ok := schema.NumericFromAny(conf["image_context_size"]); ok {
		p.ImageContextSize = max(0, int(value))
	}
}

// normalizeGeneralDelimiterValue accepts both the canonical list form and
// the legacy single-string form. A legacy string is split into Unicode
// rune delimiters, except backtick-wrapped tokens which remain one delimiter.
func normalizeGeneralDelimiterValue(value any) ([]string, bool) {
	switch value := value.(type) {
	case string:
		return splitGeneralDelimiterString(value), true
	case []string:
		return normalizeDelimiterList(value), true
	case []any:
		return normalizeDelimiterList(stringListFromAny(value)), true
	default:
		return nil, false
	}
}

func splitGeneralDelimiterString(value string) []string {
	return chunk.ParseDelimiterField(value)
}

// GeneralChunkerComponent owns the general ingestion chunking policy and
// selects its format-specific strategy from the Parser's canonical file_type.
type GeneralChunkerComponent struct {
	param generalChunkerParam
}

func NewGeneralChunker(params map[string]any) (runtime.Component, error) {
	if err := schema.ValidateImageStrategy(params[schema.ImageStrategyKey]); err != nil {
		return nil, err
	}
	param := generalChunkerParam{}.Defaults()
	param.Update(params)
	if err := param.Validate(); err != nil {
		return nil, err
	}
	return &GeneralChunkerComponent{param: param}, nil
}

func (p generalChunkerParam) Validate() error {
	if p.ChunkTokenSize < 0 {
		return fmt.Errorf("chunk_token_size must be non-negative")
	}
	return nil
}

func (c *GeneralChunkerComponent) Inputs() map[string]string { return ChunkerInputs }

func (c *GeneralChunkerComponent) Outputs() map[string]string { return ChunkerOutputs }

func (c *GeneralChunkerComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	upstream, err := decodeChunkerFromUpstream(inputs)
	if err != nil {
		return nil, fmt.Errorf("GeneralChunker: decode input: %w", err)
	}
	fileType := strings.ToLower(strings.TrimSpace(upstream.FileType))
	if fileType == "" {
		fileType = inferGeneralFileType(upstream)
		if fileType == "" {
			return nil, fmt.Errorf("GeneralChunker: file_type is required when source name has no extension")
		}
		common.Warn("GeneralChunker: missing parser file_type; inferred from source name",
			zap.String("name", upstream.Name), zap.String("file_type", fileType))
	}

	strategy := generalStrategyForFileType(fileType)
	if strategy == generalStrategyText && !isKnownGeneralFileType(fileType) {
		common.Debug("GeneralChunker: unknown file_type; using text fallback", zap.String("file_type", fileType))
	}

	if c.param.prepareBody(ctx, &upstream) {
		local := *c
		local.param.ImageContextSize = 0
		c = &local
	}
	// Record grouping reads the text before it is split, and figure offsets
	// count its characters, so fold line endings before any strategy runs.
	upstream.Chunks = normalizeItemNewlines(upstream.Chunks)
	upstream.JSONResult = normalizeItemNewlines(upstream.JSONResult)
	switch strategy {
	case generalStrategyPDF:
		return c.chunkPDF(ctx, db, upstream)
	case generalStrategyDOCX:
		return c.chunkDOCX(ctx, upstream)
	case generalStrategyMarkdown:
		return c.chunkMarkdown(ctx, upstream)
	case generalStrategySpreadsheet:
		return c.chunkSpreadsheet(ctx, upstream)
	default:
		return c.chunkGeneral(ctx, upstream)
	}
}

type generalStrategy uint8

const (
	generalStrategyText generalStrategy = iota
	generalStrategyPDF
	generalStrategyDOCX
	generalStrategyMarkdown
	generalStrategySpreadsheet
)

func generalStrategyForFileType(fileType string) generalStrategy {
	switch strings.ToLower(strings.TrimSpace(fileType)) {
	case "pdf":
		return generalStrategyPDF
	case "docx":
		return generalStrategyDOCX
	case "md":
		return generalStrategyMarkdown
	case "xls", "xlsx", "csv":
		return generalStrategySpreadsheet
	default:
		return generalStrategyText
	}
}

func inferGeneralFileType(upstream schema.ChunkerFromUpstream) string {
	name := strings.TrimSpace(upstream.Name)
	if name == "" && upstream.File != nil {
		name = strings.TrimSpace(upstream.File.Name)
	}
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
	return ext
}

func isKnownGeneralFileType(fileType string) bool {
	switch strings.ToLower(strings.TrimSpace(fileType)) {
	case "pdf", "doc", "docx", "ppt", "pptx", "xls", "xlsx", "csv",
		"html", "md", "txt", "epub", "json", "video", "email", "visual",
		"aural", "folder", "other":
		return true
	default:
		return false
	}
}

func (c *GeneralChunkerComponent) chunkPDF(ctx context.Context, db *gorm.DB, upstream schema.ChunkerFromUpstream) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("GeneralChunker: %w", err)
	}
	units := schema.PickChunks(upstream.Chunks, upstream.JSONResult)
	if len(units) == 0 {
		return emptyOutputs(), nil
	}

	primaryPattern := compileDelimPattern(c.param.Delimiters)
	childrenPattern := compileDelimPattern(c.param.ChildrenDelimiters)
	var unitSources [][]pdfSourceSpan
	if childrenPattern != nil {
		unitSources = pdfUnitSources(units)
	}
	customDelimiter := hasCustomDelim(c.param.Delimiters)
	if customDelimiter {
		units, unitSources = splitPDFUnits(units, unitSources, primaryPattern, false)
	}
	if unitSources != nil {
		units, unitSources = sortPDFUnitsWithSources(units, unitSources)
	} else {
		units = sortPDFUnits(units)
	}
	if hasPDFPositions(units) && hasUnpositionedPDFMedia(units) {
		common.Warn("GeneralChunker: PDF media is missing position metadata; using degraded context/order fallback")
	}
	attachGeneralMediaContext(units, c.param.TableContextSize, c.param.ImageContextSize, primaryPattern)

	chunks := make([]schema.ChunkDoc, 0, len(units))
	body := make([]schema.ChunkDoc, 0, len(units))
	var chunkSources, bodySources [][]pdfSourceSpan
	flushBody := func() {
		if len(body) == 0 {
			return
		}
		joinSep := "\n"
		if !customDelimiter {
			body = separateGeneralTextBlocks(body, true)
			body, bodySources = splitPDFUnits(body, bodySources, primaryPattern, true)
			joinSep = ""
		}
		merged, mergedSources := mergeGeneralUnitsWithSources(body, bodySources, c.param.ChunkTokenSize, c.param.OverlappedPercent, joinSep)
		chunks = append(chunks, merged...)
		chunkSources = append(chunkSources, mergedSources...)
		body = body[:0]
		bodySources = nil
	}
	for index, unit := range units {
		if itemDocType(unit) == "text" {
			body = append(body, unit)
			if unitSources != nil {
				bodySources = append(bodySources, unitSources[index])
			}
		} else {
			flushBody()
			media := cloneChunkDoc(unit)
			media.Text = normalizeGeneralNewlines(media.Text)
			media.DocType = itemDocType(media)
			chunks = append(chunks, media)
			if unitSources != nil {
				chunkSources = append(chunkSources, nil)
			}
		}
	}
	flushBody()

	for i := range chunks {
		if itemDocType(chunks[i]) == "text" {
			chunks[i].Text = removeTag(chunks[i].Text)
		}
	}
	chunks = splitGeneralChildrenWithSources(chunks, chunkSources, childrenPattern)
	prepareParents(ctx, chunks)
	chunks = cropPDFPreviews(ctx, db, upstream, chunks, "GeneralChunker")
	chunks = finalizeGeneralChunks(chunks, nil)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("GeneralChunker: %w", err)
	}
	if len(chunks) == 0 {
		return emptyOutputs(), nil
	}
	// General chunking is synchronous and its output count is unknown until
	// the final split, so report a single terminal position rather than a
	// synthetic in-flight progress bar.
	runtime.ReportProgressDetail(ctx, progress.UnitChunkFinal, uint32(len(chunks)), uint32(len(chunks)))
	attachPDFOutline(chunks, upstream.File)
	return chunkOutputs(chunks), nil
}

// sortPDFUnits orders each contiguous positioned run by physical reading
// order. Units with explicit parser order or without coordinates are barriers:
// they stay at their parser positions and preserve their relative order.
func sortPDFUnits(units []schema.ChunkDoc) []schema.ChunkDoc {
	ordered, _ := sortPDFUnitsWithSources(units, nil)
	return ordered
}

func sortPDFUnitsWithSources(units []schema.ChunkDoc, sources [][]pdfSourceSpan) ([]schema.ChunkDoc, [][]pdfSourceSpan) {
	order := pdfReadingOrder(units)
	result := make([]schema.ChunkDoc, len(order))
	var orderedSources [][]pdfSourceSpan
	for i, index := range order {
		result[i] = cloneChunkDoc(units[index])
		if sources != nil {
			orderedSources = append(orderedSources, sources[index])
		}
	}
	return result, orderedSources
}

// Only contiguous runs of positioned items may be reordered.
func pdfReadingOrder(units []schema.ChunkDoc) []int {
	order := make([]int, len(units))
	rows := make([][]float64, len(units))
	start := 0
	for i := 0; i <= len(units); i++ {
		if i < len(units) {
			order[i] = i
			u := units[i]
			if row, ok := firstPositionRow(lineRecord{pdfPositions: u.PDFPositions, positions: u.Positions}); ok && !u.PreserveOrder {
				rows[i] = row
				continue
			}
		}
		if i-start > 1 {
			run := order[start:i]
			sort.SliceStable(run, func(a, b int) bool { return pdfPosRowLess(rows[run[a]], rows[run[b]]) })
		}
		start = i + 1
	}
	return order
}

func hasPDFPositions(units []schema.ChunkDoc) bool {
	for _, unit := range units {
		if _, ok := firstPositionRow(lineRecord{pdfPositions: unit.PDFPositions, positions: unit.Positions}); ok {
			return true
		}
	}
	return false
}

func hasUnpositionedPDFMedia(units []schema.ChunkDoc) bool {
	for _, unit := range units {
		if itemDocType(unit) == "text" {
			continue
		}
		if _, ok := firstPositionRow(lineRecord{pdfPositions: unit.PDFPositions, positions: unit.Positions}); !ok {
			return true
		}
	}
	return false
}

func attachPDFOutline(chunks []schema.ChunkDoc, file *schema.ChunkerFileMeta) {
	if len(chunks) == 0 || file == nil || len(file.Extra) == 0 {
		return
	}
	raw, ok := file.Extra["outline"]
	if !ok || len(raw) == 0 {
		return
	}
	var input []map[string]any
	if err := json.Unmarshal(raw, &input); err != nil || len(input) == 0 {
		return
	}
	outline := make([]map[string]any, 0, len(input))
	for _, entry := range input {
		title, _ := entry["title"].(string)
		if title == "" {
			continue
		}
		depth := entry["level"]
		if depth == nil {
			depth = entry["depth"]
		}
		outline = append(outline, map[string]any{"title": title, "depth": depth})
	}
	if len(outline) == 0 {
		return
	}
	encoded, err := json.Marshal(outline)
	if err != nil {
		return
	}
	if chunks[0].Extra == nil {
		chunks[0].Extra = make(map[string]json.RawMessage)
	}
	chunks[0].Extra["__outline__"] = encoded
}

func (c *GeneralChunkerComponent) chunkDOCX(ctx context.Context, upstream schema.ChunkerFromUpstream) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("GeneralChunker: %w", err)
	}
	units := schema.PickChunks(upstream.Chunks, upstream.JSONResult)
	if len(units) == 0 {
		return emptyOutputs(), nil
	}
	primaryPattern := compileDelimPattern(c.param.Delimiters)
	childrenPattern := compileDelimPattern(c.param.ChildrenDelimiters)
	customDelimiter := hasCustomDelim(c.param.Delimiters)
	recordPrefixes := chunk.CustomDelimiterPrefixes(c.param.Delimiters)
	recordGrouped := false
	if len(recordPrefixes) > 0 {
		units, recordGrouped = groupDOCXUnitsByRecordBoundary(units, recordPrefixes)
	}
	splitPattern := primaryPattern
	if recordGrouped {
		// Grouped records join paragraphs with "\n"; bare "\n" in the default
		// delimiter list must not re-split them (#20496).
		splitPattern = chunk.CompileDelimiterListPattern(c.param.Delimiters)
	}
	if !customDelimiter && !recordGrouped {
		attachGeneralMediaContext(units, c.param.TableContextSize, c.param.ImageContextSize, primaryPattern)
		units = separateGeneralTextBlocks(units, true)
	}
	if recordGrouped {
		units = splitGeneralUnitsDroppingRecordPrefix(units, splitPattern, recordPrefixes)
	} else {
		units = splitGeneralUnits(units, splitPattern, !customDelimiter)
	}
	if customDelimiter || recordGrouped {
		attachGeneralMediaContext(units, c.param.TableContextSize, c.param.ImageContextSize, primaryPattern)
	} else {
		units = mergeDOCXUnits(units, c.param.ChunkTokenSize)
	}
	overlapSep := ""
	if recordGrouped {
		overlapSep = "\n"
	}
	units = applyGeneralOverlap(units, c.param.OverlappedPercent, overlapSep)
	units = finalizeGeneralChunks(units, childrenPattern)
	if len(units) == 0 {
		return emptyOutputs(), nil
	}
	prepareParents(ctx, units)
	return chunkOutputs(units), nil
}

// separateGeneralTextBlocks retains parser block boundaries in the text before
// delimiter splitting. Sentence fragments can then be concatenated directly.
// acrossMedia also separates text blocks on either side of a table or image,
// for merges that carry a text chunk past intervening media (DOCX).
func separateGeneralTextBlocks(units []schema.ChunkDoc, acrossMedia bool) []schema.ChunkDoc {
	units = append([]schema.ChunkDoc(nil), units...)
	previousText := -1
	for i := range units {
		if itemDocType(units[i]) != "text" {
			if !acrossMedia {
				previousText = -1
			}
			continue
		}
		if strings.TrimSpace(units[i].Text) == "" {
			continue
		}
		if previousText >= 0 {
			previous := units[previousText].Text
			current := units[i].Text
			// Splitting normalizes both CR and LF boundaries to LF.
			if !strings.HasSuffix(previous, "\n") && !strings.HasSuffix(previous, "\r") &&
				!strings.HasPrefix(current, "\n") && !strings.HasPrefix(current, "\r") {
				units[previousText].Text += "\n"
			}
		}
		previousText = i
	}
	return units
}

// groupDOCXUnitsByRecordBoundary groups consecutive text paragraphs when at
// least one paragraph starts with a custom delimiter. A marked paragraph starts
// a new record, and a non-text unit ends the current group.
func groupDOCXUnitsByRecordBoundary(units []schema.ChunkDoc, recordPrefixes []string) ([]schema.ChunkDoc, bool) {
	if len(recordPrefixes) == 0 || !slices.ContainsFunc(units, func(unit schema.ChunkDoc) bool {
		return itemDocType(unit) == "text" && strings.TrimSpace(unit.Text) != "" &&
			docxTextStartsRecordBoundary(unit.Text, recordPrefixes)
	}) {
		return units, false
	}
	grouped := make([]schema.ChunkDoc, 0, len(units))
	var current *schema.ChunkDoc
	flush := func() {
		if current == nil {
			return
		}
		grouped = append(grouped, *current)
		current = nil
	}
	for _, unit := range units {
		if itemDocType(unit) != "text" {
			flush()
			media := cloneChunkDoc(unit)
			media.DocType = itemDocType(media)
			grouped = append(grouped, media)
			continue
		}
		if strings.TrimSpace(unit.Text) == "" {
			continue
		}
		text := cloneChunkDoc(unit)
		text.DocType = "text"
		clearStructuralLayout(&text)
		if docxTextStartsRecordBoundary(text.Text, recordPrefixes) {
			flush()
		}
		if current == nil {
			current = &text
			continue
		}
		mergeGeneralChunk(current, text, "\n")
	}
	flush()
	return grouped, true
}

func docxTextStartsRecordBoundary(text string, recordPrefixes []string) bool {
	trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
	for _, prefix := range recordPrefixes {
		if prefix == "" {
			continue
		}
		if strings.HasPrefix(text, prefix) || strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

// mergeDOCXUnits keeps the previous text merge target across intervening
// table/image units. Paragraph separators and sentence delimiters are already
// carried by the text units. It consumes units, compacts them in place, and
// clears the unused tail. Callers must use the returned slice.
func mergeDOCXUnits(units []schema.ChunkDoc, target int) []schema.ChunkDoc {
	// The split rows belong to this merge. Every input produces at most one
	// output, so the write cursor never overtakes the read cursor.
	merged := units[:0]
	previousText := -1
	for _, unit := range units {
		if itemDocType(unit) != "text" {
			merged = append(merged, cloneChunkDoc(unit))
			continue
		}

		if previousText < 0 || intValue(merged[previousText].TKNums) >= target {
			merged = append(merged, cloneChunkDoc(unit))
			previousText = len(merged) - 1
			continue
		}
		mergeGeneralChunk(&merged[previousText], unit, "")
	}
	clear(units[len(merged):])
	return merged
}

// attachGeneralMediaContext selects complete configured delimiter units or
// sentences from the neighboring source blocks.
func attachGeneralMediaContext(units []schema.ChunkDoc, tableTokens, imageTokens int, primaryPattern *regexp.Regexp) {
	if tableTokens <= 0 && imageTokens <= 0 {
		return
	}
	pattern := contextSentencePattern
	if primaryPattern != nil {
		pattern = regexp.MustCompile("(?:" + primaryPattern.String() + ")|(?:" + pattern.String() + ")")
	}
	for i := range units {
		docType := itemDocType(units[i])
		if docType != "table" && docType != "image" {
			continue
		}
		budget := imageTokens
		if docType == "table" {
			budget = tableTokens
		}
		if budget <= 0 {
			continue
		}
		if _, localImage := units[i].Extra[entity.DOCXCellContextKey]; docType == "image" && localImage {
			local, _ := units[i].GetExtraString(entity.DOCXCellContextKey)
			units[i].ContextAbove, units[i].ContextBelow = "", ""
			if local != "" {
				if snippet := tokenizer.TrimContentToTokenLimit(local, budget); snippet != "" {
					units[i].ContextAbove = snippet + "\n"
				}
			}
			continue
		}
		units[i].ContextAbove = collectGeneralMediaContext(units, i, budget, true, pattern)
		units[i].ContextBelow = collectGeneralMediaContext(units, i, budget, false, pattern)
	}
}

func collectGeneralMediaContext(units []schema.ChunkDoc, index, budget int, above bool, pattern *regexp.Regexp) string {
	var parts []string
	remaining := budget
	step := -1
	if !above {
		step = 1
	}
	for cursor := index + step; cursor >= 0 && cursor < len(units) && remaining > 0; cursor += step {
		if generalMediaContextCrossesSpreadsheetBoundary(units[index], units[cursor]) {
			break
		}
		text, ok := generalContextSourceText(units[cursor])
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		text = normalizeGeneralNewlines(text)
		tokens := tokenizeStr(text)
		if tokens >= remaining {
			piece := takeContextSentences(text, remaining, above, pattern)
			if above {
				parts = append([]string{piece}, parts...)
			} else {
				parts = append(parts, piece)
			}
			break
		}
		if above {
			parts = append([]string{text}, parts...)
		} else {
			parts = append(parts, text)
		}
		remaining -= tokens
	}
	return strings.Join(parts, "\n")
}

// generalContextSourceText returns the readable text a unit contributes as
// media context. Text units contribute their body; spreadsheet table
// segments contribute their data rows' cell text — the row IR's loose text
// rows were the image context before the HTML wire unification, and the
// repeating header stays out of the context exactly as it did then. Only
// spreadsheet segments qualify: attachGeneralMediaContext is shared with the
// PDF and DOCX paths, where a table item carries no identity and must keep
// its previous behavior (no context contribution).
func generalContextSourceText(doc schema.ChunkDoc) (string, bool) {
	switch itemDocType(doc) {
	case "text":
		return doc.Text, true
	case "table":
		if !hasSpreadsheetIdentity(doc) {
			return "", false
		}
		td := tableDataOf(doc)
		if td == nil {
			return "", false
		}
		// RowsData is the general-context view: data-origin row spans are
		// resolved at the origin column, header-origin spans stay out of data
		// rows, and a colspan is not duplicated. CellTexts would skip every
		// Covered slot, dropping a data rowspan from the context entirely.
		rows, headerCount := tableutil.ResolveRows(td, tableutil.RowsData), td.HeaderRows
		// A header-only segment has no data row to contribute, and BuildTableData
		// keeps HeaderRows==1 even when every cell was empty and the grid is nil,
		// so headerCount can meet or exceed len(rows). Return instead of slicing
		// past the grid.
		if len(rows) <= headerCount {
			return "", false
		}
		lines := make([]string, 0, len(rows)-headerCount)
		for _, row := range rows[headerCount:] {
			cells := make([]string, 0, len(row))
			for _, cell := range row {
				if cell != "" {
					cells = append(cells, cell)
				}
			}
			if len(cells) > 0 {
				lines = append(lines, strings.Join(cells, " "))
			}
		}
		return strings.Join(lines, "\n"), true
	default:
		return "", false
	}
}

func generalMediaContextCrossesSpreadsheetBoundary(media, candidate schema.ChunkDoc) bool {
	if !hasSpreadsheetIdentity(media) && !hasSpreadsheetIdentity(candidate) {
		return false
	}
	return !sameSpreadsheetTable(media, candidate)
}

func hasSpreadsheetIdentity(doc schema.ChunkDoc) bool {
	return doc.Sheet != "" || doc.SheetIndex != nil
}

// takeContextSentences returns the whole sentences at one end of text whose
// combined token count reaches the budget, taking the last sentence even when
// it overshoots: a sentence is the smallest unit a context window may cut at,
// so a text without a sentence boundary comes back whole. Shared by the media
// context collectors of both chunkers use the supplied boundary pattern.
func takeContextSentences(text string, budget int, fromEnd bool, pattern *regexp.Regexp) string {
	sentences := splitByDelim(text, pattern, true)
	// The sentence pieces cover contiguous source segments. Track byte offsets
	// instead of repeatedly prepending slices and joining the selected text;
	// each candidate is still tokenized independently because BPE token counts
	// are not additive across sentence boundaries.
	if fromEnd {
		start := len(text)
		for i := len(sentences) - 1; i >= 0; i-- {
			start -= len(sentences[i])
			if tokenizeStr(text[start:]) >= budget {
				break
			}
		}
		return text[start:]
	}

	end := 0
	for _, sentence := range sentences {
		end += len(sentence)
		if tokenizeStr(text[:end]) >= budget {
			break
		}
	}
	return text[:end]
}

func (c *GeneralChunkerComponent) chunkMarkdown(ctx context.Context, upstream schema.ChunkerFromUpstream) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("GeneralChunker: %w", err)
	}
	units := schema.PickChunks(upstream.Chunks, upstream.JSONResult)
	if len(units) == 0 {
		return emptyOutputs(), nil
	}
	primaryPattern := compileDelimPattern(c.param.Delimiters)
	childrenPattern := compileDelimPattern(c.param.ChildrenDelimiters)
	customDelimiter := hasCustomDelim(c.param.Delimiters)
	if !customDelimiter {
		attachGeneralMediaContext(units, c.param.TableContextSize, c.param.ImageContextSize, primaryPattern)
	}
	parts := splitMarkdownUnits(units, primaryPattern, !customDelimiter)
	parts.standaloneImages = c.param.references(ctx)
	if customDelimiter {
		attachGeneralMediaContext(parts.chunks, c.param.TableContextSize, c.param.ImageContextSize, primaryPattern)
	}
	units = mergeMarkdownUnits(parts, c.param.ChunkTokenSize, c.param.OverlappedPercent)
	units = finalizeGeneralChunks(units, childrenPattern)
	if len(units) == 0 {
		return emptyOutputs(), nil
	}
	prepareParents(ctx, units)
	return chunkOutputs(units), nil
}

// markdownSplit keeps each fragment's parser block boundary beside its chunk.
type markdownSplit struct {
	standaloneImages bool
	chunks           []schema.ChunkDoc
	blockStarts      []bool
	shortHeadings    []bool // Classified from the complete source heading.
}

// splitMarkdownUnits expands only text units while retaining the semantic
// parser type on every piece. Markdown heading detection depends on layout,
// so the generic splitter's type normalization cannot be used here.
func splitMarkdownUnits(units []schema.ChunkDoc, pattern *regexp.Regexp, keepDelimiter bool) markdownSplit {
	result := markdownSplit{
		chunks:        make([]schema.ChunkDoc, 0, len(units)),
		blockStarts:   make([]bool, 0, len(units)),
		shortHeadings: make([]bool, 0, len(units)),
	}
	for _, unit := range units {
		unit = cloneChunkDoc(unit)
		unit.Text = normalizeGeneralNewlines(itemTextOrFallback(unit))
		if !keepDelimiter || isHeadingLayout(unit.Layout) {
			unit.Text = strings.TrimSpace(unit.Text)
		}
		unit.DocType = itemDocType(unit)
		// Media units are content attachments, not block-kind boundaries.
		// Base normalized the media type here, so an image-only heading
		// folded into the preceding chunk; preserve that behavior.
		if unit.DocType == "table" || unit.DocType == "image" {
			clearStructuralLayout(&unit)
		}
		shortHeading := isShortMarkdownHeading(unit)
		if unit.DocType != "text" || pattern == nil || !pattern.MatchString(unit.Text) {
			unit.TKNums = intPtr(tokenizeStr(unit.Text))
			result.chunks = append(result.chunks, unit)
			result.blockStarts = append(result.blockStarts, true)
			result.shortHeadings = append(result.shortHeadings, shortHeading)
			continue
		}
		parts := splitByDelim(unit.Text, pattern, keepDelimiter)
		if keepDelimiter {
			parts = foldWhitespaceSegments(parts)
		}
		startsBlock := true
		start := len(result.chunks)
		for _, part := range parts {
			if !keepDelimiter {
				part = strings.TrimSpace(part)
				if part == "" {
					continue
				}
			}
			piece := cloneChunkDoc(unit)
			piece.Text = part
			piece.TKNums = intPtr(tokenizeStr(part))
			result.chunks = append(result.chunks, piece)
			result.blockStarts = append(result.blockStarts, startsBlock)
			result.shortHeadings = append(result.shortHeadings, shortHeading)
			startsBlock = !keepDelimiter
		}
		if len(result.chunks) == start {
			result.chunks = appendStandaloneFigures(result.chunks, unit.Figures)
			for range unit.Figures {
				result.blockStarts = append(result.blockStarts, true)
				result.shortHeadings = append(result.shortHeadings, false)
			}
		} else {
			if !keepDelimiter {
				dropFigureDelimiters(&unit, unit.Text, pattern)
			}
			splitFigures(unit, result.chunks[start:])
		}
	}
	return result
}

// stripTextLinesFromMediaContextAbove removes folded unit text from collected
// media context, including a suffix selected by a small context budget.
func stripTextLinesFromMediaContextAbove(contextAbove, folded string) string {
	folded = strings.TrimSpace(folded)
	if folded == "" || contextAbove == "" {
		return contextAbove
	}
	if strings.HasSuffix(folded, strings.TrimSpace(contextAbove)) {
		return ""
	}
	parts := strings.Split(contextAbove, "\n")
	filtered := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) == folded {
			continue
		}
		filtered = append(filtered, part)
	}
	return strings.Join(filtered, "\n")
}

// markdownImageUnitHasMediaContext reports whether attachGeneralMediaContext
// populated context on a markdown image unit. Such units stay out of the text
// merge so ContextAbove and ContextBelow survive until materialization.
func markdownImageUnitHasMediaContext(unit schema.ChunkDoc) bool {
	return unit.ContextAbove != "" || unit.ContextBelow != ""
}

// mergeMarkdownUnits uses a projected token cap, while a short heading is always
// kept with the following unit. Markdown images are block attachments rather
// than standalone media chunks, so image-bearing units participate in the
// text merge and retain their image payload. Images with configured media
// context are emitted as standalone chunks instead.
func mergeMarkdownUnits(parts markdownSplit, target int, overlapPct float64) []schema.ChunkDoc {
	overlapPct = max(0, min(100, overlapPct))
	merged := make([]schema.ChunkDoc, 0, len(parts.chunks))
	current := -1
	currentTokens := 0
	for index, unit := range parts.chunks {
		startsBlock := parts.blockStarts[index]
		previousShortHeading := index > 0 && parts.shortHeadings[index-1]
		joinSep := ""
		if startsBlock && current >= 0 && !strings.HasSuffix(merged[current].Text, "\n") && !strings.HasPrefix(unit.Text, "\n") {
			joinSep = "\n"
		}
		if itemDocType(unit) == "table" {
			if current >= 0 && isHeadingLayout(merged[current].Layout) && previousShortHeading {
				mergedImage, imagesOK := mergeMarkdownImagesChecked(merged[current].Image, unit.Image)
				if !imagesOK {
					merged = append(merged, cloneChunkDoc(unit))
					current = -1
					currentTokens = 0
					continue
				}
				table := cloneChunkDoc(unit)
				heading := merged[current]
				if heading.Text != "" && table.Text != "" {
					table.Text = heading.Text + joinSep + table.Text
				} else {
					table.Text = heading.Text + table.Text
				}
				if len(table.Figures)+len(heading.Figures) > 0 {
					table.Figures = appendShiftedFigures(heading.Figures, table.Figures, visibleLength(table.Text)-visibleLength(unit.Text))
				}
				table.TKNums = intPtr(currentTokens + generalUnitTokens(unit))
				table.PDFPositions = mergeGeneralPositions(heading.PDFPositions, table.PDFPositions)
				table.Positions = mergeGeneralPositions(heading.Positions, table.Positions)
				mergeGeneralMetadata(&table, heading)
				table.Image = mergedImage
				table.DocType = "table"
				table.ContextAbove = stripTextLinesFromMediaContextAbove(table.ContextAbove, heading.Text)
				merged[current] = table
				current = -1
				currentTokens = 0
				continue
			}
			merged = append(merged, cloneChunkDoc(unit))
			current = -1
			currentTokens = 0
			continue
		}

		if itemDocType(unit) == "image" && (parts.standaloneImages && isDocumentFigure(unit) || markdownImageUnitHasMediaContext(unit)) {
			if current >= 0 {
				current = -1
				currentTokens = 0
			}
			standalone := cloneChunkDoc(unit)
			standalone.DocType = "image"
			standalone.TKNums = intPtr(generalUnitTokens(standalone))
			merged = append(merged, standalone)
			continue
		}

		unit = cloneChunkDoc(unit)
		unit.DocType = "text"
		unit.TKNums = intPtr(generalUnitTokens(unit))
		if current < 0 {
			merged = append(merged, unit)
			current = len(merged) - 1
			currentTokens = generalUnitTokens(unit)
			continue
		}

		previous := &merged[current]
		unitTokens := generalUnitTokens(unit)
		if startsBlock && isHeadingLayout(unit.Layout) && !isHeadingLayout(previous.Layout) {
			merged = append(merged, unit)
			current = len(merged) - 1
			currentTokens = unitTokens
			continue
		}
		forceMerge := isHeadingLayout(previous.Layout) && previousShortHeading
		mergedImage, imagesOK := mergeMarkdownImagesChecked(previous.Image, unit.Image)
		if !imagesOK {
			merged = append(merged, unit)
			current = len(merged) - 1
			currentTokens = unitTokens
			continue
		}
		projected := currentTokens + unitTokens
		if !forceMerge && projected > target {
			overlap, _ := computeOverlapPrefix(previous.Text, overlapPct)
			if overlap != "" {
				// The emitted chunk belongs to the current unit. Clone it
				// first so media and other metadata from the previous chunk
				// cannot leak through the overlap prefix.
				next := cloneChunkDoc(unit)
				next.Text = joinGeneralOverlapText(overlap, unit.Text, joinSep)
				if len(unit.Figures) > 0 {
					next.Figures = shiftFigures(unit.Figures, visibleLength(next.Text)-visibleLength(unit.Text))
				}
				currentTokens = tokenizeStr(overlap) + unitTokens
				next.TKNums = intPtr(currentTokens)
				next.PDFPositions = mergeGeneralPositions(previous.PDFPositions, next.PDFPositions)
				next.Positions = mergeGeneralPositions(previous.Positions, next.Positions)
				merged = append(merged, next)
			} else {
				merged = append(merged, unit)
				currentTokens = unitTokens
			}
			current = len(merged) - 1
			continue
		}
		mergeGeneralChunk(previous, unit, joinSep)
		previous.Image = mergedImage
		previous.DocType = "text"
		if startsBlock || !isHeadingLayout(unit.Layout) {
			clearStructuralLayout(previous)
		}
		currentTokens = projected
		previous.TKNums = intPtr(currentTokens)
	}
	return merged
}

func isShortMarkdownHeading(unit schema.ChunkDoc) bool {
	if !isHeadingLayout(unit.Layout) {
		return false
	}
	return tokenizeStr(markdownHeadingContent(unit.Text)) < 50
}

func markdownHeadingContent(text string) string {
	text = strings.TrimSpace(text)
	if len(text) == 0 || text[0] != '#' {
		return text
	}
	level := 0
	for level < len(text) && text[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level == len(text) || text[level] != ' ' {
		return text
	}
	return strings.TrimSpace(text[level:])
}

const (
	maxMarkdownImageDimension = 8192
	maxMarkdownImagePixels    = 32 * 1024 * 1024
)

func mergeMarkdownImagesChecked(first, second string) (string, bool) {
	if first == "" {
		return second, true
	}
	if second == "" || first == second {
		return first, true
	}
	firstImage, firstOK := decodeMarkdownImage(first)
	secondImage, secondOK := decodeMarkdownImage(second)
	if !firstOK || !secondOK {
		return first, false
	}
	width := firstImage.Bounds().Dx()
	if secondImage.Bounds().Dx() > width {
		width = secondImage.Bounds().Dx()
	}
	height := firstImage.Bounds().Dy() + secondImage.Bounds().Dy()
	if !markdownImageWithinLimits(width, height) {
		return first, false
	}
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(canvas, image.Rect(0, 0, firstImage.Bounds().Dx(), firstImage.Bounds().Dy()), firstImage, image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(0, firstImage.Bounds().Dy(), secondImage.Bounds().Dx(), canvas.Bounds().Dy()), secondImage, image.Point{}, draw.Src)
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, canvas); err != nil {
		return first, false
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(encoded.Bytes()), true
}

func markdownImageWithinLimits(width, height int) bool {
	if width <= 0 || height <= 0 || width > maxMarkdownImageDimension || height > maxMarkdownImageDimension {
		return false
	}
	return width <= maxMarkdownImagePixels/height
}

func decodeMarkdownImage(value string) (image.Image, bool) {
	payload := value
	if marker := strings.Index(value, "base64,"); marker >= 0 {
		payload = value[marker+len("base64,"):]
	} else if strings.HasPrefix(value, "data:") {
		marker := strings.IndexByte(value, ',')
		if marker < 0 {
			return nil, false
		}
		payload = value[marker+1:]
	}
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, false
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || !markdownImageWithinLimits(config.Width, config.Height) {
		return nil, false
	}
	decoded, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, false
	}
	return decoded, true
}

func (c *GeneralChunkerComponent) chunkSpreadsheet(ctx context.Context, upstream schema.ChunkerFromUpstream) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("GeneralChunker: %w", err)
	}
	units := schema.PickChunks(upstream.Chunks, upstream.JSONResult)
	if len(units) == 0 {
		return emptyOutputs(), nil
	}
	attachGeneralMediaContext(units, c.param.TableContextSize, c.param.ImageContextSize, nil)
	chunks := make([]schema.ChunkDoc, 0, len(units))
	for _, unit := range units {
		if itemDocType(unit) == "table" && tableDataOf(unit) != nil {
			chunks = append(chunks, c.splitSpreadsheetTable(unit, upstream.DocID)...)
			continue
		}
		chunks = append(chunks, cloneChunkDoc(unit))
	}
	childrenPattern := compileDelimPattern(c.param.ChildrenDelimiters)
	chunks = finalizeGeneralChunks(chunks, childrenPattern)
	if len(chunks) == 0 {
		return emptyOutputs(), nil
	}
	return chunkOutputs(chunks), nil
}

// splitSpreadsheetTable enforces the ChunkTokenSize budget on a table
// segment: sub-tables replicate the caption and header rows, and the
// row-aligned positions matrix is sliced per sub-table (R11) so each chunk
// carries exactly its own rows' tuples. A segment that fits is emitted
// whole; a split whose matrix cannot be aligned to the markup rows drops
// positions rather than pointing every sub-table row at the full matrix (R1).
//
// The budget covers data rows only — the replicated header is fixed
// boilerplate and does not consume the per-part allowance (see
// splitLargeTable). docID attributes the oversized-header warning.
//
// The legacy path merged adjacent rows by token budget into multi-row chunks
// and deferred the header; a segment now passes through whole unless the
// budget forces a cut, and the header repeats in every part.
func (c *GeneralChunkerComponent) splitSpreadsheetTable(unit schema.ChunkDoc, docID string) []schema.ChunkDoc {
	td := tableDataOf(unit)
	if td == nil {
		return []schema.ChunkDoc{cloneChunkDoc(unit)}
	}
	// Parser positions align with the structured grid until splitting is done.
	// Emitted chunks use preview order: first data row, then remaining ranges.
	var matrix [][]float64
	aligned := false
	if unit.SheetIndex != nil && json.Unmarshal(unit.Positions, &matrix) == nil && len(matrix) == len(td.Grid) {
		aligned = true
		for _, tuple := range matrix {
			if len(tuple) != 5 {
				aligned = false
				break
			}
		}
	}
	parts, ranges, headerRows := splitLargeTable(td, c.param.ChunkTokenSize, tokenizeStr, docID)
	if ranges == nil {
		// The whole table fits one chunk: render it as HTML on Text so the
		// persisted content and the id (hash of Text) stay byte-consistent and
		// the UI can display a real table. TableData is dropped, never indexed.
		out := cloneChunkDoc(unit)
		out.Text = tableutil.RenderTableHTML(td)
		out.TableData = nil
		if aligned {
			out.Positions = spreadsheetPreviewPositions(matrix, td.HeaderRows)
		}
		return []schema.ChunkDoc{out}
	}
	out := make([]schema.ChunkDoc, 0, len(parts))
	for i, part := range parts {
		piece := cloneChunkDoc(unit)
		// Text carries the sub-table rendered as HTML so the persisted content
		// and the chunk id (hash of Text) stay byte-consistent and the UI can
		// display a real table. The structured TableData is dropped here and is
		// never serialized to the index.
		piece.Text = tableutil.RenderTableHTML(&part)
		piece.TableData = nil
		piece.Positions = nil
		lo := headerRows + ranges[i][0]
		hi := headerRows + ranges[i][1]
		if aligned && hi <= len(matrix) {
			sub := make([][]float64, 0, headerRows+hi-lo)
			sub = append(sub, matrix[:headerRows]...)
			sub = append(sub, matrix[lo:hi]...)
			piece.Positions = spreadsheetPreviewPositions(sub, headerRows)
		}
		out = append(out, piece)
	}
	return out
}

// spreadsheetPreviewPositions chooses the first data row as the scroll target
// after row-aligned slicing is complete. Header-only chunks keep their order.
func spreadsheetPreviewPositions(matrix [][]float64, headerRows int) json.RawMessage {
	if headerRows > 0 && headerRows < len(matrix) {
		first := matrix[headerRows]
		copy(matrix[1:headerRows+1], matrix[:headerRows])
		matrix[0] = first
	}
	encoded, _ := json.Marshal(matrix)
	return encoded
}

func (c *GeneralChunkerComponent) chunkGeneral(ctx context.Context, upstream schema.ChunkerFromUpstream) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("GeneralChunker: %w", err)
	}
	units := schema.PickChunks(upstream.Chunks, upstream.JSONResult)
	if len(units) == 0 {
		return emptyOutputs(), nil
	}
	primaryPattern := compileDelimPattern(c.param.Delimiters)
	childrenPattern := compileDelimPattern(c.param.ChildrenDelimiters)
	customDelimiter := hasCustomDelim(c.param.Delimiters)
	if !customDelimiter {
		attachGeneralMediaContext(units, c.param.TableContextSize, c.param.ImageContextSize, primaryPattern)
		units = separateGeneralTextBlocks(units, false)
	}
	units = splitGeneralUnits(units, primaryPattern, !customDelimiter)
	if customDelimiter {
		attachGeneralMediaContext(units, c.param.TableContextSize, c.param.ImageContextSize, primaryPattern)
	} else {
		units = mergeGeneralUnits(units, c.param.ChunkTokenSize, c.param.OverlappedPercent, "")
	}
	units = finalizeGeneralChunks(units, childrenPattern)
	if len(units) == 0 {
		return emptyOutputs(), nil
	}
	prepareParents(ctx, units)
	return chunkOutputs(units), nil
}

// mergeGeneralUnits implements the general OVER_CAP policy. A text unit is
// appended while the current chunk is at or below the overlap-scaled target;
// the append itself may cross the target. Oversized units remain indivisible.
// It consumes units and reuses their backing array. Callers must use the returned slice.
func mergeGeneralUnits(units []schema.ChunkDoc, target int, overlapPct float64, joinSep string) []schema.ChunkDoc {
	merged, _ := mergeGeneralUnitsWithSources(units, nil, target, overlapPct, joinSep)
	return merged
}

// mergeGeneralUnitsWithSources consumes units like mergeGeneralUnits. When
// sources is supplied, each input row must have a corresponding entry. Use the
// returned source spans with the merged rows; they may share storage with sources.
func mergeGeneralUnitsWithSources(units []schema.ChunkDoc, sources [][]pdfSourceSpan, target int, overlapPct float64, joinSep string) ([]schema.ChunkDoc, [][]pdfSourceSpan) {
	overlapPct = max(0, min(100, overlapPct))
	threshold := float64(target) * (100 - overlapPct) / 100
	merged := units[:0]
	var mergedSources [][]pdfSourceSpan
	tracked := sources != nil
	current := -1

	for index, unit := range units {
		if itemDocType(unit) != "text" {
			merged = append(merged, cloneChunkDoc(unit))
			if tracked {
				mergedSources = append(mergedSources, sources[index])
			}
			current = -1
			continue
		}
		if strings.TrimSpace(unit.Text) == "" {
			continue
		}

		count := generalUnitTokens(unit)
		unit.DocType = "text"
		clearStructuralLayout(&unit)
		unit.TKNums = intPtr(count)
		if count > target {
			merged = append(merged, cloneChunkDoc(unit))
			if tracked {
				mergedSources = append(mergedSources, sources[index])
			}
			current = -1
			continue
		}
		if current < 0 || float64(intValue(merged[current].TKNums)) > threshold {
			merged = append(merged, cloneChunkDoc(unit))
			if tracked {
				mergedSources = append(mergedSources, sources[index])
			}
			current = len(merged) - 1
			continue
		}

		if tracked {
			if mergedSources[current] == nil || sources[index] == nil {
				mergedSources[current] = nil
			} else {
				offset := len(removeTag(merged[current].Text))
				if merged[current].Text != "" && unit.Text != "" {
					offset += len(removeTag(joinSep))
				}
				for _, span := range sources[index] {
					span.start += offset
					span.end += offset
					mergedSources[current] = append(mergedSources[current], span)
				}
			}
		}
		mergeGeneralChunk(&merged[current], unit, joinSep)
	}

	clear(units[len(merged):])
	return applyGeneralOverlapWithSources(merged, mergedSources, overlapPct, joinSep)
}

func sameSpreadsheetTable(first, second schema.ChunkDoc) bool {
	if first.SheetIndex != nil || second.SheetIndex != nil {
		return first.SheetIndex != nil && second.SheetIndex != nil && *first.SheetIndex == *second.SheetIndex
	}
	if firstSheet, firstOK := spreadsheetPositionSheet(first); firstOK {
		secondSheet, secondOK := spreadsheetPositionSheet(second)
		return secondOK && firstSheet == secondSheet
	}
	if first.Sheet != "" || second.Sheet != "" {
		return first.Sheet != "" && second.Sheet != "" && first.Sheet == second.Sheet
	}
	return false
}

func spreadsheetPositionSheet(doc schema.ChunkDoc) (float64, bool) {
	row, ok := firstPositionRow(lineRecord{positions: doc.Positions})
	if !ok {
		return 0, false
	}
	return row[0], true
}

func generalUnitTokens(unit schema.ChunkDoc) int {
	if unit.TKNums != nil && *unit.TKNums > 0 {
		return *unit.TKNums
	}
	return tokenizeStr(unit.Text)
}

func mergeGeneralChunk(dst *schema.ChunkDoc, src schema.ChunkDoc, joinSep string) {
	if dst.Text != "" && src.Text != "" {
		dst.Text += joinSep
	}
	if len(src.Figures) > 0 {
		dst.Figures = appendShiftedFigures(dst.Figures, src.Figures, visibleLength(dst.Text))
	}
	dst.Text += src.Text
	dst.TKNums = intPtr(intValue(dst.TKNums) + generalUnitTokens(src))
	dst.PDFPositions = mergeGeneralPositions(dst.PDFPositions, src.PDFPositions)
	dst.Positions = mergeGeneralPositions(dst.Positions, src.Positions)
	mergeGeneralMetadata(dst, src)
}

func mergeGeneralMetadata(dst *schema.ChunkDoc, src schema.ChunkDoc) {
	if dst.Image == "" {
		dst.Image = src.Image
	}
	if dst.ImgID == "" {
		dst.ImgID = src.ImgID
	}
	if dst.MediaRef == nil {
		dst.MediaRef = src.MediaRef
	}
	if dst.Layout == "" {
		dst.Layout = src.Layout
	}
	if dst.LayoutType == "" {
		dst.LayoutType = src.LayoutType
	}
	if dst.LayoutNo == "" {
		dst.LayoutNo = src.LayoutNo
	}
	if dst.PageNumber == nil {
		dst.PageNumber = src.PageNumber
	}
	if dst.Mom == "" {
		dst.Mom = src.Mom
	}
	if dst.Sheet == "" {
		dst.Sheet = src.Sheet
	}
	if dst.SheetIndex == nil {
		dst.SheetIndex = src.SheetIndex
	}

	if dst.Extra == nil && len(src.Extra) > 0 {
		dst.Extra = make(map[string]json.RawMessage, len(src.Extra))
	}
	for key, value := range src.Extra {
		if _, exists := dst.Extra[key]; !exists {
			dst.Extra[key] = append(json.RawMessage(nil), value...)
		}
	}
}

func mergeGeneralPositions(first, second json.RawMessage) json.RawMessage {
	if positions := mergePositionMatrix(first, second); positions != nil {
		encoded, err := json.Marshal(positions)
		if err == nil {
			return encoded
		}
	}
	return extendRawJSONArray(first, second)
}

func applyGeneralOverlap(chunks []schema.ChunkDoc, overlapPct float64, joinSep string) []schema.ChunkDoc {
	result, _ := applyGeneralOverlapWithSources(chunks, nil, overlapPct, joinSep)
	return result
}

func applyGeneralOverlapWithSources(chunks []schema.ChunkDoc, sources [][]pdfSourceSpan, overlapPct float64, joinSep string) ([]schema.ChunkDoc, [][]pdfSourceSpan) {
	if overlapPct <= 0 {
		return chunks, sources
	}
	previousText := -1
	for i := range chunks {
		if itemDocType(chunks[i]) != "text" {
			previousText = -1
			continue
		}
		if previousText >= 0 {
			prefix, _ := computeOverlapPrefix(chunks[previousText].Text, overlapPct)
			if prefix != "" {
				current := cloneChunkDoc(chunks[i])
				joined := joinGeneralOverlapText(prefix, current.Text, joinSep)
				if sources != nil {
					previous := chunks[previousText]
					previousVisible := removeTag(previous.Text)
					if sources[previousText] == nil || sources[i] == nil || !strings.HasSuffix(previousVisible, prefix) {
						sources[i] = nil
					} else {
						start := len(previousVisible) - len(prefix)
						spans := slicePDFSourceSpans(sources[previousText], previousVisible, start, len(previousVisible))
						offset := len(removeTag(joined)) - len(removeTag(current.Text))
						for _, span := range sources[i] {
							span.start += offset
							span.end += offset
							spans = append(spans, span)
						}
						sources[i] = spans
					}
				}
				if len(current.Figures) > 0 {
					current.Figures = shiftFigures(current.Figures, visibleLength(joined)-visibleLength(current.Text))
				}
				current.Text = joined
				current.TKNums = intPtr(tokenizeStr(current.Text))
				chunks[i] = current
			}
		}
		previousText = i
	}
	return chunks, sources
}

func joinGeneralOverlapText(prefix, text, separator string) string {
	if prefix == "" {
		return text
	}
	if text == "" || separator == "" {
		return prefix + text
	}
	if strings.HasSuffix(prefix, separator) || strings.HasPrefix(text, separator) {
		return prefix + text
	}
	return prefix + separator + text
}

// splitGeneralUnitsDroppingRecordPrefix splits grouped DOCX records and drops
// the leading custom-delimiter record prefix (for example "问："). A custom
// (backtick) delimiter is a split instruction, not content:
// naive_merge_docx/_build_cks drops it and strips each flushed record. Inline
// delimiter matches are dropped by splitByDelim drop mode.
func splitGeneralUnitsDroppingRecordPrefix(units []schema.ChunkDoc, pattern *regexp.Regexp, recordPrefixes []string) []schema.ChunkDoc {
	result := make([]schema.ChunkDoc, 0, len(units))
	for _, unit := range units {
		unit = cloneChunkDoc(unit)
		unit.Text = normalizeGeneralNewlines(itemTextOrFallback(unit))
		unit.DocType = itemDocType(unit)
		clearStructuralLayout(&unit)
		if unit.DocType != "text" {
			unit.TKNums = intPtr(tokenizeStr(unit.Text))
			result = append(result, unit)
			continue
		}
		rest := dropLeadingRecordPrefix(unit.Text, recordPrefixes)
		if pattern == nil || !pattern.MatchString(rest) {
			if len(unit.Figures) > 0 {
				unit.Figures = shiftFigures(unit.Figures, visibleLength(strings.TrimLeftFunc(rest, unicode.IsSpace))-visibleLength(unit.Text))
			}
			unit.Text = strings.TrimSpace(rest)
			if unit.Text == "" && !hasMediaPayload(unit) {
				continue
			}
			unit.TKNums = intPtr(tokenizeStr(unit.Text))
			result = append(result, unit)
			continue
		}
		parts := splitByDelim(rest, pattern, false)
		filtered := make([]string, 0, len(parts))
		for _, part := range parts {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			filtered = append(filtered, part)
		}
		dropFigureDelimiters(&unit, rest, pattern)
		result = appendGeneralSplitPieces(result, unit, filtered, nil)
	}
	return result
}

// dropLeadingRecordPrefix removes the first matching custom-delimiter record
// prefix from a grouped DOCX record. The original text is matched first so a
// delimiter that includes leading whitespace wins over a shorter prefix found
// only after trimming, mirroring the compiled pattern's earliest match. The
// whitespace-trimmed text is a fallback for delimiters after indentation.
func dropLeadingRecordPrefix(text string, prefixes []string) string {
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(text, prefix) {
			return text[len(prefix):]
		}
	}
	trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
	for _, prefix := range prefixes {
		if prefix != "" && strings.HasPrefix(trimmed, prefix) {
			return trimmed[len(prefix):]
		}
	}
	return text
}

func splitGeneralUnits(units []schema.ChunkDoc, pattern *regexp.Regexp, keepDelimiter bool) []schema.ChunkDoc {
	result := make([]schema.ChunkDoc, 0, len(units))
	for _, unit := range units {
		unit = cloneChunkDoc(unit)
		unit.Text = normalizeGeneralNewlines(itemTextOrFallback(unit))
		unit.DocType = itemDocType(unit)
		clearStructuralLayout(&unit)
		if unit.DocType != "text" || pattern == nil || !pattern.MatchString(unit.Text) {
			unit.TKNums = intPtr(tokenizeStr(unit.Text))
			result = append(result, unit)
			continue
		}
		parts := splitByDelim(unit.Text, pattern, keepDelimiter)
		if keepDelimiter {
			parts = foldWhitespaceSegments(parts)
		} else {
			parts = slices.DeleteFunc(parts, func(part string) bool { return strings.TrimSpace(part) == "" })
			dropFigureDelimiters(&unit, unit.Text, pattern)
		}
		result = appendGeneralSplitPieces(result, unit, parts, nil)
	}
	return result
}

func normalizeGeneralNewlines(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

// appendGeneralSplitPieces appends one output piece per text part, slicing the
// source paragraph bbox via slicePositionsByCounts so adjacent pieces abut
// instead of each carrying the full paragraph box. Parser position tags
// (@@...##) carry no visual height and are excluded from the ratio, mirroring
// the Token path (chunkFromItem/splitOversizedText).
func appendGeneralSplitPieces(out []schema.ChunkDoc, unit schema.ChunkDoc, parts []string, sources []pdfSourceSpan) []schema.ChunkDoc {
	out = slices.Grow(out, len(parts))
	if len(parts) == 0 {
		return appendStandaloneFigures(out, unit.Figures)
	}
	var pdfSliced, posSliced []json.RawMessage
	cursor := 0
	for i, part := range parts {
		piece := cloneChunkDoc(unit)
		piece.Text = part
		piece.TKNums = intPtr(tokenizeStr(part))
		positioned := false
		if sources != nil {
			if offset := strings.Index(unit.Text[cursor:], part); offset >= 0 {
				start := cursor + offset
				cursor = start + len(part)
				spans := slicePDFSourceSpans(sources, unit.Text, start, cursor)
				pdfPositions, positions := pdfSourcePositions(spans)
				if len(pdfPositions) > 0 || len(positions) > 0 {
					piece.PDFPositions, piece.Positions = pdfPositions, positions
					positioned = true
				}
			}
		}
		if !positioned && (len(unit.PDFPositions) > 0 || len(unit.Positions) > 0) {
			if pdfSliced == nil {
				counts := make([]int, len(parts))
				for index, text := range parts {
					counts[index] = utf8.RuneCountInString(removeTag(text))
				}
				pdfSliced, posSliced = slicePositionsByCounts(unit.PDFPositions, unit.Positions, counts)
			}
			piece.PDFPositions, piece.Positions = pdfSliced[i], posSliced[i]
		}
		out = append(out, piece)
	}
	if unit.Mom == "" {
		splitFigures(unit, out[len(out)-len(parts):])
	}
	return out
}

// finalizeGeneralChunks drops empty chunks after media context and on-demand
// PDF cropping have run, then applies the shared child-delimiter split.
func finalizeGeneralChunks(chunks []schema.ChunkDoc, childrenPattern *regexp.Regexp) []schema.ChunkDoc {
	visible := make([]schema.ChunkDoc, 0, len(chunks))
	for _, chunk := range chunks {
		chunk.Text = removeTag(chunk.Text)
		// A cached preview can use surrounding text. A bare region without
		// a successful crop still has no image to attach to that text.
		if strings.TrimSpace(chunk.Text) == "" && !hasMediaPayload(chunk) {
			if chunk.MediaRef == nil || strings.TrimSpace(canonicalChunkText(chunk)) == "" {
				continue
			}
		}
		visible = append(visible, chunk)
	}
	visible = splitGeneralChildren(visible, childrenPattern)
	for i := range visible {
		visible[i].TKNums = intPtr(tokenizeStr(visible[i].Text))
	}
	return visible
}

// splitGeneralChildren keeps the matched child delimiter attached to the
// preceding child. This matches the legacy General/naive path; the shared
// TokenChunker splitByChildren helper intentionally drops delimiters and is
// therefore not reused here.
func splitGeneralChildren(chunks []schema.ChunkDoc, pattern *regexp.Regexp) []schema.ChunkDoc {
	return splitGeneralChildrenWithSources(chunks, nil, pattern)
}

func splitGeneralChildrenWithSources(chunks []schema.ChunkDoc, sources [][]pdfSourceSpan, pattern *regexp.Regexp) []schema.ChunkDoc {
	if pattern == nil {
		return chunks
	}
	result := make([]schema.ChunkDoc, 0, len(chunks))
	for index, chunk := range chunks {
		if itemDocType(chunk) != "text" {
			result = append(result, chunk)
			continue
		}
		mom := strings.TrimPrefix(chunk.Text, "\n")
		raw := splitKeepingGeneralDelimiter(chunk.Text, pattern)
		parts := make([]string, 0, len(raw))
		for _, part := range raw {
			if strings.TrimSpace(part) == "" {
				continue
			}
			parts = append(parts, part)
		}
		if len(parts) == 0 {
			result = append(result, chunk)
			continue
		}
		var spans []pdfSourceSpan
		if sources != nil {
			spans = sources[index]
		}
		if len(chunk.Figures) > 0 {
			chunk.Figures = shiftFigures(chunk.Figures, visibleLength(mom)-visibleLength(chunk.Text))
		}
		chunk.Mom = mom
		result = appendGeneralSplitPieces(result, chunk, parts, spans)
	}
	return result
}

func splitKeepingGeneralDelimiter(text string, pattern *regexp.Regexp) []string {
	matches := pattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 {
		return []string{text}
	}
	result := make([]string, 0, len(matches)+1)
	cursor := 0
	for _, match := range matches {
		if match[0] > cursor {
			result = append(result, text[cursor:match[1]])
		}
		cursor = match[1]
	}
	if cursor < len(text) {
		result = append(result, text[cursor:])
	}
	return result
}

func init() {
	MustRegisterChunker(ComponentNameGeneralChunker)
}
