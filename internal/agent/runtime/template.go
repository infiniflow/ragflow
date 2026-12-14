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

// runtime — {{...}} variable reference parser shared by canvas and
// component packages.
//
// The regex is byte-for-byte identical to agent/component/base.py:368
// — any drift must be coordinated with the Python regex in the same
// line.
package runtime

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"ragflow/internal/common"
)

// VarRefPattern matches the RAGFlow variable reference syntax.
// Matches agent/component/base.py variable_ref_patt exactly after
// PR #16792 (which widened cpn_id from [a-zA-Z:0-9]+ to
// [a-zA-Z0-9_:]+ to accept underscores in frontend-emitted ids as
// well as colons in legacy DSL ids).
//
// Pattern:
//
//	\{+\s*(<ref>)\s*\}+
//	where <ref> = cpn_id@param | sys.x | env.x | item | index
//	cpn_id = [a-zA-Z:0-9_]+   (character classes match Python's [a-zA-Z0-9_:]+)
//	param  = [A-Za-z0-9_.-]+
//
// Capture group 1 holds the bare ref without braces (e.g. "cpn_0@content",
// "sys.query", "env.max_tokens", "item", "index").
var VarRefPattern = regexp.MustCompile(`\{+\s*([a-zA-Z:0-9_]+@[A-Za-z0-9_.-]+|sys\.[A-Za-z0-9_.]+|env\.[A-Za-z0-9_.]+|item|index)\s*\}+`)

// ExtractRefs returns the unique ref strings (without the surrounding
// braces) appearing in s, in first-occurrence order. Pure regex — does not
// touch state. Use this when you need to know "which references does this
// template contain?" without resolving.
func ExtractRefs(s string) []string {
	matches := VarRefPattern.FindAllStringSubmatch(s, -1)
	if len(matches) == 0 {
		return nil
	}
	refs := make([]string, 0, len(matches))
	for _, m := range matches {
		refs = append(refs, m[1])
	}
	return common.Deduplicate(refs)
}

// ResolveWholeVar returns the raw state value when s is exactly one {{...}}
// reference. ok is false when s is plain text, has any text around the
// reference (spaces included, since they are part of the value), or the
// reference does not resolve to a non-nil value. Spaces inside the braces are
// matched by VarRefPattern. Comparison operators use it so a referenced list
// or map is compared as a value; ResolveTemplate would turn it into JSON
// text.
func ResolveWholeVar(s string, state *CanvasState) (value any, ok bool) {
	if state == nil {
		return nil, false
	}
	loc := VarRefPattern.FindStringSubmatchIndex(s)
	if loc == nil || loc[0] != 0 || loc[1] != len(s) {
		return nil, false
	}
	v, err := state.GetVar(s[loc[2]:loc[3]])
	if err != nil || v == nil {
		return nil, false
	}
	return v, true
}

// ResolveTemplate substitutes every {{...}} in s with the current
// state's value for that ref. Unresolvable refs (GetVar returns
// nil) become errors — the Go port trades Python's silent
// soft-fail (canvas.py:177-178 returns "" for None) for a
// Go-idiomatic loud-fail so parameter binding can surface
// misconfigured canvases early. The partial output (with "" in
// place of the unresolved ref) is still returned so callers can
// choose to log it.
//
// Supported forms match GetVar (cpn_id@param[.path], sys.x[.path], env.x[.path],
// item, index).
//
// Strings are inserted as-is and every other value as JSON, the same as
// ResolveTemplateForDisplay. %v would print a map as map[k:v], a list as
// [a b] and a whole-number float64 (how JSON numbers decode) such as 1234567
// as 1.234567e+06, and the result is sent to LLMs and SQL databases.
func ResolveTemplate(s string, state *CanvasState) (string, error) {
	if !VarRefPattern.MatchString(s) {
		return s, nil
	}
	var firstErr error
	out := VarRefPattern.ReplaceAllStringFunc(s, func(match string) string {
		// Re-extract the bare ref from the match (ReplaceAllStringFunc gives
		// the whole match, not the subgroup).
		sub := VarRefPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		ref := sub[1]
		v, err := state.GetVar(ref)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("agent: resolve %q: %w", ref, err)
			}
			return ""
		}
		if v == nil {
			if firstErr == nil {
				firstErr = NewUserFacingError(fmt.Sprintf("Can't find variable: '%s'", ref))
			}
			return ""
		}
		return stringifyDisplayValue(v)
	})
	return out, firstErr
}

