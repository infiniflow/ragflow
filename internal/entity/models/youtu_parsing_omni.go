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
	"image/png"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ragflow/internal/common"

	"golang.org/x/image/draw"
)

const (
	youtuParsingOmniModelName       = "Youtu-Parsing-Omni"
	youtuParsingOmniMaxTokens       = 32768
	youtuParsingOmniMinTokens       = 16
	youtuParsingOmniMaxImageEdge    = 2048
	youtuParsingOmniMaxSourcePixels = 40_000_000
	youtuParsingOmniDocumentPrompt  = "Please perform end-to-end document parsing on the provided image. The output must strictly follow the JSON format specification below:\n\n**Specific requirements:**\n1. Extract layout information from the input image. For each element, output the corresponding bbox, category, content and attributes within the bbox.\n2. The `content` key inside each element differs by category:\n   - If the element's category is `text`, `header`, `footer`, `title`, `caption`, `code`, `seal`, or `chemical`, it corresponds to `content.text`;\n   - If the category is `table`, it corresponds to `content.otsl`;\n   - If the category is `formula`, it corresponds to `content.latex`;\n   - If the category is `figure`, it corresponds to `content.caption`;\n   - If the category is `chart`, it corresponds to `content.markdown` and `content.caption`;\n   - If the category is `flowchart`, it corresponds to `content.mermaid` and `content.caption`;\n   - If the category is `geometric`, it corresponds to `content.geometric` and `content.caption`.\n3. Since this is a document scene, the `scene` field inside `global_description` defaults to empty.\n\n**Output format:**\nA code block wrapped in ```json ```\n\n**Output JSON structure:**\n```json\n{\n  \"modality\": \"image\",\n  \"subtype\": \"document\",\n  \"elements\": [\n    {\n      \"id\": \"e1\",\n      \"category\": \"text | table | formula | code | caption | header | footer | title | chemical | chart | flowchart | figure | seal | geometric\",\n      \"bbox\": \"<box><x_1><y_1><x_2><y_2></box>\",\n      \"content\": {\n        \"text\": \"optional string for text | code | caption | header | footer | title | chemical | seal\",\n        \"latex\": \"optional string for formula\",\n        \"otsl\": \"optional string for table\",\n        \"markdown\": \"optional string for chart\",\n        \"mermaid\": \"optional string for flowchart\",\n        \"geometric\": \"optional string for geometric\",\n        \"caption\": \"optional string for chart | flowchart | figure | geometric\"\n      },\n      \"attributes\": {\n        \"language\": \"zh | en | ...\"\n      }\n    }\n  ],\n  \"reading_order\": [\"e1\"],\n  \"global_description\": {\n    \"scene\": \"\",\n    \"narrative\": \"\",\n    \"caption\": \"\",\n    \"language\": \"\",\n    \"tag\": \"\"\n  }\n}\n```\n"
)

var (
	youtuParsingOmniTrailingTokens = regexp.MustCompile(`(?:<\|[^|]*\|>\s*)+$`)
	youtuParsingOmniBoxPattern     = regexp.MustCompile(`<box>\s*<x_(-?[0-9]+(?:\.[0-9]+)?)>\s*<y_(-?[0-9]+(?:\.[0-9]+)?)>\s*<x_(-?[0-9]+(?:\.[0-9]+)?)>\s*<y_(-?[0-9]+(?:\.[0-9]+)?)>\s*</box>`)
	youtuParsingOmniBareBoxPattern = regexp.MustCompile(`<x_(-?[0-9]+(?:\.[0-9]+)?)>\s*<y_(-?[0-9]+(?:\.[0-9]+)?)>\s*<x_(-?[0-9]+(?:\.[0-9]+)?)>\s*<y_(-?[0-9]+(?:\.[0-9]+)?)>`)
	youtuParsingOmniOTSLToken      = regexp.MustCompile(`<(start|left|up|left_up)>\s*([0-9]*)\s*<content>`)
)

type YoutuParsingOmniModel struct {
	*VllmModel
}

func NewYoutuParsingOmniModel(baseURL map[string]string, urlSuffix URLSuffix) *YoutuParsingOmniModel {
	return &YoutuParsingOmniModel{VllmModel: NewVllmModel(baseURL, urlSuffix)}
}

