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

// loop_subgraph.go — Loop macro expansion for BuildWorkflow.
//
// The RAGFlow DSL expresses a loop as a parent Loop component with a
// chain of downstream body components. In the Go port we collapse this
// to a SINGLE eino node by:
//  1. Collecting the Loop's downstream descendants into a sub-graph
//     (a *compose.Workflow[map[string]any, map[string]any]).
//  2. Prepending a synthetic "LoopInit" lambda that resolves the DSL's
//     `loop_variables` and writes them into the per-run CanvasState
//     under `state.Outputs[loopID][name]`, then passes the outer input
//     through.
//  3. Translating the DSL's `loop_termination_condition` list into a
//     `workflowx.LoopCondition[map[string]any]` closure that reads the
//     same state slots via `state.GetVar` on every iteration.
//
// The actual installation into the outer graph is done by BuildWorkflow
// (canvas.go) via workflowx.AddLoopNode, which registers the resulting
// *WorkflowNode inside the outer *compose.Workflow.
package canvas

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"ragflow/internal/common"
	"slices"
	"strings"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/agent/workflowx"

	"github.com/cloudwego/eino/compose"
)

// loopExpansion holds the two artifacts produced by buildLoopExpansion
// and consumed by BuildWorkflow to install the loop node.
type loopExpansion struct {
	Sub        *compose.Workflow[map[string]any, map[string]any]
	ShouldQuit workflowx.LoopCondition[map[string]any]
	MaxIters   int
	Members    map[string]bool // cpn_ids consumed by the sub-graph; caller skips these in the main pass.
	snapshot   func(context.Context) ([]byte, error)
	restore    func(context.Context, []byte) error
}

// buildLoopExpansion constructs the sub-workflow + termination condition
// for the given Loop cpn. It does NOT touch the outer workflow — the
// caller is responsible for installing the result via
// workflowx.AddLoopNode and for skipping the members in the main
// BuildWorkflow pass.
//
// Parameters:
//
//	c      — the parent Canvas (DSL representation).
//	loopID — the cpn_id of the Loop component being expanded.
//
// The returned `Members` is the set of cpn_ids that the expansion
// consumed as body nodes. BuildWorkflow must skip these when iterating
// `c.Components` in the main pass (they will be wired inside the
// sub-graph, not the outer graph).
func buildLoopExpansion(ctx context.Context, c *Canvas, loopID string) (*loopExpansion, error) {
	if c == nil {
		return nil, fmt.Errorf("agent: nil canvas")
	}
	if loopID == "" {
		return nil, fmt.Errorf("agent: buildLoopExpansion: empty loopID")
	}
	if _, ok := c.Components[loopID]; !ok {
		return nil, fmt.Errorf("agent: buildLoopExpansion: unknown cpn %q", loopID)
	}

	loopComp := c.Components[loopID]
	// Loop expansion bypasses normal node construction; validate its params here.
	if _, err := buildNodeBody(ctx, loopID, "Loop", "", loopComp.Obj.Params); err != nil {
		return nil, fmt.Errorf("agent: loop %q: %w", loopID, err)
	}

	members := collectLoopMembers(c, loopID)

	initValues, err := resolveInitialVariables(loopComp.Obj.Params)
	if err != nil {
		return nil, fmt.Errorf("agent: loop %q: %w", loopID, err)
	}

	shouldQuit, err := translateLoopCondition(loopID, loopComp.Obj.Params)
	if err != nil {
		return nil, fmt.Errorf("agent: loop %q: %w", loopID, err)
	}

	maxIters := readMaxLoopCount(loopComp.Obj.Params)

	sub, err := buildSubWorkflow(ctx, c, members, loopID, initValues)
	if err != nil {
		return nil, fmt.Errorf("agent: loop %q: %w", loopID, err)
	}

	return &loopExpansion{
		Sub:        sub,
		ShouldQuit: shouldQuit,
		MaxIters:   maxIters,
		Members:    members,
		snapshot: func(ctx context.Context) ([]byte, error) {
			return snapshotLoopOutputs(ctx, loopID, members)
		},
		restore: func(ctx context.Context, data []byte) error {
			return restoreLoopOutputs(ctx, loopID, members, data)
		},
	}, nil
}

