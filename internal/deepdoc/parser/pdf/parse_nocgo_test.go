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

//go:build !cgo

package pdf

import (
	"context"
	"strings"
	"testing"

	doctype "ragflow/internal/deepdoc/parser/type"
)

// TestParsePageServiceNoCGO pins that !cgo builds can call ParsePageService and
// get a clear "cgo required" error (mapped by the parser package to
// ErrPDFEngineUnavailable), instead of failing to compile.
func TestParsePageServiceNoCGO(t *testing.T) {
	p := NewParser(doctype.DefaultParserConfig())
	res, err := p.ParsePageService(context.Background(), []byte("%PDF-1.4"), nil)
	if err == nil {
		t.Fatal("ParsePageService returned nil error under !cgo; want cgo-required error")
	}
	if !strings.Contains(err.Error(), "cgo required") {
		t.Errorf("error = %q, want it to contain 'cgo required'", err.Error())
	}
	if res != nil {
		t.Errorf("result = %+v, want nil on !cgo", res)
	}
}
