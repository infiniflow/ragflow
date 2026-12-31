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
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

type chunkerImageParam struct {
	imageStrategy string
	forwardImage  bool
}

func (p *chunkerImageParam) updateImageOptions(params map[string]any) {
	p.forwardImage, _ = params[schema.ForwardImageSource].(bool)
	p.imageStrategy, _ = params[schema.ImageStrategyKey].(string)
}

func (p chunkerImageParam) references(ctx context.Context) bool {
	return (p.imageStrategy == schema.ImageReferences || p.forwardImage) && component.ImageUploadRunFromContext(ctx) != nil
}

// prepareBody keeps the chunker's existing splitting rules. A downstream
// chunker can receive figures already positioned by PageChunker.
func (p chunkerImageParam) prepareBody(ctx context.Context, up *schema.ChunkerFromUpstream) bool {
	if !p.references(ctx) {
		return false
	}
	items := schema.PickChunks(up.Chunks, up.JSONResult)
	if !slices.ContainsFunc(items, isDocumentFigure) {
		return slices.ContainsFunc(items, func(item schema.ChunkDoc) bool { return len(item.Figures) > 0 })
	}

	up.Chunks = detachFigures(items, isPDFSource(*up))
	up.JSONResult = nil
	return true
}

func isDocumentFigure(item schema.ChunkDoc) bool {
	if itemDocType(item) != "image" {
		return false
	}
	if item.MediaRef != nil {
		return isRenderableImageMIME(item.MediaRef.MIME, true)
	}
	if header, _, ok := strings.Cut(item.Image, ","); ok && strings.HasPrefix(header, "data:") {
		return isRenderableImageMIME(header[5:], true)
	}
	return item.Image != ""
}

// The document image endpoint also converts TIFF to PNG for inline references.
func isRenderableImageMIME(mime string, allowTIFF bool) bool {
	mime, _, _ = strings.Cut(mime, ";")
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "", "image/png", "image/jpeg", "image/jpg", "image/gif", "image/webp", "image/bmp":
		return true
	case "image/tiff", "image/tif":
		return allowTIFF
	default:
		return false
	}
}

// Use PDF coordinates only to locate images. Preserve parser order for
// text extraction, including when parsers emit figures at the end.
func figureReadingOrder(items []schema.ChunkDoc, pdf bool) []int {
	if pdf {
		return pdfReadingOrder(items)
	}
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	return order
}

// Take figures out of the text budget. Page boundaries constrain ownership,
// never the chunker's choice of where to split. Unowned figures stay standalone.
func detachFigures(items []schema.ChunkDoc, pdf bool) []schema.ChunkDoc {
	order := figureReadingOrder(items, pdf)
	attached := make([]bool, len(items))
	for i := 0; i < len(items); {
		if !isDocumentFigure(items[order[i]]) {
			i++
			continue
		}
		end := i + 1
		for end < len(items) && isDocumentFigure(items[order[end]]) {
			end++
		}
		for j := i; j < end; j++ {
			idx := order[j]
			source := &items[idx]
			fig := schema.ChunkFigure{Source: source, Index: idx}
			parent, _ := source.StringField("parent_table_id")
			if i > 0 {
				prev := &items[order[i-1]]
				table, _ := prev.StringField("source_table_id")
				if parent != "" && table == parent && itemDocType(*prev) == "table" || parent == "" && sameBodyPage(*prev, *source) {
					if offset := nonNegativeIndex(source.Fields["text_offset"]); offset != nil {
						fig.Offset = *offset
						fig.Leading = *offset == 0
						prev.Figures = append(prev.Figures, fig)
					} else {
						appendFigure(prev, fig)
					}
					attached[idx] = true
					continue
				}
			}
			if parent == "" && end < len(items) && sameBodyPage(items[order[end]], *source) {
				next := &items[order[end]]
				fig.Leading = true
				next.Figures = append(next.Figures, fig)
				attached[idx] = true
			}
		}
		i = end
	}
	body := make([]schema.ChunkDoc, 0, len(items))
	for i, item := range items {
		if !attached[i] {
			body = append(body, item)
		}
	}
	return body
}

func sameBodyPage(body, figure schema.ChunkDoc) bool {
	if itemDocType(body) != "text" || strings.TrimSpace(body.Text) == "" {
		return false
	}
	p, q := imagePage(body), imagePage(figure)
	return p == 0 || q == 0 || p == q
}

// A delimiter can consume all of the text associated with an image.
func appendStandaloneFigures(out []schema.ChunkDoc, figures []schema.ChunkFigure) []schema.ChunkDoc {
	for _, f := range figures {
		out = append(out, *f.Source)
	}
	return out
}

func appendFigure(doc *schema.ChunkDoc, fig schema.ChunkFigure) {
	fig.Offset = visibleLength(doc.Text)
	doc.Figures = append(doc.Figures, fig)
}

func visibleLength(text string) int { return utf8.RuneCountInString(removeTag(text)) }