// collectDescendants returns the set of cpn_ids reachable from root via
// downstream edges, NOT including root itself. The BFS stops at the
// back-edge to root (i.e. a node whose Downstream contains root). This
// prevents infinite recursion on cyclic graphs.
func collectLoopMembers(c *Canvas, loopID string) map[string]bool {
	members := collectGroupedMembers(c, loopID)
	if len(members) > 0 {
		return members
	}
	return collectDescendants(c, loopID)
}

func collectDescendants(c *Canvas, root string) map[string]bool {
	visited := make(map[string]bool)
	var queue []string
	for _, child := range c.Components[root].Downstream {
		if child == root {
			continue
		}
		if !visited[child] {
			visited[child] = true
			queue = append(queue, child)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, child := range c.Components[cur].Downstream {
			if child == root || child == cur {
				continue
			}
			if !visited[child] {
				visited[child] = true
				queue = append(queue, child)
			}
		}
	}
	return visited
}

// buildSubWorkflow constructs a fresh *compose.Workflow[map[string]any,
// map[string]any] containing one node per member cpn, plus a synthetic
// "LoopInit" entry node that seeds the loop variables into the per-run
// state. Edges within the sub-graph mirror the canvas's Downstream
// relations. The sub-workflow's START wires to LoopInit; the END wires
// to whichever member has no downstream within the sub-graph (the
// "tail" of the body).
//
// Body nodes are built through buildNodeBody so they share the same
// legacy-no-op / factory / placeholder routing as the outer graph,
// and receive the same statePre / statePost handlers so loop body
// outputs land in CanvasState.Outputs alongside outer-node outputs.
func buildSubWorkflow(
	ctx context.Context,
	c *Canvas,
	members map[string]bool,
	loopID string,
	initValues map[string]initVarSpec,
) (*compose.Workflow[map[string]any, map[string]any], error) {
	_ = ctx
	sub := compose.NewWorkflow[map[string]any, map[string]any]()
	nodes := make(map[string]*compose.WorkflowNode, len(members)+1)

	// Synthetic entry: writes loop variables into the per-run state
	// the FIRST TIME the sub-workflow runs, then returns the input
	// map unchanged. Subsequent iterations skip the seeding so the
	// body's mutations accumulate across iterations — otherwise a
	// VariableAssigner that increments `counter` would be clobbered
	// back to its initial value at the top of every iteration and
	// the loop could never terminate on a condition that watches the counter.
	//
	// "First time" is detected by checking whether the loop's state
	// bucket already holds the variable: a missing bucket entry
	// (GetVar returns nil with no error) means the loop has not yet
	// seeded; any non-nil value means the body already wrote it on
	// a prior iteration. This is safe even for "zero-init" loop
	// variables (number→0, string→"") because Go's typed zero
	// values are non-nil when stored back through SetVar.
	//
	// input_mode dispatch:
	//   "constant"  → use the literal value from the DSL
	//   "variable"  → dereference the value as a state ref via
	//                 state.GetVar; store the resolved value
	//                 (or nil if the ref is unresolvable)
	//   "" (zero)   → use the type-derived zero value (resolved at
	//                 build time by resolveLoopVarValue)
	initNode := sub.AddLambdaNode(loopInitKey,
		compose.InvokableLambda(func(ctx context.Context, in map[string]any) (map[string]any, error) {
			state, err := GetStateFromContext(ctx)
			if err != nil || state == nil {
				return in, nil
			}
			for k, spec := range initValues {
				existing, _ := state.GetVar(loopID + "@" + k)
				if existing != nil {
					continue
				}
				v := spec.Value
				if spec.InputMode == "variable" {
					ref, _ := spec.Value.(string)
					resolved, err := state.GetVar(ref)
					if err != nil {
						return nil, fmt.Errorf("agent: loop %q init: variable %q ref %q: %w", loopID, k, ref, err)
					}
					v = resolved
				}
				state.SetVar(loopID, k, v)
			}
			return in, nil
		}),
	)
	nodes[loopInitKey] = initNode

	// Body nodes: each member becomes a real factory-built (or
	// placeholder, when no factory is registered) component invoke
	// wrapped by withStateBracket so it shares the same state
	// snapshot / result-persistence contract as outer-graph nodes.
	// We do NOT use eino's StatePreHandler / StatePostHandler here
	// because the sub-workflow has no WithGenLocalState of its own:
	// state flows in through ctx (runtime.WithState) attached by
	// the caller, and is read back via runtime.GetStateFromContext
	// inside withStateBracket. This is what lets a Loop body
	// actually mutate CanvasState (e.g. VariableAssigner
	// incrementing the loop counter) so the LoopCondition closure
	// can observe the change on the next iteration.
	for cpnID := range members {
		name := c.Components[cpnID].Obj.ComponentName
		if name == "" {
			return nil, fmt.Errorf("agent: loop %q member %q has empty component_name", loopID, cpnID)
		}
		nodeOpts := resolveComponentExecutionOptions(c, cpnID, name)
		body, err := buildNodeBodyWithOptions(ctx, cpnID, name, c.Components[cpnID].DisplayName, c.Components[cpnID].Obj.Params, nodeOpts)
		if err != nil {
			return nil, err
		}
		nodes[cpnID] = sub.AddLambdaNode(cpnID,
			compose.InvokableLambda[map[string]any, map[string]any](withStateBracket(cpnID, name, body)),
			compose.WithNodeName(cpnID),
		)
	}

	branchTargets := wireMultiBranches(sub, subCanvasForMembers(c, members), nil)

	for id := range members {
		// The loop's own edge enters through the synthetic initializer.
		// Other external nodes do not belong to this workflow.
		upstreams := c.Components[id].Upstream
		sources := make([]string, 0, len(upstreams))
		for _, up := range upstreams {
			switch {
			case up == loopID:
				sources = append(sources, loopInitKey)
			case members[up]:
				sources = append(sources, up)
			}
		}
		wireNodeInputs(c, nodes[id], id, sources, branchTargets, loopInitKey)
	}

	// Wire END: every member that has no downstream within the
	// sub-graph is a sub-graph terminal. Multi-terminal loop bodies
	// need the same merge-node treatment as outer workflows; otherwise
	// eino's END node rejects repeated output mappings during compile.
	hasDownstream := make(map[string]bool, len(members))
	for cpnID := range members {
		for _, down := range c.Components[cpnID].Downstream {
			if members[down] {
				hasDownstream[cpnID] = true
				break
			}
		}
	}
	terminals := make([]string, 0, len(members))
	for cpnID := range members {
		if hasDownstream[cpnID] {
			continue
		}
		if isLegacyNoOp(c.Components[cpnID].Obj.ComponentName) {
			if strings.EqualFold(c.Components[cpnID].Obj.ComponentName, "ExitLoop") {
				terminals = append(terminals, cpnID)
			}
			continue
		}
		terminals = append(terminals, cpnID)
	}
	if err := wireWorkflowTerminals(sub, terminals, loopInitKey, false); err != nil {
		return nil, err
	}

	// Wire START. The synthetic init node is the sub-workflow's
	// entry; eino's Workflow requires every start node to be wired
	// from compose.START explicitly. The init node takes the
	// sub-workflow's input (the per-iteration `prev`) and seeds the
	// loop variables into state.
	initNode.AddInput(compose.START)

	return sub, nil
}

// A variables-only snapshot is an arbitrary JSON object or null. Tag the
// component map outside the JSON so no user variable can be mistaken for it.
const loopOutputsPrefix = "outputs:"

func snapshotLoopOutputs(ctx context.Context, loopID string, members map[string]bool) ([]byte, error) {
	state, err := GetStateFromContext(ctx)
	if err != nil || state == nil {
		return nil, err
	}
	// Completed body nodes won't run again when the sub-workflow resumes.
	outputs := state.Snapshot()
	for id, values := range outputs {
		if id != loopID && !members[id] {
			delete(outputs, id)
			continue
		}
		// An unopened stream is a request-local callback, not a completed result.
		if members[id] && runtime.IsDeferredStream(values["content"]) {
			delete(values, "content")
		}
	}
	data, err := json.Marshal(outputs)
	if err != nil {
		return nil, err
	}
	return append([]byte(loopOutputsPrefix), data...), nil
}

func restoreLoopOutputs(ctx context.Context, loopID string, members map[string]bool, data []byte) error {
	state, err := GetStateFromContext(ctx)
	if err != nil || state == nil {
		return err
	}
	var outputs map[string]map[string]any
	if payload, ok := bytes.CutPrefix(data, []byte(loopOutputsPrefix)); ok {
		if err := runtime.UnmarshalCheckpointJSON(payload, &outputs); err != nil {
			return err
		}
	} else {
		var values map[string]any
		if err := runtime.UnmarshalCheckpointJSON(data, &values); err != nil {
			return err
		}
		outputs = map[string]map[string]any{loopID: values}
	}
	for id, values := range outputs {
		if id != loopID && !members[id] {
			continue
		}
		for name, value := range values {
			state.SetVar(id, name, value)
		}
	}
	return nil
}

func subCanvasForMembers(c *Canvas, members map[string]bool) *Canvas {
	if c == nil {
		return nil
	}
	sub := &Canvas{
		Components: make(map[string]CanvasComponent, len(members)),
	}
	for id := range members {
		comp, ok := c.Components[id]
		if !ok {
			continue
		}
		sub.Components[id] = comp
	}
	return sub
}

// loopInitKey is the synthetic cpn_id used for the LoopInit entry node
// inside the sub-workflow. Using a reserved key avoids collisions with
// user-defined cpn_ids.
const loopInitKey = "__loop_init__"

// initVarSpec carries the per-variable info the init lambda needs to
// decide how to seed the loop variable into the per-run state.
//
// For input_mode == "variable", Value is the ref string to dereference
// at init time via state.GetVar; for "constant", Value is used as-is;
// for "" (zero-init), Value is the type-derived zero (resolved at build
// time by resolveLoopVarValue) and the init lambda stores it directly.
type initVarSpec struct {
	Value     any
	InputMode string
}

// resolveInitialVariables applies input_mode dispatch to a list of
// loop_variable entries:
//
//	input_mode == "variable"  → returns the ref string in Value
//	                            (the init lambda dereferences it at
//	                            runtime via state.GetVar; resolution
//	                            is deferred because this helper is
//	                            state-free).
//	input_mode == "constant"  → Value is the literal value.
//	otherwise (zero-init)     → Value is the type-based zero value.
//
// The init lambda (buildSubWorkflow) iterates the returned map and
// writes each Value into the per-run state under
// `state.Outputs[loopID][name]`. The "variable" dereference happens
// there, in the lambda body, where the live CanvasState is available.
func resolveInitialVariables(params map[string]any) (map[string]initVarSpec, error) {
	rawList, _ := params["loop_variables"].([]any)
	out := make(map[string]initVarSpec, len(rawList))
	for i, raw := range rawList {
		item, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("loop_variable[%d]: not a map", i)
		}
		name, inputMode, value, typ, err := readLoopVarFields(item)
		if err != nil {
			return nil, err
		}
		v, err := resolveLoopVarValue(inputMode, value, typ)
		if err != nil {
			return nil, fmt.Errorf("loop_variable[%d] %q: %w", i, name, err)
		}
		out[name] = initVarSpec{Value: v, InputMode: inputMode}
	}
	return out, nil
}

