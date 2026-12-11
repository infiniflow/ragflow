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
	"ragflow/internal/parser/tableutil"
	"ragflow/internal/tokenizer"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	defaultMaxSlideChunkTokens = 2048
	maxSlideHeadingRunes       = 120
)

type pageChunkerParam struct{}

func (p *pageChunkerParam) Update(conf map[string]any) {}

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
	return c.invoke(ctx, inputs)
}

// invoke emits one chunk per slide (when items carry slide_number) or preserves
// one chunk per upstream page record otherwise.
func (c *PageChunkerComponent) invoke(_ context.Context, inputs map[string]any) (map[string]any, error) {
	if inputs == nil {
		return emptyOutputs(), nil
	}
	upstream, err := decodeChunkerFromUpstream(inputs)
	if err != nil {
		return inputErrorOutput(err), nil
	}

	items := slideItems(schema.PickChunks(upstream.Chunks, upstream.JSONResult), nil)
	if len(items) == 0 {
		return emptyOutputs(), nil
	}
	if hasSlideNumberItems(items) {
		items = mergeSlideItems(items, defaultMaxSlideChunkTokens)
		if len(items) == 0 {
			return emptyOutputs(), nil
		}
	}
	return chunkOutputs(items), nil
}

// slideItems returns the per-slide records, preferring JSONResult and
// falling back to Chunks.
func slideItems(items, chunks []schema.ChunkDoc) []schema.ChunkDoc {
	if len(items) > 0 {
		return items
	}
	return chunks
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

func isDecorativeSlideItem(doc schema.ChunkDoc) bool {
	if len(doc.Extra) == 0 {
		return false
	}
	raw, exists := doc.Extra[entity.SlideDecorativeKey]
	if !exists || len(raw) == 0 {
		return false
	}
	var decorative bool
	return json.Unmarshal(raw, &decorative) == nil && decorative
}

type slideUnit struct {
	text  string
	table *entity.TableData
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
	if maxTokens <= 0 {
		maxTokens = defaultMaxSlideChunkTokens
	}
	groupsBySlide := make(map[int]*slideGroup)
	type slot struct {
		isSlide  bool
		slideNum int
		fallback schema.ChunkDoc
	}
	slots := make([]slot, 0, len(items))

	for _, item := range items {
		slideNum, ok := slideNumberOf(item)
		if !ok {
			slots = append(slots, slot{isSlide: false, fallback: item})
			continue
		}
		g, exists := groupsBySlide[slideNum]
		if !exists {
			g = &slideGroup{slideNum: slideNum}
			groupsBySlide[slideNum] = g
			slots = append(slots, slot{isSlide: true, slideNum: slideNum})
		}

		// Pick the primary visual attachment for the slide (preferring the
		// largest browser-renderable MediaRef payload so a main figure/diagram
		// wins over smaller graphics, decorative VLM-NONE images never shadow
		// real diagrams, and unrenderable metafiles never emit broken img_id
		// references, falling back to inline image).
		if !isDecorativeSlideItem(item) {
			if item.MediaRef != nil && isRenderableSlideImageMIME(item.MediaRef.MIME) {
				if g.mediaRef == nil || item.MediaRef.Size > g.mediaRef.Size {
					refCopy := *item.MediaRef
					g.mediaRef = &refCopy
					g.inlineImage = ""
				}
			} else if g.mediaRef == nil && g.inlineImage == "" && strings.TrimSpace(item.Image) != "" {
				g.inlineImage = item.Image
			}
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
			g.units = append(g.units, slideUnit{table: item.TableData})
		} else if text != "" {
			g.units = append(g.units, slideUnit{text: text})
		}
	}

	out := make([]schema.ChunkDoc, 0, len(slots))
	for _, s := range slots {
		if !s.isSlide {
			out = append(out, s.fallback)
			continue
		}
		g := groupsBySlide[s.slideNum]
		if g == nil {
			continue
		}
		if len(g.units) == 0 {
			if g.mediaRef == nil && g.inlineImage == "" {
				continue
			}
			out = append(out, buildSlideChunkDoc(g.slideNum, "", "image", g.mediaRef, g.inlineImage))
			continue
		}
		out = append(out, splitSlideUnits(g.slideNum, g.units, maxTokens, g.mediaRef, g.inlineImage)...)
	}
	return out
}

func splitSlideUnits(slideNum int, units []slideUnit, maxTokens int, mediaRef *entity.MediaRef, inlineImage string) []schema.ChunkDoc {
	rendered := make([]string, 0, len(units))
	for _, u := range units {
		if u.table != nil {
			if html := strings.TrimSpace(tableutil.RenderTableHTML(u.table)); html != "" {
				rendered = append(rendered, html)
			}
		} else if u.text != "" {
			rendered = append(rendered, u.text)
		}
	}
	if len(rendered) == 0 {
		return nil
	}
	full := strings.Join(rendered, "\n")
	fullTokens := tokenizeStr(full)
	if fullTokens <= maxTokens {
		return []schema.ChunkDoc{buildSlideChunkDoc(slideNum, full, "text", mediaRef, inlineImage)}
	}

	heading := ""
	if units[0].table == nil {
		heading = extractSlideHeading(units[0].text)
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
		if u.table != nil {
			for _, tblSeg := range splitOversizedSlideTable(u.table, subBudget) {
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

func splitOversizedSlideTable(td *entity.TableData, budget int) []string {
	full := strings.TrimSpace(tableutil.RenderTableHTML(td))
	if full == "" {
		return nil
	}
	if tokenizeStr(full) <= budget || len(td.Grid) <= 1 {
		return []string{full}
	}
	headerRows := min(max(0, td.HeaderRows), len(td.Grid))
	headerTokens := tokenizeStr(tableutil.RenderTableHTML(&entity.TableData{
		Grid:       td.Grid[:headerRows],
		HeaderRows: headerRows,
		Caption:    td.Caption,
	}))
	dataBudget := max(1, budget-headerTokens)
	parts, _, _ := splitLargeTable(td, dataBudget, tokenizeStr, "")
	if len(parts) == 0 {
		return []string{full}
	}
	out := make([]string, 0, len(parts))
	for i := range parts {
		if rendered := strings.TrimSpace(tableutil.RenderTableHTML(&parts[i])); rendered != "" {
			out = append(out, rendered)
		}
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
	page := slideNum
	doc := schema.ChunkDoc{
		DocType:    docType,
		PageNumber: &page,
		MediaRef:   mediaRef,
		Image:      inlineImage,
	}
	setChunkText(&doc, text)
	return doc
}

func init() {
	MustRegisterChunker(ComponentNamePageChunker)
}
