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

// Package component — Agent (T1).
//
// Multi-turn ReAct agent powered by eino's flow/agent/react package.
// Uses the RAGFlow model layer (models.EinoChatModel) as a
// ToolCallingChatModel, delegating the ReAct loop to eino's
// production-grade implementation.
//
// Public outputs (content / tool_calls / artifacts) match the
// plan-specified shape. The agent now wires AgentParam.Tools into
// eino's native react.AgentConfig.ToolsConfig; when no tools are
// configured the ReAct loop naturally degenerates to one model call.
package component

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"ragflow/internal/dao"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/model"
	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/flow/agent/react"
	"github.com/cloudwego/eino/schema"
	"gorm.io/gorm"

	"ragflow/internal/agent/chat"
	"ragflow/internal/agent/component/prompts"
	"ragflow/internal/agent/runtime"
	agenttool "ragflow/internal/agent/tool"
	"ragflow/internal/common"
	"ragflow/internal/entity/models"
	"ragflow/internal/utility/modelcontext"

	"go.uber.org/zap"
)

const maxSubAgentDepth = 8
const defaultAgentDeferredTimeout = 10 * time.Minute

// agentProviderLastSegmentSplit takes a composite llm_id and
// returns (bareModelName, providerName, true) — or ("", "", false)
// when no `@<provider>` suffix exists. The bare model name is
// always `parts[0]` (the FIRST `@`-delimited segment); the
// provider is `parts[1]` for the 2-part shape and `parts[2]` for
// the 3+ shape. Any middle `@<seg>` segments (the "instance" in
// Python's split_model_name) are intentionally dropped — the Go
// drivers key on the bare model name, not on the instance.
//
// Mirrors Python's split_model_name at
// api/db/joint_services/tenant_model_service.py:163-178:
//   - "model"                     → ("model", "",       false)
//   - "model@provider"            → ("model", "provider", true)
//   - "model@instance@provider"   → ("model", "provider", true)
//   - 4+ parts                    → ("parts[0]", "parts[2]", true) —
//     the trailing segment wins, anything between instance and
//     provider is dropped (Python uses parts[2] unconditionally).
func agentProviderLastSegmentSplit(s string) (modelName, providerName string, hasProvider bool) {
	return splitCompositeLLMID(s)
}

// AgentComponent is a multi-turn ReAct agent.
type AgentComponent struct {
	param AgentParam
}

// AgentParam captures the (resolved) DSL parameters for an Agent node.
type AgentParam struct {
	ModelID                  string
	Description              string
	SystemPrompt             string
	UserPrompt               string
	Thinking                 string
	MaxTokens                *int
	TopP                     *float64
	Temperature              *float64
	Tools                    []string                  // Agent-visible tool names resolved into Eino BaseTool instances
	ToolParams               map[string]map[string]any // node-level tool constructor params keyed by tool name
	// ToolSpecs preserves one entry per canvas tool object so that several
	// DSL nodes sharing a component name (e.g. two Retrieval nodes) keep
	// their own params instead of overwriting a name-keyed map slot.
	ToolSpecs                []AgentToolSpec
	SubAgents                []SubAgentTool
	MCP                      any // Saved MCP selections, decoded and validated when tools are built.
	ToolTimeout              time.Duration
	MaxRetries               int           // retry attempts after a failed model call
	DelayAfterError          time.Duration // initial retry backoff
	MaxRounds                int
	MessageHistoryWindowSize int    // number of prior conversation turns to include; zero disables history
	VisualFilesVar           string // canvas-state ref containing image data URIs for the model
	OptimizeMultiTurn        bool
	OptimizeHistoryWindow    int
	// Meta is the OpenAI-style function-call schema the Agent exposes
	// when it is itself called as a tool by a parent component. Mirrors
	// Python's `meta: ToolMeta` field — describes the Agent's own
	// inputs (user_prompt / reasoning / context) for callers.
	Meta            AgentMeta
	toolInvocations *toolInvocationRecorder
	// Cite enables post-stream citation grounding. When true,
	// the Agent reads the chunks recorded in
	// state.Retrieval["chunks"] (populated by the Retrieval tool),
	// renders prompts.CitationPlusPrompt, and makes a second LLM
	// call to insert [ID:N] tags into the final content. Mirrors
	// Python's `_generate_with_citation` flow.
	Cite    bool
	Driver  string
	APIKey  string
	BaseURL string

	// MaxTokensDisabled, TopPDisabled and TemperatureDisabled record a DSL
	// *Enabled switch set to false, so runtime inputs that carry the value
	// without its switch do not bring it back (see gateSampler).
	MaxTokensDisabled   bool
	TopPDisabled        bool
	TemperatureDisabled bool

	// OutputStructure is the expected top-level JSON key set for the
	// Agent's structured output. Canvas DSL stores the JSON Schema under
	// outputs.structured; when set, Invoke populates outputs["structured"]
	// so downstream Message templates like {Agent:X@structured} resolve.
	OutputStructure map[string]any
	visualFiles     []string // image URIs resolved from VisualFilesVar for this invocation
	// modelGroup carries gp- failover wiring for this invocation: the
	// original reference, the tenant, and the pre-resolution credentials.
	// nil when the model is not a gp- group reference.
	modelGroup *agentModelGroup
	// memberModelID is the tenant-model ID resolution picked for this
	// invocation; the failover flip retires exactly it.
	memberModelID string
	contextLength int
}

// SubAgentTool is a child Agent exposed to a parent Agent as an Eino tool.
type SubAgentTool struct {
	Name        string
	Description string
	Param       AgentParam
}

const (
	agentUserPromptSchemaDefault         = "This is the order you need to send to the agent."
	defaultAgentMessageHistoryWindowSize = 13
)

// AgentMeta declares the OpenAI-style function-call interface for the
// Agent component. Mirrors ragflow Python's ToolMeta shape.
type AgentMeta struct {
	Name        string
	Description string
	// Parameters is the JSON-Schema-shaped object describing the
	// Agent's own input parameters. Each key is the parameter name
	// (e.g. "user_prompt", "reasoning", "context") and the value
	// carries type/description/required.
	Parameters map[string]AgentMetaParam
}

// AgentMetaParam is a single field in the Agent's input schema.
type AgentMetaParam struct {
	Type        string
	Description string
	Required    bool
}

// AgentOutput mirrors the outputs map (per plan §2.11.3 row 8):
//
//	"content"     string
//	"tool_calls"  []map[string]any  (one entry per tool call observed)
//	"artifacts"   []map[string]any  (collected from tool responses — empty in P0)
type AgentOutput struct {
	Content   string
	ToolCalls []map[string]any
	Artifacts []map[string]any
}

// agentRunner is the package-level ReAct runner. The production value
// delegates to eino's flow/agent/react. Tests replace it with a function
// that returns canned *schema.Message values.
var agentRunner = runEinoReActAgent

// runEinoReActAgent creates an eino react agent and runs it against the
// model built from p.
func runEinoReActAgent(ctx context.Context, p AgentParam) (*schema.Message, error) {
	chatModel, err := buildAgentChatModel(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("build model: %w", err)
	}
	tools, err := buildAgentTools(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("build tools: %w", err)
	}
	tools = wrapReferenceRecordingTools(tools)
	if p.toolInvocations != nil {
		tools = wrapToolInvocationRecording(tools, p.toolInvocations)
	}
	toolAliases, err := indexedToolNameAliases(ctx, tools)
	if err != nil {
		return nil, fmt.Errorf("index tool aliases: %w", err)
	}
	input := buildAgentInputMessages(ctx, p)
	// Eino's MaxStep counts graph nodes, not model calls. One ReAct round
	// consists of a model decision, a tool node, and the following model
	// decision that consumes the tool result. Reserve one additional step for
	// the final model response, so max_rounds=1 can complete a tool call and
	// produce its answer instead of failing with "exceeds max steps".
	maxSteps := p.MaxRounds*2 + 1
	contextLength := chat.EffectiveContextLength(p.contextLength)
	outputTokens := min(1024, contextLength/4)
	if p.MaxTokens != nil && *p.MaxTokens > 0 {
		outputTokens = *p.MaxTokens
	}
	if hasCodeExecTool(p.Tools) {
		// CodeExec user-code failures return a non-zero tool result, allowing
		// one repair attempt without changing other agents' step budget.
		maxSteps += 2
	}

	var toolCallingModel model.ToolCallingChatModel = &roundLimitedChatModel{
		ToolCallingChatModel: chatModel,
		modelName:            p.ModelID,
		remaining:            maxSteps / 2,
		maxRetries:           p.MaxRetries,
		initialDelay:         p.DelayAfterError,
		contextLength:        contextLength,
		outputTokens:         outputTokens,
	}
	if p.modelGroup != nil {
		// gp- group reference: wrap the round limiter with failover so a
		// retryably failing member is flipped inactive and the next active
		// member is retried with a freshly resolved chat model. The wrapper
		// sits outside the limiter so the per-member retry budget (and the
		// round budget) stays intact per member.
		toolCallingModel = newGroupFailoverChatModel(toolCallingModel, p.memberModelID, *p.modelGroup, func(ctx context.Context, driver, modelName, apiKey, baseURL string) (model.ToolCallingChatModel, error) {
			member := p
			member.ModelID, member.Driver, member.APIKey, member.BaseURL = modelName, driver, apiKey, baseURL
			return buildAgentChatModel(ctx, member)
		})
	}

	agent, err := react.NewAgent(ctx, &react.AgentConfig{
		ToolCallingModel: toolCallingModel,
		ToolsConfig: compose.ToolsNodeConfig{
			Tools:       tools,
			ToolAliases: toolAliases,
		},
		// Python's streaming tool loop consumes the complete provider
		// response before deciding whether the round contains a tool call.
		// Eino's default checker only inspects the first non-empty chunk,
		// which can miss a ToolCall emitted after explanatory text.
		StreamToolCallChecker: scanAllStreamForToolCall,
		MessageModifier: func(_ context.Context, msgs []*schema.Message) []*schema.Message {
			if p.SystemPrompt != "" {
				return append([]*schema.Message{schema.SystemMessage(p.SystemPrompt)}, msgs...)
			}
			return msgs
		},
		MaxStep: maxSteps,
	})
	if err != nil {
		return nil, fmt.Errorf("create react agent: %w", err)
	}

	opt, future := react.WithMessageFuture()
	ctx = setArtifactCollector(ctx, future)
	// Nested agents inherit the context, but each run owns its tool history.
	toolCalls := &toolCallCollector{}
	ctx = context.WithValue(ctx, toolCallCollectorKey{}, toolCalls)
	// Start the model-stream collector BEFORE agent.Stream. The checker
	// (scanAllStreamForToolCall) must consume the whole round before the
	// graph releases its output stream, so agent.Stream does not return
	// until the model finishes. GetMessageStreams blocks on the future's
	// started signal (closed by the graph onStart callback), so starting
	// the collector first lets non-citation deltas stream out in real time
	// while the checker runs, instead of buffering the entire round.
	emitDone := emitAgentModelStreams(ctx, future, p.Cite, len(p.OutputStructure) > 0)
	stream, err := agent.Stream(ctx, input, opt)
	if err != nil {
		// Drain the collector so its goroutine exits before we return.
		select {
		case <-emitDone:
		case <-ctx.Done():
		}
		return nil, err
	}
	defer stream.Close()

	chunks := make([]*schema.Message, 0)
	for {
		chunk, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			select {
			case <-emitDone:
			case <-ctx.Done():
			}
			return nil, err
		}
		if chunk == nil {
			continue
		}
		chunks = append(chunks, chunk)
	}
	if emitErr := <-emitDone; emitErr != nil {
		return nil, emitErr
	}
	if len(chunks) == 0 {
		return &schema.Message{Role: schema.Assistant, ToolCalls: toolCalls.calls}, nil
	}
	msg, err := schema.ConcatMessages(chunks)
	if err != nil {
		return nil, err
	}
	if len(toolCalls.calls) > 0 {
		msg.ToolCalls = toolCalls.calls
	}
	return msg, nil
}