func readLoopVarFields(item map[string]any) (name, inputMode string, value, typ any, err error) {
	if item == nil {
		return "", "", nil, nil, fmt.Errorf("nil loop_variable entry")
	}
	vRaw, hasVar := item["variable"]
	imRaw, hasIM := item["input_mode"]
	valRaw, hasVal := item["value"]
	typeRaw, hasType := item["type"]

	if !hasVar || vRaw == nil {
		return "", "", nil, nil, fmt.Errorf("loop_variable is not complete (missing 'variable')")
	}
	if !hasIM || imRaw == nil {
		return "", "", nil, nil, fmt.Errorf("loop_variable is not complete (missing 'input_mode')")
	}
	if !hasVal {
		return "", "", nil, nil, fmt.Errorf("loop_variable is not complete (missing 'value')")
	}
	if !hasType || typeRaw == nil {
		return "", "", nil, nil, fmt.Errorf("loop_variable is not complete (missing 'type')")
	}

	name, _ = vRaw.(string)
	if name == "" {
		name = fmt.Sprintf("%v", vRaw)
	}
	inputMode, _ = imRaw.(string)
	return name, inputMode, valRaw, typeRaw, nil
}

func resolveLoopVarValue(inputMode string, value, typ any) (any, error) {
	switch inputMode {
	case "variable":
		// The "variable" path is handled at init time inside
		// buildSubWorkflow's init lambda, where the state is
		// available. Here we just return the ref string.
		return value, nil
	case "constant":
		return value, nil
	}
	return zeroValueForType(typ), nil
}

