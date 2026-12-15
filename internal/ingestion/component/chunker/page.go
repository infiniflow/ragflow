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

// PageChunker emits one chunk per upstream slide or page.
// It is the faithful Go port of the `presentation` chunk method, whose
// docstring states: "Every page will be treated as a chunk."
//
// When upstream items carry `slide_number` (presentation slides), PageChunker
// aggregates all items belonging to the same slide (text, rendered tables, and
// VLM image descriptions) into a single chunk carrying `page_number` and the
// slide's primary visual attachment. Oversized slides exceeding
// defaultMaxSlideChunkTokens are split within budget while preserving the slide
// heading, table headers/rowspans, and page number.
package chunker

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"unicode/utf8"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/imageupload"
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/tokenizer"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	defaultMaxSlideChunkTokens = 2048
	maxSlideHeadingRunes       = 120
)

type pageChunkerParam struct{ chunkerImageParam }

func (p *pageChunkerParam) Update(conf map[string]any) {
	p.updateImageOptions(conf)
}

func (pageChunkerParam) Defaults() pageChunkerParam {
	return pageChunkerParam{}
}

func (pageChunkerParam) Validate() error { return nil }

type PageChunkerComponent struct {
	name  string
	param pageChunkerParam
}

func NewPageChunker(params map[string]any) (runtime.Component, error) {
	p := pageChunkerParam{}.Defaults()
	(&p).Update(params)
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &PageChunkerComponent{
		name:  ComponentNamePageChunker,
		param: p,
	}, nil
}

func (c *PageChunkerComponent) Inputs() map[string]string { return ChunkerInputs }

func (c *PageChunkerComponent) Outputs() map[string]string { return ChunkerOutputs }

func (c *PageChunkerComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	if inputs == nil {
		return emptyOutputs(), nil
	}
	upstream, err := decodeChunkerFromUpstream(inputs)
	if err != nil {
		return inputErrorOutput(err), nil
	}

	items := schema.PickChunks(upstream.Chunks, upstream.JSONResult)
	if len(items) == 0 {
		return emptyOutputs(), nil
	}
	if c.param.forwardImage && imageupload.FromContext(ctx) != nil {
		return chunkOutputs(items), nil
	}
	if hasSlideNumberItems(items) {
		if c.param.enabled(ctx, upstream) {
			images := make(map[int][]imageAttachment)
			docs := buildSlideChunks(items, defaultMaxSlideChunkTokens, images)
			blocks := make([]imageBlock, len(docs))
			for i, doc := range docs {
				blocks[i] = imageBlock{chunk: doc, images: images[i]}
			}
			return publishImageBlocks(ctx, db, upstream, blocks, nil)
		}
		items = mergeSlideItems(items, defaultMaxSlideChunkTokens)
		if len(items) == 0 {
			return emptyOutputs(), nil
		}
	} else if items := c.param.imageItems(ctx, upstream); len(items) > 0 {
		blocks := splitImageBlocks(items, nil, func(body []schema.ChunkDoc, sources [][]pdfSourceSpan) ([]schema.ChunkDoc, [][]pdfSourceSpan) {
			return body, sources
		})
		return publishImageBlocks(ctx, db, upstream, blocks, nil)
	}
	return chunkOutputs(items), nil
}

func hasSlideNumberItems(items []schema.ChunkDoc) bool {
	for _, it := range items {
		if _, ok := slideNumberOf(it); ok {
			return true
		}
	}
	return false
}

func slideNumberOf(doc schema.ChunkDoc) (int, bool) {
	if len(doc.Extra) > 0 {
		if raw, exists := doc.Extra["slide_number"]; exists && len(raw) > 0 {
			var n float64
			if err := json.Unmarshal(raw, &n); err == nil && int(n) > 0 {
				return int(n), true
			}
			var s string
			if err := json.Unmarshal(raw, &s); err == nil {
				if parsed, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && parsed > 0 {
					return parsed, true
				}
			}
		}
	}
	return 0, false
}

type slideUnit struct {
	figure *imageAttachment
	text   string
	table  *entity.TableData
}

type slideGroup struct {
	slideNum    int
	units       []slideUnit
	mediaRef    *entity.MediaRef
	inlineImage string
}

// mergeSlideItems collapses per-element presentation items sharing a
// slide_number into one chunk per slide. Non-slide items (without slide_number)
// are emitted in order alongside slide groups.
func mergeSlideItems(items []schema.ChunkDoc, maxTokens int) []schema.ChunkDoc {
	return buildSlideChunks(items, maxTokens, nil)
}

