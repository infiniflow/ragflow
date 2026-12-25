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

// Package dsl — single-shape canvas normalizer.
//
// The RAGFlow agent DSL has exactly one canonical wire shape:
//
//	{
//	  "globals":   { ... },
//	  "graph":     { "nodes": [...], "edges": [...] },   // React-Flow layout
//	  "variables": { ... },
//	  "components": { "<Name>:<UUID>": {                 // execution topology
//	    "downstream": [...], "upstream": [...],
//	    "obj": { "component_name": "Name", "params": {...} }
//	  }},
//	  "path": [...], "retrieval": {...}, "history": [...]
//	}
//
// Server code (handler/service/Compile) reads the `components` block. The
// `graph` block is consumed by the React-Flow front-end to render the canvas.
// Either side can be missing on a given row (e.g. a hand-imported v1 export
// with `components` but no `graph`, or a fixture with a different internal
// layout convention).
//
// NormalizeForCanvas is the decoder-boundary entry point for every
// front-end-facing Go path (handler.AgentHandler, service.AgentService
// create/update/publish/reset, version reads). The function:
//
//  1. Repairs React-Flow handle ids on whatever `graph.edges` are present
//     (source/target handle ids: source=start, target=end).
//  2. If `graph.nodes` is missing but `components` is non-empty, builds
//     a default-layout graph from the components (deterministic order,
//     50/200/350 px column layout).
//  3. Repairs any historically leaked runtime-only Parallel /
//     parallelNode canvas shape back to the front-end's Iteration /
//     iterationNode protocol.
//  4. Returns a defensive copy of the input with all transforms
//     applied. Never mutates its input.
//
// The function never panics on malformed input; unparseable entries are
// skipped and a best-effort graph is returned.
//
// IMPORTANT: this function preserves the front-end canvas protocol. It
// must not leak runtime-only node kinds (for example "Parallel" /
// "parallelNode") into `graph.nodes` or rewrite user-authored DSL
// semantics. Runtime-only folding lives in NormalizeForRun.

package dsl

import (
	"regexp"
	"slices"
	"sort"
	"strconv"

	"github.com/google/uuid"

	"ragflow/internal/common"
)

// componentNameIteration / componentNameIterationItem are the legacy
// v1 names that the front-end may still emit. The Go port's runtime
// uses "Parallel" for the same concept; this constant is the
// pre-rename label.
const (
	componentNameLoop          = "Loop"
	componentNameLoopItem      = "LoopItem"
	componentNameIteration     = "Iteration"
	componentNameIterationItem = "IterationItem"
	componentNameParallel      = "Parallel"
)

var legacyIterationAliasPattern = regexp.MustCompile(`IterationItem:[A-Za-z0-9_:-]+@(item|index)\b`)

// NormalizeForCanvas returns a defensive copy of dsl with a derived
// `graph.nodes`/`graph.edges` block when missing.
//
// Behaviour:
//   - nil in, nil out.
//   - graph.nodes already non-empty: handle ids are still repaired in
//     place (idempotent). Otherwise graph is derived from components.
//   - empty / components:{}: no-op, returns dsl as-is.
//   - any components: builds graph only.
//   - any historically leaked Parallel / parallelNode canvas state is
//     repaired back to Iteration / iterationNode.
//
// The function never panics on malformed input; unparseable entries are
// skipped and a best-effort graph is returned.
func NormalizeForCanvas(dsl map[string]any) map[string]any {
	return normalize(dsl, false)
}

// NormalizeForRun prepares a DSL for the runtime/compiler path. Unlike
// NormalizeForCanvas, it is allowed to fold legacy LoopItem /
// IterationItem children away and rename Iteration to Parallel because
// the returned map never goes back to the front-end.
func NormalizeForRun(dsl map[string]any) map[string]any {
	return normalize(dsl, true)
}

func normalize(dsl map[string]any, foldLegacy bool) map[string]any {
	if dsl == nil {
		return nil
	}
	// Defensive deep copy: the normalize pipeline rewrites
	// graph.edges[*].sourceHandle / targetHandle, deletes
	// components entries, and mutates components[*].obj.component_name
	// — all in place. Without the deep copy, callers that reuse
	// the original decoded DSL map would observe side effects.
	out := deepCopyDSL(dsl)

	// (1) Repair React-Flow handle ids on whatever edges exist.
	enforceHandleIds(out)

	// (2) Build a default-layout graph if missing.
	if !graphHasNodes(out) {
		rawComps, _ := out["components"].(map[string]any)
		if len(rawComps) > 0 {
			nodes, edges, normComps := buildGraphFromComponents(rawComps)
			if len(nodes) > 0 {
				out["graph"] = map[string]any{
					"nodes": nodes,
					"edges": edges,
				}
				out["components"] = normComps
			}
		}
	}

	// (3) Repair any historically leaked runtime-only Parallel /
	// parallelNode view back to the front-end's Iteration /
	// iterationNode protocol. This keeps response payloads
	// renderable without exposing backend implementation details.
	repairParallelLeaksForCanvas(out)

	if foldLegacy {
		// (4) Runtime-only compatibility: fold legacy Loop+LoopItem and
		// Iteration+IterationItem pairs in place. This step uses
		// graph.nodes[*].parentId to discover parent/child
		// relationships; if `graph` is still missing the fold degrades
		// to a pure rename (component_name: "Iteration" → "Parallel";
		// LoopItem/IterationItem names stay in components but
		// downstream compile/expand paths must tolerate them).
		foldLegacyLoopVariants(out)

		rewriteLegacyIterationAliases(out)
	}

	return out
}

