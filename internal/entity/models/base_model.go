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
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"ragflow/internal/common"
	"ragflow/internal/engine/clickhouse"
	"sort"
	"strconv"
	"strings"
	"time"
)

// APIStatusError is a provider HTTP failure with its status code preserved, so
// callers can act on the status (failover cooldown, retry) instead of matching
// the error text. hideBody prevents untrusted MWS responses from echoing
// credentials through user-visible error messages.
type APIStatusError struct {
	Status     int
	Body       string
	RetryAfter time.Duration
	hideBody   bool
}

func (e *APIStatusError) Error() string {
	if e.hideBody {
		return fmt.Sprintf("API request failed with status %d", e.Status)
	}
	return fmt.Sprintf("API request failed with status %d: %s", e.Status, e.Body)
}

func (e *APIStatusError) HTTPStatus() int {
	if e == nil {
		return 0
	}
	return e.Status
}

func (e *APIStatusError) RetryAfterDuration() time.Duration {
	if e == nil {
		return 0
	}
	return e.RetryAfter
}

func retryAfterHeader(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if retryAt, err := http.ParseTime(value); err == nil {
		if delay := retryAt.Sub(now); delay > 0 {
			return delay
		}
	}
	return 0
}

// IsRequestRejected reports whether the failure is a client request
// rejection. This includes local input errors and HTTP 4xx payload refusals
// except for transient 408/429 and member-health 401/402/403 responses.
// Replaying a malformed or oversized payload on another group member
// would fail again, so it must not deactivate a healthy member.
// Bad credentials, exhausted quota or forbidden model access can be
// specific to one member, so 401/402/403 stay eligible for failover.
// Unclassified errors (drivers with bespoke HTTP handling) report false,
// keeping the conservative flip behavior.
func IsRequestRejected(err error) bool {
	var statusErr *APIStatusError
	if !errors.As(err, &statusErr) {
		var inputErr *localInputError
		return errors.As(err, &inputErr)
	}
	s := statusErr.Status
	switch s {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden:
		return false
	}
	return s >= http.StatusBadRequest && s < http.StatusInternalServerError &&
		s != http.StatusRequestTimeout && s != http.StatusTooManyRequests
}

// localInputError marks an input that the driver could not process locally.
// Keep the underlying error available without inventing an HTTP status.
type localInputError struct{ error }

func (e *localInputError) Unwrap() error { return e.error }

type BaseModel struct {
	BaseURL          map[string]string
	URLSuffix        URLSuffix
	httpClient       *http.Client
	AllowEmptyAPIKey bool
	hideAPIErrorBody bool
	// authHeader, when non-nil, supplies the (name, value) pair used for
	// authentication instead of the default "Authorization: Bearer <key>".
	// Drivers with non-standard auth (e.g. Xiaomi's api-key header, Xunfei's
	// spark_api_password bundle) set it in their constructor.
	authHeader func(*APIConfig) (string, string)
	// requestHeaders, when non-nil, adds driver-specific headers to every
	// request built by the shared helpers. It runs before authentication is
	// applied, so authentication headers take precedence over anything it
	// sets. It receives the request itself, so a driver can decide from the
	// actual destination (e.g. AI/ML API sends partner attribution only to its
	// own gateway host).
	requestHeaders func(*http.Request)
}

// chatResponseParts is the provider-normalized result of a non-streaming chat
// completion. Provider response structs remain provider-specific; only the
// common ChatResponse and model-usage handling is shared.
type chatResponseParts struct {
	RequestID     string
	Content       *string
	ReasonContent *string
	ToolCalls     []map[string]any
	Usage         *TokenUsage
}

// chatResponseExtractor parses one provider-specific response and maps it
// into the common result used by RAGFlow's chat model abstraction.
type chatResponseExtractor func([]byte, *ChatConfig) (chatResponseParts, error)

