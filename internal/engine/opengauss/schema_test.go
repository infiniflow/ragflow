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
	"strings"
	"testing"
)

func TestPhysicalTableName(t *testing.T) {
	prefix := "skill_" + strings.Repeat("a", 57)
	if physicalTableName(prefix) != prefix {
		t.Fatal("a 63-byte skill name must retain its physical name")
	}
	left, right := physicalTableName(prefix+"x"), physicalTableName(prefix+"y")
	if left == right || len(left) > 63 || physicalTableName(left) != left {
		t.Fatalf("long skill names mapped to %q and %q", left, right)
	}
}

func TestOversizedIdentifiersFailBeforeDDL(t *testing.T) {
	field := strings.Repeat("a", 64)
	if err := validateIdentifier(field[:63]); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ table, field string }{{field, "id"}, {"documents", field}} {
		_, err := (&Engine{}).InsertChunks(t.Context(), []map[string]any{{tc.field: "x", "id": "x"}}, tc.table, "kb", "")
		if err == nil || !strings.Contains(err.Error(), "63 bytes") {
			t.Fatalf("expected identifier length error, got %v", err)
		}
	}
}

func TestMetadataInputs(t *testing.T) {
	if _, err := validatedMetadataTableName(""); err == nil {
		t.Fatal("accepted empty metadata tenant")
	}
	for _, raw := range []string{"{bad", "null", "[]", "3"} {
		if _, err := encodeMetaFields(raw); err == nil {
			t.Errorf("accepted invalid metadata object %q", raw)
		}
	}
	const raw = ` {"n":90071992547409931234} `
	if got, err := encodeMetaFields(raw); got != raw || err != nil {
		t.Errorf("encodeMetaFields(%q) = %q, %v", raw, got, err)
	}
}
