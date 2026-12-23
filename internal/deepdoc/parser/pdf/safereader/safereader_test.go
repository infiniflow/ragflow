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

package safereader

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func validPDF() []byte {
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	off1 := buf.Len()
	buf.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
	off2 := buf.Len()
	buf.WriteString("2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n")
	off3 := buf.Len()
	buf.WriteString("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n")
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 4\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \ntrailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", off1, off2, off3, xref)
	return buf.Bytes()
}

func corruptXrefPDF() []byte {
	return []byte("%PDF-1.5\n" +
		"1 0 obj\n<< /Type /XRef /Size 2 /W [1 2 1] /Length 5 /Filter /FlateDecode >>\n" +
		"stream\nXXXXX\nendstream\nendobj\n" +
		"trailer\n<< /Size 2 /Root 1 0 R >>\nstartxref\n9\n%%EOF\n")
}

func TestNew_ValidPDF(t *testing.T) {
	r, err := New(validPDF())
	if err != nil {
		t.Fatalf("New(valid) error = %v, want nil", err)
	}
	if r == nil {
		t.Fatal("New(valid) returned a nil reader")
	}
	if n := r.NumPage(); n != 1 {
		t.Fatalf("NumPage() = %d, want 1", n)
	}
}

func TestNew_CorruptXrefReturnsError(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("New(corrupt xref) panicked: %v", r)
		}
	}()
	r, err := New(corruptXrefPDF())
	if err == nil {
		t.Fatal("New(corrupt xref) error = nil, want a parse error")
	}
	if !strings.Contains(err.Error(), "zlib: invalid header") {
		t.Fatalf("error = %q, want it to carry the underlying zlib error", err)
	}
	if r != nil {
		t.Fatal("New(corrupt xref) returned a non-nil reader alongside the error")
	}
}

func TestNew_InvalidHeaderReturnsError(t *testing.T) {
	r, err := New([]byte("not a pdf"))
	if err == nil {
		t.Fatal("New(non-PDF) error = nil, want an error")
	}
	if r != nil {
		t.Fatal("New(non-PDF) returned a non-nil reader")
	}
}
