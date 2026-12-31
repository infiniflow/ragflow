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

// Package component — StringTransform.
//
// StringTransform has two modes:
//
//	split — break a string on one or more literal delimiters
//	merge — substitute {{name}} placeholders in a script with values
//	        pulled from the inputs map or the canvas state
//
// Merge supports {{name}} placeholders only; full Jinja2 control flow
// (`{% if %}`, `{% for %}`) is not implemented here.
package component

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/common"

	"gorm.io/gorm"
)

const componentNameStringTransform = "StringTransform"

// stringTransformParam is the static configuration.
type stringTransformParam struct {
	Method     string   `json:"method"`     // "split" or "merge"
	Script     string   `json:"script"`     // merge mode: template
	SplitRef   string   `json:"split_ref"`  // split mode: state ref to read
	Delimiters []string `json:"delimiters"` // split: literal delimiters; merge: first delimiter joins arrays
}

// Update copies a fresh param map into the receiver.
func (p *stringTransformParam) Update(conf map[string]any) error {
	if conf == nil {
		conf = map[string]any{}
	}
	p.Method, _ = conf["method"].(string)
	if p.Method == "" {
		p.Method = "split"
	}
	p.Script, _ = conf["script"].(string)
	p.SplitRef, _ = conf["split_ref"].(string)

	switch v := conf["delimiters"].(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		p.Delimiters = out
	case []string:
		// already correct shape
		p.Delimiters = append(p.Delimiters[:0], v...)
	case string:
		// the agent UI saves merge-mode delimiters as a single string;
		// not trimmed, since "\n", "\t" and " " are valid delimiters
		p.Delimiters = nil
		if v != "" {
			p.Delimiters = []string{v}
		}
	case nil:
		// leave unchanged
	default:
		// unknown shape — treat as empty; Check() will reject
		p.Delimiters = nil
	}
	return nil
}

// Check validates the param.
func (p *stringTransformParam) Check() error {
	switch p.Method {
	case "split", "merge":
		// ok
	default:
		return &ParamError{Field: "method", Reason: "must be one of: split, merge"}
	}
	if len(p.Delimiters) == 0 {
		return &ParamError{Field: "delimiters", Reason: "must not be empty"}
	}
	return nil
}

// AsDict returns the params as a plain map.
func (p *stringTransformParam) AsDict() map[string]any {
	return map[string]any{
		"method":     p.Method,
		"script":     p.Script,
		"split_ref":  p.SplitRef,
		"delimiters": p.Delimiters,
	}
}

// placeholderPattern matches {{name}} where name is an identifier-like
// sequence. Intentionally narrower than the canvas var-ref pattern
// (which also handles sys.x / env.x) because merge placeholders are
// looked up in the inputs map and/or canvas state by simple key, not
// the full cpn_id@param / sys.x / env.x grammar.
var placeholderPattern = regexp.MustCompile(`\{\{\s*([A-Za-z_][A-Za-z0-9_]*)\s*\}\}`)

// StringTransformComponent implements the split/merge component.
type StringTransformComponent struct {
	name  string
	param stringTransformParam
}

// NewStringTransformComponent constructs a StringTransform from the
// DSL param map.
func NewStringTransformComponent(params map[string]any) (Component, error) {
	p := &stringTransformParam{}
	if err := p.Update(params); err != nil {
		return nil, fmt.Errorf("StringTransform: param update: %w", err)
	}
	if err := p.Check(); err != nil {
		return nil, fmt.Errorf("StringTransform: param check: %w", err)
	}
	return &StringTransformComponent{
		name:  componentNameStringTransform,
		param: *p,
	}, nil
}

// Name returns the registered component name.
func (s *StringTransformComponent) Name() string { return s.name }

// Invoke runs the configured method (split or merge) and returns
// outputs["result"] with the transformed payload.
func (s *StringTransformComponent) Invoke(ctx context.Context, db *gorm.DB, inputs map[string]any) (map[string]any, error) {
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil {
		return nil, fmt.Errorf("StringTransform: %w", err)
	}
	if state == nil {
		return nil, fmt.Errorf("StringTransform: nil canvas state")
	}

	if s.param.Method == "split" {
		return s.doSplit(ctx, state, inputs)
	}
	return s.doMerge(ctx, state, inputs), nil
}

// Stream mirrors Invoke; StringTransform is a single-shot transform.
func (s *StringTransformComponent) Stream(ctx context.Context, db *gorm.DB, inputs map[string]any) (<-chan map[string]any, error) {
	out, err := s.Invoke(ctx, db, inputs)
	if err != nil {
		return nil, err
	}
	ch := make(chan map[string]any, 1)
	ch <- out
	close(ch)
	return ch, nil
}

