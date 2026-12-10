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
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

// TestMaybeDispatchImage_VisionModelPriority pins the VLM selection chain:
// per-image image_vision_model_id > global vlm.llm_id > tenant default. The
// adversarial case is a non-empty global model with a non-empty per-image
// override — a wrong implementation that reads only the global value fails.
func TestMaybeDispatchImage_VisionModelPriority(t *testing.T) {
	withFileComponentTestDB(t)

	origTenant := resolveTenantModelByType
	origModel := resolveModelConfig
	t.Cleanup(func() {
		resolveTenantModelByType = origTenant
		resolveModelConfig = origModel
	})

	var tenantCalled bool
	resolveTenantModelByType = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		tenantCalled = true
		return &imagePromptCaptureDriver{}, "tenant-default", "", &modelModule.APIConfig{}, 0, nil
	}
	var gotRef string
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType, ref string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		gotRef = ref
		return &imagePromptCaptureDriver{}, "resolved", "", &modelModule.APIConfig{}, 0, nil
	}

	for _, tc := range []struct {
		name       string
		perImage   string
		global     string
		ocrOn      bool
		wantRef    string
		wantTenant bool
	}{
		{
			name: "per-image overrides global", perImage: "per-image@Provider",
			global: "global@Provider", wantRef: "per-image@Provider",
		},
		{ // C1: the per-image override is for OCR-off captioning only. With OCR
			// on the global model must win, even though the stored override remains.
			name: "OCR on ignores the per-image override", perImage: "per-image@Provider",
			global: "global@Provider", ocrOn: true, wantRef: "global@Provider",
		},
		{
			name: "empty per-image falls back to global", perImage: "",
			global: "global@Provider", wantRef: "global@Provider",
		},
		{
			name: "both empty falls back to tenant default", perImage: "",
			global: "", wantTenant: true,
		},
		{ // A gp- group per-image ref must be passed through verbatim so the
			// group failover logic in describeImage can recognize and replay it.
			name: "gp- group per-image ref passes through", perImage: "gp-0123456789abcdef0123456789abcdef",
			global: "global@Provider", wantRef: "gp-0123456789abcdef0123456789abcdef",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gotRef = ""
			tenantCalled = false
			setups := defaultSetups()
			setups["image"]["ocr_enabled"] = tc.ocrOn
			setups["image"]["image_vision_model_id"] = tc.perImage
			_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), dao.DB,
				utility.FileTypeVISUAL, "test.png", picturePNG(t),
				map[string]any{"tenant_id": "t1"}, setups, true,
				visionSettings{modelID: tc.global})
			if err != nil {
				t.Fatalf("maybeDispatchImage: %v", err)
			}
			if tc.wantTenant {
				if !tenantCalled {
					t.Error("tenant default resolver was not called")
				}
				return
			}
			if tenantCalled {
				t.Error("tenant default resolver called despite a configured model")
			}
			if gotRef != tc.wantRef {
				t.Errorf("model ref = %q, want %q", gotRef, tc.wantRef)
			}
		})
	}
}

// TestMaybeDispatchImage_ParseMethodIsNotAVLMRef is adversarial: with the new
// contract a VLM reference in parse_method is dead data (the normalization
// layer rejects it). Directly-built setups must never route parse_method to the
// VLM resolver — only image_vision_model_id is a VLM selector.
func TestMaybeDispatchImage_ParseMethodIsNotAVLMRef(t *testing.T) {
	withFileComponentTestDB(t)

	origTenant := resolveTenantModelByType
	origModel := resolveModelConfig
	t.Cleanup(func() {
		resolveTenantModelByType = origTenant
		resolveModelConfig = origModel
	})
	resolveTenantModelByType = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return &imagePromptCaptureDriver{}, "tenant-default", "", &modelModule.APIConfig{}, 0, nil
	}
	var gotRef string
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType, ref string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		gotRef = ref
		return &imagePromptCaptureDriver{}, "resolved", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := defaultSetups()
	setups["image"]["ocr_enabled"] = false
	setups["image"]["parse_method"] = "stale-vlm@Provider"
	setups["image"]["image_vision_model_id"] = ""
	_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), dao.DB,
		utility.FileTypeVISUAL, "test.png", picturePNG(t),
		map[string]any{"tenant_id": "t1"}, setups, true,
		visionSettings{modelID: "global@Provider"})
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if gotRef != "global@Provider" {
		t.Errorf("model ref = %q, want the global model; parse_method must not be a VLM ref", gotRef)
	}
}