// parseChatCompletionResponse applies the shared ChatResponse and
// usage-accounting flow after the provider-specific response is parsed.
func parseChatCompletionResponse(body []byte, chatConfig *ChatConfig, modelUsage *common.ModelUsage, extract chatResponseExtractor) (*ChatResponse, error) {
	parts, err := extract(body, chatConfig)
	if err != nil {
		return nil, err
	}

	recordResponseUsage(modelUsage, parts.RequestID, parts.Usage, "chat")

	return &ChatResponse{
		Answer:        parts.Content,
		ReasonContent: parts.ReasonContent,
		ToolCalls:     parts.ToolCalls,
		Usage:         parts.Usage,
	}, nil
}

// recordResponseUsage records the request ID and token usage returned by a
// completed model response.
//
// When modelUsage is nil (caller did not pass a usage context) but
// usage is non-nil, we still surface a single CollectModelUsage call
// against a synthetic empty ModelUsage so the analytics path can
// observe the provider's reported token counts. Without this, drivers
// whose upstream service layer passes nil — common in the current
// model_chat / generator code paths — would never reach the stats
// driver and the token usage would be invisible. The synthetic record
// carries zero UserID/TenantID; production callers should pass a
// populated *common.ModelUsage to attribute usage to a tenant.
func recordResponseUsage(modelUsage *common.ModelUsage, requestID string, usage *TokenUsage, modelType string) {
	if usage == nil {
		return
	}
	if modelUsage == nil {
		// The synthetic record is built at response time, so StartAt carries
		// the completion time; callers that know the call start should pass
		// a usage with StartAt set before the call instead.
		modelUsage = &common.ModelUsage{StartAt: time.Now()}
	}
	if modelUsage.Type == "" {
		modelUsage.Type = modelType
	}
	modelUsage.RequestID = requestID
	if err := collectModelUsage(modelUsage, usage); err != nil {
		common.Error("Failed to collect model usage", err)
	}
}

// collectModelUsage records token usage and response time for one model call.
// The caller owns setting RequestID because streaming providers can receive it
// in a different event from usage.
func collectModelUsage(modelUsage *common.ModelUsage, usage *TokenUsage) error {
	if modelUsage == nil {
		return nil
	}
	if usage != nil {
		modelUsage.InputTokens = usage.PromptTokens
		modelUsage.OutputTokens = usage.CompletionTokens
		modelUsage.TotalTokens = usage.TotalTokens
	}
	// StartAt may still be zero when the caller built an explicit ModelUsage
	// without one in a build without the usage template resolver (which would
	// have stamped it in usageFor). In that case we cannot compute a
	// meaningful response time; leave it at zero instead of reporting a huge
	// epoch delta.
	if !modelUsage.StartAt.IsZero() {
		modelUsage.ResponseTimeMS = time.Since(modelUsage.StartAt).Milliseconds()
	}
	driver := clickhouse.GetDriver()
	if driver == nil {
		return nil
	}
	return driver.CollectModelUsage(modelUsage)
}

// applyStreamUsage exposes streamed token usage to the caller and records it
// for model-usage analytics when a usage event is received. Analytics failures
// are logged but do not interrupt the stream.
//
// Like recordResponseUsage, a nil modelUsage (the common case from the
// model_chat / generator service layer) still surfaces a synthetic
// CollectModelUsage call so streaming usage is not silently dropped. The
// synthetic record carries zero UserID/TenantID; production callers should
// pass a populated *common.ModelUsage to attribute usage to a tenant.
func applyStreamUsage(chatConfig *ChatConfig, modelUsage *common.ModelUsage, usage *TokenUsage) {
	if usage == nil {
		return
	}
	if chatConfig != nil {
		chatConfig.UsageResult = usage
	}
	if modelUsage == nil {
		modelUsage = &common.ModelUsage{StartAt: time.Now()}
	}
	if modelUsage.Type == "" {
		modelUsage.Type = "chat"
	}
	if err := collectModelUsage(modelUsage, usage); err != nil {
		common.Error("Failed to collect model usage", err)
	}
}

func (b *BaseModel) APIConfigCheck(apiConfig *APIConfig) error {
	if b.AllowEmptyAPIKey {
		return nil
	}

	if apiConfig == nil || apiConfig.ApiKey == nil || strings.TrimSpace(*apiConfig.ApiKey) == "" {
		return fmt.Errorf("api key is required")
	}

	return nil
}