func (m *YoutuParsingOmniModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewYoutuParsingOmniModel(baseURL, m.baseModel.URLSuffix)
}

func (m *YoutuParsingOmniModel) Name() string {
	return "youtu-parsing-omni"
}

func (m *YoutuParsingOmniModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	models, err := m.VllmModel.ListModels(ctx, apiConfig)
	if err != nil {
		return nil, err
	}
	for i := range models {
		models[i].ModelTypes = []string{"ocr"}
		models[i].ModelTypesInferred = false
	}
	return models, nil
}

func (m *YoutuParsingOmniModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := m.ListModels(ctx, youtuParsingOmniResolveAPIConfig(apiConfig, true))
	return err
}

func (m *YoutuParsingOmniModel) ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error) {
	resolved := youtuParsingOmniResolveAPIConfig(apiConfig, false)
	return m.baseModel.GetBaseURL(resolved)
}

type youtuParsingOmniDocumentPage struct {
	Index    int
	Blocks   []OCRBlock
	Text     string
	Warnings []string
}

type youtuParsingOmniElement struct {
	ID       string                     `json:"id"`
	Category string                     `json:"category"`
	BBox     json.RawMessage            `json:"bbox"`
	Content  map[string]json.RawMessage `json:"content"`
}

type youtuParsingOmniDocument struct {
	Elements     []youtuParsingOmniElement `json:"elements"`
	ReadingOrder []string                  `json:"reading_order"`
}

type youtuParsingOmniChatResponse struct {
	ID      string `json:"id"`
	Choices []struct {
		FinishReason string `json:"finish_reason"`
		Message      struct {
			Content *string `json:"content"`
		} `json:"message"`
		Logprobs *struct {
			Content []struct {
				Token string `json:"token"`
			} `json:"content"`
		} `json:"logprobs"`
	} `json:"choices"`
	Usage TokenUsage `json:"usage"`
}

func youtuParsingOmniResolveAPIConfig(apiConfig *APIConfig, allowEnv bool) *APIConfig {
	if apiConfig == nil {
		apiConfig = &APIConfig{}
	}
	resolved := *apiConfig
	rawKey := ""
	if resolved.ApiKey != nil {
		rawKey = strings.TrimSpace(*resolved.ApiKey)
	}
	key := rawKey
	baseURL := ""
	if resolved.BaseURL != nil {
		baseURL = strings.TrimSpace(*resolved.BaseURL)
	}
	if providerJSONConfigMap(rawKey) != nil {
		if token := ProviderJSONConfigValue(rawKey,
			"youtu_parsing_omni_api_key", "YOUTU_PARSING_OMNI_API_KEY",
			"youtu_api_key", "YOUTU_API_KEY", "api_key"); token != "" {
			key = token
		} else {
			key = ""
		}
		if baseURL == "" {
			baseURL = ProviderJSONConfigValue(rawKey,
				"youtu_parsing_omni_server_url", "YOUTU_PARSING_OMNI_SERVER_URL",
				"youtu_parsing_omni_base_url", "YOUTU_PARSING_OMNI_BASE_URL",
				"youtu_server_url", "YOUTU_SERVER_URL")
		}
	}
	if allowEnv {
		if baseURL == "" {
			for _, env := range []string{
				common.EnvYoutuParsingOmniServerURL,
				common.EnvYoutuParsingOmniBaseURL,
				common.EnvYoutuParsingOmniAPIServer,
			} {
				if value := strings.TrimSpace(common.GetEnv(env)); value != "" {
					baseURL = value
					break
				}
			}
		}
		if key == "" {
			if value := strings.TrimSpace(common.GetEnv(common.EnvYoutuParsingOmniAPIKey)); value != "" {
				key = value
			}
		}
	}
	resolved.ApiKey = &key
	resolved.BaseURL = &baseURL
	return &resolved
}

