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
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"

	"gorm.io/gorm"
)

type ovisOCR3FakeDriver struct {
	modelModule.ModelDriver
	modelName string
	ocrConfig *modelModule.OCRConfig
}

func (d *ovisOCR3FakeDriver) Name() string { return "ovisocr3" }

func (d *ovisOCR3FakeDriver) OCRFile(_ context.Context, modelName *string, _ []byte, _ *string, _ *modelModule.APIConfig, ocrConfig *modelModule.OCRConfig, _ *common.ModelUsage) (*modelModule.OCRFileResponse, error) {
	d.modelName = *modelName
	d.ocrConfig = ocrConfig
	return &modelModule.OCRFileResponse{Pages: []modelModule.OCRPage{{
		Index:            0,
		KeepPagePosition: true,
		Blocks:           []modelModule.OCRBlock{{Text: "OvisOCR3 parsed text"}},
	}}}, nil
}

func TestOvisOCR3SelectedPDFDispatch(t *testing.T) {
	original := resolveModelConfig
	t.Cleanup(func() { resolveModelConfig = original })
	selected := "ATH-MaaS/OvisOCR3@default@OvisOCR3"
	driver := &ovisOCR3FakeDriver{}
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, tenantID string, modelType entity.ModelType, modelRef string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		if tenantID != "tenant-1" || modelType != entity.ModelTypeOCR || modelRef != selected {
			t.Fatalf("unexpected model resolution: tenant=%q type=%v ref=%q", tenantID, modelType, modelRef)
		}
		return driver, "ATH-MaaS/OvisOCR3", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := map[string]schema.ParserSetup{
		"pdf": {
			"parse_method":      "ovisocr3",
			"layout_recognizer": selected,
			"pages":             []any{[]any{2, 2}},
		},
	}
	result, handled, err := maybeDispatchPDFVision(t.Context(), nil, utility.FileTypePDF, "sample.pdf", []byte("%PDF-1.4"), map[string]any{"tenant_id": "tenant-1"}, setups)
	if err != nil || !handled || result.Err != nil {
		t.Fatalf("handled=%v err=%v result=%v", handled, err, result.Err)
	}
	if driver.modelName != "ATH-MaaS/OvisOCR3" {
		t.Fatalf("modelName=%q", driver.modelName)
	}
	if driver.ocrConfig == nil || !reflect.DeepEqual(driver.ocrConfig.Pages, [][]int{{2, 2}}) {
		t.Fatalf("ocrConfig=%+v", driver.ocrConfig)
	}
	if len(result.JSON) == 0 || !strings.Contains(result.JSON[0].ToMap()["text"].(string), "OvisOCR3 parsed text") {
		t.Fatalf("result=%+v", result.JSON)
	}
}

func TestOvisOCR3ProviderSelection(t *testing.T) {
	if got := defaultSelectedPDFOCRProvider(t.Context(), nil, "tenant", "ATH-MaaS/OvisOCR3@default@OvisOCR3"); got != "OvisOCR3" {
		t.Fatalf("selected provider=%q, want OvisOCR3", got)
	}
	_, handled, err := maybeDispatchTenantPDFParser(t.Context(), nil, "sample.pdf", []byte("%PDF-1.4"), "tenant", schema.ParserSetup{"parse_method": "ovisocr3"})
	if !handled || err == nil || !strings.Contains(err.Error(), "OvisOCR3 requires layout_recognizer") {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
}

func TestImageOCROvisOCR3(t *testing.T) {
	withSSRFBypass(t)
	hits := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-key-b" {
			t.Errorf("path=%q auth=%q", r.URL.Path, r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"Ovis image text"}}]}`)
	}))
	defer server.Close()
	db := seedImageOCRDB(t, "OvisOCR3", server.URL, server.URL+"/v1")
	setups := imageSwitchSetups(t, true)
	setups["image"]["parse_method"] = "paddleocr"
	setups["image"]["layout_recognizer"] = "model-b"
	res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), db, utility.FileTypeVISUAL,
		"invoice.png", picturePNG(t), map[string]any{"tenant_id": "tenant-1"}, setups, false, visionSettings{})
	if err != nil || !handled {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
	if hits == 0 || len(res.JSON) == 0 {
		t.Fatalf("hits=%d json=%+v", hits, res.JSON)
	}
	if got, _ := res.JSON[0].ToMap()["text"].(string); got != "Ovis image text" {
		t.Fatalf("text=%q", got)
	}
}
