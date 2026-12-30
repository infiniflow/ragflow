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

package entity

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestChunkExtraRoundTrip(t *testing.T) {
	const raw = `{"handle":18446744073709551615}`
	const quoted = `"{\"handle\":18446744073709551615}"`
	checkpoint, err := json.Marshal(quoted)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{
		raw, []byte(raw), quoted, json.RawMessage(raw), json.RawMessage(quoted), json.RawMessage(checkpoint),
		map[string]any{"handle": ^uint64(0)}, JSONMap{"handle": ^uint64(0)},
	} {
		row := map[string]any{"extra": value}
		if err := NormalizeChunkExtra(row); err != nil {
			t.Fatalf("%T: %v", value, err)
		}
		got, err := EncodeChunkExtra(row["extra"])
		if err != nil || got != raw {
			t.Fatalf("%T: encoded %q, want %q, err %v", value, got, raw, err)
		}
	}
}

func TestNormalizeChunkExtra(t *testing.T) {
	for _, value := range []any{nil, "", "null", `""`, `"null"`, json.RawMessage("null")} {
		row := map[string]any{"extra": value}
		if err := NormalizeChunkExtra(row); err != nil {
			t.Fatal(err)
		}
		if _, exists := row["extra"]; exists {
			t.Errorf("empty extra %q retained as %#v", value, row)
		}
	}
	extra, err := DecodeChunkExtra("free-form note")
	if err != nil || extra["raw"] != "free-form note" {
		t.Fatalf("opaque data lost: %#v, %v", extra, err)
	}
}

func TestInvalidChunkExtraIsNotOverwritten(t *testing.T) {
	for _, bad := range []any{`{"source":`, `[]`, `{"ok":1} trailing`, json.RawMessage("[]"), []any{"not an object"}} {
		row := map[string]any{"extra": bad}
		if err := NormalizeChunkExtra(row); err == nil || !reflect.DeepEqual(row["extra"], bad) {
			t.Fatalf("normalized extra=%#v err=%v", row["extra"], err)
		}
	}
}

func TestEncodeChunkExtraRequiresObject(t *testing.T) {
	for _, value := range []any{nil, map[string]any(nil), JSONMap(nil)} {
		if got, err := EncodeChunkExtra(value); err != nil || got != "{}" {
			t.Errorf("clear with %T = %q, %v", value, got, err)
		}
	}
	for _, value := range []any{"{}", []byte("{}"), []any{}, map[string]any{"bad": make(chan int)}} {
		if _, err := EncodeChunkExtra(value); err == nil {
			t.Errorf("accepted %T as chunk metadata", value)
		}
	}
}