func youtuParsingOmniTimeout(apiConfig *APIConfig, ocrConfig *OCRConfig) time.Duration {
	if ocrConfig != nil && ocrConfig.Timeout > 0 {
		return ocrConfig.Timeout
	}
	value := ProviderJSONConfigValueFromAPIConfig(apiConfig,
		"youtu_parsing_omni_timeout", "YOUTU_PARSING_OMNI_TIMEOUT")
	if value == "" {
		value = strings.TrimSpace(common.GetEnv(common.EnvYoutuParsingOmniTimeout))
	}
	if value != "" {
		if seconds, err := strconv.ParseFloat(value, 64); err == nil && seconds > 0 {
			return time.Duration(seconds * float64(time.Second))
		}
		if duration, err := time.ParseDuration(value); err == nil && duration > 0 {
			return duration
		}
	}
	return longOpCallTimeout
}

func youtuParsingOmniStopTokenIDs(apiConfig *APIConfig) []int {
	raw := ""
	if apiConfig != nil && apiConfig.ApiKey != nil {
		raw = *apiConfig.ApiKey
	}
	value := ProviderJSONConfigValue(raw, "youtu_parsing_omni_stop_token_ids", "YOUTU_PARSING_OMNI_STOP_TOKEN_IDS")
	if value == "" {
		value = strings.TrimSpace(common.GetEnv(common.EnvYoutuParsingOmniStopTokenIDs))
	}
	value = strings.TrimSpace(value)
	if value == "" {
		// Youtu-Parsing-Omni's chat template ends pages at <|end_of_text|> and
		// <|image_pad|>, matching the model's published /tokenize lookup.
		return []int{128001, 128257}
	}
	var ids []int
	if err := json.Unmarshal([]byte(value), &ids); err == nil {
		return ids
	}
	value = strings.Trim(value, "[]")
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		id, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			return []int{128001, 128257}
		}
		ids = append(ids, id)
	}
	return ids
}

func (m *YoutuParsingOmniModel) OCRFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	if modelName == nil || strings.TrimSpace(*modelName) == "" {
		return nil, fmt.Errorf("Youtu-Parsing-Omni requires a served model name")
	}
	resolved := youtuParsingOmniResolveAPIConfig(apiConfig, true)
	baseURL, err := m.baseModel.GetBaseURL(resolved)
	if err != nil || strings.TrimSpace(baseURL) == "" {
		if resolved.BaseURL != nil {
			baseURL = strings.TrimSpace(*resolved.BaseURL)
		}
		if baseURL == "" {
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("Youtu-Parsing-Omni requires a base URL")
		}
	}
	suffix := m.baseModel.URLSuffix.Chat
	if strings.TrimSpace(suffix) == "" {
		suffix = "chat/completions"
	}
	endpoint := joinURL(baseURL, suffix)
	timeout := youtuParsingOmniTimeout(apiConfig, ocrConfig)
	servedModel := strings.TrimSpace(*modelName)
	remoteURL := ""
	if url != nil {
		remoteURL = strings.TrimSpace(*url)
	}

	var total TokenUsage
	stopTokenIDs := youtuParsingOmniStopTokenIDs(apiConfig)
	recognizeImage := func(config *APIConfig, imageURL string) (*youtuParsingOmniDocumentPage, error) {
		raw, usage, finish, err := m.youtuParsingOmniRequest(ctx, endpoint, servedModel, imageURL, config, stopTokenIDs, timeout)
		if err != nil {
			return nil, err
		}
		total.PromptTokens += usage.PromptTokens
		total.CompletionTokens += usage.CompletionTokens
		total.TotalTokens += usage.TotalTokens
		page, err := youtuParsingOmniParsePage(raw)
		if err != nil {
			return nil, err
		}
		if finish == "length" {
			page.Warnings = append(page.Warnings, "Youtu-Parsing-Omni output hit the token limit and may be truncated")
		}
		return page, nil
	}

	var parsedPages []*youtuParsingOmniDocumentPage
	if len(content) == 0 {
		if remoteURL == "" {
			return nil, fmt.Errorf("file url or content is required")
		}
		if youtuParsingOmniIsPDFURL(remoteURL) {
			fetched, err := m.youtuParsingOmniFetch(ctx, remoteURL, resolved, timeout)
			if err != nil {
				return nil, err
			}
			pages, err := youtuParsingOmniPDFPages(ctx, fetched, ocrConfig, func(pagePNG []byte, index int) (*youtuParsingOmniDocumentPage, error) {
				page, err := recognizeImage(resolved, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pagePNG))
				if err != nil {
					return nil, fmt.Errorf("page %d: %w", index+1, err)
				}
				page.Index = index
				return page, nil
			})
			if err != nil {
				return nil, err
			}
			parsedPages = pages
		} else {
			page, err := recognizeImage(resolved, remoteURL)
			if err != nil {
				return nil, err
			}
			parsedPages = []*youtuParsingOmniDocumentPage{page}
		}
	} else if ocrMIMEType(content) == "application/pdf" {
		pages, err := youtuParsingOmniPDFPages(ctx, content, ocrConfig, func(pagePNG []byte, index int) (*youtuParsingOmniDocumentPage, error) {
			page, err := recognizeImage(resolved, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(pagePNG))
			if err != nil {
				return nil, fmt.Errorf("page %d: %w", index+1, err)
			}
			page.Index = index
			return page, nil
		})
		if err != nil {
			return nil, err
		}
		parsedPages = pages
	} else {
		imageURL, err := youtuParsingOmniImageURL(content)
		if err != nil {
			return nil, err
		}
		page, err := recognizeImage(resolved, imageURL)
		if err != nil {
			return nil, err
		}
		parsedPages = []*youtuParsingOmniDocumentPage{page}
	}

	response := &OCRFileResponse{}
	texts := make([]string, 0, len(parsedPages))
	for _, page := range parsedPages {
		if page == nil {
			continue
		}
		response.Pages = append(response.Pages, OCRPage{
			Index:      page.Index,
			Normalized: true,
			Blocks:     page.Blocks,
		})
		if strings.TrimSpace(page.Text) != "" {
			texts = append(texts, page.Text)
		}
		response.Warnings = append(response.Warnings, page.Warnings...)
	}
	text := strings.Join(texts, "\n\n")
	response.Text = &text
	if len(response.Pages) == 0 {
		return nil, fmt.Errorf("Youtu-Parsing-Omni returned no pages")
	}
	if err := collectModelUsage(modelUsage, &total); err != nil {
		common.Error("Failed to collect Youtu-Parsing-Omni usage", err)
	}
	return response, nil
}

