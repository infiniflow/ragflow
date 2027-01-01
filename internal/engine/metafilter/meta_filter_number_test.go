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

package metafilter

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuildMetaFilterQueryPreservesLargeJsonNumbers(t *testing.T) {
	q, err := BuildMetaFilterQuery(
		[]map[string]interface{}{{"key": "knowledgeId", "op": "=", "value": json.Number("2032273011357839367")}},
		"and",
		[]string{"kb-1"},
	)
	if err != nil {
		t.Fatalf("BuildMetaFilterQuery: %v", err)
	}
	encoded, err := json.Marshal(q)
	if err != nil {
		t.Fatalf("marshal query: %v", err)
	}
	if !strings.Contains(string(encoded), `"meta_fields.knowledgeId":2032273011357839367`) {
		t.Fatalf("query = %s, want exact large integer", encoded)
	}
	if strings.Contains(string(encoded), "e+") {
		t.Fatalf("query = %s, must not use scientific notation", encoded)
	}
}

func TestCoerceScalarKeepsJsonNumberExact(t *testing.T) {
	got := coerceScalar(json.Number("2032273011357839367"), nil)
	if got != json.Number("2032273011357839367") {
		t.Fatalf("coerceScalar = %#v (%T), want json.Number exact", got, got)
	}
	rangeVal := coerceRangeValue(json.Number("2032273011357839367"), nil)
	if rangeVal != json.Number("2032273011357839367") {
		t.Fatalf("coerceRangeValue = %#v (%T), want json.Number exact", rangeVal, rangeVal)
	}
}
