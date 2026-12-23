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
	"testing"

	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

type resolverTagAnalyzer struct{ tag string }

func (*resolverTagAnalyzer) DLA(context.Context, image.Image) ([]deepdoctype.DLARegion, error) {
	return nil, nil
}
func (*resolverTagAnalyzer) OCRDetect(context.Context, image.Image) ([]deepdoctype.OCRBox, error) {
	return nil, nil
}
func (*resolverTagAnalyzer) OCRRecognize(context.Context, image.Image) ([]deepdoctype.OCRText, error) {
	return nil, nil
}
func (*resolverTagAnalyzer) Health() bool                    { return true }
func (*resolverTagAnalyzer) Table() deepdoctype.TableBuilder { return deepdoctype.NoopTableBuilder{} }

func nativeResolverFactory() (deepdoctype.DocAnalyzer, bool) {
	return &resolverTagAnalyzer{tag: "native"}, true
}

// TestResolveAnalyzerForInstanceWithField_FieldResolverPriority proves the
// per-parser field resolver wins for both empty and explicit references, even
// when a package-level resolver is installed.
func TestResolveAnalyzerForInstanceWithField_FieldResolverPriority(t *testing.T) {
	prev := deepDocInstanceResolver
	t.Cleanup(func() { deepDocInstanceResolver = prev })
	deepDocInstanceResolver = func(string) (deepdoctype.OCRAnalyzer, error) {
		t.Fatal("package-level resolver must not be used when a field resolver is set")
		return nil, nil
	}
	var gotRef string
	fieldResolver := func(ref string) (deepdoctype.OCRAnalyzer, error) {
		gotRef = ref
		return &resolverTagAnalyzer{tag: "field"}, nil
	}
	for _, ref := range []string{"tenant-instance-id", ""} {
		gotRef = "unset"
		a, err := resolveAnalyzerForInstanceWithField(ref, "deepdoc", nativeResolverFactory, fieldResolver)
		if err != nil {
			t.Fatalf("ref=%q: unexpected error: %v", ref, err)
		}
		if gotRef != ref {
			t.Errorf("ref=%q: field resolver got %q", ref, gotRef)
		}
		if ta, ok := a.(*resolverTagAnalyzer); !ok || ta.tag != "field" {
			t.Errorf("ref=%q: analyzer = %#v, want field", ref, a)
		}
	}
}

// TestResolveAnalyzerForInstanceWithField_PackageResolver covers the empty and
// explicit reference path when no field resolver is installed.
func TestResolveAnalyzerForInstanceWithField_PackageResolver(t *testing.T) {
	prev := deepDocInstanceResolver
	t.Cleanup(func() { deepDocInstanceResolver = prev })
	var gotRef string
	deepDocInstanceResolver = func(ref string) (deepdoctype.OCRAnalyzer, error) {
		gotRef = ref
		return &resolverTagAnalyzer{tag: "global"}, nil
	}
	for _, ref := range []string{"", "explicit-id"} {
		gotRef = "unset"
		a, err := resolveAnalyzerForInstanceWithField(ref, "deepdoc", nativeResolverFactory, nil)
		if err != nil {
			t.Fatalf("ref=%q: unexpected error: %v", ref, err)
		}
		if gotRef != ref || a.(*resolverTagAnalyzer).tag != "global" {
			t.Errorf("ref=%q: gotRef=%q analyzer=%#v, want global", ref, gotRef, a)
		}
	}
}

// TestResolveAnalyzerForInstanceWithField_NoResolverEmptyRefUsesNative proves
// an empty reference falls back to the in-process backend when no resolver is
// installed at all.
func TestResolveAnalyzerForInstanceWithField_NoResolverEmptyRefUsesNative(t *testing.T) {
	prev := deepDocInstanceResolver
	t.Cleanup(func() { deepDocInstanceResolver = prev })
	deepDocInstanceResolver = nil
	a, err := resolveAnalyzerForInstanceWithField("", "deepdoc", nativeResolverFactory, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ta, ok := a.(*resolverTagAnalyzer); !ok || ta.tag != "native" {
		t.Errorf("analyzer = %#v, want native", a)
	}
}

// TestResolveAnalyzerForInstanceWithField_ExplicitRefNoResolverFailsLoud is the
// adversarial fixture: an explicit reference with no resolver must fail rather
// than silently running in-process.
func TestResolveAnalyzerForInstanceWithField_ExplicitRefNoResolverFailsLoud(t *testing.T) {
	prev := deepDocInstanceResolver
	t.Cleanup(func() { deepDocInstanceResolver = prev })
	deepDocInstanceResolver = nil
	_, err := resolveAnalyzerForInstanceWithField("explicit-id", "deepdoc", nativeResolverFactory, nil)
	if err == nil {
		t.Fatal("explicit instance reference with no resolver must fail loud")
	}
}
