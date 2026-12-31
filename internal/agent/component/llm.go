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

// Package component — LLM (T1).
//
// One-shot LLM call. Reads system_prompt + user_prompt, dispatches to a
// chat model, and returns the assistant's content. Streaming variant
// forwards incremental chunks via Stream.
//
// Model invocation is abstracted behind a small ChatInvoker interface so
// tests can inject a stub without touching the network. The default
// ChatInvoker is built around models.NewEinoChatModel so production paths
// flow through the eino bridge.
package component

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"
	einojsonschema "github.com/eino-contrib/jsonschema"
	"gorm.io/gorm"

	"ragflow/internal/agent/chat"
	"ragflow/internal/agent/component/prompts"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/entity/models"
	"ragflow/internal/utility/modelcontext"

	"go.uber.org/zap"
)

// LLMComponent is a one-shot chat call.
type LLMComponent struct {
	param LLMParam
}

// LLMParam captures the (resolved) DSL parameters for an LLM node.
type LLMParam struct {
	ModelID                  string
	SystemPrompt             string
	UserPrompt               string
	Temperature              *float64
	TopP                     *float64
	VisualFiles              []string       // extracted data:image URIs from inputs["visual_files"]
	Cite                     bool           // when true, citation-instruction prompt is appended to system message
	MessageHistoryWindowSize int            // when >0, the last N turns from state.History are prepended as prior messages
	ChatTemplateKwargs       map[string]any // optional provider-specific kwargs (e.g. response_format, seed)
	MaxTokens                *int
	JSONOutput               bool
	OutputStructure          map[string]any // when set, LLM is asked for JSON matching this schema (best-effort keys); outputs["structured"] populated

	// PresencePenalty (range -2.0 to 2.0): positive values penalize new tokens
	// based on whether they appear in the text so far, increasing the model's
	// likelihood to talk about new topics.
	PresencePenalty *float64

	// FrequencyPenalty (range -2.0 to 2.0): positive values penalize new
	// tokens based on their existing frequency in the text so far, decreasing
	// the model's likelihood to repeat the same line verbatim.
	FrequencyPenalty *float64

	// RepetitionPenalty (greater than 0, 1.0 is neutral) is an opt-in
	// multiplier for providers such as vLLM. It is sent only while
	// RepetitionPenaltyEnabled is set (see activeRepetitionPenalty).
	RepetitionPenalty *float64

	// TemperatureDisabled, TopPDisabled, MaxTokensDisabled,
	// PresencePenaltyDisabled and FrequencyPenaltyDisabled record a DSL
	// *Enabled switch set to false, so runtime inputs that carry the value
	// without its switch do not bring it back (see gateSampler).
	TemperatureDisabled      bool
	TopPDisabled             bool
	MaxTokensDisabled        bool
	PresencePenaltyDisabled  bool
	FrequencyPenaltyDisabled bool
	RepetitionPenaltyEnabled bool

	// Driver is the configured provider driver to use (e.g. "openai"). When
	// empty, the default ChatInvoker derives it from ModelID or uses the explicit
	// test/development-only dummy driver.
	Driver string

	// APIKey overrides the default empty key. Tests may set this; prod
	// reads it from env / secret store at higher layers.
	APIKey string

	// BaseURL overrides the driver default endpoint (e.g. to point the
	// "openai" driver at a third-party gateway). Empty defers to the
	// driver's built-in default URL.
	BaseURL string

	// MaxRetries caps the retry loop in retryInvoker. Zero = default
	// (3). Negative = disable retries entirely (single attempt). The
	// retry loop honours ctx.Done() so a request cancel aborts on
	// the next backoff sleep.
	MaxRetries int

	// DelayAfterError is the initial backoff between retry attempts.
	// Doubles on each retry, capped at 1 minute. Zero = default
	// (2 seconds).
	DelayAfterError time.Duration

	// Thinking enables reasoning only when explicitly set to "enabled".
	Thinking string

	// memberModelID is the tenant-model ID resolution picked for this
	// invocation (gp- group member); the failover flip retires exactly it.
	memberModelID string
}

// LLMInput is the resolved input map the factory / Invoke expects.
type LLMInput struct {
	ModelID                  string
	SystemPrompt             string
	UserPrompt               string
	Temperature              *float64
	TopP                     *float64
	Cite                     bool
	MessageHistoryWindowSize int
	ChatTemplateKwargs       map[string]any
	MaxTokens                *int
	JSONOutput               bool
	OutputStructure          map[string]any
	Driver                   string
	APIKey                   string
	Thinking                 string // "enabled" | "disabled"
}

// LLMOutput mirrors the outputs map:
//
//	"content" string, "model" string, "stopped" bool, "tokens" int
//
// JSONOutput=true additionally populates "json" (map[string]any) when the
// content parses as a JSON object.
type LLMOutput struct {
	Content string
	Model   string
	Stopped bool
	Tokens  int
}

// ChatInvoker is an alias for the shared chat.Invoker seam. The production
// eino-based implementation lives in this file; the package-level singleton is
// owned by internal/agent/chat so agent tools and the harness can also call the
// LLM without an import cycle.
type ChatInvoker = chat.Invoker

// ChatInvokeRequest is an alias for chat.Request.
type ChatInvokeRequest = chat.Request

// ChatInvokeResponse is an alias for chat.Response.
type ChatInvokeResponse = chat.Response

// SetDefaultChatInvoker delegates to the shared chat package singleton (test
// helper). Pass nil to restore the "not configured" state. The production
// einoChatInvoker is registered at boot in cmd/ragflow_server.go.
func SetDefaultChatInvoker(inv ChatInvoker) {
	if inv == nil {
		chat.SetDefaultInvoker(nil)
		return
	}
	chat.SetDefaultInvoker(inv)
}

// GetDefaultChatInvokerForTest exposes the current shared chat invoker so
// cross-package tests can swap it and restore it safely.
func GetDefaultChatInvokerForTest() ChatInvoker {
	return chat.GetDefaultInvoker()
}

// getDefaultChatInvoker returns the shared chat invoker, falling back to the
// production eino invoker when none has been installed.
func getDefaultChatInvoker() ChatInvoker {
	if inv := chat.GetDefaultInvoker(); inv != nil {
		return inv
	}
	return &einoChatInvoker{}
}

// InstallDefaultChatInvoker registers the production eino-based invoker as the
// shared chat default. Called at server bootstrap so harness/agentic-search LLM
// calls work in production; without it, chat.GetDefaultInvoker() stays nil and
// harness falls back gracefully.
func InstallDefaultChatInvoker() {
	chat.SetDefaultInvoker(&einoChatInvoker{})
}

// einoChatInvoker is the production ChatInvoker — it constructs a fresh
// models.EinoChatModel per call from the request and dispatches. It is NOT
// registered as the shared chat default at init (so chat.GetDefaultInvoker()
// stays nil until bootstrap); cmd registers it via SetDefaultChatInvoker.
type einoChatInvoker struct{}

// Invoke satisfies ChatInvoker.
func (e *einoChatInvoker) Invoke(ctx context.Context, db *gorm.DB, req ChatInvokeRequest) (*ChatInvokeResponse, error) {
	if req.ModelName == "" {
		return nil, fmt.Errorf("component: LLM: model_id is required")
	}
	driver := req.Driver
	modelName := req.ModelName
	if driver == "" && modelName != "" {
		if bareModelName, providerName, ok := splitCompositeLLMID(modelName); ok {
			driver = providerName
			modelName = bareModelName
		}
	}
	if driver == "" {
		driver = "dummy"
	}
	d, err := newChatModelDriver(driver, req.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("component: LLM: resolve driver %q: %w", driver, err)
	}
	apiKey := req.APIKey
	cfg := &models.APIConfig{ApiKey: &apiKey}
	cm := models.NewChatModel(d, &modelName, cfg)
	wrapper, err := buildChatWrapper(cm, req)
	if err != nil {
		return nil, err
	}
	out, err := wrapper.Generate(ctx, toEinoMessages(req.Messages), models.WithModelCallTask(models.ModelCallTaskAgentWorkflow))
	if err != nil {
		return nil, err
	}
	return chatInvokeResponse(modelName, out), nil
}

