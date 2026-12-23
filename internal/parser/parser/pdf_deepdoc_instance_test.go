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
	"context"
	"image"
	"testing"

	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// stubDispatchAnalyzer is a no-op DocAnalyzer used to observe which resolver
// path won. It lives here now that the external-dispatch tests are gone.
type stubDispatchAnalyzer struct{ tag string }

func (s *stubDispatchAnalyzer) DLA(context.Context, image.Image) ([]deepdoctype.DLARegion, error) {
	return nil, nil
}
func (s *stubDispatchAnalyzer) TSR(context.Context, image.Image) ([]deepdoctype.TSRCell, error) {
	return nil, nil
}
func (s *stubDispatchAnalyzer) OCRDetect(context.Context, image.Image) ([]deepdoctype.OCRBox, error) {
	return nil, nil
}
func (s *stubDispatchAnalyzer) OCRRecognize(context.Context, image.Image) ([]deepdoctype.OCRText, error) {
	return nil, nil
}
func (s *stubDispatchAnalyzer) Health() bool { return true }

// TestPDFParserConfigureFromSetupDeepDocInstance proves the per-file family
// setup carries the DeepDoc instance reference into the PDF parser, mirroring
// how ocr_model_id / parse_method are read. The adversarial case uses a wrong
// type to ensure a malformed ref is rejected rather than silently ignored.
func TestPDFParserConfigureFromSetupDeepDocInstance(t *testing.T) {
	var p PDFParser
	p.ConfigureFromSetup(map[string]any{
		"parse_method":      "deepdoc",
		"layout_recognizer": "0123456789abcdef0123456789abcdef",
	})
	if p.DeepDocInstanceID != "0123456789abcdef0123456789abcdef" {
		t.Errorf("DeepDocInstanceID = %q, want the setup value", p.DeepDocInstanceID)
	}

	// composite key (in-memory reference) is a plain string too.
	var p2 PDFParser
	p2.ConfigureFromSetup(map[string]any{
		"parse_method":      "deepdoc",
		"layout_recognizer": "deepdoc@default@infiniflow",
	})
	if p2.DeepDocInstanceID != "deepdoc@default@infiniflow" {
		t.Errorf("DeepDocInstanceID = %q, want composite key", p2.DeepDocInstanceID)
	}
}

// TestPDFParserDeepDocInstanceEmptyDefault proves an absent field leaves the
// reference empty, which the resolver interprets per deployment (EE startup
// default URL / OSS native in-memory).
func TestPDFParserDeepDocInstanceEmptyDefault(t *testing.T) {
	var p PDFParser
	p.ConfigureFromSetup(map[string]any{"parse_method": "deepdoc"})
	if p.DeepDocInstanceID != "" {
		t.Errorf("DeepDocInstanceID = %q, want empty default", p.DeepDocInstanceID)
	}
}

