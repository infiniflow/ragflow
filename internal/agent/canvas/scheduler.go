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

// Package canvas — eino Workflow topology builder.
//
// BuildWorkflow turns a Canvas (DSL) into a *compose.Workflow. The
// routing rules per cpn are centralised in buildNodeBody
// (node_body.go): legacy no-op names go to a dedicated echo
// lambda; UserFillUp goes to the eino interrupt-based body; every
// other name delegates to the runtime factory.
//
// State pre/post handlers are wired here as NODE options
// (GraphAddNodeOpt), NOT compile options.
//
// Cycle policy: eino's compose.Workflow is strictly a DAG and
// rejects any cycle at Compile() time. The frontend
// (`hasCanvasCycle` in web/src/pages/agent/hooks.tsx) prevents
// cycle-creating edges in user-facing canvases at the React Flow
// layer, so production graphs arriving at BuildWorkflow are
// guaranteed acyclic. No defensive cycle detection is needed
// here — let eino's Compile error surface naturally.
package canvas

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/agent/workflowx"
	"ragflow/internal/common"

	"github.com/cloudwego/eino/compose"
	"go.uber.org/zap"
)

// ctxKey is the unexported context-key type for per-run metadata
// (events channel, message/session ids) so the statePre/statePost
// wrappers can emit node_started/node_finished without depending on
// the service package.
const ctxKeyRunMeta = "canvas_run_meta"
const terminalMergeNodeID = "__canvas_terminal_merge__"

// RunMeta carries request data across node hooks and checkpoint restoration.
type RunMeta struct {
	Events    chan RunEvent
	MessageID string
	SessionID string

	NewUploads []string // Only files supplied with this request, never saved globals.
}

// WithRunMeta attaches run metadata to the context for consumption by
// the per-node statePre/statePost wrappers in BuildWorkflow.
func WithRunMeta(ctx context.Context, m *RunMeta) context.Context {
	return context.WithValue(ctx, ctxKeyRunMeta, m)
}

// GetRunMeta extracts run metadata previously attached with WithRunMeta.
// Returns nil when absent (test paths without a full service harness).
func GetRunMeta(ctx context.Context) *RunMeta {
	m, _ := ctx.Value(ctxKeyRunMeta).(*RunMeta)
	return m
}

// placeholderLambda is the canvas-package-only fallback for component
// bodies when no factory is registered. It copies the input map into
// the output map untouched, which lets BuildWorkflow validate the
// topology (compile + edge wiring) without depending on any real
// component implementation. Production runs always have a factory
// installed via component.init() → runtime.SetDefaultFactory(component.New);
// this fallback is exercised by canvas-only unit tests that do not
// import the component package.
func placeholderLambda(_ context.Context, in map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if k == "state" {
			continue
		}
		out[k] = v
	}
	return out, nil
}

// isLegacyNoOp reports whether name is in legacyNoOpNames (defined
// in canvas.go). The set names the DSL v1 sentinel components that
// the Go port accepts but does not implement — e.g. "ExitLoop".
// Encountering one routes the node to a no-op echo body so the
// workflow still compiles.
//
// The lookup is case-insensitive: legacyNoOpNames stores keys
// lowercase, but the DSL preserves user case (matching registered
// component names case-insensitively). All callers go through this predicate so
// the case-normalization is in exactly one place.
//
// Note: the canvas package cannot import internal/agent/component
// (foundation layer must not depend on its callers), so the
// component-name check is intentionally NOT performed here. The
// unknown-component error path is exercised by the explicit
// TestBuildWorkflow_UnknownComponentErrors test using a name that
// is neither in the legacy set nor any of the known DSL primitives.
func isLegacyNoOp(name string) bool {
	return legacyNoOpNames[strings.ToLower(name)]
}

// isKnownPrimitive reports whether name is a real component the Go
// port can route to a body. The allowlist is a mirror of the names
// referenced in the test fixtures so that an unknown component
// name surfaces a clear error from BuildWorkflow instead of
// silently producing a no-op node. The component-name check is
// intentionally a separate path from the runtime factory
// lookup — the factory is the source of truth in production, and
// this allowlist only matters for canvas-only unit tests that
// don't import the component package.
func isKnownPrimitive(name string) bool {
	if name == "" {
		return false
	}
	// Legacy names ARE known — they route to a dedicated no-op echo
	// body installed by Pass 1 below. The "known" predicate is the
	// union of the legacy set and the real-component allowlist.
	if isLegacyNoOp(name) {
		return true
	}
	switch strings.ToLower(name) {
	case "begin", "message", "llm", "categorize", "scoredswitch", "switch",
		"agent", "invoke", "dataoperations", "listoperations",
		"stringtransform", "variableaggregator", "variableassigner",
		"loop", "parallel": // macros in BuildWorkflow; the pre-pass absorbs them.
		return true
	case "generalchunker":
		return true
	}
	return false
}