func shiftFigures(figures []schema.ChunkFigure, n int) []schema.ChunkFigure {
	if len(figures) == 0 || n == 0 {
		return figures
	}
	return appendShiftedFigures(nil, figures, n)
}

// Shift only the appended copies. The source may still be used by another split.
func appendShiftedFigures(dst, src []schema.ChunkFigure, offset int) []schema.ChunkFigure {
	start := len(dst)
	dst = append(dst, src...)
	for i := start; i < len(dst); i++ {
		dst[i].Offset = max(0, dst[i].Offset+offset)
	}
	return dst
}

// takeFigures removes the anchors in a completed piece from the remaining
// source anchors. Repeated headings contribute to size, but not to start.
func takeFigures(remaining *[]schema.ChunkFigure, start, size int, last bool) []schema.ChunkFigure {
	var own []schema.ChunkFigure
	for len(*remaining) > 0 {
		f := (*remaining)[0]
		if !last && (f.Offset > start+size || f.Leading && f.Offset == start+size) {
			break
		}
		*remaining = (*remaining)[1:]
		f.Offset = min(size, max(0, f.Offset-start))
		own = append(own, f)
	}
	return own
}

// Project anchors onto the surviving text before splitting. A delimiter may
// itself contain the same text as a piece, so matching pieces in the original
// source cannot identify the correct occurrence.
func dropFigureDelimiters(src *schema.ChunkDoc, text string, pattern *regexp.Regexp) {
	if len(src.Figures) == 0 || pattern == nil {
		return
	}
	matches := pattern.FindAllStringIndex(text, -1)
	if len(matches) == 0 && text == src.Text {
		return
	}
	var body strings.Builder
	remaining := src.Figures
	src.Figures = nil
	cursor, start, kept := 0, visibleLength(src.Text)-visibleLength(text), 0
	for _, span := range splitDroppedDelimiterRanges(len(text), matches) {
		part := text[span[0]:span[1]]
		start += visibleLength(text[cursor:span[0]])
		size := visibleLength(part)
		own := takeFigures(&remaining, start, size, false)
		src.Figures = appendShiftedFigures(src.Figures, own, kept)
		body.WriteString(part)
		cursor = span[1]
		start += size
		kept += size
	}
	for _, f := range remaining {
		f.Offset = kept
		src.Figures = append(src.Figures, f)
	}
	src.Text = body.String()
}

// A chunker may trim whitespace between pieces. Search only the unconsumed
// text so repeated pieces keep their source order.
func locateFigureText(cursor *string, text string, offset int) (start, size int) {
	if before, after, ok := strings.Cut(*cursor, text); ok {
		offset += visibleLength(before)
		*cursor = after
	}
	return offset, visibleLength(text)
}

// A piece carries only its original figures. Overlap/heading copies shift
// their offsets but never copy the previous piece's images.
func splitFigures(src schema.ChunkDoc, parts []schema.ChunkDoc) {
	if len(src.Figures) == 0 || len(parts) == 0 {
		return
	}
	if len(parts) == 1 && parts[0].Text == src.Text {
		parts[0].Figures = src.Figures
		return
	}
	for i := range parts {
		parts[i].Figures = nil
	}
	remaining := src.Figures
	cursor, offset := src.Text, 0
	for i := range parts {
		if len(remaining) == 0 {
			break
		}
		part := &parts[i]
		start, size := locateFigureText(&cursor, part.Text, offset)
		part.Figures = takeFigures(&remaining, start, size, i == len(parts)-1)
		offset = start + size
	}
}

// The parent owns the full-text offsets. Carry its references once and
// disambiguate identical parent text using the first occurrence in the document.
func prepareParents(ctx context.Context, docs []schema.ChunkDoc) {
	run := component.ImageUploadRunFromContext(ctx)
	if run == nil || run.DatasetID == "" || run.DocumentID == "" {
		return
	}
	kbID, docID := run.DatasetID, run.DocumentID
	last, index := -1, 0
	for i := range docs {
		child := &docs[i]
		if child.Mom == "" || len(child.Figures) == 0 {
			continue
		}
		first := child.Figures[0].Index
		identity := strconv.Itoa(first)
		if first != last {
			last, index = first, 0
		} else {
			child.Figures = nil
		}
		child.SetField(schema.ParentImageIdentityKey, identity)
		owner := common.ParentChunkID(kbID, docID, child.Mom, identity)
		child.ID = common.ChunkID(docID, owner+"\x00"+strconv.Itoa(index)+"\x00"+child.Text)
		index++
	}
}

func imageOwnerID(docID, text string, figures []schema.ChunkFigure) string {
	return common.ChunkID(docID, text+"\x00figure:"+strconv.Itoa(figures[0].Index))
}