// rewriteLegacyIterationAliases rewrites runtime-only references to the
// legacy IterationItem child's synthetic outputs back to the modern
// item/index aliases that CanvasState exposes. This runs only on the
// runtime-normalized copy, never on the front-end-facing canvas view.
func rewriteLegacyIterationAliases(dsl map[string]any) {
	for k, v := range dsl {
		switch x := v.(type) {
		case string:
			dsl[k] = replaceLegacyIterationAliasRefs(x)
		case map[string]any:
			rewriteLegacyIterationAliases(x)
		case []any:
			rewriteLegacyIterationAliasesInSlice(x)
		}
	}
}

func rewriteLegacyIterationAliasesInSlice(items []any) {
	for i, v := range items {
		switch x := v.(type) {
		case string:
			items[i] = replaceLegacyIterationAliasRefs(x)
		case map[string]any:
			rewriteLegacyIterationAliases(x)
		case []any:
			rewriteLegacyIterationAliasesInSlice(x)
		}
	}
}

func replaceLegacyIterationAliasRefs(s string) string {
	return legacyIterationAliasPattern.ReplaceAllStringFunc(s, func(match string) string {
		sub := legacyIterationAliasPattern.FindStringSubmatch(match)
		if len(sub) != 2 {
			return match
		}
		alias := sub[1]
		switch alias {
		case "item", "index":
			return alias
		default:
			return match
		}
	})
}

// repairParallelLeaksForCanvas rewrites any historically leaked
// runtime-only Parallel / parallelNode view back to the front-end's
// Iteration / iterationNode protocol. This is a response-shape repair
// only; it does not perform parent/child folding.
func repairParallelLeaksForCanvas(dsl map[string]any) {
	rawComps, _ := dsl["components"].(map[string]any)
	for _, raw := range rawComps {
		comp, _ := raw.(map[string]any)
		if comp == nil {
			continue
		}
		if obj, ok := comp["obj"].(map[string]any); ok {
			if obj["component_name"] == componentNameParallel {
				obj["component_name"] = componentNameIteration
			}
		}
		if comp["name"] == componentNameParallel {
			comp["name"] = componentNameIteration
		}
	}

	graph, _ := dsl["graph"].(map[string]any)
	if graph == nil {
		return
	}
	nodes, _ := graph["nodes"].([]any)
	for _, raw := range nodes {
		node, _ := raw.(map[string]any)
		if node == nil {
			continue
		}
		if node["type"] == "parallelNode" {
			node["type"] = "iterationNode"
		}
		data, _ := node["data"].(map[string]any)
		if data == nil {
			continue
		}
		if data["label"] == componentNameParallel {
			data["label"] = componentNameIteration
		}
		if data["name"] == componentNameParallel {
			data["name"] = componentNameIteration
		}
	}
}

// enforceHandleIds rewrites graph.edges[*].sourceHandle / targetHandle
// to the front-end's React Flow convention. Tool/agent handles (id !=
// "end" on source / != "start" on target) are left alone because they
// are not produced by the basic component DAG.
func enforceHandleIds(dsl map[string]any) {
	graph, _ := dsl["graph"].(map[string]any)
	if graph == nil {
		return
	}
	edges, _ := graph["edges"].([]any)
	if len(edges) == 0 {
		return
	}
	categorizeSources := make(map[string]bool)
	if nodes, ok := graph["nodes"].([]any); ok {
		for _, raw := range nodes {
			node, _ := raw.(map[string]any)
			if node == nil {
				continue
			}
			id, _ := node["id"].(string)
			if id == "" {
				continue
			}
			data, _ := node["data"].(map[string]any)
			label, _ := data["label"].(string)
			if node["type"] == "categorizeNode" || label == "Categorize" {
				categorizeSources[id] = true
			}
		}
	}
	for _, e := range edges {
		m, _ := e.(map[string]any)
		if m == nil {
			continue
		}
		// Only rewrite plain "start"/"end" conventions. Agent/tool
		// handles carry semantic info we must not stomp, and a
		// Categorize category uuid may itself be "end".
		if src, _ := m["sourceHandle"].(string); src == "end" || src == "start" {
			sourceID, _ := m["source"].(string)
			if src != "end" || !categorizeSources[sourceID] {
				m["sourceHandle"] = "start"
			}
		}
		if dst, _ := m["targetHandle"].(string); dst == "start" || dst == "end" {
			m["targetHandle"] = "end"
		}
	}
}