// statePre is the StatePreHandler wired onto every node. It injects the
// current per-cpn Outputs into the input map under the "state" key so the
// lambda body can read its inputs without re-fetching from ctx. We don't
// mutate the user's input map — we shallow-copy.
//
// The context-attached *CanvasState is the canonical store for
// components (Begin / Message / LLM all read it via
// runtime.GetStateFromContext). When the caller attached one to the
// context (orchestrator path or test setup), we sync the eino
// per-run state's outputs into it so downstream nodes see the
// upstream outputs. The eino state is still useful as a fallback
// when no context state is attached.
func statePre(ctx context.Context, in map[string]any, state *CanvasState) (map[string]any, error) {
	if in == nil {
		in = map[string]any{}
	}
	// Sync the eino state → context state when both exist so
	// downstream components reading via GetStateFromContext see
	// the upstream outputs the state post handler already wrote.
	if state != nil {
		if ctxState, _ := runtime.GetStateFromContext(ctx); ctxState != nil && ctxState != state {
			ctxState.RestoreRetrieval(state)
			localHistory := state.SnapshotHistory()
			contextHistory := ctxState.SnapshotHistory()
			localMemory := state.SnapshotMemory()
			contextMemory := ctxState.SnapshotMemory()
			localSysHistory := state.SnapshotSysHistory()
			contextSysHistory := ctxState.SnapshotSysHistory()
			for cpnID, bucket := range state.Snapshot() {
				for k, v := range bucket {
					ctxState.SetVar(cpnID, k, v)
				}
			}
			sysNS, envNS, globalsNS := state.SnapshotNamespaces()
			ctxState.MergeNamespaces(sysNS, envNS, globalsNS)
			if len(contextHistory) >= len(localHistory) {
				state.SetHistory(contextHistory)
			} else {
				ctxState.SetHistory(localHistory)
			}
			if len(contextMemory) >= len(localMemory) {
				state.SetMemory(contextMemory)
			} else {
				ctxState.SetMemory(localMemory)
			}
			if len(contextSysHistory) >= len(localSysHistory) {
				state.SetSysHistory(contextSysHistory)
				ctxState.SetSysHistory(contextSysHistory)
			} else {
				state.SetSysHistory(localSysHistory)
				ctxState.SetSysHistory(localSysHistory)
			}
		}
	}
	snapshot := state.Snapshot()
	out := make(map[string]any, len(in)+1)
	for k, v := range in {
		out[k] = v
	}
	out["state"] = snapshot
	return out, nil
}

// statePost is the StatePostHandler — it flattens the lambda's output
// keys into the per-cpn Outputs bucket keyed by the cpn_id passed
// through the input map ("cpn_id" key, injected by BuildWorkflow's
// per-node wrapper).
//
// Storage convention: each top-level key in the component's output
// map lands as Outputs[cpnID][key]. v1 templates reference these as
// {{cpnID@key}} (e.g. {{generate:0@content}}). Nesting the entire
// payload under Outputs[cpnID]["result"] would force every template
// to use {{cpnID@result.content}} which the v1 DSL never writes.
//
// Node outputs are mirrored into context for components that read
// state via runtime.GetStateFromContext. Components may also mutate
// that context state directly (for example VariableAssigner); copy
// those output changes back to the eino state before statePre syncs it
// in the opposite direction for the next node.
func statePost(ctx context.Context, out map[string]any, state *CanvasState) (map[string]any, error) {
	cpnID, _ := out["__cpn_id__"].(string)
	if cpnID == "" {
		return out, nil
	}
	ctxState, _ := runtime.GetStateFromContext(ctx)
	for k, v := range out {
		if k == "__cpn_id__" || k == "__legacy_noop__" {
			continue
		}
		if state != nil {
			state.SetVar(cpnID, k, v)
		}
		if ctxState != nil {
			ctxState.SetVar(cpnID, k, v)
		}
	}
	if ctxState != nil && state != nil && ctxState != state {
		for cpnID, bucket := range ctxState.Snapshot() {
			for k, v := range bucket {
				state.SetVar(cpnID, k, v)
			}
		}
		sysNS, envNS, globalsNS := ctxState.SnapshotNamespaces()
		state.ReplaceNamespaces(sysNS, envNS, globalsNS)
		state.SetHistory(ctxState.SnapshotHistory())
		state.SetMemory(ctxState.SnapshotMemory())
		state.SaveRetrieval(ctxState)
	}
	return out, nil
}

func sanitizeNodeInputs(inputs map[string]any) map[string]any {
	if len(inputs) == 0 {
		return map[string]any{}
	}

	out := make(map[string]any, len(inputs))
	for k, v := range inputs {
		switch k {
		case "state", "__cpn_id__", "__legacy_noop__":
			continue
		default:
			out[k] = v
		}
	}
	return out
}