// ResolveTemplateForDisplay is the display-only variant of
// ResolveTemplate. Unresolvable refs (GetVar returns nil or an
// error) render as empty string instead of failing the call.
// Intended for Message-style template rendering where the partial
// output is what the user ultimately sees; parameter binding
// call sites should keep using ResolveTemplate so a misconfigured
// ref surfaces as an error early.
//
// Mirrors the Python canvas.py:177-178 soft-fail ("unresolved ref
// → empty string") for display rendering.
func ResolveTemplateForDisplay(s string, state *CanvasState) string {
	if state == nil || !VarRefPattern.MatchString(s) {
		return s
	}
	return VarRefPattern.ReplaceAllStringFunc(s, func(match string) string {
		sub := VarRefPattern.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		v, _ := state.GetVar(sub[1])
		if v == nil {
			return ""
		}
		return stringifyDisplayValue(v)
	})
}

// stringifyDisplayValue mirrors Message._stringify_message_value in Python:
// strings pass through unchanged, while lists, maps, numbers, and booleans
// use JSON syntax. In particular, a []string{"user: 1"} reference must render
// as ["user: 1"], not Go's fmt representation [user: 1].
// FormatDisplayValue renders a variable value the way display templates do.
func FormatDisplayValue(value any) string {
	return stringifyDisplayValue(value)
}

func stringifyDisplayValue(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	if text, ok := FormatNumber(value); ok {
		return text
	}
	value = exactNumbersForJSON(value)

	var buf strings.Builder
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err == nil {
		return strings.TrimSuffix(buf.String(), "\n")
	}
	return fmt.Sprintf("%v", value)
}

// FormatNumber renders a scalar number the way templates insert it, and
// reports false for anything else. Integers and json.Number keep their
// digits. A finite whole float64 or float32 below 1e21 is written with its
// exact digits: JSON's shortest round-trip form would write 2^60 as
// 1152921504606847000, a different ID. Other floats use their JSON form
// (0.1, 1e-07, 1.1805916207174113e+21).
func FormatNumber(value any) (string, bool) {
	switch x := value.(type) {
	case json.Number:
		return x.String(), true
	case int:
		return strconv.FormatInt(int64(x), 10), true
	case int32:
		return strconv.FormatInt(int64(x), 10), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return formatFloat(x, 64), true
	case float32:
		return formatFloat(float64(x), 32), true
	}
	return "", false
}

func formatFloat(f float64, bitSize int) string {
	if isExactDigitsFloat(f) {
		return strconv.FormatFloat(f, 'f', 0, bitSize)
	}
	var v any = f
	if bitSize == 32 {
		v = float32(f)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	return string(b)
}

// isExactDigitsFloat reports whether f is a finite whole number below 1e21,
// the range where encoding/json writes plain digits. There it writes the
// shortest round-trip digits, which for whole numbers above 2^53 name a
// different integer (2^60 becomes 1152921504606847000). Above 1e21 it uses
// exponent form, which parses back to the same float.
func isExactDigitsFloat(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f) && math.Abs(f) < 1e21
}

// exactFloatNumber returns f as a json.Number with its exact digits when
// encoding/json would otherwise round them (whole numbers above 2^53 and
// below 1e21).
func exactFloatNumber(f float64, bitSize int) (json.Number, bool) {
	if isExactDigitsFloat(f) && math.Abs(f) > 1<<53 {
		return json.Number(strconv.FormatFloat(f, 'f', 0, bitSize)), true
	}
	return "", false
}

// ExactJSONValue is exactNumbersForJSON for snapshot writers outside this
// package: encode its result with encoding/json and whole floats above 2^53
// keep their exact digits.
func ExactJSONValue(v any) any {
	return exactNumbersForJSON(v)
}

// exactNumbersForJSON copies the maps and lists in v, replacing whole floats
// that encoding/json would round with json.Number exact digits (see
// exactFloatNumber), so a nested ID renders the same as the scalar. Values
// without such floats are returned unchanged.
func exactNumbersForJSON(v any) any {
	switch x := v.(type) {
	case float64:
		if n, ok := exactFloatNumber(x, 64); ok {
			return n
		}
	case float32:
		if n, ok := exactFloatNumber(float64(x), 32); ok {
			return n
		}
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, item := range x {
			out[k] = exactNumbersForJSON(item)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = exactNumbersForJSON(item)
		}
		return out
	case []map[string]any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = exactNumbersForJSON(item)
		}
		return out
	case []float64:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = exactNumbersForJSON(item)
		}
		return out
	}
	return v
}