// The reserved final model step must answer rather than schedule more tools.
type roundLimitedChatModel struct {
	model.ToolCallingChatModel
	modelName        string
	remaining        int
	maxRetries       int
	initialDelay     time.Duration
	contextLength    int
	outputTokens     int
	toolSchemaTokens int
}

func (m *roundLimitedChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.ToolCallingChatModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	schemaTokens, err := agentToolSchemaTokens(tools)
	if err != nil {
		return nil, err
	}
	return &roundLimitedChatModel{
		ToolCallingChatModel: bound,
		modelName:            m.modelName,
		remaining:            m.remaining,
		maxRetries:           m.maxRetries,
		initialDelay:         m.initialDelay,
		contextLength:        m.contextLength,
		outputTokens:         m.outputTokens,
		toolSchemaTokens:     schemaTokens,
	}, nil
}

// withSwappedModel returns a copy carrying a new underlying member model
// while preserving round accounting and retry configuration. Group failover
// uses it to rebind a freshly resolved member without resetting the
// tool-call budget the limiter has already spent.
func (m *roundLimitedChatModel) withSwappedModel(inner model.ToolCallingChatModel, modelName string) *roundLimitedChatModel {
	return &roundLimitedChatModel{
		ToolCallingChatModel: inner,
		modelName:            modelName,
		remaining:            m.remaining,
		maxRetries:           m.maxRetries,
		initialDelay:         m.initialDelay,
		contextLength:        m.contextLength,
		outputTokens:         m.outputTokens,
		toolSchemaTokens:     m.toolSchemaTokens,
	}
}

func (m *roundLimitedChatModel) roundOptions(opts []model.Option) []model.Option {
	if m.remaining <= 0 {
		opts = append(opts, model.WithToolChoice(schema.ToolChoiceForbidden))
	}
	m.remaining--
	return opts
}

func (m *roundLimitedChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	input = m.roundInput(input)
	input, fitErr := m.fitAnySearchInput(input)
	if fitErr != nil {
		return nil, fitErr
	}
	opts = m.roundOptions(opts)
	inner := m.modelForObservation(ctx)
	var response *schema.Message
	err := common.RetryWithBackoff(ctx, m.maxRetries, m.initialDelay, func() error {
		var err error
		response, err = inner.Generate(ctx, input, opts...)
		return err
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

func (m *roundLimitedChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	input = m.roundInput(input)
	input, fitErr := m.fitAnySearchInput(input)
	if fitErr != nil {
		return nil, fitErr
	}
	opts = m.roundOptions(opts)
	return retryChatModelStream(ctx, m.modelForObservation(ctx), input, opts, m.maxRetries, m.initialDelay)
}

// modelForObservation preserves the original model path when no Agent sink is installed.
func (m *roundLimitedChatModel) modelForObservation(ctx context.Context) model.ToolCallingChatModel {
	if !runtime.HasAgentNodeObserver(ctx) {
		return m.ToolCallingChatModel
	}
	return &observedAgentChatModel{ToolCallingChatModel: m.ToolCallingChatModel, modelName: m.modelName}
}

type observedAgentChatModel struct {
	model.ToolCallingChatModel
	modelName string
	attempt   uint32
}

func (m *observedAgentChatModel) begin(ctx context.Context) (context.Context, func(any, error)) {
	m.attempt++
	return runtime.ObserveAgentNode(ctx, "model:"+m.modelName, m.modelName, "ModelCall", m.attempt, map[string]any{"model": m.modelName})
}

func (m *observedAgentChatModel) Generate(ctx context.Context, input []*schema.Message, opts ...model.Option) (response *schema.Message, err error) {
	ctx, finish := m.begin(ctx)
	defer func() {
		if recovered := recover(); recovered != nil {
			finish(nil, fmt.Errorf("model panic: %v", recovered))
			panic(recovered)
		}
		finish(agentChatModelOutput(response), err)
	}()
	return m.ToolCallingChatModel.Generate(ctx, input, opts...)
}

func (m *observedAgentChatModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	ctx, finish := m.begin(ctx)
	defer func() {
		if recovered := recover(); recovered != nil {
			finish(nil, fmt.Errorf("model panic: %v", recovered))
			panic(recovered)
		}
	}()
	stream, err := m.ToolCallingChatModel.Stream(ctx, input, opts...)
	if err != nil {
		finish(nil, err)
		return nil, err
	}
	var mu sync.Mutex
	var chunks []any
	var lastChunk any
	truncated, completed := false, false
	complete := func(err error) {
		mu.Lock()
		if completed {
			mu.Unlock()
			return
		}
		completed = true
		output := map[string]any{"chunks": chunks, "last_chunk": lastChunk, "truncated": truncated}
		mu.Unlock()
		finish(output, err)
	}
	stopCancellation := context.AfterFunc(ctx, func() { complete(ctx.Err()) })
	return schema.StreamReaderWithConvert(stream, func(message *schema.Message) (*schema.Message, error) {
		if message != nil {
			snapshot, cut := common.AgentEventSnapshot(agentChatModelOutput(message))
			mu.Lock()
			if !completed {
				truncated = truncated || cut
				lastChunk = snapshot
				if len(chunks) < 64 {
					chunks = append(chunks, snapshot)
				} else {
					truncated = true
				}
			}
			mu.Unlock()
		}
		return message, nil
	}, schema.WithOnEOF(func() (any, error) { stopCancellation(); complete(ctx.Err()); return nil, io.EOF }), schema.WithErrWrapper(func(err error) error { stopCancellation(); complete(err); return err })), nil
}

func agentChatModelOutput(message *schema.Message) any {
	if message == nil {
		return nil
	}
	output := map[string]any{"content": message.Content, "thinking": message.ReasoningContent, "tool_calls": extractToolCalls(message)}
	if meta := message.ResponseMeta; meta != nil {
		output["finish_reason"] = meta.FinishReason
		if usage := meta.Usage; usage != nil {
			output["usage"] = map[string]any{"prompt_tokens": usage.PromptTokens, "completion_tokens": usage.CompletionTokens, "total_tokens": usage.TotalTokens}
		}
	}
	return output
}

// retryChatModelStream retries only before the first message reaches the
// caller, so a failed partial response is never replayed as duplicate output.
func retryChatModelStream(ctx context.Context, inner model.ToolCallingChatModel, input []*schema.Message, opts []model.Option, maxRetries int, initialDelay time.Duration) (*schema.StreamReader[*schema.Message], error) {
	if maxRetries <= 0 {
		return inner.Stream(ctx, input, opts...)
	}

	reader, writer := schema.Pipe[*schema.Message](1)
	go func() {
		defer writer.Close()
		emitted := false
		readerClosed := false
		err := common.RetryWithBackoff(ctx, maxRetries, initialDelay, func() error {
			emitted = false
			stream, err := inner.Stream(ctx, input, opts...)
			if err != nil {
				return err
			}
			defer stream.Close()
			for {
				message, err := stream.Recv()
				if errors.Is(err, io.EOF) {
					return nil
				}
				if err != nil {
					return err
				}
				if message == nil {
					continue
				}
				emitted = true
				if writer.Send(message, nil) {
					readerClosed = true
					return context.Canceled
				}
			}
		}, func(error) bool {
			return !emitted && !readerClosed
		})
		if err != nil {
			writer.Send(nil, err)
		}
	}()
	return reader, nil
}

func (m *roundLimitedChatModel) roundInput(input []*schema.Message) []*schema.Message {
	if m.remaining > 0 {
		return input
	}
	final := make([]*schema.Message, 0, len(input)+1)
	final = append(final, input...)
	return append(final, schema.SystemMessage("The configured tool-call budget is exhausted. Do not call any more tools. Produce your final answer using the evidence already collected. State any missing evidence or uncertainty; do not claim that unperformed searches were completed."))
}

// scanAllStreamForToolCall consumes the whole model response, then branches
// to the Tools node only when any streamed message contains a ToolCall. It
// must read to EOF because providers append the tool-call message at the end
// of the stream (see EinoChatModel.Stream), mirroring Python's
// async_chat_streamly_with_tools, which likewise consumes an entire SSE round
// before deciding. This keeps tool_choice=auto — a model may still answer
// directly when it decides no tool is needed.
//
// The checker runs synchronously inside the graph's main loop, so
// runEinoReActAgent starts emitAgentModelStreams before agent.Stream to keep
// thinking deltas streaming in real time while this function drains the
// round.
func scanAllStreamForToolCall(ctx context.Context, stream *schema.StreamReader[*schema.Message]) (bool, error) {
	defer stream.Close()

	hasToolCall := false
	var toolCallChunks []*schema.Message
	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			if collector, ok := ctx.Value(toolCallCollectorKey{}).(*toolCallCollector); ok && len(toolCallChunks) > 0 {
				// Indices restart each model turn; merge only this turn's deltas.
				message, err := schema.ConcatMessages(toolCallChunks)
				if err != nil {
					return false, err
				}
				collector.calls = append(collector.calls, message.ToolCalls...)
			}
			return hasToolCall, nil
		}
		if err != nil {
			return false, err
		}
		if msg != nil && len(msg.ToolCalls) > 0 {
			hasToolCall = true
			toolCallChunks = append(toolCallChunks, msg)
		}
	}
}

// buildAgentInputMessages assembles the Python-compatible Agent prompt: the
// configured history window followed by the current user prompt. The current
// in-flight user entry is excluded through SnapshotPriorHistory, because the
// canvas service appends it to state before invoking the workflow. Uploaded
// files from sys.files are folded into that user prompt (file texts merged,
// images attached as multi-modal content parts).
func buildAgentInputMessages(ctx context.Context, p AgentParam) []*schema.Message {
	var state *runtime.CanvasState
	if s, err := runtime.GetStateFromContext(ctx); err == nil && s != nil {
		state = s
	}
	// Inject sys.files uploads into the current user message, mirroring
	// the LLM component (llm.go) and Python's Agent._prepare_prompt_variables
	// delegation to LLMBundle. Uploaded files land in state.Sys["files"]
	// (service/agent.go) as data:image URIs / parsed text; without this
	// step a vision agent never sees the attached image. File texts merge
	// into the user prompt; images become multi-modal content parts.
	// The {sys.files} placeholder, when present, has already been resolved
	// by ResolveTemplate upstream in invokeNow, so injection here is
	// unconditional — same effective behavior as the LLM component.
	userText := p.UserPrompt
	var images []string
	if state != nil {
		var texts []string
		texts, images = collectSysFiles(state)
		if len(texts) > 0 {
			joined := strings.Join(texts, "\n\n")
			if userText != "" {
				userText += "\n\n" + joined
			} else {
				userText = joined
			}
		}
	}
	images = dedupStrings(append(images, p.visualFiles...))
	current := schema.Message{Role: schema.User, Content: userText}
	if len(images) > 0 {
		current = userMessageWithImages(userText, images)
	}
	messages := []schema.Message{}
	if p.MessageHistoryWindowSize > 0 && state != nil {
		// Python takes the last 2*N entries from history, which already
		// contains the current user input, and then removes that final
		// entry before formatting the configured prompt.
		priorLimit := p.MessageHistoryWindowSize*2 - 1
		messages = prependHistory(messages, state.SnapshotPriorHistory(), priorLimit)
	}
	if len(messages) > 0 && messages[len(messages)-1].Role == current.Role {
		messages[len(messages)-1] = current
	} else {
		messages = append(messages, current)
	}

	input := make([]*schema.Message, len(messages))
	for i := range messages {
		input[i] = &messages[i]
	}
	return input
}

func resolveAgentVisualFiles(state *runtime.CanvasState, variable string) ([]string, error) {
	variable = strings.TrimSpace(variable)
	if variable == "" {
		return nil, nil
	}
	if state == nil {
		return nil, fmt.Errorf("canvas state is required for %q", variable)
	}
	value, err := state.GetVar(variable)
	if err != nil {
		return nil, err
	}
	if value == nil {
		return nil, nil
	}
	var files []string
	switch v := value.(type) {
	case string:
		files = []string{v}
	case []string:
		files = v
	case []any:
		files = make([]string, 0, len(v))
		for _, item := range v {
			file, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("%q must resolve to a string or string array", variable)
			}
			files = append(files, file)
		}
	default:
		return nil, fmt.Errorf("%q must resolve to a string or string array, got %T", variable, value)
	}
	return extractDataImages(files), nil
}

