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

package infinity

import (
	"slices"
	"testing"
)

func TestMemoryOptionalColumnCompat(t *testing.T) {
	type columnInfo = struct {
		Type    string
		Default interface{}
	}
	oldColumns := map[string]columnInfo{
		"id":               {Type: "varchar", Default: ""},
		"content":          {Type: "varchar", Default: ""},
		"message_id":       {Type: "bigint", Default: 0},
		"message_type_kwd": {Type: "varchar", Default: ""},
		"memory_id":        {Type: "varchar", Default: ""},
		"status_int":       {Type: "integer", Default: 1},
		"valid_at":         {Type: "varchar", Default: ""},
		"forget_at":        {Type: "varchar", Default: ""},
		"consolidated_at":  {Type: "varchar", Default: ""},
	}
	if memoryNeedsOptionalColumnCompat([]string{"id", "content"}, map[string]interface{}{"memory_id": []string{"mem-1"}}) {
		t.Fatal("ordinary memory query must not trigger optional-column compat")
	}
	if !memoryNeedsOptionalColumnCompat([]string{"id", "origin_kwd"}, nil) ||
		!memoryNeedsOptionalColumnCompat([]string{"id", "raw_input_json"}, nil) ||
		!memoryNeedsOptionalColumnCompat([]string{"id", "content"}, map[string]interface{}{"host": []string{"codex"}}) {
		t.Fatal("optional projection or host source filter did not trigger compat")
	}

	projection := []string{"id", "origin_kwd", "host_kwd", "raw_input_json", "content", "other_column", "score()", "row_id()"}
	got := pruneMemoryOptionalProjection(projection, oldColumns)
	if !slices.Equal(got, []string{"id", "content", "other_column", "score()", "row_id()"}) {
		t.Fatalf("pruned projection = %v", got)
	}

	hostFilter := map[string]interface{}{"host": []string{"codex"}}
	if !memoryHostFilterUnmatchable(hostFilter, oldColumns) {
		t.Fatal("host filter on an old table without host_kwd must match nothing, not every row")
	}
	withHost := map[string]columnInfo{}
	for name, info := range oldColumns {
		withHost[name] = info
	}
	withHost["host_kwd"] = columnInfo{Type: "varchar", Default: ""}
	if memoryHostFilterUnmatchable(hostFilter, withHost) {
		t.Fatal("host filter must remain active when host_kwd exists")
	}
	if memoryHostFilterUnmatchable(map[string]interface{}{"memory_id": []string{"mem-1"}}, oldColumns) {
		t.Fatal("non-host filters must not be treated as unmatchable")
	}
}
