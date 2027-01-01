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

package types

import (
	"encoding/json"
	"sort"
	"strings"
)

// CanonicalCompilationKind returns the persisted knowledge compilation kind.
func CanonicalCompilationKind(kind string) string {
	kind = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(kind), "-", "_"))
	switch kind {
	case "knowledge_graph", "knowledgegraph", "structure", "hypergraph", "list", "set":
		return "graph"
	case "mindmap":
		return "mind_map"
	case "pageindex":
		return "page_index"
	case "wiki_page", "wiki_section", "wiki_entity", "wiki_relation", "wiki_contribution_state", "wiki_map_active", "wiki_map_extract":
		return "wiki"
	}
	return kind
}

func compilationString(value any) string {
	switch value := value.(type) {
	case string:
		return strings.TrimSpace(value)
	case []string:
		if len(value) > 0 {
			return strings.TrimSpace(value[0])
		}
	case []any:
		if len(value) > 0 {
			return compilationString(value[0])
		}
	}
	return ""
}

func isCompilationKind(kind string) bool {
	switch kind {
	case "graph", "mind_map", "page_index", "tree", "timeline", "wiki", "memory_facts", "memory_notes":
		return true
	}
	return false
}

// CompilationKind reads the canonical field before the stored template kind.
func CompilationKind(row map[string]any) string {
	kind := compilationString(row["compile_kwd"])
	template := compilationString(row["compilation_template_kind_kwd"])
	if isCompilationKind(kind) && template == "" {
		return kind
	}
	if template != "" {
		return CanonicalCompilationKind(template)
	}
	return CanonicalCompilationKind(kind)
}

func CompilationRowType(row map[string]any) string {
	kind := compilationString(row["compile_kwd"])
	if kind == "wiki" {
		return compilationString(row["type_kwd"])
	}
	if strings.HasPrefix(kind, "wiki_") {
		return kind
	}
	return compilationString(row["type_kwd"])
}

// IsWikiStagingRow reports whether a row belongs in the document's Wiki snapshot.
func IsWikiStagingRow(row map[string]any) bool {
	kind := CompilationRowType(row)
	return kind == "wiki_page" || kind == "wiki_section"
}

// compilationRowTypes are the type_kwd values a compiled row can carry while its
// compile_kwd is empty - the older shape of the same rows. Reading compile_kwd
// alone would classify such a row as a plain chunk and let a document replay
// delete it.
var compilationRowTypes = map[string]struct{}{
	"wiki_page":               {},
	"wiki_section":            {},
	"wiki_entity":             {},
	"wiki_relation":           {},
	"wiki_contribution_state": {},
	"wiki_map_active":         {},
	"wiki_map_extract":        {},
	"entity":                  {},
	"relation":                {},
	"kg_build_meta":           {},
}

// IsCompilationRow reports whether a row on the document axis belongs to the
// knowledge compilation pass rather than to the chunk set.
//
// A document replay rebuilds the chunks and clears what the engine holds for the
// document. The compiled products (wiki pages, sections, tree and mindmap nodes)
// carry the same doc_id but are not in the chunk history, so clearing by doc_id
// would delete them without restoring them. They are recognized here in all three
// shapes the rows have been written in: compile_kwd set, a role carried in
// compile_kwd, or only type_kwd set.
func IsCompilationRow(row map[string]any) bool {
	if compilationString(row["compile_kwd"]) != "" {
		return true
	}
	if CompilationRowType(row) != "" {
		return true
	}
	_, isType := compilationRowTypes[compilationString(row["type_kwd"])]
	return isType
}

