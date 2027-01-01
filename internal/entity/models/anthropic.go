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
	"io"
	"net/http"
	"net/url"
	"ragflow/internal/common"
	"strconv"
	"strings"
	"time"
)

const anthropicVersion = "2023-06-01"

// anthropicDefaultMaxTokens is the fallback budget when neither the caller nor
// the model catalog declares one. The Messages API requires max_tokens.
const anthropicDefaultMaxTokens = 1024

// anthropicNonStreamingMaxTokens bounds catalog-derived budgets on
// non-streaming calls: Anthropic expects a non-streaming reply to finish within
// ten minutes and estimates 128k output tokens per hour, which is 21333 tokens
// in 600s; above that bound it asks callers to stream instead.
const anthropicNonStreamingMaxTokens = 21333

// decodeToolInput unmarshals tool-call arguments with UseNumber so integer
// literals survive the string → object → request-body round trip; plain
// Unmarshal widens numbers to float64 and corrupts values beyond 2^53.
func decodeToolInput(arguments string, input *map[string]any) error {
	dec := json.NewDecoder(strings.NewReader(arguments))
	dec.UseNumber()
	if err := dec.Decode(input); err != nil {
		return err
	}
	// Reject trailing data the way json.Unmarshal would. A second decode must
	// hit io.EOF; dec.More() cannot do this job because a following '{' makes
	// it return true while dec.Token() consumes that delimiter without error,
	// silently accepting {"a":1}{"a":2} and keeping only the first object.
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		if err != nil {
			return err
		}
		return fmt.Errorf("unexpected trailing data in tool input")
	}
	return nil
}

// AnthropicModel implements ModelDriver for Claude models through the
// Anthropic Messages API.
type AnthropicModel struct {
	baseModel BaseModel
}

func NewAnthropicModel(baseURL map[string]string, urlSuffix URLSuffix) *AnthropicModel {
	return &AnthropicModel{
		baseModel: BaseModel{
			BaseURL:    baseURL,
			URLSuffix:  urlSuffix,
			httpClient: common.GetSSRFHTTPClient(),
			// Anthropic authenticates with the "x-api-key" header instead
			// of the default "Authorization: Bearer".
			authHeader: func(cfg *APIConfig) (string, string) {
				return "x-api-key", strings.TrimSpace(*cfg.ApiKey)
			},
		},
	}
}

func (a *AnthropicModel) NewInstance(baseURL map[string]string) ModelDriver {
	return NewAnthropicModel(baseURL, a.baseModel.URLSuffix)
}

func (a *AnthropicModel) Name() string {
	return "anthropic"
}

func (a *AnthropicModel) region(apiConfig *APIConfig) string {
	if apiConfig != nil && apiConfig.Region != nil && *apiConfig.Region != "" {
		return *apiConfig.Region
	}
	return "default"
}

func (a *AnthropicModel) ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error) {
	if err := a.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, fmt.Errorf("messages is empty")
	}

	apiMessages, systemPrompt, err := anthropicMessages(messages)
	if err != nil {
		return nil, err
	}

	baseURLRegion := a.region(apiConfig)
	baseURLConfig := &APIConfig{Region: &baseURLRegion}
	baseURLConfig.BaseURL = apiConfig.BaseURL

	url, err := a.baseModel.EndpointURL(baseURLConfig, a.baseModel.URLSuffix.Chat)
	if err != nil {
		return nil, err
	}

	reqBody := map[string]interface{}{
		"model":    modelName,
		"messages": apiMessages,
	}
	if systemPrompt != "" {
		reqBody["system"] = systemPrompt
	}
	if err := applyAnthropicChatConfig(reqBody, modelName, withClaudeSamplingPolicy(modelName, chatModelConfig), anthropicNonStreamingMaxTokens); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()

	req, err := a.baseModel.newJSONPostRequest(ctx, url, apiConfig, reqBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("anthropic-version", anthropicVersion)
	req.Header.Set("Accept", "application/json")

	resp, err := a.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anthropic messages API error: %s, body: %s", resp.Status, string(body))
	}

	parts, err := parseAnthropicChatResponse(body, chatModelConfig)
	if parts.Usage != nil {
		if err != nil && modelUsage != nil && modelUsage.ErrorMessage == "" {
			modelUsage.ErrorMessage = err.Error()
		}
		recordResponseUsage(modelUsage, parts.RequestID, parts.Usage, "chat")
	}
	if err != nil {
		return nil, err
	}

	return &ChatResponse{
		Answer:        parts.Content,
		ReasonContent: parts.ReasonContent,
		ToolCalls:     parts.ToolCalls,
		Usage:         parts.Usage,
	}, nil
}