func emitAgentModelStreams(ctx context.Context, future react.MessageFuture, cite bool, holdContent bool) <-chan error {
	done := make(chan error, 1)
	go func() {
		var firstErr error
		iter := future.GetMessageStreams()
		for {
			msgStream, hasNext, err := iter.Next()
			if err != nil {
				firstErr = err
				break
			}
			if !hasNext {
				break
			}
			if msgStream == nil {
				continue
			}
			for {
				msg, err := msgStream.Recv()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					if firstErr == nil {
						firstErr = err
					}
					break
				}
				if msg == nil {
					continue
				}
				if msg.Role == schema.Tool {
					recordArtifactsFromToolMessage(ctx, msg)
					continue
				}
				if msg.Role != "" && msg.Role != schema.Assistant {
					continue
				}
				if msg.Content == "" && msg.ReasoningContent == "" {
					continue
				}
				// Retrieval tools can add chunks during this call. Hold the first
				// answer until we know whether citation grounding will run.
				if cite {
					continue
				}
				if runtime.AgentMessageEventsEmitted(ctx) && !runtime.HasDeferredAgentMessageSink(ctx) {
					continue
				}
				content := msg.Content
				if holdContent {
					// Structured outputs are normalized (fence-stripped) after the
					// model finishes. Do not stream the raw body; invokeNow emits
					// the cleaned content once so SSE matches outputs["content"].
					content = ""
				}
				if content == "" && msg.ReasoningContent == "" {
					continue
				}
				runtime.EmitAgentMessage(ctx, content, msg.ReasoningContent)
			}
			msgStream.Close()
		}
		done <- firstErr
	}()
	return done
}

// addToolCallMemory summarizes the tool calls observed in msg via
// a small LLM call and returns a one-line history entry. Mirrors
// Python's `add_memory(user, assist, func_name, params, results,
// user_defined_prompt)` — the LLM condenses the tool usage into a
// short, memory-worthy sentence.
//
// When the LLM call fails or there are no tool calls, the function
// returns ("", nil) and the caller skips appending to history.
func addToolCallMemory(ctx context.Context, db *gorm.DB, p AgentParam, msg *schema.Message) (string, error) {
	calls := extractToolCalls(msg)
	if len(calls) == 0 {
		return "", nil
	}
	// Format a compact summary of the calls.
	var callsDesc strings.Builder
	for i, c := range calls {
		if i > 0 {
			callsDesc.WriteString("; ")
		}
		fmt.Fprintf(&callsDesc, "%s(%v)", c["name"], c["arguments"])
	}
	system := "You are a memory summarizer. Given a list of tool calls the assistant just made, output ONE short sentence (max 30 words) describing what the assistant did, suitable for a future-turn conversation history. Output ONLY the sentence, no preamble, no quotes."
	user := "Tool calls: " + callsDesc.String()
	inv := getDefaultChatInvoker()
	resp, err := inv.Invoke(ctx, db, ChatInvokeRequest{
		Driver:    p.Driver,
		ModelName: p.ModelID,
		APIKey:    p.APIKey,
		BaseURL:   p.BaseURL,
		Messages: []schema.Message{
			{Role: schema.System, Content: system},
			{Role: schema.User, Content: user},
		},
		TopP: p.TopP,
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Content), nil
}

// citationGroundingMarkerRe matches canonical [ID:…] / [ID: …] markers that
// the grounding call is asked to insert. IDs may be numeric or non-numeric
// (e.g. "simple-0", "ck-1"). Used only to decide whether a grounding
// response still has answer text after the markers are removed. The ID:
// prefix is required so bare brackets like [2026] are not treated as markers.
// The id cannot contain "[", matching citationGroundingMarkerCaptureRe: an
// unclosed [ID: must not be stripped together with the text up to a later ].
var citationGroundingMarkerRe = regexp.MustCompile(`\[ID:\s*[^\[\]]+\]`)

// citationGroundingHasSubstantiveText reports whether s contains any
// non-whitespace text once citation markers are stripped. Marker-only
// responses such as "[ID:0] [ID:1]" must not replace the first-pass answer.
func citationGroundingHasSubstantiveText(s string) bool {
	stripped := citationGroundingMarkerRe.ReplaceAllString(s, "")
	return strings.TrimSpace(stripped) != ""
}

// applyCitationGrounding is the post-stream citation grounding
// call. It reads the chunks recorded in state.Retrieval["chunks"]
// (populated by the Retrieval tool), renders
// prompts.CitationPlusPrompt, and makes a second LLM call asking
// the model to insert [ID:N] tags into the assistant's final
// content.
//
// Streams grounded deltas when the invoker supports streaming. Returns the
// original content when no chunks are available or the call fails before
// emitting anything. Marker-only grounding responses fall back to the
// original answer; if invalid deltas were already streamed, an error is
// returned so the caller does not append the first-pass text afterward.
func applyCitationGrounding(ctx context.Context, db *gorm.DB, p AgentParam, content string, chunks []prompts.CitationSource) (string, error) {
	if !p.Cite {
		return content, nil
	}
	if len(chunks) == 0 {
		return content, nil
	}
	if strings.TrimSpace(content) == "" {
		return content, nil
	}
	systemPrompt, ids := prompts.CitationPlusPrompt(chunks)
	inv := getDefaultChatInvoker()
	req := ChatInvokeRequest{
		Driver:    p.Driver,
		ModelName: p.ModelID,
		APIKey:    p.APIKey,
		BaseURL:   p.BaseURL,
		Messages: []schema.Message{
			{Role: schema.System, Content: systemPrompt},
			{Role: schema.User, Content: content},
		},
		TopP: p.TopP,
	}
	var resp *ChatInvokeResponse
	var err error
	emittedVisible := false
	var leadingWhitespace strings.Builder
	emitting := false
	emitContent := func(text string) error {
		if text == "" {
			return nil
		}
		if !emitting {
			leadingWhitespace.WriteString(text)
			if strings.TrimSpace(leadingWhitespace.String()) == "" {
				return nil
			}
			text = leadingWhitespace.String()
			emitting = true
		}
		emittedVisible = true
		runtime.EmitAgentMessage(ctx, text, "")
		return nil
	}
	if streamer, ok := inv.(chat.StreamingInvoker); ok {
		streamFilter := newCitationMarkerStreamFilter(ids)
		resp, err = streamer.Stream(ctx, db, req, func(delta string, isThink bool) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if isThink || delta == "" {
				return nil
			}
			// Structured output is normalized once after grounding. Streaming
			// these deltas would duplicate that final emission, and the raw
			// chunks would not match the cleaned content.
			if len(p.OutputStructure) > 0 {
				return nil
			}
			return emitContent(streamFilter.Push(delta))
		})
		if err == nil {
			if flushErr := emitContent(streamFilter.Flush()); flushErr != nil {
				err = flushErr
			}
		}
	} else {
		resp, err = inv.Invoke(ctx, db, req)
	}
	if err != nil {
		// Grounding is best-effort. Return the original content
		// so the message still flows; the caller can decide
		// whether to surface the error.
		return content, err
	}
	if resp == nil {
		return content, fmt.Errorf("citation grounding returned no response")
	}
	grounded := filterCitationMarkers(resp.Content, ids)
	if strings.TrimSpace(grounded) == "" {
		return content, nil
	}
	// Marker-only grounding must not silently replace the first-pass answer
	// (#20613). Non-stream (or stream that never emitted) can fall back.
	// Once invalid deltas have already been streamed, surface an error so the
	// caller does not append the original answer after the bad markers.
	if !citationGroundingHasSubstantiveText(grounded) {
		if emittedVisible {
			return content, fmt.Errorf("citation grounding returned markers without answer text")
		}
		return content, nil
	}
	return grounded, nil
}

// chunksFromState extracts the recorded retrieval chunks from
// the canvas state in ctx. Returns nil when the state or the
// chunks key is absent / empty. The returned slice is shaped
// for prompts.CitationSource — the grounding renderer.
func chunksFromState(ctx context.Context) []prompts.CitationSource {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return nil
	}
	raw := state.GetRetrievalChunks()
	if len(raw) == 0 {
		return nil
	}
	out := make([]prompts.CitationSource, 0, len(raw))
	for _, m := range raw {
		id, _ := m["id"].(string)
		content, _ := m["content"].(string)
		if id == "" || content == "" {
			continue
		}
		out = append(out, prompts.CitationSource{ID: id, Content: content})
	}
	return out
}

// GetInputForm aggregates the Agent's own user-callable parameters with each
// sub-tool's input form. Mirrors Python's `Agent.get_input_form`, which
// returns a flat field-definition map keyed by input name.
//
// Today the sub-tool input forms are aggregated via an optional
// `InputForm() map[string]any` method on the eino tool (when tools
// implement it); tools that don't expose a structured input form
// are skipped silently.
func (c *AgentComponent) GetInputForm() map[string]any {
	out := extractAgentPromptInputForm(c.param.SystemPrompt, c.param.UserPrompt)
	// GetInputForm is metadata introspection outside a Canvas run and its
	// interface has no context. Runtime tool construction uses the run ctx in
	// runEinoReActAgent above.
	metadataCtx := context.Background()
	tools, err := buildAgentTools(metadataCtx, c.param)
	if err != nil {
		return out
	}
	for _, t := range tools {
		info, ierr := t.Info(metadataCtx)
		name := ""
		if ierr == nil && info != nil {
			name = info.Name
		}
		if name == "" {
			continue
		}
		if formGetter, ok := unwrapAgentTool(t).(interface{ InputForm() map[string]any }); ok {
			out[name] = formGetter.InputForm()
		}
	}
	return out
}