// nodeStartedAt records the per-node start time in state.Sys and emits a
// node_started RunEvent. Called from the per-node statePre wrapper.
// Metadata (message/session ids) is read from ctx via RunMeta.
func nodeStartedAt(ctx context.Context, state *CanvasState, cpnID, componentName, componentType string, inputs map[string]any) {
	startAgentNode(ctx, state, cpnID, componentName, componentType, inputs)
	common.Debug("node_started", zap.String("cpnID", cpnID), zap.String("componentName", componentName))
	meta := GetRunMeta(ctx)
	if state == nil || meta == nil || meta.Events == nil {
		return
	}
	now := float64(time.Now().UnixNano()) / 1e9

	inputs = sanitizeNodeInputs(inputs)
	state.MergeNamespaces(map[string]any{
		"_node_start_" + cpnID:  now,
		"_node_inputs_" + cpnID: inputs,
	}, nil, nil)
	nsData, err := runtime.SafeJSONMarshal(NodeStartedData{
		Inputs:        inputs,
		CreatedAt:     now,
		ComponentID:   cpnID,
		ComponentName: componentName,
		ComponentType: componentType,
		Thoughts:      "",
	})
	if err != nil {
		common.Warn("node_started marshal failed",
			zap.String("cpnID", cpnID),
			zap.String("componentName", componentName),
			zap.Error(err),
		)
		nsData = []byte(fmt.Sprintf(`{"component_id":%q,"component_name":%q,"component_type":%q}`,
			cpnID, componentName, componentType))
	}
	PushEvent(ctx, meta.Events, RunEvent{
		Type: "node_started", Data: string(nsData),
		MessageID: meta.MessageID, CreatedAt: time.Now().Unix(),
		SessionID: meta.SessionID,
	})
}

// nodeFinishedNow emits a node_finished RunEvent. Called from the per-node
// statePost wrapper. The elapsed time is computed from the time recorded
// by nodeStartedAt. Metadata is read from ctx via RunMeta.
func nodeFinishedNow(ctx context.Context, state *CanvasState, cpnID, componentName, componentType string, nodeErr error, current ...map[string]any) {
	finishAgentNode(ctx, state, cpnID, nodeErr, current...)
	// Ingestion persists its progress separately and has no canvas event stream.
	// Skip snapshots and JSON encoding of the full chunk and vector payload.
	meta := GetRunMeta(ctx)
	if state == nil || meta == nil || meta.Events == nil {
		return
	}
	now := float64(time.Now().UnixNano()) / 1e9
	var elapsed float64
	sysNS, _, _ := state.SnapshotNamespaces()
	if start, ok := sysNS["_node_start_"+cpnID].(float64); ok {
		elapsed = now - start
	}
	if elapsed < 0 {
		elapsed = 0
	}

	// Collect outputs from the state's Outputs bucket for this cpn.
	// Read from runtime.GetStateFromContext(ctx) first so resolved outputs from Message
	// take precedence over raw deferred streams.
	var outputs map[string]any
	if ctxState, _ := runtime.GetStateFromContext(ctx); ctxState != nil {
		if bucket := ctxState.Snapshot()[cpnID]; len(bucket) > 0 {
			outputs = bucket
		}
	}
	if len(outputs) == 0 {
		if bucket := state.Snapshot()[cpnID]; len(bucket) > 0 {
			outputs = bucket
		}
	}

	inputs := map[string]any{}
	if v, ok := sysNS["_node_inputs_"+cpnID].(map[string]any); ok {
		inputs = v
	}

	var nfErr interface{}
	if nodeErr != nil {
		nfErr = nodeErr.Error()
	}

	nfData, err := runtime.SafeJSONMarshal(NodeFinishedData{
		Inputs:        inputs,
		Outputs:       outputs,
		ComponentID:   cpnID,
		ComponentName: componentName,
		ComponentType: componentType,
		Error:         nfErr,
		ElapsedTime:   elapsed,
		CreatedAt:     now,
	})
	if err != nil {
		common.Warn("node_finished marshal failed",
			zap.String("cpnID", cpnID),
			zap.String("componentName", componentName),
			zap.Error(err),
		)
		nfData = []byte(fmt.Sprintf(`{"component_id":%q,"component_name":%q,"component_type":%q}`,
			cpnID, componentName, componentType))
	}
	PushEvent(ctx, meta.Events, RunEvent{
		Type: "node_finished", Data: string(nfData),
		MessageID: meta.MessageID, CreatedAt: time.Now().Unix(),
		SessionID: meta.SessionID,
	})
}

