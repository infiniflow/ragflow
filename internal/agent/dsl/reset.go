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

// reset.go: DSL-level "reset" transform for persisted canvas state.
//
// Because the canvas executor is reconstructed from the DSL on every Run,
// per-component runtime caches are discarded automatically and per-session
// Redis keys remain owned by the runtime. ResetForCanvas handles the
// persisted DSL wipe before writing `user_canvas.dsl` back via the service
// layer, returning the reset DSL shape expected by POST
// /api/v1/agents/:canvas_id/reset:
//
//   - empties history, retrieval, memory, and path;
//   - zeroes out every "sys.*" key in globals;
//   - restores every "env.*" key in globals from its declared default in
//     variables.

package dsl

import (
	"maps"
	"ragflow/internal/common"
)

// ResetForNewSession returns a defensive copy of dsl with only
// conversation-owned state cleared. A fresh session must not inherit the
// runtime replica's conversation history or execution path, while reusable
// state such as memory, retrieval results, environment variables, and graph
// structure is preserved.
func ResetForNewSession(dsl map[string]any) map[string]any {
	if dsl == nil {
		return map[string]any{}
	}
	out := common.DeepCopyMap(dsl)
	out["history"] = []any{}
	out["path"] = []any{}

	globals, _ := out["globals"].(map[string]any)
	if globals == nil {
		globals = map[string]any{}
		out["globals"] = globals
	}
	globals["sys.history"] = []any{}
	return out
}

// ResetForCanvas returns a defensive copy of dsl with all per-run
// state cleared, ready to be persisted back into user_canvas.dsl:
//
//   - history, retrieval, memory, path → emptied
//   - globals["sys.<name>"] → zeroed by type (string→"", number→0,
//     bool→false, list→[], dict→{}, other→nil)
//   - globals["env.<name>"] → restored from variables[name].value
//     when present; otherwise zeroed by the variable's declared
//     "type" (number→0, boolean→false, object→{}, array→[], else→"")
//
// Anything else in the DSL (graph, components, messages, ...)
// is left untouched.
func ResetForCanvas(dsl map[string]any) map[string]any {
	if dsl == nil {
		return map[string]any{}
	}
	out := maps.Clone(dsl)

	// Per-run accumulators: replace whatever is stored under these keys with
	// fresh empty slices (not nil) so JSON serialization emits `[]`.
	out["history"] = []any{}
	out["retrieval"] = []any{}
	out["memory"] = []any{}
	out["path"] = []any{}

	// Snapshot variables (env.* defaults) so the env.* reset loop
	// below is stable even when globals is otherwise empty.
	// Deep-copy both maps — the reset loop mutates `globals` in
	// place, and the service layer feeds the same DSL back into
	// the response body after persistence. A shallow copy would
	// leak the wipe back into the caller's view of the row.
	vars, _ := out["variables"].(map[string]any)
	if vars == nil {
		vars = map[string]any{}
	}
	vars = common.DeepCopyMap(vars)

	globals, _ := out["globals"].(map[string]any)
	if globals == nil {
		// An empty / missing globals map is valid: leave globals as-is
		// instead of inserting a nil.
		return out
	}
	globals = common.DeepCopyMap(globals)
	// Stash the (deep-copied) globals back into out so the
	// returned DSL reflects every change the reset loop makes.
	out["globals"] = globals

	// Reset in place on the snapshot. Go map iteration order is
	// non-deterministic, so collect the sys./env. keys first and
	// then mutate the map to avoid any "read+write during
	// iteration" gotcha.
	sysKeys := make([]string, 0)
	envKeys := make([]string, 0)
	for k := range globals {
		switch {
		case len(k) > 4 && k[:4] == "sys.":
			sysKeys = append(sysKeys, k)
		case len(k) > 4 && k[:4] == "env.":
			envKeys = append(envKeys, k)
		}
	}

	for _, k := range sysKeys {
		globals[k] = zeroByType(globals[k])
	}
	for _, k := range envKeys {
		name := k[4:]
		v, ok := vars[name].(map[string]any)
		if !ok {
			// No declared default → empty string, matching the
			// Python `else: self.globals[k] = ""` branch when
			// the variable entry is missing entirely.
			globals[k] = ""
			continue
		}
		if value, present := v["value"]; present && value != nil {
			globals[k] = value
			continue
		}
		globals[k] = zeroByVariableType(v)
	}

	return out
}

// zeroByType returns the type-appropriate "empty" value for v,
// matching the Python reset() branch for sys.* keys:
//
//	string  -> ""
//	int     -> 0
//	float   -> 0
//	list    -> []
//	dict    -> {}
//	other   -> nil
//
// The list / dict branches return a fresh empty container, not a
// shared nil — consistent with the Python literal `[]` / `{}`.
// Primitives (string, int, float) are returned as fresh zero
// values; this is fine because the caller is going to overwrite
// the map entry with the return value anyway.
func zeroByType(v any) any {
	switch v.(type) {
	case string:
		return ""
	case bool:
		return false
	case int:
		return 0
	case int32:
		return int32(0)
	case int64:
		return int64(0)
	case float32:
		return float32(0)
	case float64:
		return float64(0)
	case []any:
		return []any{}
	case map[string]any:
		return map[string]any{}
	default:
		return nil
	}
}

// zeroByVariableType mirrors the Python `else` branch that runs
// when an env.* variable is declared but has no `value` field.
// The Python source keys on the declared "type" string:
//
//	"number"   -> 0
//	"boolean"  -> False
//	"object"   -> {}
//	"array*"   -> []
//	else       -> ""   (covers "string" and unknown)
func zeroByVariableType(v map[string]any) any {
	t, _ := v["type"].(string)
	switch t {
	case "number":
		return 0
	case "boolean":
		return false
	case "object":
		return map[string]any{}
	}
	if len(t) >= 5 && t[:5] == "array" {
		return []any{}
	}
	return ""
}
