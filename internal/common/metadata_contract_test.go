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

package common

import (
	"errors"
	"reflect"
	"testing"
)

func contract(t *testing.T, def MetadataFieldDef) MetadataFieldContract {
	t.Helper()
	got, ok := NewMetadataFieldContract(def)
	if !ok {
		t.Fatalf("no contract for %#v", def)
	}
	return got
}

func TestMetadataContractTimePrecision(t *testing.T) {
	cases := []struct {
		precision string
		value     any
		want      any
		err       error
	}{
		{"year", "2025", "2025", nil},
		{"year", 2025.0, "2025", nil},
		{"year", "2025-07-31", "2025", nil},
		{"year", 25, nil, ErrMetadataContractType},
		{"month", "2025/07", "2025-07", nil},
		{"month", "2025-07-31T08:00:00", "2025-07", nil},
		{"month", "2025", nil, ErrMetadataContractPrecision},
		{"month", 2025, nil, ErrMetadataContractType},
		{"day", "2025/07/31", "2025-07-31", nil},
		// The zone is resolved before the time of day is cut.
		{"day", "2025-07-31T23:30:00-05:00", "2025-08-01", nil},
		{"day", "2025-07", nil, ErrMetadataContractPrecision},
		{"datetime", "2025-07-31 08:00", "2025-07-31T08:00:00", nil},
		{"datetime", "2025-07-31", nil, ErrMetadataContractPrecision},
		{"datetime", "soon", nil, ErrMetadataContractType},
		// Without a precision the field takes what it took before.
		{"", "2025-07-31", "2025-07-31", nil},
		{"", "2025-07-31 08:00", "2025-07-31T08:00:00", nil},
		{"", "2025", nil, ErrMetadataContractType},
	}
	for _, tc := range cases {
		c := contract(t, MetadataFieldDef{Key: "k", Type: "time", TimePrecision: tc.precision})
		got, err := c.Coerce(tc.value)
		if !errors.Is(err, tc.err) || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%q precision, %#v = %#v, %v; want %#v, %v", tc.precision, tc.value, got, err, tc.want, tc.err)
		}
		if err == nil && !c.Holds(got) {
			t.Errorf("%q precision does not hold its own coerced value %#v", tc.precision, got)
		}
	}
}

func TestMetadataContractEnum(t *testing.T) {
	status := contract(t, MetadataFieldDef{Key: "status", Type: "string", Enum: []string{"draft", " final ", "final", " "}})
	if want := []string{"draft", "final"}; !reflect.DeepEqual(status.Enum, want) {
		t.Fatalf("enum = %#v, want it trimmed and de-duplicated: %#v", status.Enum, want)
	}
	for _, value := range []string{"final", " final ", "FINAL"} {
		if got, err := status.Coerce(value); err != nil || got != "final" {
			t.Errorf("Coerce(%q) = %#v, %v, want final", value, got, err)
		}
	}
	if status.Holds(" final ") || status.Holds("archived") || !status.Holds("final") {
		t.Error("only the declared spelling meets the contract as stored")
	}
	if _, err := status.Coerce("archived"); !errors.Is(err, ErrMetadataContractEnum) {
		t.Errorf("archived: err = %v, want the enum error", err)
	}
	// A model that answers a list for a scalar field gives its first valid item.
	if got, err := status.Collapse([]any{"archived", "Draft"}); err != nil || got != "draft" {
		t.Errorf("Collapse = %#v, %v, want draft", got, err)
	}

	// The store splits list items on a comma, so the enum is split the same way.
	tags := contract(t, MetadataFieldDef{Key: "tags", Type: "list", Enum: []string{"a, b", "c"}})
	if got, err := tags.Coerce([]any{"A,c", "c"}); err != nil || !reflect.DeepEqual(got, []any{"a", "c"}) {
		t.Errorf("list Coerce = %#v, %v", got, err)
	}
	if _, err := tags.Coerce([]any{"a", "z"}); !errors.Is(err, ErrMetadataContractEnum) {
		t.Errorf("a list with one unknown item: err = %v, want it refused", err)
	}
	if got, err := tags.Collapse([]any{"a", "z"}); err != nil || !reflect.DeepEqual(got, []any{"a"}) {
		t.Errorf("list Collapse = %#v, %v, want the valid item kept", got, err)
	}

	level := contract(t, MetadataFieldDef{Key: "level", Type: "number", Enum: []string{"1", "2.0"}})
	if got, err := level.Coerce("2"); err != nil || got != int64(2) || !level.Holds(2.0) {
		t.Errorf("number enum: %#v, %v", got, err)
	}
	if _, err := level.Coerce(3); !errors.Is(err, ErrMetadataContractEnum) {
		t.Errorf("number outside the enum: err = %v", err)
	}
}

func TestMetadataContractHoldsReadsTheStoredShape(t *testing.T) {
	number := MetadataFieldContract{Type: MetadataTypeNumber}
	text := MetadataFieldContract{Type: MetadataTypeString}
	list := MetadataFieldContract{Type: MetadataTypeList}
	month := MetadataFieldContract{Type: MetadataTypeTime, TimePrecision: MetadataPrecisionMonth}
	for _, tc := range []struct {
		contract MetadataFieldContract
		value    any
		want     bool
	}{
		{number, 5.0, true}, {number, "5", false},
		{text, "2025-01-01", true}, {text, true, true}, {text, 5.0, false}, {text, []any{"a"}, false},
		{list, []any{"a", 1.0}, true}, {list, "a", false}, {list, []any{map[string]any{}}, false},
		{month, "2025-07", true}, {month, "2025/07", false}, {month, "2025-07-31", false}, {month, 2025.0, false},
	} {
		if got := tc.contract.Holds(tc.value); got != tc.want {
			t.Errorf("%#v holds %#v = %v, want %v", tc.contract, tc.value, got, tc.want)
		}
	}
}

func TestMetadataContractFingerprintFollowsTheContract(t *testing.T) {
	base := contract(t, MetadataFieldDef{Key: "k", Type: "string", Enum: []string{"a", "b"}})
	same := contract(t, MetadataFieldDef{Key: "k", Type: "String", Description: "changed", Enum: []string{" b", "a"}})
	if base.Fingerprint() != same.Fingerprint() {
		t.Error("order, spacing and description are not part of the contract")
	}
	for _, def := range []MetadataFieldDef{
		{Key: "k", Type: "string"},
		{Key: "k", Type: "string", Enum: []string{"a"}},
		{Key: "k", Type: "list", Enum: []string{"a", "b"}},
	} {
		if base.Fingerprint() == contract(t, def).Fingerprint() {
			t.Errorf("%#v has the fingerprint of another contract", def)
		}
	}
	day := MetadataFieldContract{Type: MetadataTypeTime, TimePrecision: MetadataPrecisionDay}
	if day.Fingerprint() == (MetadataFieldContract{Type: MetadataTypeTime}).Fingerprint() {
		t.Error("the precision must change the fingerprint")
	}
}

func TestMetadataTimePrecisionReachesTheExtractionSchema(t *testing.T) {
	fields := MetadataFieldDefsFromRaw([]any{
		map[string]any{"key": "published", "type": "time", "time_precision": "month"},
		map[string]any{"key": "updated", "type": "time"},
	})
	properties := Turn2JSONSchema(fields)["properties"].(map[string]any)
	if got := properties["published"].(map[string]any)["format"]; got != "YYYY-MM" {
		t.Errorf("format = %v, want YYYY-MM", got)
	}
	if _, ok := properties["updated"].(map[string]any)["format"]; ok {
		t.Error("a field without a precision must keep the schema it had")
	}
}