// applyAuth sets the authentication header on req. Drivers with a custom
// authHeader hook (e.g. Xiaomi's api-key header, Xunfei's spark_api_password
// bundle) use it; the default is "Authorization: Bearer <key>". A driver's
// requestHeaders hook runs first, so the authentication header always wins.
func (b *BaseModel) applyAuth(req *http.Request, apiConfig *APIConfig) {
	if b.requestHeaders != nil {
		b.requestHeaders(req)
	}
	if b.authHeader != nil {
		name, value := b.authHeader(apiConfig)
		req.Header.Set(name, value)
		return
	}
	if auth := BearerAuth(apiConfig); auth != "" {
		req.Header.Set("Authorization", auth)
	}
}

func (b *BaseModel) newJSONPostRequest(ctx context.Context, url string, apiConfig *APIConfig, reqBody map[string]any) (*http.Request, error) {
	jsonData, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(jsonData))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	b.applyAuth(req, apiConfig)

	return req, nil
}

// doRequest sends a JSON POST request and returns the response body.
func (b *BaseModel) doRequest(ctx context.Context, url string, apiConfig *APIConfig, reqBody map[string]any, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := b.newJSONPostRequest(ctx, url, apiConfig, reqBody)
	if err != nil {
		return nil, err
	}

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	var body []byte
	if resp.StatusCode != http.StatusOK {
		body, err = readModelErrorBody(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("API request failed with status %d; failed to read error response: %w", resp.StatusCode, err)
		}
		return nil, &APIStatusError{
			Status:     resp.StatusCode,
			Body:       string(body),
			RetryAfter: retryAfterHeader(resp.Header.Get("Retry-After"), time.Now()),
			hideBody:   b.hideAPIErrorBody,
		}
	}

	body, err = readModelResponseBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	return body, nil
}

// doGetRequest sends a GET request and returns the response body.
func (b *BaseModel) doGetRequest(ctx context.Context, url string, apiConfig *APIConfig, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	b.applyAuth(req, apiConfig)

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, err := readModelErrorBody(resp.Body)
		if err != nil {
			return nil, fmt.Errorf("API request failed with status %d; failed to read error response: %w", resp.StatusCode, err)
		}
		return nil, &APIStatusError{
			Status:     resp.StatusCode,
			Body:       string(body),
			RetryAfter: retryAfterHeader(resp.Header.Get("Retry-After"), time.Now()),
			hideBody:   b.hideAPIErrorBody,
		}
	}

	body, err := readModelResponseBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	return body, nil
}

// doStreamRequest sends a JSON POST request and calls handler with the response body.
func (b *BaseModel) doStreamRequest(ctx context.Context, url string, apiConfig *APIConfig, reqBody map[string]any, timeout time.Duration, handler func(io.ReadCloser) error) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := b.newJSONPostRequest(ctx, url, apiConfig, reqBody)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := b.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to send request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, err := readModelErrorBody(resp.Body)
		if err != nil {
			return fmt.Errorf("API request failed with status %d; failed to read error response: %w", resp.StatusCode, err)
		}
		return &APIStatusError{
			Status:     resp.StatusCode,
			Body:       string(body),
			RetryAfter: retryAfterHeader(resp.Header.Get("Retry-After"), time.Now()),
			hideBody:   b.hideAPIErrorBody,
		}
	}

	return handler(resp.Body)
}

// BearerAuth returns the Bearer token for Authorization header,
// or empty string if apiConfig or its ApiKey is nil/empty.
func BearerAuth(apiConfig *APIConfig) string {
	if apiConfig == nil || apiConfig.ApiKey == nil {
		return ""
	}
	key := strings.TrimSpace(*apiConfig.ApiKey)
	if key == "" {
		return ""
	}
	return fmt.Sprintf("Bearer %s", key)
}