// BuildWorkflow assembles a *compose.Workflow from a Canvas DSL.
//
// Topology rules:
//
//   - For every cpn_id in c.Components: add a Lambda node.
//   - For every (cpn_id, upstream) edge: cpn.AddInput(upstream).
//   - For components with no upstream (Begin nodes): wire an empty input
//     from compose.START so eino knows they are start candidates.
//   - For components with no downstream (terminals): wire them to the
//     implicit END via wf.End().AddInput(cpnID, ...).
//
// State pre/post handlers are added to every node as NODE options
// (GraphAddNodeOpt). The handlers carry the per-run *CanvasState which eino
// extracts from context for us (via WithGenLocalState — wired in compile.go).
func BuildWorkflow(ctx context.Context, c *Canvas) (*compose.Workflow[map[string]any, map[string]any], error) {
	if c == nil {
		return nil, fmt.Errorf("agent: nil canvas")
	}

	registerAgentNodes(ctx, c)
	if len(c.Components) == 0 {
		return nil, fmt.Errorf("agent: no components")
	}

	// GenLocalState copies the request-initialized *CanvasState when the
	// caller attached one to the context. The service layer populates that
	// state with per-run sys values (query, files, user_id) and persisted
	// history/memory before Invoke; replacing it here with DSL globals would
	// make the first statePre copy stale defaults such as sys.files=[] back
	// over the request values.
	//
	// Callers that do not attach a state still get a fresh DSL-seeded state.
	// eino calls this once per run and threads the result through
	// StatePre/Post handlers.
	//
	// The initial env/sys values come from c.Globals (the DSL-level
	// "globals" map) so that env.* references like "env.counter" resolve
	// to their declared defaults rather than nil. The Go port splits
	// "sys.*" and "env.*" dotted keys into separate Sys/Env maps so
	// GetVar("env.counter") can look up Env["counter"] directly;
	// seeding here mirrors the Python canvas.__init__ →
	// self.globals["env.counter"] = 0 path.
	globals := c.Globals
	genState := func(runCtx context.Context) *CanvasState {
		if ctxState, _ := runtime.GetStateFromContext(runCtx); ctxState != nil {
			st := NewCanvasState(ctxState.RunID, ctxState.SessionID)
			for cpnID, bucket := range ctxState.Snapshot() {
				for key, value := range bucket {
					st.SetVar(cpnID, key, value)
				}
			}
			sysNS, envNS, globalsNS := ctxState.SnapshotNamespaces()
			st.ReplaceNamespaces(sysNS, envNS, globalsNS)
			st.Path = append([]string(nil), ctxState.Path...)
			st.SetHistory(ctxState.SnapshotHistory())
			st.SetMemory(ctxState.SnapshotMemory())
			st.SaveRetrieval(ctxState)
			return st
		}
		st := NewCanvasState("", "")
		if globals != nil {
			sysNS := make(map[string]any)
			envNS := make(map[string]any)
			globalsNS := make(map[string]any)
			for k, v := range globals {
				if strings.HasPrefix(k, "sys.") {
					sysNS[strings.TrimPrefix(k, "sys.")] = v
				} else if strings.HasPrefix(k, "env.") {
					envNS[strings.TrimPrefix(k, "env.")] = v
				} else {
					globalsNS[k] = v
				}
			}
			st.MergeNamespaces(sysNS, envNS, globalsNS)
		}
		st.SetHistory(c.History)
		st.SetMemory(c.Memory)
		st.EnsureSysDate()
		return st
	}

	wf := compose.NewWorkflow[map[string]any, map[string]any](
		compose.WithGenLocalState(genState),
	)

	// Pre-pass: runtime-control macro expansion. Loop and Parallel are
	// both compiled as single outer nodes backed by a sub-workflow.
	// Their body members are tracked in `macroMembers` so the main pass
	// skips those nodes in the outer graph.
	macroMembers := make(map[string]bool)
	macroNodes := make(map[string]*compose.WorkflowNode)
	for cpnID, comp := range c.Components {
		switch {
		case strings.EqualFold(comp.Obj.ComponentName, "Loop"):
			exp, err := buildLoopExpansion(ctx, c, cpnID)
			if err != nil {
				return nil, err
			}
			var opts []workflowx.LoopOption
			opts = append(opts, workflowx.WithLoopStream(workflowx.LoopStreamEveryIteration))
			opts = append(opts, workflowx.WithLoopStatePersistence(exp.snapshot, exp.restore))
			opts = append(opts, workflowx.WithLoopLifecycleHooks(
				func(ctx context.Context, input any) {
					state, _ := runtime.GetStateFromContext(ctx)
					in, _ := input.(map[string]any)
					nodeStartedAt(ctx, state, cpnID, comp.Obj.ComponentName, comp.Obj.ComponentName, in)
				},
				func(ctx context.Context, loopErr error) {
					state, _ := runtime.GetStateFromContext(ctx)
					nodeFinishedNow(ctx, state, cpnID, comp.Obj.ComponentName, comp.Obj.ComponentName, loopErr)
				},
			))
			if exp.MaxIters > 0 {
				opts = append(opts, workflowx.WithLoopMaxIterations(exp.MaxIters))
			}
			node, err := workflowx.AddLoopNode[map[string]any](
				ctx, wf, cpnID, exp.Sub, exp.ShouldQuit, opts...,
			)
			if err != nil {
				return nil, fmt.Errorf("agent: install loop %q: %w", cpnID, err)
			}
			macroNodes[cpnID] = node
			for m := range exp.Members {
				setAgentNodeParent(ctx, m, cpnID)
				macroMembers[m] = true
			}
		case strings.EqualFold(comp.Obj.ComponentName, "Parallel"):
			exp, err := buildParallelExpansion(ctx, c, cpnID)
			if err != nil {
				return nil, err
			}
			node := wf.AddGraphNode(cpnID, exp.Graph,
				compose.WithNodeName(cpnID),
				compose.WithStatePreHandler[map[string]any, *CanvasState](func(ctx context.Context, in map[string]any, state *CanvasState) (map[string]any, error) {
					nodeStartedAt(ctx, state, cpnID, comp.Obj.ComponentName, comp.Obj.ComponentName, in)
					return statePre(ctx, in, state)
				}),
				compose.WithStatePostHandler[map[string]any, *CanvasState](func(ctx context.Context, out map[string]any, state *CanvasState) (map[string]any, error) {
					result, postErr := statePost(ctx, out, state)
					nodeFinishedNow(ctx, state, cpnID, comp.Obj.ComponentName, comp.Obj.ComponentName, postErr, result)
					return result, postErr
				}),
			)
			macroNodes[cpnID] = node
			for m := range exp.Members {
				setAgentNodeParent(ctx, m, cpnID)
				macroMembers[m] = true
			}
		}
	}

	// Pass 1: register every node and remember its upstream list so we can
	// wire edges in a second pass (Compose disallows AddInput before the
	// upstream exists). Skip macro cpns and their sub-graph members —
	// they live in `macroNodes` and inside the sub-workflow respectively.
	//
	// Component-routing rules per cpn (centralised in buildNodeBody):
	//
	//   1. component_name is in legacyNoOpNames (e.g. "ExitLoop") →
	//      dedicated no-op echo lambda with __legacy_noop__ tag.
	//   2. runtime.DefaultFactory() registered → factory-built real
	//      component invoked per iteration.
	//   3. no factory registered → placeholder body (canvas-only test
	//      fallback; production wiring always registers a factory via
	//      component.init()).
	type pendingEdge struct {
		cpn string
		up  string
	}
	pending := make([]pendingEdge, 0, 4*len(c.Components))
	nodes := make(map[string]*compose.WorkflowNode, len(c.Components))
	for cpnID := range c.Components {
		// Macro cpns are already registered in the pre-pass. We
		// still need to record their upstream edges so Pass 2 can wire
		// `upstream -> macro`.
		if _, isMacro := macroNodes[cpnID]; isMacro {
			for _, up := range c.Components[cpnID].Upstream {
				pending = append(pending, pendingEdge{cpn: cpnID, up: up})
			}
			continue
		}
		if macroMembers[cpnID] {
			continue
		}
		obj := c.Components[cpnID].Obj
		name := obj.ComponentName
		if name == "" {
			return nil, fmt.Errorf("agent: component %q has empty component_name", cpnID)
		}
		nodeOpts := resolveComponentExecutionOptions(c, cpnID, name)
		body, err := buildNodeBodyWithOptions(ctx, cpnID, name, c.Components[cpnID].DisplayName, obj.Params, nodeOpts)
		if err != nil {
			return nil, err
		}
		// Per-node statePre/statePost wrappers close over cpnID and
		// component metadata so they can emit node_started /
		// node_finished events at the correct per-node lifecycle
		// points. The events channel and run metadata are read from
		// the context via WithRunMeta / GetRunMeta (populated by the
		// service layer before invoke).
		componentName := c.Components[cpnID].Obj.ComponentName
		nodePre := func(ctx context.Context, in map[string]any, state *CanvasState) (map[string]any, error) {
			nodeStartedAt(ctx, state, cpnID, componentName, componentName, in)
			return statePre(ctx, in, state)
		}
		nodePost := func(ctx context.Context, out map[string]any, state *CanvasState) (map[string]any, error) {
			result, postErr := statePost(ctx, out, state)
			if postErr == nil && runtime.IsDeferredStream(result["content"]) {
				// Python keeps the Agent node pending while Message consumes its
				// partial generator. Message completes this callback after the
				// deferred stream closes.
				runtime.RegisterDeferredNode(ctx, cpnID, func(nodeErr error) {
					targetState := state
					if ctxState, _ := runtime.GetStateFromContext(ctx); ctxState != nil {
						targetState = ctxState
					}
					nodeFinishedNow(ctx, targetState, cpnID, componentName, componentName, nodeErr)
				})
			} else {
				nodeFinishedNow(ctx, state, cpnID, componentName, componentName, postErr, result)
			}
			return result, postErr
		}
		// Eino skips statePost on errors, so persist failed node outputs here.
		nodeBody := func(ctx context.Context, in map[string]any) (map[string]any, error) {
			out, invokeErr := body(withAgentNodeParent(ctx, cpnID), in)
			if invokeErr == nil || IsInterruptError(invokeErr) {
				return out, invokeErr
			}
			if out == nil {
				out = make(map[string]any, 2)
			}
			out["__cpn_id__"] = cpnID
			stateErr := compose.ProcessState(ctx, func(ctx context.Context, state *CanvasState) error {
				_, postErr := statePost(ctx, out, state)
				nodeFinishedNow(ctx, state, cpnID, componentName, componentName, invokeErr, out)
				return postErr
			})
			return out, errors.Join(invokeErr, stateErr)
		}
		lambda := compose.InvokableLambda[map[string]any, map[string]any](nodeBody)
		node := wf.AddLambdaNode(cpnID, lambda,
			compose.WithStatePreHandler[map[string]any, *CanvasState](nodePre),
			compose.WithStatePostHandler[map[string]any, *CanvasState](nodePost),
			compose.WithNodeName(cpnID),
		)
		nodes[cpnID] = node
		for _, up := range c.Components[cpnID].Upstream {
			pending = append(pending, pendingEdge{cpn: cpnID, up: up})
		}
	}

	// Pass 2: wire edges. Skip self-edges and edges to unknown upstreams —
	// those would be a DSL bug; BuildWorkflow returns an error so the
	// orchestrator can surface a clear failure (better than a silent
	// non-trigger).
	//
	// Multi-upstream handling: eino's Workflow only allows ONE actual data
	// input per node (subsequent AddInput without FieldMapping triggers
	// "entire output has already been mapped"). For diamond / merge
	// topologies, the first upstream carries data; the rest register as
	// exec-only dependencies via AddDependency so the node waits for
	// them but doesn't try to consume a second data source. Component
	// bodies that need to merge multi-source inputs switch to explicit
	// FieldMapping via the StatePreHandler (see scheduler.go's
	// statePre implementation).
	//
	// An upstream may be a regular node OR a Loop node (registered in
	// the pre-pass). Both are valid edge sources. Symmetrically, the
	// downstream may itself be a Loop node — in that case we resolve
	// the *compose.WorkflowNode via loopNodes rather than nodes.
	resolveNode := func(id string) *compose.WorkflowNode {
		if n, ok := nodes[id]; ok {
			return n
		}
		if n, ok := macroNodes[id]; ok {
			return n
		}
		return nil
	}
	wired := make(map[pendingEdge]struct{}, len(pending))
	first := make(map[string]bool, len(c.Components))
	wireOne := func(e pendingEdge) error {
		if _, ok := wired[e]; ok {
			return nil
		}
		wired[e] = struct{}{}
		if e.cpn == e.up {
			return fmt.Errorf("agent: self-edge on %q", e.cpn)
		}
		if resolveNode(e.up) == nil {
			return fmt.Errorf("agent: component %q has unknown upstream %q", e.cpn, e.up)
		}
		cpnNode := resolveNode(e.cpn)
		if cpnNode == nil {
			return fmt.Errorf("agent: pending edge references unknown cpn %q", e.cpn)
		}
		if messageEdgeIsOrderingOnly(c, e.up) {
			// This edge leaves a Message. Wait for it, but do not copy
			// its output. Edges into a Message are wired above and still
			// copy the previous node's output, including the final message.
			// When nothing else supplies data, read the workflow input
			// without a direct edge from START, so an unselected branch
			// does not run this node.
			cpnNode.AddDependency(e.up)
			if !first[e.cpn] {
				cpnNode.AddInputWithOptions(compose.START, nil, compose.WithNoDirectDependency())
				first[e.cpn] = true
			}
			return nil
		}
		if !first[e.cpn] {
			cpnNode.AddInput(e.up)
			first[e.cpn] = true
		} else {
			cpnNode.AddDependency(e.up)
		}
		return nil
	}
	var messageEdges []pendingEdge
	for _, e := range pending {
		if messageEdgeIsOrderingOnly(c, e.up) {
			messageEdges = append(messageEdges, e)
			continue
		}
		if err := wireOne(e); err != nil {
			return nil, err
		}
	}
	for _, e := range messageEdges {
		if err := wireOne(e); err != nil {
			return nil, err
		}
	}

	// Pass 2.5: install MultiBranch edges for runtime-control parents.
	// Switch / Categorize produce a `_next` output identifying which
	// downstream child should run at runtime. Without this pass every
	// declared child fires unconditionally (Pass 2 wired AddInput from
	// parent to every child); the branch adds a control-only gate so
	// only the chosen child is executed. The AddInput edges stay in
	// place — they carry the data path; the branch carries the control
	// path. See multibranch.go for the full rationale.
	wireMultiBranches(wf, c, macroMembers)

	// Pass 3: wire start nodes (no upstream) from compose.START, and wire
	// terminal nodes (no downstream) to compose.END. eino
	// tracks start/end membership by these explicit wirings — without
	// them, Compile() returns "start node not set" / "end node not set".
	//
	// Multiple terminals use distinct field mappings into a gather node.
	// Branch pruning lets it collect only the leaves selected in this run.
	//
	// A "start" node with no upstream gets an empty input from START so
	// eino registers it as a workflow entry point. FieldMapping is nil
	// because the placeholder lambdas just echo whatever they receive.
	//
	// Loop nodes are wired here too: a Loop is START if it has no
	// upstream; it is END if it has no downstream in the outer graph
	// (a downstream that's also a sub-graph member doesn't count — that
	// node is part of the loop's body, not the outer graph's edge).
	terminals := make([]string, 0, len(c.Components))
	roots := make(map[string]bool)
	entries := make(map[string]bool)
	for cpnID, comp := range c.Components {
		if !macroMembers[cpnID] && len(comp.Upstream) == 0 && !first[cpnID] {
			roots[cpnID] = true
			if strings.EqualFold(comp.Obj.ComponentName, "Begin") || strings.EqualFold(comp.Obj.ComponentName, "File") {
				entries[cpnID] = true
			}
		}
		if node, isMacro := macroNodes[cpnID]; isMacro {
			// Macro parents with no upstream are START nodes. Parents
			// with upstream had their AddInput wired in Pass 2 already.
			if len(comp.Upstream) == 0 && !first[cpnID] {
				node.AddInput(compose.START)
			}
			hasOuterDownstream := false
			for _, down := range comp.Downstream {
				if macroMembers[down] {
					continue
				}
				hasOuterDownstream = true
				break
			}
			if !hasOuterDownstream {
				terminals = append(terminals, cpnID)
			}
			continue
		}
		if macroMembers[cpnID] {
			continue
		}
		if len(comp.Upstream) == 0 {
			nodes[cpnID].AddInput(compose.START)
		}
		if len(comp.Downstream) == 0 {
			terminals = append(terminals, cpnID)
		}
	}

	if len(entries) > 0 && len(entries) < len(roots) {
		// Branch pruning skips disconnected roots and their terminal dependencies.
		wf.AddBranch(compose.START, compose.NewGraphMultiBranch(
			func(context.Context, map[string]any) (map[string]bool, error) {
				return entries, nil
			}, roots))
	}

	if err := wireWorkflowTerminals(wf, terminals, "", true); err != nil {
		return nil, err
	}

	return wf, nil
}

