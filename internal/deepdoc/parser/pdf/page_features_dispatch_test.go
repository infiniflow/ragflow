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

package pdf

import (
	"reflect"
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// TestParsePageFromRenderAcceptsFeaturesAndBoxes pins that the page core
// accepts explicit features and caller-supplied boxes. Reflection keeps the
// test compilable before the signature change and fails on a real assertion.
func TestParsePageFromRenderAcceptsFeaturesAndBoxes(t *testing.T) {
	fn := reflect.ValueOf(NewParser(pdf.DefaultParserConfig()).ParsePageFromRender)
	if fn.Kind() != reflect.Func {
		t.Fatal("ParsePageFromRender is not a func")
	}
	// ctx, pageImg, chars, pageNumber, zoom, analyzer, features, boxes = 8
	if got := fn.Type().NumIn(); got != 8 {
		t.Errorf("ParsePageFromRender NumIn = %d, want 8 (features + boxes)", got)
	}
}
