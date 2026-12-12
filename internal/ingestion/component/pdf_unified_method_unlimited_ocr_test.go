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

// Under the unified contract parse_method names the UnlimitedOCR engine and
// layout_recognizer names the selected instance. A bare instance/model UUID in
// layout_recognizer must reach the UnlimitedOCR dispatcher even when
// parse_method already carries the engine token; otherwise the dispatcher
// silently falls back to the tenant's first UnlimitedOCR model.
func TestDispatchPDFBackend_UnlimitedOCREngineTokenUsesLayoutInstance(t *testing.T) {
	origProbe := isUnlimitedOCRLayoutModelID
	origResolve := resolveModelConfig
	origProvider := resolveTenantOCRModelByProvider
	t.Cleanup(func() {
		isUnlimitedOCRLayoutModelID = origProbe
		resolveModelConfig = origResolve
		resolveTenantOCRModelByProvider = origProvider
	})

	const layoutRef = "0123456789abcdef0123456789abcdef"
	probed := false
	isUnlimitedOCRLayoutModelID = func(_ context.Context, _ *gorm.DB, _, selector string) bool {
		probed = true
		return selector == layoutRef
	}
	resolvedRef := ""
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType, ref string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		resolvedRef = ref
		return nil, "", "", nil, 0, errors.New("stop after selector capture")
	}
	defaultProvider := ""
	resolveTenantOCRModelByProvider = func(_ context.Context, _ *gorm.DB, _ string, provider string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		defaultProvider = provider
		return nil, "", "", nil, 0, errors.New("tenant default UnlimitedOCR model selected")
	}

	setup := schema.ParserSetup{
		"parse_method":      "unlimited-ocr-2",
		"layout_recognizer": layoutRef,
	}
	_, handled, err := dispatchPDFBackend(
		t.Context(), nil, "sample.pdf", []byte("%PDF-1.4"),
		"tenant-1", setup,
	)
	if !handled {
		t.Fatal("handled=false: unified UnlimitedOCR engine must reach its dispatch branch")
	}
	if !probed {
		t.Fatal("layout_recognizer was not probed for an UnlimitedOCR instance while parse_method held the engine token")
	}
	if resolvedRef != layoutRef {
		t.Fatalf("dispatched model ref = %q, want layout_recognizer instance %q (default provider path used: %q)",
			resolvedRef, layoutRef, defaultProvider)
	}
	if err == nil {
		t.Fatal("expected the captured resolver error to stop the dispatch")
	}
}