// zeroValueForType maps a DSL loop-variable type name to its zero value:
//
//	number  → 0
//	string  → ""
//	boolean → false
//	object* → map[string]any{}
//	array*  → []any{}
//	else    → ""
func zeroValueForType(typ any) any {
	s, _ := typ.(string)
	switch {
	case s == "number":
		return 0
	case s == "string":
		return ""
	case s == "boolean":
		return false
	case strings.HasPrefix(s, "object"):
		return map[string]any{}
	case strings.HasPrefix(s, "array"):
		return []any{}
	}
	return ""
}

// translateLoopCondition converts the DSL's loop_termination_condition
// list into a workflowx.LoopCondition[map[string]any] closure.
//
// The closure reads each condition's variable via
// `state.GetVar(loopID + "." + variable)` on every iteration, applies
// the operator, and combines results via the configured logical
// operator ("and" by default, "or" otherwise).
//
// The closure's per-iteration cost is one state lookup per condition —
// no allocations once the conditions slice is captured.
func translateLoopCondition(loopID string, params map[string]any) (workflowx.LoopCondition[map[string]any], error) {
	rawList, _ := params["loop_termination_condition"].([]any)
	conditions := make([]loopConditionSpec, 0, len(rawList))
	for i, raw := range rawList {
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("loop_termination_condition[%d]: not a map", i)
		}
		variable, hasVar := m["variable"].(string)
		operator, hasOp := m["operator"].(string)
		if !hasVar || variable == "" {
			return nil, fmt.Errorf("loop_termination_condition[%d] is incomplete (missing 'variable')", i)
		}
		if !hasOp || operator == "" {
			return nil, fmt.Errorf("loop_termination_condition[%d] is incomplete (missing 'operator')", i)
		}
		inputMode, _ := m["input_mode"].(string)
		if inputMode == "" {
			inputMode = "constant"
		}
		conditions = append(conditions, loopConditionSpec{
			Variable:  variable,
			Operator:  operator,
			Value:     m["value"],
			InputMode: inputMode,
		})
	}
	logicalOp, _ := params["logical_operator"].(string)
	if logicalOp == "" {
		logicalOp = "and"
	}
	if logicalOp != "and" && logicalOp != "or" {
		return nil, fmt.Errorf("invalid logical_operator %q (want 'and' or 'or')", logicalOp)
	}

	return func(ctx context.Context, _ int, _, _ map[string]any) (bool, error) {
		// The condition is evaluated at the end of each iteration.
		// We need access to the per-run state to read loop variables
		// and other DSL variables. The workflowx lambda passes the
		// loop's outer context into this closure, so
		// canvas.GetStateFromContext works.
		state, err := GetStateFromContext(ctx)
		if err != nil || state == nil {
			return false, fmt.Errorf("loop %q: condition eval: no canvas state in context", loopID)
		}
		if len(conditions) == 0 {
			// No conditions mean the loop only stops at max count
			// — never quit on conditions.
			return false, nil
		}
		// Vacuous starting value: true for AND, false for OR.
		combined := logicalOp == "and"
		for _, spec := range conditions {
			v, err := evalOneLoopCondition(state, loopID, spec)
			if err != nil {
				return false, err
			}
			if logicalOp == "or" {
				combined = combined || v
			} else {
				combined = combined && v
			}
		}
		return combined, nil
	}, nil
}

