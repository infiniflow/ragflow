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
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/permission"
	"ragflow/internal/tokenizer"
	"ragflow/internal/utility"
)

const defaultMaxRerankTokens = 8196

// ErrRerankTokenLimitPolicy identifies invalid token-limit configuration or oversized rerank input.
var ErrRerankTokenLimitPolicy = errors.New("rerank token limit policy")

// Message represents a chat message with role and content
//
//	is interface{} to support different formats:
//	 - string: plain text message (e.g., "Hello")
//	 - []interface{}: multimodal content array where each element is map[string]interface{}
//	   (e.g., [{"type": "text", "text": "..."}, {"type": "image_url", "image_url": {"url": "..."}}])
type Message struct {
	Role         string                   `json:"role"`
	Content      interface{}              `json:"content"`
	Name         interface{}              `json:"name,omitempty"`
	ToolCallID   string                   `json:"tool_call_id,omitempty"`
	ToolCalls    []map[string]interface{} `json:"tool_calls,omitempty"`
	FunctionCall interface{}              `json:"function_call,omitempty"`
	Refusal      interface{}              `json:"refusal,omitempty"`
	Audio        interface{}              `json:"audio,omitempty"`

	// Providers that support replaying reasoning serialize it alongside the assistant turn.
	ReasoningContent string `json:"-"`
}

// ToolCallSession executes tools within the calling turn deadline.
type ToolCallSession interface {
	ToolCall(ctx context.Context, name string, arguments map[string]interface{}) (string, error)
}

