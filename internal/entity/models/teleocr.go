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
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
	"image"
	_ "image/jpeg"
	"image/png"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ragflow/internal/common"

	"golang.org/x/image/draw"
)

const (
	teleOCRMaxSourcePixels = 8000 * 8000
	teleOCRLayoutImageEdge = 1036
	teleOCRMaxOutputTokens = 4096
)

const (
	teleOCRLayoutPrompt  = "\nAnalyze the image layout."
	teleOCRTextPrompt    = "\nPlease output the text content from the image."
	teleOCRTablePrompt   = "\nThis is the image of a table. Please output the table in OTSL format."
	teleOCRFormulaPrompt = "\nPlease write out the expression of the formula in the image using LaTeX format."
	teleOCRCodePrompt    = "\nThe image contains a code snippet, please output the parsing result."
	teleOCRSealPrompt    = "\nSeal Recognition:"
	teleOCRChartPrompt   = "\nThis is a scientific figure. Please extract the table implied by this figure."
)

var teleOCRBlockTypes = map[string]bool{
	"text": true, "title": true, "table": true, "image": true, "code": true,
	"algorithm": true, "header": true, "footer": true, "page_number": true,
	"page_footnote": true, "aside_text": true, "equation": true, "equation_block": true,
	"ref_text": true, "list": true, "phonetic": true, "table_caption": true,
	"image_caption": true, "code_caption": true, "table_footnote": true,
	"image_footnote": true, "unknown": true, "seal": true, "char": true,
}

var teleOCRLayoutLine = regexp.MustCompile(`^<box:([\d\s]+)><label:(\w+)><([^>]+)>$`)
var teleOCLTag = regexp.MustCompile(`<(?:fcel|ecel|lcel|ucel|xcel|nl)>`)

// TeleOCRModel drives a self-hosted TeleOCR model served by an
// OpenAI-compatible inference server such as vLLM.
type TeleOCRModel struct {
	*VllmModel
}

func NewTeleOCRModel(baseURL map[string]string, urlSuffix URLSuffix) *TeleOCRModel {
	return &TeleOCRModel{NewVllmModel(baseURL, urlSuffix)}
}

func (m *TeleOCRModel) Name() string { return "teleocr" }

func (m *TeleOCRModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewTeleOCRModel(baseURL, m.baseModel.URLSuffix)
}

func (m *TeleOCRModel) ListModels(ctx context.Context, config *APIConfig) ([]ListModelResponse, error) {
	models, err := m.VllmModel.ListModels(ctx, config)
	for i := range models {
		models[i].ModelTypes = []string{"ocr"}
	}
	return models, err
}

func (m *TeleOCRModel) CheckConnection(ctx context.Context, config *APIConfig) error {
	_, err := m.ListModels(ctx, config)
	return err
}

// VerifyOCRConnection checks the serving endpoint through the models endpoint
// instead of sending the generic one-pixel OCR probe.
func (m *TeleOCRModel) VerifyOCRConnection(ctx context.Context, config *APIConfig) error {
	return m.CheckConnection(ctx, config)
}

// ResolveImageOCREndpoint implements ImageOCREndpointResolver. The endpoint
// comes from the selected instance URL or the catalog URL map.
func (m *TeleOCRModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	return m.baseModel.GetBaseURL(apiConfig)
}

// OCRFile parses an image or PDF through TeleOCR's two-pass pipeline: the
// model first returns the page layout, then each located text, table, formula
// or code region is cropped and recognized with its task prompt.
func (m *TeleOCRModel) OCRFile(ctx context.Context, model *string, content []byte, _ *string, config *APIConfig, options *OCRConfig, usage *common.ModelUsage) (*OCRFileResponse, error) {
	if model == nil || strings.TrimSpace(*model) == "" {
		return nil, fmt.Errorf("TeleOCR requires a served model name")
	}
	suffix := m.baseModel.URLSuffix.Chat
	if strings.TrimSpace(suffix) == "" {
		suffix = "chat/completions"
	}
	endpoint, err := m.baseModel.EndpointURL(config, suffix)
	if err != nil {
		return nil, err
	}

	var total TokenUsage
	var warnings []string
	recognize := func(page image.Image) (*OCRPage, []string, error) {
		result, pageWarnings, err := m.recognizePage(ctx, endpoint, strings.TrimSpace(*model), page, config, &total)
		return result, pageWarnings, err
	}
	var result *OCRFileResponse
	if ocrMIMEType(content) == "application/pdf" {
		result, err = teleOCRPDF(ctx, content, options, recognize)
	} else {
		if len(content) == 0 {
			return nil, fmt.Errorf("TeleOCR requires image or PDF bytes")
		}
		size, _, decodeErr := image.DecodeConfig(bytes.NewReader(content))
		if decodeErr != nil {
			return nil, fmt.Errorf("TeleOCR image: %w", decodeErr)
		}
		if size.Width <= 0 || size.Height <= 0 || size.Width > teleOCRMaxSourcePixels/size.Height {
			return nil, fmt.Errorf("TeleOCR image dimensions exceed the raster limit: %dx%d", size.Width, size.Height)
		}
		page, _, decodeErr := image.Decode(bytes.NewReader(content))
		if decodeErr != nil {
			return nil, fmt.Errorf("TeleOCR image: %w", decodeErr)
		}
		ocrPage, pageWarnings, err := recognize(page)
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, pageWarnings...)
		text := teleOCRPageText(ocrPage)
		result = &OCRFileResponse{Text: &text, Pages: []OCRPage{*ocrPage}}
	}
	if err != nil {
		return nil, err
	}
	result.Warnings = append(result.Warnings, warnings...)
	if err := collectModelUsage(usage, &total); err != nil {
		common.Error("Failed to collect TeleOCR usage", err)
	}
	return result, nil
}