// graphHasNodes reports whether the input already carries a non-empty
// React-Flow-shaped graph. Any missing / wrong-typed sub-key counts as
// "no graph", which is the conservative default.
func graphHasNodes(dsl map[string]any) bool {
	graph, ok := dsl["graph"].(map[string]any)
	if !ok {
		return false
	}
	nodes, ok := graph["nodes"].([]any)
	if !ok {
		return false
	}
	return len(nodes) > 0
}

// buildGraphFromComponents converts the `components` block into
// React-Flow-shaped nodes + edges and a normalised (flat) components
// map keyed the same way the input was.
//
// Layout strategy: simple left-to-right single row, x = 50 + i*350,
// y = 200. React Flow requires parents to appear before their children.
func buildGraphFromComponents(components map[string]any) (nodes []any, edges []any, normalized map[string]any) {
	b := graphBuilder{
		components: components,
		nodes:      make([]any, 0, len(components)),
		edges:      make([]any, 0),
		normalized: make(map[string]any, len(components)),
	}
	// Go's map iteration is randomised. Sort the component ids before
	// iterating so the layout (x = 50 + i*350) is a stable function of
	// the input dsl, not of Go's runtime iteration lottery. Two
	// normalize passes over the same dsl also used to produce
	// `components` and `graph.nodes` in different orders, which broke
	// the dslToGraph equality invariant; sorting here closes that gap.
	keys := make([]string, 0, len(components))
	for k := range components {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		b.addNode(key)
	}
	return b.nodes, b.edges, b.normalized
}

type graphBuilder struct {
	components map[string]any
	nodes      []any
	edges      []any
	normalized map[string]any
}

func (b *graphBuilder) addNode(key string) {
	if _, seen := b.normalized[key]; seen {
		return
	}
	comp, _ := b.components[key].(map[string]any)
	if comp == nil {
		return
	}
	// Mark the node in progress so a cyclic parent reference stops here.
	b.normalized[key] = nil
	parentID, _ := comp["parent_id"].(string)
	if parentID != "" {
		b.addNode(parentID)
	}
	name, params, downstream := extractComponent(comp)
	if name == "" {
		name = key
	}
	runtimeDownstream := toStringSlice(comp["downstream"])
	form, routes, hasCategorize := categorizeComponentForm(key, name, params, runtimeDownstream)
	node := graphNode(key, name, form, len(b.nodes))
	b.nodes = append(b.nodes, node)
	b.addComponentEdges(key, name, params, downstream, runtimeDownstream, routes, hasCategorize)
	b.normalized[key] = normalizedComponent(key, name, comp, params, node, parentID, b.normalized)
}

func categorizeComponentForm(key, name string, params map[string]any, downstream []string) (map[string]any, []categorizeRoute, bool) {
	if name != "Categorize" {
		return params, nil, false
	}
	items, routes, allowed, ok := categorizeCanvasData(key, params, downstream)
	if !ok {
		return params, nil, false
	}
	form := make(map[string]any, len(params)+2)
	for k, v := range params {
		if k != "category_description" && k != "__normalize_meta" {
			form[k] = v
		}
	}
	form["items"] = items
	inferredCategories := categorizeCategoriesInferred(params)
	if inferredCategories && len(allowed) > 0 {
		form["categories"] = stringsToAny(allowed)
	}
	if meta := categorizeNormalizeMeta(params, items, allowed, inferredCategories); len(meta) > 0 {
		form["__normalize_meta"] = meta
	}
	return form, routes, true
}

func categorizeCategoriesInferred(params map[string]any) bool {
	explicit, hasExplicit := explicitCategorizeCategories(params)
	if hasExplicit && len(explicit) > 0 {
		return markerCategoriesInferred(params)
	}
	return true
}

func graphNode(key, name string, form map[string]any, index int) map[string]any {
	return map[string]any{
		"id":       key,
		"type":     componentNameToNodeType(name),
		"position": map[string]any{"x": 50.0 + float64(index)*350.0, "y": 200.0},
		// Always emit `data.form` (even when empty) so the React
		// Flow node shape is byte-equal between the Python v1
		// fallback (which reads `obj.params` and may be `{}`) and
		// the Go v2 path. The same invariant applies to the
		// normalised components map above.
		"data":           map[string]any{"label": name, "name": name, "form": form},
		"sourcePosition": "right",
		"targetPosition": "left",
	}
}

func (b *graphBuilder) addComponentEdges(
	key, name string,
	params map[string]any,
	downstream, runtimeDownstream []string,
	routes []categorizeRoute,
	hasCategorize bool,
) {
	add := func(dst, handle, prefix string, encodeHandleLength bool) {
		b.edges = append(b.edges, componentEdge(key, dst, handle, prefix, encodeHandleLength))
	}
	switch {
	case name == "Switch":
		addSwitchEdges(params, downstream, func(dst, handle string) {
			add(dst, handle, "xy-switch__", false)
		})
	case hasCategorize:
		addCategorizeEdges(routes, runtimeDownstream, func(dst, handle string) {
			add(dst, handle, "xy-categorize__", true)
		})
	default:
		for _, dst := range downstream {
			add(dst, "start", "", false)
		}
	}
}

