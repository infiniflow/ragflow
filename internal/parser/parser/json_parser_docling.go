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

package parser

import (
	"encoding/base64"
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
		// Page furniture, background layers and running headers/footers are
		// not body content.
		if !doclingIsContent(node) {
			continue
		}
		if collection == "groups" && strings.EqualFold(strings.TrimSpace(stringValue(node["label"])), "inline") {
			// An inline group is one paragraph that Docling split by formatting.
			paragraph, floats := doclingJSONInlineGroup(document, node, heights, visited, owned)
			if paragraph != nil {
				items = append(items, paragraph)
			}
			for _, floated := range slices.Backward(floats) {
				pending = append(pending, floated)
			}
			continue
		}
		if collection == "pictures" {
			if item := doclingJSONPictureItem(document, node, heights); item != nil {
				items = append(items, item)
			}
			// Text recognized inside the picture follows it as body text.
			// Its captions and footnotes are owned and skipped on the way.
			nested, _ := node["children"].([]any)
			for _, child := range slices.Backward(nested) {
				pending = append(pending, child)
			}
			continue
		}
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
	for _, key := range []string{"tables", "pictures"} {
		entries, _ := document[key].([]any)
		for _, raw := range entries {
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
	}
	return owned
}

// doclingJSONPictureItem keeps a picture's captions and footnotes with the
// picture, and an embedded data URI image when the export carries one. A
// picture with neither has nothing to index.
func doclingJSONPictureItem(document, node map[string]any, heights map[int]float64) map[string]any {
	text := joinExternalText("",
		doclingJSONAttachedTexts(document, node["captions"]),
		doclingJSONAttachedTexts(document, node["footnotes"]))
	dataURI := doclingJSONPictureDataURI(node)
	if text == "" && dataURI == "" {
		return nil
	}
	item := map[string]any{DocTypeKey: DocTypeImage, "layout": "figure"}
	if text != "" {
		item["text"] = text
	}
	if dataURI != "" {
		item["image"] = dataURI
	}
	doclingJSONApplyProv(item, node, heights)
	return item
}

func doclingJSONPictureDataURI(node map[string]any) string {
	img, _ := node["image"].(map[string]any)
	uri := strings.TrimSpace(stringValue(img["uri"]))
	header, payload, ok := strings.Cut(uri, ",")
	if !ok {
		return ""
	}
	header = strings.ToLower(strings.TrimSpace(header))
	if !strings.HasPrefix(header, "data:image/") || !strings.HasSuffix(header, ";base64") {
		return ""
	}
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return ""
	}
	if _, err := base64.StdEncoding.DecodeString(payload); err != nil {
		return ""
	}
	return header + "," + payload
}

// doclingJSONInlineGroup joins the text under an inline group, through any
// groups nested in it, into one paragraph. A table or picture cannot be part
// of a paragraph: it is handed back in floats, to follow the paragraph as its
// own item.
func doclingJSONInlineGroup(document, group map[string]any, heights map[int]float64, visited, owned map[string]bool) (map[string]any, []any) {
	var (
		parts     []string
		floats    []any
		firstPage int
		positions [][]any
	)
	var walk func(node map[string]any)
	walk = func(node map[string]any) {
		for _, ref := range doclingRefs(node["children"]) {
			if visited[ref] || owned[ref] {
				continue
			}
			child, collection := doclingJSONNode(document, ref)
			if child == nil {
				continue
			}
			if collection == "tables" || collection == "pictures" {
				floats = append(floats, map[string]any{"$ref": ref})
				continue
			}
			visited[ref] = true
			if !doclingIsContent(child) {
				continue
			}
			if collection == "texts" {
				if text := doclingText(child); text != "" {
					parts = append(parts, text)
					for _, prov := range doclingProvs(child) {
						page, ok := doclingProvPage(prov)
						if !ok || page > doclingMaxSourcePageCount {
							continue
						}
						if firstPage == 0 {
							firstPage = page
						}
						if position := doclingProvPosition(prov, heights); position != nil {
							positions = append(positions, position)
						}
					}
				}
			}
			walk(child)
		}
	}
	walk(group)
	if len(parts) == 0 {
		return nil, floats
	}
	item := map[string]any{"text": strings.Join(parts, " ") + "\n", DocTypeKey: DocTypeText}
	if firstPage > 0 {
		item["page_number"] = firstPage
	}
	if valid := validPDFPositions(positions); len(valid) > 0 {
		item["positions"] = valid
		item["_pdf_positions"] = valid
	}
	return item, floats
}

func doclingJSONAttachedTexts(document map[string]any, raw any) []string {
	var texts []string
	for _, ref := range doclingRefs(raw) {
		node, _ := doclingJSONNode(document, ref)
		if node == nil || !doclingIsContent(node) {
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
		// Docling keeps the text as read from the page in "orig".
		text = doclingText(node)
	}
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