// messageEdgeIsOrderingOnly reports that an edge leaving a Message only
// schedules the next node. Message output is not that node's input.
// The check looks at the upstream id, so an edge whose target is a
// Message still carries the previous node's output into that Message.
func messageEdgeIsOrderingOnly(c *Canvas, upstreamID string) bool {
	if c == nil {
		return false
	}
	comp, ok := c.Components[upstreamID]
	if !ok {
		return false
	}
	return strings.EqualFold(comp.Obj.ComponentName, "Message")
}

// directMessageDownstream reports whether a component may hand a deferred
// stream to its downstream consumers. Only a direct Message child enables lazy
// Agent execution, and only when EVERY direct downstream is a Message that
// ends the branch. A Message that itself continues is a status line: the
// Agent must run eagerly and write a real value, or the stream is never
// opened and later nodes observe the unresolved placeholder.
//
// A mixed graph (Agent -> [Agent, Message]) must keep eager execution: the
// deferred stream is opaque to non-Message consumers, which would otherwise
// observe the lazy object instead of the semantic answer. An empty downstream
// list keeps eager execution as before. Intermediate nodes must not
// accidentally change the Agent's execution mode.
func directMessageDownstream(c *Canvas, cpnID string) bool {
	if c == nil {
		return false
	}
	comp, ok := c.Components[cpnID]
	if !ok || len(comp.Downstream) == 0 {
		return false
	}
	for _, downID := range comp.Downstream {
		down, ok := c.Components[downID]
		if !ok || !strings.EqualFold(down.Obj.ComponentName, "Message") {
			return false
		}
		if len(down.Downstream) > 0 {
			return false
		}
	}
	return true
}

