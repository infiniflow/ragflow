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

package opengauss

import (
	"encoding/json"
	"testing"
)

func TestDecodeMetadataRowPreservesLargeNumbers(t *testing.T) {
	decoded := new(Engine).decodeLogicalRow(map[string]interface{}{
		"id":          "doc-1",
		"kb_id":       "kb-1",
		"meta_fields": `{"knowledgeId":2032273011357839367,"sourceTime":4102415999000}`,
	}, "metadata", "")
	meta, ok := decoded["meta_fields"].(map[string]interface{})
	if !ok {
		t.Fatalf("meta_fields = %#v, want map", decoded["meta_fields"])
	}
	if meta["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want json.Number exact", meta["knowledgeId"], meta["knowledgeId"])
	}
	if meta["sourceTime"] != json.Number("4102415999000") {
		t.Fatalf("sourceTime = %#v (%T), want json.Number exact", meta["sourceTime"], meta["sourceTime"])
	}
}