// usageFromMessage copies the call's own token split - which the model attaches to the
// message it returns (ResponseMeta.Usage) - into the chat.Response Usage. The split
// travels with the call instead of being read back off the shared ChatModel, where a
// concurrent call could have replaced it before the read.
func usageFromMessage(msg *schema.Message) *chat.Usage {
	if msg == nil || msg.ResponseMeta == nil {
		return nil
	}
	return usageFromEinoUsage(msg.ResponseMeta.Usage)
}

// usageFromEinoUsage converts eino's own usage metadata into the chat.Response Usage.
// A nil usage yields a nil Response.Usage, which is the honest answer for a call whose
// provider reported none - better than a value left behind by another call.
func usageFromEinoUsage(u *schema.TokenUsage) *chat.Usage {
	if u == nil {
		return nil
	}
	return &chat.Usage{
		PromptTokens:     u.PromptTokens,
		CompletionTokens: u.CompletionTokens,
		TotalTokens:      u.TotalTokens,
	}
}

// toolOptions converts the seam-level chat.Tool declarations into eino tool
// infos and a tool_choice string the provider understands. It returns
// (nil, "") when no tools were requested, so the invoke falls back to plain
// completion and the harness can still parse tool calls from a fenced block.
func toolOptions(tools []chat.Tool, choice chat.ToolChoice) ([]*schema.ToolInfo, string) {
	if len(tools) == 0 {
		return nil, ""
	}
	infos := make([]*schema.ToolInfo, 0, len(tools))
	for _, t := range tools {
		name, desc := t.Function.Name, t.Function.Description
		if name == "" {
			continue
		}
		infos = append(infos, &schema.ToolInfo{
			Name:        name,
			Desc:        desc,
			ParamsOneOf: paramsFromMap(t.Function.Parameters),
		})
	}
	if len(infos) == 0 {
		return nil, ""
	}
	resolved := "auto"
	switch choice {
	case chat.ToolChoiceNone:
		resolved = "none"
	case chat.ToolChoiceRequired:
		resolved = "required"
	case chat.ToolChoiceAuto:
		resolved = "auto"
	case "":
		resolved = "auto"
	}
	return infos, resolved
}

// paramsFromMap builds an eino ParamsOneOf from a raw JSON-schema dict. The
// harness ToolSpec carries the schema as map[string]any, so we round-trip it
// through JSON into a jsonschema.Schema. A malformed schema yields a permissive
// (empty) ParamsOneOf rather than failing the whole call.
func paramsFromMap(raw map[string]any) *schema.ParamsOneOf {
	if len(raw) == 0 {
		return &schema.ParamsOneOf{}
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return &schema.ParamsOneOf{}
	}
	var js einojsonschema.Schema
	if err := json.Unmarshal(b, &js); err != nil {
		return &schema.ParamsOneOf{}
	}
	return schema.NewParamsOneOfByJSONSchema(&js)
}

// nativeToolCalls converts eino tool calls into the seam's chat.ToolCall values,
// parsing each call's JSON arguments into a map for direct dispatch. A malformed
// argument string is left as an empty map rather than dropping the call, so the
// harness can surface the parse failure through its normal error path.
func nativeToolCalls(calls []schema.ToolCall) []chat.ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]chat.ToolCall, 0, len(calls))
	for _, c := range calls {
		args := map[string]any{}
		if c.Function.Arguments != "" {
			_ = json.Unmarshal([]byte(c.Function.Arguments), &args)
		}
		out = append(out, chat.ToolCall{
			ID:        c.ID,
			Name:      c.Function.Name,
			Arguments: args,
		})
	}
	return out
}

// Stream satisfies chat.StreamingInvoker: it emits the reply as it arrives
// while still returning the assembled result, so a caller can push deltas to the
// user without waiting for the full answer.
func (e *einoChatInvoker) Stream(ctx context.Context, _ *gorm.DB, req ChatInvokeRequest, onDelta func(delta string, isThink bool) error) (*ChatInvokeResponse, error) {
	modelName := req.ModelName
	if modelName == "" {
		return nil, fmt.Errorf("component: LLM: model_id is required")
	}
	driver, bareModel := req.Driver, modelName
	if driver == "" && bareModel != "" {
		if name, provider, ok := splitCompositeLLMID(bareModel); ok {
			driver, bareModel = provider, name
		}
	}
	if driver == "" {
		driver = "dummy"
	}
	d, err := newChatModelDriver(driver, req.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("component: LLM: resolve driver %q: %w", driver, err)
	}
	apiKey := req.APIKey
	cm := models.NewChatModel(d, &bareModel, &models.APIConfig{ApiKey: &apiKey})
	chatCfg := chatConfigForRequest(req)

	wrapper := models.NewEinoChatModel(cm, chatCfg).WithDefaultCallTask(models.ModelCallTaskAgentWorkflow)
	if infos, choice := toolOptions(req.Tools, req.ToolChoice); len(infos) > 0 {
		withTools, err := wrapper.WithTools(infos)
		if err != nil {
			return nil, err
		}
		wrapper = withTools.(*models.EinoChatModel).WithToolChoice(choice)
	}
	return streamEinoChat(ctx, wrapper, toEinoMessages(req.Messages), cm, bareModel, onDelta)
}

// streamEinoChat drains a streaming eino chat call and assembles the reply the
// one-shot path would have returned, forwarding every piece to onDelta as it
// arrives (reasoning pieces are flagged isThink so the caller never renders them
// as answer text). Both chat invokers share it, so streaming and one-shot calls
// cannot drift apart.
//
// Streaming native tool calls arrive as incremental deltas, each carrying an
// Index (parallel calls) and a slice of Function.Arguments. Merge them by
// index: the first delta seeds the entry, and later deltas append to the
// arguments string. The full list is committed once the stream ends.
func streamEinoChat(ctx context.Context, wrapper *models.EinoChatModel, msgs []*schema.Message, cm *models.ChatModel, modelName string, onDelta func(delta string, isThink bool) error) (*ChatInvokeResponse, error) {
	sr, err := wrapper.Stream(ctx, msgs, models.WithModelCallTask(models.ModelCallTaskAgentWorkflow))
	if err != nil {
		return nil, err
	}
	defer sr.Close()

	var content, reasoning strings.Builder
	pendingCalls := map[int]*schema.ToolCall{}
	// A streamed call reports its usage on the last message that carries it
	// (stream_options.include_usage), so keep the newest one and read it out below.
	// It is this call's own split: the model no longer parks it on a field shared by
	// every call on the ChatModel.
	var streamUsage *schema.TokenUsage
	for {
		chunk, recvErr := sr.Recv()
		if recvErr == io.EOF {
			break
		}
		if recvErr != nil {
			return nil, recvErr
		}
		if chunk == nil {
			continue
		}
		if chunk.ResponseMeta != nil && chunk.ResponseMeta.Usage != nil {
			streamUsage = chunk.ResponseMeta.Usage
		}
		// Streaming tool-call deltas are merged before any content handling so a
		// chunk that carries both is processed exactly once.
		for _, tc := range chunk.ToolCalls {
			idx := -1
			if tc.Index != nil {
				idx = *tc.Index
			}
			existing, ok := pendingCalls[idx]
			if !ok {
				cp := tc
				if cp.Function.Arguments == "" {
					cp.Function.Arguments = ""
				}
				pendingCalls[idx] = &cp
				continue
			}
			existing.Function.Arguments += tc.Function.Arguments
			if existing.ID == "" && tc.ID != "" {
				existing.ID = tc.ID
			}
			if existing.Function.Name == "" && tc.Function.Name != "" {
				existing.Function.Name = tc.Function.Name
			}
		}
		// Reasoning is streamed first and flagged, so the caller can render it
		// separately instead of showing it as part of the answer.
		if chunk.ReasoningContent != "" {
			reasoning.WriteString(chunk.ReasoningContent)
			if onDelta != nil {
				if err := onDelta(chunk.ReasoningContent, true); err != nil {
					return nil, err
				}
			}
		}
		if chunk.Content != "" {
			content.WriteString(chunk.Content)
			if onDelta != nil {
				if err := onDelta(chunk.Content, false); err != nil {
					return nil, err
				}
			}
		}
	}
	resp := &ChatInvokeResponse{
		Content:  content.String(),
		Thinking: reasoning.String(),
		Model:    modelName,
		Stopped:  true,
		Usage:    usageFromEinoUsage(streamUsage),
	}
	if len(pendingCalls) > 0 {
		// Preserve provider-given index order rather than relying on map iteration.
		idxs := make([]int, 0, len(pendingCalls))
		for k := range pendingCalls {
			idxs = append(idxs, k)
		}
		sort.Ints(idxs)
		merged := make([]schema.ToolCall, 0, len(pendingCalls))
		for _, k := range idxs {
			merged = append(merged, *pendingCalls[k])
		}
		if calls := nativeToolCalls(merged); len(calls) > 0 {
			resp.ToolCalls = calls
		}
	}
	return resp, nil
}

