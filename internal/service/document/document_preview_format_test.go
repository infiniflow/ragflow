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

package document

import (
	"os"
	"strings"
	"testing"
)

func TestDOCPreviewCorrectsDOCXContent(t *testing.T) {
	data, err := os.ReadFile("../../parser/parser/testdata/docx_table_image.docx")
	if err != nil {
		t.Fatal(err)
	}
	text, err := extractDOCPreviewText(t.Context(), "renamed.doc", data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(text) == "" || text == string(data) {
		t.Fatal("preview did not extract corrected DOCX content")
	}
}