func messageConsumesComponent(c *Canvas, msgID, cpnID string) bool {
	if c == nil {
		return false
	}
	msgComp, ok := c.Components[msgID]
	if !ok {
		return false
	}
	text := ""
	if v, ok := msgComp.Obj.Params["text"].(string); ok {
		text = v
	} else {
		switch x := msgComp.Obj.Params["content"].(type) {
		case string:
			text = x
		case []string:
			text = strings.Join(x, "")
		case []any:
			parts := make([]string, 0, len(x))
			for _, item := range x {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					parts = append(parts, s)
				}
			}
			text = strings.Join(parts, "")
		}
	}
	return common.ContainsFold(text, cpnID+"@")
}

// Use the effective model inputs for presentation, independently of whether
// the scheduler deferred the call or the response was successfully parsed.
func (obj CanvasComponentObj) structuredMessageOutput(inputs map[string]any) bool {
	jsonOutput, schema := obj.Params["json_output"], obj.Params["output_structure"]
	if isLLMComponent(obj.ComponentName) {
		if enabled, ok := inputs["json_output"].(bool); ok {
			jsonOutput = enabled
		}
		if override, ok := inputs["output_structure"].(map[string]any); ok {
			schema = override
		}
		// LLM post-processing accepts even an empty key set. An empty static
		// schema alone does not disable streaming at scheduling time.
		if m, ok := schema.(map[string]any); ok && m != nil {
			return true
		}
	} else {
		for _, params := range []map[string]any{inputs, obj.Params} {
			if m, _ := params["output_structure"].(map[string]any); len(m) > 0 {
				return true
			}
			outputs, _ := params["outputs"].(map[string]any)
			structured, _ := outputs["structured"].(map[string]any)
			if len(structured) > 0 {
				return true
			}
		}
	}
	return hasStructuredOutput(jsonOutput, schema)
}

