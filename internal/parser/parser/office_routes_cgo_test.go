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

//go:build cgo

package parser

import (
	"testing"

	"ragflow/internal/utility"
)

func TestGetParser_RoutesOfficeFamilies(t *testing.T) {
	cases := []struct {
		name     string
		fileType utility.FileType
	}{
		{name: "docx", fileType: utility.FileTypeDOCX},
		{name: "doc", fileType: utility.FileTypeDOC},
		{name: "pptx", fileType: utility.FileTypePPTX},
		{name: "ppt", fileType: utility.FileTypePPT},
		{name: "xlsx", fileType: utility.FileTypeXLSX},
		{name: "xls", fileType: utility.FileTypeXLS},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, _, err := GetParser(tc.fileType, nil)
			if err != nil {
				t.Fatalf("GetParser(%q): %v", tc.fileType, err)
			}
			if p == nil {
				t.Fatalf("GetParser(%q) returned nil", tc.fileType)
			}
			if _, ok := p.(ParseResultProducer); !ok {
				t.Fatalf("GetParser(%q) returned %T, want ParseResultProducer", tc.fileType, p)
			}
		})
	}
}