func (m *TeleOCRModel) recognizePage(ctx context.Context, endpoint, model string, page image.Image, config *APIConfig, total *TokenUsage) (*OCRPage, []string, error) {
	bounds := page.Bounds()
	pageWidth, pageHeight := float64(bounds.Dx()), float64(bounds.Dy())
	if pageWidth <= 0 || pageHeight <= 0 {
		return nil, nil, fmt.Errorf("TeleOCR page has empty bounds")
	}

	layoutURL, err := teleOCRImageURL(teleOCRLayoutImage(page))
	if err != nil {
		return nil, nil, err
	}
	layoutText, err := m.recognizeImage(ctx, endpoint, model, layoutURL, teleOCRLayoutPrompt, config, total)
	if err != nil {
		return nil, nil, fmt.Errorf("TeleOCR layout: %w", err)
	}
	blocks := teleOCRParseLayout(layoutText)
	warnings := []string{}
	if len(blocks) == 0 {
		warnings = append(warnings, "TeleOCR layout response contained no recognizable blocks")
		blocks = []teleOCRLayoutBlock{{label: "text", bbox: [4]float64{0, 0, 1, 1}}}
	}

	ocrPage := &OCRPage{Index: 0, Width: pageWidth, Height: pageHeight}
	for i, block := range blocks {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if !teleOCRBlockTypes[block.label] {
			block.label = "text"
		}
		bbox := []float64{
			block.bbox[0] * pageWidth,
			block.bbox[1] * pageHeight,
			block.bbox[2] * pageWidth,
			block.bbox[3] * pageHeight,
		}
		blockBBox := [4]float64{bbox[0], bbox[1], bbox[2], bbox[3]}
		ocrBlock := OCRBlock{Label: teleOCRPublicLabel(block.label), BBox: bbox}
		var content string
		if block.label != "image" {
			crop := teleOCRCrop(page, blockBBox, block.angle)
			if crop == nil {
				warnings = append(warnings, fmt.Sprintf("TeleOCR skipped %s block %d with an invalid region", block.label, i+1))
			} else {
				imageURL, err := teleOCRImageURL(crop)
				if err != nil {
					return nil, nil, err
				}
				content, err = m.recognizeImage(ctx, endpoint, model, imageURL, teleOCRPromptForLabel(block.label), config, total)
				if err != nil {
					return nil, nil, fmt.Errorf("TeleOCR %s block %d: %w", block.label, i+1, err)
				}
				content = teleOCRFormatBlock(block.label, content)
			}
		}
		ocrBlock.Text = content
		ocrPage.Blocks = append(ocrPage.Blocks, ocrBlock)
	}
	return ocrPage, warnings, nil
}

func (m *TeleOCRModel) recognizeImage(ctx context.Context, endpoint, model, imageURL, prompt string, config *APIConfig, total *TokenUsage) (string, error) {
	payload := map[string]any{
		"model": model,
		"messages": []Message{{Role: "user", Content: []map[string]any{
			{"type": "image_url", "image_url": map[string]string{"url": imageURL}},
			{"type": "text", "text": prompt},
		}}},
		"temperature":        0,
		"top_p":              0.01,
		"max_tokens":         teleOCRMaxOutputTokens,
		"presence_penalty":   0,
		"frequency_penalty":  0,
		"repetition_penalty": 1,
	}
	body, err := m.baseModel.doRequest(ctx, endpoint, config, payload, 5*time.Minute)
	if err != nil {
		return "", err
	}
	var response struct {
		Choices []struct {
			Message struct {
				Content *string `json:"content"`
			} `json:"message"`
			Finish string `json:"finish_reason"`
		} `json:"choices"`
		Usage TokenUsage `json:"usage"`
	}
	if err := json.Unmarshal(body, &response); err != nil {
		return "", fmt.Errorf("TeleOCR response: %w", err)
	}
	if len(response.Choices) == 0 {
		return "", fmt.Errorf("TeleOCR returned no choices")
	}
	choice := response.Choices[0]
	if choice.Finish != "stop" && choice.Finish != "" {
		return "", fmt.Errorf("TeleOCR incomplete response (finish_reason %q)", choice.Finish)
	}
	if choice.Message.Content == nil {
		return "", fmt.Errorf("TeleOCR returned no content")
	}
	total.PromptTokens += response.Usage.PromptTokens
	total.CompletionTokens += response.Usage.CompletionTokens
	total.TotalTokens += response.Usage.TotalTokens
	return *choice.Message.Content, nil
}