func extractAgentPromptInputForm(systemPrompt, userPrompt string) map[string]any {
	out := map[string]any{}
	seen := map[string]struct{}{}
	matches := append(runtime.VarRefPattern.FindAllStringSubmatch(systemPrompt, -1), runtime.VarRefPattern.FindAllStringSubmatch(userPrompt, -1)...)
	for _, match := range matches {
		if len(match) < 2 {
			continue
		}
		key := strings.TrimSpace(match[1])
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out[key] = map[string]any{
			"type":     "line",
			"name":     key,
			"optional": false,
		}
	}
	return out
}

func sortedAgentPromptInputKeys(systemPrompt, userPrompt string) []string {
	form := extractAgentPromptInputForm(systemPrompt, userPrompt)
	keys := make([]string, 0, len(form))
	for key := range form {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// Reset calls Reset on every sub-tool that implements the Resetter
// interface. Mirrors Python's per-tool reset() — useful for clearing
// per-invocation state (caches, scratch buffers) between calls.
func (c *AgentComponent) Reset() {
	// Reset is a context-free lifecycle hook and does not execute a tool.
	// Runtime tool construction receives the Canvas run context.
	tools, err := buildAgentTools(context.Background(), c.param)
	if err != nil {
		return
	}
	for _, t := range tools {
		if r, ok := unwrapAgentTool(t).(interface{ Reset() }); ok {
			r.Reset()
		}
	}
}

// optimizeMultiTurnQuestion asks the LLM to rephrase the current user
// prompt into a self-contained question that doesn't require the
// conversation history to understand. Mirrors Python's `full_question`
// LLM pass.
//
// Returns the original prompt unchanged if:
//   - history has < 2 entries (no prior turns to fold in)
//   - the rephrase LLM call fails
//
// Window defaults to AgentParam.OptimizeHistoryWindow (3) when zero.
func optimizeMultiTurnQuestion(ctx context.Context, db *gorm.DB, p AgentParam, history []map[string]any) (string, error) {
	window := p.OptimizeHistoryWindow
	if window <= 0 {
		window = 3
	}
	if len(history) < 2 {
		return "", nil
	}
	start := 0
	if len(history) > window {
		start = len(history) - window
	}
	var histBuf strings.Builder
	for i := start; i < len(history); i++ {
		e := history[i]
		role, _ := e["role"].(string)
		content, _ := e["content"].(string)
		if role == "" || content == "" {
			continue
		}
		fmt.Fprintf(&histBuf, "%s: %s\n", role, content)
	}
	if histBuf.Len() == 0 {
		return "", nil
	}
	system := "You are a question rephraser. Given conversation history and the user's latest input, rewrite the latest input as a self-contained question that does not require the history to understand. Output ONLY the rephrased question, no preamble, no quotes."
	user := "Conversation history:\n" + histBuf.String() + "\n\nUser's latest input:\n" + p.UserPrompt
	inv := getDefaultChatInvoker()
	resp, err := inv.Invoke(ctx, db, ChatInvokeRequest{
		Driver:    p.Driver,
		ModelName: p.ModelID,
		APIKey:    p.APIKey,
		BaseURL:   p.BaseURL,
		Messages: []schema.Message{
			{Role: schema.System, Content: system},
			{Role: schema.User, Content: user},
		},
		TopP: p.TopP,
	})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp.Content), nil
}

// AgentToolSpec is one canvas tool occurrence: the agent-visible (or
// component) name plus its own constructor params. Keeping params per
// occurrence matters when several DSL nodes share a component name — a
// name-keyed map would let only the last configuration survive.
type AgentToolSpec struct {
	Name   string
	Params map[string]any
}

func hasCodeExecTool(names []string) bool {
	for _, name := range names {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "codeexec", "code_exec", "execute_code":
			return true
		}
	}
	return false
}

func buildAgentTools(ctx context.Context, p AgentParam) ([]einotool.BaseTool, error) {
	specs := p.ToolSpecs
	if len(specs) == 0 && len(p.Tools) > 0 {
		specs = make([]AgentToolSpec, len(p.Tools))
		for i, name := range p.Tools {
			specs[i] = AgentToolSpec{Name: name}
		}
	}
	// Each spec builds one tool with its own params; toolSignatures keeps the
	// effective constructor params so dedupe can compare real configuration
	// (Retrieval defaults, ExeSQL connection details, ...) instead of the
	// model-facing ToolInfo, which omits most of it.
	tools := make([]einotool.BaseTool, 0, len(specs))
	toolSignatures := make([][]byte, 0, len(specs))
	for _, spec := range specs {
		params := spec.Params
		if params == nil {
			params = agenttool.ResolveParams(spec.Name, p.ToolParams)
		}
		t, err := agenttool.BuildByName(spec.Name, params)
		if err != nil {
			return nil, err
		}
		sig, err := json.Marshal(map[string]any{"params": params})
		if err != nil {
			return nil, fmt.Errorf("agent tool signature: %w", err)
		}
		tools = append(tools, t)
		toolSignatures = append(toolSignatures, sig)
	}
	mcpTools, err := buildAgentMCPTools(ctx, dao.DB, p.MCP, p.ToolTimeout)
	if err != nil {
		return nil, err
	}
	for _, t := range mcpTools {
		tools = append(tools, t)
		toolSignatures = append(toolSignatures, nil) // signature falls back to ToolInfo
	}
	toolNames := make(map[string]struct{}, len(tools)+len(p.SubAgents))
	toolSigs := make([][]byte, 0, len(tools))
	var deduped []einotool.BaseTool
	for i, tool := range tools {
		info, err := tool.Info(ctx)
		if err != nil {
			return nil, fmt.Errorf("agent tool info: %w", err)
		}
		if info == nil || strings.TrimSpace(info.Name) == "" {
			return nil, fmt.Errorf("agent tool info: missing name")
		}
		sig := toolSignatures[i]
		if sig == nil {
			sig, err = json.Marshal(info)
			if err != nil {
				return nil, fmt.Errorf("agent tool info: marshal: %w", err)
			}
		}
		name := info.Name
		if _, exists := toolNames[name]; exists {
			// A previously renamed duplicate also counts as identical: an
			// A/B/B sequence must not rename the second B again.
			identical := false
			for _, prevSig := range toolSigs {
				if bytes.Equal(prevSig, sig) {
					identical = true
					break
				}
			}
			if identical {
				// Identical tool definition registered more than once (e.g.
				// agent-level tools and canvas nodes). The model cannot
				// distinguish them, so keep the first occurrence.
				common.Warn("agent: dropping identical duplicate tool", zap.String("name", name))
				continue
			}
			// Same name but different configuration: assign a unique name
			// rather than silently dropping the second definition.
			name = uniqueAgentToolName(name, toolNames)
			common.Warn("agent: renamed tool with duplicate name to keep distinct configuration",
				zap.String("original", info.Name), zap.String("assigned", name))
		}
		toolNames[name] = struct{}{}
		toolSigs = append(toolSigs, sig)
		if name != info.Name {
			deduped = append(deduped, wrapRenamedTool(tool, name))
		} else {
			deduped = append(deduped, tool)
		}
	}
	for _, subAgent := range p.SubAgents {
		name := uniqueAgentToolName(subAgent.Name, toolNames)
		toolNames[name] = struct{}{}
		deduped = append(deduped, &subAgentTool{name: name, spec: subAgent})
	}
	return deduped, nil
}

// indexedToolNameAliases lets the model call an indexed tool by its bare
// name. MCP tools are exposed as <name>_<index> so that equally named tools
// from different servers stay distinct, but models often call the bare
// <name> they read in the prompt. Without an alias the eino ToolsNode fails
// the whole run with "tool ... not found". A bare name is aliased only when
// it is not itself a tool and exactly one <name>_<digits> tool matches it;
// ambiguous names stay unresolved.
func indexedToolNameAliases(ctx context.Context, tools []einotool.BaseTool) (map[string]compose.ToolAliasConfig, error) {
	names := make(map[string]struct{}, len(tools))
	candidates := make(map[string][]string)
	for _, tool := range tools {
		info, err := tool.Info(ctx)
		if err != nil {
			return nil, fmt.Errorf("agent tool info: %w", err)
		}
		names[info.Name] = struct{}{}
		if base, ok := indexedToolBaseName(info.Name); ok {
			candidates[base] = append(candidates[base], info.Name)
		}
	}
	var aliases map[string]compose.ToolAliasConfig
	for base, matches := range candidates {
		if _, exists := names[base]; exists || len(matches) != 1 {
			continue
		}
		if aliases == nil {
			aliases = make(map[string]compose.ToolAliasConfig)
		}
		aliases[matches[0]] = compose.ToolAliasConfig{NameAliases: []string{base}}
	}
	return aliases, nil
}

// indexedToolBaseName splits "<base>_<digits>" and returns base.
func indexedToolBaseName(name string) (string, bool) {
	i := strings.LastIndexByte(name, '_')
	if i <= 0 || i == len(name)-1 {
		return "", false
	}
	for _, r := range name[i+1:] {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return name[:i], true
}

// wrapRenamedTool returns a tool whose Info advertises the assigned unique
// name while preserving all underlying Eino execution interfaces
// (Invokable, Streamable, EnhancedInvokable, EnhancedStreamable).
func wrapRenamedTool(tool einotool.BaseTool, name string) einotool.BaseTool {
	if t, ok := tool.(einotool.EnhancedStreamableTool); ok {
		return &renamedEnhancedStreamableTool{EnhancedStreamableTool: t, name: name}
	}
	if t, ok := tool.(einotool.EnhancedInvokableTool); ok {
		return &renamedEnhancedInvokableTool{EnhancedInvokableTool: t, name: name}
	}
	if t, ok := tool.(einotool.StreamableTool); ok {
		return &renamedStreamableTool{StreamableTool: t, name: name}
	}
	if t, ok := tool.(einotool.InvokableTool); ok {
		return &renamedInvokableTool{InvokableTool: t, name: name}
	}
	return &renamedTool{BaseTool: tool, name: name}
}

type renamedInvokableTool struct {
	einotool.InvokableTool
	name string
}

func (t *renamedInvokableTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return renamedToolInfo(ctx, t.InvokableTool, t.name)
}

type renamedStreamableTool struct {
	einotool.StreamableTool
	name string
}

func (t *renamedStreamableTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return renamedToolInfo(ctx, t.StreamableTool, t.name)
}

type renamedEnhancedInvokableTool struct {
	einotool.EnhancedInvokableTool
	name string
}

func (t *renamedEnhancedInvokableTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return renamedToolInfo(ctx, t.EnhancedInvokableTool, t.name)
}

type renamedEnhancedStreamableTool struct {
	einotool.EnhancedStreamableTool
	name string
}

func (t *renamedEnhancedStreamableTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return renamedToolInfo(ctx, t.EnhancedStreamableTool, t.name)
}

type renamedTool struct {
	einotool.BaseTool
	name string
}

func (t *renamedTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return renamedToolInfo(ctx, t.BaseTool, t.name)
}

// Unwrap exposes the underlying tool so capability assertions such as
// ReferenceBuilder, InputForm, and Reset still see the wrapped methods; the
// embedding wrapper only overrides Info and would otherwise hide them.
func (t *renamedInvokableTool) Unwrap() einotool.BaseTool         { return t.InvokableTool }
func (t *renamedStreamableTool) Unwrap() einotool.BaseTool        { return t.StreamableTool }
func (t *renamedEnhancedInvokableTool) Unwrap() einotool.BaseTool { return t.EnhancedInvokableTool }
func (t *renamedEnhancedStreamableTool) Unwrap() einotool.BaseTool {
	return t.EnhancedStreamableTool
}
func (t *renamedTool) Unwrap() einotool.BaseTool { return t.BaseTool }

// unwrapAgentTool peels rename wrappers so optional interfaces implemented by
// the underlying tool remain visible to callers.
func unwrapAgentTool(t einotool.BaseTool) einotool.BaseTool {
	for {
		u, ok := t.(interface{ Unwrap() einotool.BaseTool })
		if !ok {
			return t
		}
		t = u.Unwrap()
	}
}

func renamedToolInfo(ctx context.Context, tool einotool.BaseTool, name string) (*schema.ToolInfo, error) {
	info, err := tool.Info(ctx)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, nil
	}
	renamed := *info
	renamed.Name = name
	return &renamed, nil
}