type loopConditionSpec struct {
	Variable  string
	Operator  string
	Value     any
	InputMode string // "constant" or "variable"
}

// evalOneLoopCondition resolves and evaluates a single condition entry.
// Variable lookup is by full cpn_id path ("loopID.varName" for loop
// variables, or whatever ref the DSL supplies for state-level refs).
func evalOneLoopCondition(state *CanvasState, loopID string, spec loopConditionSpec) (bool, error) {
	// Resolve the right-hand side value.
	var rhs any
	if spec.InputMode == "variable" {
		ref, _ := spec.Value.(string)
		v, err := state.GetVar(ref)
		if err != nil {
			return false, fmt.Errorf("loop %q: condition rhs ref %q: %w", loopID, ref, err)
		}
		rhs = v
	} else if spec.InputMode != "constant" {
		return false, fmt.Errorf("loop %q: invalid input mode %q", loopID, spec.InputMode)
	} else {
		rhs = spec.Value
	}
	// Resolve the variable being tested. The DSL stores either a bare
	// variable name (loop variable) or a full cpn_id@param ref. For
	// loop variables written by the init lambda, the bucket key is
	// "loopID" so the ref is "loopID@name". For arbitrary state refs,
	// the DSL passes the full path.
	ref := spec.Variable
	if !strings.Contains(ref, ".") && !strings.Contains(ref, "@") {
		// Bare name — assume it's a loop variable.
		ref = loopID + "@" + ref
	}
	got, err := state.GetVar(ref)
	if err != nil {
		return false, fmt.Errorf("loop %q: condition lhs ref %q: %w", loopID, ref, err)
	}
	return evaluateCondition(got, spec.Operator, rhs)
}