func componentEdge(source, dst, handle, prefix string, encodeHandleLength bool) map[string]any {
	id := "xy-edge__" + source + "-" + dst
	if handle != "start" {
		// Component IDs and Categorize UUID handles may contain
		// hyphens; length-prefix key/handle boundaries where needed.
		id = prefix + strconv.Itoa(len(source)) + "-" + source + "-"
		if encodeHandleLength {
			id += strconv.Itoa(len(handle)) + "-"
		}
		id += handle + "-" + dst
	}
	return map[string]any{
		"id":           id,
		"source":       source,
		"target":       dst,
		"sourceHandle": handle,
		"targetHandle": "end",
	}
}

func normalizedComponent(key, name string, comp, params, node map[string]any, parentID string, normalized map[string]any) map[string]any {
	flat := map[string]any{
		"id":         key,
		"name":       name,
		"downstream": toStringSlice(comp["downstream"]),
		"upstream":   toStringSlice(comp["upstream"]),
		// Always emit `params` (even when empty) so the normalised
		// component shape matches the Python v1 server byte-for-byte.
		"params": params,
	}
	if parentID != "" && normalized[parentID] != nil {
		node["parentId"] = parentID
		flat["parent_id"] = parentID
	}
	return flat
}

// The canvas rebuilds Switch targets from source handles in edge order.
// A downstream node may belong to multiple branches, each with its own edge.
func addSwitchEdges(params map[string]any, downstream []string, addEdge func(string, string)) {
	lastHandle := make(map[string]string, len(downstream))
	for _, dst := range downstream {
		lastHandle[dst] = ""
	}
	addBranch := func(handle string, targets []string) {
		for _, dst := range targets {
			if previous, ok := lastHandle[dst]; ok && previous != handle {
				addEdge(dst, handle)
				lastHandle[dst] = handle
			}
		}
	}
	conditions, _ := params["conditions"].([]any)
	for i, raw := range conditions {
		condition, _ := raw.(map[string]any)
		targets := toStringSlice(condition["to"])
		if dst, ok := condition["to"].(string); ok && dst != "" {
			targets = []string{dst}
		}
		addBranch("Case "+strconv.Itoa(i+1), targets)
	}
	addBranch("end_cpn_ids", toStringSlice(params["end_cpn_ids"]))
	for _, dst := range downstream {
		if lastHandle[dst] == "" {
			addEdge(dst, "start")
			lastHandle[dst] = "start"
		}
	}
}

type categorizeRoute struct {
	handle string
	target string
}

// The canvas renders one output handle per category item (its uuid) and
// rebuilds category_description from those handles in edge order.
func addCategorizeEdges(routes []categorizeRoute, downstream []string, addEdge func(string, string)) {
	allowed := make(map[string]bool, len(downstream))
	for _, dst := range downstream {
		allowed[dst] = true
	}
	covered := make(map[string]bool, len(downstream))
	seen := make(map[string]bool, len(routes))
	for _, route := range routes {
		if route.handle == "" || !allowed[route.target] {
			continue
		}
		key := route.handle + "\x00" + route.target
		if seen[key] {
			continue
		}
		seen[key] = true
		covered[route.target] = true
		addEdge(route.target, route.handle)
	}
	for _, dst := range downstream {
		if !covered[dst] {
			covered[dst] = true
			addEdge(dst, "start")
		}
	}
}

type categorizeCategory struct {
	name           string
	seed           string
	uuid           string
	description    string
	hasDescription bool
	examples       []any
	hasExamples    bool
	targets        []string
}