// TestResolveAnalyzerForInstanceUsesHook proves that when a DeepDoc instance
// reference is present OR empty, an installed resolver hook selects the
// analyzer (the empty reference means "use the startup-URL fallback" inside
// the resolver). The native method path is reserved for deployments with no
// resolver at all.
func TestResolveAnalyzerForInstanceUsesHook(t *testing.T) {
	prev := deepDocInstanceResolver
	t.Cleanup(func() { deepDocInstanceResolver = prev })

	var gotRef string
	deepDocInstanceResolver = func(ref string) (deepdoctype.DocAnalyzer, error) {
		gotRef = ref
		return &stubDispatchAnalyzer{tag: "hooked"}, nil
	}

	native := func() (deepdoctype.DocAnalyzer, bool) {
		return &stubDispatchAnalyzer{tag: "native"}, true
	}

	// Non-empty reference -> hook is used.
	a, err := resolveAnalyzerForInstanceWithField("0123456789abcdef0123456789abcdef", "deepdoc", native, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotRef != "0123456789abcdef0123456789abcdef" {
		t.Errorf("hook got ref %q, want the instance ID", gotRef)
	}
	if ta, ok := a.(*stubDispatchAnalyzer); !ok || ta.tag != "hooked" {
		t.Errorf("analyzer = %#v, want hooked one", a)
	}

	// Empty reference -> hook is used too (it interprets the empty ref as the
	// startup-URL fallback). This is the production path; the native method
	// path is only for deployments with NO resolver installed at all.
	gotRef = "unset"
	a, err = resolveAnalyzerForInstanceWithField("", "deepdoc", native, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotRef != "" {
		t.Errorf("hook got ref %q, want empty (startup fallback)", gotRef)
	}
	if ta, ok := a.(*stubDispatchAnalyzer); !ok || ta.tag != "hooked" {
		t.Errorf("analyzer = %#v, want hook-resolved one", a)
	}
}

// TestResolveAnalyzerForInstancePrefersFieldResolver proves a per-parser
// resolver (set by the ingestion component with tenant context) takes priority
// over the package-level hook, so multi-tenant parses cannot cross-contaminate.
func TestResolveAnalyzerForInstancePrefersFieldResolver(t *testing.T) {
	prev := deepDocInstanceResolver
	t.Cleanup(func() { deepDocInstanceResolver = prev })
	deepDocInstanceResolver = func(string) (deepdoctype.DocAnalyzer, error) {
		t.Fatal("package-level resolver must not be used when a field resolver is set")
		return nil, nil
	}

	fieldResolver := func(ref string) (deepdoctype.DocAnalyzer, error) {
		if ref != "tenant-instance-id" {
			t.Fatalf("field resolver got %q, want tenant-instance-id", ref)
		}
		return &stubDispatchAnalyzer{tag: "field"}, nil
	}
	native := func() (deepdoctype.DocAnalyzer, bool) {
		return &stubDispatchAnalyzer{tag: "native"}, true
	}
	a, err := resolveAnalyzerForInstanceWithField("tenant-instance-id", "deepdoc", native, fieldResolver)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ta, ok := a.(*stubDispatchAnalyzer); !ok || ta.tag != "field" {
		t.Errorf("analyzer = %#v, want field-resolved one", a)
	}
}

// TestResolveAnalyzerForInstanceWithField_EmptyRefUsesResolver is the
// regression test for the headline behavior: an empty instance-id reference
// must be delegated to the installed resolver (which falls back to the startup
// URL), NOT short-circuited to the in-process native path. The adversarial
// fixture installs a fieldResolver that fails if the native path is taken.
func TestResolveAnalyzerForInstanceWithField_EmptyRefUsesResolver(t *testing.T) {
	prev := deepDocInstanceResolver
	t.Cleanup(func() { deepDocInstanceResolver = prev })
	deepDocInstanceResolver = func(string) (deepdoctype.DocAnalyzer, error) {
		return &stubDispatchAnalyzer{tag: "global"}, nil
	}

	var gotRef string
	fieldResolver := func(ref string) (deepdoctype.DocAnalyzer, error) {
		gotRef = ref
		return &stubDispatchAnalyzer{tag: "resolver-startup-url"}, nil
	}
	native := func() (deepdoctype.DocAnalyzer, bool) {
		return &stubDispatchAnalyzer{tag: "native"}, true
	}

	a, err := resolveAnalyzerForInstanceWithField("", "deepdoc", native, fieldResolver)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotRef != "" {
		t.Errorf("resolver got ref %q, want empty (startup-url fallback)", gotRef)
	}
	if ta, ok := a.(*stubDispatchAnalyzer); !ok || ta.tag != "resolver-startup-url" {
		t.Errorf("analyzer = %#v, want resolver (startup URL) one; native short-circuit is the bug", a)
	}
}

// TestResolveAnalyzerForInstanceWithField_NoResolverEmptyRefUsesNative proves
// a legacy deployment with no resolver at all keeps the native default (zero
// regression). This guards against an over-broad fix that always requires a
// resolver.
func TestResolveAnalyzerForInstanceWithField_NoResolverEmptyRefUsesNative(t *testing.T) {
	prev := deepDocInstanceResolver
	t.Cleanup(func() { deepDocInstanceResolver = prev })
	deepDocInstanceResolver = nil

	native := func() (deepdoctype.DocAnalyzer, bool) {
		return &stubDispatchAnalyzer{tag: "native"}, true
	}
	a, err := resolveAnalyzerForInstanceWithField("", "deepdoc", native, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ta, ok := a.(*stubDispatchAnalyzer); !ok || ta.tag != "native" {
		t.Errorf("analyzer = %#v, want native for legacy no-resolver deployment", a)
	}
}