// evaluateCondition applies type-dispatched comparison operators. The
// operator set is the union of operators used across all type branches —
// at runtime only the branches matching the dynamic type of `varVal` are
// reachable.
func evaluateCondition(varVal any, op string, value any) (bool, error) {
	switch v := varVal.(type) {
	case nil:
		if op == "empty" {
			return true, nil
		}
		return false, nil
	case string:
		return evalStringOp(v, op, value)
	case bool:
		return evalBoolOp(v, op, value)
	case int, int32, int64, uint64, float32, float64, json.Number:
		return evalNumberOp(v, op, value)
	case map[string]any:
		return evalDictOp(v, op, value)
	case []any:
		return evalListOp(v, op, value)
	}
	return false, fmt.Errorf("invalid operator: %s (variable type %T unsupported)", op, varVal)
}

func evalStringOp(s, op string, value any) (bool, error) {
	switch op {
	case "contains":
		vs, _ := value.(string)
		return strings.Contains(s, vs), nil
	case "not contains":
		vs, _ := value.(string)
		return !strings.Contains(s, vs), nil
	case "start with":
		vs, _ := value.(string)
		return strings.HasPrefix(s, vs), nil
	case "end with":
		vs, _ := value.(string)
		return strings.HasSuffix(s, vs), nil
	case "is":
		return s == value, nil
	case "is not":
		return s != value, nil
	case "empty":
		return s == "", nil
	case "not empty":
		return s != "", nil
	}
	return false, fmt.Errorf("invalid operator: %s (string variable)", op)
}

