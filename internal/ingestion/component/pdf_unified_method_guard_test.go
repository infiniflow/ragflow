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
	"sync/atomic"
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/utility"

	"gorm.io/gorm"
)

// A unified-engine parse_method owns the engine choice. A layout_recognizer
// selector must never be reinterpreted as a VLM description model: with
// parse_method=deepdoc the native parser owns the path and the dispatch layer
// must hand back handled=false without touching the VLM resolver.
func TestMaybeDispatchPDFVision_UnifiedDeepDocDoesNotEnterVLM(t *testing.T) {
	origResolver := pdfVisionModelResolver
	origRenderer := pdfVisionPageRenderer
	t.Cleanup(func() {
		pdfVisionModelResolver = origResolver
		pdfVisionPageRenderer = origRenderer
	})
	pdfVisionPageRenderer = func(_ []byte, _ [][]int) ([]pdfVisionPage, error) {
		return []pdfVisionPage{{PageNumber: 1, WidthPts: 100, HeightPts: 200, ImageURL: "data:image/png;base64,aaa"}}, nil
	}
	var vlmCalls atomic.Int32
	pdfVisionModelResolver = func(ctx context.Context, db *gorm.DB, tenantID, modelID string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
		vlmCalls.Add(1)
		return nil, "", "", nil, context.Canceled
	}

	db := openDispatchModelTestDB(t)
	instance := entity.TenantModelInstance{ID: "0123456789abcdef0123456789abcdef", ProviderID: "deepdoc", InstanceName: "ee", Status: "active"}
	if err := db.Create(&instance).Error; err != nil {
		t.Fatal(err)
	}
	setup := schema.ParserSetup{
		"parse_method":      "deepdoc",
		"layout_recognizer": instance.ID,
	}
	_, handled, err := maybeDispatchPDFVision(
		t.Context(), db, utility.FileTypePDF, "sample.pdf", []byte("pdf"),
		map[string]any{"tenant_id": "tenant-1"},
		map[string]schema.ParserSetup{"pdf": setup},
	)
	if err != nil {
		t.Fatalf("dispatch error: %v", err)
	}
	if handled {
		t.Fatal("handled=true: unified deepdoc must fall through to the native parser")
	}
	if got := vlmCalls.Load(); got != 0 {
		t.Fatalf("VLM resolver called %d times; layout_recognizer must not be reinterpreted as a VLM model", got)
	}
}

// Adversarial counterpart: a legacy setup with no unified engine and a bare
// selector in layout_recognizer SHOULD still reach the VLM resolver, so the
// fallback path for non-unified configurations is preserved.
func TestMaybeDispatchPDFVision_LegacyLayoutSelectorStillUsesVLM(t *testing.T) {
	origResolver := pdfVisionModelResolver
	origRenderer := pdfVisionPageRenderer
	t.Cleanup(func() {
		pdfVisionModelResolver = origResolver
		pdfVisionPageRenderer = origRenderer
	})
	pdfVisionPageRenderer = func(_ []byte, _ [][]int) ([]pdfVisionPage, error) {
		return []pdfVisionPage{{PageNumber: 1, WidthPts: 100, HeightPts: 200, ImageURL: "data:image/png;base64,aaa"}}, nil
	}
	var vlmCalls atomic.Int32
	pdfVisionModelResolver = func(ctx context.Context, db *gorm.DB, tenantID, modelID string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
		vlmCalls.Add(1)
		if modelID != "custom-vlm" {
			t.Fatalf("resolver modelID = %q, want custom-vlm", modelID)
		}
		return nil, "", "", nil, context.Canceled
	}

	setup := schema.ParserSetup{
		"parse_method":      "",
		"layout_recognizer": "custom-vlm",
	}
	_, _, _ = maybeDispatchPDFVision(
		t.Context(), nil, utility.FileTypePDF, "sample.pdf", []byte("pdf"),
		map[string]any{"tenant_id": "tenant-1"},
		map[string]schema.ParserSetup{"pdf": setup},
	)
	if got := vlmCalls.Load(); got == 0 {
		t.Fatal("VLM resolver never called; legacy layout selector fallback must be preserved")
	}
}

// With the unified contract, parse_method names the engine and layout_recognizer
// names the instance. The MinerU branch must resolve the instance from layout,
// not from parse_method's engine token.
func TestDispatch_PDFMinerU_EngineTokenUsesLayoutInstance(t *testing.T) {
	withSSRFBypass(t)
	server := newMinerUVisionTestServer(t, "auto")
	defer server.Close()
	db, _ := setupMinerUVisionDispatchDB(t, server.URL)

	setups := defaultSetups()
	setups["pdf"]["parse_method"] = "mineru"
	setups["pdf"]["layout_recognizer"] = "MinerU-model@default@MinerU"

	out := invokeMinerUDispatch(t, db, setups)
	requireJSONText(t, out, "Real Resolver Title")
}