// resolvedModelInvoker pins agent calls to one factory-created tenant model.
// Unlike einoChatInvoker it never consults a process-global default or parses a
// composite model reference.
type resolvedModelInvoker struct {
	model *models.ChatModel
}

// NewResolvedInvoker builds a ChatInvoker around a typed, resolved chat model.
func NewResolvedInvoker(model *models.ChatModel) ChatInvoker {
	if model == nil {
		return nil
	}
	return &resolvedModelInvoker{model: model}
}

// resolvedChatWrapper builds the eino wrapper for the pinned model, applying the
// request's sampling config, thinking switch and tool binding. Invoke and Stream
// share it so both send an identical request; only the transport differs.
func (c *resolvedModelInvoker) resolvedChatWrapper(modelName string, req ChatInvokeRequest) (*models.EinoChatModel, *models.ChatModel, error) {
	cm := c.model
	if cm.ModelName == nil || *cm.ModelName != modelName {
		cm = models.NewChatModelWithInfo(cm.ModelDriver, &modelName, cm.APIConfig, cm.Info(), cm.ModelID)
	}
	wrapper, err := buildChatWrapper(cm, req)
	if err != nil {
		return nil, nil, err
	}
	return wrapper, cm, nil
}

func buildChatWrapper(model *models.ChatModel, req ChatInvokeRequest) (*models.EinoChatModel, error) {
	wrapper := models.NewEinoChatModel(model, chatConfigForRequest(req)).WithDefaultCallTask(models.ModelCallTaskAgentWorkflow)
	toolInfos, choice := toolOptions(req.Tools, req.ToolChoice)
	if len(toolInfos) == 0 {
		return wrapper, nil
	}
	withTools, err := wrapper.WithTools(toolInfos)
	if err != nil {
		return nil, err
	}
	return withTools.(*models.EinoChatModel).WithToolChoice(choice), nil
}

func chatInvokeResponse(modelName string, message *schema.Message) *ChatInvokeResponse {
	response := &ChatInvokeResponse{
		Content:  message.Content,
		Thinking: message.ReasoningContent,
		Model:    modelName,
		Stopped:  true,
		Usage:    usageFromMessage(message),
	}
	if calls := nativeToolCalls(message.ToolCalls); len(calls) > 0 {
		response.ToolCalls = calls
	}
	return response
}

// modelFor returns the model to call: the request's override when set, else the
// model this invoker was pinned to.
func (c *resolvedModelInvoker) modelFor(req ChatInvokeRequest) string {
	if req.ModelName != "" {
		return req.ModelName
	}
	if info := c.model.Info(); info != nil {
		return info.Name
	}
	if c.model.ModelName != nil {
		return *c.model.ModelName
	}
	return ""
}

// Invoke satisfies ChatInvoker.
func (c *resolvedModelInvoker) Invoke(ctx context.Context, db *gorm.DB, req ChatInvokeRequest) (*ChatInvokeResponse, error) {
	modelName := c.modelFor(req)
	wrapper, _, err := c.resolvedChatWrapper(modelName, req)
	if err != nil {
		return nil, err
	}
	out, err := wrapper.Generate(ctx, toEinoMessages(req.Messages), models.WithModelCallTask(models.ModelCallTaskAgentWorkflow))
	if err != nil {
		return nil, err
	}
	return chatInvokeResponse(modelName, out), nil
}

// Stream satisfies chat.StreamingInvoker, the seam
// harness.InvokerSessionModel.StreamComplete asserts when it composes the final
// answer (harness/action_session.go:1504). Without it every agentic answer fell
// back to the one-shot call above and reached the client in a single piece,
// logging "chat invoker … does not support streaming" per request. Mirrors
// Python, where LLMBundle.async_chat_streamly feeds tools.answer_sink while the
// model is still writing.
func (c *resolvedModelInvoker) Stream(ctx context.Context, _ *gorm.DB, req ChatInvokeRequest, onDelta func(delta string, isThink bool) error) (*ChatInvokeResponse, error) {
	modelName := c.modelFor(req)
	wrapper, cm, err := c.resolvedChatWrapper(modelName, req)
	if err != nil {
		return nil, err
	}
	return streamEinoChat(ctx, wrapper, toEinoMessages(req.Messages), cm, modelName, onDelta)
}

// The harness asserts chat.StreamingInvoker on the invoker it is handed
// (action_session.go:1504), so a missing Stream silently downgrades the final
// answer to a non-streaming call. Fail at build time instead.
var _ chat.StreamingInvoker = (*resolvedModelInvoker)(nil)

// toEinoMessages converts the LLM component's Message slice to eino's.
//
// Copies Role, Content, AND UserInputMultiContent (multi-modal parts),
// including a deep copy of the *string URL pointers in each image part
// so that callers may mutate the returned messages without affecting
// the source. Without the multi-content copy and pointer deep-copy,
// vision inputs would be silently dropped or shared with the caller.
func toEinoMessages(msgs []schema.Message) []*schema.Message {
	if len(msgs) == 0 {
		return nil
	}
	out := make([]*schema.Message, 0, len(msgs))
	for i := range msgs {
		m := msgs[i]
		role := m.Role
		if role == "" {
			role = schema.User
		}
		cloned := slices.Clone(m.UserInputMultiContent)
		for j, p := range cloned {
			if p.Image != nil {
				imgCopy := *p.Image
				if p.Image.URL != nil {
					u := *p.Image.URL
					imgCopy.URL = &u
				}
				cloned[j].Image = &imgCopy
			}
		}
		out = append(out, &schema.Message{
			Role:                  role,
			Content:               m.Content,
			Name:                  m.Name,
			UserInputMultiContent: cloned,
			ReasoningContent:      m.ReasoningContent,
			ToolCalls:             m.ToolCalls,
			ToolCallID:            m.ToolCallID,
			ToolName:              m.ToolName,
		})
	}
	return out
}

// newChatModelDriver returns the provider-configured driver used by regular
// chat. Provider-specific endpoint suffixes remain owned by conf/models/*.json;
// a tenant base_url override replaces only the endpoint root.
func newChatModelDriver(driver, override string) (models.ModelDriver, error) {
	return models.GetPreconfiguredDriver(driver, override)
}

// NewLLMComponent builds an LLMComponent from raw params.
func NewLLMComponent(p LLMParam) *LLMComponent {
	return &LLMComponent{param: p}
}

// Name returns the registered component name.
func (c *LLMComponent) Name() string { return "LLM" }

const defaultLLMDeferredTimeout = 10 * time.Minute

func (c *LLMComponent) hasStructuredOutput(inputs map[string]any) bool {
	if c.param.JSONOutput || len(c.param.OutputStructure) > 0 {
		return true
	}
	if v, ok := inputs["json_output"]; ok {
		if b, ok := v.(bool); ok && b {
			return true
		}
	}
	if v, ok := inputs["output_structure"]; ok && v != nil {
		return true
	}
	return false
}