func (m *YoutuParsingOmniModel) youtuParsingOmniRequest(ctx context.Context, endpoint, model, imageURL string, apiConfig *APIConfig, stopTokenIDs []int, timeout time.Duration) (string, TokenUsage, string, error) {
	payload := map[string]any{
		"model": model,
		"messages": []Message{{
			Role: "user",
			Content: []map[string]any{
				{"type": "image_url", "image_url": map[string]string{"url": imageURL}},
				{"type": "text", "text": youtuParsingOmniDocumentPrompt},
			},
		}},
		"temperature": 0.0,
		"max_tokens":  youtuParsingOmniMaxTokens,
		"min_tokens":  youtuParsingOmniMinTokens,
		"chat_template_kwargs": map[string]any{
			"enable_parsing":  true,
			"enable_thinking": false,
		},
		"skip_special_tokens": false,
		"logprobs":            true,
	}
	if len(stopTokenIDs) > 0 {
		payload["stop_token_ids"] = stopTokenIDs
	}
	body, err := m.baseModel.doRequest(ctx, endpoint, apiConfig, payload, timeout)
	if err != nil {
		return "", TokenUsage{}, "", err
	}
	var response youtuParsingOmniChatResponse
	if err := json.Unmarshal(body, &response); err != nil {
		return "", TokenUsage{}, "", fmt.Errorf("Youtu-Parsing-Omni invalid response: %w", err)
	}
	if len(response.Choices) == 0 {
		return "", TokenUsage{}, "", fmt.Errorf("Youtu-Parsing-Omni returned no choices")
	}
	choice := response.Choices[0]
	content := ""
	if choice.Message.Content != nil {
		content = *choice.Message.Content
	}
	if choice.Logprobs != nil && len(choice.Logprobs.Content) > 0 {
		var builder strings.Builder
		for _, token := range choice.Logprobs.Content {
			builder.WriteString(token.Token)
		}
		if strings.TrimSpace(builder.String()) != "" {
			content = builder.String()
		}
	}
	if strings.TrimSpace(content) == "" {
		return "", response.Usage, choice.FinishReason, fmt.Errorf("Youtu-Parsing-Omni returned no content")
	}
	return content, response.Usage, choice.FinishReason, nil
}