type subAgentTool struct {
	name string
	spec SubAgentTool
}

func (t *subAgentTool) Info(_ context.Context) (*schema.ToolInfo, error) {
	params := map[string]*schema.ParameterInfo{
		"user_prompt": {
			Type:     schema.String,
			Desc:     agentUserPromptSchemaDefault,
			Required: true,
		},
		"reasoning": {
			Type:     schema.String,
			Desc:     "Supervisor's reasoning for choosing this agent. Explain why this agent is being invoked and what is expected of it.",
			Required: true,
		},
		"context": {
			Type:     schema.String,
			Desc:     "All relevant background information, prior facts, decisions, and state needed by the agent to solve the current query.",
			Required: true,
		},
	}
	name := t.name
	if name == "" {
		name = normalizeAgentToolName(t.spec.Name)
	}
	return &schema.ToolInfo{
		Name:        name,
		Desc:        subAgentToolDescription(t.spec),
		ParamsOneOf: schema.NewParamsOneOfByParams(params),
	}, nil
}

type subAgentDepthKey struct{}

func subAgentDepth(ctx context.Context) int {
	if v, ok := ctx.Value(subAgentDepthKey{}).(int); ok {
		return v
	}
	return 0
}

func (t *subAgentTool) InvokableRun(ctx context.Context, argsJSON string, _ ...einotool.Option) (string, error) {
	depth := subAgentDepth(ctx)
	if depth >= maxSubAgentDepth {
		return "", fmt.Errorf("sub-agent tool %q: max nesting depth (%d) exceeded", normalizeAgentToolName(t.spec.Name), maxSubAgentDepth)
	}

	ctx = context.WithValue(ctx, subAgentDepthKey{}, depth+1)

	inputs := map[string]any{}
	if strings.TrimSpace(argsJSON) != "" {
		if err := json.Unmarshal([]byte(argsJSON), &inputs); err != nil {
			return "", fmt.Errorf("sub-agent tool %q: decode arguments: %w", normalizeAgentToolName(t.spec.Name), err)
		}
	}

	out, err := NewAgentComponent(t.spec.Param).Invoke(ctx, dao.DB, inputs)
	if err != nil {
		return "", fmt.Errorf("sub-agent tool %q: %w", normalizeAgentToolName(t.spec.Name), err)
	}
	if content, ok := out["content"].(string); ok {
		return content, nil
	}
	payload, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("sub-agent tool %q: encode output: %w", normalizeAgentToolName(t.spec.Name), err)
	}
	return string(payload), nil
}

func subAgentToolDescription(spec SubAgentTool) string {
	if strings.TrimSpace(spec.Description) != "" {
		return strings.TrimSpace(spec.Description)
	}
	if strings.TrimSpace(spec.Param.Description) != "" {
		return strings.TrimSpace(spec.Param.Description)
	}
	return "This is an agent for a specific task."
}

func uniqueAgentToolName(name string, used map[string]struct{}) string {
	base := normalizeAgentToolName(name)
	if _, exists := used[base]; !exists {
		return base
	}
	for n := 2; ; n++ {
		candidate := fmt.Sprintf("%s_%d", base, n)
		if _, exists := used[candidate]; !exists {
			return candidate
		}
	}
}

func normalizeAgentToolName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "agent"
	}

	var b strings.Builder
	lastSeparator := false
	for _, r := range name {
		valid := r == '_' || r == '-' ||
			(r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9')
		if valid {
			b.WriteRune(r)
			lastSeparator = false
			continue
		}
		if !lastSeparator {
			b.WriteByte('_')
			lastSeparator = true
		}
	}

	out := strings.Trim(b.String(), "_-")
	if out == "" {
		return "agent"
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "agent_" + out
	}
	return out
}

// NewAgentComponent builds an AgentComponent from raw params.
func NewAgentComponent(p AgentParam) *AgentComponent {
	if p.MaxRounds <= 0 {
		// Keep the Python Agent default (AgentParam.max_rounds = 5).
		p.MaxRounds = 5
	}
	return &AgentComponent{param: p}
}

// Name returns the registered component name.
func (c *AgentComponent) Name() string { return "Agent" }

// Invoke either returns a lazy Agent stream for a direct downstream Message,
// or executes the Agent eagerly for all other graph shapes. The mode is a
// compile-time canvas decision carried through context, not a DSL parameter.
func (c *AgentComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	if runtime.ComponentExecutionOptionsFromContext(ctx).DeferAgentToMessage {
		// Preserve the Agent-class duration installed by the node wrapper, then
		// start a fresh deadline when Message opens the lazy stream.
		timeout := defaultAgentDeferredTimeout
		if deadline, ok := ctx.Deadline(); ok {
			if remaining := time.Until(deadline); remaining > 0 {
				timeout = remaining
			}
		}
		deferred := &runtime.DeferredStream{
			Open: func(openCtx context.Context, sink runtime.AgentDeltaSink) (map[string]any, error) {
				agentCtx, cancel := context.WithTimeout(openCtx, timeout)
				defer cancel()
				return c.invokeNow(runtime.WithAgentDeltaSink(agentCtx, sink), db, inputs)
			},
		}
		return map[string]any{"content": deferred}, nil
	}
	return c.invokeNow(ctx, db, inputs)
}