func buildSlideChunks(items []schema.ChunkDoc, maxTokens int, images map[int][]imageAttachment) []schema.ChunkDoc {
	if maxTokens <= 0 {
		maxTokens = defaultMaxSlideChunkTokens
	}
	groupsBySlide := make(map[int]*slideGroup)
	type slot struct {
		group    *slideGroup
		fallback schema.ChunkDoc
	}
	slots := make([]slot, 0, len(items))

	for index, item := range items {
		slideNum, ok := slideNumberOf(item)
		if !ok {
			slots = append(slots, slot{fallback: item})
			continue
		}
		g, exists := groupsBySlide[slideNum]
		if !exists {
			g = &slideGroup{slideNum: slideNum}
			groupsBySlide[slideNum] = g
			slots = append(slots, slot{group: g})
		}

		// Pick the primary visual attachment for the slide (preferring the
		// largest browser-renderable MediaRef payload so a main figure/diagram
		// wins over smaller graphics and unrenderable metafiles never emit
		// broken img_id references, falling back to inline image).
		if item.MediaRef != nil && isRenderableSlideImageMIME(item.MediaRef.MIME) {
			if g.mediaRef == nil || item.MediaRef.Size > g.mediaRef.Size {
				refCopy := *item.MediaRef
				g.mediaRef = &refCopy
				g.inlineImage = ""
			}
		} else if g.mediaRef == nil && g.inlineImage == "" && strings.TrimSpace(item.Image) != "" {
			g.inlineImage = item.Image
		}

		if images != nil && isDocumentFigure(item) {
			g.units = append(g.units, slideUnit{figure: &imageAttachment{figure: &items[index], occurrence: index}})
			continue
		}
		text := strings.TrimSpace(item.Text)
		if item.TableData != nil && len(item.TableData.Grid) > 0 {
			// decodeChunkerFromUpstream materializes table HTML into item.Text;
			// skip that synthetic copy so structured TableData always reaches
			// splitOversizedSlideTable, while preserving any genuine extra text.
			rendered := strings.TrimSpace(tableutil.RenderTableHTML(item.TableData))
			if text != "" && text != rendered {
				g.units = append(g.units, slideUnit{text: text})
			}
			if rendered != "" {
				g.units = append(g.units, slideUnit{text: rendered, table: item.TableData})
			}
		} else if text != "" {
			g.units = append(g.units, slideUnit{text: text})
		}
	}

	out := make([]schema.ChunkDoc, 0, len(slots))
	for _, s := range slots {
		if s.group == nil {
			out = append(out, s.fallback)
			continue
		}
		g := s.group
		if len(g.units) == 0 {
			if g.mediaRef == nil && g.inlineImage == "" {
				continue
			}
			out = append(out, buildSlideChunkDoc(g.slideNum, "", "image", g.mediaRef, g.inlineImage))
			continue
		}
		out = append(out, splitSlideUnits(g.slideNum, g.units, maxTokens, g.mediaRef, g.inlineImage, images, len(out))...)
	}
	return out
}

