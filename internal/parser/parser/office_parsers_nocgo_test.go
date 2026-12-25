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

func TestOfficeParsers_ParseWithResult_NoCGO(t *testing.T) {
	ctx := t.Context()
	cases := []struct {
		name string
		res  ParseResult
	}{
		{name: "docx", res: (&DOCXParser{}).ParseWithResult(ctx, "a.docx", nil)},
		{name: "doc", res: (&DOCParser{}).ParseWithResult(ctx, "a.doc", nil)},
		{name: "pptx", res: (&PPTXParser{}).ParseWithResult(ctx, "a.pptx", nil)},
		{name: "ppt", res: (&PPTParser{}).ParseWithResult(ctx, "a.ppt", nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.res.Err == nil {
				t.Fatal("want ErrOfficeCGORequired, got nil")
			}
			if !errors.Is(tc.res.Err, ErrOfficeCGORequired) {
				t.Fatalf("err = %v, want wraps ErrOfficeCGORequired", tc.res.Err)
			}
		})
	}
}