func youtuParsingOmniImageURL(content []byte) (string, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil {
		return "", fmt.Errorf("Youtu-Parsing-Omni image: %w", err)
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > youtuParsingOmniMaxSourcePixels/config.Height {
		return "", fmt.Errorf("Youtu-Parsing-Omni image dimensions exceed the raster limit: %dx%d", config.Width, config.Height)
	}
	if max(config.Width, config.Height) <= youtuParsingOmniMaxImageEdge {
		mimeType := ocrMIMEType(content)
		if !strings.HasPrefix(mimeType, "image/") {
			mimeType = "image/png"
		}
		return "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(content), nil
	}
	page, _, err := image.Decode(bytes.NewReader(content))
	if err != nil {
		return "", fmt.Errorf("Youtu-Parsing-Omni image: %w", err)
	}
	size := page.Bounds().Size()
	edge := max(size.X, size.Y)
	width := max(1, size.X*youtuParsingOmniMaxImageEdge/edge)
	height := max(1, size.Y*youtuParsingOmniMaxImageEdge/edge)
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.CatmullRom.Scale(dst, dst.Bounds(), page, page.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func youtuParsingOmniIsPDFURL(raw string) bool {
	parsed, err := neturl.Parse(raw)
	if err != nil {
		return false
	}
	return strings.HasSuffix(strings.ToLower(parsed.Path), ".pdf")
}

func (m *YoutuParsingOmniModel) youtuParsingOmniFetch(ctx context.Context, rawURL string, apiConfig *APIConfig, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	m.baseModel.applyAuth(req, apiConfig)
	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Youtu-Parsing-Omni fetch document: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, _ := readModelErrorBody(resp.Body)
		return nil, &APIStatusError{Status: resp.StatusCode, Body: string(body)}
	}
	body, err := readModelResponseBodyLimited(resp.Body, maxModelResponseBodyBytes)
	if err != nil {
		return nil, err
	}
	return body, nil
}

func youtuParsingOmniParsePage(raw string) (*youtuParsingOmniDocumentPage, error) {
	doc, warnings, err := youtuParsingOmniDecodeDocument(raw)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]int, len(doc.Elements))
	for i := range doc.Elements {
		if doc.Elements[i].ID != "" {
			byID[doc.Elements[i].ID] = i
		}
	}
	used := make([]bool, len(doc.Elements))
	ordered := make([]youtuParsingOmniElement, 0, len(doc.Elements))
	for _, id := range doc.ReadingOrder {
		if index, ok := byID[id]; ok && !used[index] {
			ordered = append(ordered, doc.Elements[index])
			used[index] = true
		}
	}
	for i := range doc.Elements {
		if !used[i] {
			ordered = append(ordered, doc.Elements[i])
		}
	}
	page := &youtuParsingOmniDocumentPage{Warnings: warnings}
	var parts []string
	for _, element := range ordered {
		category := strings.ToLower(strings.TrimSpace(element.Category))
		bbox, valid := youtuParsingOmniParseBBox(element.BBox)
		if !valid && len(bytes.TrimSpace(element.BBox)) > 0 {
			page.Warnings = append(page.Warnings, fmt.Sprintf("Youtu-Parsing-Omni element %q has an invalid bbox", element.ID))
		}
		text := youtuParsingOmniElementText(category, element.Content)
		page.Blocks = append(page.Blocks, OCRBlock{Text: text, Label: category, BBox: bbox})
		if strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
	}
	page.Text = strings.Join(parts, "\n\n")
	return page, nil
}