// categorizeCanvasData converts both runtime Categorize forms into the canvas
// items shape and returns each category's source-handle routes. The runtime
// accepts an ordered item list and/or a category_description map and merges
// the latter over the former; this projection reconciles duplicate item names,
// preserves the effective category set and the runtime's metadata/route
// precedence, and gives every category a distinct handle UUID.
func categorizeCanvasData(key string, params map[string]any, downstream []string) ([]any, []categorizeRoute, []string, bool) {
	rawItems, hasItems := params["items"].([]any)
	rawDesc, hasDesc := params["category_description"].(map[string]any)
	if !hasItems && !hasDesc {
		return nil, nil, nil, false
	}
	byName := make(map[string]*categorizeCategory, len(rawItems)+len(rawDesc))
	itemOrder := make([]string, 0, len(rawItems))
	if hasItems {
		for i, rawItem := range rawItems {
			entry, _ := rawItem.(map[string]any)
			name, _ := entry["name"].(string)
			if name == "" {
				continue
			}
			targets := routeTargetsOrUUID(entry)
			if existing, seen := byName[name]; seen {
				if existing.uuid == "" {
					if handle, ok := entry["uuid"].(string); ok && handle != "" {
						existing.uuid = handle
					}
				}
				if desc, ok := entry["description"].(string); ok && desc != "" {
					existing.description = desc
					existing.hasDescription = true
				}
				if examples, ok := entry["examples"]; ok {
					existing.examples = append(existing.examples, categorizeExamples(examples)...)
					existing.hasExamples = true
				}
				if len(targets) > 0 {
					existing.targets = targets
				}
				continue
			}
			category := &categorizeCategory{
				name:    name,
				seed:    key + "\x00" + name + "\x00" + strconv.Itoa(i),
				targets: targets,
			}
			if handle, ok := entry["uuid"].(string); ok {
				category.uuid = handle
			}
			if desc, ok := entry["description"].(string); ok && desc != "" {
				category.description = desc
				category.hasDescription = true
			}
			if examples, ok := entry["examples"]; ok {
				category.examples = categorizeExamples(examples)
				category.hasExamples = true
			}
			byName[name] = category
			itemOrder = append(itemOrder, name)
		}
	}
	if hasDesc {
		names := make([]string, 0, len(rawDesc))
		for name := range rawDesc {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			category, exists := byName[name]
			if !exists {
				category = &categorizeCategory{
					name: name,
					seed: key + "\x00" + name,
				}
				byName[name] = category
			}
			rawEntry := rawDesc[name]
			if desc, ok := rawEntry.(string); ok {
				category.description = desc
				category.hasDescription = true
				continue
			}
			entry, _ := rawEntry.(map[string]any)
			if entry == nil {
				continue
			}
			if category.uuid == "" {
				if handle, ok := entry["uuid"].(string); ok {
					category.uuid = handle
				}
			}
			if desc, ok := entry["description"].(string); ok {
				category.description = desc
				category.hasDescription = true
			}
			// A map entry overrides item examples even when it omits the key,
			// matching categoryMetadataFrom + mergeStringSliceMap at runtime.
			category.examples = categorizeExamples(entry["examples"])
			category.hasExamples = true
			if targets := routeTargetsOrUUID(entry); len(targets) > 0 {
				category.targets = targets
			}
		}
	}
	effectiveNames := effectiveCategorizeNames(params, itemOrder, rawDesc)
	allowedNames := slices.Clone(effectiveNames)
	if configured, _ := params["default_category"].(string); configured != "" {
		if _, ok := byName[configured]; ok {
			found := false
			for _, name := range effectiveNames {
				if name == configured {
					found = true
					break
				}
			}
			if !found {
				effectiveNames = append(effectiveNames, configured)
			}
		}
	}
	allowedDownstream := make(map[string]bool, len(downstream))
	for _, dst := range downstream {
		allowedDownstream[dst] = true
	}
	// Keep frontend-reserved handles out of category UUIDs; "end" is preserved
	// via enforceHandleIds' Categorize exemption.
	usedHandles := map[string]bool{
		"start":          true,
		"end_cpn_ids":    true,
		"tool":           true,
		"agentTop":       true,
		"agentBottom":    true,
		"agentException": true,
	}
	items := make([]any, 0, len(effectiveNames))
	routes := make([]categorizeRoute, 0, len(effectiveNames))
	for _, name := range effectiveNames {
		category := byName[name]
		if category == nil {
			category = &categorizeCategory{name: name, seed: key + "\x00" + name}
		}
		handle := uniqueCategorizeHandle(category, usedHandles)
		item := map[string]any{"name": category.name, "uuid": handle}
		if category.hasDescription {
			item["description"] = category.description
		}
		if category.hasExamples {
			item["examples"] = category.examples
		}
		items = append(items, item)
		targets := category.targets
		if len(targets) > 0 && !allowedDownstream[targets[0]] {
			// Runtime selects only the first target and rejects it outside the
			// registered downstream set; don't promote a later target on save.
			targets = nil
		}
		for _, target := range targets {
			routes = append(routes, categorizeRoute{handle: handle, target: target})
		}
	}
	return items, routes, allowedNames, true
}

