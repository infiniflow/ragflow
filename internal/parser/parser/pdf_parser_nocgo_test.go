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

package parser

import (
	"errors"
	"testing"
)

func TestPDFParser_ParseWithResult_NoCGO(t *testing.T) {
	pdf := NewPDFParser()
	ctx := t.Context()
	empty := pdf.ParseWithResult(ctx, "empty.pdf", nil)
	if empty.Err != nil {
		t.Fatalf("empty input: want nil err, got %v", empty.Err)
	}
	if !empty.Produced() {
		t.Fatalf("empty input produced = %t, want true", empty.Produced())
	}
	if len(empty.JSON) != 1 {
		t.Fatalf("empty input JSON len = %d, want 1", len(empty.JSON))
	}

	res := pdf.ParseWithResult(ctx, "a.pdf", []byte("%PDF-1.4"))
	if res.Err == nil {
		t.Fatal("want ErrPDFEngineUnavailable, got nil")
	}
	if !errors.Is(res.Err, ErrPDFEngineUnavailable) {
		t.Fatalf("err = %v, want wraps ErrPDFEngineUnavailable", res.Err)
	}
}