func (b *BaseModel) GetBaseURL(apiConfig *APIConfig) (string, error) {
	if apiConfig != nil && apiConfig.BaseURL != nil && *apiConfig.BaseURL != "" {
		return strings.TrimSuffix(*apiConfig.BaseURL, "/"), nil
	}

	region := "default"
	hasRegion := false
	if apiConfig != nil && apiConfig.Region != nil {
		hasRegion = true
		region = *apiConfig.Region
	}

	baseURL, ok := b.BaseURL[region]
	if !ok || baseURL == "" {
		if (!hasRegion || region == "") && b.BaseURL != nil {
			if defaultBaseURL, ok := b.BaseURL["default"]; ok && defaultBaseURL != "" {
				return defaultBaseURL, nil
			}
		}
		return "", fmt.Errorf("no base URL configured for region %q", region)
	}
	baseURL = strings.TrimSuffix(baseURL, "/")

	return baseURL, nil
}

// EndpointURL resolves the request URL for an API path suffix, joining it onto
// the base URL configured for this request. Drivers use it instead of
// fmt.Sprintf("%s/%s", baseURL, suffix) so a version segment pasted into the
// user-supplied base URL is not duplicated onto the suffix.
func (b *BaseModel) EndpointURL(apiConfig *APIConfig, suffix string) (string, error) {
	baseURL, err := b.GetBaseURL(apiConfig)
	if err != nil {
		return "", err
	}
	return joinURL(baseURL, suffix), nil
}

// fetchModelsBody validates credentials, resolves the models endpoint URL,
// and performs the authenticated GET request for a provider's model listing.
func (b *BaseModel) fetchModelsBody(ctx context.Context, apiConfig *APIConfig) ([]byte, error) {
	if err := b.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	endpoint, err := b.EndpointURL(apiConfig, b.URLSuffix.Models)
	if err != nil {
		return nil, err
	}
	return b.doGetRequest(ctx, endpoint, apiConfig, nonStreamCallTimeout)
}

// joinURL concatenates a resolved base URL with an API path suffix.
// Some providers keep the API version in url_suffix (MiniMax's
// "v1/text/chatcompletion_v2", Anthropic's "v1/messages", Xinference's
// "v1/chat/completions") and expect a versionless base URL, while
// OpenAI-compatible ones expect "/v1" to sit in the base URL. Users paste
// whichever habit they learned, so drop the duplicated segment rather than
// emitting "/v1/v1/text/chatcompletion_v2", which the provider answers 404.
func joinURL(baseURL, suffix string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	path := strings.TrimLeft(strings.TrimSpace(suffix), "/")
	if base == "" {
		return path
	}
	if path == "" {
		return base
	}
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		if version := apiVersionSegment(base[idx+1:]); version != "" && version == firstPathSegment(path) {
			base = base[:idx]
		}
	}
	return base + "/" + path
}

// apiVersionSegment reports whether the path segment is an API version marker
// such as "v1" or "v2". Only version segments are deduplicated — they are what
// users habitually paste into the base URL.
func apiVersionSegment(segment string) string {
	if len(segment) < 2 || (segment[0] != 'v' && segment[0] != 'V') {
		return ""
	}
	for _, c := range []byte(segment[1:]) {
		if c < '0' || c > '9' {
			return ""
		}
	}
	return segment
}

func firstPathSegment(path string) string {
	if idx := strings.Index(path, "/"); idx >= 0 {
		return path[:idx]
	}
	return path
}

// ParseSSEStream reads the body of an OpenAI-compatible Server-Sent Events
// response and calls onEvent for each successfully-parsed JSON payload.
// A malformed JSON payload after "data:" returns an error wrapped as
// "invalid SSE event" so the caller cannot silently swallow truncated or
// corrupted streams.
func ParseSSEStream[T any](r io.Reader, onEvent func(event T) error) (done bool, err error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			return true, nil
		}
		var event T
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			return false, fmt.Errorf("invalid SSE event: %w", err)
		}
		if err := onEvent(event); err != nil {
			return false, err
		}
	}
	return false, scanner.Err()
}

