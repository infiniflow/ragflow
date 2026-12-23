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

package doctype

import (
	"reflect"
	"testing"
)

// analyzerMethodSet returns the exported method names of the DocAnalyzer
// interface. Reflection is used deliberately: it lets this contract test
// compile against either the old or the new interface shape, so a regression
// fails on a real assertion rather than a compile error.
func analyzerMethodSet() map[string]bool {
	typ := reflect.TypeOf((*DocAnalyzer)(nil)).Elem()
	set := make(map[string]bool, typ.NumMethod())
	for i := 0; i < typ.NumMethod(); i++ {
		set[typ.Method(i).Name] = true
	}
	return set
}

func TestDocAnalyzerContract(t *testing.T) {
	got := analyzerMethodSet()
	want := []string{"DLA", "OCRDetect", "OCRRecognize", "Table", "Health"}
	for _, name := range want {
		if !got[name] {
			t.Errorf("DocAnalyzer missing method %s; method set = %v", name, got)
		}
	}
	if got["TSR"] {
		t.Error("DocAnalyzer must NOT expose TSR; table recognition belongs to TableBuilder")
	}
	if len(got) != len(want) {
		t.Errorf("DocAnalyzer has %d methods, want exactly %d: %v", len(got), len(want), got)
	}
}

func TestTableBuilderIsSingleMethodContract(t *testing.T) {
	typ := reflect.TypeOf((*TableBuilder)(nil)).Elem()
	if n := typ.NumMethod(); n != 1 {
		t.Fatalf("TableBuilder has %d methods, want exactly 1 (BuildTable)", n)
	}
	if _, ok := typ.MethodByName("BuildTable"); !ok {
		t.Error("TableBuilder missing BuildTable")
	}
}
