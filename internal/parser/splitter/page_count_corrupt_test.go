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

package splitter

import "testing"

// corruptXrefPageCountPDF builds a PDF whose xref stream declares FlateDecode
// but carries bytes that are not a valid zlib stream. The pure-Go reader
// panics with "zlib: invalid header" while opening it. GetPDFPageCount must
// absorb that panic and report an unreadable document instead of crashing.
func corruptXrefPageCountPDF() []byte {
	return []byte("%PDF-1.5\n" +
		"1 0 obj\n<< /Type /XRef /Size 2 /W [1 2 1] /Length 5 /Filter /FlateDecode >>\n" +
		"stream\nXXXXX\nendstream\nendobj\n" +
		"trailer\n<< /Size 2 /Root 1 0 R >>\nstartxref\n9\n%%EOF\n")
}

func TestGetPDFPageCount_CorruptXrefDoesNotPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("GetPDFPageCount panicked on a corrupt xref stream: %v", r)
		}
	}()
	if got := GetPDFPageCount(t.Context(), corruptXrefPageCountPDF()); got != 0 {
		t.Fatalf("GetPDFPageCount = %d, want 0 for an unreadable PDF", got)
	}
}