func splitSlideUnits(slideNum int, units []slideUnit, maxTokens int, mediaRef *entity.MediaRef, inlineImage string, images map[int][]imageAttachment, base int) []schema.ChunkDoc {
	attach := func(i, offset int, fig *imageAttachment) {
		a := *fig
		a.offset = offset
		images[base+i] = append(images[base+i], a)
	}
	rendered := make([]string, 0, len(units))
	for _, u := range units {
		if u.text != "" {
			rendered = append(rendered, u.text)
		}
	}
	if len(rendered) == 0 && images == nil {
		return nil
	}
	full := strings.Join(rendered, "\n")
	fullTokens := tokenizeStr(full)
	if fullTokens <= maxTokens {
		if images != nil {
			end := 0
			for _, u := range units {
				if u.figure != nil {
					attach(0, end, u.figure)
					continue
				}
				if end > 0 {
					end++
				}
				end += len(u.text)
			}
		}
		return []schema.ChunkDoc{buildSlideChunkDoc(slideNum, full, "text", mediaRef, inlineImage)}
	}

	heading := ""
	if units[0].table == nil && len(rendered) > 0 {
		heading = extractSlideHeading(rendered[0])
	}
	headingOverhead := 0
	if heading != "" {
		headingOverhead = tokenizeStr(heading + "\n")
		if headingOverhead >= maxTokens {
			heading = ""
			headingOverhead = 0
		}
	}

	assemble := func(subIdx int, parts []string) string {
		body := strings.Join(parts, "\n")
		if subIdx > 0 && heading != "" && !strings.HasPrefix(body, heading) {
			return heading + "\n" + body
		}
		return body
	}

	var subTexts []string
	var current []string

	flush := func() {
		if len(current) == 0 {
			return
		}
		subTexts = append(subTexts, assemble(len(subTexts), current))
		current = nil
	}

	// Reserve headingOverhead across the whole split path (including units[0]),
	// because a single multi-line first unit can split across multiple sub-chunks
	// whose continuation chunks all prepend the repeated heading.
	subBudget := maxTokens
	if headingOverhead > 0 {
		subBudget = max(1, maxTokens-headingOverhead)
	}

	var appendSegment func(seg string, isTable bool)
	appendSegment = func(seg string, isTable bool) {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			return
		}
		if len(current) > 0 {
			candidate := assemble(len(subTexts), append(append([]string(nil), current...), seg))
			if tokenizeStr(candidate) > maxTokens {
				flush()
			}
		}
		if !isTable && len(current) == 0 {
			if assembledTokens := tokenizeStr(assemble(len(subTexts), []string{seg})); assembledTokens > maxTokens {
				tighter := max(1, tokenizeStr(seg)-(assembledTokens-maxTokens))
				if pieces := splitOversizedLine(seg, tighter); len(pieces) > 1 {
					for _, p := range pieces {
						appendSegment(p, false)
					}
					return
				}
			}
		}
		current = append(current, seg)
	}

	for _, u := range units {
		if u.figure != nil {
			attach(len(subTexts), len(assemble(len(subTexts), current)), u.figure)
			continue
		}
		if u.table != nil {
			for _, tblSeg := range splitOversizedSlideTable(u.table, u.text, subBudget) {
				appendSegment(tblSeg, true)
			}
			continue
		}
		for _, txtSeg := range splitOversizedSlideText(u.text, subBudget) {
			appendSegment(txtSeg, false)
		}
	}
	flush()

	common.Debug("PageChunker: split oversized slide",
		zap.Int("slide_number", slideNum),
		zap.Int("tokens", fullTokens),
		zap.Int("max_tokens", maxTokens),
		zap.Int("sub_chunks", len(subTexts)))

	out := make([]schema.ChunkDoc, 0, len(subTexts))
	for i, text := range subTexts {
		var ref *entity.MediaRef
		var img string
		if i == 0 {
			ref = mediaRef
			img = inlineImage
		}
		out = append(out, buildSlideChunkDoc(slideNum, text, "text", ref, img))
	}
	return out
}

