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

// Package pgcommon shares query planning for openGauss and Vastbase.
package pgcommon

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"ragflow/internal/engine/types"
	"ragflow/internal/utility"
)

// SearchFilter matches graph rows written with either discriminator. Restrict
// this expansion to reads: updates and deletes must keep their exact filters.
func SearchFilter[C any](condition map[string]any, kind string, columns map[string]C,
	build func(map[string]any, string, map[string]C) (string, []any, error),
) (string, []any, error) {
	if _, ok := columns["type_kwd"]; kind != "chunk" || !ok || condition["knowledge_graph_kwd"] == nil {
		return build(condition, kind, columns)
	}
	roles := utility.ConvertToStringSlice(condition["knowledge_graph_kwd"])
	if len(roles) == 0 || slices.Contains(roles, "") {
		return build(condition, kind, columns)
	}
	scope := maps.Clone(condition)
	delete(scope, "knowledge_graph_kwd")
	predicate, args, err := build(scope, kind, columns)
	if err != nil {
		return "", nil, err
	}
	params := make([]string, len(roles))
	for i, role := range roles {
		args = append(args, role)
		params[i] = fmt.Sprintf("$%d", len(args))
	}
	// Both graph discriminators hold a single role, not a list of keywords.
	terms := strings.Join(params, ", ")
	return predicate + ` AND ("type_kwd" IN (` + terms + `) OR "knowledge_graph_kwd" IN (` + terms + `))`, args, nil
}

// GraphText limits a graph query to searchable fields of this table. Dynamic
// columns such as name_kwd may exist for just one tenant in a shared request.
// A nil result means none of the requested text fields can match.
func GraphText[C any](text *types.MatchTextExpr, columns map[string]C, indexedOnly []string) *types.MatchTextExpr {
	if text == nil || len(text.Fields) == 0 {
		return text
	}
	out := *text
	out.Fields = make([]string, 0, len(text.Fields))
	for _, spec := range text.Fields {
		field, _, _ := strings.Cut(spec, "^")
		if _, ok := columns[field]; !ok || (indexedOnly != nil && !slices.Contains(indexedOnly, field)) {
			continue
		}
		out.Fields = append(out.Fields, spec)
	}
	if len(out.Fields) == 0 {
		return nil
	}
	return &out
}
