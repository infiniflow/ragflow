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

import (
	"bytes"
	"context"
	"fmt"
	"testing"
)

// readablePDF builds a PDF with a valid xref table, which the pure-Go reader
// needs (makeTestMultiPagePDF relies on PDFium repairing its xref).
func readablePDF(pages int) []byte {
	var buf bytes.Buffer
	var offsets []int
	obj := func(body string) {
		offsets = append(offsets, buf.Len())
		fmt.Fprintf(&buf, "%d 0 obj\n%s\nendobj\n", len(offsets), body)
	}
	buf.WriteString("%PDF-1.4\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	kids := ""
	for i := 0; i < pages; i++ {
		kids += fmt.Sprintf("%d 0 R ", 3+i)
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, pages))
	for i := 0; i < pages; i++ {
		obj("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>")
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, off := range offsets {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, xref)
	return buf.Bytes()
}

// A cancelled request must not fall back to parsing the PDF with the pure-Go
// reader after PDFium declines it.
func TestGetPDFPageCount_CancelledContext(t *testing.T) {
	pdfData := readablePDF(3)
	if got := GetPDFPageCount(t.Context(), pdfData); got != 3 {
		t.Fatalf("GetPDFPageCount = %d, want 3", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := GetPDFPageCount(ctx, pdfData); got != 0 {
		t.Fatalf("GetPDFPageCount with a cancelled context = %d, want 0", got)
	}
}