func splitOversizedSlideTable(td *entity.TableData, full string, budget int) []string {
	if full == "" {
		full = strings.TrimSpace(tableutil.RenderTableHTML(td))
	}
	if full == "" {
		return nil
	}
	if tokenizeStr(full) <= budget || len(td.Grid) <= 1 {
		return []string{full}
	}
	headerRows := min(max(0, td.HeaderRows), len(td.Grid))
	dataRows := td.Grid[headerRows:]
	if len(dataRows) == 0 {
		return []string{full}
	}

	// Partition data rows into minimal contiguous span groups so chained
	// rowspans stay atomic and each complete span group is budgeted *before*
	// being added to a slide batch (preventing a trailing span group from
	// dragging an otherwise splittable batch over the budget).
	type rowSpanGroup struct {
		start  int
		end    int
		tokens int
	}
	headerGrid := td.Grid[:headerRows]
	headerTokens := tokenizeStr(tableutil.RenderTableHTML(&entity.TableData{
		Grid:       headerGrid,
		HeaderRows: headerRows,
		Caption:    td.Caption,
	}))
	emptyWrapper := tokenizeStr(tableutil.RenderTableHTML(&entity.TableData{Caption: td.Caption}))
	dataBudget := max(1, budget-headerTokens)

	var groups []rowSpanGroup
	for gStart := 0; gStart < len(dataRows); {
		gEnd := gStart + 1
		for r := gStart; r < gEnd; r++ {
			for _, cell := range dataRows[r] {
				if !cell.Covered && cell.RowSpan > 1 {
					if reach := min(len(dataRows), r+cell.RowSpan); reach > gEnd {
						gEnd = reach
					}
				}
			}
		}
		groupTokens := tokenizeStr(tableutil.RenderTableHTML(&entity.TableData{
			Grid:    dataRows[gStart:gEnd],
			Caption: td.Caption,
		})) - emptyWrapper
		groups = append(groups, rowSpanGroup{start: gStart, end: gEnd, tokens: max(0, groupTokens)})
		gStart = gEnd
	}
	if len(groups) <= 1 {
		return []string{full}
	}

	renderSlice := func(start, end int) string {
		part := entity.TableData{
			Caption:    td.Caption,
			HeaderRows: headerRows,
			Grid: append(cloneHeaderGridForPart(headerGrid, dataRows, start, end, headerRows),
				partDataRows(dataRows, start, end, headerRows)...),
		}
		return strings.TrimSpace(tableutil.RenderTableHTML(&part))
	}

	var out []string
	batchStart := 0
	batchEnd := 0
	batchTokens := 0
	flush := func() {
		if batchEnd <= batchStart {
			return
		}
		if rendered := renderSlice(batchStart, batchEnd); rendered != "" {
			out = append(out, rendered)
		}
		batchStart = batchEnd
		batchTokens = 0
	}

	for _, g := range groups {
		if batchEnd > batchStart {
			over := batchTokens+g.tokens > dataBudget
			if !over && batchTokens+g.tokens > dataBudget-16 {
				over = tokenizeStr(renderSlice(batchStart, g.end)) > budget
			}
			if over {
				flush()
			}
		}
		if batchEnd == batchStart {
			batchStart = g.start
		}
		batchEnd = g.end
		batchTokens += g.tokens
	}
	flush()
	if len(out) == 0 {
		return []string{full}
	}
	return out
}

func splitOversizedSlideText(text string, budget int) []string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}
	if tokenizeStr(trimmed) <= budget {
		return []string{trimmed}
	}
	lines := splitNonEmptyLines(trimmed)
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if tokenizeStr(line) <= budget {
			out = append(out, line)
			continue
		}
		out = append(out, splitOversizedLine(line, budget)...)
	}
	return out
}

func splitOversizedLine(line string, budget int) []string {
	var out []string
	rem := strings.TrimSpace(line)
	for rem != "" {
		if budget <= 0 || tokenizeStr(rem) <= budget {
			out = append(out, rem)
			break
		}
		prefix := tokenizer.TrimContentToTokenLimit(rem, budget)
		if prefix == "" || len(prefix) >= len(rem) {
			_, size := utf8.DecodeRuneInString(rem)
			prefix = rem[:size]
		} else if cut := strings.LastIndexByte(prefix, ' '); cut > len(prefix)/2 {
			prefix = prefix[:cut]
		}
		if piece := strings.TrimSpace(prefix); piece != "" {
			out = append(out, piece)
		}
		rem = strings.TrimSpace(rem[len(prefix):])
	}
	return out
}

func extractSlideHeading(firstPart string) string {
	trimmed := strings.TrimSpace(firstPart)
	if trimmed == "" || strings.HasPrefix(trimmed, "<table") {
		return ""
	}
	line := trimmed
	if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
		line = strings.TrimSpace(trimmed[:idx])
	}
	if line == "" || utf8.RuneCountInString(line) > maxSlideHeadingRunes {
		return ""
	}
	return line
}

func splitNonEmptyLines(s string) []string {
	raw := strings.Split(s, "\n")
	lines := make([]string, 0, len(raw))
	for _, line := range raw {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

func isRenderableSlideImageMIME(mime string) bool {
	m := strings.ToLower(strings.TrimSpace(mime))
	if semi := strings.IndexByte(m, ';'); semi >= 0 {
		m = strings.TrimSpace(m[:semi])
	}
	switch m {
	case "", "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp", "image/bmp":
		return true
	default:
		return false
	}
}

func buildSlideChunkDoc(slideNum int, text, docType string, mediaRef *entity.MediaRef, inlineImage string) schema.ChunkDoc {
	doc := schema.ChunkDoc{
		DocType:    docType,
		PageNumber: intPtr(slideNum),
		MediaRef:   mediaRef,
		Image:      inlineImage,
	}
	setChunkText(&doc, text)
	return doc
}

func init() {
	MustRegisterChunker(ComponentNamePageChunker)
}