func evalBoolOp(b bool, op string, value any) (bool, error) {
	switch op {
	case "is":
		vb, _ := value.(bool)
		return b == vb, nil
	case "is not":
		vb, _ := value.(bool)
		return b != vb, nil
	case "empty":
		// mirrors `var is None` for booleans
		return b == false && value == nil, nil
	case "not empty":
		return b == true || value != nil, nil
	}
	return false, fmt.Errorf("invalid operator: %s (bool variable)", op)
}

// loopNumericFloat converts a Loop condition operand to float64. It accepts
// everything common.ToFloat does, plus uint64, which common.ToFloat leaves out.
func loopNumericFloat(v any) (float64, bool) {
	if x, ok := v.(uint64); ok {
		return float64(x), true
	}
	return common.ToFloat(v)
}

func evalNumberOp(variable any, op string, value any) (bool, error) {
	n, ok := loopNumericFloat(variable)
	if !ok {
		return false, fmt.Errorf("invalid loop condition number %q", variable)
	}
	cmp, ok := loopNumericFloat(value)
	if !ok && !isNilOp(op) {
		return false, fmt.Errorf("invalid operator: %s (number variable, non-numeric value)", op)
	}
	// Distinct integers from 2^53 on can round to the same float64.
	// When that happens, compare their exact decimal/integer values
	// instead (json.Number, int64, and numeric strings all keep digits).
	if n == cmp && math.Abs(n) >= 1<<53 {
		n, cmp = float64(loopNumberTieBreak(variable, value)), 0
	}
	switch op {
	case "=":
		return n == cmp, nil
	case "≠":
		return n != cmp, nil
	case ">":
		return n > cmp, nil
	case "<":
		return n < cmp, nil
	case "≥":
		return n >= cmp, nil
	case "≤":
		return n <= cmp, nil
	case "empty":
		return value == nil, nil
	case "not empty":
		return value != nil, nil
	}
	return false, fmt.Errorf("invalid operator: %s (number variable)", op)
}

// maxExactLoopLiteral bounds the cost of exact rational parsing for
// loop condition operands. Longer literals keep the float64 comparison.
// The limit applies after redundant zeros are dropped, so a short value
// written with many leading or trailing fractional zeros stays exact.
const maxExactLoopLiteral = 512

// normalizeLoopNumericLiteral drops zeros that do not change the value of a
// plain decimal literal: leading zeros of the integer part, and trailing
// zeros of the fractional part together with a decimal point left bare.
// The exponent of scientific notation is kept as written, so "1.000e5"
// becomes "1e5". Text that is not a plain decimal literal (hex floats,
// fractions, underscores) is returned unchanged.
func normalizeLoopNumericLiteral(text string) string {
	mantissa, exponent := text, ""
	if i := strings.IndexAny(text, "eE"); i >= 0 {
		mantissa, exponent = text[:i], text[i:]
	}
	sign := ""
	if len(mantissa) > 0 && (mantissa[0] == '+' || mantissa[0] == '-') {
		sign, mantissa = mantissa[:1], mantissa[1:]
	}
	intPart, fracPart, hasDot := strings.Cut(mantissa, ".")
	if !loopDecimalDigits(intPart) || !loopDecimalDigits(fracPart) || (intPart == "" && fracPart == "") {
		return text
	}
	if hasDot {
		fracPart = strings.TrimRight(fracPart, "0")
	}
	intPart = strings.TrimLeft(intPart, "0")
	if intPart == "" {
		intPart = "0"
	}
	normalized := sign + intPart
	if fracPart != "" {
		normalized += "." + fracPart
	}
	return normalized + exponent
}