func youtuParsingOmniElementText(category string, content map[string]json.RawMessage) string {
	switch category {
	case "figure", "chart", "flowchart", "geometric":
		return ""
	case "formula":
		text := youtuParsingOmniContentText(content, "latex")
		if text == "" {
			text = youtuParsingOmniContentText(content, "text", "markdown", "html", "caption")
		}
		text = strings.TrimSpace(text)
		if text == "" {
			return ""
		}
		if strings.HasPrefix(text, "$") || strings.HasPrefix(text, "\\(") || strings.HasPrefix(text, "\\[") {
			return text
		}
		return "$$" + text + "$$"
	case "table":
		if raw := strings.TrimSpace(youtuParsingOmniContentText(content, "html")); raw != "" {
			return raw
		}
		if raw := strings.TrimSpace(youtuParsingOmniContentText(content, "otsl")); raw != "" {
			if converted := youtuParsingOmniOTSLToHTML(raw); converted != "" {
				return converted
			}
			return raw
		}
		return strings.TrimSpace(youtuParsingOmniContentText(content, "markdown", "text", "caption"))
	default:
		return strings.TrimSpace(youtuParsingOmniContentText(content, "text", "markdown", "latex", "html", "caption"))
	}
}

func youtuParsingOmniContentText(content map[string]json.RawMessage, keys ...string) string {
	if len(content) == 0 {
		return ""
	}
	for _, key := range keys {
		raw, ok := content[key]
		if !ok || len(raw) == 0 {
			continue
		}
		var text string
		if err := json.Unmarshal(raw, &text); err == nil && strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

func youtuParsingOmniParseBBox(raw json.RawMessage) ([]float64, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, false
	}
	var values []float64
	var text string
	if err := json.Unmarshal(trimmed, &text); err == nil {
		match := youtuParsingOmniBoxPattern.FindStringSubmatch(text)
		if match == nil {
			match = youtuParsingOmniBareBoxPattern.FindStringSubmatch(text)
		}
		if match == nil {
			return nil, false
		}
		for _, part := range match[1:] {
			value, err := strconv.ParseFloat(part, 64)
			if err != nil {
				return nil, false
			}
			values = append(values, value)
		}
	} else if err := json.Unmarshal(trimmed, &values); err != nil || len(values) != 4 {
		return nil, false
	}
	if len(values) != 4 {
		return nil, false
	}
	x1, y1, x2, y2 := values[0]/1000, values[1]/1000, values[2]/1000, values[3]/1000
	if x1 > x2 || y1 > y2 {
		return nil, false
	}
	clamp := func(value float64) float64 {
		return max(0, min(1, value))
	}
	return []float64{clamp(x1), clamp(y1), clamp(x2), clamp(y2)}, true
}

func youtuParsingOmniDecodeDocument(raw string) (*youtuParsingOmniDocument, []string, error) {
	text := strings.TrimSpace(raw)
	var warnings []string
	text = strings.TrimSpace(youtuParsingOmniTrailingTokens.ReplaceAllString(text, ""))
	if strings.HasPrefix(text, "json\n") {
		text = strings.TrimSpace(text[len("json\n"):])
	}
	if strings.HasPrefix(text, "```") {
		text = text[3:]
		if strings.HasPrefix(strings.ToLower(text), "json") {
			text = text[4:]
		}
		if index := strings.IndexByte(text, '\n'); index >= 0 {
			text = text[index+1:]
		}
		text = strings.TrimSpace(text)
		if index := strings.LastIndex(text, "```"); index >= 0 {
			text = text[:index]
		}
		text = strings.TrimSpace(text)
	}
	if start := strings.IndexByte(text, '{'); start > 0 {
		text = text[start:]
	} else if start := strings.IndexByte(text, '['); start >= 0 && !strings.HasPrefix(text, "{") {
		text = text[start:]
	}
	if text == "" {
		return nil, warnings, fmt.Errorf("Youtu-Parsing-Omni returned empty document output")
	}
	var doc youtuParsingOmniDocument
	if strings.HasPrefix(text, "[") {
		var elements []youtuParsingOmniElement
		if err := json.Unmarshal([]byte(text), &elements); err != nil {
			return nil, warnings, fmt.Errorf("Youtu-Parsing-Omni invalid document JSON: %w", err)
		}
		doc.Elements = elements
	} else {
		decoder := json.NewDecoder(strings.NewReader(text))
		if err := decoder.Decode(&doc); err != nil {
			fixed := youtuParsingOmniEscapeStrayBackslashes(text)
			decoder = json.NewDecoder(strings.NewReader(fixed))
			if retryErr := decoder.Decode(&doc); retryErr != nil {
				return nil, warnings, fmt.Errorf("Youtu-Parsing-Omni invalid document JSON: %w", err)
			}
			warnings = append(warnings, "Youtu-Parsing-Omni response JSON required escaping repair")
		}
	}
	if doc.Elements == nil {
		return nil, warnings, fmt.Errorf("Youtu-Parsing-Omni response contains no elements")
	}
	return &doc, warnings, nil
}

func youtuParsingOmniEscapeStrayBackslashes(text string) string {
	var out strings.Builder
	out.Grow(len(text))
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 >= len(text) {
			out.WriteByte(text[i])
			continue
		}
		next := text[i+1]
		switch next {
		case '"', '\\', '/', 'b', 'f', 'n', 'r', 't', 'u':
			out.WriteByte(text[i])
			out.WriteByte(next)
			i++
		default:
			out.WriteString(`\\`)
		}
	}
	return out.String()
}