// anthropicMaxTokens resolves max_tokens from the caller or the Anthropic
// catalog, including dated entries for undated names and aliases. It falls back
// to the global alias entry, then the default if its budget is invalid. Derived
// budgets are bounded by derivedCap when positive; zero leaves them uncapped.
func anthropicMaxTokens(modelName string, chatModelConfig *ChatConfig, derivedCap int) int {
	if chatModelConfig != nil && chatModelConfig.MaxTokens != nil {
		return *chatModelConfig.MaxTokens
	}
	if pm := GetProviderManager(); pm != nil {
		model, err := pm.GetModelByName("Anthropic", modelName)
		if err != nil || model == nil {
			aliasModel := pm.GetModelByNameOrAlias(modelName)
			bases := []string{modelName}
			if aliasModel != nil {
				base := aliasModel.Name
				if slash := strings.LastIndex(base, "/"); slash >= 0 {
					base = base[slash+1:]
				}
				if base != "" && !strings.EqualFold(base, modelName) {
					bases = append(bases, base)
				}
			}
			model = nil
			if provider := pm.FindProvider("Anthropic"); provider != nil {
				for _, base := range bases {
					if base == "" {
						continue
					}
					if canonical := pm.FindModel(provider, base); canonical != nil {
						model = canonical
						break
					}
					for _, candidate := range provider.Models {
						if candidate != nil && isAnthropicDatedName(candidate.Name, base) &&
							(model == nil || candidate.Name[len(candidate.Name)-8:] > model.Name[len(model.Name)-8:]) {
							model = candidate
						}
					}
					if model != nil {
						break
					}
				}
			}
			if model == nil {
				model = aliasModel
			}
		}
		if model != nil && model.MaxOutput != nil && *model.MaxOutput > 0 &&
			(model.ContextLength == nil || *model.MaxOutput < *model.ContextLength) {
			if derivedCap > 0 && *model.MaxOutput > derivedCap {
				return derivedCap
			}
			return *model.MaxOutput
		}
	}
	return anthropicDefaultMaxTokens
}