func uploadFigures(ctx context.Context, rows []map[string]any, kbID, docID string, figures []schema.ChunkFigure) ([]map[string]any, error) {
	run := component.ImageUploadRunFromContext(ctx)
	if run == nil || run.DatasetID != kbID || run.DocumentID != docID {
		return nil, fmt.Errorf("chunk image references require a matching ingestion task")
	}
	row := rows[0]
	body, _ := row["text"].(string)
	mom, _ := row["mom"].(string)
	ownerID := imageOwnerID(docID, body, figures)
	if mom != "" {
		identity, _ := row[schema.ParentImageIdentityKey].(string)
		ownerID = common.ParentChunkID(kbID, docID, mom, identity)
		body = mom
	} else {
		row["id"] = ownerID
	}
	size := utf8.RuneCountInString(body)
	refs := make([]entity.ChunkImageRef, 0, len(figures))
	for i, f := range figures {
		data, err := readChunkImage(ctx, *f.Source)
		if err != nil {
			return nil, fmt.Errorf("read figure %d: %w", f.Index, err)
		}
		if len(data) == 0 {
			return nil, fmt.Errorf("empty figure %d", f.Index)
		}
		key, err := run.Register(ctx, ownerID, i, data)
		if err != nil {
			return nil, err
		}
		imageID, err := uploadOneImage(ctx, ChunkImageUploader, kbID, key, data)
		if err != nil {
			return nil, err
		}
		ref := figureRef(*f.Source)
		ref.ImageID = imageID
		ref.TextOffset = min(f.Offset, size)
		refs = append(refs, ref)
	}
	if mom != "" {
		row[schema.ParentImageRefsKey] = refs
	} else {
		if err := entity.SetChunkImageRefs(row, refs); err != nil {
			return nil, err
		}
	}
	return assignFigureText(rows, body, figures, refs, docID, ownerID), nil
}

// Each figure contributes either a searchable description or ordinary caption
// context. Offsets remain relative to the unsplit owner.
func assignFigureText(rows []map[string]any, body string, figures []schema.ChunkFigure, refs []entity.ChunkImageRef, docID, ownerID string) []map[string]any {
	var children []map[string]any
	cursor, offset := body, 0
	hasBody := strings.TrimSpace(body) != ""
	index := 0
	for i, row := range rows {
		last := i+1 == len(rows)
		own := figures
		if !last {
			text, _ := row["text"].(string)
			start, size := locateFigureText(&cursor, text, offset)
			own = takeFigures(&figures, start, size, false)
			offset = start + size
		}
		var contextText strings.Builder
		for _, f := range own {
			ref := refs[index]
			index++
			text := strings.TrimSpace(removeTag(f.Source.Text))
			if hasBody && f.Source.Fields["vlm_caption"] != nil && text != "" {
				if ref.Caption != "" && !strings.Contains(text, ref.Caption) {
					text = ref.Caption + "\n" + text
				}
				children = append(children, map[string]any{
					"id":     common.ChunkID(docID, ownerID+"\x00image\x00"+strconv.Itoa(index-1)),
					"mom_id": ownerID, "text": text, "doc_type_kwd": "text",
					"extra": map[string]any{"source_image_id": ref.ImageID},
				})
				continue
			}
			if text == "" {
				text = ref.Caption
			}
			if text != "" && !strings.Contains(body, text) {
				contextText.WriteByte('\n')
				contextText.WriteString(text)
			}
		}
		if contextText.Len() > 0 {
			below, _ := row["context_below"].(string)
			row["context_below"] = below + contextText.String()
		}
		if last || len(figures) == 0 {
			break
		}
	}
	return children
}

func figureRef(item schema.ChunkDoc) entity.ChunkImageRef {
	caption, _ := item.StringField("figure_caption")
	if caption == "" {
		caption, _ = item.StringField("alt")
	}
	if caption == "" {
		if item.Fields["vlm_caption"] != nil {
			caption, _ = item.StringField("vlm_caption")
		} else {
			caption = item.Text
		}
	}
	positions := parser.PDFPositionRowsFromJSON(item.PDFPositions)
	if len(positions) == 0 {
		positions = parser.PDFPositionRowsFromJSON(item.Positions)
	}
	ref := entity.ChunkImageRef{Page: imagePage(item), Positions: positions, Caption: strings.TrimSpace(removeTag(caption))}
	if parent, _ := item.StringField("parent_table_id"); parent != "" {
		ref.RowIndex = nonNegativeIndex(item.Fields["row_index"])
		ref.ColumnIndex = nonNegativeIndex(item.Fields["column_index"])
	} else if item.SheetIndex != nil {
		ref.RowIndex = nonNegativeIndex(item.Fields["row_start"])
		ref.ColumnIndex = nonNegativeIndex(item.Fields["col_start"])
	}
	return ref
}

func imagePage(unit schema.ChunkDoc) int {
	if slide, ok := slideNumberOf(unit); ok {
		return slide
	}
	if unit.PageNumber != nil && *unit.PageNumber > 0 {
		return *unit.PageNumber
	}
	row, ok := firstPositionRow(lineRecord{pdfPositions: unit.PDFPositions, positions: unit.Positions})
	if ok {
		return int(row[0])
	}
	return 0
}

func nonNegativeIndex(value any) *int {
	switch v := value.(type) {
	case int:
		if v >= 0 {
			return &v
		}
	case float64:
		if i := int(v); i >= 0 && float64(i) == v {
			return &i
		}
	}
	return nil
}