// invokeNow contains the original eager Agent execution path. Deferred
// Message consumption calls this function later with an invocation-local
// delta sink, so the same ReAct/citation/tool behavior is reused once.
func (c *AgentComponent) invokeNow(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	runtime.ResetAgentMessageEmission(ctx)
	defer runtime.FinalizeAgentMessage(ctx)

	p := mergeAgentParam(c.param, inputs)
	p.toolInvocations = &toolInvocationRecorder{}
	originalModelID := p.ModelID
	hasRuntimeUserPrompt := false
	if v, ok := stringFrom(inputs, "user_prompt"); ok {
		hasRuntimeUserPrompt = !shouldFallbackToSysQuery(v)
	}

	var err error
	preDriver, preKey, preURL := p.Driver, p.APIKey, p.BaseURL
	p.ModelID, p.Driver, p.APIKey, p.BaseURL, p.memberModelID, err = resolveChatModelRef(ctx, db, p.ModelID, p.Driver, p.APIKey, p.BaseURL)
	if err != nil {
		return nil, err
	}

	var state *runtime.CanvasState
	if s, err := runtime.GetStateFromContext(ctx); err == nil && s != nil {
		state = s
		if inputs["_ERROR"] == "No dataset is selected." {
			return map[string]any{"content": "No dataset is selected."}, nil
		}
		if resolved, rerr := runtime.ResolveTemplate(p.SystemPrompt, state); rerr != nil {
			return nil, rerr
		} else {
			p.SystemPrompt = resolved
		}
		if resolved, rerr := runtime.ResolveTemplate(p.UserPrompt, state); rerr != nil {
			return nil, rerr
		} else {
			p.UserPrompt = resolved
		}
	}
	tenantID := ""
	if state != nil {
		tenantID, _ = state.GetSysString("tenant_id")
	}
	if _, isGroup := common.ParseGroupModelRef(originalModelID); isGroup {
		p.modelGroup = &agentModelGroup{
			modelRef: originalModelID,
			tenantID: tenantID,
			db:       db,
			driver:   preDriver,
			apiKey:   preKey,
			baseURL:  preURL,
		}
	}
	p.contextLength = modelcontext.ResolveModelContentLength(ctx, db, tenantID, originalModelID, p.Driver, p.ModelID)
	p.visualFiles, err = resolveAgentVisualFiles(state, p.VisualFilesVar)
	if err != nil {
		return nil, fmt.Errorf("Agent: resolve visual_files_var: %w", err)
	}
	var imageFiles []string
	if state != nil {
		_, imageFiles = collectSysFiles(state)
	}
	imageFiles = append(imageFiles, p.visualFiles...)
	if err := rejectUnsupportedImageFiles(ctx, db, imageFiles, originalModelID, p.ModelID); err != nil {
		return nil, err
	}
	if hasRuntimeUserPrompt {
		p.UserPrompt = formatAgentRuntimePrompt(inputs, p.UserPrompt)
	} else if shouldFallbackToSysQuery(p.UserPrompt) && strings.TrimSpace(p.SystemPrompt) == "" && state != nil {
		if query, ok := stringFromState(state, "query"); ok {
			p.UserPrompt = query
		}
	}
	if len(p.OutputStructure) > 0 {
		keySource := p.OutputStructure
		if props, ok := p.OutputStructure["properties"].(map[string]any); ok && len(props) > 0 {
			keySource = props
		}
		keys := make([]string, 0, len(keySource))
		for key := range keySource {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		p.SystemPrompt = appendPromptText(p.SystemPrompt, "Return your final answer as a single valid JSON object containing these keys: "+strings.Join(keys, ", ")+". Do not include markdown fences or prose outside the JSON object.")
	}

	if p.ModelID == "" {
		return nil, &ParamError{Field: "model_id", Reason: "required"}
	}
	if p.UserPrompt == "" && p.SystemPrompt == "" {
		return nil, &ParamError{Field: "user_prompt", Reason: "at least one of user_prompt or system_prompt must be set"}
	}
	// v1 fixtures sometimes ship only a system prompt. Fall back to
	// using the system text as the user message so the underlying
	// chat call still has something to send to the model.
	if p.UserPrompt == "" {
		p.UserPrompt = p.SystemPrompt
	}

	// Multi-turn conversation optimization. When the canvas state
	// carries prior history and OptimizeMultiTurn is enabled
	// explicitly, rephrase the user prompt into a self-contained question via
	// a dedicated LLM call. The rephrased prompt is what the Agent runner
	// actually consumes.
	if p.OptimizeMultiTurn {
		if state, sErr := runtime.GetStateFromContext(ctx); sErr == nil && state != nil {
			if rephrased, err := optimizeMultiTurnQuestion(ctx, db, p, state.SnapshotPriorHistory()); err == nil && rephrased != "" {
				p.UserPrompt = rephrased
			}
		}
	}

	ctx = prepareArtifactCollector(ctx)
	msg, err := agentRunner(ctx, p)
	// Tool-call memory summarization. After the ReAct loop
	// completes, summarize the tool calls via an LLM and append to
	// the canvas state's Memory. Conversation History is reserved for
	// actual user/assistant turns maintained by the canvas service.
	if err == nil && msg != nil {
		if state, sErr := runtime.GetStateFromContext(ctx); sErr == nil && state != nil {
			if summary, sErr2 := addToolCallMemory(ctx, db, p, msg); sErr2 == nil && summary != "" {
				state.AppendMemory(p.UserPrompt, msg.Content, summary)
			}
		}
	}
	if err != nil {
		invocations := p.toolInvocations.snapshot()
		// Only step exhaustion is an _ERROR output. Model/tool failures must
		// stop execution before downstream nodes read an absent content output.
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, compose.ErrExceedMaxSteps) {
			if len(invocations) > 0 {
				return map[string]any{"tool_invocations": invocations}, fmt.Errorf("component: Agent.Invoke: %w", err)
			}
			return nil, fmt.Errorf("component: Agent.Invoke: %w", err)
		}
		out := map[string]any{"_ERROR": "**ERROR**: " + runtime.MarkdownSafeErrorText(err)}
		if len(invocations) > 0 {
			out["tool_invocations"] = invocations
		}
		return out, nil
	}
	// Post-stream citation grounding. When Cite is enabled and
	// the canvas state has recorded retrieval chunks (populated
	// by the Retrieval tool during the ReAct loop), make a second
	// LLM call to insert [ID:N] tags into the final content. The
	// grounding call is best-effort until it emits a visible delta. An
	// interrupted citation stream must not be followed by the first answer.
	// Diagnostic sentinel (temporary — see plan): log the post-
	// agentRunner state right before the `msg.Content` deref so a
	// subsequent panic shows whether the agent returned (nil, nil).
	if msg == nil {
		common.Debug("agent.Invoke: msg is NIL after agentRunner",
			zap.String("driver", p.Driver),
			zap.String("modelID", p.ModelID),
			zap.Int("userPrompt_len", len(p.UserPrompt)),
			zap.Error(err))
		return nil, fmt.Errorf("component: Agent.Invoke: agent runner returned nil message (driver=%q modelID=%q): %w", p.Driver, p.ModelID, err)
	}
	common.Debug("agent.Invoke: msg OK",
		zap.String("driver", p.Driver),
		zap.String("modelID", p.ModelID),
		zap.Int("content_len", len(msg.Content)))
	content := msg.Content
	thinking := msg.ReasoningContent

	var groundingStatus string
	if p.Cite {
		chunks := limitCitationSources(chunksFromState(ctx), citationGroundingSourceTokenBudget)
		if len(chunks) == 0 {
			groundingStatus = "no_chunks"
		} else {
			grounded, gErr := applyCitationGrounding(ctx, db, p, content, chunks)
			if gErr == nil && grounded != content {
				content = grounded
				groundingStatus = "applied"
			} else if gErr != nil {
				if ctx.Err() != nil || runtime.AgentMessageEventsEmitted(ctx) || runtime.DeferredAgentMessageEventsEmitted(ctx) {
					return nil, fmt.Errorf("component: Agent citation grounding stream: %w", gErr)
				}
				groundingStatus = "error: " + gErr.Error()
			}
		}
	}
	artifacts := collectArtifactsFromToolCalls(ctx, msg)
	artifactMD := formatArtifactMarkdown(artifacts, content)
	out := map[string]any{
		"content":    content + artifactMD,
		"thinking":   thinking,
		"tool_calls": extractToolCalls(msg),
		"artifacts":  artifacts,
	}
	if invocations := p.toolInvocations.snapshot(); len(invocations) > 0 {
		out["tool_invocations"] = invocations
	}
	if groundingStatus != "" {
		out["grounding_status"] = groundingStatus
	}
	structuredHeld := len(p.OutputStructure) > 0
	if structuredHeld {
		cleaned := strings.TrimSpace(cleanFormattedAnswer(content))
		parsed, ok := matchAgentOutputStructure(cleaned, p.OutputStructure)
		if !ok {
			parsed, ok = matchAgentOutputStructure(content, p.OutputStructure)
		}
		if ok {
			out["structured"] = parsed
			out["content"] = cleaned + artifactMD
			content = cleaned
		} else {
			common.Warn("component: Agent: outputs.structured set but no parseable JSON matching schema",
				zap.Strings("expected_keys", slices.Sorted(maps.Keys(structuredExpectedKeySet(p.OutputStructure)))))
		}
	}
	streamed := runtime.AgentMessageEventsEmitted(ctx) || runtime.DeferredAgentMessageEventsEmitted(ctx)
	switch {
	case structuredHeld:
		// Content deltas were held above; emit the normalized body once so the
		// live stream matches outputs["content"] (no fenced/raw mismatch).
		runtime.EmitAgentMessage(ctx, content+artifactMD, "")
	case !streamed:
		runtime.EmitAgentMessage(ctx, content+artifactMD, thinking)
	case artifactMD != "":
		// Python's stream_output_with_tools_async yields the tool-artifact
		// markdown as a trailing delta after the LLM stream, so the live SSE
		// stream (and hence the chat) includes the artifact references even
		// when the model did not embed them itself. The Go port previously
		// appended them only to the recorded output and skipped live emission
		// once the stream had run, so artifact images never appeared in chat.
		runtime.EmitAgentMessage(ctx, artifactMD, "")
	}
	return out, nil
}

// Stream implements Component.Stream. Mirrors Invoke then pushes the
// single payload through the channel.
func (c *AgentComponent) Stream(ctx context.Context, db *gorm.DB, inputs map[string]any) (<-chan map[string]any, error) {
	out := make(chan map[string]any, 1)
	go func() {
		defer close(out)
		result, err := c.Invoke(ctx, db, inputs)
		if err != nil {
			out <- map[string]any{"error": err.Error()}
			return
		}
		out <- result
	}()
	return out, nil
}

// Inputs returns parameter metadata for tooling.
func (c *AgentComponent) Inputs() map[string]string {
	return map[string]string{
		"model_id":                "Provider-side model identifier (e.g. \"gpt-4o-mini\")",
		"system_prompt":           "Optional system prompt",
		"user_prompt":             "User prompt; supports {{cpn_id@param}} references",
		"top_p":                   "Top-p (nucleus) sampling cutoff (0.0-1.0). Optional.",
		"tools":                   "List of tool names to make available to the ReAct agent.",
		"tool_params":             "Optional node-level tool constructor params keyed by tool name (e.g. execute_sql DB config).",
		"max_rounds":              "Maximum ReAct rounds (default 3).",
		"optimize_multi_turn":     "When true, multi-turn history is condensed via a question-rewrite LLM call.",
		"optimize_history_window": "Number of history entries to include in the optimization prompt (default 3).",
		"driver":                  "Provider driver name",
		"api_key":                 "Override API key for this call.",
		"base_url":                "Override the driver default endpoint URL.",
		"cite":                    "When true, make a post-stream citation-grounding call (reads chunks from state.Retrieval).",
	}
}

// Outputs returns output metadata.
func (c *AgentComponent) Outputs() map[string]string {
	return map[string]string{
		"content":          "Final assistant content (after the ReAct loop terminates)",
		"structured":       "Parsed structured output when configured.",
		"thinking":         "Model reasoning content, when the provider returns it separately.",
		"tool_calls":       "One entry per tool call observed during the run",
		"artifacts":        "Artifacts collected from tool responses (empty in P0)",
		"grounding_status": "'applied' | 'no_chunks' | 'error: <msg>' (present when cite=true).",
	}
}

// buildAgentChatModel constructs an EinoChatModel from AgentParam by
// resolving the driver through the RAGFlow provider manager.
func buildAgentChatModel(ctx context.Context, p AgentParam) (*models.EinoChatModel, error) {
	driver := p.Driver
	modelID := p.ModelID

	// When the Agent DSL omits `driver`, derive it from the composite
	// llm_id format. The RAGFlow DSL stores the model identifier as
	// "<model>@<instance>@<provider>" (mirrors Python's
	// split_model_name at
	// api/db/joint_services/tenant_model_service.py:163-178. Two-part
	// "<model>@<provider>" and bare "<model>" are also accepted —
	// bare means no driver known, which falls through to the dummy
	// driver below. The trailing "@<provider>" suffix must also be
	// stripped from the model id before passing to the driver — the
	// upstream APIs (ZhipuAI, OpenAI, …) do not accept composite
	// names and would 400 on the "@<provider>" tail.
	if driver == "" && modelID != "" {
		if bareModelName, providerName, ok := splitCompositeLLMID(modelID); ok {
			driver = providerName
			modelID = bareModelName
		}
	}
	if driver == "" {
		driver = "dummy"
	}
	d, err := newChatModelDriver(driver, p.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("resolve driver %q: %w", driver, err)
	}
	if d == nil {
		return nil, fmt.Errorf("no driver for %q", driver)
	}
	apiKey := p.APIKey
	cfg := &models.APIConfig{ApiKey: &apiKey}
	cm := models.NewChatModel(d, &modelID, cfg)
	chatCfg := &models.ChatConfig{
		TopP:        p.TopP,
		MaxTokens:   p.MaxTokens,
		Temperature: p.Temperature,
		Thinking:    new(p.Thinking == "enabled"),
	}
	return models.NewEinoChatModel(cm, chatCfg), nil
}

// artifactEntry is the shape of a single tool-returned artifact
// surfaced through the Agent's outputs["artifacts"].
type artifactEntry struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	MIMEType string `json:"mime_type,omitempty"`
}

// artifactCollectorKey is the context key used to share the
// MessageFuture between Agent.Invoke and runEinoReActAgent.
type artifactCollectorKey struct{}

type toolCallCollectorKey struct{}

type toolCallCollector struct {
	calls []schema.ToolCall
}

type artifactCollector struct {
	future    react.MessageFuture
	artifacts []artifactEntry
}

func prepareArtifactCollector(ctx context.Context) context.Context {
	if _, ok := ctx.Value(artifactCollectorKey{}).(*artifactCollector); ok {
		return ctx
	}
	return context.WithValue(ctx, artifactCollectorKey{}, &artifactCollector{})
}

// setArtifactCollector registers the MessageFuture for this agent run.
// Invoke creates the holder before entering the runner so the runner can
// publish its future without replacing the caller's immutable context.
func setArtifactCollector(ctx context.Context, future react.MessageFuture) context.Context {
	if collector, ok := ctx.Value(artifactCollectorKey{}).(*artifactCollector); ok {
		collector.future = future
		return ctx
	}
	return context.WithValue(ctx, artifactCollectorKey{}, &artifactCollector{future: future})
}

// getArtifactCollector retrieves the MessageFuture registered for the
// current agent run. Returns nil when no collector was registered.
func getArtifactCollector(ctx context.Context) react.MessageFuture {
	if collector, ok := ctx.Value(artifactCollectorKey{}).(*artifactCollector); ok {
		return collector.future
	}
	return nil
}