func isAnthropicDatedName(name, base string) bool {
	if len(name) != len(base)+9 || !strings.EqualFold(name[:len(base)], base) || name[len(base)] != '-' {
		return false
	}
	for _, digit := range name[len(base)+1:] {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

// anthropicSupportsThinking accepts the thinking parameter on Claude 3.7 and
// later; older Claude 3.x models reject the field outright.
func anthropicSupportsThinking(modelName string) bool {
	major, minor, ok := claudeVersion(strings.ToLower(modelName))
	return ok && (major > 3 || (major == 3 && minor >= 7))
}

// anthropicSupportsThinkingDisabled excludes model generations that reject
// the disabled thinking configuration despite supporting thinking controls.
func anthropicSupportsThinkingDisabled(modelName string) bool {
	name := strings.ToLower(modelName)
	if !anthropicSupportsThinking(name) {
		return false
	}
	for _, unsupported := range []string{
		"claude-fable-5",
		"claude-mythos-5",
		"claude-opus-5-5",
		"claude-opus-5-6",
		"claude-sonnet-5-5",
		"claude-sonnet-5-6",
	} {
		if strings.HasPrefix(name, unsupported) {
			return false
		}
	}
	return true
}

// anthropicStreamTimeout sizes a streaming deadline from its max_tokens budget
// at 128k tokens per hour, keeping streamCallTimeout as the minimum.
func anthropicStreamTimeout(maxTokens int) time.Duration {
	budget := time.Duration(maxTokens) * (time.Hour / 128000)
	if budget < streamCallTimeout {
		return streamCallTimeout
	}
	return budget
}

func applyAnthropicChatConfig(reqBody map[string]interface{}, modelName string, chatModelConfig *ChatConfig, derivedCap int) error {
	reqBody["max_tokens"] = anthropicMaxTokens(modelName, chatModelConfig, derivedCap)
	if chatModelConfig == nil {
		return nil
	}
	// Unset or enabled thinking keeps the server-side default, since manual
	// extended thinking needs a budget_tokens the caller did not supply.
	if (chatModelConfig.RequireThinkingOff || chatModelConfig.PreferThinkingOff) && anthropicSupportsThinkingDisabled(modelName) {
		reqBody["thinking"] = map[string]any{"type": "disabled"}
	}
	if chatModelConfig.Temperature != nil {
		reqBody["temperature"] = *chatModelConfig.Temperature
	}
	if chatModelConfig.TopP != nil {
		reqBody["top_p"] = *chatModelConfig.TopP
	}
	if chatModelConfig.Stop != nil {
		reqBody["stop_sequences"] = *chatModelConfig.Stop
	}
	var tools []map[string]any
	for _, raw := range normalizeToolList(chatModelConfig.Tools) {
		tool, ok := raw.(map[string]any)
		if !ok {
			return fmt.Errorf("anthropic: invalid tool definition")
		}
		function, ok := tool["function"].(map[string]any)
		if !ok {
			function = tool
		}
		name, _ := function["name"].(string)
		if name == "" {
			return fmt.Errorf("anthropic: tool name is required")
		}
		inputSchema := map[string]any{"type": "object", "properties": map[string]any{}}
		if parameters, present := function["parameters"]; present {
			if parameters == nil {
				return fmt.Errorf("anthropic: tool %q parameters must be an object", name)
			}
			switch p := parameters.(type) {
			case map[string]any:
				if p == nil {
					return fmt.Errorf("anthropic: tool %q parameters must be an object", name)
				}
				inputSchema = p
			default:
				data, err := json.Marshal(p)
				if err != nil {
					return fmt.Errorf("anthropic: tool %q parameters cannot be marshaled: %w", name, err)
				}
				var m map[string]any
				if err := json.Unmarshal(data, &m); err != nil || m == nil {
					return fmt.Errorf("anthropic: tool %q parameters must be an object", name)
				}
				inputSchema = m
			}
		}
		nativeTool := map[string]any{"name": name, "input_schema": inputSchema}
		if description, ok := function["description"].(string); ok {
			nativeTool["description"] = description
		}
		tools = append(tools, nativeTool)
	}
	if len(tools) > 0 {
		reqBody["tools"] = tools
	}
	if choice := chatModelConfig.ToolChoiceValue; choice != nil {
		value, ok := choice.(map[string]any)
		if !ok {
			return fmt.Errorf("anthropic: invalid tool choice")
		}
		function, _ := value["function"].(map[string]any)
		name, _ := function["name"].(string)
		if name == "" {
			return fmt.Errorf("anthropic: tool choice name is required")
		}
		reqBody["tool_choice"] = map[string]any{"type": "tool", "name": name}
	} else if choice := chatModelConfig.ToolChoice; choice != nil {
		value := *choice
		switch value {
		case "required":
			value = "any"
		case "auto", "none":
		default:
			return fmt.Errorf("anthropic: unsupported tool choice %q", value)
		}
		reqBody["tool_choice"] = map[string]any{"type": value}
	}
	return nil
}

func setAnthropicHeaders(req *http.Request, apiKey string, streaming bool) {
	req.Header.Set("Content-Type", "application/json")
	if streaming {
		req.Header.Set("Accept", "text/event-stream")
	} else {
		req.Header.Set("Accept", "application/json")
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", anthropicVersion)
}

func anthropicMessages(messages []Message) ([]map[string]interface{}, string, error) {
	apiMessages := make([]map[string]interface{}, 0, len(messages))
	systemPrompts := make([]string, 0)
	for _, msg := range messages {
		role := strings.ToLower(strings.TrimSpace(msg.Role))
		if role == "tool" {
			if msg.ToolCallID == "" {
				return nil, "", fmt.Errorf("anthropic: tool result requires tool_call_id")
			}
			content, err := anthropicContent(msg.Content)
			if err != nil {
				return nil, "", err
			}
			block := map[string]any{"type": "tool_result", "tool_use_id": msg.ToolCallID, "content": content}
			if len(apiMessages) > 0 && apiMessages[len(apiMessages)-1]["role"] == "user" {
				if blocks, ok := apiMessages[len(apiMessages)-1]["content"].([]map[string]any); ok {
					apiMessages[len(apiMessages)-1]["content"] = append(blocks, block)
					continue
				}
			}
			apiMessages = append(apiMessages, map[string]any{"role": "user", "content": []map[string]any{block}})
			continue
		}
		if role == "assistant" && len(msg.ToolCalls) > 0 {
			var blocks []map[string]any
			if msg.Content != nil && msg.Content != "" {
				content, err := anthropicContent(msg.Content)
				if err != nil {
					return nil, "", err
				}
				if text, ok := content.(string); ok {
					blocks = append(blocks, map[string]any{"type": "text", "text": text})
				} else {
					blocks = content.([]map[string]any)
				}
			}
			for _, call := range msg.ToolCalls {
				function, _ := call["function"].(map[string]any)
				name, _ := function["name"].(string)
				id, _ := call["id"].(string)
				arguments, _ := function["arguments"].(string)
				var input map[string]any
				if id == "" || name == "" || decodeToolInput(arguments, &input) != nil || input == nil {
					return nil, "", fmt.Errorf("anthropic: invalid assistant tool call")
				}
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": id, "name": name, "input": input})
			}
			apiMessages = append(apiMessages, map[string]any{"role": role, "content": blocks})
			continue
		}
		content, err := anthropicContent(msg.Content)
		if err != nil {
			return nil, "", err
		}
		switch role {
		case "system":
			if text, ok := anthropicSystemText(content); ok && text != "" {
				systemPrompts = append(systemPrompts, text)
			}
		case "user", "assistant":
			apiMessages = append(apiMessages, map[string]interface{}{
				"role":    role,
				"content": content,
			})
		default:
			return nil, "", fmt.Errorf("anthropic: unsupported message role %q", msg.Role)
		}
	}
	if len(apiMessages) == 0 {
		return nil, "", fmt.Errorf("messages is empty")
	}
	return apiMessages, strings.Join(systemPrompts, "\n\n"), nil
}

func anthropicSystemText(content interface{}) (string, bool) {
	switch value := content.(type) {
	case string:
		return value, true
	case []map[string]interface{}:
		parts := make([]string, 0, len(value))
		for _, block := range value {
			if block["type"] == "text" {
				if text, ok := block["text"].(string); ok {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n"), true
	default:
		return "", false
	}
}

func anthropicContent(content interface{}) (interface{}, error) {
	switch value := content.(type) {
	case string:
		return value, nil
	case []interface{}:
		return anthropicContentBlocks(value)
	case []map[string]interface{}:
		blocks := make([]interface{}, 0, len(value))
		for _, block := range value {
			blocks = append(blocks, block)
		}
		return anthropicContentBlocks(blocks)
	default:
		return nil, fmt.Errorf("anthropic: unsupported message content type %T", content)
	}
}

func anthropicContentBlocks(blocks []interface{}) ([]map[string]interface{}, error) {
	apiBlocks := make([]map[string]interface{}, 0, len(blocks))
	for _, item := range blocks {
		block, ok := item.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("anthropic: invalid content block %T", item)
		}
		converted, err := anthropicContentBlock(block)
		if err != nil {
			return nil, err
		}
		apiBlocks = append(apiBlocks, converted)
	}
	return apiBlocks, nil
}

func anthropicContentBlock(block map[string]interface{}) (map[string]interface{}, error) {
	blockType, _ := block["type"].(string)
	switch blockType {
	case "text":
		text, ok := block["text"].(string)
		if !ok {
			return nil, fmt.Errorf("anthropic: text block missing or invalid text field %T", block["text"])
		}
		return map[string]interface{}{"type": "text", "text": text}, nil
	case "image":
		return validateAnthropicImageBlock(block)
	case "image_url":
		return anthropicImageURLBlock(block)
	default:
		return nil, fmt.Errorf("anthropic: unsupported content block type %q", blockType)
	}
}

func validateAnthropicImageBlock(block map[string]interface{}) (map[string]interface{}, error) {
	source, ok := block["source"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("anthropic: image block missing source object")
	}
	sourceType, ok := source["type"].(string)
	if !ok || sourceType == "" {
		return nil, fmt.Errorf("anthropic: image source missing type")
	}
	switch sourceType {
	case "url":
		if url, ok := source["url"].(string); !ok || url == "" {
			return nil, fmt.Errorf("anthropic: image url source missing url")
		}
	case "base64":
		mediaType, ok := source["media_type"].(string)
		if !ok || mediaType == "" {
			return nil, fmt.Errorf("anthropic: image base64 source missing media_type")
		}
		data, ok := source["data"].(string)
		if !ok || data == "" {
			return nil, fmt.Errorf("anthropic: image base64 source missing data")
		}
		if _, err := base64.StdEncoding.DecodeString(data); err != nil {
			return nil, fmt.Errorf("anthropic: invalid base64 image data: %w", err)
		}
	default:
		return nil, fmt.Errorf("anthropic: unsupported image source type %q", sourceType)
	}
	return block, nil
}

func anthropicImageURLBlock(block map[string]interface{}) (map[string]interface{}, error) {
	imageURL, ok := block["image_url"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("anthropic: image_url block missing image_url object")
	}
	url, _ := imageURL["url"].(string)
	if url == "" {
		return nil, fmt.Errorf("anthropic: image_url block missing url")
	}
	source := map[string]interface{}{
		"type": "url",
		"url":  url,
	}
	if strings.HasPrefix(url, "data:") {
		mediaType, data, err := parseDataImageURL(url)
		if err != nil {
			return nil, err
		}
		source = map[string]interface{}{
			"type":       "base64",
			"media_type": mediaType,
			"data":       data,
		}
	}
	return map[string]interface{}{
		"type":   "image",
		"source": source,
	}, nil
}

func parseDataImageURL(url string) (string, string, error) {
	const marker = ";base64,"
	if !strings.HasPrefix(url, "data:") || !strings.Contains(url, marker) {
		return "", "", fmt.Errorf("anthropic: unsupported data image url")
	}
	trimmed := strings.TrimPrefix(url, "data:")
	parts := strings.SplitN(trimmed, marker, 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("anthropic: invalid data image url")
	}
	if _, err := base64.StdEncoding.DecodeString(parts[1]); err != nil {
		return "", "", fmt.Errorf("anthropic: invalid base64 image data: %w", err)
	}
	return parts[0], parts[1], nil
}

func parseAnthropicChatResponse(body []byte, _ *ChatConfig) (chatResponseParts, error) {
	var envelope struct {
		ID      string          `json:"id"`
		Content json.RawMessage `json:"content"`
		Usage   struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(&envelope); err != nil {
		return chatResponseParts{}, fmt.Errorf("failed to parse response: %w", err)
	}
	// Reject trailing data the way json.Unmarshal does; a decoder otherwise
	// accepts any bytes after the first top-level value.
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		if err != nil {
			return chatResponseParts{}, fmt.Errorf("failed to parse response: %w", err)
		}
		return chatResponseParts{}, fmt.Errorf("failed to parse response: unexpected trailing data")
	}

	totalPromptTokens := envelope.Usage.InputTokens +
		envelope.Usage.CacheCreationInputTokens +
		envelope.Usage.CacheReadInputTokens

	var usage *TokenUsage
	if totalPromptTokens > 0 || envelope.Usage.OutputTokens > 0 {
		usage = &TokenUsage{
			PromptTokens:     totalPromptTokens,
			CompletionTokens: envelope.Usage.OutputTokens,
			TotalTokens:      totalPromptTokens + envelope.Usage.OutputTokens,
		}
	}

	parts := chatResponseParts{
		RequestID: envelope.ID,
		Usage:     usage,
	}

	var content []struct {
		Type     string         `json:"type"`
		Text     string         `json:"text"`
		Thinking string         `json:"thinking"`
		ID       string         `json:"id"`
		Name     string         `json:"name"`
		Input    map[string]any `json:"input"`
	}
	if len(envelope.Content) > 0 {
		// UseNumber keeps tool input integers intact across the
		// decode → re-marshal round trip below; a plain Unmarshal widens every
		// number to float64 and silently corrupts values beyond 2^53.
		dec := json.NewDecoder(bytes.NewReader(envelope.Content))
		dec.UseNumber()
		if err := dec.Decode(&content); err != nil {
			return parts, fmt.Errorf("failed to parse response: %w", err)
		}
	}

	if len(content) == 0 {
		return parts, fmt.Errorf("no content in Anthropic response")
	}

	var answer strings.Builder
	var reasoning strings.Builder
	var toolCalls []map[string]any
	for _, block := range content {
		switch block.Type {
		case "text":
			answer.WriteString(block.Text)
		case "thinking":
			reasoning.WriteString(block.Thinking)
		case "tool_use":
			if block.ID == "" || block.Name == "" || block.Input == nil {
				return parts, fmt.Errorf("invalid tool_use in Anthropic response")
			}
			arguments, err := json.Marshal(block.Input)
			if err != nil {
				return parts, fmt.Errorf("anthropic: marshal tool input: %w", err)
			}
			toolCalls = append(toolCalls, map[string]any{"id": block.ID, "type": "function", "function": map[string]any{"name": block.Name, "arguments": string(arguments)}})
		}
	}
	if answer.Len() == 0 && len(toolCalls) == 0 {
		return parts, fmt.Errorf("no text content in Anthropic response")
	}

	ans := answer.String()
	reason := reasoning.String()
	parts.Content = &ans
	parts.ReasonContent = &reason
	parts.ToolCalls = toolCalls
	return parts, nil
}

// anthropicModelsPageSize is the largest page the models endpoint allows; the
// default is 20, which silently truncated the list for accounts with more.
const anthropicModelsPageSize = 1000

// anthropicModelsMaxPages bounds the pagination loop so a server that keeps
// returning a fresh cursor cannot make ListModels (and CheckConnection) run forever.
const anthropicModelsMaxPages = 100

func (a *AnthropicModel) ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error) {
	if err := a.baseModel.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	apiKey := strings.TrimSpace(*apiConfig.ApiKey)

	baseURLRegion := a.region(apiConfig)
	baseURLConfig := &APIConfig{Region: &baseURLRegion}
	baseURLConfig.BaseURL = apiConfig.BaseURL

	endpoint, err := a.baseModel.EndpointURL(baseURLConfig, a.baseModel.URLSuffix.Models)
	if err != nil {
		return nil, err
	}

	models := make([]ListModelResponse, 0)
	afterID := ""
	for pageNum := 0; pageNum < anthropicModelsMaxPages; pageNum++ {
		page, err := a.listModelsPage(ctx, endpoint, apiKey, afterID)
		if err != nil {
			return nil, err
		}
		for _, item := range page.Data {
			if item.ID != "" {
				models = append(models, ListModelResponse{
					Name: item.ID,
				})
			}
		}
		if !page.HasMore || page.LastID == "" || page.LastID == afterID {
			return models, nil
		}
		afterID = page.LastID
	}
	return nil, fmt.Errorf("models list exceeded %d pages", anthropicModelsMaxPages)
}

type anthropicModelsPage struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
	HasMore bool   `json:"has_more"`
	LastID  string `json:"last_id"`
}

func (a *AnthropicModel) listModelsPage(ctx context.Context, endpoint, apiKey, afterID string) (*anthropicModelsPage, error) {
	query := url.Values{}
	query.Set("limit", strconv.Itoa(anthropicModelsPageSize))
	if afterID != "" {
		query.Set("after_id", afterID)
	}
	pageURL := endpoint
	if strings.Contains(pageURL, "?") {
		pageURL += "&" + query.Encode()
	} else {
		pageURL += "?" + query.Encode()
	}

	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	setAnthropicHeaders(req, apiKey, false)

	resp, err := a.baseModel.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("anthropic models API error: %s, body: %s", resp.Status, string(body))
	}

	var result anthropicModelsPage
	if err = json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	return &result, nil
}

func (a *AnthropicModel) CheckConnection(ctx context.Context, apiConfig *APIConfig) error {
	_, err := a.ListModels(ctx, apiConfig)
	return err
}

func (a *AnthropicModel) ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) (streamErr error) {
	if modelConfig != nil {
		modelConfig.ToolCallsResult = nil
	}
	if err := a.baseModel.APIConfigCheck(apiConfig); err != nil {
		return err
	}
	apiKey := strings.TrimSpace(*apiConfig.ApiKey)
	if len(messages) == 0 {
		return fmt.Errorf("messages is empty")
	}

	apiMessages, systemPrompt, err := anthropicMessages(messages)
	if err != nil {
		return err
	}

	baseURLRegion := a.region(apiConfig)
	baseURLConfig := &APIConfig{Region: &baseURLRegion}
	baseURLConfig.BaseURL = apiConfig.BaseURL

	url, err := a.baseModel.EndpointURL(baseURLConfig, a.baseModel.URLSuffix.Chat)
	if err != nil {
		return err
	}

	reqBody := map[string]interface{}{
		"model":    modelName,
		"messages": apiMessages,
		"stream":   true,
	}
	if systemPrompt != "" {
		reqBody["system"] = systemPrompt
	}
	if err := applyAnthropicChatConfig(reqBody, modelName, withClaudeSamplingPolicy(modelName, modelConfig), 0); err != nil {
		return err
	}

	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return fmt.Errorf("failed to marshal request: %w", err)
	}

	maxTokens, _ := reqBody["max_tokens"].(int)
	ctx, cancel := context.WithTimeout(ctx, anthropicStreamTimeout(maxTokens))
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBuffer(jsonData))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	setAnthropicHeaders(req, apiKey, true)

	resp, err := a.baseModel.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("anthropic messages API error: %s, body: %s", resp.Status, string(body))
	}

	sawTerminal := false
	var streamUsage TokenUsage
	var streamRequestID string
	sawUsage := false
	var (
		inputTokens      int
		cacheCreation    int
		cacheRead        int
		hasInputTokens   bool
		hasCacheCreation bool
		hasCacheRead     bool
	)

	updateUsage := func(usageMap map[string]interface{}) {
		if usageMap == nil {
			return
		}
		if v, ok := usageMap["input_tokens"].(float64); ok {
			inputTokens = int(v)
			hasInputTokens = true
			sawUsage = true
		}
		if v, ok := usageMap["cache_creation_input_tokens"].(float64); ok {
			cacheCreation = int(v)
			hasCacheCreation = true
			sawUsage = true
		}
		if v, ok := usageMap["cache_read_input_tokens"].(float64); ok {
			cacheRead = int(v)
			hasCacheRead = true
			sawUsage = true
		}
		if v, ok := usageMap["output_tokens"].(float64); ok {
			streamUsage.CompletionTokens = int(v)
			sawUsage = true
		}

		if hasInputTokens || hasCacheCreation || hasCacheRead {
			streamUsage.PromptTokens = inputTokens + cacheCreation + cacheRead
		}
	}

	var usageRecorded bool
	recordKnownUsage := func() {
		if usageRecorded || !sawUsage {
			return
		}
		usageRecorded = true
		streamUsage.TotalTokens = streamUsage.PromptTokens + streamUsage.CompletionTokens
		if streamRequestID != "" && modelUsage != nil && modelUsage.RequestID == "" {
			modelUsage.RequestID = streamRequestID
		}
		if streamErr != nil || !sawTerminal {
			errMsg := "anthropic: stream ended before message_stop"
			if streamErr != nil {
				errMsg = streamErr.Error()
			}
			if modelUsage != nil && modelUsage.ErrorMessage == "" {
				modelUsage.ErrorMessage = errMsg
			}
		}
		applyStreamUsage(modelConfig, modelUsage, &streamUsage)
	}
	defer recordKnownUsage()

	type toolBlock struct {
		id, name string
		input    map[string]any
		partial  strings.Builder
	}
	pendingTools := make(map[float64]*toolBlock)
	toolCalls := make(map[int]map[string]any)
	done, err := ParseSSEStream[map[string]interface{}](resp.Body, func(event map[string]interface{}) error {
		eventType, _ := event["type"].(string)
		switch eventType {
		case "content_block_start":
			block, _ := event["content_block"].(map[string]any)
			if block["type"] != "tool_use" {
				return nil
			}
			index, ok := event["index"].(float64)
			id, _ := block["id"].(string)
			name, _ := block["name"].(string)
			input, _ := block["input"].(map[string]any)
			if !ok || index < 0 || index != float64(int(index)) || id == "" || name == "" || input == nil {
				return fmt.Errorf("anthropic: invalid streamed tool_use block")
			}
			pendingTools[index] = &toolBlock{id: id, name: name, input: input}
		case "content_block_delta":
			delta, ok := event["delta"].(map[string]interface{})
			if !ok {
				return nil
			}
			deltaType, _ := delta["type"].(string)
			switch deltaType {
			case "input_json_delta":
				index, ok := event["index"].(float64)
				tool := pendingTools[index]
				partial, valid := delta["partial_json"].(string)
				if !ok || tool == nil || !valid {
					return fmt.Errorf("anthropic: invalid streamed tool input delta")
				}
				tool.partial.WriteString(partial)
			case "text_delta":
				if text, ok := delta["text"].(string); ok && text != "" {
					if err := sender(&text, nil); err != nil {
						return err
					}
				}
			case "thinking_delta":
				if thinking, ok := delta["thinking"].(string); ok && thinking != "" {
					if err := sender(nil, &thinking); err != nil {
						return err
					}
				}
			}
		case "content_block_stop":
			index, ok := event["index"].(float64)
			if tool := pendingTools[index]; ok && tool != nil {
				if tool.partial.Len() > 0 {
					if err := decodeToolInput(tool.partial.String(), &tool.input); err != nil {
						return fmt.Errorf("anthropic: invalid streamed tool input: %w", err)
					}
				}
				if tool.input == nil {
					return fmt.Errorf("anthropic: streamed tool input must be an object")
				}
				arguments, err := json.Marshal(tool.input)
				if err != nil {
					return fmt.Errorf("anthropic: marshal streamed tool input: %w", err)
				}
				toolCalls[int(index)] = map[string]any{
					"id": tool.id, "type": "function",
					"function": map[string]any{"name": tool.name, "arguments": string(arguments)},
				}
				delete(pendingTools, index)
			}
		case "message_start":
			message, ok := event["message"].(map[string]interface{})
			if !ok {
				return nil
			}
			if id, ok := message["id"].(string); ok && id != "" {
				streamRequestID = id
			}
			if usage, ok := message["usage"].(map[string]interface{}); ok {
				updateUsage(usage)
			}
		case "message_delta":
			// message_delta carries the running total of output tokens
			// and may also carry updated input/cache tokens.
			if usage, ok := event["usage"].(map[string]interface{}); ok {
				updateUsage(usage)
			}
		case "message_stop":
			sawTerminal = true
		case "error":
			errInfo, _ := event["error"].(map[string]interface{})
			message, _ := errInfo["message"].(string)
			return fmt.Errorf("anthropic stream error: %s", message)
		default:
			if usage, ok := event["usage"].(map[string]interface{}); ok {
				updateUsage(usage)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to scan response body: %w", err)
	}
	if !done && !sawTerminal {
		return fmt.Errorf("anthropic: stream ended before message_stop")
	}
	if len(pendingTools) > 0 {
		return fmt.Errorf("anthropic: stream ended before tool content_block_stop")
	}
	setSortedToolCallsResult(modelConfig, toolCalls)

	recordKnownUsage()

	endOfStream := "[DONE]"
	if sendErr := sender(&endOfStream, nil); sendErr != nil {
		streamErr = sendErr
		if modelUsage != nil && modelUsage.ErrorMessage == "" {
			modelUsage.ErrorMessage = sendErr.Error()
		}
		return sendErr
	}
	return nil
}

func (a *AnthropicModel) Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error) {
	return nil, fmt.Errorf("%s: no such method: Embed", a.Name())
}

func (a *AnthropicModel) Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Rerank", a.Name())
}

func (a *AnthropicModel) TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error) {
	return nil, fmt.Errorf("%s: no such method: TranscribeAudio", a.Name())
}

func (a *AnthropicModel) TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: TranscribeAudioWithSender", a.Name())
}

func (a *AnthropicModel) AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, asrConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error) {
	return nil, fmt.Errorf("%s: no such method: AudioSpeech", a.Name())
}

func (a *AnthropicModel) AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error {
	return fmt.Errorf("%s: no such method: AudioSpeechWithSender", a.Name())
}

func (a *AnthropicModel) OCRFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: OCRFile", a.Name())
}

func (a *AnthropicModel) ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ParseFile", a.Name())
}

func (a *AnthropicModel) Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error) {
	return nil, fmt.Errorf("%s: no such method: Balance", a.Name())
}

func (a *AnthropicModel) ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error) {
	return nil, fmt.Errorf("%s: no such method: ListTasks", a.Name())
}

func (a *AnthropicModel) ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error) {
	return nil, fmt.Errorf("%s: no such method: ShowTask", a.Name())
}

func (a *AnthropicModel) Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error) {
	return nil, fmt.Errorf("%s: no such method: Decide", a.Name())
}
