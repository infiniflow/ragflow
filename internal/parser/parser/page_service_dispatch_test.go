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

package parser

import (
	"context"
	"testing"

	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	doctype "ragflow/internal/deepdoc/parser/type"
)

type dispatchPageParser struct{}

func (dispatchPageParser) ParsePage(context.Context, doctype.PageInput) (doctype.PageParseResult, error) {
	return doctype.PageParseResult{}, nil
}

// TestDeepdocPageParserConsultsResolverForEmptyRef guards the unified page
// protocol (decision 4): with only a startup URL and no explicit instance,
// the page-service resolver must still be consulted so it can build a PageClient
// from the startup URL. Today deepdocPageParser short-circuits on an empty
// DeepDocInstanceID and never calls the resolver, so this test is RED.
func TestDeepdocPageParserConsultsResolverForEmptyRef(t *testing.T) {
	called := false
	p := &PDFParser{
		PageServiceResolver: func(instanceID string) (deepdocpdf.PageParser, error) {
			called = true
			return dispatchPageParser{}, nil
		},
	}
	got, err := p.deepdocPageParser(deepdocpdf.NewParser(doctype.DefaultParserConfig()))
	if !called {
		t.Fatal("resolver was not consulted for an empty instance id (startup URL path)")
	}
	if err != nil {
		t.Fatalf("deepdocPageParser: %v", err)
	}
	if got == nil {
		t.Fatal("deepdocPageParser returned nil even though resolver supplied a page parser")
	}
}

// TestDeepdocPageParserNilResolver: with no resolver installed, the unified
// selector falls back to the default local page parser (never nil).
func TestDeepdocPageParserNilResolver(t *testing.T) {
	p := &PDFParser{}
	got, err := p.deepdocPageParser(deepdocpdf.NewParser(doctype.DefaultParserConfig()))
	if err != nil {
		t.Fatalf("deepdocPageParser: %v", err)
	}
	if got == nil {
		t.Fatal("deepdocPageParser with nil resolver returned nil; want the default local parser")
	}
	if _, ok := got.(*deepdocpdf.LocalPageParser); !ok {
		t.Fatalf("default parser = %T, want *LocalPageParser", got)
	}
}
