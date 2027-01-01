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

package models

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"ragflow/internal/utility"
)

type paddleOCREntry struct {
	LogID     string          `json:"logId"`
	ErrorCode int             `json:"errorCode"`
	ErrorMsg  string          `json:"errorMsg"`
	Result    paddleOCRResult `json:"result"`
}

type paddleOCRPrunedResult struct {
	PageIndex *int    `json:"page_index"`
	Width     float64 `json:"width"`
	Height    float64 `json:"height"`
	Blocks    []struct {
		Text  string          `json:"block_content"`
		Label string          `json:"block_label"`
		BBox  json.RawMessage `json:"block_bbox"`
	} `json:"parsing_res_list"`
	RecTexts []string          `json:"rec_texts"`
	RecBoxes []json.RawMessage `json:"rec_boxes"`
}

type paddleOCRLayoutPage struct {
	Markdown struct {
		Text string `json:"text"`
	} `json:"markdown"`
	PrunedResult paddleOCRPrunedResult `json:"prunedResult"`
}

type paddleOCRTextPage struct {
	PrunedResult paddleOCRPrunedResult `json:"prunedResult"`
}

type paddleOCRResult struct {
	LayoutParsingResults []paddleOCRLayoutPage `json:"layoutParsingResults"`
	OcrResults           []paddleOCRTextPage   `json:"ocrResults"`
	DataInfo             struct {
		Pages []struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"pages"`
	} `json:"dataInfo"`
}

// decodePaddleOCREntries accepts JSON arrays, objects and JSONL. Rejecting
// malformed JSON prevents inferred page numbers from shifting silently.
func decodePaddleOCREntries[T any](body []byte) ([]T, error) {
	decoder := json.NewDecoder(bytes.NewReader(body))
	var entries []T
	for {
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("%w: paddleocr result: invalid JSON after byte %d: %w", ErrPaddleOCRNoReplay, decoder.InputOffset(), err)
		}
		if len(raw) > 0 && raw[0] == '[' {
			var group []T
			if err := json.Unmarshal(raw, &group); err != nil {
				return nil, fmt.Errorf("%w: paddleocr result: invalid entries: %w", ErrPaddleOCRNoReplay, err)
			}
			entries = append(entries, group...)
		} else {
			var entry T
			if err := json.Unmarshal(raw, &entry); err != nil {
				return nil, fmt.Errorf("%w: paddleocr result: invalid entry: %w", ErrPaddleOCRNoReplay, err)
			}
			entries = append(entries, entry)
		}
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: paddleocr result: no entries", ErrPaddleOCRNoReplay)
	}
	return entries, nil
}

func (r paddleOCRResult) hasExplicitFirstPage() bool {
	var index *int
	if len(r.LayoutParsingResults) > 0 {
		index = r.LayoutParsingResults[0].PrunedResult.PageIndex
	} else if len(r.OcrResults) > 0 {
		index = r.OcrResults[0].PrunedResult.PageIndex
	}
	return index != nil && *index >= 0
}

func (entry paddleOCREntry) warning(number int, pages []OCRPage, pageIdentityKnown bool) string {
	if entry.ErrorCode == 0 && len(pages) > 0 {
		return ""
	}
	warning := fmt.Sprintf("paddleocr result: entry %d (log_id=%q)", number, entry.LogID)
	if len(pages) > 0 && pageIdentityKnown {
		warning += fmt.Sprintf(" (source pages %d..%d)", pages[0].Index+1, pages[len(pages)-1].Index+1)
	}
	if entry.ErrorCode != 0 {
		return warning + fmt.Sprintf(": errorCode %d: %s", entry.ErrorCode, entry.ErrorMsg)
	}
	return warning + ": contains no pages"
}

func emptyPaddleOCRResultError(warnings []string, firstFailedEntry string) error {
	if len(warnings) == 0 {
		return fmt.Errorf("%w: paddleocr result: parsed empty text", ErrPaddleOCRNoReplay)
	}
	if firstFailedEntry == "" {
		firstFailedEntry = warnings[0]
	}
	return fmt.Errorf("%w: paddleocr result: no usable text; %s", ErrPaddleOCRNoReplay, firstFailedEntry)
}

// Failed entries are omitted only while subsequent source page identity stays
// known. The provider already processed the document, so no error permits replay.
func parsePaddleOCRResultBody(body []byte) (*OCRFileResponse, error) {
	entries, err := decodePaddleOCREntries[paddleOCREntry](body)
	if err != nil {
		return nil, err
	}
	response := &OCRFileResponse{}
	var text strings.Builder
	var firstFailedEntry string
	nextPage := 0
	pageIdentityKnown := true
	for i, entry := range entries {
		pages := paddleOCRPages(entry.Result, nextPage)
		pageIdentityKnown = pageIdentityKnown || entry.Result.hasExplicitFirstPage()
		if pageIdentityKnown {
			for _, page := range pages {
				if page.Index < nextPage {
					return nil, fmt.Errorf("%w: paddleocr result: entry %d (log_id=%q): source page index %d repeats or precedes an earlier page (next index %d)", ErrPaddleOCRNoReplay, i+1, entry.LogID, page.Index, nextPage)
				}
				nextPage = page.Index + 1
			}
		}
		if warning := entry.warning(i+1, pages, pageIdentityKnown); warning != "" {
			if entry.ErrorCode != 0 && firstFailedEntry == "" {
				firstFailedEntry = warning
			}
			response.Warnings = append(response.Warnings, warning)
			if len(pages) == 0 {
				pageIdentityKnown = false
			}
			continue
		}
		if !pageIdentityKnown {
			return nil, fmt.Errorf("%w: paddleocr result: entry %d (log_id=%q): source page identity unknown after failed entry", ErrPaddleOCRNoReplay, i+1, entry.LogID)
		}
		response.Pages = append(response.Pages, pages...)
		text.WriteString(paddleOCRText(entry.Result))
		text.WriteString("\n\n")
	}
	content := strings.TrimSpace(text.String())
	if content == "" && !hasOCRMediaBlocks(response.Pages) {
		return nil, emptyPaddleOCRResultError(response.Warnings, firstFailedEntry)
	}
	// A response that only carries media regions has no text; Text stays
	// non-nil and empty so callers can dereference it, while Pages still feeds
	// the PDF media path.
	response.Text = &content
	return response, nil
}

// paddleOCRProbeEntry is the part of a paddleOCREntry that verification checks.
// Pages are pointers so that a null page is not mistaken for an empty one.
type paddleOCRProbeEntry struct {
	LogID     string `json:"logId"`
	ErrorCode int    `json:"errorCode"`
	ErrorMsg  string `json:"errorMsg"`
	Result    struct {
		LayoutParsingResults []*paddleOCRLayoutPage `json:"layoutParsingResults"`
		OcrResults           []*paddleOCRTextPage   `json:"ocrResults"`
	} `json:"result"`
}

// verifyPaddleOCRProbeBody checks the response to a verification probe. A
// blank probe legitimately yields no text, so unlike parsePaddleOCRResultBody
// it requires only that every entry succeeded and holds at least one page, none
// of them null: a body that is not a PaddleX OCR response (such as `{}` from an
// unrelated service) still fails.
func verifyPaddleOCRProbeBody(body []byte) error {
	entries, err := decodePaddleOCREntries[paddleOCRProbeEntry](body)
	if err != nil {
		return err
	}
	for i, entry := range entries {
		if entry.ErrorCode != 0 {
			return fmt.Errorf("paddleocr result: entry %d (log_id=%q): errorCode %d: %s", i+1, entry.LogID, entry.ErrorCode, entry.ErrorMsg)
		}
		layouts, texts := entry.Result.LayoutParsingResults, entry.Result.OcrResults
		if len(layouts)+len(texts) == 0 {
			return fmt.Errorf("paddleocr result: entry %d (log_id=%q): contains no pages", i+1, entry.LogID)
		}
		if slices.Contains(layouts, nil) || slices.Contains(texts, nil) {
			return fmt.Errorf("paddleocr result: entry %d (log_id=%q): contains a null page", i+1, entry.LogID)
		}
	}
	return nil
}

func paddleOCRPages(result paddleOCRResult, nextPage int) []OCRPage {
	var pages []OCRPage
	appendPage := func(pruned paddleOCRPrunedResult, markdown string, ordinal int) {
		page := OCRPage{Index: nextPage, Width: pruned.Width, Height: pruned.Height}
		if pruned.PageIndex != nil && *pruned.PageIndex >= 0 {
			page.Index = *pruned.PageIndex
		}
		// dataInfo pages are ordinal within this result. An explicit source
		// index differing from that ordinal makes this fallback ambiguous.
		if ordinal < len(result.DataInfo.Pages) && (pruned.PageIndex == nil || *pruned.PageIndex == ordinal) {
			size := result.DataInfo.Pages[ordinal]
			if page.Width <= 0 {
				page.Width = size.Width
			}
			if page.Height <= 0 {
				page.Height = size.Height
			}
		}
		page.Blocks = pruned.blocks()
		hasText := false
		hasMedia := false
		for _, block := range page.Blocks {
			if strings.TrimSpace(utility.StripMarkdownImages(block.Text)) != "" {
				hasText = true
			}
			if IsOCRMediaLabel(block.Label) || IsOCRImageOnlyText(block.Text) {
				hasMedia = true
			}
		}
		if !hasText && strings.TrimSpace(markdown) != "" {
			if hasMedia {
				// Media blocks own page regions but no body text. Keep them and
				// append the Markdown only when it carries text of its own, so
				// neither the regions nor text that exists only in the Markdown
				// are dropped.
				if strings.TrimSpace(utility.StripMarkdownImages(markdown)) != "" {
					page.Blocks = append(page.Blocks, OCRBlock{Text: markdown})
				}
			} else {
				page.Blocks = []OCRBlock{{Text: markdown}}
			}
		}
		pages = append(pages, page)
		nextPage = page.Index + 1
	}
	for i, layout := range result.LayoutParsingResults {
		appendPage(layout.PrunedResult, layout.Markdown.Text, i)
	}
	if len(result.LayoutParsingResults) == 0 {
		for i, ocr := range result.OcrResults {
			appendPage(ocr.PrunedResult, "", i)
		}
	}
	return pages
}

// IsOCRMediaLabel reports whether a PaddleX layout label denotes a figure-like
// region. Such a block has no body text of its own but still carries a page
// region, so the page fallback must keep it and the PDF projection must emit a
// media item. chart_title and figure_title are captions, not media.
func IsOCRMediaLabel(label string) bool {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "figure", "image", "chart", "seal":
		return true
	}
	return false
}

// IsOCRImageOnlyText reports whether block text carries image markup but no
// body text. Some providers leave the layout label empty, so the label alone
// cannot decide whether a block is media.
func IsOCRImageOnlyText(text string) bool {
	return strings.TrimSpace(text) != "" && strings.TrimSpace(utility.StripMarkdownImages(text)) == ""
}

// hasOCRMediaBlocks reports whether any page kept a media region. Such a
// response has no text of its own but must still reach the PDF media path.
func hasOCRMediaBlocks(pages []OCRPage) bool {
	for _, page := range pages {
		for _, block := range page.Blocks {
			if IsOCRMediaLabel(block.Label) || IsOCRImageOnlyText(block.Text) {
				return true
			}
		}
	}
	return false
}

func (pruned paddleOCRPrunedResult) blocks() []OCRBlock {
	var blocks []OCRBlock
	for _, raw := range pruned.Blocks {
		// Match PaddleX PaddleOCR-VL's default markdown_ignore_labels for
		// structured output: paddlex/configs/pipelines/PaddleOCR-VL.yaml (release/3.7).
		switch strings.ToLower(strings.TrimSpace(raw.Label)) {
		case "header", "header_image", "footer", "footer_image", "number", "aside_text", "footnote":
			continue
		}
		blocks = append(blocks, OCRBlock{Text: raw.Text, Label: raw.Label, BBox: paddleOCRBox(raw.BBox)})
	}
	if len(pruned.Blocks) == 0 {
		for i, text := range pruned.RecTexts {
			var box []float64
			if i < len(pruned.RecBoxes) {
				box = paddleOCRBox(pruned.RecBoxes[i])
			}
			blocks = append(blocks, OCRBlock{Text: text, Label: "text", BBox: box})
		}
	}
	return blocks
}

func paddleOCRBox(raw json.RawMessage) []float64 {
	var coordinates []*float64
	if err := json.Unmarshal(raw, &coordinates); err != nil {
		return nil
	}
	if len(coordinates) != 4 && len(coordinates) != 8 {
		return nil
	}
	box := make([]float64, len(coordinates))
	for i, value := range coordinates {
		if value == nil || math.IsNaN(*value) || math.IsInf(*value, 0) {
			return nil
		}
		box[i] = *value
	}
	if len(box) == 8 {
		left, top, right, bottom := box[0], box[1], box[0], box[1]
		for i := 2; i < len(box); i += 2 {
			left = math.Min(left, box[i])
			right = math.Max(right, box[i])
			top = math.Min(top, box[i+1])
			bottom = math.Max(bottom, box[i+1])
		}
		box = []float64{left, top, right, bottom}
	}
	if box[2] <= box[0] || box[3] <= box[1] {
		return nil
	}
	return box
}

// paddleOCRText projects the service text for image OCR consumers. PDF parsing
// uses the independently preserved blocks and page geometry.
func paddleOCRText(result paddleOCRResult) string {
	var text strings.Builder
	appendTexts := func(pruned paddleOCRPrunedResult) {
		for _, block := range pruned.Blocks {
			text.WriteString(block.Text)
			text.WriteString("\n")
		}
		if len(pruned.Blocks) == 0 {
			for _, line := range pruned.RecTexts {
				text.WriteString(line)
				text.WriteString("\n")
			}
		}
	}
	for _, layout := range result.LayoutParsingResults {
		if strings.TrimSpace(layout.Markdown.Text) != "" {
			text.WriteString(layout.Markdown.Text)
		} else {
			appendTexts(layout.PrunedResult)
		}
		text.WriteString("\n\n")
	}
	if len(result.LayoutParsingResults) == 0 {
		for _, ocr := range result.OcrResults {
			appendTexts(ocr.PrunedResult)
		}
	}
	return strings.TrimSpace(text.String())
}