// RowCreatedAtMillis reads the moment a compiled row appeared, from the stamp the
// writer left on it.
//
// The compile pass stamps every merged row with create_timestamp_flt in seconds;
// a rebuild re-stamps the body it rewrote, so the value says when the row was last
// written rather than when it was first created. That is what a restore needs: a
// row stamped after the anchor is a product of a version the restore is undoing,
// whether it was created then or rewritten then.
//
// A millisecond stamp is accepted as well (a magnitude test tells the two apart),
// because another producer may write it that way and the caller only needs the
// unit to be right. A row with no stamp is not dated: callers must treat that as
// "cannot be placed" rather than as "created at zero".
func RowCreatedAtMillis(row map[string]any) (int64, bool) {
	raw, ok := row["create_timestamp_flt"]
	if !ok {
		return 0, false
	}
	var stamp float64
	switch value := raw.(type) {
	case float64:
		stamp = value
	case float32:
		stamp = float64(value)
	case int:
		stamp = float64(value)
	case int64:
		stamp = float64(value)
	case int32:
		stamp = float64(value)
	case json.Number:
		parsed, err := value.Float64()
		if err != nil {
			return 0, false
		}
		stamp = parsed
	default:
		return 0, false
	}
	if stamp <= 0 {
		return 0, false
	}
	if stamp > 1e11 {
		// Already milliseconds (1e11 seconds is the year 5138).
		return int64(stamp), true
	}
	return int64(stamp * 1000), true
}

func WikiPageCategory(row map[string]any) string {
	if compilationString(row["compile_kwd"]) == "wiki" {
		if category := compilationString(row["entity_type_kwd"]); category != "" {
			return category
		}
	}
	return compilationString(row["page_type_kwd"])
}

// WikiPageContent prefers content_with_weight and falls back to md_with_weight.
func WikiPageContent(row map[string]any) string {
	for _, field := range []string{"content_with_weight", "md_with_weight"} {
		if values := compilationValues(row[field]); len(values) > 0 && values[0] != "" {
			return values[0]
		}
	}
	return ""
}

func IsNavigationRow(row map[string]any) bool {
	role := compilationString(row["type_kwd"])
	return role == "nav_doc" || role == "nav_cluster" || compilationString(row["compile_kwd"]) == "dataset_nav"
}

// IsRetiredPageIndexRow identifies the TOC chunk written by Python PageIndex.
func IsRetiredPageIndexRow(row map[string]any) bool {
	return compilationString(row["toc_kwd"]) == "toc"
}