// collectArtifactsFromToolCalls drains the MessageFuture stored in
// ctx (if any) and extracts artifact entries from every tool response
// message that carries a `_ARTIFACTS` payload in its Extra field.
// The final message is ignored because it is an assistant message and
// does not contain tool results. Returns a de-duplicated list ordered
// by first appearance.
//
// The expected payload shape in each tool response is:
//
//	{ "_ARTIFACTS": [{ "name": "report.pdf", "url": "https://..." }, ...] }
func collectArtifactsFromToolCalls(ctx context.Context, _ *schema.Message) []artifactEntry {
	collector, _ := ctx.Value(artifactCollectorKey{}).(*artifactCollector)
	if collector != nil && len(collector.artifacts) > 0 {
		return append([]artifactEntry(nil), collector.artifacts...)
	}
	future := getArtifactCollector(ctx)
	if future == nil {
		return nil
	}

	seen := make(map[string]struct{})
	var out []artifactEntry

	iter := future.GetMessages()
	for {
		msg, ok, err := iter.Next()
		if err != nil {
			common.Debug("agent: artifact collection iterator error", zap.Error(err))
			break
		}
		if !ok {
			break
		}
		if msg == nil || msg.Role != schema.Tool {
			continue
		}
		rawArtifacts := extractArtifactsFromToolMessage(msg)
		for _, a := range rawArtifacts {
			if a.URL == "" || a.Name == "" {
				continue
			}
			if _, exists := seen[a.URL]; exists {
				continue
			}
			seen[a.URL] = struct{}{}
			out = append(out, a)
		}
	}
	return out
}

func recordArtifactsFromToolMessage(ctx context.Context, msg *schema.Message) {
	collector, ok := ctx.Value(artifactCollectorKey{}).(*artifactCollector)
	if !ok {
		return
	}
	for _, artifact := range extractArtifactsFromToolMessage(msg) {
		if artifact.Name == "" || artifact.URL == "" {
			continue
		}
		seen := false
		for _, existing := range collector.artifacts {
			if existing.URL == artifact.URL {
				seen = true
				break
			}
		}
		if !seen {
			collector.artifacts = append(collector.artifacts, artifact)
		}
	}
}

// extractArtifactsFromToolMessage parses the JSON payload of a tool
// response message and returns the `_ARTIFACTS` list. The payload is
// read from msg.Content when it is non-empty; otherwise the first text
// element of msg.UserInputMultiContent is used. This matches the eino
// tool contract where tool results are delivered as a string.
func extractArtifactsFromToolMessage(msg *schema.Message) []artifactEntry {
	payload := msg.Content
	if payload == "" && len(msg.UserInputMultiContent) > 0 {
		payload = toolMessageTextContent(msg)
	}
	if payload == "" {
		return nil
	}

	var envelope map[string]any
	if err := json.Unmarshal([]byte(payload), &envelope); err != nil {
		return nil
	}

	raw, ok := envelope["_ARTIFACTS"].([]any)
	if !ok {
		return nil
	}

	out := make([]artifactEntry, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := m["name"].(string)
		url, _ := m["url"].(string)
		if name == "" || url == "" {
			continue
		}
		mime, _ := m["mime_type"].(string)
		out = append(out, artifactEntry{Name: name, URL: url, MIMEType: mime})
	}
	return out
}

// toolMessageTextContent returns the first text content part of a tool
// message, or an empty string if no text part is found.
func toolMessageTextContent(msg *schema.Message) string {
	for i := range msg.UserInputMultiContent {
		part := &msg.UserInputMultiContent[i]
		if part.Type == schema.ChatMessagePartTypeText && part.Text != "" {
			return part.Text
		}
	}
	return ""
}

// formatArtifactMarkdown renders a slice of artifacts as Markdown
// links, omitting URLs already present in the existing text (Python's
// `_collect_tool_artifact_markdown` does the same de-duplication).
//
// Format:
//   - image URL  → ![name](url)
//   - other URL  → [Download name](url)
//
// Returns the empty string when no artifacts are present, so callers
// can safely concatenate without guarding.
func formatArtifactMarkdown(artifacts []artifactEntry, existingText string) string {
	if len(artifacts) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, a := range artifacts {
		if a.URL == "" || a.Name == "" {
			continue
		}
		if strings.Contains(existingText, a.URL) {
			continue
		}
		if isImageArtifact(a) {
			fmt.Fprintf(&sb, "\n\n![%s](%s)", a.Name, a.URL)
		} else {
			fmt.Fprintf(&sb, "\n\n[Download %s](%s)", a.Name, a.URL)
		}
	}
	return sb.String()
}

func isImageArtifact(a artifactEntry) bool {
	if strings.HasPrefix(strings.ToLower(a.MIMEType), "image/") {
		return true
	}
	lower := strings.ToLower(a.URL)
	return strings.HasSuffix(lower, ".png") || strings.HasSuffix(lower, ".jpg") ||
		strings.HasSuffix(lower, ".jpeg") || strings.HasSuffix(lower, ".gif") ||
		strings.HasSuffix(lower, ".webp") || strings.HasSuffix(lower, ".svg")
}

// extractToolCalls converts eino ToolCalls from a message into the
// output map format.
func extractToolCalls(msg *schema.Message) []map[string]any {
	if msg == nil || len(msg.ToolCalls) == 0 {
		return nil
	}
	calls := make([]map[string]any, 0, len(msg.ToolCalls))
	for _, tc := range msg.ToolCalls {
		calls = append(calls, map[string]any{
			"id":        tc.ID,
			"type":      tc.Type,
			"name":      tc.Function.Name,
			"arguments": tc.Function.Arguments,
		})
	}
	return calls
}

// promptMessagesFromParams extracts the Python DSL `prompts` list into
// the single system/user prompt shape supported by the Go ReAct runner.
func promptMessagesFromParams(params map[string]any) (systemPrompt, userPrompt string, ok bool) {
	raw, exists := params["prompts"]
	if !exists {
		return "", "", false
	}
	switch v := raw.(type) {
	case string:
		return "", v, true
	case []any:
		var systems, users []string
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			content, ok := stringFrom(m, "content")
			if !ok {
				continue
			}
			role, _ := stringFrom(m, "role")
			switch strings.ToLower(strings.TrimSpace(role)) {
			case "system":
				systems = append(systems, content)
			case "user", "":
				users = append(users, content)
			}
		}
		if len(systems) == 0 && len(users) == 0 {
			return "", "", false
		}
		return strings.Join(systems, "\n"), strings.Join(users, "\n"), true
	case []map[string]any:
		items := make([]any, 0, len(v))
		for _, item := range v {
			items = append(items, item)
		}
		return promptMessagesFromParams(map[string]any{"prompts": items})
	}
	return "", "", false
}

func appendPromptText(base, extra string) string {
	if strings.TrimSpace(extra) == "" {
		return base
	}
	if strings.TrimSpace(base) == "" {
		return extra
	}
	return base + "\n" + extra
}

func hasNonEmptyString(inputs map[string]any, name string) bool {
	v, ok := stringFrom(inputs, name)
	return ok && strings.TrimSpace(v) != ""
}

func shouldFallbackToSysQuery(prompt string) bool {
	p := strings.TrimSpace(prompt)
	return p == "" || p == agentUserPromptSchemaDefault
}

func stringFromState(state *runtime.CanvasState, name string) (string, bool) {
	if state == nil {
		return "", false
	}
	v, ok := state.GetSysString(name)
	if !ok || strings.TrimSpace(v) == "" {
		return "", false
	}
	return v, true
}

func formatAgentRuntimePrompt(inputs map[string]any, userPrompt string) string {
	var b strings.Builder
	if reasoning, ok := stringFrom(inputs, "reasoning"); ok && reasoning != "" {
		fmt.Fprintf(&b, "\nREASONING:\n%s\n", reasoning)
	}
	if contextText, ok := stringFrom(inputs, "context"); ok && contextText != "" {
		fmt.Fprintf(&b, "\nCONTEXT:\n%s\n", contextText)
	}
	if b.Len() == 0 {
		return userPrompt
	}
	fmt.Fprintf(&b, "\nQUERY:\n%s\n", userPrompt)
	return b.String()
}