// loopDecimalDigits reports whether s is empty or made of ASCII digits only.
func loopDecimalDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// loopNumberTieBreak returns the exact ordering of two numeric operands
// whose float64 values already collided. Unlike the earlier json.Number-
// only path, native int64 values and decimal string constants also keep
// their full digits — the same class of ID Switch already compares
// exactly after #24485.
func loopNumberTieBreak(a, b any) int {
	ar, br := exactLoopNumber(a), exactLoopNumber(b)
	if ar == nil || br == nil {
		return 0
	}
	return ar.Cmp(br)
}

// exactLoopNumber returns the exact value of a loop condition operand.
// Decimal strings and json.Number keep every digit; native integer kinds
// go through runtime.ExactNumberRatio. It returns nil when the value
// cannot be represented exactly, so the caller keeps the float64 result.
func exactLoopNumber(v any) *big.Rat {
	switch x := v.(type) {
	case string:
		text := normalizeLoopNumericLiteral(strings.TrimSpace(x))
		if len(text) > maxExactLoopLiteral {
			return nil
		}
		ratio, ok := new(big.Rat).SetString(text)
		if !ok {
			return nil
		}
		return ratio
	case json.Number:
		text := normalizeLoopNumericLiteral(x.String())
		if len(text) > maxExactLoopLiteral {
			return nil
		}
		if text != x.String() {
			// ExactNumberRatio only parses valid JSON numbers; a literal
			// such as "+1.50" keeps the previous float64 result.
			if !json.Valid([]byte(x)) {
				return nil
			}
			ratio, ok := new(big.Rat).SetString(text)
			if !ok {
				return nil
			}
			return ratio
		}
		return runtime.ExactNumberRatio(x)
	case uint64:
		return new(big.Rat).SetUint64(x)
	}
	return runtime.ExactNumberRatio(v)
}

func evalDictOp(m map[string]any, op string, _ any) (bool, error) {
	switch op {
	case "empty":
		return len(m) == 0, nil
	case "not empty":
		return len(m) > 0, nil
	}
	return false, fmt.Errorf("invalid operator: %s (dict variable)", op)
}

func evalListOp(lst []any, op string, value any) (bool, error) {
	switch op {
	case "contains":
		return slices.ContainsFunc(lst, func(item any) bool { return loopElementEqual(item, value) }), nil
	case "not contains":
		return !slices.ContainsFunc(lst, func(item any) bool { return loopElementEqual(item, value) }), nil
	case "is":
		return listEqual(lst, value), nil
	case "is not":
		return !listEqual(lst, value), nil
	case "empty":
		return len(lst) == 0, nil
	case "not empty":
		return len(lst) > 0, nil
	}
	return false, fmt.Errorf("invalid operator: %s (list variable)", op)
}

func listEqual(lst []any, value any) bool {
	other, ok := value.([]any)
	if !ok {
		return false
	}
	if len(lst) != len(other) {
		return false
	}
	for i := range lst {
		if !loopElementEqual(lst[i], other[i]) {
			return false
		}
	}
	return true
}

// loopElementEqual keeps ordinary element equality while recognizing the numeric
// values newly preserved by checkpoint restore. Compare their exact ratios so
// an adjacent ID cannot become equal by rounding through float64.
func loopElementEqual(a, b any) bool {
	_, aPreserved := a.(json.Number)
	_, bPreserved := b.(json.Number)
	if aPreserved || bPreserved {
		ar, br := runtime.ExactNumberRatio(a), runtime.ExactNumberRatio(b)
		return ar != nil && br != nil && ar.Cmp(br) == 0
	}
	return a == b
}

func isNilOp(op string) bool {
	return op == "empty" || op == "not empty"
}

// readMaxLoopCount returns the configured `maximum_loop_count` for the
// Loop. 0 means "infinite" (no cap, only condition-driven termination).
func readMaxLoopCount(params map[string]any) int {
	v, ok := params["maximum_loop_count"]
	if !ok {
		return 0
	}
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case int32:
		return int(x)
	case float64:
		return int(x)
	case float32:
		return int(x)
	}
	return 0
}