// ModelDriver interface for model functionality
type ModelDriver interface {
	NewInstance(baseURL map[string]string) ModelDriver

	Name() string

	// ChatWithMessages sends multiple messages synchronously
	ChatWithMessages(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, chatModelConfig *ChatConfig, modelUsage *common.ModelUsage) (*ChatResponse, error)
	// ChatStreamlyWithSender sends multiple messages asynchronously
	ChatStreamlyWithSender(ctx context.Context, modelName string, messages []Message, apiConfig *APIConfig, modelConfig *ChatConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error
	// Embed a list of texts into embeddings
	Embed(ctx context.Context, modelName *string, request EmbedRequest, apiConfig *APIConfig, embeddingConfig *EmbeddingConfig, modelUsage *common.ModelUsage) ([]EmbeddingData, error)
	// Rerank calculates similarity scores between query and texts
	Rerank(ctx context.Context, modelName *string, request RerankRequest, apiConfig *APIConfig, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error)
	// TranscribeAudio transcribe audio
	TranscribeAudio(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage) (*ASRResponse, error)
	TranscribeAudioWithSender(ctx context.Context, modelName *string, file *string, apiConfig *APIConfig, asrConfig *ASRConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error
	// AudioSpeech convert text to audio
	AudioSpeech(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage) (*TTSResponse, error)
	AudioSpeechWithSender(ctx context.Context, modelName *string, audioContent *string, apiConfig *APIConfig, ttsConfig *TTSConfig, modelUsage *common.ModelUsage, sender func(*string, *string) error) error
	// OCRFile OCR file
	OCRFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, ocrConfig *OCRConfig, modelUsage *common.ModelUsage) (*OCRFileResponse, error)
	// ParseFile parse file
	ParseFile(ctx context.Context, modelName *string, content []byte, url *string, apiConfig *APIConfig, parseFileConfig *ParseFileConfig, modelUsage *common.ModelUsage) (*ParseFileResponse, error)
	// ListModels List supported models
	ListModels(ctx context.Context, apiConfig *APIConfig) ([]ListModelResponse, error)

	Balance(ctx context.Context, apiConfig *APIConfig) (map[string]interface{}, error)

	CheckConnection(ctx context.Context, apiConfig *APIConfig) error

	ListTasks(ctx context.Context, apiConfig *APIConfig) ([]ListTaskStatus, error)

	ShowTask(ctx context.Context, taskID string, apiConfig *APIConfig) (*TaskResponse, error)

	Decide(ctx context.Context, modelName *string, request *DecideRequest, apiConfig *APIConfig, modelUsage *common.ModelUsage) (*DecideResponse, error)
}

// ImageOCREndpointResolver is an optional capability: the driver declares it
// can parse images and resolves its own endpoint from configuration sources —
// the instance URL, structured credentials, or a catalog-registered default
// endpoint. An empty result or error means no safe endpoint and the caller must
// fail explicitly. It must never fall back to process environment variables or
// hardcoded localhost/default URLs for an explicitly selected image OCR model;
// those sources belong to connection verification, not to parsing selection.
type ImageOCREndpointResolver interface {
	ResolveImageOCREndpoint(apiConfig *APIConfig) (string, error)
}

type ChatResponse struct {
	Answer        *string                  `json:"answer"`
	ReasonContent *string                  `json:"reason_content"`
	ToolCalls     []map[string]interface{} `json:"tool_calls,omitempty"`
	Usage         *TokenUsage              `json:"usage,omitempty"`
}

// TokenUsage holds token usage split for one LLM call. Consumed by
// LLMBundle for accurate Langfuse reporting and run aggregation.
type TokenUsage struct {
	PromptTokens     int `json:"prompt_tokens"  mapstructure:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"  mapstructure:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"  mapstructure:"total_tokens"`
}

type EmbeddingData struct {
	Embedding []float64 `json:"embedding"`
	Index     int       `json:"index"`
	// TokenCount is what this input cost, taken from the provider's reported
	// usage. Embedding APIs report usage per *request*, not per input, so the
	// ingest path distributes the request total across the inputs it sent
	// (internal/ingestion/task/embedder.go). It stays 0 for providers that
	// report no usage at all — by design, rather than inventing a number.
	TokenCount int `json:"token_count"`
}

type RerankResult struct {
	Index          int     `json:"index"`
	RelevanceScore float64 `json:"relevance_score"`
}

type RerankResponse struct {
	Data []RerankResult `json:"data"`
}

type ASRResponse struct {
	Text string `json:"text"`
}

type TTSResponse struct {
	Audio []byte `json:"audio"`
	// MediaType is the MIME type of Audio (e.g. "audio/mpeg", "audio/wav").
	// Empty means the caller's default (audio/mpeg).
	MediaType string `json:"media_type,omitempty"`
}

// OCRPage retains the source image dimensions and reading-order blocks.
// Index is the zero-based source PDF page index, including blank pages.
// A Normalized page gives block boxes as fractions (0-1) of the page instead
// of source-image pixels, and leaves Width and Height zero.
type OCRPage struct {
	Index      int        `json:"index"`
	Width      float64    `json:"width"`
	Height     float64    `json:"height"`
	Normalized bool       `json:"normalized,omitempty"`
	Blocks     []OCRBlock `json:"blocks"`
	// KeepPagePosition retains a page-only position for text or tables without a region.
	KeepPagePosition bool `json:"-"`
}

// OCRBlock carries a layout region in source-image pixels, or in page
// fractions on a Normalized page. BBox is [left, top, right, bottom]; an
// absent box is unlocated. Drivers normalize provider coordinates to this
// rectangle before returning blocks.
type OCRBlock struct {
	Text  string    `json:"text"`
	Label string    `json:"label,omitempty"`
	BBox  []float64 `json:"bbox,omitempty"`
}

// OCRBlockBody is the part of a block's text that the PDF projection
// (parser.OCRPDFResult) indexes: the text without image markup, trimmed. The
// projection drops a block whose body is empty unless it is a media region
// with a usable position.
func OCRBlockBody(text string) string {
	return strings.TrimSpace(utility.StripMarkdownImages(text))
}

type OCRFileResponse struct {
	// Text is empty (but non-nil) when the response carries only media regions.
	Text *string `json:"text"`
	// Pages is optional structured output for internal parsing; nil means unavailable.
	Pages []OCRPage `json:"-"`
	// Warnings reports partial failures internally; the public response stays text-only.
	Warnings []string `json:"-"`
}

// FeatureTools marks a listed model as supporting tool calling. The model
// settings page reads it from a listing's `features` to set `is_tools`.
const FeatureTools = "is_tools"

type ListModelResponse struct {
	Name          string   `json:"name"`
	ContextLength *int     `json:"context_length"`
	MaxOutput     *int     `json:"max_output"`
	ModelTypes    []string `json:"model_types"`
	// ModelTypesInferred reports that ModelTypes was guessed from the model
	// name rather than declared by the provider, so a catalog entry may
	// override it when listings are merged.
	ModelTypesInferred bool           `json:"-"`
	Thinking           *ModelThinking `json:"thinking"`
	MaxDimension       *int           `json:"max_dimension"`  // used by embedding models
	MaxBatchSize       *int           `json:"max_batch_size"` // used by embedding models
	Dimensions         []int          `json:"dimensions"`
	// Features names the capabilities the provider's listing declares, such as
	// FeatureTools. Empty means the listing does not say.
	Features []string `json:"features,omitempty"`
}

type ParseFileResponse struct {
	TaskID string `json:"task_id"`
}

type ListTaskStatus struct {
	TaskID string `json:"task_id"`
	Status string `json:"status"`
}

type TaskSegment struct {
	Index   int    `json:"index"`
	Content string `json:"content"`
}

type TaskResponse struct {
	Segments []TaskSegment `json:"segments"`
}

type Question interface {
	isQuestion()
}

type Noul struct {
	Instructions any           `json:"instructions"`
	Criteria     *NoulCriteria `json:"criteria,omitempty"`
}

func (Noul) isQuestion() {}

func (q Noul) MarshalJSON() ([]byte, error) {
	type question Noul
	return json.Marshal(struct {
		Type string `json:"type"`
		question
	}{Type: "noul", question: question(q)})
}

type NoulCriteria struct {
	True  any `json:"true,omitzero"`
	False any `json:"false,omitzero"`
}

// Choice asks one question whose answers are a fixed set of labels. Criteria
// maps each label to the criteria that label must meet; the endpoint returns the
// label it picks plus a probability per label.
type Choice struct {
	Instructions any `json:"instructions"`
	Criteria     any `json:"criteria"`
}

func (Choice) isQuestion() {}

func (q Choice) MarshalJSON() ([]byte, error) {
	type question Choice
	return json.Marshal(struct {
		Type string `json:"type"`
		question
	}{Type: "choice", question: question(q)})
}

type Score struct {
	Instructions any `json:"instructions"`
	Criteria     any `json:"criteria"`
}

func (Score) isQuestion() {}

func (q Score) MarshalJSON() ([]byte, error) {
	type question Score
	return json.Marshal(struct {
		Type string `json:"type"`
		question
	}{Type: "score", question: question(q)})
}

// Box asks the endpoint to locate something in the state it is given.

type Box struct {
	Instructions any `json:"instructions"`
}

func (Box) isQuestion() {}

func (q Box) MarshalJSON() ([]byte, error) {
	type question Box
	return json.Marshal(struct {
		Type string `json:"type"`
		question
	}{Type: "box", question: question(q)})
}

type DecideRequest struct {
	State     any                 `json:"state"`
	Questions map[string]Question `json:"questions"`
}

// MaxDecisionQuestions is the System One endpoint's per-request question limit.
const MaxDecisionQuestions = 16

type DecisionAnswer struct {
	Type string `json:"type"`
	// Noul is the probability the question's statement holds, for a noul answer.
	Noul *float64 `json:"noul,omitempty"`
	// Choice is the label the endpoint picked, for a choice answer.
	Choice *string `json:"choice,omitempty"`
	// Score is the numeric answer, for a score answer.
	Score *float64 `json:"score,omitempty"`
	// Probabilities is the per-label distribution that ranks the labels. It is
	// what a caller reads instead of guessing from Confidence: the winning label
	// stays the same, but the margin between labels lives here.
	Probabilities map[string]float64 `json:"probabilities,omitempty"`
	// Confidence is the endpoint's own confidence in its answer. It is not the
	// winning probability, so the two are reported separately.
	Confidence *float64 `json:"confidence,omitempty"`
	// Legend labels the scores of a score answer.
	Legend map[string]string `json:"legend,omitempty"`
}

// ChosenLabel returns the choice label of one answer, if the answer is a choice.
func (a DecisionAnswer) ChosenLabel() (string, bool) {
	if a.Choice == nil || strings.TrimSpace(*a.Choice) == "" {
		return "", false
	}
	return strings.TrimSpace(*a.Choice), true
}

type DecideResponse struct {
	ID string `json:"id"`
	// RequestID is the same identifier under the name Nace uses for it.
	RequestID string                    `json:"request_id,omitempty"`
	Answers   map[string]DecisionAnswer `json:"answers"`
	Usage     struct {
		InputTokens  int `json:"input_tokens"`
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

type ModelListItem struct {
	ID            string `json:"id"`
	ContextLength *int   `json:"context_length"`
	ContextWindow *int   `json:"context_window"`
	MaxTokens     *int   `json:"max_tokens"`
	Object        string `json:"object"`
	OwnedBy       string `json:"owned_by"`
}

type ModelList struct {
	Object string          `json:"object"`
	Models []ModelListItem `json:"data"`
}

// URLSuffix represents the URL suffixes for different API endpoints
type URLSuffix struct {
	Chat        string `json:"chat"`
	AsyncChat   string `json:"async_chat"`
	AsyncResult string `json:"async_result"`
	Embedding   string `json:"embedding"`
	Rerank      string `json:"rerank"`
	TTS         string `json:"tts"`
	ASR         string `json:"asr"`
	OCR         string `json:"ocr"`
	// Decision is the TypeSafe System One path: a separate endpoint from chat
	// because it takes one request carrying many questions, not a message list.
	Decision      string `json:"decision"`
	DocumentParse string `json:"doc_parse"`
	Models        string `json:"models"`
	Balance       string `json:"balance"`
	Files         string `json:"files"`
	Status        string `json:"status"`
	Tasks         string `json:"tasks"`
	Task          string `json:"task"`
}

type ChatConfig struct {
	Stream           *bool
	Vision           *bool
	Thinking         *bool
	MaxTokens        *int
	Temperature      *float64
	TopP             *float64
	PresencePenalty  *float64
	FrequencyPenalty *float64
	DoSample         *bool
	Stop             *[]string
	ModelClass       *string
	Effort           *string
	Verbosity        *string
	// RequireThinkingOff distinguishes an explicit off request from the default
	// false Thinking value supplied when no preference was given.
	RequireThinkingOff bool `json:"-"`
	// JSONMode asks an OpenAI-compatible provider for a JSON object reply
	// (`response_format: {"type": "json_object"}`). Knowledge compilation sets
	// it so a prose reply does not fail JSON parsing. nil leaves the request
	// without response_format, as the provider default.
	JSONMode        *bool
	Tools           interface{}               `json:"tools,omitempty"`
	ToolChoice      *string                   `json:"tool_choice,omitempty"`
	ToolChoiceValue any                       `json:"-"`
	ToolCallsResult *[]map[string]interface{} `json:"-"`
	// UsageResult receives the token usage extracted from the final
	// streaming chunk when stream_options.include_usage is true.
	// The ChatStreamlyWithSender driver writes to this pointer (if
	// non-nil) after the stream completes; callers read it the same
	// way they read ToolCallsResult.
	UsageResult *TokenUsage `json:"-"`
}

type APIConfig struct {
	ApiKey  *string
	Region  *string
	BaseURL *string
}

type EmbedRequest struct {
	Texts  []string // for text
	Images [][]byte // for image
	Urls   []string // for image
	// Query selects the query-side encoding for providers that embed queries
	// and documents differently:
	// Cohere/Bedrock-Cohere input_type=search_query, Voyage input_type=query,
	// Jina task=retrieval.query, NVIDIA input_type=query, DashScope
	// text_type=query. Providers without an asymmetric mode ignore it.
	Query bool
}

type EmbeddingConfig struct {
	Dimension      int
	EncodingFormat string
}

type RerankRequest struct {
	Query         string  // for text question
	ImageQuery    []byte  // for image
	ImageQueryURL *string // for image

	Documents []string // for text candidates
	Images    [][]byte // for image candidates
	ImageURLs []string // for image candidates
}

type RerankConfig struct {
	TopN int
}

type ASRConfig struct {
	Params map[string]interface{} `json:"params"`
}

type TTSConfig struct {
	Format string                 `json:"format"`
	Params map[string]interface{} `json:"params"`
}

type OCRConfig struct {
	// Pages restricts OCR to these 1-indexed inclusive [from, to] ranges, the
	// parser setup's "pages" shape. Empty means the whole document. Drivers
	// whose backend cannot select pages ignore it.
	Pages [][]int
	// Timeout bounds the whole OCR call. Zero keeps the driver default.
	// Drivers without a configurable deadline ignore it.
	Timeout time.Duration
}

type ParseFileConfig struct {
	ParseMethod       string `json:"parse_method"`
	Backend           string `json:"backend"`
	ServerURL         string `json:"server_url"`
	CropMode          string `json:"crop_mode,omitempty"`
	NoRepeatNgramSize int    `json:"no_repeat_ngram_size,omitempty"`
	PageGuard         *bool  `json:"page_guard,omitempty"`
}

// usageTemplateResolver, when set, resolves the usage record a typed model
// forwards to its driver for one call: it clones the model info's
// construction-time template for nil-usage call sites, and tops up the
// model-group identity on caller-provided records. Enterprise editions
// install the resolver at startup; the community build leaves it nil.
var usageTemplateResolver func(info *ModelInfo, usage *common.ModelUsage) *common.ModelUsage

// usageFor resolves the usage record for one call and stamps the call start
// time on it. The community build forwards usage untouched.
//
// Every typed model entry point (chat, stream, embed, rerank) funnels through
// here exactly once, at the start of the call, so this is the one place that
// can guarantee a usage row carries the time the call was made even when the
// call site forgot to set StartAt (nil usage falling back to a template clone,
// or an explicit record built without a timestamp). A non-zero StartAt set by
// the caller is kept untouched.
func usageFor(info *ModelInfo, usage *common.ModelUsage) *common.ModelUsage {
	if usageTemplateResolver == nil {
		return usage
	}
	resolved := usageTemplateResolver(info, usage)
	if resolved != nil && resolved.StartAt.IsZero() {
		resolved.StartAt = time.Now()
	}
	return resolved
}

// EmbeddingModel wraps a ModelDriver with embedding-specific configuration
type EmbeddingModel struct {
	ModelDriver ModelDriver
	ModelName   *string
	APIConfig   *APIConfig
	// ModelID is the tenant-model ID of the concrete model (group member)
	// this wrapper invokes; the model-group failover flip retires exactly it.
	// Empty when the wrapper was not built from a tenant-model record.
	ModelID      string
	MaxTokens    int  // Max input tokens for the embedding model, used for text truncation
	MaxBatchSize *int // Max texts per driver request; Embed resolves nil from the provider capability
	info         *ModelInfo
}

// NewEmbeddingModel creates a new EmbeddingModel
func NewEmbeddingModel(driver ModelDriver, modelName *string, apiConfig *APIConfig, maxTokens int) *EmbeddingModel {
	return &EmbeddingModel{
		ModelDriver: driver,
		ModelName:   modelName,
		APIConfig:   apiConfig,
		MaxTokens:   maxTokens,
	}
}

// NewEmbeddingModelWithInfo creates an embedding model with resolved metadata.
// modelID is the tenant-model ID of the resolved target; the model-group
// failover flip retires exactly it.
func NewEmbeddingModelWithInfo(driver ModelDriver, modelName *string, apiConfig *APIConfig, maxTokens int, info *ModelInfo, modelID string) *EmbeddingModel {
	model := NewEmbeddingModel(driver, modelName, apiConfig, maxTokens)
	model.info = cloneModelInfo(info)
	model.ModelID = modelID
	if info != nil && info.Catalog != nil {
		model.MaxBatchSize = info.Catalog.MaxBatchSize
	}
	return model
}

// Info returns metadata for this selected embedding model.
func (m *EmbeddingModel) Info() *ModelInfo {
	if m == nil {
		return nil
	}
	return cloneModelInfo(m.info)
}

// ResolveBatchSize returns the safe maximum texts per driver request. The
// effective limit cannot exceed either the model's declared maximum or the
// provider/runtime batch capability; these values can differ (for example, a
// provider model config can declare max_batch_size=32 while its driver only
// accepts the default batch size of 16).
func (m *EmbeddingModel) ResolveBatchSize() int {
	var name string
	if m != nil && m.ModelName != nil {
		name = *m.ModelName
	}
	batchSize := GetEmbeddingBatchSize(name)
	if m != nil && m.MaxBatchSize != nil && *m.MaxBatchSize > 0 && *m.MaxBatchSize < batchSize {
		return *m.MaxBatchSize
	}
	return batchSize
}

// ResolveMaxTokens is ResolveBatchSize's counterpart for the input window: the
// model's own declaration wins, then the provider catalog's context_length, then
// 0, which tells the caller to apply its own default. Deliberately not 8192:
// the catalog has embedding models with 512-token windows, and overshooting a
// window is a rejected request while undershooting only truncates.
func (m *EmbeddingModel) ResolveMaxTokens() int {
	if m == nil {
		return 0
	}
	if m.MaxTokens > 0 {
		return m.MaxTokens
	}
	var name string
	if m.ModelName != nil {
		name = *m.ModelName
	}
	return GetEmbeddingMaxTokens(name)
}

// ResolveTokenizerID returns the tokenizer family declared for this model, or ""
// when the model's own tokenizer is unknown (the caller then counts with cl100k
// and a calibrated ratio).
func (m *EmbeddingModel) ResolveTokenizerID() string {
	if m == nil {
		return ""
	}
	var name string
	if m.ModelName != nil {
		name = *m.ModelName
	}
	return GetModelTokenizer(name)
}

// QuotaKey names the deployment this embedding model counts against: provider,
// endpoint, region, model name and an API-key prefix. The tokenizer belongs to the
// model, but what a provider accepts is per deployment - the same model behind two
// endpoints can have different windows - so everything that learns a real/own token
// ratio (the ingest embedder, the dataset-nav embedder, the knowledge-compiler
// embedder) has to key that ratio the same way; otherwise each path re-learns the
// same rejection and none of them tightens for the others.
func (m *EmbeddingModel) QuotaKey() string {
	if m == nil {
		return ""
	}
	return quotaKeyFor(providerNameOf(m.info), m.APIConfig, m.ModelName)
}

// providerNameOf is the provider a model was resolved from, or "" when it was built
// without catalog metadata (tests, direct construction).
func providerNameOf(info *ModelInfo) string {
	if info == nil {
		return ""
	}
	return info.ProviderName
}

// quotaKeyFor is the shared key used by every model that calibrates a real/own
// token ratio against a provider deployment: provider, resolved endpoint, region,
// model name and a short API-key digest. The tokenizer belongs to the model, but the
// accepted window belongs to the deployment, and the digest keeps two tenants of the
// same endpoint from sharing one learned ratio.
//
// providerName matters when BaseURL is empty: the driver then falls back to the
// endpoint its provider config supplies for that region, so provider + region is what
// identifies the deployment. Without it two providers that resolve to different
// default endpoints but agree on region, model and key would share one learned ratio,
// and the tighter window would over-truncate the other's requests.
func quotaKeyFor(providerName string, apiConfig *APIConfig, modelName *string) string {
	var baseURL, region, apiKey, name string
	if apiConfig != nil {
		if apiConfig.BaseURL != nil {
			baseURL = *apiConfig.BaseURL
		}
		if apiConfig.Region != nil {
			region = *apiConfig.Region
		}
		if apiConfig.ApiKey != nil {
			apiKey = *apiConfig.ApiKey
		}
	}
	if modelName != nil {
		name = *modelName
	}
	sum := sha256.Sum256([]byte(apiKey))
	return fmt.Sprintf("%s|%s|%s|%s|%x", providerName, baseURL, region, name, sum[:8])
}

// RerankModel wraps a ModelDriver with rerank-specific configuration
type RerankModel struct {
	ModelDriver ModelDriver
	ModelName   *string
	APIConfig   *APIConfig
	// ModelID is the tenant-model ID of the concrete model (group member)
	// this wrapper invokes; the model-group failover flip retires exactly it.
	// Empty when the wrapper was not built from a tenant-model record.
	ModelID   string
	MaxTokens int

	limiter    tokenizer.Limiter
	limiterErr error
	info       *ModelInfo
}

// NewRerankModel creates a new RerankModel
func NewRerankModel(driver ModelDriver, modelName *string, apiConfig *APIConfig, maxTokens int) *RerankModel {
	if maxTokens <= 0 {
		maxTokens = defaultMaxRerankTokens
	}
	model := &RerankModel{
		ModelDriver: driver,
		ModelName:   modelName,
		APIConfig:   apiConfig,
		MaxTokens:   maxTokens,
	}
	model.initLimiter()
	return model
}

// NewRerankModelWithInfo creates a rerank model with resolved metadata.
// modelID is the tenant-model ID of the resolved target; the model-group
// failover flip retires exactly it.
func NewRerankModelWithInfo(driver ModelDriver, modelName *string, apiConfig *APIConfig, maxTokens int, info *ModelInfo, modelID string) *RerankModel {
	model := NewRerankModel(driver, modelName, apiConfig, maxTokens)
	model.info = cloneModelInfo(info)
	model.ModelID = modelID
	// Rebuild the limiter now that the provider is known: it is part of the
	// calibration key (see quotaKeyFor), and it was built without it above.
	model.initLimiter()
	return model
}

// initLimiter binds the model's declared tokenizer and its deployment calibration
// key. Safe to call more than once; the constructors call it after the model's
// metadata is set so the key can include the provider.
func (r *RerankModel) initLimiter() {
	tokenizerID := ""
	if r.ModelName != nil {
		tokenizerID = GetModelTokenizer(*r.ModelName)
	}
	// The calibration key is the deployment, not the model: rerank and embedding
	// that share an endpoint still learn separate ratios, but every rerank caller
	// of one deployment keys the same ratio and tightens it together (see
	// RerankModel.Rerank, which records over-limit rejections against it).
	quotaKey := r.QuotaKey()
	r.limiter = tokenizer.LimiterFor(tokenizerID, quotaKey, tokenizer.DefaultCalibration())
	r.limiterErr = tokenizer.RefuseUnavailableCounter(tokenizerID, quotaKey)
}

// Info returns metadata for this selected rerank model.
func (r *RerankModel) Info() *ModelInfo {
	if r == nil {
		return nil
	}
	return cloneModelInfo(r.info)
}

// QuotaKey names the deployment this rerank model counts against, so its
// calibration is keyed the same way as an embedding model on the same endpoint.
func (r *RerankModel) QuotaKey() string {
	if r == nil {
		return ""
	}
	return quotaKeyFor(providerNameOf(r.info), r.APIConfig, r.ModelName)
}

// Rerank calculates similarity between query and texts. Rerank input is measured
// and truncated with the model's declared tokenizer, just like embedding input.
// An over-limit rejection is recovered like the embedding path: the documents are
// re-cut with a smaller budget and the calibration is told, as an attempt - if every
// budget is rejected the provider's error is still returned.
//
// The window bounds the query PLUS each document, not a single text, so only the
// documents can shrink - the query is fixed. RERANK_TOKEN_LIMIT_MODE decides
// whether that is wanted at all: "passthrough" sends the input untouched, and
// "raise_error" reports an oversized document instead of trimming it, so neither
// retries; only "truncate" (the default) shrinks-and-retries.
func (r *RerankModel) Rerank(ctx context.Context, request RerankRequest, rerankConfig *RerankConfig, modelUsage *common.ModelUsage) (*RerankResponse, error) {
	if r == nil || r.ModelDriver == nil {
		return nil, errors.New("rerank model: driver is nil")
	}
	if r.info != nil {
		ctx = WithModelInfo(ctx, r.info)
	}
	modelUsage = resolveModelUsage(ctx, modelUsage, r.ModelName, r.APIConfig, r.info, "rerank")
	modelUsage = usageFor(r.info, modelUsage)
	maxTokens := r.MaxTokens
	if maxTokens <= 0 {
		maxTokens = defaultMaxRerankTokens
	}
	mode := strings.ToLower(strings.TrimSpace(common.GetEnv(common.EnvRerankTokenLimitMode)))
	if mode == "" {
		mode = "truncate"
	}
	if mode != "truncate" && mode != "passthrough" && mode != "raise_error" {
		return nil, fmt.Errorf("%w: invalid %s %q; expected %q, %q, or %q", ErrRerankTokenLimitPolicy, common.EnvRerankTokenLimitMode, mode, "truncate", "passthrough", "raise_error")
	}
	// passthrough opted out of measuring the input; an empty document list has
	// nothing to cut. Neither needs the tokenizer counter, so the "declared
	// tokenizer asset is missing" refusal does not apply to them.
	if mode == "passthrough" || len(request.Documents) == 0 {
		return r.ModelDriver.Rerank(ctx, r.ModelName, request, r.APIConfig, rerankConfig, modelUsage)
	}
	// Both remaining modes count tokens, so an unavailable declared tokenizer is a
	// refusal rather than a silent fallback to the calibrated estimate.
	if r.limiterErr != nil {
		return nil, r.limiterErr
	}
	limiter := r.limiter
	counter := limiter.Counter()
	effectiveMaxTokens := limiter.Limit(maxTokens)

	queryTokens := counter.Count(request.Query)
	documentBudget := max(effectiveMaxTokens-queryTokens, 0)

	if mode == "raise_error" {
		for i, document := range request.Documents {
			inputTokens := queryTokens + counter.Count(document)
			if inputTokens > effectiveMaxTokens {
				return nil, fmt.Errorf("%w: rerank input at document index %d has %d tokens, exceeding the configured maximum of %d", ErrRerankTokenLimitPolicy, i, inputTokens, effectiveMaxTokens)
			}
		}
		return r.ModelDriver.Rerank(ctx, r.ModelName, request, r.APIConfig, rerankConfig, modelUsage)
	}

	// mode == "truncate": pre-cut each document to the window, then shrink and
	// retry if the provider still rejects an input as over its window. A provider
	// that rejects a window computed from its own declared limit is telling us the
	// declared limit was too optimistic (an estimate, or a smaller real window);
	// re-cutting keeps the call alive, and the observation tightens the next one.
	original := request.Documents
	cal, calKey := limiter.Calibration()
	var lastErr error
	for _, budget := range tokenizer.OverLimitLadder(documentBudget) {
		attempt := request
		attempt.Documents = make([]string, len(original))
		for i, document := range original {
			attempt.Documents[i] = counter.TrimToLimit(document, budget)
		}
		resp, err := r.ModelDriver.Rerank(ctx, r.ModelName, attempt, r.APIConfig, rerankConfig, modelUsage)
		if err == nil {
			return resp, nil
		}
		if !tokenizer.IsOverLimitError(err) {
			return nil, err
		}
		// The provider rejected the documents we actually sent, so the true ratio is
		// at least maxTokens / our count of that attempt's largest pair - not the
		// original's, which is longer and would understate the ratio.
		cal.ObserveOverLimit(calKey, queryTokens+tokenizer.OwnTokenMax(attempt.Documents, counter), maxTokens)
		lastErr = err
	}
	return nil, lastErr
}

// OCRModel wraps a ModelDriver with optical-character-recognition configuration.
type OCRModel struct {
	ModelDriver ModelDriver
	ModelName   *string
	APIConfig   *APIConfig
	// ModelID is the tenant-model ID of the concrete model (group member)
	// this wrapper invokes; the model-group failover flip retires exactly it.
	// Empty when the wrapper was not built from a tenant-model record.
	ModelID string
	info    *ModelInfo
}

// NewOCRModel creates an OCR model wrapper.
func NewOCRModel(driver ModelDriver, modelName *string, apiConfig *APIConfig) *OCRModel {
	return &OCRModel{ModelDriver: driver, ModelName: modelName, APIConfig: apiConfig}
}

// NewOCRModelWithInfo creates an OCR model with resolved metadata.
// modelID is the tenant-model ID of the resolved target; the model-group
// failover flip retires exactly it.
func NewOCRModelWithInfo(driver ModelDriver, modelName *string, apiConfig *APIConfig, info *ModelInfo, modelID string) *OCRModel {
	model := NewOCRModel(driver, modelName, apiConfig)
	model.info = cloneModelInfo(info)
	model.ModelID = modelID
	return model
}

// Info returns metadata for this selected OCR model.
func (m *OCRModel) Info() *ModelInfo {
	if m == nil {
		return nil
	}
	return cloneModelInfo(m.info)
}

// OCRFile extracts text from an image or document.
func (m *OCRModel) OCRFile(ctx context.Context, content []byte, url *string, config *OCRConfig, usage *common.ModelUsage) (*OCRFileResponse, error) {
	if m == nil || m.ModelDriver == nil {
		return nil, errors.New("OCR model: driver is nil")
	}
	return m.ModelDriver.OCRFile(ctx, m.ModelName, content, url, m.APIConfig, config, usage)
}

// ASRModel wraps a ModelDriver with speech-to-text configuration.
type ASRModel struct {
	ModelDriver ModelDriver
	ModelName   *string
	APIConfig   *APIConfig
	// ModelID is the tenant-model ID of the concrete model (group member)
	// this wrapper invokes; the model-group failover flip retires exactly it.
	// Empty when the wrapper was not built from a tenant-model record.
	ModelID string
	info    *ModelInfo
}

// NewASRModel creates a new ASRModel.
func NewASRModel(driver ModelDriver, modelName *string, apiConfig *APIConfig) *ASRModel {
	return &ASRModel{ModelDriver: driver, ModelName: modelName, APIConfig: apiConfig}
}

// NewASRModelWithInfo creates an ASR model with resolved metadata.
// modelID is the tenant-model ID of the resolved target; the model-group
// failover flip retires exactly it.
func NewASRModelWithInfo(driver ModelDriver, modelName *string, apiConfig *APIConfig, info *ModelInfo, modelID string) *ASRModel {
	model := NewASRModel(driver, modelName, apiConfig)
	model.info = cloneModelInfo(info)
	model.ModelID = modelID
	return model
}

// Info returns metadata for this selected ASR model.
func (m *ASRModel) Info() *ModelInfo {
	if m == nil {
		return nil
	}
	return cloneModelInfo(m.info)
}

// Transcribe converts audio to text.
func (m *ASRModel) Transcribe(ctx context.Context, audioFile *string, config *ASRConfig, usage *common.ModelUsage) (*ASRResponse, error) {
	return m.ModelDriver.TranscribeAudio(ctx, m.ModelName, audioFile, m.APIConfig, config, usage)
}

// TranscribeWithSender streams transcription results through sender.
func (m *ASRModel) TranscribeWithSender(ctx context.Context, audioFile *string, config *ASRConfig, usage *common.ModelUsage, sender func(*string, *string) error) error {
	return m.ModelDriver.TranscribeAudioWithSender(ctx, m.ModelName, audioFile, m.APIConfig, config, usage, sender)
}

// TTSModel wraps a ModelDriver with text-to-speech configuration.
type TTSModel struct {
	ModelDriver ModelDriver
	ModelName   *string
	APIConfig   *APIConfig
	// ModelID is the tenant-model ID of the concrete model (group member)
	// this wrapper invokes; the model-group failover flip retires exactly it.
	// Empty when the wrapper was not built from a tenant-model record.
	ModelID string
	info    *ModelInfo
}

// NewTTSModel creates a new TTSModel.
func NewTTSModel(driver ModelDriver, modelName *string, apiConfig *APIConfig) *TTSModel {
	return &TTSModel{ModelDriver: driver, ModelName: modelName, APIConfig: apiConfig}
}

// NewTTSModelWithInfo creates a TTS model with resolved metadata.
// modelID is the tenant-model ID of the resolved target; the model-group
// failover flip retires exactly it.
func NewTTSModelWithInfo(driver ModelDriver, modelName *string, apiConfig *APIConfig, info *ModelInfo, modelID string) *TTSModel {
	model := NewTTSModel(driver, modelName, apiConfig)
	model.info = cloneModelInfo(info)
	model.ModelID = modelID
	return model
}

// Info returns metadata for this selected TTS model.
func (m *TTSModel) Info() *ModelInfo {
	if m == nil {
		return nil
	}
	return cloneModelInfo(m.info)
}

// Speech converts text to audio.
func (m *TTSModel) Speech(ctx context.Context, audioContent *string, config *TTSConfig, usage *common.ModelUsage) (*TTSResponse, error) {
	return m.ModelDriver.AudioSpeech(ctx, m.ModelName, audioContent, m.APIConfig, config, usage)
}

// SpeechWithSender streams synthesized audio through sender.
func (m *TTSModel) SpeechWithSender(ctx context.Context, audioContent *string, config *TTSConfig, usage *common.ModelUsage, sender func(*string, *string) error) error {
	return m.ModelDriver.AudioSpeechWithSender(ctx, m.ModelName, audioContent, m.APIConfig, config, usage, sender)
}

// ToolConfig bundles tool-calling configuration for a ChatModel.
type ToolConfig struct {
	Tools           string          // JSON-encoded tools list
	MaxRounds       int             // max tool-calling rounds (default: 5)
	MaxRetries      int             // max retries on failure (default: 3)
	ToolCallSession ToolCallSession // session that executes tool calls
	// TerminalTools names tools whose successful result is already the final
	// answer. When a round executes one of them, the loop stops and returns
	// that result instead of feeding it back for another model round.
	// Empty disables the short-circuit (existing behaviour).
	TerminalTools map[string]struct{}
}

// ChatModel wraps a ModelDriver with chat-specific configuration
type ChatModel struct {
	ModelDriver ModelDriver
	ModelName   *string
	APIConfig   *APIConfig
	ToolConfig  *ToolConfig
	// ModelID is the tenant-model ID of the concrete model (group member)
	// this wrapper invokes; the model-group failover flip retires exactly it.
	// Empty when the wrapper was not built from a tenant-model record.
	ModelID string
	info    *ModelInfo
}

// NewChatModel creates a new ChatModel
func NewChatModel(driver ModelDriver, modelName *string, apiConfig *APIConfig) *ChatModel {
	return &ChatModel{
		ModelDriver: driver,
		ModelName:   modelName,
		APIConfig:   apiConfig,
	}
}

// NewChatModelWithInfo creates a chat model with resolved metadata.
// modelID is the tenant-model ID of the resolved target; the model-group
// failover flip retires exactly it.
func NewChatModelWithInfo(driver ModelDriver, modelName *string, apiConfig *APIConfig, info *ModelInfo, modelID string) *ChatModel {
	model := NewChatModel(driver, modelName, apiConfig)
	model.info = cloneModelInfo(info)
	model.ModelID = modelID
	return model
}

// Info returns metadata for this selected chat model.
func (m *ChatModel) Info() *ModelInfo {
	if m == nil {
		return nil
	}
	return cloneModelInfo(m.info)
}

// SetProductType sets the product classification type (e.g. "chat", "image2text").
func (m *ChatModel) SetProductType(productType string) {
	if m != nil && m.info != nil && productType != "" {
		m.info.ProductType = productType
	}
}

func containsModelType(types []string, target string) bool {
	return slices.ContainsFunc(types, func(t string) bool { return strings.EqualFold(t, target) })
}

// ProductModelType reports the product configuration type of this chat model (e.g. "image2text" vs "chat").
func (m *ChatModel) ProductModelType() string {
	if m != nil && m.info != nil {
		if m.info.ProductType != "" {
			return m.info.ProductType
		}
		if (containsModelType(m.info.ModelTypes, "image2text") || containsModelType(m.info.ModelTypes, "vision")) && !containsModelType(m.info.ModelTypes, "chat") {
			return "image2text"
		}
	}
	return "chat"
}

// ChatWithMessages sends a non-streaming chat request through the model wrapper.
func (m *ChatModel) ChatWithMessages(ctx context.Context, messages []Message, config *ChatConfig, usage *common.ModelUsage) (*ChatResponse, error) {
	if m == nil || m.ModelDriver == nil {
		return nil, errors.New("chat model: driver is nil")
	}
	config = m.withDefaults(config)
	if err := m.validateMaxOutput(config); err != nil {
		return nil, err
	}
	if m.info != nil {
		ctx = WithModelInfo(ctx, m.info)
	}
	usage = resolveModelUsage(ctx, usage, m.ModelName, m.APIConfig, m.info, m.ProductModelType())
	modelName := ""
	if m.ModelName != nil {
		modelName = *m.ModelName
	}
	return m.ModelDriver.ChatWithMessages(ctx, modelName, messages, m.APIConfig, config, usageFor(m.info, usage))
}

// ChatStreamlyWithSender streams chat deltas through sender.
func (m *ChatModel) ChatStreamlyWithSender(ctx context.Context, messages []Message, config *ChatConfig, usage *common.ModelUsage, sender func(*string, *string) error) error {
	if m == nil || m.ModelDriver == nil {
		return errors.New("chat model: driver is nil")
	}
	config = m.withDefaults(config)
	if err := m.validateMaxOutput(config); err != nil {
		return err
	}
	if m.info != nil {
		ctx = WithModelInfo(ctx, m.info)
	}
	usage = resolveModelUsage(ctx, usage, m.ModelName, m.APIConfig, m.info, m.ProductModelType())
	modelName := ""
	if m.ModelName != nil {
		modelName = *m.ModelName
	}
	return m.ModelDriver.ChatStreamlyWithSender(ctx, modelName, messages, m.APIConfig, config, usageFor(m.info, usage), sender)
}

func (m *ChatModel) withDefaults(config *ChatConfig) *ChatConfig {
	if config == nil {
		config = &ChatConfig{}
	}
	if config.Thinking == nil {
		config.Thinking = new(false)
	}
	if m.info == nil {
		return config
	}
	if config.ModelClass == nil && m.info.ModelClass != "" {
		modelClass := m.info.ModelClass
		config.ModelClass = &modelClass
	}
	return config
}

func (m *ChatModel) validateMaxOutput(config *ChatConfig) error {
	if m == nil || m.info == nil || m.info.MaxOutput <= 0 || config == nil || config.MaxTokens == nil {
		return nil
	}
	if *config.MaxTokens > m.info.MaxOutput {
		return fmt.Errorf("chat max_tokens %d exceeds model max_output %d", *config.MaxTokens, m.info.MaxOutput)
	}
	return nil
}

// BindTools registers tools for the ChatModel to call.
func (cm *ChatModel) BindTools(session ToolCallSession, tools interface{}) {
	// Serialize tools to JSON if it's a list/map.
	toolsJSON := ""
	switch v := tools.(type) {
	case string:
		toolsJSON = v
	case []byte:
		toolsJSON = string(v)
	default:
		if b, err := json.Marshal(tools); err == nil {
			toolsJSON = string(b)
		}
	}
	cm.ToolConfig = &ToolConfig{
		Tools:           toolsJSON,
		MaxRounds:       defaultMaxRounds,
		MaxRetries:      defaultMaxRetries,
		ToolCallSession: session,
	}
}

// SetTerminalTools marks the named tools as terminal: once one executes
// successfully, the tool loop stops and returns its result as the final answer
// rather than re-invoking the model. Call after BindTools.
func (cm *ChatModel) SetTerminalTools(names ...string) {
	if cm.ToolConfig == nil {
		return
	}
	term := make(map[string]struct{}, len(names))
	for _, n := range names {
		term[n] = struct{}{}
	}
	cm.ToolConfig.TerminalTools = term
}

// ModelInfo describes the selected model without exposing its driver
// credentials. ContextLength is the input/context window; MaxOutput is the
// provider's maximum generated-token budget.
type ModelInfo struct {
	ID           string
	Name         string
	ProviderName string
	InstanceID   string
	InstanceName string
	// GroupID and GroupName carry the model group a gp-<group_id> reference
	// resolved through. They stay empty for references that point at a single
	// model, so usage records tell group-mediated calls from direct ones.
	GroupID string
	// UsageTemplate carries the construction-time usage identity (tenant, user,
	// provider, instance, model, group) installed by the model factory; the
	// typed models clone it whenever a call site passes nil usage. Enterprise
	// editions only; the community build never installs one.
	UsageTemplate *common.ModelUsage `json:"-"`
	GroupName     string
	ModelTypes    []string
	ProductType   string
	ContextLength int
	MaxOutput     int
	SupportsTools bool
	ModelClass    string
	Thinking      *ModelThinking
	Catalog       *Model
	TenantID      string
	UserID        string
	IsSavedConfig bool
}

func cloneModelInfo(info *ModelInfo) *ModelInfo {
	if info == nil {
		return nil
	}
	copy := *info
	copy.ModelTypes = append([]string(nil), info.ModelTypes...)
	if info.Thinking != nil {
		thinking := *info.Thinking
		copy.Thinking = &thinking
	}
	if info.Catalog != nil {
		catalog := *info.Catalog
		catalog.ModelTypes = append([]string(nil), info.Catalog.ModelTypes...)
		catalog.Dimensions = append([]int(nil), info.Catalog.Dimensions...)
		catalog.Alias = append([]string(nil), info.Catalog.Alias...)
		copy.Catalog = &catalog
	}
	return &copy
}

type modelInfoContextKey struct{}

// WithModelInfo returns a copy of parent carrying info. When info is nil, it
// clears any ModelInfo previously bound to the context.
func WithModelInfo(parent context.Context, info *ModelInfo) context.Context {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithValue(parent, modelInfoContextKey{}, info)
}

// ModelInfoFromContext extracts the ModelInfo stored in ctx, if any.
func ModelInfoFromContext(ctx context.Context) *ModelInfo {
	if ctx == nil {
		return nil
	}
	if info, ok := ctx.Value(modelInfoContextKey{}).(*ModelInfo); ok {
		return info
	}
	return nil
}

// resolveModelUsage ensures a non-nil ModelUsage populated with context identity
// and model metadata. Missing attributes (TenantID, UserID, ModelName, ProviderName,
// InstanceID, APIKey, StartAt, Type) are resolved from ctx, info and config.
func resolveModelUsage(ctx context.Context, usage *common.ModelUsage, modelName *string, apiConfig *APIConfig, info *ModelInfo, modelType string) *common.ModelUsage {
	if usage == nil {
		usage = &common.ModelUsage{}
	}
	if info == nil {
		if ctxInfo := ModelInfoFromContext(ctx); ctxInfo != nil {
			// Do not adopt context info if the current call uses explicit credentials
			// or if model names mismatch.
			hasExplicitKey := apiConfig != nil && apiConfig.ApiKey != nil && strings.TrimSpace(*apiConfig.ApiKey) != ""
			modelMismatch := modelName != nil && *modelName != "" && ctxInfo.Name != "" && !strings.EqualFold(*modelName, ctxInfo.Name)
			if !hasExplicitKey && !modelMismatch {
				info = ctxInfo
			}
		}
	}
	if usage.Type == "" {
		if info != nil && info.ProductType != "" {
			usage.Type = info.ProductType
		} else if info != nil && (containsModelType(info.ModelTypes, "vlm") || containsModelType(info.ModelTypes, "image2text") || containsModelType(info.ModelTypes, "vision")) && !containsModelType(info.ModelTypes, "chat") {
			usage.Type = "image2text"
		} else {
			usage.Type = modelType
		}
	}
	if usage.StartAt.IsZero() {
		usage.StartAt = time.Now()
	}
	// Model configuration and credentials owner takes precedence for billing attribution.
	// For saved configurations, TenantID must come from the saved provider configuration.
	// Do not silently fall back to caller context when saved configuration attribution is missing.
	isSavedConfig := usage.IsSavedConfig || (info != nil && (info.IsSavedConfig || info.InstanceID != "" || info.ID != "")) || (usage.InstanceID != "")
	usage.IsSavedConfig = isSavedConfig
	if isSavedConfig {
		if info != nil {
			usage.TenantID = info.TenantID
		} else {
			usage.TenantID = ""
		}
	} else if usage.TenantID == "" {
		usage.TenantID = permission.TenantIDFromContext(ctx)
	}
	if usage.UserID == "" {
		usage.UserID = permission.UserIDFromContext(ctx)
	}
	if usage.ModelName == "" {
		if modelName != nil && *modelName != "" {
			usage.ModelName = *modelName
		} else if info != nil && info.Name != "" {
			usage.ModelName = info.Name
		}
	}
	if info != nil {
		if usage.ProviderName == "" || info.ProviderName != "" {
			usage.ProviderName = info.ProviderName
		}
		if usage.InstanceID == "" || info.InstanceID != "" {
			usage.InstanceID = info.InstanceID
		}
	}
	if usage.APIKey == "" && apiConfig != nil && apiConfig.ApiKey != nil {
		usage.APIKey = *apiConfig.ApiKey
	}
	return usage
}
