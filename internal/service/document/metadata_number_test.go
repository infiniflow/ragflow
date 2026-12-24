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

package document

import (
	"encoding/json"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
)

func TestAggregateMetadataLargeNumbersFromJSONString(t *testing.T) {
	chunks := []map[string]interface{}{
		{"meta_fields": `{"knowledgeId":2032273011357839367,"sourceTime":4102415999000}`},
		{"meta_fields": `{"knowledgeId":2032273011357839367,"sourceTime":946656000000}`},
	}
	summary := aggregateMetadataWithTypes(chunks, map[string]string{
		"knowledgeId": common.MetadataTypeNumber,
	})

	knowledge := summary["knowledgeId"].(map[string]interface{})
	if knowledge["type"] != common.MetadataTypeNumber {
		t.Fatalf("knowledgeId type = %v, want number", knowledge["type"])
	}
	values := knowledge["values"].([][2]interface{})
	if len(values) != 1 || values[0][0] != "2032273011357839367" || values[0][1] != 2 {
		t.Fatalf("knowledgeId values = %#v, want [2032273011357839367, 2]", values)
	}

	source := summary["sourceTime"].(map[string]interface{})
	sourceValues := source["values"].([][2]interface{})
	want := map[string]int{"4102415999000": 1, "946656000000": 1}
	if len(sourceValues) != len(want) {
		t.Fatalf("sourceTime values = %#v, want %v", sourceValues, want)
	}
	for _, pair := range sourceValues {
		key, ok := pair[0].(string)
		if !ok {
			t.Fatalf("sourceTime value key = %#v, want string", pair[0])
		}
		if strings.Contains(key, "e+") {
			t.Fatalf("sourceTime key %q must not use scientific notation", key)
		}
		if want[key] != pair[1] {
			t.Fatalf("sourceTime[%q] = %v, want %d", key, pair[1], want[key])
		}
	}
}