func hasStructuredOutput(jsonOutput, schema any) bool {
	if jsonOutput == true {
		return true
	}
	if s, ok := jsonOutput.(string); ok && strings.EqualFold(s, "true") {
		return true
	}
	switch m := schema.(type) {
	case map[string]any:
		return len(m) > 0
	case map[string]string:
		return len(m) > 0
	}
	return false
}

func isLLMComponent(name string) bool {
	return strings.EqualFold(name, "LLM") || strings.EqualFold(name, "Generate")
}

func resolveComponentExecutionOptions(c *Canvas, cpnID string, name string) runtime.ComponentExecutionOptions {
	deferToMessage := directMessageDownstream(c, cpnID)
	if c != nil {
		// Exception routing needs the producer's actual result before choosing a path.
		if method, _ := c.Components[cpnID].Obj.Params["exception_method"].(string); method != "" {
			deferToMessage = false
		}
	}
	isAgent := strings.EqualFold(name, "Agent")
	isLLM := isLLMComponent(name)
	deferLLM := false
	if isLLM && deferToMessage && c != nil {
		comp, ok := c.Components[cpnID]
		if ok && len(comp.Downstream) == 1 && messageConsumesComponent(c, comp.Downstream[0], cpnID) {
			if !hasStructuredOutput(comp.Obj.Params["json_output"], comp.Obj.Params["output_structure"]) {
				deferLLM = true
			}
		}
	}
	return runtime.ComponentExecutionOptions{
		DeferAgentToMessage:        deferToMessage && isAgent,
		ShareAgentResult:           deferToMessage && isAgent && len(c.Components[cpnID].Downstream) > 1,
		DeferLLMToMessage:          deferLLM,
		SuppressAgentMessageEvents: isAgent && !deferToMessage,
	}
}