// Inputs returns the parameter surface. The shape depends on the
// configured method.
func (s *StringTransformComponent) Inputs() map[string]string {
	if s.param.Method == "split" {
		return map[string]string{
			"line": "Optional direct string to split; if absent, the component reads state[split_ref].",
		}
	}
	// merge: placeholders derived from the script
	names := extractPlaceholders(s.param.Script)
	out := make(map[string]string, len(names))
	for _, n := range names {
		out[n] = "Value to substitute for {{" + n + "}} (drawn from inputs or state)."
	}
	return out
}

func (s *StringTransformComponent) GetInputForm() map[string]any {
	if s.param.Method == "split" {
		return map[string]any{
			"line": map[string]any{
				"name": "String",
				"type": "line",
			},
		}
	}
	out := make(map[string]any)
	for k, o := range getInputElementsFromText(s.param.Script) {
		name, _ := o["name"].(string)
		if name == "" {
			name = k
		}
		out[k] = map[string]any{
			"name": name,
			"type": "line",
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func getInputElementsFromText(txt string) map[string]map[string]any {
	res := make(map[string]map[string]any)
	for _, match := range runtime.VarRefPattern.FindAllStringSubmatch(txt, -1) {
		if len(match) < 2 {
			continue
		}
		exp := match[1]
		if _, ok := res[exp]; ok {
			continue
		}
		cpnID, varName := "", exp
		if at := strings.Index(exp, "@"); at > 0 {
			cpnID = exp[:at]
			varName = exp[at+1:]
		}
		name := exp
		if cpnID != "" {
			name = cpnID + "@" + varName
		}
		res[exp] = map[string]any{
			"name":       name,
			"value":      nil,
			"_retrieval": nil,
			"_cpn_id":    cpnID,
		}
	}
	return res
}

// Outputs returns the transformed payload.
func (s *StringTransformComponent) Outputs() map[string]string {
	return map[string]string{
		"result": "Split: a []string of kept tokens. Merge: a single string with placeholders resolved.",
	}
}

// doSplit runs the split method: build a regex of the literal delimiters,
// collect the substrings between delimiter matches, and return them as a
// slice of tokens.
func (s *StringTransformComponent) doSplit(_ context.Context, state *runtime.CanvasState, inputs map[string]any) (map[string]any, error) {
	var varValue string
	if line, ok := inputs["line"].(string); ok && line != "" {
		varValue = line
	} else if s.param.SplitRef != "" {
		v, err := state.GetVar(s.param.SplitRef)
		if err != nil {
			return nil, fmt.Errorf("StringTransform: split_ref %q: %w", s.param.SplitRef, err)
		}
		if v == nil {
			varValue = ""
		} else if s, ok := v.(string); ok {
			varValue = s
		} else {
			return nil, fmt.Errorf("StringTransform: split input is not a string: %T", v)
		}
	}

	// Build the regex: |.join([regexp.QuoteMeta(d) for d in delimiters])
	parts := make([]string, 0, len(s.param.Delimiters))
	for _, d := range s.param.Delimiters {
		parts = append(parts, regexp.QuoteMeta(d))
	}
	pattern := "(?s)(" + strings.Join(parts, "|") + ")"
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("StringTransform: bad delimiter pattern: %w", err)
	}
	matches := re.FindAllStringIndex(varValue, -1)

	// Walk the input string, collecting the content between delimiter
	// matches (equivalent to splitting with a capture group and dropping
	// the delimiter tokens). When there are no matches, the whole input
	// is a single content token. The result is []any, like other canvas
	// lists, so ListOperations and the VariableAssigner list operators
	// accept it.
	kept := make([]any, 0, len(matches)+1)
	prevEnd := 0
	for _, m := range matches {
		kept = append(kept, varValue[prevEnd:m[0]])
		prevEnd = m[1]
	}
	kept = append(kept, varValue[prevEnd:])
	return map[string]any{"result": kept}, nil
}

// doMerge runs the merge method: collect {{name}} placeholders, resolve
// each from inputs (preferred) or canvas state, substitute, and emit
// the resolved script.
func (s *StringTransformComponent) doMerge(_ context.Context, state *runtime.CanvasState, inputs map[string]any) map[string]any {
	script := s.param.Script

	// The declared inputs come from the authored script, which is also what
	// Inputs() reports. Resolving that set — rather than whatever survives the
	// runtime-ref pass — keeps a value injected below from being mistaken for an
	// authored placeholder.
	names := extractPlaceholders(script)

	// First pass: state-level template resolution for any runtime ref
	// syntax the canvas supports, including single-brace legacy refs and
	// iteration aliases like {item}/{index}. Resolve arrays before the
	// generic template renderer can stringify them.
	//
	// inserted marks the bytes this pass injected, so the placeholder pass can
	// treat them as data and leave them alone.
	var inserted []bool
	if !runtime.ContainsJinjaSyntax(script) {
		script, inserted = s.resolveRuntimeRefs(script, state)
	} else if resolved, err := runtime.ResolveTemplateAuto(script, state); err == nil {
		script = resolved
	}

	// Second pass: {{name}} placeholders → values from inputs, then state.
	if len(names) == 0 {
		return map[string]any{"result": script}
	}
	// Resolve every name up front, then substitute in a single pass over the
	// current script. Substituting name by name would rescan what an earlier
	// iteration inserted: with x = "{{ y }}" and y = "bar", "{{x}} and {{y}}"
	// would come out as "bar and bar" instead of "{{ y }} and bar".
	replacements := make(map[string]string, len(names))
	for _, n := range names {
		var value any
		if v, ok := inputs[n]; ok {
			value = v
		} else if v, err := state.GetVar(n); err == nil && v != nil {
			value = v
		} else {
			value = ""
		}
		replacements[n] = s.formatMergeValue(value)
	}
	// placeholderPattern admits optional whitespace inside the braces, so the
	// substitution honours every spelling it accepts ("{{x}}", "{{ x }}") rather
	// than only the canonical one.
	//
	// Matches touching a byte injected by the first pass are left verbatim: a
	// value is data, so "{item} {{y}}" with item = "{{ y }}" yields
	// "{{ y }} bar" rather than "bar bar". Writing the replacement through a
	// builder (instead of ReplaceAllString) also keeps a value's own "$1"
	// literal, since it is data rather than a replacement template.
	var out strings.Builder
	prev := 0
	for _, loc := range placeholderPattern.FindAllStringSubmatchIndex(script, -1) {
		if overlapsInserted(inserted, loc[0], loc[1]) {
			continue
		}
		out.WriteString(script[prev:loc[0]])
		out.WriteString(replacements[script[loc[2]:loc[3]]])
		prev = loc[1]
	}
	out.WriteString(script[prev:])
	return map[string]any{"result": out.String()}
}

// resolveRuntimeRefs replaces the runtime refs in script with their values from
// state. The returned mask marks the bytes that came from a value. A lookup
// error (an invalid ref) leaves the whole script as written, with a nil mask.
func (s *StringTransformComponent) resolveRuntimeRefs(script string, state *runtime.CanvasState) (string, []bool) {
	var merged strings.Builder
	var mask []bool
	prev := 0
	for _, loc := range runtime.VarRefPattern.FindAllStringSubmatchIndex(script, -1) {
		ref := script[loc[2]:loc[3]]
		value, err := state.GetVar(ref)
		if err != nil {
			return script, nil
		}
		if value == nil {
			// An unset {item} or {index} (no iteration running) is plain
			// text and stays as written.
			if ref == "item" || ref == "index" {
				continue
			}
			// A ref with no value renders as "" and does not stop the
			// other refs from resolving.
			value = ""
		}
		literal := script[prev:loc[0]]
		merged.WriteString(literal)
		mask = append(mask, make([]bool, len(literal))...)
		replacement := s.formatMergeValue(value)
		merged.WriteString(replacement)
		mask = append(mask, make([]bool, len(replacement))...)
		for i := len(mask) - len(replacement); i < len(mask); i++ {
			mask[i] = true
		}
		prev = loc[1]
	}
	tail := script[prev:]
	merged.WriteString(tail)
	mask = append(mask, make([]bool, len(tail))...)
	return merged.String(), mask
}

// formatMergeValue renders a value for the merged script. A list is joined with
// the first delimiter.
func (s *StringTransformComponent) formatMergeValue(value any) string {
	v := reflect.ValueOf(value)
	if v.Kind() == reflect.Slice || v.Kind() == reflect.Array {
		parts := make([]string, v.Len())
		for i := range parts {
			parts[i] = fmt.Sprintf("%v", v.Index(i).Interface())
		}
		return strings.Join(parts, s.param.Delimiters[0])
	}
	return fmt.Sprintf("%v", value)
}

// overlapsInserted reports whether [start,end) touches a byte that an earlier
// pass injected. Such spans are data and must not be re-substituted.
func overlapsInserted(mask []bool, start, end int) bool {
	if len(mask) == 0 {
		return false
	}
	for i := start; i < end && i < len(mask); i++ {
		if mask[i] {
			return true
		}
	}
	return false
}

// extractPlaceholders returns the unique placeholder names appearing
// in s, in first-occurrence order.
func extractPlaceholders(s string) []string {
	if s == "" {
		return nil
	}
	matches := placeholderPattern.FindAllStringSubmatch(s, -1)
	if len(matches) == 0 {
		return nil
	}
	names := make([]string, 0, len(matches))
	for _, m := range matches {
		if len(m) >= 2 {
			names = append(names, m[1])
		}
	}
	return common.Deduplicate(names)
}

func init() {
	Register(componentNameStringTransform, NewStringTransformComponent)
}
