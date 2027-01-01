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

package service

import (
	"encoding/json"
	"testing"
)

func TestFlattenMetadataRecordsPreservesLargeNumbers(t *testing.T) {
	records := []map[string]interface{}{{
		"id": "doc-1",
		"meta_fields": map[string]interface{}{
			"knowledgeId": json.Number("2032273011357839367"),
			"sourceTime":  json.Number("4102415999000"),
			"tags":        []interface{}{"a", json.Number("946656000000")},
		},
	}}
	meta, docIDs, seen := flattenMetadataRecords(records)
	if _, ok := seen["doc-1"]; len(docIDs) != 1 || docIDs[0] != "doc-1" || !ok {
		t.Fatalf("doc IDs = %v seen=%v", docIDs, seen)
	}
	if got := meta["knowledgeId"]["2032273011357839367"]; len(got) != 1 || got[0] != "doc-1" {
		t.Fatalf("knowledgeId bucket = %v, want doc-1", meta["knowledgeId"])
	}
	if got := meta["sourceTime"]["4102415999000"]; len(got) != 1 || got[0] != "doc-1" {
		t.Fatalf("sourceTime bucket = %v, want doc-1", meta["sourceTime"])
	}
	if got := meta["tags"]["946656000000"]; len(got) != 1 || got[0] != "doc-1" {
		t.Fatalf("tags bucket = %v, want json.Number value flattened exactly", meta["tags"])
	}
}

func TestExtractMetaFieldsPreservesLargeNumbers(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value interface{}
	}{
		{"string", `{"knowledgeId":2032273011357839367,"sourceTime":4102415999000}`},
		{"bytes", []byte(`{"knowledgeId":2032273011357839367,"sourceTime":4102415999000}`)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			fields, err := ExtractMetaFields(map[string]interface{}{"meta_fields": tt.value})
			if err != nil {
				t.Fatalf("ExtractMetaFields: %v", err)
			}
			if fields["knowledgeId"] != json.Number("2032273011357839367") {
				t.Fatalf("knowledgeId = %#v (%T), want json.Number exact", fields["knowledgeId"], fields["knowledgeId"])
			}
			if fields["sourceTime"] != json.Number("4102415999000") {
				t.Fatalf("sourceTime = %#v (%T), want json.Number exact", fields["sourceTime"], fields["sourceTime"])
			}
		})
	}
}

func TestApplySingleConditionPreservesLargeJsonNumber(t *testing.T) {
	metaData := map[string]interface{}{
		"knowledgeId": map[string]interface{}{
			"2032273011357839367": []string{"doc-1"},
			"2032273011357839368": []string{"doc-2"},
		},
	}
	got := applySingleCondition(metaData, MetaFilterCondition{
		Key:   "knowledgeId",
		Op:    "=",
		Value: json.Number("2032273011357839367"),
	})
	if len(got) != 1 || got[0] != "doc-1" {
		t.Fatalf("applySingleCondition = %v, want [doc-1]", got)
	}

	mc := convertToMetaCondition(MetaFilterCondition{
		Key:   "knowledgeId",
		Op:    "in",
		Value: []interface{}{json.Number("2032273011357839367")},
	})
	values, ok := mc.Value.([]interface{})
	if !ok || len(values) != 1 || values[0] != json.Number("2032273011357839367") {
		t.Fatalf("convertToMetaCondition value = %#v, want the numeric member preserved", mc.Value)
	}
}

func TestFlattenMetadataRecordsCanonicalizesNumericKeys(t *testing.T) {
	records := []map[string]interface{}{{
		"id": "doc-1",
		"meta_fields": map[string]interface{}{
			"n": json.Number("1.0"),
		},
	}}
	meta, _, _ := flattenMetadataRecords(records)
	if got := meta["n"]["1"]; len(got) != 1 || got[0] != "doc-1" {
		t.Fatalf("flattened bucket = %v, want canonical key 1 for numeric 1.0", meta["n"])
	}
}

func TestApplySingleConditionNumericSpellings(t *testing.T) {
	metaData := map[string]interface{}{
		"n": map[string]interface{}{
			"1":   []string{"doc-num"},
			"1.0": []string{"doc-str"},
		},
	}
	got := applySingleCondition(metaData, MetaFilterCondition{Key: "n", Op: "=", Value: json.Number("1.0")})
	if len(got) != 1 || got[0] != "doc-num" {
		t.Fatalf("numeric filter 1.0 matched %v, want canonical numeric bucket only", got)
	}
	got = applySingleCondition(metaData, MetaFilterCondition{Key: "n", Op: "=", Value: "1.0"})
	if len(got) != 1 || got[0] != "doc-str" {
		t.Fatalf("string filter 1.0 matched %v, want string bucket only", got)
	}
}