func compilationValues(value any) []string {
	switch value := value.(type) {
	case string:
		return []string{value}
	case []string:
		return value
	case []any:
		var out []string
		for _, v := range value {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// CompilationFilter builds predicates for mixed stored generations in one query.
// Each old-field branch is guarded so it cannot override a canonical value.
// Fields are visited in sorted order: every rewritten field appends an "or"
// group, and an unordered walk would emit the same logical filter with a
// different clause order on each call.
func CompilationFilter(filter map[string]any) map[string]any {
	out := make(map[string]any, len(filter))
	var clauses []map[string]any
	fields := make([]string, 0, len(filter))
	for field := range filter {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	for _, field := range fields {
		value := filter[field]
		var alternatives []map[string]any
		switch field {
		case "compilation_template_kind_kwd":
			for _, kind := range compilationValues(value) {
				alternatives = append(alternatives, compilationKindFilter(kind))
			}
			if len(alternatives) == 0 {
				out[field] = value
			}
		case "compile_kwd":
			changed := false
			for _, kind := range compilationValues(value) {
				switch {
				case kind == "dataset_nav":
					changed = true
					alternatives = append(alternatives, map[string]any{"type_kwd": []string{"nav_doc", "nav_cluster"}})
				case strings.HasPrefix(kind, "wiki_") && CanonicalCompilationKind(kind) == "wiki":
					changed = true
					alternatives = append(alternatives, wikiRoleFilter(kind))
				case isCompilationKind(CanonicalCompilationKind(kind)):
					changed = true
					alternatives = append(alternatives, compilationKindFilter(kind))
				default:
					alternatives = append(alternatives, map[string]any{field: kind})
				}
			}
			if !changed {
				alternatives = nil
				out[field] = value
			}
		case "type_kwd":
			changed := false
			for _, role := range compilationValues(value) {
				if strings.HasPrefix(role, "wiki_") && CanonicalCompilationKind(role) == "wiki" {
					changed = true
					alternatives = append(alternatives, wikiRoleFilter(role))
				} else {
					alternatives = append(alternatives, map[string]any{field: role})
				}
			}
			if !changed {
				alternatives = nil
				out[field] = value
			}
		case "entity_type_kwd":
			out[field] = value
			for _, entityType := range compilationValues(value) {
				if entityType == "mind_map" || entityType == "mindmap" {
					entityTypes := append([]string(nil), compilationValues(value)...)
					entityTypes = append(entityTypes, "mind_map", "mindmap")
					out[field] = entityTypes
					break
				}
			}
		case "page_type_kwd":
			alternatives = append(alternatives,
				map[string]any{"compile_kwd": "wiki", "entity_type_kwd": value},
				map[string]any{"page_type_kwd": value, "must_not": map[string]any{"compile_kwd": "wiki", "exists": "entity_type_kwd"}})
		case "and", "or":
			var children []map[string]any
			for _, child := range FilterClauses(value) {
				children = append(children, CompilationFilter(child))
			}
			out[field] = children
		default:
			out[field] = value
		}
		if len(alternatives) > 0 {
			clauses = append(clauses, map[string]any{"or": alternatives})
		}
	}
	if len(clauses) > 0 {
		if len(out) > 0 {
			clauses = append(clauses, out)
		}
		return map[string]any{"and": clauses}
	}
	return out
}

func wikiRoleFilter(role string) map[string]any {
	return map[string]any{"or": []map[string]any{
		{"compile_kwd": "wiki", "type_kwd": role},
		{"compile_kwd": role},
	}}
}

func compilationKindFilter(kind string) map[string]any {
	canonical := CanonicalCompilationKind(kind)
	aliases := []string{canonical}
	switch canonical {
	case "graph":
		aliases = []string{"graph", "knowledge_graph", "knowledgegraph", "structure"}
	case "mind_map":
		aliases = []string{"mind_map", "mindmap"}
	case "page_index":
		aliases = []string{"page_index", "pageindex"}
	}
	oldKeywords := append([]string(nil), aliases...)
	if canonical == "graph" {
		oldKeywords = append(oldKeywords, "hypergraph", "list", "set")
	}
	if canonical == "wiki" {
		oldKeywords = append(oldKeywords, "wiki_page", "wiki_section", "wiki_entity", "wiki_relation", "wiki_contribution_state", "wiki_map_active", "wiki_map_extract")
	}
	missingTemplateKind := []map[string]any{
		{"must_not": map[string]any{"exists": "compilation_template_kind_kwd"}},
		{"compilation_template_kind_kwd": []string{""}},
	}
	return map[string]any{"or": []map[string]any{
		{"compile_kwd": canonical, "or": missingTemplateKind},
		{"compilation_template_kind_kwd": aliases},
		{"compile_kwd": oldKeywords, "or": missingTemplateKind},
	}}
}

// LoneExistsField returns the field named by a condition that is exactly
// {"exists": field}. A negation of that shape has an exact mirror predicate
// (`column IS NULL`), so engines render it directly instead of building the
// positive condition and wrapping it.
func LoneExistsField(condition map[string]any) (string, bool) {
	if len(condition) != 1 {
		return "", false
	}
	field, ok := condition["exists"].(string)
	if !ok || field == "" {
		return "", false
	}
	return field, true
}

// FilterExclusions returns the conditions carried by a must_not value.
//
// Both shapes are accepted: one condition map, which is negated as a whole (the
// historical reading), and a list of condition maps, each negated on its own.
// The list form exists because "not a and not b" is not "not (a and b)": a
// caller that has two independent exclusions must not merge them into one map,
// or a row satisfying only one of them slips through.
func FilterExclusions(value any) []map[string]any {
	switch value := value.(type) {
	case map[string]any:
		return []map[string]any{value}
	case []map[string]any:
		return value
	case []any:
		var out []map[string]any
		for _, child := range value {
			if child, ok := child.(map[string]any); ok {
				out = append(out, child)
			}
		}
		return out
	}
	return nil
}

func FilterClauses(value any) []map[string]any {
	switch value := value.(type) {
	case []map[string]any:
		return value
	case []any:
		var out []map[string]any
		for _, child := range value {
			if child, ok := child.(map[string]any); ok {
				out = append(out, child)
			}
		}
		return out
	}
	return nil
}
