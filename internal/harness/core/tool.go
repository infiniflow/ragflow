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

package core

import (
	"context"
	"fmt"

	"ragflow/internal/harness/core/schema"
)

// subAgentDepthKey is a context key for tracking sub-agent recursion depth across
// nested AgentTool invocations. The value is an int representing current depth.
type subAgentDepthKey struct{}

// AgentToolOptions configures an AgentTool.
type AgentToolOptions struct {
	FullChatHistoryAsInput bool
	EmitInternalEvents     bool // Forward inner agent's events to parent stream
	MaxDepth               int  // 0 = unlimited sub-agent nesting depth. Set via WithMaxDepth.
}

// AgentToolOption configures the AgentTool.
type AgentToolOption func(*AgentToolOptions)

// WithFullChatHistoryAsInput uses the full chat history as input to the inner agent.
func WithFullChatHistoryAsInput() AgentToolOption {
	return func(o *AgentToolOptions) { o.FullChatHistoryAsInput = true }
}

// WithEmitInternalEvents enables forwarding internal events from the wrapped agent
// to the parent agent's event stream. This allows real-time streaming of nested
// agent output to the end user via Runner.
//
// Action Scoping:
//   - Interrupted actions are propagated via CompositeInterrupt for proper interrupt/resume
//   - Exit, TransferToAgent, BreakLoop actions are scoped to the agent tool boundary (ignored outside)
//
// Note: These forwarded events are NOT recorded in the parent agent's runSession.
// They are only emitted to the end-user and have no effect on the parent agent's state or checkpoint.
func WithEmitInternalEvents() AgentToolOption {
	return func(o *AgentToolOptions) { o.EmitInternalEvents = true }
}

// WithMaxDepth sets the maximum sub-agent nesting depth for recursion protection.
// When set (>=1), AgentTool checks a depth counter in the context before executing
// the inner agent. If the current depth >= maxDepth, the call returns an error.
// Default: 0 (no limit).
func WithMaxDepth(d int) AgentToolOption {
	return func(o *AgentToolOptions) { o.MaxDepth = d }
}

// NewAgentTool wraps an Agent as a Tool for use by other agents.
// The agent must have non-empty Name and Description, used as the tool name/description.
//
// Action Scoping:
//   - Exit, TransferToAgent, BreakLoop actions from the inner agent are ignored outside the tool
//   - Interrupted actions are propagated via CompositeInterrupt for proper interrupt/resume
func NewAgentTool(ctx context.Context, agent Agent, options ...AgentToolOption) Tool {
	opts := &AgentToolOptions{}
	for _, o := range options {
		o(opts)
	}
	name := agent.Name(ctx)
	if name == "" {
		name = "agent_tool"
	}
	desc := agent.Description(ctx)
	return &agentTool{
		name: name, desc: desc, agent: agent,
		opts: opts, baseCtx: ctx,
	}
}

type agentTool struct {
	name    string
	desc    string
	agent   Agent
	opts    *AgentToolOptions
	baseCtx context.Context
}

func (t *agentTool) Name() string        { return t.name }
func (t *agentTool) Description() string { return t.desc }