// mergeAgentParam layers raw inputs over the receiver's default param set.
//
// v1 aliases accepted alongside the v2 names: "llm_id" → "model_id",
// "sys_prompt" → "system_prompt", "base_url" → "BaseURL". v1 fixtures
// use the short forms; without these aliases the v1→v2 conversion
// step would have to run before the factory builds the component.
func mergeAgentParam(base AgentParam, inputs map[string]any) AgentParam {
	p := base
	if v, ok := stringFrom(inputs, "model_id"); ok {
		p.ModelID = v
	} else if v, ok := stringFrom(inputs, "llm_id"); ok {
		p.ModelID = v
	}
	if v, ok := stringFrom(inputs, "description"); ok {
		p.Description = v
	}
	if v, ok := stringFrom(inputs, "system_prompt"); ok {
		p.SystemPrompt = v
	} else if v, ok := stringFrom(inputs, "sys_prompt"); ok {
		p.SystemPrompt = v
	}
	if promptSystem, promptUser, ok := promptMessagesFromParams(inputs); ok {
		p.SystemPrompt = appendPromptText(p.SystemPrompt, promptSystem)
		if strings.TrimSpace(promptUser) != "" {
			p.UserPrompt = promptUser
		}
	}
	if v, ok := stringFrom(inputs, "user_prompt"); ok && !shouldFallbackToSysQuery(v) {
		p.UserPrompt = v
	}
	if v, ok := floatFrom(inputs, "top_p"); ok {
		f := v
		p.TopP = &f
	}
	gateSampler(inputs, "topPEnabled", &p.TopP, &p.TopPDisabled)
	if v, ok := intFrom(inputs, "max_tokens"); ok {
		f := v
		p.MaxTokens = &f
	}
	gateSampler(inputs, "maxTokensEnabled", &p.MaxTokens, &p.MaxTokensDisabled)
	if v, ok := floatFrom(inputs, "temperature"); ok {
		f := v
		p.Temperature = &f
	}
	gateSampler(inputs, "temperatureEnabled", &p.Temperature, &p.TemperatureDisabled)
	if v, ok := stringFrom(inputs, "thinking"); ok {
		p.Thinking = v
	}
	if p.Thinking == "" || p.Thinking == "default" {
		p.Thinking = "disabled"
	}
	if v, ok := intFrom(inputs, "max_rounds"); ok {
		p.MaxRounds = v
	}
	if v, ok := intFrom(inputs, "message_history_window_size"); ok {
		p.MessageHistoryWindowSize = v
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
	if v, ok := inputs["mcp"]; ok {
		p.MCP = v
	}
	if v, ok := intFrom(inputs, "tool_timeout"); ok {
		p.ToolTimeout = time.Duration(v) * time.Second
	}
	if v, ok := intFrom(inputs, "max_retries"); ok {
		p.MaxRetries = v
	}
	if v, ok := floatFrom(inputs, "delay_after_error"); ok {
		p.DelayAfterError = time.Duration(v * float64(time.Second))
	}
	if v, ok := stringFrom(inputs, "visual_files_var"); ok {
		p.VisualFilesVar = v
	}
	if tools, specs, params, subAgents, ok := agentToolsFrom(inputs, "tools"); ok {
		p.Tools = tools
		p.SubAgents = subAgents
		p.ToolSpecs = specs
		p.ToolParams = mergeToolParams(p.ToolParams, params)
	}
	if v, ok := nestedMapFrom(inputs, "tool_params"); ok {
		p.ToolParams = mergeToolParams(p.ToolParams, v)
	}
	if v, ok := boolFrom(inputs, "optimize_multi_turn"); ok {
		p.OptimizeMultiTurn = v
	}
	if v, ok := intFrom(inputs, "optimize_history_window"); ok {
		p.OptimizeHistoryWindow = v
	}
	if v, ok := boolFrom(inputs, "cite"); ok {
		p.Cite = v
	}
	if keys := agentOutputStructureFrom(inputs); len(keys) > 0 {
		p.OutputStructure = keys
	}
	return p
}

// agentOutputStructureFrom reads the Agent's structured-output schema from
// either the LLM-style output_structure map or the canvas outputs.structured
// JSON Schema. The raw map is preserved so matchAgentOutputStructure can honor
// required vs properties and declared property types.
func agentOutputStructureFrom(inputs map[string]any) map[string]any {
	if v, ok := mapFrom(inputs, "output_structure"); ok {
		return v
	}
	outputs, ok := mapFrom(inputs, "outputs")
	if !ok {
		return nil
	}
	structured, ok := mapFrom(outputs, "structured")
	if !ok || len(structured) == 0 {
		return nil
	}
	return structured
}

// matchAgentOutputStructure parses content against a flat key hint or a JSON
// Schema object. Flat hints require every listed key. JSON Schema requires only
// `required` keys (properties alone do not imply required), checks declared
// top-level property types, rejects a null document when the root type excludes
// null, and rejects keys outside properties when additionalProperties is false.
func matchAgentOutputStructure(content string, structure map[string]any) (map[string]any, bool) {
	if strings.TrimSpace(content) == "null" {
		types, hasType := schemaTypeNames(structure["type"])
		if !hasType {
			// An omitted type does not exclude null. required applies only to objects.
			if isJSONSchemaObject(structure) {
				return nil, true
			}
		} else {
			for _, typ := range types {
				if typ == "null" {
					return nil, true
				}
			}
			return nil, false
		}
	}
	expected := structuredExpectedKeySet(structure)
	parsed, ok := matchOutputStructure(content, expected)
	if !ok {
		return nil, false
	}
	if props, ok := structure["properties"].(map[string]any); ok && len(props) > 0 {
		if !matchStructuredPropertyTypes(parsed, props) {
			return nil, false
		}
	}
	if structure["additionalProperties"] == false {
		props, _ := structure["properties"].(map[string]any)
		for k := range parsed {
			if _, declared := props[k]; !declared {
				return nil, false
			}
		}
	}
	return parsed, true
}

// structuredExpectedKeySet turns a JSON Schema (properties/required) or a
// flat key map into the key set matchOutputStructure checks against.
func structuredExpectedKeySet(schema map[string]any) map[string]any {
	if isJSONSchemaObject(schema) {
		keys := make(map[string]any)
		if req, ok := schema["required"].([]any); ok {
			for _, item := range req {
				if s, ok := item.(string); ok && s != "" {
					keys[s] = true
				}
			}
		}
		// No required → empty key set: any JSON object passes the presence check.
		return keys
	}
	return schema
}

func isJSONSchemaObject(schema map[string]any) bool {
	if _, ok := schema["type"]; ok {
		return true
	}
	if _, ok := schema["properties"]; ok {
		return true
	}
	if _, ok := schema["required"]; ok {
		return true
	}
	return false
}

func matchStructuredPropertyTypes(parsed map[string]any, props map[string]any) bool {
	for k, propSchema := range props {
		v, present := parsed[k]
		if !present {
			continue
		}
		ps, ok := propSchema.(map[string]any)
		if !ok {
			continue
		}
		types, ok := schemaTypeNames(ps["type"])
		if !ok {
			continue
		}
		matched := false
		for _, typ := range types {
			if jsonValueMatchesSchemaType(v, typ) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

// schemaTypeNames reads a JSON Schema type keyword. It is a single string or
// an array of strings. An omitted or empty type reports ok=false.
func schemaTypeNames(raw any) ([]string, bool) {
	switch t := raw.(type) {
	case string:
		if t == "" {
			return nil, false
		}
		return []string{t}, true
	case []string:
		if len(t) == 0 {
			return nil, false
		}
		return t, true
	case []any:
		names := make([]string, 0, len(t))
		for _, item := range t {
			s, ok := item.(string)
			if !ok || s == "" {
				continue
			}
			names = append(names, s)
		}
		if len(names) == 0 {
			return nil, false
		}
		return names, true
	default:
		return nil, false
	}
}

func jsonValueMatchesSchemaType(v any, typ string) bool {
	switch typ {
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		switch v.(type) {
		case float64, json.Number, int, int32, int64:
			return true
		default:
			return false
		}
	case "integer":
		switch x := v.(type) {
		case float64:
			return x == float64(int64(x))
		case json.Number:
			_, err := x.Int64()
			return err == nil
		case int, int32, int64:
			return true
		default:
			return false
		}
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "null":
		return v == nil
	default:
		return true
	}
}

// agentToolsFrom extracts the Agent tools list. The Go-native shape is
// []string; the canvas DSL shape stores tool component objects with
// component_name and params. Child Agent objects are returned separately
// because they are dynamic tools, not entries in the static tool registry.
func agentToolsFrom(inputs map[string]any, name string) ([]string, []AgentToolSpec, map[string]map[string]any, []SubAgentTool, bool) {
	v, ok := inputs[name]
	if !ok {
		return nil, nil, nil, nil, false
	}
	switch x := v.(type) {
	case []string:
		return x, nil, nil, nil, true
	case []any:
		out := make([]string, 0, len(x))
		specs := make([]AgentToolSpec, 0, len(x))
		params := make(map[string]map[string]any)
		subAgents := make([]SubAgentTool, 0)
		for _, item := range x {
			switch tool := item.(type) {
			case string:
				if strings.TrimSpace(tool) == "" {
					continue
				}
				out = append(out, tool)
				specs = append(specs, AgentToolSpec{Name: tool})
			case map[string]any:
				if subAgent, ok := subAgentToolObject(tool); ok {
					subAgents = append(subAgents, subAgent)
					continue
				}
				toolName, toolParams, ok := agentToolObject(tool)
				if !ok {
					continue
				}
				out = append(out, toolName)
				specs = append(specs, AgentToolSpec{Name: toolName, Params: toolParams})
				if len(toolParams) != 0 {
					params[strings.ToLower(strings.TrimSpace(toolName))] = toolParams
				}
			}
		}
		return out, specs, params, subAgents, true
	}
	return nil, nil, nil, nil, false
}

func subAgentToolObject(item map[string]any) (SubAgentTool, bool) {
	componentName, ok := stringFrom(item, "component_name")
	if !ok || !strings.EqualFold(strings.TrimSpace(componentName), "Agent") {
		return SubAgentTool{}, false
	}

	rawParams, _ := item["params"].(map[string]any)
	param := agentParamFromMap(rawParams)
	name, _ := stringFrom(item, "function_name")
	if strings.TrimSpace(name) == "" {
		name, _ = stringFrom(item, "name")
	}
	if strings.TrimSpace(name) == "" {
		name, _ = stringFrom(item, "id")
	}
	description, _ := stringFrom(item, "description")
	if strings.TrimSpace(description) == "" {
		description = param.Description
	}

	return SubAgentTool{
		Name:        normalizeAgentToolName(name),
		Description: description,
		Param:       param,
	}, true
}

func agentToolObject(item map[string]any) (string, map[string]any, bool) {
	toolName, ok := stringFrom(item, "component_name")
	if !ok || strings.TrimSpace(toolName) == "" {
		toolName, ok = stringFrom(item, "tool_name")
	}
	if !ok || strings.TrimSpace(toolName) == "" {
		toolName, ok = stringFrom(item, "name")
	}
	if !ok || strings.TrimSpace(toolName) == "" {
		return "", nil, false
	}
	toolName = strings.TrimSpace(toolName)

	rawParams, _ := item["params"].(map[string]any)
	toolParams := cloneMap(rawParams)
	if toolParams == nil {
		toolParams = make(map[string]any)
	}
	toolParams["component_name"] = toolName

	// Some Canvas DSLs store function_name/description inside params rather
	// than as top-level tool object fields.
	functionName, _ := stringFrom(item, "function_name")
	functionName = strings.TrimSpace(functionName)
	if functionName == "" {
		functionName, _ = stringFrom(toolParams, "function_name")
		functionName = strings.TrimSpace(functionName)
	}
	// Only forward a DSL-provided function_name; without one the tool
	// factory keeps its registered default (e.g. retrieval stays
	// search_my_dateset), which is what the model calls.
	if functionName == "" {
		functionName = toolName
	} else {
		toolParams["function_name"] = functionName
	}

	description, _ := stringFrom(item, "description")
	description = strings.TrimSpace(description)
	if description == "" {
		description, _ = stringFrom(toolParams, "description")
		description = strings.TrimSpace(description)
	}
	if description != "" {
		toolParams["description"] = description
	}

	return functionName, toolParams, true
}

func cloneMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	return maps.Clone(in)
}

func mergeToolParams(base, overrides map[string]map[string]any) map[string]map[string]any {
	if len(base) == 0 && len(overrides) == 0 {
		return nil
	}
	out := make(map[string]map[string]any, len(base)+len(overrides))
	for name, params := range base {
		out[name] = cloneMap(params)
		if lower := strings.ToLower(strings.TrimSpace(name)); lower != "" && lower != name {
			out[lower] = cloneMap(params)
		}
	}
	for name, params := range overrides {
		if len(params) == 0 {
			continue
		}
		lower := strings.ToLower(strings.TrimSpace(name))
		for k := range out {
			if strings.ToLower(strings.TrimSpace(k)) == lower {
				delete(out, k)
			}
		}
		out[name] = cloneMap(params)
		if lower != "" && lower != name {
			out[lower] = cloneMap(params)
		}
	}
	return out
}

// sliceFrom extracts []string from inputs[name].
func sliceFrom(inputs map[string]any, name string) ([]string, bool) {
	v, ok := inputs[name]
	if !ok {
		return nil, false
	}
	switch x := v.(type) {
	case []string:
		return x, true
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out, true
	}
	return nil, false
}

// nestedMapFrom extracts map[string]map[string]any from inputs[name].
func nestedMapFrom(inputs map[string]any, name string) (map[string]map[string]any, bool) {
	v, ok := inputs[name]
	if !ok {
		return nil, false
	}
	raw, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	out := make(map[string]map[string]any, len(raw))
	for k, child := range raw {
		m, ok := child.(map[string]any)
		if !ok {
			continue
		}
		out[k] = m
	}
	return out, true
}

func agentParamFromMap(params map[string]any) AgentParam {
	return mergeAgentParam(AgentParam{
		MessageHistoryWindowSize: defaultAgentMessageHistoryWindowSize,
	}, params)
}

// init registers AgentComponent with the orchestrator-owned registry.
func init() {
	Register("Agent", func(params map[string]any) (Component, error) {
		if err := validateAgentToolEntries(params["tools"], false); err != nil {
			return nil, runtime.NewUserFacingError(fmt.Sprintf("Agent: %v", err))
		}
		return NewAgentComponent(agentParamFromMap(params)), nil
	})
}
