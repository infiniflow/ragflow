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

package canvas

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/agent/workflowx"

	"github.com/cloudwego/eino/compose"
)

const (
	parallelItemInputNodeKey   = "__parallel_item_input__"
	parallelItemCollectNodeKey = "__parallel_item_collect__"
	// An empty ID cannot be addressed by a component output ref.
	parallelItemReferencesKey = ""
)

type parallelExpansion struct {
	Graph          *compose.Workflow[map[string]any, map[string]any]
	Sub            *compose.Workflow[map[string]any, map[string]any]
	Members        map[string]bool
	ItemsRef       string
	MaxConcurrency int
	OutputRefs     map[string]string
}

type parallelItemState struct {
	Canvas *runtime.CanvasState
}

func init() {
	_ = compose.RegisterSerializableType[parallelItemState]("canvas.parallelItemState")
}

func buildParallelExpansion(ctx context.Context, c *Canvas, parallelID string) (*parallelExpansion, error) {
	if c == nil {
		return nil, fmt.Errorf("agent: nil canvas")
	}
	if parallelID == "" {
		return nil, fmt.Errorf("agent: buildParallelExpansion: empty parallelID")
	}
	comp, ok := c.Components[parallelID]
	if !ok {
		return nil, fmt.Errorf("agent: buildParallelExpansion: unknown cpn %q", parallelID)
	}

	// Parallel expansion bypasses normal node construction; validate its params here.
	if _, err := buildNodeBody(ctx, parallelID, "Parallel", "", comp.Obj.Params); err != nil {
		return nil, fmt.Errorf("agent: parallel %q: %w", parallelID, err)
	}

	members := collectGroupedMembers(c, parallelID)
	if len(members) == 0 {
		members = collectDescendants(c, parallelID)
	}

	itemsRef, maxConcurrency, outputRefs, err := readParallelParams(comp.Obj.Params)
	if err != nil {
		return nil, fmt.Errorf("agent: parallel %q: %w", parallelID, err)
	}

	sub, err := buildParallelItemWorkflow(ctx, c, parallelID, members, outputRefs)
	if err != nil {
		return nil, fmt.Errorf("agent: parallel %q: %w", parallelID, err)
	}

	graph, err := buildParallelOuterWorkflow(ctx, parallelID, itemsRef, maxConcurrency, outputRefs, sub)
	if err != nil {
		return nil, fmt.Errorf("agent: parallel %q: %w", parallelID, err)
	}

	return &parallelExpansion{
		Graph:          graph,
		Sub:            sub,
		Members:        members,
		ItemsRef:       itemsRef,
		MaxConcurrency: maxConcurrency,
		OutputRefs:     outputRefs,
	}, nil
}

func collectGroupedMembers(c *Canvas, parentID string) map[string]bool {
	out := make(map[string]bool)
	if c == nil || len(c.NodeParents) == 0 || parentID == "" {
		return out
	}
	for childID, groupID := range c.NodeParents {
		if groupID == parentID && c.Components[childID].Obj.ComponentName != "" {
			out[childID] = true
		}
	}
	return out
}

func readParallelParams(params map[string]any) (itemsRef string, maxConcurrency int, outputRefs map[string]string, err error) {
	if params == nil {
		return "", 0, nil, fmt.Errorf("missing params")
	}
	itemsRef, _ = params["items_ref"].(string)
	if itemsRef == "" {
		return "", 0, nil, fmt.Errorf("missing items_ref")
	}
	switch v := params["max_concurrency"].(type) {
	case int:
		maxConcurrency = v
	case int64:
		maxConcurrency = int(v)
	case float64:
		maxConcurrency = int(v)
	}

	rawOutputs, _ := params["outputs"].(map[string]any)
	outputRefs = make(map[string]string, len(rawOutputs))
	for name, raw := range rawOutputs {
		spec, _ := raw.(map[string]any)
		if spec == nil {
			continue
		}
		ref, _ := spec["ref"].(string)
		if ref != "" {
			outputRefs[name] = ref
		}
	}
	return itemsRef, maxConcurrency, outputRefs, nil
}

