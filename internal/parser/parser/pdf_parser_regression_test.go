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
	"image"
	"strings"
	"sync/atomic"
	"testing"

	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	doctype "ragflow/internal/deepdoc/parser/type"
)

// T1: an explicit instance reference with no installed resolver must fail loud
// instead of silently falling back to the local in-process parser.
func TestPDFParserDeepdocPageParserExplicitRefNoResolverFails(t *testing.T) {
	p := &PDFParser{DeepDocInstanceID: "tenant-model-id"}
	pp, err := p.deepdocPageParser(deepdocpdf.NewParser(doctype.DefaultParserConfig()))
	if err == nil {
		t.Fatalf("explicit instance with no resolver returned %T, want an explicit error", pp)
	}
	if !strings.Contains(err.Error(), "no instance resolver is installed") {
		t.Errorf("err = %q, want the no-instance-resolver error", err.Error())
	}
}

// T2: the local page parser selected by deepdocPageParser must carry the
// configured OnModelCall callback so model-call telemetry is actually emitted.
func TestPDFParserDeepdocPageParserPropagatesOnModelCall(t *testing.T) {
	prev := doctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { doctype.NativeDocAnalyzerFactory = prev })
	doctype.NativeDocAnalyzerFactory = func() (doctype.DocAnalyzer, bool) {
		return &deepdocpdf.MockDocAnalyzer{Healthy: true}, true
	}

	var calls atomic.Int32
	cfg := doctype.DefaultParserConfig()
	cfg.OnModelCall = func(context.Context, string) func() {
		calls.Add(1)
		return func() {}
	}

	p := &PDFParser{}
	pp, err := p.deepdocPageParser(deepdocpdf.NewParser(cfg))
	if err != nil {
		t.Fatalf("deepdocPageParser: %v", err)
	}
	_, err = pp.ParsePage(t.Context(), doctype.PageInput{
		Image:      image.NewRGBA(image.Rect(0, 0, 20, 20)),
		PageNumber: 0,
		Zoom:       doctype.DlaScale,
		Features:   []doctype.PageFeature{doctype.PageFeatureOCR, doctype.PageFeatureLayout},
	})
	if err != nil {
		t.Fatalf("ParsePage: %v", err)
	}
	if calls.Load() == 0 {
		t.Fatal("OnModelCall was never invoked by the local page parser")
	}
}
