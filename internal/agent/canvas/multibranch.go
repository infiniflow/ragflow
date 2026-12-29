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

// multibranch.go — runtime branch wiring for control and exception paths.
//
// Runtime routing selects which downstream nodes execute. A branch edge
// supplies that execution dependency. A plain AddInput or AddDependency
// on the same edge would also schedule the target unconditionally.

package canvas

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/cloudwego/eino/compose"
)

// branchableControlNames is the case-insensitive set of component
// names that produce a runtime `_next` field and therefore qualify
// for MultiBranch wiring. Switch emits _next as a single cpn_id
// string; Categorize and ScoredSwitch emit it as a list. The set is
// small on purpose: adding a new entry requires the component body
// to emit outputs["_next"] in a shape wireMultiBranches can consume.
var branchableControlNames = map[string]bool{
	"switch":       true,
	"categorize":   true,
	"scoredswitch": true,
}

// isBranchableControl reports whether the component name is one of
// the runtime-control components that should get a MultiBranch edge
// from BuildWorkflow. The lookup is case-insensitive to match the
// rest of the package's name handling (see canvas.go:92).
func isBranchableControl(name string) bool {
	return branchableControlNames[strings.ToLower(name)]
}

// wireMultiBranches installs execution dependencies for runtime routes and
// returns their targets, indexed by source. Callers use this map to wire
// data without adding a second, unconditional execution dependency.
func wireMultiBranches(
	wf *compose.Workflow[map[string]any, map[string]any],
	c *Canvas,
	loopMembers map[string]bool,
) map[string]map[string]bool {
	if wf == nil || c == nil {
		return nil
	}
	out := collectBranchTargets(c, loopMembers)
	for cpnID, endNodes := range out {
		comp := c.Components[cpnID]
		// Only normal siblings can be prerequisites for a successful selection.
		// An exception path may rejoin the normal path further downstream.
		exceptions := exceptionTargets(comp.Obj.Params)
		normal := endNodes
		if len(exceptions) > 0 {
			normal = maps.Clone(endNodes)
			for _, target := range exceptions {
				delete(normal, target)
			}
		}
		var fallback map[string]bool
		if strings.EqualFold(comp.Obj.ComponentName, "ScoredSwitch") {
			fallback = normal
		}
		selectNext := makeBranchCondition(endNodes, fallback, branchTargetDependencies(c, cpnID, normal, out))
		cond := selectNext
		if !isBranchableControl(comp.Obj.ComponentName) {
			cond = func(ctx context.Context, in map[string]any) (map[string]bool, error) {
				if _, hasNext := in["_next"]; hasNext {
					return selectNext(ctx, in)
				}
				return selectNext(ctx, map[string]any{"_next": comp.Downstream})
			}
		}
		wf.AddBranch(cpnID, compose.NewGraphMultiBranch(cond, endNodes))
	}
	return out
}

// Collect all routes before resolving dependencies that cross other branches.
func collectBranchTargets(c *Canvas, loopMembers map[string]bool) map[string]map[string]bool {
	out := make(map[string]map[string]bool)
	for cpnID, comp := range c.Components {
		// Skip loop body members — they live in a sub-workflow
		// whose branches must be wired separately by the loop
		// expansion code, not here.
		if loopMembers[cpnID] {
			continue
		}
		exceptions := exceptionTargets(comp.Obj.Params)
		if !isBranchableControl(comp.Obj.ComponentName) && len(exceptions) == 0 {
			continue
		}
		// Filter downstreams: keep only nodes that exist in the
		// outer graph (i.e. not loop members). A Switch whose
		// children are all inside a loop body has no
		// outer-graph routing to install.
		endNodes := make(map[string]bool, len(comp.Downstream))
		for _, child := range append(append([]string(nil), comp.Downstream...), exceptions...) {
			if loopMembers[child] {
				continue
			}
			if _, ok := c.Components[child]; !ok {
				continue
			}
			endNodes[child] = true
		}
		if len(endNodes) > 0 {
			out[cpnID] = endNodes
		}
	}
	return out
}

// addWorkflowInput keeps the data path when a branch already supplies
// the execution dependency from this source.
func addWorkflowInput(node *compose.WorkflowNode, source string, branched bool) {
	if branched {
		node.AddInputWithOptions(source, nil, compose.WithNoDirectDependency())
		return
	}
	node.AddInput(source)
}

