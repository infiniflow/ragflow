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

package component

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"

	"gorm.io/gorm"
)

// Under the unified contract parse_method names the MonkeyOCR engine and
// layout_recognizer names the selected instance. The dispatch must pass that
// instance reference to the resolver instead of falling back to the tenant's
// first MonkeyOCR model.
func TestDispatch_PDFMonkeyOCR_EngineTokenUsesLayoutInstance(t *testing.T) {
	origResolver := resolveMonkeyOCRModelForDispatch
	t.Cleanup(func() { resolveMonkeyOCRModelForDispatch = origResolver })

	var gotModelID string
	resolveMonkeyOCRModelForDispatch = func(_ context.Context, _ *gorm.DB, _, modelID string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
		gotModelID = modelID
		return nil, "", "", nil, errors.New("stop after resolution")
	}

	_, handled, _ := dispatchPDFBackend(
		t.Context(), nil, "sample.pdf", []byte("%PDF-1.4"), "tenant-1",
		schema.ParserSetup{
			"parse_method":      "monkeyocr",
			"layout_recognizer": "monkey-model-uuid",
		},
	)
	if !handled {
		t.Fatal("dispatch did not handle the MonkeyOCR setup")
	}
	if gotModelID != "monkey-model-uuid" {
		t.Fatalf("resolver modelID = %q, want the layout_recognizer instance", gotModelID)
	}
}

// The MonkeyOCRv2 branch has the same contract: a bare instance reference in
// layout_recognizer must reach the model resolver.
func TestDispatch_PDFMonkeyOCRv2_EngineTokenUsesLayoutInstance(t *testing.T) {
	origResolveModelConfig := resolveModelConfig
	origResolveProvider := resolveTenantOCRModelByProvider
	t.Cleanup(func() {
		resolveModelConfig = origResolveModelConfig
		resolveTenantOCRModelByProvider = origResolveProvider
	})

	var gotModelRef string
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType, modelRef string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		gotModelRef = modelRef
		return nil, "", "", nil, 0, errors.New("stop after resolution")
	}
	resolveTenantOCRModelByProvider = func(_ context.Context, _ *gorm.DB, _, _ string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return nil, "", "", nil, 0, errors.New("unexpected provider fallback")
	}

	_, handled, _ := dispatchPDFBackend(
		t.Context(), nil, "sample.pdf", []byte("%PDF-1.4"), "tenant-1",
		schema.ParserSetup{
			"parse_method":      "monkeyocrv2",
			"layout_recognizer": "monkeyocrv2-model-uuid",
		},
	)
	if !handled {
		t.Fatal("dispatch did not handle the MonkeyOCRv2 setup")
	}
	if gotModelRef != "monkeyocrv2-model-uuid" {
		t.Fatalf("resolver modelRef = %q, want the layout_recognizer instance", gotModelRef)
	}
}
