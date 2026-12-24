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
	"encoding/binary"
	"encoding/json"
	"testing"
)

func lengthPrefixedJSONRecords(records ...string) []byte {
	buf := make([]byte, 0)
	for _, record := range records {
		prefix := make([]byte, 4)
		binary.LittleEndian.PutUint32(prefix, uint32(len(record)))
		buf = append(buf, prefix...)
		buf = append(buf, record...)
	}
	return buf
}

func TestParseLengthPrefixedJSONPreservesLargeNumbers(t *testing.T) {
	data := lengthPrefixedJSONRecords(`{"knowledgeId":2032273011357839367,"sourceTime":4102415999000}`)
	parsed := parseLengthPrefixedJSON(data)
	if len(parsed) != 1 {
		t.Fatalf("parsed records = %d, want 1", len(parsed))
	}
	if got := parsed[0]["knowledgeId"]; got != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want json.Number exact", got, got)
	}
	if got := parsed[0]["sourceTime"]; got != json.Number("4102415999000") {
		t.Fatalf("sourceTime = %#v (%T), want json.Number exact", got, got)
	}
}

func TestRealignMetaFieldsColumnPreservesLargeNumbers(t *testing.T) {
	data := lengthPrefixedJSONRecords(
		`{"knowledgeId":2032273011357839367}`,
		`{"knowledgeId":946656000000}`,
	)
	chunks := []map[string]interface{}{
		{"id": "doc-1", "meta_fields": data},
		{"id": "doc-2"},
	}
	realignMetaFieldsColumn(chunks)
	first := chunks[0]["meta_fields"].(map[string]interface{})
	second := chunks[1]["meta_fields"].(map[string]interface{})
	if first["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("first knowledgeId = %#v, want exact json.Number", first["knowledgeId"])
	}
	if second["knowledgeId"] != json.Number("946656000000") {
		t.Fatalf("second knowledgeId = %#v, want exact json.Number", second["knowledgeId"])
	}
}