func buildParallelItemWorkflow(
	ctx context.Context,
	c *Canvas,
	parallelID string,
	members map[string]bool,
	outputRefs map[string]string,
) (*compose.Workflow[map[string]any, map[string]any], error) {
	// Only whole outputs identify a complete set of hits. An indexed field
	// or a downstream Agent response cannot vouch for the other candidates.
	exportedRetrievals := make(map[string][]string)
	for _, ref := range outputRefs {
		id, field, ok := strings.Cut(ref, "@")
		if !ok || !members[id] || !strings.EqualFold(strings.TrimSpace(c.Components[id].Obj.ComponentName), "Retrieval") {
			continue
		}
		switch field {
		case "formalized_content", "chunks", "json":
			if !slices.Contains(exportedRetrievals[id], field) {
				exportedRetrievals[id] = append(exportedRetrievals[id], field)
			}
		}
	}
	sub, err := buildSubWorkflow(ctx, c, members, parallelID, nil, exportedRetrievals)
	if err != nil {
		return nil, err
	}

	// Persist the item-local context state alongside Eino's per-item graph
	// checkpoint; completed body nodes are skipped on resume.
	wrapper := compose.NewWorkflow[map[string]any, map[string]any](
		compose.WithGenLocalState(func(ctx context.Context) *parallelItemState {
			state, _ := GetStateFromContext(ctx)
			return &parallelItemState{Canvas: state}
		}),
	)

	inNode := wrapper.AddLambdaNode(
		parallelItemInputNodeKey,
		compose.InvokableLambda(func(_ context.Context, in map[string]any) (map[string]any, error) {
			if in == nil {
				return map[string]any{}, nil
			}
			return in, nil
		}),
		compose.WithNodeName(parallelItemInputNodeKey),
	)
	inNode.AddInput(compose.START)

	bodyNode := wrapper.AddGraphNode(parallelID+"__parallel_body__", sub)
	bodyNode.AddInput(parallelItemInputNodeKey)

	collector := wrapper.AddLambdaNode(
		parallelItemCollectNodeKey,
		compose.InvokableLambda(func(ctx context.Context, in map[string]any) (map[string]any, error) {
			localState, err := GetStateFromContext(ctx)
			if err != nil || localState == nil {
				return nil, fmt.Errorf("agent: parallel %q item collector: no canvas state in context", parallelID)
			}
			item, _ := localState.GetGlobal("__item__")
			index, _ := localState.GetGlobal("__index__")
			out := map[string]any{"item": item, "index": index}
			for cpnID, bucket := range localState.Snapshot() {
				cp := make(map[string]any, len(bucket))
				for k, v := range bucket {
					cp[k] = v
				}
				out[cpnID] = cp
			}
			// Completed items are restored from their results, without their local state.
			if refs := localState.ParallelRetrievals(out); len(refs) > 0 {
				out[parallelItemReferencesKey] = refs
			}
			return out, nil
		}),
		compose.WithNodeName(parallelItemCollectNodeKey),
	)
	collector.AddInput(parallelID + "__parallel_body__")
	wrapper.End().AddInput(parallelItemCollectNodeKey)

	return wrapper, nil
}

func buildParallelOuterWorkflow(
	ctx context.Context,
	key string,
	itemsRef string,
	maxConcurrency int,
	outputRefs map[string]string,
	sub *compose.Workflow[map[string]any, map[string]any],
) (*compose.Workflow[map[string]any, map[string]any], error) {
	outer := compose.NewWorkflow[map[string]any, map[string]any]()

	batchInputKey := key + "__parallel_batch_input__"
	batchGraphKey := key + "__parallel_batch_graph__"
	collectKey := key + "__parallel_collect__"

	toBatch := outer.AddLambdaNode(
		batchInputKey,
		compose.InvokableLambda(func(ctx context.Context, _ map[string]any) ([]map[string]any, error) {
			state, err := GetStateFromContext(ctx)
			if err != nil || state == nil {
				return nil, fmt.Errorf("agent: parallel %q: no canvas state in context", key)
			}
			raw, err := state.GetVar(itemsRef)
			if err != nil {
				return nil, fmt.Errorf("agent: parallel %q items_ref %q: %w", key, itemsRef, err)
			}
			return toParallelItems(raw)
		}),
		compose.WithNodeName(batchInputKey),
	)
	toBatch.AddInput(compose.START)

	batchWF := compose.NewWorkflow[[]map[string]any, []map[string]any]()
	var parOpts []workflowx.ParallelOption
	if maxConcurrency > 0 {
		parOpts = append(parOpts, workflowx.WithParallelMaxConcurrency(maxConcurrency))
	}
	parOpts = append(parOpts, workflowx.WithParallelRunOptions(compose.WithStateModifier(
		func(ctx context.Context, _ compose.NodePath, state any) error {
			saved, ok := state.(*parallelItemState)
			if !ok || saved == nil || saved.Canvas == nil {
				return fmt.Errorf("agent: parallel %q: invalid item checkpoint state %T", key, state)
			}
			current, err := GetStateFromContext(ctx)
			if err != nil || current == nil {
				return fmt.Errorf("agent: parallel %q: no item state in context", key)
			}
			data, err := json.Marshal(saved.Canvas)
			if err != nil {
				return fmt.Errorf("agent: parallel %q: marshal item state: %w", key, err)
			}
			if err := json.Unmarshal(data, current); err != nil {
				return fmt.Errorf("agent: parallel %q: restore item state: %w", key, err)
			}
			saved.Canvas = current
			return nil
		},
	)))
	parOpts = append(parOpts, workflowx.WithParallelContextBuilder(func(
		ctx context.Context, item any, index int,
	) (context.Context, error) {
		parentState, err := runtime.GetStateFromContext(ctx)
		if err != nil || parentState == nil {
			return ctx, nil
		}
		itemMap, _ := item.(map[string]any)
		localState, cloneErr := cloneCanvasState(parentState)
		if cloneErr != nil {
			return nil, fmt.Errorf("agent: parallel %q item %d: clone state: %w", key, index, cloneErr)
		}
		localState.SetGlobal("__item__", itemMap["item"])
		localState.SetGlobal("__index__", index)
		ctx = runtime.WithState(withAgentNodeParent(ctx, key), localState)
		ctx = runtime.WithParallelMessageScope(ctx)
		return runtime.WithDeferredNodeRegistry(ctx), nil
	}))

	parNode, err := workflowx.AddParallelNode[map[string]any, map[string]any](
		ctx, batchWF, key+"__parallel_batch__", sub, parOpts...,
	)
	if err != nil {
		return nil, err
	}
	parNode.AddInput(compose.START)
	batchWF.End().AddInput(key + "__parallel_batch__")

	batchNode := outer.AddGraphNode(batchGraphKey, batchWF)
	batchNode.AddInput(batchInputKey)

	collector := outer.AddLambdaNode(
		collectKey,
		compose.InvokableLambda(func(ctx context.Context, outputs []map[string]any) (map[string]any, error) {
			return collectParallelOutputs(ctx, key, outputRefs, outputs)
		}),
		compose.WithNodeName(collectKey),
	)
	collector.AddInput(batchGraphKey)
	outer.End().AddInput(collectKey)

	return outer, nil
}