type teleOCRLayoutBlock struct {
	label string
	bbox  [4]float64
	angle int
}

func teleOCRParseLayout(output string) []teleOCRLayoutBlock {
	var blocks []teleOCRLayoutBlock
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		match := teleOCRLayoutLine.FindStringSubmatch(line)
		if len(match) != 4 {
			continue
		}
		label := strings.ToLower(match[2])
		if !teleOCRBlockTypes[label] {
			continue
		}
		fields := strings.Fields(match[1])
		if len(fields) < 4 || len(fields)%2 != 0 {
			continue
		}
		coords := make([]float64, 0, len(fields))
		valid := true
		for _, field := range fields {
			value, err := strconv.ParseFloat(field, 64)
			if err != nil || value < 0 || value > 1000 {
				valid = false
				break
			}
			coords = append(coords, value/1000.0)
		}
		if !valid {
			continue
		}
		minX, minY, maxX, maxY := coords[0], coords[1], coords[0], coords[1]
		for i := 2; i+1 < len(coords); i += 2 {
			minX = math.Min(minX, coords[i])
			maxX = math.Max(maxX, coords[i])
			minY = math.Min(minY, coords[i+1])
			maxY = math.Max(maxY, coords[i+1])
		}
		if maxX <= minX || maxY <= minY {
			continue
		}
		angle := teleOCRParseAngle(match[3])
		blocks = append(blocks, teleOCRLayoutBlock{
			label: label,
			bbox:  [4]float64{minX, minY, maxX, maxY},
			angle: angle,
		})
	}
	return blocks
}

func teleOCRParseAngle(tag string) int {
	switch {
	case strings.Contains(tag, "right"):
		return 90
	case strings.Contains(tag, "down"):
		return 180
	case strings.Contains(tag, "left"):
		return 270
	default:
		return 0
	}
}

func teleOCRPromptForLabel(label string) string {
	switch label {
	case "table":
		return teleOCRTablePrompt
	case "equation", "equation_block":
		return teleOCRFormulaPrompt
	case "code", "algorithm":
		return teleOCRCodePrompt
	case "seal":
		return teleOCRSealPrompt
	case "char":
		return teleOCRChartPrompt
	default:
		return teleOCRTextPrompt
	}
}

func teleOCRPublicLabel(label string) string {
	switch label {
	case "title":
		return "doc_title"
	case "table_caption", "image_caption", "table_footnote", "image_footnote", "code_caption":
		return "caption"
	default:
		return label
	}
}

func teleOCRFormatBlock(label, content string) string {
	content = strings.TrimSpace(content)
	switch label {
	case "table":
		if converted := teleOCRTableHTML(content); converted != "" {
			return converted
		}
		return content
	case "equation", "equation_block":
		return teleOCRFormula(content)
	case "title":
		if content == "" || strings.HasPrefix(content, "#") {
			return content
		}
		return "# " + content
	default:
		return content
	}
}

func teleOCRFormula(content string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	if strings.HasPrefix(content, "$$") && strings.HasSuffix(content, "$$") && len(content) > 4 {
		return content
	}
	if strings.HasPrefix(content, "\\[") && strings.HasSuffix(content, "\\]") {
		content = strings.TrimSpace(content[2 : len(content)-2])
	}
	return "$$\n" + content + "\n$$"
}

type teleOCRTableCell struct {
	token   string
	text    string
	row     int
	col     int
	rowSpan int
	colSpan int
}