// makeSwitchBranchCondition returns a GraphMultiBranchCondition that
// drives eino's MultiBranch from the parent's outputs["_next"]
// field. The condition:
//
//  1. Pulls `_next` out of the parent's output map (which the
//     statePost handler has already written to state.Outputs and
//     the lambda has returned).
//  2. When `_next` is a []any (list of cpn_ids — Switch can route
//     to multiple targets simultaneously), whitelisted entries are
//     returned together with their direct branch dependencies so
//     referenced outputs exist before invocation.
//  3. When `_next` is a string (single target — legacy or default
//     path), it is validated against the whitelist and returned as
//     a single-entry map.
//  4. Falls back to an empty map when `_next` is absent, empty, or
//     contains no whitelisted entries. eino treats an empty chosen
//     set as "no successor". ScoredSwitch is the exception: an empty
//     `_next` continues to every normal downstream child so a
//     field-extraction run can still deliver its answers.
func makeSwitchBranchCondition(endNodes map[string]bool, dependencySets ...map[string]map[string]bool) compose.GraphMultiBranchCondition[map[string]any] {
	return makeBranchCondition(endNodes, nil, dependencySets...)
}

func makeBranchCondition(endNodes, fallback map[string]bool, dependencySets ...map[string]map[string]bool) compose.GraphMultiBranchCondition[map[string]any] {
	var dependencies map[string]map[string]bool
	if len(dependencySets) > 0 {
		dependencies = dependencySets[0]
	}
	return func(_ context.Context, in map[string]any) (map[string]bool, error) {
		raw, ok := in["_next"]
		if !ok && len(fallback) == 0 {
			return nil, nil
		}
		requested := make(map[string]bool, 1)
		switch v := raw.(type) {
		case string:
			if v != "" && endNodes[v] {
				requested[v] = true
			}
		case []string:
			for _, s := range v {
				if s == "" {
					continue
				}
				if endNodes[s] {
					requested[s] = true
				}
			}
		case []any:
			for _, item := range v {
				s, ok := item.(string)
				if !ok || s == "" {
					continue
				}
				if endNodes[s] {
					requested[s] = true
				}
			}
		}
		if len(requested) == 0 {
			requested = fallback
		}
		chosen := make(map[string]bool, len(requested))
		for target := range requested {
			chosen[target] = true
			for dependency := range dependencies[target] {
				chosen[dependency] = true
			}
		}
		return chosen, nil
	}
}

// branchTargetDependencies finds sibling producers, including those connected
// through ordinary intermediate nodes. Only direct branch targets can be
// selected. Control and exception edges represent alternative routes.
func branchTargetDependencies(c *Canvas, parent string, endNodes map[string]bool, routes map[string]map[string]bool) map[string]map[string]bool {
	if len(endNodes) < 2 {
		return nil
	}
	dependencies := make(map[string]map[string]bool)
	for target := range endNodes {
		required := requiredBranchSiblings(c, parent, target, endNodes, routes)
		if len(required) > 0 {
			dependencies[target] = required
		}
	}
	return dependencies
}

func requiredBranchSiblings(c *Canvas, parent, target string, endNodes map[string]bool, routes map[string]map[string]bool) map[string]bool {
	// A node first reached via an ordering edge can be needed on
	// another path. Only a required visit supersedes both kinds.
	seen := map[string]bool{parent: true, target: true}
	required := make(map[string]bool)
	var visit func(string, bool)
	visit = func(node string, needed bool) {
		for _, upstream := range c.Components[node].Upstream {
			if routes[parent][upstream] && !endNodes[upstream] {
				continue
			}
			if isAlternativeRoute(c, routes, upstream, node) {
				continue
			}
			// An edge from a Message only orders execution. Follow it
			// looking for explicit references, but activate the path
			// only when the selected node actually needs an output.
			activate := needed || (node == target && !messageEdgeIsOrderingOnly(c, upstream)) ||
				referencesOutput(c.Components[target].Obj.Params, upstream)
			if wasNeeded, visited := seen[upstream]; visited && (wasNeeded || !activate) {
				continue
			}
			seen[upstream] = activate
			if activate && endNodes[upstream] {
				required[upstream] = true
			}
			visit(upstream, activate)
		}
	}
	visit(target, false)
	return required
}

// A producer with an exception handler still supplies its normal output.
func isAlternativeRoute(c *Canvas, routes map[string]map[string]bool, from, to string) bool {
	if !routes[from][to] {
		return false
	}
	source := c.Components[from].Obj
	return isBranchableControl(source.ComponentName) || slices.Contains(exceptionTargets(source.Params), to)
}

// referencesOutput checks both bare DSL inputs and references in templates.
func referencesOutput(value any, id string) bool {
	switch v := value.(type) {
	case string:
		if strings.HasPrefix(v, id+"@") {
			return true
		}
		for _, ref := range ExtractRefs(v) {
			if strings.HasPrefix(ref, id+"@") {
				return true
			}
		}
	case map[string]any:
		for _, field := range v {
			if referencesOutput(field, id) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, func(item any) bool { return referencesOutput(item, id) })
	case []string:
		return slices.ContainsFunc(v, func(item string) bool { return referencesOutput(item, id) })
	}
	return false
}