// ParseSSEStreamTolerant is like ParseSSEStream but silently skips
// malformed JSON payloads. Use this only for drivers whose upstream is
// known to interleave invalid frames the test suite documents as safe
// to ignore.
func ParseSSEStreamTolerant[T any](r io.Reader, onEvent func(event T) error) (done bool, err error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(line[5:])
		if data == "" {
			continue
		}
		if data == "[DONE]" {
			return true, nil
		}
		var event T
		if err := json.Unmarshal([]byte(data), &event); err != nil {
			continue
		}
		if err := onEvent(event); err != nil {
			return false, err
		}
	}
	return false, scanner.Err()
}

// fetchModelList requests a provider's GET /models with the API key and returns
// the entries of its "data" array. The provider name goes into the error for a
// missing URL suffix.
func fetchModelList[T any](ctx context.Context, base *BaseModel, provider string, apiConfig *APIConfig) ([]T, error) {
	if err := base.APIConfigCheck(apiConfig); err != nil {
		return nil, err
	}
	suffix := strings.Trim(strings.TrimSpace(base.URLSuffix.Models), "/")
	if suffix == "" {
		return nil, fmt.Errorf("%s: models URL suffix is not configured", provider)
	}
	return requestModelEntries[T](ctx, base, apiConfig, suffix, requireModelData)
}

// Some providers accept an absent data field as an empty inventory.
type modelListPolicy int

const (
	requireModelData modelListPolicy = iota
	allowMissingModelData
)

func requestModelEntries[T any](ctx context.Context, base *BaseModel, apiConfig *APIConfig, suffix string, policy modelListPolicy) ([]T, error) {
	url, err := base.EndpointURL(apiConfig, suffix)
	if err != nil {
		return nil, err
	}
	body, err := base.doGetRequest(ctx, url, apiConfig, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}
	var list struct {
		Data []T `json:"data"`
	}
	if err = json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}
	if policy == requireModelData && list.Data == nil {
		return nil, fmt.Errorf("invalid models list format")
	}
	return list.Data, nil
}

// ParseListModel Parse model list. Empty/whitespace IDs are skipped so
// upstream typos do not surface as blank entries in the UI.
//
// Entries the catalog cannot type fall back to name-based inference
// (InferModelTypes) so remote entries never surface type-less.
func ParseListModel(modelList ModelList) []ListModelResponse {
	var models []ListModelResponse
	pm := GetProviderManager()
	for _, model := range modelList.Models {
		modelName := strings.TrimSpace(model.ID)
		if modelName == "" {
			continue
		}
		var modelResponse ListModelResponse
		var modelEntity *Model
		if pm != nil {
			modelEntity = pm.GetModelByNameOrAlias(modelName)
		}

		modelResponse.Name = modelName
		if modelEntity != nil {
			modelResponse.MaxDimension = modelEntity.MaxDimension
			modelResponse.MaxBatchSize = modelEntity.MaxBatchSize
			modelResponse.Dimensions = modelEntity.Dimensions
			modelResponse.ContextLength = modelEntity.ContextLength
			modelResponse.MaxOutput = modelEntity.MaxOutput
			modelResponse.ModelTypes = modelEntity.ModelTypes
			modelResponse.Thinking = modelEntity.Thinking
		}

		if model.ContextLength != nil && *model.ContextLength > 0 {
			modelResponse.ContextLength = model.ContextLength
		} else if model.ContextWindow != nil && *model.ContextWindow > 0 {
			modelResponse.ContextLength = model.ContextWindow
		}
		if model.MaxTokens != nil && *model.MaxTokens > 0 {
			modelResponse.MaxOutput = model.MaxTokens
		}

		// The provider-list merge treats remote entries as authoritative
		// (internal/handler/providers.go) and the instance save path
		// persists whatever types this list carries, so a catalog miss
		// must not leave ModelTypes empty — the UI renders type-less
		// models with an LLM-only badge. Infer types from the model name
		// (vision models like qwen-vl-plus keep their VLM tag even before
		// the catalog knows them); InferModelTypes always returns at
		// least ["chat"].
		if len(modelResponse.ModelTypes) == 0 {
			modelResponse.ModelTypes = InferModelTypes(modelName)
		}
		models = append(models, modelResponse)
	}
	return FillMissingModelTypes(models)
}