func wireWorkflowTerminals(
	wf *compose.Workflow[map[string]any, map[string]any],
	terminals []string,
	fallback string,
	useFieldMapping bool,
) error {
	if len(terminals) == 0 {
		if fallback == "" {
			return fmt.Errorf("agent: end node not set")
		}
		terminals = []string{fallback}
	}

	addEndInput := func(nodeID string) {
		if useFieldMapping {
			wf.End().AddInput(nodeID, compose.ToField(nodeID))
			return
		}
		wf.End().AddInput(nodeID)
	}

	if len(terminals) == 1 {
		addEndInput(terminals[0])
		return nil
	}

	// Keep checkpoint mappings stable across builds. Every terminal has the
	// same data/control role, regardless of component map enumeration order.
	terminals = append([]string(nil), terminals...)
	sort.Strings(terminals)
	gatherNode := wf.AddLambdaNode(
		terminalMergeNodeID,
		compose.InvokableLambda[map[string]any, map[string]any](
			func(_ context.Context, in map[string]any) (map[string]any, error) {
				if !useFieldMapping {
					for _, terminalID := range terminals {
						if output, ok := in[terminalID].(map[string]any); ok && output != nil {
							return output, nil
						}
					}
				}
				return in, nil
			},
		),
		compose.WithNodeName(terminalMergeNodeID),
	)
	for _, terminalID := range terminals {
		gatherNode.AddInput(terminalID, compose.ToField(terminalID))
	}
	wf.End().AddInput(terminalMergeNodeID)
	return nil
}
