//
//  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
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

package schema

import (
	"encoding/json"
	"testing"
)

func TestWireMap_PreservesTypedIDOverFields(t *testing.T) {
	d := ChunkDoc{
		ID:     "real-id",
		Text:   "body",
		Fields: map[string]any{"id": "stale-id"},
	}
	m := d.ToMap()
	if got := m["id"]; got != "real-id" {
		t.Fatalf("ToMap id = %v, want %q (typed field must win over Fields)", got, "real-id")
	}
}

func TestMarshalJSON_PreservesTypedIDOverFields(t *testing.T) {
	d := ChunkDoc{
		ID:     "real-id",
		Text:   "body",
		Fields: map[string]any{"id": "stale-id"},
	}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal result: %v", err)
	}
	if got := out["id"]; got != "real-id" {
		t.Fatalf("marshaled id = %v, want %q", got, "real-id")
	}
}

func TestWireMap_AddsDynamicFields(t *testing.T) {
	d := ChunkDoc{
		ID:     "real-id",
		Text:   "body",
		Fields: map[string]any{"custom_key": "v"},
	}
	m := d.ToMap()
	if got := m["custom_key"]; got != "v" {
		t.Fatalf("custom Fields key = %v, want %q (non-typed Fields keys must survive)", got, "v")
	}
	if got := m["id"]; got != "real-id" {
		t.Fatalf("id = %v, want %q", got, "real-id")
	}
}

// R4/R5 corner: empty and nil Fields must not panic and must still emit typed
// fields.
func TestWireMap_EmptyAndNilFields(t *testing.T) {
	d1 := ChunkDoc{ID: "a", Text: "t", Fields: map[string]any{}}
	if got := d1.ToMap()["id"]; got != "a" {
		t.Fatalf("empty Fields id = %v, want a", got)
	}
	d2 := ChunkDoc{ID: "b", Text: "t"}
	if got := d2.ToMap()["id"]; got != "b" {
		t.Fatalf("nil Fields id = %v, want b", got)
	}
}

// R4: ck_type in Fields must still be skipped (unrelated to the precedence fix,
// locked so the change does not resurrect the retired key).
func TestWireMap_SkipsRetiredCKType(t *testing.T) {
	d := ChunkDoc{
		ID:     "a",
		Text:   "t",
		Fields: map[string]any{"ck_type": "text"},
	}
	m := d.ToMap()
	if _, ok := m["ck_type"]; ok {
		t.Fatalf("ck_type leaked: %+v", m)
	}
}

func TestGetChunksBridge_PreservesMutatedID(t *testing.T) {
	legacy := []map[string]any{{"id": "original-id", "text": "body"}}
	out := map[string]any{KeyChunks: legacy}

	typed, ok := GetChunks(out)
	if !ok || len(typed) != 1 {
		t.Fatalf("GetChunks ok=%v len=%d, want ok=true len=1", ok, len(typed))
	}
	typed[0].ID = "reassigned-id"

	maps := ChunkDocsToMaps(typed)
	if got := maps[0]["id"]; got != "reassigned-id" {
		t.Fatalf("bridged id = %v, want %q (mutated typed id must survive the Fields copy)", got, "reassigned-id")
	}
}

func TestChunkExtraCheckpoint(t *testing.T) {
	for _, value := range []any{`{"source_image_id":"img"}`, map[string]any{"source_image_id": "img"}} {
		doc, err := ChunkDocFromMap(map[string]any{"extra": value})
		if err != nil {
			t.Fatal(err)
		}
		extra, ok := doc.ToMap()["extra"].(map[string]any)
		if !ok || extra["source_image_id"] != "img" {
			t.Fatalf("round trip extra = %#v", doc.ToMap()["extra"])
		}
	}
}

func TestChunkExtraRequiresObject(t *testing.T) {
	var doc ChunkDoc
	for _, raw := range []string{`{"extra":[]}`, `{"extra":"{} bad"}`} {
		if err := json.Unmarshal([]byte(raw), &doc); err == nil {
			t.Fatalf("invalid extra accepted: %s", raw)
		}
	}
}

func TestChunkDocDynamicFields(t *testing.T) {
	doc := ChunkDoc{ID: "first", Extra: map[string]any{"k": "v"}}
	doc.SetField("q_2_vec", []float64{1, 2})
	doc.SetField("extra", "stale")
	doc.SetField("id", "stale")
	for i := 0; i < 2; i++ {
		row := doc.ToMap()
		if row["id"] != doc.ID || row["extra"].(map[string]any)["k"] != "v" || row["q_2_vec"].([]float64)[1] != 2 {
			t.Fatalf("wire fields = %#v", row)
		}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		if len(doc.Fields) != 1 {
			t.Fatalf("dynamic fields = %#v", doc.Fields)
		}
		doc.ID = "second"
	}
}