const (
	// streamTTSErrorBodyBytes caps the part of a non-200 streaming-TTS response
	// that is quoted in the error message, so a large error page cannot inflate
	// the error string.
	streamTTSErrorBodyBytes = 1024
	// streamTTSErrorBodyDrainBytes bounds the follow-up read that lets a short
	// error page release its connection for reuse.
	streamTTSErrorBodyDrainBytes = 4 << 10
)

// readStreamTTSErrorBody captures the head of a failed streaming-TTS response
// for the error message, then drains a bounded remainder so the transport can
// reuse the connection. A read failure in either phase is returned with what was
// captured so far: reading only the head can succeed on a body that is later
// cut short.
func readStreamTTSErrorBody(body io.Reader) ([]byte, error) {
	head, err := io.ReadAll(io.LimitReader(body, streamTTSErrorBodyBytes))
	if err != nil {
		return head, err
	}
	if _, err := io.Copy(io.Discard, io.LimitReader(body, streamTTSErrorBodyDrainBytes)); err != nil {
		return head, err
	}
	return head, nil
}

// PostJSONRequest marshals body to JSON, creates a POST request to url
func PostJSONRequest(ctx context.Context, client *http.Client, url, auth string, body map[string]interface{}) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBuffer(data))
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	return client.Do(req)
}

func setOpt[T any](m map[string]any, key string, p *T) {
	if p != nil {
		m[key] = *p
	}
}

func buildRequestBody(cfg *ChatConfig, modelName string, messages []Message, stream bool) map[string]any {
	reqBody := map[string]any{
		"model":    modelName,
		"messages": buildChatMessages(messages),
		"stream":   stream,
	}

	if cfg != nil {
		setOpt(reqBody, "temperature", cfg.Temperature)
		setOpt(reqBody, "do_sample", cfg.DoSample)
		setOpt(reqBody, "top_p", cfg.TopP)
		setOpt(reqBody, "presence_penalty", cfg.PresencePenalty)
		setOpt(reqBody, "frequency_penalty", cfg.FrequencyPenalty)
		setOpt(reqBody, "repetition_penalty", cfg.RepetitionPenalty)
		setOpt(reqBody, "max_tokens", cfg.MaxTokens)
		setOpt(reqBody, "stop", cfg.Stop)
		if cfg.JSONMode != nil && *cfg.JSONMode {
			reqBody["response_format"] = map[string]any{"type": "json_object"}
		}

		if cfg.Tools != nil {
			reqBody["tools"] = cfg.Tools
		}
		if cfg.Tools != nil || cfg.ToolChoice != nil || cfg.ToolChoiceValue != nil {
			switch {
			case cfg.ToolChoiceValue != nil:
				reqBody["tool_choice"] = cfg.ToolChoiceValue
			case cfg.ToolChoice != nil:
				reqBody["tool_choice"] = *cfg.ToolChoice
			default:
				reqBody["tool_choice"] = "auto"
			}
		}
	}

	return reqBody
}

func validateStreamConfig(cfg *ChatConfig) error {
	if cfg != nil && cfg.Stream != nil && !*cfg.Stream {
		return fmt.Errorf("stream must be true in ChatStreamlyWithSender")
	}
	return nil
}

// buildChatMessages converts internal messages to chat API payload items.
func buildChatMessages(messages []Message) []map[string]any {
	apiMessages := make([]map[string]interface{}, len(messages))
	for i, msg := range messages {
		apiMsg := map[string]interface{}{
			"role":    msg.Role,
			"content": msg.Content,
		}
		if msg.Name != nil {
			apiMsg["name"] = msg.Name
		}
		if msg.ToolCallID != "" {
			apiMsg["tool_call_id"] = msg.ToolCallID
		}
		if len(msg.ToolCalls) > 0 {
			apiMsg["tool_calls"] = msg.ToolCalls
		}
		if msg.FunctionCall != nil {
			apiMsg["function_call"] = msg.FunctionCall
		}
		if msg.Refusal != nil {
			apiMsg["refusal"] = msg.Refusal
		}
		if msg.Audio != nil {
			apiMsg["audio"] = msg.Audio
		}
		apiMessages[i] = apiMsg
	}
	return apiMessages
}