// Invoke runs the LLM component. When the component directly precedes a
// terminal Message node in the canvas, it returns a lazy DeferredStream closure
// so that Message can stream deltas in real-time. Otherwise, it executes eagerly.
func (c *LLMComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	if runtime.ComponentExecutionOptionsFromContext(ctx).DeferLLMToMessage && !c.hasStructuredOutput(inputs) {
		timeout := defaultLLMDeferredTimeout
		if deadline, ok := ctx.Deadline(); ok {
			if remaining := time.Until(deadline); remaining > 0 {
				timeout = remaining
			}
		}
		var once sync.Once
		var resp map[string]any
		var err error
		deferred := &runtime.DeferredStream{
			Open: func(openCtx context.Context, sink runtime.AgentDeltaSink) (map[string]any, error) {
				once.Do(func() {
					agentCtx, cancel := context.WithTimeout(openCtx, timeout)
					defer cancel()
					resp, err = c.invokeStreamNow(runtime.WithAgentDeltaSink(agentCtx, sink), db, inputs, sink)
				})
				return resp, err
			},
		}
		return map[string]any{"content": deferred}, nil
	}
	return c.invokeNow(ctx, db, inputs)
}

func (c *LLMComponent) invokeNow(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	inv, req, p, fo, earlyOut, err := c.prepareChatRequest(ctx, db, inputs)
	if err != nil {
		return nil, err
	}
	if earlyOut != nil {
		return earlyOut, nil
	}
	resp, usedReq, err := invokeChatWithGroupFailover(ctx, db, fo, inv, req, nil)
	if err != nil {
		return nil, fmt.Errorf("component: LLM.Invoke: %w", err)
	}
	return c.postProcessResponse(ctx, db, inv, usedReq, p, resp)
}

func (c *LLMComponent) invokeStreamNow(ctx context.Context, db *gorm.DB, inputs map[string]any, sink runtime.AgentDeltaSink) (map[string]any, error) {
	inv, req, p, fo, earlyOut, err := c.prepareChatRequest(ctx, db, inputs)
	if err != nil {
		return nil, err
	}
	if earlyOut != nil {
		if content, ok := earlyOut["content"].(string); ok && content != "" && sink != nil {
			sink(content, "")
		}
		return earlyOut, nil
	}

	resp, usedReq, err := streamChatWithGroupFailover(ctx, db, fo, inv, req,
		func(delta string, isThink bool) (bool, error) {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			if sink == nil || delta == "" {
				return false, nil
			}
			if isThink {
				sink("", delta)
			} else {
				sink(delta, "")
			}
			return true, nil
		},
		func(thinking, content string) (bool, error) {
			if sink == nil {
				return false, nil
			}
			if thinking != "" {
				sink("", thinking)
			}
			if content != "" {
				sink(content, "")
			}
			return thinking != "" || content != "", nil
		}, nil)
	if err != nil {
		return nil, fmt.Errorf("component: LLM.Invoke: %w", err)
	}
	return c.postProcessResponse(ctx, db, inv, usedReq, p, resp)
}

func (c *LLMComponent) prepareChatRequest(
	ctx context.Context,
	db *gorm.DB,
	inputs map[string]any,
) (ChatInvoker, ChatInvokeRequest, LLMParam, chatGroupFailover, map[string]any, error) {
	p := mergeLLMParam(c.param, inputs)

	// Resolve tenant-scoped custom models (and fill missing driver/credentials)
	// before invoking. Without this, a tenant_model.id or a composite model
	// reference selected in the agent canvas is passed verbatim to the LLM
	// driver, causing 400s for custom-added models.
	var err error
	originalModelID := p.ModelID
	// Pre-resolution values so a gp- group flip can re-run resolution exactly
	// as this attempt did. Non-group references make the failover helpers
	// collapse to a single attempt.
	fo := chatGroupFailover{modelRef: originalModelID, driver: p.Driver, apiKey: p.APIKey, baseURL: p.BaseURL}
	p.ModelID, p.Driver, p.APIKey, p.BaseURL, p.memberModelID, err = resolveChatModelRef(ctx, db, p.ModelID, p.Driver, p.APIKey, p.BaseURL)
	if err != nil {
		return nil, ChatInvokeRequest{}, p, fo, nil, fmt.Errorf("component: LLM.Invoke: resolve model: %w", err)
	}
	// Resolve the model's context window (content_length) for message
	// fitting. 0 means the model is unknown → chat.FitMessages falls back to
	// 8192. tenantID scopes composite-reference resolution to the tenant's own
	// rows so a per-model "max_tokens" override in tenant_model.extra is honored.
	tenantID := ""
	if state, err := runtime.GetStateFromContext(ctx); err == nil && state != nil {
		if tid, ok := state.GetSysString("tenant_id"); ok {
			tenantID = tid
		}
	}
	fo.tenantID = tenantID
	contentLength := modelcontext.ResolveModelContentLength(ctx, db, tenantID, originalModelID, p.Driver, p.ModelID)
	if contentLength <= 0 {
		// A 0 makes chat.FitMessages fall back to the 8192 default budget, which
		// can silently discard most of a large-context prompt, so surface the
		// resolution failure for diagnosis.
		common.Warn("llm: content_length not resolved, falling back to 8192",
			zap.String("model_ref", originalModelID),
			zap.String("driver", p.Driver),
			zap.String("model_name", p.ModelID))
	}
	if p.ModelID == "" {
		return nil, ChatInvokeRequest{}, p, fo, nil, &ParamError{Field: "model_id", Reason: "required"}
	}
	if p.UserPrompt == "" && p.SystemPrompt == "" {
		return nil, ChatInvokeRequest{}, p, fo, nil, &ParamError{Field: "user_prompt", Reason: "at least one of user_prompt or system_prompt must be set"}
	}
	// Resolve {{cpn_id@var}} references in the system and user
	// prompts against the canvas state attached to ctx. When the
	// state is absent (e.g. tests that call Invoke directly without
	// going through the canvas scheduler), the prompts pass through
	// unchanged — backward compatible.
	if state, err := runtime.GetStateFromContext(ctx); err == nil && state != nil {
		// ResolveTemplate returns the partial output (with "" in place
		// of unresolved refs) even on error — accept the partial output
		// (soft-fail) and log the error so misconfigured canvases are
		// still surfaced.
		if resolved, rerr := runtime.ResolveTemplate(p.SystemPrompt, state); resolved != p.SystemPrompt || rerr == nil {
			p.SystemPrompt = resolved
			if rerr != nil {
				common.Warn("component: LLM: resolve system_prompt", zap.Error(rerr))
			}
		}
		if resolved, rerr := runtime.ResolveTemplate(p.UserPrompt, state); resolved != p.UserPrompt || rerr == nil {
			p.UserPrompt = resolved
			if rerr != nil {
				common.Warn("component: LLM: resolve user_prompt", zap.Error(rerr))
			}
		}
	}
	// The Anthropic driver (and the openai chat-completions driver
	// when the system role is dropped) reject a system-only message
	// list with "messages is empty" / 400. v1 fixtures frequently
	// ship only a system prompt; fall back to using the system text
	// as the user message so the call still goes through. The
	// answer text in that case is the model continuing the
	// instruction in its reply slot, which is what the v1 fixtures
	// also expect.
	if p.UserPrompt == "" {
		p.UserPrompt = p.SystemPrompt
	}
	// Collect sys.files from canvas globals and inject their
	// content into prompts and the image list.
	var sysFileTexts []string
	var sysFileImgs []string
	hasSysFilesPlaceholder := strings.Contains(p.SystemPrompt, "{sys.files}") || strings.Contains(p.UserPrompt, "{sys.files}")
	if state, err := runtime.GetStateFromContext(ctx); err == nil && state != nil {
		if err := rejectUnsupportedImages(ctx, db, state, originalModelID, p.ModelID); err != nil {
			return nil, ChatInvokeRequest{}, p, fo, nil, err
		}
		sysFileTexts, sysFileImgs = collectSysFiles(state)
		if len(sysFileImgs) > 0 {
			p.VisualFiles = dedupStrings(append(p.VisualFiles, sysFileImgs...))
		}
	}
	// When the prompt contains an explicit {sys.files} placeholder,
	// replace it with the collected file text and clear sysFileTexts
	// so it is not injected again below.
	if hasSysFilesPlaceholder {
		joined := strings.Join(sysFileTexts, "\n\n")
		p.SystemPrompt = strings.ReplaceAll(p.SystemPrompt, "{sys.files}", joined)
		p.UserPrompt = strings.ReplaceAll(p.UserPrompt, "{sys.files}", joined)
		sysFileTexts = nil
	}

	msgs := buildMessagesWithImages(p.SystemPrompt, p.UserPrompt, p.VisualFiles, p.Cite)
	// Inject sys.files text content into the last user message.
	if len(sysFileTexts) > 0 {
		joined := strings.Join(sysFileTexts, "\n\n")
		if len(msgs) > 0 && msgs[len(msgs)-1].Role == schema.User {
			last := &msgs[len(msgs)-1]
			if len(last.UserInputMultiContent) > 0 {
				inserted := false
				for i := range last.UserInputMultiContent {
					if last.UserInputMultiContent[i].Type == schema.ChatMessagePartTypeText {
						if last.UserInputMultiContent[i].Text != "" {
							last.UserInputMultiContent[i].Text += "\n\n" + joined
						} else {
							last.UserInputMultiContent[i].Text = joined
						}
						inserted = true
						break
					}
				}
				if !inserted {
					last.UserInputMultiContent = append([]schema.MessageInputPart{{
						Type: schema.ChatMessagePartTypeText,
						Text: joined,
					}}, last.UserInputMultiContent...)
				}
			} else if last.Content != "" {
				last.Content += "\n\n" + joined
			} else {
				last.Content = joined
			}
		} else {
			msgs = append(msgs, schema.Message{Role: schema.User, Content: joined})
		}
	}
	// Prepend the last N turns of conversation history from the
	// canvas state. When window size is 0 or history is empty,
	// this is a no-op.
	if p.MessageHistoryWindowSize > 0 {
		if state, sErr := runtime.GetStateFromContext(ctx); sErr == nil && state != nil {
			msgs = prependHistory(msgs, state.SnapshotPriorHistory(), p.MessageHistoryWindowSize)
		}
	}
	// Apply message fitting (trim to context window) after all
	// prompt/history/sys.files augmentation and before invoking the
	// LLM. The budget is the model's context window (content_length),
	// resolved from the model config above — NOT the canvas max_tokens,
	// which caps generation length only.
	{
		// The system prompt is already embedded as the first message
		// in msgs by buildMessagesWithImages; pass "" so chat.FitMessages
		// does not duplicate it.
		fitted, fitErr := chat.FitMessages("", msgs, contentLength)
		if fitErr != "" {
			return nil, ChatInvokeRequest{}, p, fo, map[string]any{"content": fitErr}, nil
		}
		msgs = fitted
	}
	inv := getDefaultChatInvoker()
	// Param-level retry override. When MaxRetries OR
	// DelayAfterError is set on LLMParam, the user is asking
	// for a per-call retry budget. We RE-WRAP the default
	// invoker in a fresh retryInvoker that respects those
	// values literally.
	hasOverride := p.MaxRetries > 0 || p.DelayAfterError > 0
	if hasOverride {
		maxRetries := p.MaxRetries
		delay := p.DelayAfterError
		if delay <= 0 {
			delay = retryInvokerBackoff
		}
		inv = newRetryInvoker(unwrapChatInvoker(inv), maxRetries, delay)
	}
	req := ChatInvokeRequest{
		Driver:            p.Driver,
		ModelName:         p.ModelID,
		APIKey:            p.APIKey,
		BaseURL:           p.BaseURL,
		ModelID:           p.memberModelID,
		Messages:          msgs,
		Temperature:       p.Temperature,
		TopP:              p.TopP,
		PresencePenalty:   p.PresencePenalty,
		FrequencyPenalty:  p.FrequencyPenalty,
		RepetitionPenalty: activeRepetitionPenalty(p.RepetitionPenalty, p.RepetitionPenaltyEnabled),
		MaxTokens:         p.MaxTokens,
		Thinking:          p.Thinking,
	}
	return inv, req, p, fo, nil, nil
}

