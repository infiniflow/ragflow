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

package infnative

import (
	"context"
	"image"
	"testing"

	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// gateStubAnalyzer is a no-op analyzer injected in place of the real ONNX
// backend. The gate tests exercise only the enable/disable policy, so they must
// not call native.InitORT — that is process-global and irreversible, which
// would break integration tests that verify behavior before ORT initialization.
type gateStubAnalyzer struct{}

func (*gateStubAnalyzer) DLA(context.Context, image.Image) ([]deepdoctype.DLARegion, error) {
	return nil, nil
}
func (*gateStubAnalyzer) TSR(context.Context, image.Image) ([]deepdoctype.TSRCell, error) {
	return nil, nil
}
func (*gateStubAnalyzer) OCRDetect(context.Context, image.Image) ([]deepdoctype.OCRBox, error) {
	return nil, nil
}
func (*gateStubAnalyzer) OCRRecognize(context.Context, image.Image) ([]deepdoctype.OCRText, error) {
	return nil, nil
}
func (*gateStubAnalyzer) Health() bool { return true }

// installGateStubs replaces the analyzer constructor with a stub and the gate
// with a controllable value. Returns a cleanup restoring both.
func installGateStubs(t *testing.T) *func() bool {
	t.Helper()
	prevNew := nativeNewAnalyzer
	prevAllowed := nativeInferenceAllowed
	t.Cleanup(func() {
		nativeNewAnalyzer = prevNew
		nativeInferenceAllowed = prevAllowed
	})
	nativeNewAnalyzer = func(string, float64) (deepdoctype.DocAnalyzer, error) {
		return &gateStubAnalyzer{}, nil
	}
	return &nativeInferenceAllowed
}

// TestInferenceGateBlocksNativeAnalyzer proves the native factory hard gate:
// when the deployment policy disallows in-process inference (e.g. SaaS), the
// factory must refuse to hand out an analyzer. The adversarial fixture sets
// the gate to false — a wrong implementation that ignores the gate would still
// return an analyzer and fail this test.
func TestInferenceGateBlocksNativeAnalyzer(t *testing.T) {
	allowed := installGateStubs(t)
	factory := nativeAnalyzerFactory("unused", 0.5)

	// Gate closed -> no analyzer, even though the constructor would succeed.
	*allowed = func() bool { return false }
	if a, ok := factory(); ok {
		t.Errorf("gate closed but factory returned an analyzer %#v", a)
	}

	// Gate open -> analyzer available (guards against an over-broad fix that
	// always refuses).
	*allowed = func() bool { return true }
	if a, ok := factory(); !ok || a == nil {
		t.Error("gate open but factory returned no analyzer")
	}
}

// TestInferenceGateIsEvaluatedPerCall proves the gate is dynamic: a runtime
// license change is honored on the very next call (no caching at build time).
func TestInferenceGateIsEvaluatedPerCall(t *testing.T) {
	allowed := installGateStubs(t)
	factory := nativeAnalyzerFactory("unused", 0.5)

	allow := true
	*allowed = func() bool { return allow }

	if _, ok := factory(); !ok {
		t.Fatal("precondition: gate open should yield analyzer")
	}
	allow = false // simulate runtime license switch to SAAS
	if _, ok := factory(); ok {
		t.Error("gate did not re-evaluate on the next call after license switch")
	}
}

func (*gateStubAnalyzer) Table() deepdoctype.TableBuilder { return deepdoctype.NoopTableBuilder{} }
