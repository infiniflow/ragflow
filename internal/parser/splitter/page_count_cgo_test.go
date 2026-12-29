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

package splitter

import (
	"os"
	"testing"
)

// testdata/aes256_3pages.pdf has three pages and is encrypted with AES-256
// (R=6) and an empty user password. The pure-Go reader rejects it
// ("256-bit encryption key"); PDFium, which SlicePDF uses, opens it.
func TestGetPDFPageCount_EncryptedPDF(t *testing.T) {
	data, err := os.ReadFile("testdata/aes256_3pages.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if got := GetPDFPageCount(t.Context(), data); got != 3 {
		t.Fatalf("GetPDFPageCount = %d, want 3", got)
	}
	chapter, err := SlicePDF(data, 0, 1)
	if err != nil {
		t.Fatalf("SlicePDF: %v", err)
	}
	if got := GetPDFPageCount(t.Context(), chapter); got != 2 {
		t.Fatalf("sliced chapter has %d pages, want 2", got)
	}
}