func TestApplyDocumentMetadataUpdatesRetainsJsonNumber(t *testing.T) {
	meta := map[string]interface{}{
		"knowledgeId": json.Number("2032273011357839367"),
		"sourceTime":  json.Number("4102415999000"),
	}
	changed := applyDocumentMetadataUpdates(meta, []MetadataUpdate{{Key: "category", Value: "paper"}})
	if !changed {
		t.Fatal("expected category addition to count as a change")
	}
	if meta["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want exact json.Number", meta["knowledgeId"], meta["knowledgeId"])
	}
	if meta["sourceTime"] != json.Number("4102415999000") {
		t.Fatalf("sourceTime = %#v (%T), want exact json.Number", meta["sourceTime"], meta["sourceTime"])
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"knowledgeId":2032273011357839367`) {
		t.Fatalf("marshaled metadata = %s, want exact large integer", encoded)
	}
	if strings.Contains(string(encoded), "e+") {
		t.Fatalf("marshaled metadata = %s, must not use scientific notation", encoded)
	}
}

func TestNormalizeDocumentMetadataUpdateValueLargeJsonNumber(t *testing.T) {
	if got := normalizeDocumentMetadataUpdateValue(json.Number("2032273011357839367"), "number"); got != int64(2032273011357839367) {
		t.Fatalf("number normalize = %#v (%T), want exact int64", got, got)
	}
	if got := normalizeDocumentMetadataUpdateValue(json.Number("2032273011357839367"), "string"); got != "2032273011357839367" {
		t.Fatalf("string normalize = %#v, want exact digits", got)
	}
}

func TestDocumentMetadataValuesEqualLargeNumbers(t *testing.T) {
	if !documentMetadataValuesEqual(json.Number("2032273011357839367"), int64(2032273011357839367)) {
		t.Fatal("json.Number and equal int64 should compare equal")
	}
	if documentMetadataValuesEqual(json.Number("9007199254740993"), "9007199254740992") {
		t.Fatal("distinct large integers must not compare equal")
	}
}

func TestDedupeDocumentMetadataListKeepsDistinctLargeNumbers(t *testing.T) {
	items := dedupeDocumentMetadataList([]interface{}{
		json.Number("9007199254740992"),
		json.Number("9007199254740993"),
		int64(9007199254740992),
	})
	if len(items) != 2 {
		t.Fatalf("deduped list = %#v, want 2 entries", items)
	}
	if items[0] != json.Number("9007199254740992") || items[1] != json.Number("9007199254740993") {
		t.Fatalf("deduped list = %#v, want distinct large numbers preserved", items)
	}
}

func TestBatchUpdateDocumentMetadatasPreservesLargeMetadataNumber(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 0, 0)

	engine := newMetadataDocEngine(map[string]map[string]interface{}{
		"doc-1": {
			"knowledgeId": json.Number("2032273011357839367"),
			"sourceTime":  json.Number("4102415999000"),
		},
	}, map[string]string{"doc-1": "kb-1"})
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	result, code, err := svc.BatchUpdateDocumentMetadatas(documentTestContext(t.Context()), "kb-1",
		&MetadataSelector{DocumentIDs: []string{"doc-1"}},
		[]MetadataUpdate{{Key: "category", Value: "paper"}},
		nil)
	if err != nil || code != common.CodeSuccess || result.Updated != 1 {
		t.Fatalf("batch update: result=%#v code=%v err=%v", result, code, err)
	}
	stored := engine.records["doc-1"]
	if stored["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want untouched exact json.Number", stored["knowledgeId"], stored["knowledgeId"])
	}
	if stored["sourceTime"] != json.Number("4102415999000") {
		t.Fatalf("sourceTime = %#v (%T), want untouched exact json.Number", stored["sourceTime"], stored["sourceTime"])
	}
	if stored["category"] != "paper" {
		t.Fatalf("category = %#v, want paper", stored["category"])
	}
}

func TestDocumentMetadataValuesEqualNumericSpellings(t *testing.T) {
	for _, pair := range [][2]interface{}{
		{json.Number("1.0"), json.Number("1")},
		{json.Number("1e0"), int64(1)},
		{json.Number("4.102415999e12"), int64(4102415999000)},
		{json.Number("1.50"), 1.5},
	} {
		if !documentMetadataValuesEqual(pair[0], pair[1]) {
			t.Errorf("documentMetadataValuesEqual(%#v, %#v) = false, want true", pair[0], pair[1])
		}
	}
	if documentMetadataValuesEqual("1.0", json.Number("1")) {
		t.Error("string \"1.0\" must not equal numeric 1")
	}
	if documentMetadataValuesEqual(json.Number("9007199254740992"), json.Number("9007199254740993")) {
		t.Error("distinct large integers must not compare equal")
	}
}

func TestDedupeDocumentMetadataListCanonicalNumericKeys(t *testing.T) {
	items := dedupeDocumentMetadataList([]interface{}{
		json.Number("1.0"),
		json.Number("1"),
		json.Number("1e0"),
		"1",
	})
	if len(items) != 2 {
		t.Fatalf("deduped list = %#v, want number 1 plus string \"1\"", items)
	}
	if items[0] != json.Number("1.0") || items[1] != "1" {
		t.Fatalf("deduped list = %#v, want original number literal and string kept apart", items)
	}
}

func TestAggregateMetadataMergesNumericSpellings(t *testing.T) {
	chunks := []map[string]interface{}{
		{"meta_fields": `{"n":1.0}`},
		{"meta_fields": `{"n":1}`},
		{"meta_fields": `{"n":"1.0"}`},
	}
	summary := aggregateMetadataWithTypes(chunks, map[string]string{"n": common.MetadataTypeNumber})
	field := summary["n"].(map[string]interface{})
	values := field["values"].([][2]interface{})
	counts := map[string]int{}
	for _, pair := range values {
		counts[pair[0].(string)] = pair[1].(int)
	}
	if counts["1"] != 2 || counts["1.0"] != 1 || len(counts) != 2 {
		t.Fatalf("summary counts = %v, want {1:2, 1.0:1}", counts)
	}
}