func (c *LLMComponent) postProcessResponse(
	ctx context.Context,
	db *gorm.DB,
	inv ChatInvoker,
	req ChatInvokeRequest,
	p LLMParam,
	resp *ChatInvokeResponse,
) (map[string]any, error) {
	// Strip think blocks + JSON fences (`</think>`, leading ```json, and
	// trailing ```) only for structured output; keep raw content for regular
	// responses.
	cleaned := resp.Content
	if p.OutputStructure != nil || p.JSONOutput {
		cleaned = cleanFormattedAnswer(resp.Content)
	}

	out := map[string]any{
		"content":  cleaned,
		"thinking": resp.Thinking,
		"model":    resp.Model,
		"stopped":  resp.Stopped,
		"tokens":   resp.Tokens,
	}
	if p.JSONOutput {
		var parsed map[string]any
		if err := json.Unmarshal([]byte(resp.Content), &parsed); err == nil {
			out["json"] = parsed
		} else {
			// Surface a non-fatal warning — caller can still read "content".
			common.Warn("component: LLM: json_output=true but content is not valid JSON", zap.Error(err))
		}
	}
	if p.OutputStructure != nil {
		// Best-effort parse: if the first response isn't valid JSON
		// (or doesn't contain the expected top-level keys), retry once
		// with a re-prompt. OutputStructure is treated as a key-set
		// hint; deep schema validation (types, nested objects) is
		// deferred to a future phase.
		parsed, ok := matchOutputStructure(resp.Content, p.OutputStructure)
		if !ok {
			// req is what served resp, so the retry keeps its settings and
			// stays on the same group member.
			retryReq := req
			retryReq.Messages = buildStructuredRetryMessages(p.SystemPrompt, p.UserPrompt, p.VisualFiles, p.Cite, p.OutputStructure, resp.Content)
			retryResp, err := inv.Invoke(ctx, db, retryReq)
			if err == nil {
				parsed, ok = matchOutputStructure(retryResp.Content, p.OutputStructure)
				if ok {
					resp = retryResp
				}
			}
		}
		if ok {
			out["structured"] = parsed
			// Also update content to the validated response so
			// downstream consumers reading "content" get the JSON text.
			out["content"] = cleanFormattedAnswer(resp.Content)
		} else {
			common.Warn("component: LLM: output_structure set but no parseable JSON after retry")
		}
	}
	out["thinking"] = resp.Thinking
	return out, nil
}

// Stream implements Component.Stream. It yields incremental chunks via
// the returned channel; the channel is closed when the model finishes.
//
// The pattern follows the goroutine + buffered-channel + select-on-ctx
// idiom: one goroutine produces chunks, the consumer selects between
// receiving and ctx-cancellation. Backpressure is mitigated by the 16-
// element channel buffer.
//
// Each chunk is a map[string]any with two keys:
//   - "thinking" (string): the model's reasoning content, empty if absent
//   - "content"  (string): the model's visible content
//
// A final chunk with key "done" (bool=true) signals end-of-stream so
// downstream consumers can flush state without relying on channel close
// alone (close also works; the "done" key is informational).
//
// Stream satisfies Component.Stream: it emits reasoning and content deltas as
// they arrive from the model, followed by a final done marker.
func (c *LLMComponent) Stream(ctx context.Context, db *gorm.DB, inputs map[string]any) (<-chan map[string]any, error) {
	out := make(chan map[string]any, 16)
	go func() {
		defer close(out)
		if err := ctx.Err(); err != nil {
			return
		}

		inv, req, _, fo, earlyOut, err := c.prepareChatRequest(ctx, db, inputs)
		if err != nil {
			select {
			case out <- map[string]any{"error": err.Error()}:
			case <-ctx.Done():
			}
			return
		}
		if earlyOut != nil {
			if content, ok := earlyOut["content"].(string); ok && content != "" {
				select {
				case out <- map[string]any{"content": content}:
				case <-ctx.Done():
					return
				}
			}
			select {
			case out <- map[string]any{"done": true}:
			case <-ctx.Done():
			}
			return
		}

		resp, _, err := streamChatWithGroupFailover(ctx, db, fo, inv, req,
			func(delta string, isThink bool) (bool, error) {
				if ctx.Err() != nil {
					return false, ctx.Err()
				}
				if delta == "" {
					return false, nil
				}
				chunk := map[string]any{}
				if isThink {
					chunk["thinking"] = delta
				} else {
					chunk["content"] = delta
				}
				select {
				case out <- chunk:
					return true, nil
				case <-ctx.Done():
					return false, ctx.Err()
				}
			},
			func(thinking, content string) (bool, error) {
				chunk := map[string]any{
					"thinking": thinking,
					"content":  content,
				}
				select {
				case out <- chunk:
					return thinking != "" || content != "", nil
				case <-ctx.Done():
					return false, ctx.Err()
				}
			}, nil)

		if err != nil {
			select {
			case out <- map[string]any{"error": err.Error()}:
			case <-ctx.Done():
			}
			return
		}

		modelName := ""
		if resp != nil {
			modelName = resp.Model
		}
		select {
		case out <- map[string]any{"done": true, "model": modelName}:
		case <-ctx.Done():
		}
	}()
	return out, nil
}

