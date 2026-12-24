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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

// testdata/docling_aes256.pdf has three pages and is encrypted with AES-256
// (R=6) and an empty user password, so any viewer opens it without a prompt.
// The pure-Go reader rejects it ("256-bit encryption key"); PDFium opens it.
func readDoclingAES256Fixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/docling_aes256.pdf")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDoclingSourcePageCountEncryptedPDF(t *testing.T) {
	data := readDoclingAES256Fixture(t)
	if got := doclingSourcePageCount(t.Context(), data); got != 3 {
		t.Fatalf("source page count = %d, want 3 for an AES-256 PDF PDFium can open", got)
	}
}

// A chunked Docling response carries no page metadata, so the page count
// comes from the source PDF alone. An encrypted source must not fall back to
// the number of chunks.
func TestPDFParser_ParseWithResult_DoclingChunkedEncryptedPageCount(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/convert/source" {
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("Decode: %v", err)
			return
		}
		options, _ := body["options"].(map[string]any)
		if _, chunked := options["do_chunking"]; !chunked {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"text":"Chunk A"},{"text":"Chunk B"}]`))
	}))
	defer server.Close()

	pdf := NewPDFParser()
	pdf.ConfigureFromSetup(map[string]any{
		"parse_method":       "Docling",
		"docling_server_url": server.URL,
	})
	res := pdf.ParseWithResult(t.Context(), "encrypted.pdf", readDoclingAES256Fixture(t))
	if res.Err != nil {
		t.Fatalf("ParseWithResult: %v", res.Err)
	}
	if got := res.File["page_count"]; got != 3 {
		t.Fatalf("page_count = %v, want 3 (source pages, not the 2 chunks)", got)
	}
}
