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

//go:build !ee

package parser

import (
	"strings"
	"testing"

	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// T1: persisted instance references stay in-memory-only without a resolver.
func TestPDFParserDeepdocPageParserIgnoresPersistedRef(t *testing.T) {
	for _, ref := range []string{"deepdoc@default@infiniflow", "tenant-instance-1"} {
		p := &PDFParser{DeepDocInstanceID: ref}
		pp, err := p.deepdocPageParser(deepdocpdf.NewParser(doctype.DefaultParserConfig()))
		if err != nil {
			t.Fatalf("ref=%q: unexpected error: %v", ref, err)
		}
		if _, ok := pp.(*deepdocpdf.LocalPageParser); !ok {
			t.Fatalf("ref=%q: parser = %T, want *LocalPageParser", ref, pp)
		}
	}
}

// T2: a persisted layout_recognizer must not be rejected by the instance policy.
func TestPDFParserParseWithResultIgnoresPersistedLayoutRecognizer(t *testing.T) {
	p := NewPDFParser()
	p.ConfigureFromSetup(map[string]any{
		"parse_method":      "deepdoc",
		"layout_recognizer": "deepdoc@default@infiniflow",
	})
	res := p.ParseWithResult(t.Context(), "document.pdf", nil)
	if res.Err != nil && strings.Contains(res.Err.Error(), "no instance resolver is installed") {
		t.Fatalf("unexpected policy error: %v", res.Err)
	}
}