func teleOCRTableHTML(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "<table") && strings.HasSuffix(trimmed, "</table>") {
		return trimmed
	}
	for _, wrapper := range []string{"```otsl", "```markdown", "```"} {
		if strings.HasPrefix(trimmed, wrapper) {
			trimmed = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(trimmed, wrapper)), "```"))
		}
	}
	trimmed = strings.NewReplacer("<html>", "", "</html>", "", "<body>", "", "</body>", "", "<thead>", "", "</thead>", "").Replace(trimmed)

	tags := teleOCLTag.FindAllStringIndex(trimmed, -1)
	if len(tags) == 0 {
		return ""
	}
	var rows [][]teleOCRTableCell
	var current []teleOCRTableCell
	for i, tag := range tags {
		token := trimmed[tag[0]:tag[1]]
		if token == "<nl>" {
			if len(current) > 0 {
				rows = append(rows, current)
				current = nil
			}
			continue
		}
		var text string
		if token == "<fcel>" {
			end := len(trimmed)
			if i+1 < len(tags) {
				end = tags[i+1][0]
			}
			text = strings.TrimSpace(trimmed[tag[1]:end])
		}
		current = append(current, teleOCRTableCell{token: token, text: text, row: len(rows), col: len(current), rowSpan: 1, colSpan: 1})
	}
	if len(current) > 0 {
		rows = append(rows, current)
	}
	if len(rows) == 0 {
		return ""
	}
	maxCols := 0
	for _, row := range rows {
		if len(row) > maxCols {
			maxCols = len(row)
		}
	}
	for r := range rows {
		for len(rows[r]) < maxCols {
			rows[r] = append(rows[r], teleOCRTableCell{token: "<ecel>", row: r, col: len(rows[r]), rowSpan: 1, colSpan: 1})
		}
	}
	for r := range rows {
		for c := range rows[r] {
			cell := &rows[r][c]
			switch cell.token {
			case "<fcel>", "<ecel>":
				for c+cell.colSpan < maxCols {
					next := rows[r][c+cell.colSpan].token
					if next != "<lcel>" && next != "<xcel>" {
						break
					}
					cell.colSpan++
				}
				for r+cell.rowSpan < len(rows) {
					next := rows[r+cell.rowSpan][c].token
					if next != "<ucel>" && next != "<xcel>" {
						break
					}
					cell.rowSpan++
				}
			}
		}
	}
	var out strings.Builder
	out.WriteString("<table>")
	for r := range rows {
		out.WriteString("<tr>")
		for c := range rows[r] {
			cell := rows[r][c]
			if cell.token != "<fcel>" && cell.token != "<ecel>" {
				continue
			}
			out.WriteString("<td")
			if cell.rowSpan > 1 {
				fmt.Fprintf(&out, ` rowspan="%d"`, cell.rowSpan)
			}
			if cell.colSpan > 1 {
				fmt.Fprintf(&out, ` colspan="%d"`, cell.colSpan)
			}
			out.WriteString(">")
			out.WriteString(strings.ReplaceAll(html.EscapeString(cell.text), "\n", "<br>"))
			out.WriteString("</td>")
		}
		out.WriteString("</tr>")
	}
	out.WriteString("</table>")
	return out.String()
}

func teleOCRPageText(page *OCRPage) string {
	if page == nil {
		return ""
	}
	parts := make([]string, 0, len(page.Blocks))
	for _, block := range page.Blocks {
		if trimmed := strings.TrimSpace(block.Text); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, "\n\n")
}

func teleOCRLayoutImage(src image.Image) image.Image {
	if src.Bounds().Dx() == teleOCRLayoutImageEdge && src.Bounds().Dy() == teleOCRLayoutImageEdge {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, teleOCRLayoutImageEdge, teleOCRLayoutImageEdge))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	return dst
}

func teleOCRCrop(src image.Image, bbox [4]float64, angle int) image.Image {
	bounds := src.Bounds()
	x0 := int(math.Floor(bbox[0]))
	y0 := int(math.Floor(bbox[1]))
	x1 := int(math.Ceil(bbox[2]))
	y1 := int(math.Ceil(bbox[3]))
	x0 = max(bounds.Min.X, min(bounds.Max.X, x0))
	y0 = max(bounds.Min.Y, min(bounds.Max.Y, y0))
	x1 = max(bounds.Min.X, min(bounds.Max.X, x1))
	y1 = max(bounds.Min.Y, min(bounds.Max.Y, y1))
	if x1 <= x0 || y1 <= y0 {
		return nil
	}
	sub := image.NewRGBA(image.Rect(0, 0, x1-x0, y1-y0))
	draw.Draw(sub, sub.Bounds(), src, image.Pt(x0, y0), draw.Src)
	switch angle {
	case 90, 180, 270:
		sub = teleOCRRotate(sub, angle)
	}
	return sub
}

func teleOCRRotate(src *image.RGBA, angle int) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dstW, dstH := w, h
	if angle == 90 || angle == 270 {
		dstW, dstH = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch angle {
			case 90:
				dx, dy = h-1-y, x
			case 180:
				dx, dy = w-1-x, h-1-y
			case 270:
				dx, dy = y, w-1-x
			}
			dst.Set(dx, dy, src.At(x, y))
		}
	}
	return dst
}

func teleOCRImageURL(src image.Image) (string, error) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, src); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngData.Bytes()), nil
}