func collectParallelOutputs(ctx context.Context, key string, outputRefs map[string]string, outputs []map[string]any) (map[string]any, error) {
	state, err := GetStateFromContext(ctx)
	if err != nil || state == nil {
		return nil, fmt.Errorf("agent: parallel %q collector: no canvas state in context", key)
	}
	mergeParallelReferences(state, outputs)
	out := map[string]any{
		"__cpn_id__": key,
		"_result":    outputs,
	}
	for outputName, ref := range outputRefs {
		values := make([]any, 0, len(outputs))
		for _, itemOut := range outputs {
			values = append(values, resolveParallelItemRef(itemOut, ref))
		}
		out[outputName] = values
	}
	return out, nil
}

func mergeParallelReferences(state *CanvasState, outputs []map[string]any) {
	var chunks, docs []map[string]any
	for _, item := range outputs {
		refs, ok := item[parallelItemReferencesKey].([]any)
		if !ok {
			continue
		}
		delete(item, parallelItemReferencesKey)
		for _, ref := range refs {
			source := ref.(map[string]any)
			for _, chunk := range source["chunks"].([]any) {
				chunks = append(chunks, chunk.(map[string]any))
			}
			for _, doc := range source["doc_aggs"].([]any) {
				docs = append(docs, doc.(map[string]any))
			}
		}
	}
	if len(chunks) > 0 {
		state.SetRetrievalReferences(chunks, docs)
	}
}

func toParallelItems(raw any) ([]map[string]any, error) {
	switch items := raw.(type) {
	case nil:
		return []map[string]any{}, nil
	case []string:
		out := make([]map[string]any, 0, len(items))
		for i, item := range items {
			out = append(out, map[string]any{"item": item, "index": i})
		}
		return out, nil
	case []any:
		out := make([]map[string]any, 0, len(items))
		for i, item := range items {
			out = append(out, map[string]any{"item": item, "index": i})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected array, got %T", raw)
	}
}

func cloneCanvasState(src *CanvasState) (*CanvasState, error) {
	if src == nil {
		return NewCanvasState("", ""), nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	dst := NewCanvasState(src.RunID, src.SessionID)
	if err := json.Unmarshal(raw, dst); err != nil {
		return nil, err
	}
	return dst, nil
}

func resolveParallelItemRef(itemOut map[string]any, ref string) any {
	if ref == "" || itemOut == nil {
		return nil
	}
	if ref == "item" {
		return itemOut["item"]
	}
	if ref == "index" {
		return itemOut["index"]
	}

	if at := indexAt(ref); at > 0 {
		cpnID := ref[:at]
		param := ref[at+1:]
		if bucket, ok := itemOut[cpnID].(map[string]any); ok {
			return runtime.ValueAtPath(bucket, param)
		}
	}
	return nil
}

func indexAt(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '@' {
			return i
		}
	}
	return -1
}