// attachReasoningContent sends the reasoning of earlier assistant turns back
// with them. reqBody holds one item for each of messages, as buildRequestBody
// makes it.
func attachReasoningContent(reqBody map[string]any, messages []Message) {
	history, ok := reqBody["messages"].([]map[string]any)
	if !ok {
		return
	}
	for i, message := range messages {
		if message.Role == "assistant" && message.ReasoningContent != "" {
			history[i]["reasoning_content"] = message.ReasoningContent
		}
	}
}

// applyChatToolConfig adds OpenAI-compatible tool configuration to a request.
func applyChatToolConfig(reqBody map[string]interface{}, chatConfig *ChatConfig) {
	if chatConfig == nil || chatConfig.Tools == nil {
		return
	}
	reqBody["tools"] = chatConfig.Tools
	if chatConfig.ToolChoice != nil {
		if chatConfig.ToolChoiceValue != nil {
			reqBody["tool_choice"] = chatConfig.ToolChoiceValue
		} else {
			reqBody["tool_choice"] = *chatConfig.ToolChoice
		}
	}
}

// setSortedToolCallsResult stores accumulated tool calls in index order.
func setSortedToolCallsResult(chatConfig *ChatConfig, accumulatedToolCalls map[int]map[string]any) {
	if chatConfig == nil || len(accumulatedToolCalls) == 0 {
		return
	}
	indices := make([]int, 0, len(accumulatedToolCalls))
	for idx := range accumulatedToolCalls {
		indices = append(indices, idx)
	}
	sort.Ints(indices)
	toolCalls := make([]map[string]interface{}, 0, len(accumulatedToolCalls))
	for _, idx := range indices {
		toolCalls = append(toolCalls, accumulatedToolCalls[idx])
	}
	chatConfig.ToolCallsResult = &toolCalls
}

// accumulateToolCallDeltas merges streaming tool-call deltas by index.
func accumulateToolCallDeltas(delta map[string]interface{}, accumulatedToolCalls map[int]map[string]any) bool {
	toolCallDeltas, ok := delta["tool_calls"].([]interface{})
	if !ok {
		return false
	}
	for _, toolCallDelta := range toolCallDeltas {
		toolCall, ok := toolCallDelta.(map[string]interface{})
		if !ok {
			continue
		}
		idxF, ok := toolCall["index"].(float64)
		if !ok {
			continue
		}
		idx := int(idxF)
		existing, hasExisting := accumulatedToolCalls[idx]
		if !hasExisting {
			accumulatedToolCalls[idx] = cloneMap(toolCall)
			continue
		}
		appendStringField(existing, toolCall, "id")
		if typ, ok := toolCall["type"].(string); ok && typ != "" {
			existing["type"] = typ
		}
		mergeToolCallFunction(existing, toolCall)
	}
	return true
}

// appendStringField appends a non-empty string field from src into dst.
func appendStringField(dst, src map[string]interface{}, key string) {
	value, ok := src[key].(string)
	if !ok || value == "" {
		return
	}
	if existing, ok := dst[key].(string); ok {
		dst[key] = existing + value
	} else {
		dst[key] = value
	}
}

// mergeToolCallFunction merges streamed function name and arguments.
func mergeToolCallFunction(existing, delta map[string]interface{}) {
	fn, ok := delta["function"].(map[string]interface{})
	if !ok {
		return
	}
	existingFn, ok := existing["function"].(map[string]interface{})
	if !ok {
		existingFn = make(map[string]interface{})
		existing["function"] = existingFn
	}
	appendStringField(existingFn, fn, "name")
	appendStringField(existingFn, fn, "arguments")
}

// CloneMap returns a shallow copy of m.
func cloneMap(m map[string]interface{}) map[string]interface{} {
	if m == nil {
		return map[string]interface{}{}
	}
	return maps.Clone(m)
}