func youtuParsingOmniOTSLToHTML(otsl string) string {
	if !strings.Contains(otsl, "<content>") {
		return ""
	}
	type cell struct {
		role string
		col  int
		text string
	}
	lines := strings.Split(otsl, "\n")
	var grid [][]cell
	totalCols := 0
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		matches := youtuParsingOmniOTSLToken.FindAllStringSubmatchIndex(line, -1)
		if len(matches) == 0 {
			continue
		}
		row := make([]cell, 0, len(matches))
		for i, match := range matches {
			role := line[match[2]:match[3]]
			col, err := strconv.Atoi(line[match[4]:match[5]])
			if err != nil {
				col = len(row)
			}
			end := len(line)
			if i+1 < len(matches) {
				end = matches[i+1][0]
			}
			row = append(row, cell{role: role, col: col, text: line[match[1]:end]})
			if col+1 > totalCols {
				totalCols = col + 1
			}
		}
		if len(row) > totalCols {
			totalCols = len(row)
		}
		grid = append(grid, row)
	}
	if len(grid) == 0 || totalCols == 0 {
		return ""
	}
	matrix := make([][]*cell, len(grid))
	for r := range grid {
		matrix[r] = make([]*cell, totalCols)
		used := make(map[int]bool)
		for i := range grid[r] {
			c := grid[r][i].col
			if c < 0 || c >= totalCols || used[c] || matrix[r][c] != nil {
				c = -1
				for cc := 0; cc < totalCols; cc++ {
					if matrix[r][cc] == nil && !used[cc] {
						c = cc
						break
					}
				}
				if c < 0 {
					continue
				}
			}
			matrix[r][c] = &grid[r][i]
			used[c] = true
		}
	}
	visited := make([][]bool, len(grid))
	for r := range visited {
		visited[r] = make([]bool, totalCols)
	}
	var builder strings.Builder
	builder.WriteString("<table>")
	for r := 0; r < len(grid); r++ {
		builder.WriteString("<tr>")
		for c := 0; c < totalCols; c++ {
			if visited[r][c] {
				continue
			}
			cell := matrix[r][c]
			if cell == nil || cell.role != "start" {
				builder.WriteString("<td></td>")
				visited[r][c] = true
				continue
			}
			colspan := 1
			for c+colspan < totalCols {
				next := matrix[r][c+colspan]
				if next != nil && (next.role == "left" || next.role == "left_up") {
					colspan++
				} else {
					break
				}
			}
			rowspan := 1
			for r+rowspan < len(grid) {
				next := matrix[r+rowspan][c]
				if next != nil && (next.role == "up" || next.role == "left_up") {
					rowspan++
				} else {
					break
				}
			}
			for rr := r; rr < r+rowspan; rr++ {
				for cc := c; cc < c+colspan; cc++ {
					if rr < len(visited) && cc < totalCols {
						visited[rr][cc] = true
					}
				}
			}
			value := strings.TrimSpace(strings.ReplaceAll(cell.text, "<br>", " "))
			builder.WriteString("<td")
			if rowspan > 1 {
				fmt.Fprintf(&builder, ` rowspan="%d"`, rowspan)
			}
			if colspan > 1 {
				fmt.Fprintf(&builder, ` colspan="%d"`, colspan)
			}
			builder.WriteString(">")
			builder.WriteString(html.EscapeString(value))
			builder.WriteString("</td>")
		}
		builder.WriteString("</tr>")
	}
	builder.WriteString("</table>")
	return builder.String()
}