func (t *agentTool) Invoke(ctx context.Context, args string, opts ...ToolOption) (result string, err error) {
	// Panic recovery: runner.Run or iter.Next may panic; catch and convert to Go error.
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("agent tool '%s' panicked: %v", t.name, r)
			result = ""
		}
	}()

	// Derive sub-agent run context from the invocation context to propagate
	// cancellation/deadline. Construction-time baseCtx values (e.g. recursion
	// depth guard) are preserved by adding them to the derived context.
	runCtx := ctx
	if t.baseCtx != nil {
		runCtx = context.WithValue(ctx, subAgentDepthKey{}, 0) // overridden below
	}

	// Recursion depth guard — always propagate the depth counter so nested
	// AgentTool invocations see the correct nesting level regardless of which
	// middleware created them.
	currentDepth := 0
	if v := ctx.Value(subAgentDepthKey{}); v != nil {
		currentDepth = v.(int)
	}
	if t.opts.MaxDepth > 0 && currentDepth >= t.opts.MaxDepth {
		return "", fmt.Errorf("agent tool '%s': recursion limit exceeded (max depth: %d)", t.name, t.opts.MaxDepth)
	}
	// Always increment — even when MaxDepth=0 — so nested calls see real depth.
	runCtx = context.WithValue(runCtx, subAgentDepthKey{}, currentDepth+1)

	runner := NewTypedRunner(RunnerConfig[*schema.Message]{Agent: t.agent})
	messages := []Message{schema.UserMessage(args)}
	if t.opts.FullChatHistoryAsInput {
		if rc := getRunCtx(ctx); rc != nil {
			var rootMsgs []Message
			switch inp := rc.RootInput.(type) {
			case *AgentInput:
				if inp != nil {
					for _, m := range inp.Messages {
						if m != nil && m.Role != schema.RoleSystem {
							rootMsgs = append(rootMsgs, m)
						}
					}
				}
			case []Message:
				for _, m := range inp {
					if m != nil && m.Role != schema.RoleSystem {
						rootMsgs = append(rootMsgs, m)
					}
				}
			}
			history := append([]Message(nil), rootMsgs...)

			if rc.Session != nil {
				rootIdx := 0
				for _, ev := range rc.Session.getEvents() {
					if ae, ok := ev.(*AgentEvent); ok {
						if m := msgFromEvent(ae); m != nil {
							// Deduplicate turns that already exist in RootInput prefix (e.g. on session restore/resume)
							matched := false
							for i := rootIdx; i < len(rootMsgs); i++ {
								if equalMessages(rootMsgs[i], m) {
									rootIdx = i + 1
									matched = true
									break
								}
							}
							if !matched {
								history = append(history, m)
							}
						}
					}
				}
			}

			// Exclude or sanitize assistant messages containing pending (unresolved)
			// tool calls so inner agent does not receive dangling tool calls without results.
			// Also omit orphan tool results that do not answer any accepted assistant tool call.
			if len(history) > 0 {
				availableResults := make(map[string]int)
				for _, m := range history {
					if m.Role == schema.RoleTool && m.Name != "" {
						availableResults[m.Name]++
					}
				}

				expectedResults := make(map[string]int)
				var sanitized []Message
				for _, m := range history {
					if m.Role == schema.RoleAssistant && len(m.ToolCalls) > 0 {
						var completedCalls []schema.ToolCall
						for _, tc := range m.ToolCalls {
							if availableResults[tc.ID] > 0 {
								availableResults[tc.ID]--
								completedCalls = append(completedCalls, tc)
								expectedResults[tc.ID]++
							}
						}
						if len(completedCalls) > 0 {
							cp := *m
							cp.ToolCalls = completedCalls
							sanitized = append(sanitized, &cp)
						} else if m.Content != "" {
							cp := *m
							cp.ToolCalls = nil
							sanitized = append(sanitized, &cp)
						}
					} else if m.Role == schema.RoleTool {
						if expectedResults[m.Name] > 0 {
							expectedResults[m.Name]--
							sanitized = append(sanitized, m)
						}
					} else {
						sanitized = append(sanitized, m)
					}
				}
				history = sanitized
			}
			if len(history) > 0 {
				messages = append(history, schema.UserMessage(args))
			}
		}
	}

	iter := runner.Run(runCtx, messages)

	// EmitInternalEvents — read from parent ctx (ctx), not runCtx, because
	// the runCtx is the sub-agent's independent context and has no parent execCtx.
	var parentEC *reActExecCtx
	if t.opts.EmitInternalEvents {
		parentEC = getChatModelExecCtx(ctx)
	}

	var interrupted bool
	for {
		ev, ok := iter.Next()
		if !ok {
			break
		}
		if ev.Err != nil {
			return "", fmt.Errorf("agent tool '%s': %w", t.name, ev.Err)
		}

		// EmitInternalEvents: forward events to parent stream
		if parentEC != nil && t.opts.EmitInternalEvents {
			parentEC.send(ev)
		}

		if ev.Action != nil && ev.Action.Interrupted != nil {
			interrupted = true
			result += fmt.Sprintf("[interrupted: %v]", ev.Action.Interrupted.Data)
			break
		}
		if ev.Action != nil && (ev.Action.Exit || ev.Action.TransferToAgent != nil || ev.Action.BreakLoop != nil) {
			// Scoped: these actions are for the inner agent only, not propagated
			continue
		}
		if ev.Output != nil && ev.Output.MessageOutput != nil {
			if !ev.Output.MessageOutput.IsStreaming && ev.Output.MessageOutput.Message != nil {
				msg := ev.Output.MessageOutput.Message
				if msg.Role == schema.RoleAssistant {
					result += msg.Content
				}
			}
		}
	}
	if interrupted {
		return result, fmt.Errorf("agent tool '%s' was interrupted", t.name)
	}
	return result, nil
}

func (t *agentTool) Stream(ctx context.Context, args string, opts ...ToolOption) (*schema.StreamReader[string], error) {
	r, err := t.Invoke(ctx, args, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]string{r}), nil
}

func equalMessages(a, b *schema.Message) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.Role != b.Role || a.Content != b.Content || a.Name != b.Name || a.ToolName != b.ToolName {
		return false
	}
	if len(a.ToolCalls) != len(b.ToolCalls) {
		return false
	}
	for i := range a.ToolCalls {
		if a.ToolCalls[i].ID != b.ToolCalls[i].ID ||
			a.ToolCalls[i].Function.Name != b.ToolCalls[i].Function.Name ||
			a.ToolCalls[i].Function.Arguments != b.ToolCalls[i].Function.Arguments {
			return false
		}
	}
	return true
}