// Inputs returns parameter metadata for tooling.
func (c *LLMComponent) Inputs() map[string]string {
	return map[string]string{
		"model_id":           "Provider-side model identifier (e.g. \"gpt-4o-mini\")",
		"system_prompt":      "Optional system prompt prepended to the conversation",
		"user_prompt":        "User prompt; supports {{cpn_id@param}} references resolved by the canvas engine",
		"temperature":        "Sampling temperature (0.0-2.0). Optional.",
		"top_p":              "Top-p (nucleus) sampling cutoff (0.0-1.0). Optional.",
		"presence_penalty":   "Presence penalty (-2.0 to 2.0). Positive values encourage new topics. Optional.",
		"frequency_penalty":  "Frequency penalty (-2.0 to 2.0). Positive values discourage repetition. Optional.",
		"visual_files":       "List of image URIs (data:image/... base64) attached to the user message as multi-modal content.",
		"cite":               "When true (default), the citation-instruction prompt is appended to the system message.",
		"output_structure":   "Optional map of expected top-level keys. LLM is asked to produce JSON containing these keys; one retry on failure. Populates outputs[\"structured\"].",
		"max_tokens":         "Maximum tokens to generate. Optional.",
		"repetition_penalty": "Multiplier for repeated tokens (greater than 0, 1.0 is neutral), for providers such as vLLM. Sent only when repetitionPenaltyEnabled is true. Optional.",
		"json_output":        "If true, attempt to JSON-parse \"content\" into \"json\" output key.",
		"driver":             "Provider driver name (openai, anthropic, …). Defaults to \"dummy\".",
		"api_key":            "Override API key for this call. Empty defers to env.",
		"base_url":           "Override the driver default endpoint URL.",
	}
}

// Outputs returns output metadata.
func (c *LLMComponent) Outputs() map[string]string {
	return map[string]string{
		"content": "Assistant text response",
		"model":   "Model identifier echoed back (sanity check)",
		"stopped": "True if the model finished naturally",
		"tokens":  "Reported token count (0 when not reported by the driver)",
		"json":    "When json_output=true and content parses as a JSON object, the parsed map",
	}
}

// buildMessages assembles a system + user message sequence. Order:
// system first (if set), then user.
func buildMessages(system, user string) []schema.Message {
	out := make([]schema.Message, 0, 2)
	if system != "" {
		out = append(out, schema.Message{Role: schema.System, Content: system})
	}
	if user != "" {
		out = append(out, schema.Message{Role: schema.User, Content: user})
	}
	return out
}

// injectCitationPrompt returns the system message with the canonical
// citation-instruction text appended. When system is empty, returns
// the prompt as-is. Two newlines separate the user's system prompt
// from the citation block so the LLM can parse them distinctly.
// matchOutputStructure parses the LLM response and returns the
// parsed map iff it is a JSON object that contains every top-level
// key in expected. Inner-type validation is deferred — a future
// phase will use a JSON-schema validator.
func matchOutputStructure(content string, expected map[string]any) (map[string]any, bool) {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return nil, false
	}
	for k := range expected {
		if _, ok := parsed[k]; !ok {
			return nil, false
		}
	}
	return parsed, true
}