// effectiveCategorizeNames mirrors the runtime's category-set selection:
// an explicit `categories` override wins (an empty override falls through to
// category_description names), otherwise item names win and the description
// map only overlays them; description-map names are used only when no item
// categories exist.
func effectiveCategorizeNames(params map[string]any, itemOrder []string, rawDesc map[string]any) []string {
	var names []string
	if explicit, ok := explicitCategorizeCategories(params); ok {
		if len(explicit) > 0 {
			names = explicit
		} else if len(rawDesc) > 0 {
			names = sortedMapKeys(rawDesc)
		}
	} else if len(itemOrder) > 0 {
		names = itemOrder
	} else if len(rawDesc) > 0 {
		names = sortedMapKeys(rawDesc)
	}
	seen := make(map[string]bool, len(names))
	out := make([]string, 0, len(names))
	for _, name := range names {
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func explicitCategorizeCategories(params map[string]any) ([]string, bool) {
	raw, ok := params["categories"]
	if !ok {
		return nil, false
	}
	switch value := raw.(type) {
	case []string:
		return value, true
	case []any:
		out := make([]string, 0, len(value))
		for _, item := range value {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out, true
	}
	return nil, false
}

func sortedMapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// markerCategoriesInferred reports whether saved component params carry the
// canvas serializer's marker for a generated, still-synchronized category list.
func markerCategoriesInferred(params map[string]any) bool {
	meta, _ := params["__normalize_meta"].(map[string]any)
	if meta == nil {
		return false
	}
	inferred, _ := meta["categoriesInferred"].(bool)
	return inferred
}

// categorizeNormalizeMeta describes which Categorize form fields were inferred
// from the normalized DSL (rather than explicitly configured) and which item
// UUIDs represent fallback-only categories/defaults. buildCategorize in the
// web client consumes this marker when saving canvas edits and retains it in
// component params so a later components-only reload stays synchronized.
func categorizeNormalizeMeta(params map[string]any, items []any, allowed []string, categoriesInferred bool) map[string]any {
	allowedSet := make(map[string]bool, len(allowed))
	for _, name := range allowed {
		allowedSet[name] = true
	}
	meta := map[string]any{}
	if categoriesInferred {
		meta["categoriesInferred"] = true
	}
	configured, _ := params["default_category"].(string)
	fallbackUUIDs := make([]any, 0)
	defaultUUID := ""
	for _, rawItem := range items {
		item, _ := rawItem.(map[string]any)
		name, _ := item["name"].(string)
		uuid, _ := item["uuid"].(string)
		if uuid == "" {
			continue
		}
		if !allowedSet[name] {
			fallbackUUIDs = append(fallbackUUIDs, uuid)
		}
		if configured != "" && name == configured {
			defaultUUID = uuid
		}
	}
	if len(fallbackUUIDs) > 0 {
		meta["fallbackUuids"] = fallbackUUIDs
	}
	if defaultUUID != "" {
		meta["defaultUuid"] = defaultUUID
	}
	return meta
}

func uniqueCategorizeHandle(category *categorizeCategory, used map[string]bool) string {
	candidate := category.uuid
	if candidate == "" {
		candidate = uuid.NewSHA1(uuid.NameSpaceOID, []byte(category.seed)).String()
	}
	if !used[candidate] {
		used[candidate] = true
		return candidate
	}
	for salt := 0; ; salt++ {
		seed := category.seed + "\x00" + strconv.Itoa(salt) + "\x00" + candidate
		next := uuid.NewSHA1(uuid.NameSpaceOID, []byte(seed)).String()
		if !used[next] {
			used[next] = true
			return next
		}
	}
}

func categorizeExamples(v any) []any {
	examples := make([]any, 0)
	add := func(raw any) {
		switch value := raw.(type) {
		case string:
			if value != "" {
				examples = append(examples, map[string]any{"value": value})
			}
		case map[string]any:
			if s, ok := value["value"].(string); ok && s != "" {
				examples = append(examples, map[string]any{"value": s})
			}
		}
	}
	switch value := v.(type) {
	case []any:
		for _, raw := range value {
			add(raw)
		}
	case []string:
		for _, raw := range value {
			add(raw)
		}
	}
	return examples
}

func routeTargets(v any) []string {
	switch value := v.(type) {
	case string:
		if value == "" {
			return nil
		}
		return []string{value}
	case []string:
		if len(value) == 0 || value[0] == "" {
			return nil
		}
		return []string{value[0]}
	case []any:
		if len(value) == 0 {
			return nil
		}
		if first, ok := value[0].(string); ok && first != "" {
			return []string{first}
		}
	}
	return nil
}

func routeTargetsOrUUID(entry map[string]any) []string {
	if targets := routeTargets(entry["to"]); len(targets) > 0 {
		return targets
	}
	if handle, ok := entry["uuid"].(string); ok && handle != "" {
		return []string{handle}
	}
	return nil
}

// extractComponent pulls (name, params, downstream) out of a component
// block. The Go port stores them flat (`name` / `params` at top
// level). Returns empty values for missing fields.
func extractComponent(comp map[string]any) (name string, params map[string]any, downstream []string) {
	if obj, ok := comp["obj"].(map[string]any); ok {
		name, _ = obj["component_name"].(string)
		if p, ok := obj["params"].(map[string]any); ok {
			params = p
		}
		// Read obj.downstream first; the trailing outer-downstream
		// append below handles the case where the v1 writer put the
		// topology on the outer field. Use a local var so the nil
		// check stays unambiguous to the nilness analyser.
		var ds []string
		ds = toStringSlice(obj["downstream"])
		if len(ds) > 0 {
			downstream = ds
		}
	}
	if name == "" {
		name, _ = comp["name"].(string)
	}
	if params == nil {
		if p, ok := comp["params"].(map[string]any); ok {
			params = p
		}
	}
	downstream = append(downstream, toStringSlice(comp["downstream"])...)
	return name, params, downstream
}

func toStringSlice(v any) []string {
	// Folding a freshly derived graph reads the flat components before a JSON round trip.
	if ids, ok := v.([]string); ok {
		return slices.Clone(ids)
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, x := range arr {
		if s, ok := x.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// deepCopyDSL returns a recursive copy so normalization never mutates the
// caller's nested JSON values. Runtime alias rewrites walk every string in
// the DSL, not only graph and component entries. It delegates to the canonical
// common.DeepCopyMap, which deep-copies nested maps/slices and copies []byte
// defensively (primitives are shared by reference, which is safe for the
// JSON-native DSL values this package handles).
func deepCopyDSL(dsl map[string]any) map[string]any {
	return common.DeepCopyMap(dsl)
}

// stringsToAny is the inverse of toStringSlice: it packs a []string
// back into a []any so a downstream `.([]any)` type assertion
// succeeds. The fold step needs this because it computes a
// []string and the parent component's downstream slot is consumed
// elsewhere as []any.
func stringsToAny(s []string) []any {
	out := make([]any, 0, len(s))
	for _, x := range s {
		if x == "" {
			continue
		}
		out = append(out, x)
	}
	if len(out) == 0 {
		return []any{}
	}
	return out
}

// componentNameToNodeType maps a component_name to the front-end React
// Flow node type. Unknown names fall back to "agentNode" — the
// front-end re-derives the operator from `data.label`, so an unknown
// type is still rendered (just possibly in a generic shape). The user
// can re-pick a type from the operator palette to refine.
var componentNameToNodeTypeMap = map[string]string{
	"Begin":              "beginNode",
	"Retrieval":          "ragNode",
	"Categorize":         "categorizeNode",
	"ScoredSwitch":       "scoredSwitchNode",
	"Message":            "messageNode",
	"Answer":             "messageNode",
	"RewriteQuestion":    "rewriteNode",
	"ExeSQL":             "toolNode",
	"Switch":             "switchNode",
	"Agent":              "agentNode",
	"Tool":               "toolNode",
	"File":               "fileNode",
	"MemoryMessage":      "messageNode",
	"Parser":             "parserNode",
	"Tokenizer":          "tokenizerNode",
	"GeneralChunker":     "chunkerNode",
	"TokenChunker":       "chunkerNode",
	"TitleChunker":       "chunkerNode",
	"OneChunker":         "chunkerNode",
	"QAChunker":          "chunkerNode",
	"TableChunker":       "chunkerNode",
	"PageChunker":        "chunkerNode",
	"Extractor":          "contextNode",
	"Loop":               "loopNode",
	"LoopStart":          "loopStartNode",
	"ExitLoop":           "exitLoopNode",
	"Iteration":          "iterationNode",
	"IterationStart":     "iterationStartNode",
	"Parallel":           "parallelNode",
	"DataOperations":     "dataOperationsNode",
	"ListOperations":     "listOperationsNode",
	"VariableAssigner":   "variableAssignerNode",
	"VariableAggregator": "variableAggregatorNode",
	"Keyword":            "keywordNode",
	"Note":               "noteNode",
	"Placeholder":        "placeholderNode",
	"Code":               "toolNode",
}

func componentNameToNodeType(name string) string {
	if t, ok := componentNameToNodeTypeMap[name]; ok {
		return t
	}
	return "agentNode"
}

// foldLegacyLoopVariants collapses Loop+LoopItem and Iteration+IterationItem
// node pairs into single Loop / Parallel nodes. The fold runs at the
// decoder boundary so every Go path (handler, service, future Compile)
// inherits the compatibility for free.
//
// The algorithm:
//
//  1. Build a childOf map from graph.nodes[*].parentId. If graph is
//     missing, childOf is empty and the fold degrades to a pure rename.
//  2. For each component whose component_name is "LoopItem" or
//     "IterationItem": drop it from components and, if its parent is
//     known, append the child's downstream to the parent's downstream
//     (preserving the React-Flow edge topology).
//  3. Rename remaining "Iteration" parents to "Parallel" so the
//     downstream compile / expand paths only need to know about the
//     modern names. Loop parents keep their canonical "Loop" name.
//
// Notes:
//   - Child params are not merged into the parent. The control surface
//     (loop_variables / loop_termination_condition / items_ref) lives
//     on the parent; child params typically carry only `outputs` schema
//     declarations that are derived at runtime, not stored in the dsl.
//   - This function mutates `dsl` in place (the caller already gave us
//     a defensive copy at the top of NormalizeForCanvas).
func foldLegacyLoopVariants(dsl map[string]any) {
	rawComps, _ := dsl["components"].(map[string]any)
	if len(rawComps) == 0 {
		return
	}

	// Build parent-of map from graph.nodes. parentId is a React-Flow
	// node-level field (verified in testdata/all.json:309).
	childOf := buildParentMap(dsl)

	// (1) Walk every component, drop legacy children, append their
	// downstream to the parent's downstream.
	for childID, raw := range rawComps {
		comp, _ := raw.(map[string]any)
		if comp == nil {
			continue
		}
		childName := componentNameFromComp(comp)
		if !isLegacyChildName(childName) {
			continue
		}
		parentID, ok := childOf[childID]
		if !ok {
			// No parent visible in the graph via parentId
			// mapping. Keep the child — deleting it could
			// leave dangling downstream references in the
			// parent component.
			continue
		}
		parentRaw, ok := rawComps[parentID]
		if !ok {
			delete(rawComps, childID)
			continue
		}
		parentComp, _ := parentRaw.(map[string]any)
		if parentComp == nil {
			delete(rawComps, childID)
			continue
		}
		// Append child downstream to parent downstream, then drop
		// the child id itself from the parent's downstream list —
		// the child is the entry node, not an execution target, so
		// once folded it must not appear in any edge. The result is
		// stored as []any (not []string) so a consumer can do a
		// `parent["downstream"].([]any)` type assertion without
		// losing data.
		childDS := toStringSlice(childCompDownstream(comp))
		merged := mergeDownstream(toStringSlice(parentComp["downstream"]), childDS)
		merged = removeFromSlice(merged, childID)
		parentComp["downstream"] = stringsToAny(merged)
		// Also append to the parent graph node's downstream, if we
		// have a graph. This keeps the React-Flow edges in sync with
		// the topology map.
		if graph, _ := dsl["graph"].(map[string]any); graph != nil {
			if nodes, _ := graph["nodes"].([]any); nodes != nil {
				for _, n := range nodes {
					nm, _ := n.(map[string]any)
					if nm == nil {
						continue
					}
					if id, _ := nm["id"].(string); id == parentID {
						// The graph node's downstream isn't a
						// standard field; the standard React-Flow
						// topology is encoded in `edges`. Leave the
						// graph node alone; the user will re-save
						// to re-derive edges from components.
					}
				}
			}
		}
		// Drop the child from components.
		delete(rawComps, childID)
	}

	// (2) Rename "Iteration" parents to "Parallel". The
	// `component_name` lives under `obj.component_name` (v1 shape) or
	// `name` (Go flat shape); we rewrite both keys for safety.
	for id, raw := range rawComps {
		comp, _ := raw.(map[string]any)
		if comp == nil {
			continue
		}
		if componentNameFromComp(comp) != componentNameIteration {
			continue
		}
		if obj, ok := comp["obj"].(map[string]any); ok {
			obj["component_name"] = componentNameParallel
		}
		comp["name"] = componentNameParallel
		// Also rewrite the graph node label so the React-Flow
		// renderer's componentNameToNodeTypeMap lookup ("Parallel" →
		// "parallelNode") succeeds on the next paint.
		if graph, _ := dsl["graph"].(map[string]any); graph != nil {
			if nodes, _ := graph["nodes"].([]any); nodes != nil {
				for _, n := range nodes {
					nm, _ := n.(map[string]any)
					if nm == nil || nm["id"] != id {
						continue
					}
					if data, _ := nm["data"].(map[string]any); data != nil {
						data["label"] = componentNameParallel
						data["name"] = componentNameParallel
					}
					nm["type"] = componentNameToNodeType(componentNameParallel)
				}
			}
		}
	}
}

// buildParentMap scans graph.nodes for React-Flow's parentId field and
// returns id → parentID. Returns an empty map if graph or nodes is
// missing.
func buildParentMap(dsl map[string]any) map[string]string {
	out := map[string]string{}
	graph, _ := dsl["graph"].(map[string]any)
	if graph == nil {
		return out
	}
	nodes, _ := graph["nodes"].([]any)
	if len(nodes) == 0 {
		return out
	}
	for _, n := range nodes {
		nm, _ := n.(map[string]any)
		if nm == nil {
			continue
		}
		id, _ := nm["id"].(string)
		parent, _ := nm["parentId"].(string)
		if id != "" && parent != "" {
			out[id] = parent
		}
	}
	return out
}

// componentNameFromComp returns the component_name from either the
// nested `obj` (v1) or the flat `name` (Go) shape.
func componentNameFromComp(comp map[string]any) string {
	if obj, ok := comp["obj"].(map[string]any); ok {
		if n, _ := obj["component_name"].(string); n != "" {
			return n
		}
	}
	if n, _ := comp["name"].(string); n != "" {
		return n
	}
	return ""
}

// childCompDownstream returns a child component's downstream list,
// looking at the outer `downstream` (v1) and `obj.downstream` (legacy
// v1 double-write) keys.
func childCompDownstream(comp map[string]any) any {
	if d, ok := comp["downstream"]; ok {
		return d
	}
	if obj, ok := comp["obj"].(map[string]any); ok {
		if d, ok := obj["downstream"]; ok {
			return d
		}
	}
	return nil
}

// mergeDownstream returns parent ∪ child in stable order, with parent
// entries first. Duplicates dropped.
func mergeDownstream(parent, child []string) []string {
	if len(child) == 0 {
		return parent
	}
	seen := make(map[string]bool, len(parent)+len(child))
	out := make([]string, 0, len(parent)+len(child))
	for _, s := range parent {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, s := range child {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	if len(out) == 0 {
		return []string{}
	}
	return out
}

// removeFromSlice returns a copy of s with the first occurrence of
// drop removed (or s unchanged if drop is absent). Used by the loop
// fold to filter the child id out of the parent's downstream list
// once the child has been merged in.
func removeFromSlice(s []string, drop string) []string {
	if drop == "" {
		return s
	}
	out := make([]string, 0, len(s))
	for _, x := range s {
		if x == drop {
			continue
		}
		out = append(out, x)
	}
	return out
}

// isLegacyChildName reports whether name is a legacy parent-child
// control node that should be folded away.
func isLegacyChildName(name string) bool {
	return name == componentNameLoopItem || name == componentNameIterationItem
}
