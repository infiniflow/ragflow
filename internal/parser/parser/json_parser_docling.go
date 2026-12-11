package parser

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"ragflow/internal/entity"
)

func parseDoclingJSONItems(document map[string]any) ([]map[string]any, bool) {
	if schema, _ := document["schema_name"].(string); schema != "DoclingDocument" {
		return nil, false
	}
	body, ok := document["body"].(map[string]any)
	if !ok {
		return nil, false
	}

	heights := doclingPageHeights(document)
	owned := doclingJSONOwnedRefs(document)
	children, _ := body["children"].([]any)
	// Walk the body tree in reading order. The arrays store referenced nodes.
	pending := slices.Clone(children)
	slices.Reverse(pending)
	visited := make(map[string]bool)
	items := make([]map[string]any, 0)
	for len(pending) > 0 {
		last := len(pending) - 1
		child, _ := pending[last].(map[string]any)
		pending = pending[:last]
		ref, _ := child["$ref"].(string)
		if visited[ref] || owned[ref] {
			continue
		}
		node, collection := doclingJSONNode(document, ref)
		if node == nil {
			continue
		}
		visited[ref] = true
		if collection == "tables" {
			items = append(items, doclingJSONTableItems(document, node, heights)...)
			// A table's children are its captions and cell text, already
			// captured in the rendered table item.
			for _, childRef := range doclingRefs(node["children"]) {
				visited[childRef] = true
			}
			continue
		}
		nested, _ := node["children"].([]any)
		for _, child := range slices.Backward(nested) {
			pending = append(pending, child)
		}
		if collection == "texts" {
			if item := doclingJSONTextItem(node, heights); item != nil {
				items = append(items, item)
			}
		}
	}
	return items, true
}

func doclingJSONOwnedRefs(document map[string]any) map[string]bool {
	owned := make(map[string]bool)
	tables, _ := document["tables"].([]any)
	for _, raw := range tables {
		node, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		for _, ref := range doclingRefs(node["captions"]) {
			owned[ref] = true
		}
		for _, ref := range doclingRefs(node["footnotes"]) {
			owned[ref] = true
		}
	}
	return owned
}

func doclingJSONAttachedTexts(document map[string]any, raw any) []string {
	var texts []string
	for _, ref := range doclingRefs(raw) {
		node, _ := doclingJSONNode(document, ref)
		if node == nil {
			continue
		}
		if text := doclingText(node); text != "" {
			texts = append(texts, text)
		}
	}
	return texts
}

func doclingJSONTableItems(document, node map[string]any, heights map[int]float64) []map[string]any {
	data, _ := node["data"].(map[string]any)
	item := externalTableItem(ExternalBlock{
		Type:      ExternalBlockTable,
		HTML:      doclingTableHTML(data),
		Captions:  doclingJSONAttachedTexts(document, node["captions"]),
		Footnotes: doclingJSONAttachedTexts(document, node["footnotes"]),
	}, "")
	if item == nil {
		return nil
	}
	doclingJSONApplyProv(item, node, heights)
	// externalTableItem keeps footnotes in item["text"] expecting PDF
	// normalization to split them out; chunkers only materialize TableData
	// when a table item's text is empty.
	normalized := appendPDFItem(nil, item)
	out := make([]map[string]any, 0, len(normalized))
	for _, docItem := range normalized {
		out = append(out, docItem.ToMap())
	}
	return out
}

func doclingJSONNode(document map[string]any, ref string) (map[string]any, string) {
	path, local := strings.CutPrefix(ref, "#/")
	if !local {
		return nil, ""
	}
	collection, index, _ := strings.Cut(path, "/")
	switch collection {
	case "texts", "groups", "pictures", "tables", "key_value_items", "form_items":
	default:
		return nil, ""
	}
	entries, _ := document[collection].([]any)
	i, err := strconv.Atoi(index)
	if err != nil || i < 0 || i >= len(entries) || strconv.Itoa(i) != index {
		return nil, ""
	}
	node, _ := entries[i].(map[string]any)
	return node, collection
}

func doclingJSONTextItem(node map[string]any, heights map[int]float64) map[string]any {
	text, _ := node["text"].(string)
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if !strings.HasSuffix(text, "\n") {
		// General chunking concatenates adjacent text items.
		text += "\n"
	}
	item := map[string]any{"text": text, DocTypeKey: DocTypeText}
	switch label, _ := node["label"].(string); label {
	case "title", "section_header":
		level := 1
		if value, ok := numericAny(node["level"]); ok && value >= 1 && value <= 6 {
			level = int(value)
		}
		item["layout"] = "heading"
		item["heading_level"] = level
	}

	doclingJSONApplyProv(item, node, heights)
	return item
}

func doclingJSONApplyProv(item, node map[string]any, heights map[int]float64) {
	var positions [][]any
	for _, prov := range doclingProvs(node) {
		page, ok := numericAny(prov["page_no"])
		if !ok || page < 1 || page > doclingMaxSourcePageCount || page != math.Trunc(page) {
			continue
		}
		if _, found := item["page_number"]; !found {
			item["page_number"] = int(page)
			if td, ok := item["table"].(*entity.TableData); ok && td != nil {
				td.Page = int(page)
			}
		}
		if position := doclingProvPosition(prov, heights); position != nil {
			positions = append(positions, position)
		}
	}
	if positions := validPDFPositions(positions); len(positions) > 0 {
		item["positions"] = positions
		item["_pdf_positions"] = positions
	}
}

// doclingPageHeights maps 1-based page numbers to page heights from the
// Docling pages metadata, used to flip BOTTOMLEFT bounding boxes.
func doclingPageHeights(content map[string]any) map[int]float64 {
	heights := map[int]float64{}
	for page, size := range doclingPageSizes(content) {
		if size[1] > 0 {
			heights[page] = size[1]
		}
	}
	return heights
}

// doclingProvPosition converts a Docling provenance entry (1-based page_no and
// bbox {l, t, r, b}) into a [page, left, right, top, bottom] row with top above
// bottom.
func doclingProvPosition(prov map[string]any, heights map[int]float64) []any {
	page, ok := numericAny(prov["page_no"])
	if !ok || page < 1 {
		return nil
	}
	bbox, _ := prov["bbox"].(map[string]any)
	var v [4]float64
	for i, key := range []string{"l", "t", "r", "b"} {
		n, ok := numericAny(bbox[key])
		if !ok {
			return nil
		}
		v[i] = n
	}
	left, top, right, bottom := v[0], v[1], v[2], v[3]
	if origin, _ := bbox["coord_origin"].(string); strings.EqualFold(origin, "BOTTOMLEFT") {
		h := heights[int(page)]
		if h <= 0 {
			return nil
		}
		top, bottom = h-top, h-bottom
	}
	if left > right {
		left, right = right, left
	}
	if top > bottom {
		top, bottom = bottom, top
	}
	return []any{int(page), left, right, top, bottom}
}