// buildStructuredRetryMessages rebuilds the message list with a
// follow-up user turn that surfaces the LLM's first response and
// asks for valid JSON matching the expected top-level keys. The
// retry uses the same chat invoker on the next call; the message
// list returned here is what gets sent on the retry.
func buildStructuredRetryMessages(system, user string, images []string, cite bool, expected map[string]any, prevContent string) []schema.Message {
	msgs := buildMessagesWithImages(system, user, images, cite)
	keys := make([]string, 0, len(expected))
	for k := range expected {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	keysList := strings.Join(keys, ", ")
	retryUser := "Your previous response was not valid JSON matching the requested schema.\n\n" +
		"Previous response:\n" + prevContent + "\n\n" +
		"Please re-generate the response as a single valid JSON object containing all of these top-level keys: " + keysList + ".\n" +
		"Output ONLY the JSON object — no prose, no markdown code fences."
	if len(msgs) > 0 {
		msgs[len(msgs)-1] = schema.Message{
			Role:    schema.User,
			Content: retryUser,
		}
	}
	return msgs
}

func injectCitationPrompt(system string) string {
	prompt := prompts.CitationPrompt()
	if system == "" {
		return prompt
	}
	return system + "\n\n" + prompt
}

// dataImageRe matches RFC-2397 data URLs of the form
//
//	data:image/<subtype>;base64,<payload>
//
// where <subtype> is an image MIME subtype (including structured types
// like "svg+xml" and "vnd.foo") and <payload> is base64 in either the
// standard alphabet ("+/=") or URL-safe alphabet ("-_=") — the regex
// accepts both because real-world emitters (browser data URIs, Python
// base64.urlsafe_b64encode) mix them. Validation of the actual bytes
// is the driver's job; the regex is intentionally permissive about the
// alphabet but strict about the "data:image/...;base64," prefix.
//
// Note: this regex requires ";base64," immediately after the subtype.
// It does NOT accept ";charset=utf-8;base64," or other parameter-prefixed
// forms — those are uncommon in canvas inputs and deferred.
var dataImageRe = regexp.MustCompile(`data:image/[a-zA-Z0-9.+-]+;base64,[A-Za-z0-9+/=_-]+`)

// extractDataImages scans the input strings for data:image/*
// base64 URIs and returns the deduplicated set in first-seen
// order. The current implementation only walks top-level string
// values; recursive walk over nested structs/lists is a future
// enhancement.
func extractDataImages(values []string) []string {
	var matches []string
	for _, v := range values {
		matches = append(matches, dataImageRe.FindAllString(v, -1)...)
	}
	return common.Deduplicate(matches)
}

// collectSysFiles splits sys.files from canvas state into text parts
// and image data URIs. The caller is responsible for handling any
// {sys.files} placeholder replacement in the prompts.
func collectSysFiles(state *runtime.CanvasState) (textParts, imageURIs []string) {
	files, ok := state.GetSys("files")
	if !ok {
		return nil, nil
	}
	var fileList []string
	switch values := files.(type) {
	case []string:
		fileList = values
	case []any:
		fileList = make([]string, 0, len(values))
		for _, value := range values {
			if s, ok := value.(string); ok {
				fileList = append(fileList, s)
			}
		}
	}
	for _, s := range fileList {
		if strings.HasPrefix(s, "data:image/") {
			imageURIs = append(imageURIs, s)
		} else {
			textParts = append(textParts, s)
		}
	}
	return textParts, imageURIs
}

// dedupStrings returns the deduplicated slice in first-seen order.
func dedupStrings(vals []string) []string {
	if vals == nil {
		return []string{}
	}
	return common.Deduplicate(vals)
}

// prependHistory inserts up to `window` prior turns from the canvas
// history before the current system+user messages. Assistant tool_calls and
// tool-result tool_call_id/name fields are preserved so multi-step tool turns
// stay linked; leading orphaned tool results at the window boundary are
// skipped so the LLM never sees a tool result without its assistant call.
// Invalid entries (missing role, or missing content without tool metadata)
// are skipped silently.
func prependHistory(current []schema.Message, history []map[string]any, window int) []schema.Message {
	if window <= 0 || len(history) == 0 {
		return current
	}
	start := 0
	if len(history) > window {
		start = len(history) - window
	}
	out := make([]schema.Message, 0, len(current)+(len(history)-start))
	for i := start; i < len(history); i++ {
		entry := history[i]
		role, _ := entry["role"].(string)
		if role == "" {
			continue
		}
		// Never start the prepended slice with orphaned tool results whose
		// originating assistant tool_calls entry fell before `start`.
		if len(out) == 0 && role == string(schema.Tool) {
			continue
		}
		content, _ := entry["content"].(string)
		toolCalls := historyToolCalls(entry["tool_calls"])
		toolCallID, _ := entry["tool_call_id"].(string)
		name, _ := entry["name"].(string)
		if content == "" && len(toolCalls) == 0 && (role != string(schema.Tool) || toolCallID == "") {
			continue
		}
		msg := schema.Message{
			Role:       schema.RoleType(role),
			Content:    content,
			Name:       name,
			ToolCalls:  toolCalls,
			ToolCallID: toolCallID,
		}
		if role == string(schema.Tool) {
			if toolName, _ := entry["tool_name"].(string); toolName != "" {
				msg.ToolName = toolName
			} else if name != "" {
				msg.ToolName = name
			}
		}
		out = append(out, msg)
	}
	return append(out, current...)
}

func historyToolCalls(raw any) []schema.ToolCall {
	switch calls := raw.(type) {
	case []schema.ToolCall:
		if len(calls) == 0 {
			return nil
		}
		out := make([]schema.ToolCall, len(calls))
		copy(out, calls)
		return out
	case []map[string]any:
		out := make([]schema.ToolCall, 0, len(calls))
		for _, m := range calls {
			if tc, ok := toolCallFromMap(m); ok {
				out = append(out, tc)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	case []any:
		out := make([]schema.ToolCall, 0, len(calls))
		for _, item := range calls {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if tc, ok := toolCallFromMap(m); ok {
				out = append(out, tc)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	default:
		return nil
	}
}

func toolCallFromMap(m map[string]any) (schema.ToolCall, bool) {
	if len(m) == 0 {
		return schema.ToolCall{}, false
	}
	id, _ := m["id"].(string)
	typ, _ := m["type"].(string)
	var fn schema.FunctionCall
	if fnMap, ok := m["function"].(map[string]any); ok {
		fn.Name, _ = fnMap["name"].(string)
		fn.Arguments = toolCallArgsString(fnMap["arguments"])
	} else {
		fn.Name, _ = m["name"].(string)
		fn.Arguments = toolCallArgsString(m["arguments"])
	}
	if id == "" && fn.Name == "" {
		return schema.ToolCall{}, false
	}
	return schema.ToolCall{
		ID:       id,
		Type:     typ,
		Function: fn,
	}, true
}

func toolCallArgsString(raw any) string {
	switch v := raw.(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

// buildMessagesWithImages assembles a system + user message sequence,
// attaching data:image URIs as eino multi-modal content parts when
// present. Without images the function is identical to buildMessages.
//
// When cite is true, the citation-instruction prompt is appended to the
// system message (creating one if it was empty). The post-stream
// grounding call is the RetrievalService-driven citation enhancement.
//
// Each image is wrapped in a MessageInputPart{Type: "image_url",
// Image: &MessageInputImage{MessagePartCommon{URL: dataURI}}}. The
// driver layer (anthropic.go:254, google.go:168) recognises the
// "image_url" part type and translates to the provider-native format.
// Using URL (rather than splitting into Base64Data + MIMEType) keeps the
// data URI intact, which matches the existing anthropic_test.go:221
// fixture format.
func buildMessagesWithImages(system, user string, images []string, cite bool) []schema.Message {
	if cite {
		system = injectCitationPrompt(system)
	}
	out := make([]schema.Message, 0, 2)
	if system != "" {
		out = append(out, schema.Message{Role: schema.System, Content: system})
	}

	if len(images) == 0 {
		if user != "" {
			out = append(out, schema.Message{Role: schema.User, Content: user})
		}
		return out
	}

	out = append(out, userMessageWithImages(user, images))
	return out
}

// userMessageWithImages builds a user message carrying the text plus the
// given data-image URIs as eino multi-modal content parts. Shared by the
// LLM component (buildMessagesWithImages) and the Agent component
// (buildAgentInputMessages) so both produce the exact same part shape.
func userMessageWithImages(user string, images []string) schema.Message {
	parts := make([]schema.MessageInputPart, 0, 1+len(images))
	if user != "" {
		parts = append(parts, schema.MessageInputPart{
			Type: schema.ChatMessagePartTypeText,
			Text: user,
		})
	}
	for _, uri := range images {
		u := uri
		parts = append(parts, schema.MessageInputPart{
			Type: schema.ChatMessagePartTypeImageURL,
			Image: &schema.MessageInputImage{
				MessagePartCommon: schema.MessagePartCommon{URL: &u},
			},
		})
	}
	return schema.Message{
		Role:                  schema.User,
		UserInputMultiContent: parts,
	}
}

// mergeLLMParam layers raw inputs over the receiver's default param set.
//
// v1 DSL aliases accepted alongside the v2 names:
//
//	"llm_id"      → "model_id"
//	"sys_prompt"  → "system_prompt"
//	"base_url"    → "BaseURL"
//
// The v1 fixtures in internal/agent/dsl/testdata use the
// short forms; without these aliases the v1→v2 conversion
// would have to be run before the factory builds the component, which
// the e2e compile+invoke path doesn't do.
func mergeLLMParam(base LLMParam, inputs map[string]any) LLMParam {
	p := base
	if v, ok := stringFrom(inputs, "model_id"); ok {
		p.ModelID = v
	} else if v, ok := stringFrom(inputs, "llm_id"); ok {
		p.ModelID = v
	}
	if v, ok := stringFrom(inputs, "system_prompt"); ok {
		p.SystemPrompt = v
	} else if v, ok := stringFrom(inputs, "sys_prompt"); ok {
		p.SystemPrompt = v
	}
	if v, ok := stringFrom(inputs, "user_prompt"); ok {
		p.UserPrompt = v
	}
	if v, ok := boolFrom(inputs, "json_output"); ok {
		p.JSONOutput = v
	}
	if v, ok := mapFrom(inputs, "output_structure"); ok {
		p.OutputStructure = v
	}
	if v, ok := boolFrom(inputs, "cite"); ok {
		p.Cite = v
	}
	if v, ok := intFrom(inputs, "message_history_window_size"); ok {
		p.MessageHistoryWindowSize = v
	}
	if v, ok := mapFrom(inputs, "chat_template_kwargs"); ok {
		p.ChatTemplateKwargs = v
	}
	if v, ok := stringFrom(inputs, "driver"); ok {
		p.Driver = v
	}
	if v, ok := stringFrom(inputs, "api_key"); ok {
		p.APIKey = v
	}
	if v, ok := stringFrom(inputs, "base_url"); ok {
		p.BaseURL = v
	}
	if v, ok := floatFrom(inputs, "temperature"); ok {
		f := v
		p.Temperature = &f
	}
	gateSampler(inputs, "temperatureEnabled", &p.Temperature, &p.TemperatureDisabled)
	if v, ok := floatFrom(inputs, "top_p"); ok {
		f := v
		p.TopP = &f
	}
	gateSampler(inputs, "topPEnabled", &p.TopP, &p.TopPDisabled)
	if v, ok := floatFrom(inputs, "presence_penalty"); ok {
		f := v
		p.PresencePenalty = &f
	}
	gateSampler(inputs, "presencePenaltyEnabled", &p.PresencePenalty, &p.PresencePenaltyDisabled)
	if v, ok := floatFrom(inputs, "frequency_penalty"); ok {
		f := v
		p.FrequencyPenalty = &f
	}
	gateSampler(inputs, "frequencyPenaltyEnabled", &p.FrequencyPenalty, &p.FrequencyPenaltyDisabled)
	mergeRepetitionPenalty(inputs, &p.RepetitionPenalty, &p.RepetitionPenaltyEnabled)
	// visual_files: accept []string or single string with embedded
	// data URIs. The current implementation only walks top-level
	// string values; recursive walk is a future enhancement.
	if v, ok := sliceFrom(inputs, "visual_files"); ok {
		p.VisualFiles = extractDataImages(v)
	} else if v, ok := stringFrom(inputs, "visual_files"); ok {
		p.VisualFiles = extractDataImages([]string{v})
	}
	if v, ok := intFrom(inputs, "max_tokens"); ok {
		i := v
		p.MaxTokens = &i
	}
	gateSampler(inputs, "maxTokensEnabled", &p.MaxTokens, &p.MaxTokensDisabled)
	if v, ok := stringFrom(inputs, "thinking"); ok {
		p.Thinking = v
	}
	if p.Thinking == "" || p.Thinking == "default" {
		p.Thinking = "disabled"
	}
	return p
}

// stringFrom extracts a string from inputs[name], accepting both string and
// fmt.Stringer-able values.
func stringFrom(inputs map[string]any, name string) (string, bool) {
	v, ok := inputs[name]
	if !ok {
		return "", false
	}
	if s, ok := v.(string); ok {
		return s, true
	}
	return "", false
}

// mapFrom extracts a map[string]any from inputs[name]. Accepts the
// canonical map[string]any shape (the shape produced by
// json.Unmarshal into a map). For OutputStructure we only need the
// top-level shape — schema-validation against the inner types is
// deferred to a future phase.
func mapFrom(inputs map[string]any, name string) (map[string]any, bool) {
	v, ok := inputs[name]
	if !ok {
		return nil, false
	}
	m, ok := v.(map[string]any)
	return m, ok
}

// boolFrom extracts a bool from inputs[name].
func boolFrom(inputs map[string]any, name string) (bool, bool) {
	v, ok := inputs[name]
	if !ok {
		return false, false
	}
	if b, ok := v.(bool); ok {
		return b, true
	}
	return false, false
}

// chatConfigForRequest maps a request's sampling settings and thinking switch.
func chatConfigForRequest(req ChatInvokeRequest) *models.ChatConfig {
	return &models.ChatConfig{
		Temperature:       req.Temperature,
		TopP:              req.TopP,
		MaxTokens:         req.MaxTokens,
		RepetitionPenalty: req.RepetitionPenalty,
		Thinking:          new(req.Thinking == "enabled"),
	}
}

// mergeRepetitionPenalty layers the penalty and its switch from inputs.
func mergeRepetitionPenalty(inputs map[string]any, value **float64, enabled *bool) {
	if v, ok := floatFrom(inputs, "repetition_penalty"); ok && v > 0 {
		*value = &v
	}
	if v, ok := boolFrom(inputs, "repetitionPenaltyEnabled"); ok {
		*enabled = v
	}
}

// activeRepetitionPenalty returns the value to send, or nil. Unlike the other
// samplers the switch must be explicitly on: nodes saved without it can still
// carry a value, and some providers reject the parameter.
func activeRepetitionPenalty(value *float64, enabled bool) *float64 {
	if !enabled {
		return nil
	}
	return value
}

// gateSampler applies the sampler switch inputs[flag] to value. The switch
// state is kept in disabled, so a later merge whose inputs carry the value
// without the switch still drops it (a sampler value is only sent when its
// switch is on).
func gateSampler[T any](inputs map[string]any, flag string, value **T, disabled *bool) {
	if enabled, ok := boolFrom(inputs, flag); ok {
		*disabled = !enabled
	}
	if *disabled {
		*value = nil
	}
}

// floatFrom extracts a float64 from inputs[name]. Only the native numeric
// kinds count; common.ToFloat would also parse strings, so delegate only for
// the types this helper accepted before the convergence.
func floatFrom(inputs map[string]any, name string) (float64, bool) {
	v, ok := inputs[name]
	if !ok {
		return 0, false
	}
	switch v.(type) {
	case float64, float32, int, int64:
		return common.ToFloat(v)
	}
	return 0, false
}

// intFrom extracts an int from inputs[name]. Only int, int64 and float64
// count; common.ToIntNum also accepts int32/float32, which this helper did not.
func intFrom(inputs map[string]any, name string) (int, bool) {
	v, ok := inputs[name]
	if !ok {
		return 0, false
	}
	switch v.(type) {
	case int, int64, float64:
		return common.ToIntNum(v)
	}
	return 0, false
}

// init registers LLMComponent with the orchestrator-owned registry.
func init() {
	Register("LLM", func(params map[string]any) (Component, error) {
		var p LLMParam
		if v, ok := stringFrom(params, "model_id"); ok {
			p.ModelID = v
		} else if v, ok := stringFrom(params, "llm_id"); ok {
			p.ModelID = v
		}
		if v, ok := stringFrom(params, "system_prompt"); ok {
			p.SystemPrompt = v
		} else if v, ok := stringFrom(params, "sys_prompt"); ok {
			p.SystemPrompt = v
		}
		if v, ok := stringFrom(params, "user_prompt"); ok {
			p.UserPrompt = v
		}
		if v, ok := floatFrom(params, "temperature"); ok {
			f := v
			p.Temperature = &f
		}
		gateSampler(params, "temperatureEnabled", &p.Temperature, &p.TemperatureDisabled)
		if v, ok := floatFrom(params, "top_p"); ok {
			f := v
			p.TopP = &f
		}
		gateSampler(params, "topPEnabled", &p.TopP, &p.TopPDisabled)
		if v, ok := intFrom(params, "max_tokens"); ok {
			i := v
			p.MaxTokens = &i
		}
		gateSampler(params, "maxTokensEnabled", &p.MaxTokens, &p.MaxTokensDisabled)
		if v, ok := boolFrom(params, "json_output"); ok {
			p.JSONOutput = v
		}
		if v, ok := mapFrom(params, "output_structure"); ok {
			p.OutputStructure = v
		}
		if v, ok := floatFrom(params, "presence_penalty"); ok {
			f := v
			p.PresencePenalty = &f
		}
		gateSampler(params, "presencePenaltyEnabled", &p.PresencePenalty, &p.PresencePenaltyDisabled)
		if v, ok := floatFrom(params, "frequency_penalty"); ok {
			f := v
			p.FrequencyPenalty = &f
		}
		gateSampler(params, "frequencyPenaltyEnabled", &p.FrequencyPenalty, &p.FrequencyPenaltyDisabled)
		mergeRepetitionPenalty(params, &p.RepetitionPenalty, &p.RepetitionPenaltyEnabled)
		// cite defaults to true when neither LLMParam nor inputs set it.
		p.Cite = true
		if v, ok := boolFrom(params, "cite"); ok {
			p.Cite = v
		}
		if v, ok := intFrom(params, "message_history_window_size"); ok {
			p.MessageHistoryWindowSize = v
		}
		if v, ok := mapFrom(params, "chat_template_kwargs"); ok {
			p.ChatTemplateKwargs = v
		}
		if v, ok := stringFrom(params, "driver"); ok {
			p.Driver = v
		}
		if v, ok := stringFrom(params, "api_key"); ok {
			p.APIKey = v
		}
		if v, ok := stringFrom(params, "base_url"); ok {
			p.BaseURL = v
		}
		return NewLLMComponent(p), nil
	})
}

// cleanFormattedAnswer removes DeepSeek-R1-style thinking blocks and
// JSON-fence prefixes/suffixes from the raw model response:
//
//  1. Strip everything up to and including </think> (dotall).
//  2. Strip everything up to and including ```json (dotall).
//  3. Strip trailing ``` and optional newlines.
var (
	reJSONFencePrefix = regexp.MustCompile(`(?s)^.*` + "```json")
	reJSONFenceSuffix = regexp.MustCompile("```\n*$")
)

func cleanFormattedAnswer(ans string) string {
	ans = common.StripThinkTrailing(ans)
	ans = reJSONFencePrefix.ReplaceAllString(ans, "")
	ans = reJSONFenceSuffix.ReplaceAllString(ans, "")
	return ans
}
