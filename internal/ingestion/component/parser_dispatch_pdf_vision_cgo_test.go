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

package component

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/parser/parser"

	"gorm.io/gorm"
)

func TestDispatch_PDFVisionJSON_RealPDFFixture(t *testing.T) {
	origPromptLoader := pdfVisionPromptLoader
	origResolver := pdfVisionModelResolver
	origInvoker := pdfVisionChatInvoker
	t.Cleanup(func() {
		pdfVisionPromptLoader = origPromptLoader
		pdfVisionModelResolver = origResolver
		pdfVisionChatInvoker = origInvoker
	})

	pdfVisionPromptLoader = func(name string) (string, error) {
		return "Describe page {{ page }}.", nil
	}
	pdfVisionModelResolver = func(ctx context.Context, db *gorm.DB, tenantID string, modelID string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
		if tenantID != "tenant-vision" || modelID != "CustomVLM" {
			t.Fatalf("resolver got tenant/model %q/%q", tenantID, modelID)
		}
		return nil, "fixture-vlm", "", nil, nil
	}

	var callCount atomic.Int32
	pdfVisionChatInvoker = func(ctx context.Context, _ modelModule.ModelDriver, modelName string, messages []modelModule.Message, _ *modelModule.APIConfig) (*modelModule.ChatResponse, error) {
		if modelName != "fixture-vlm" {
			t.Fatalf("modelName = %q, want fixture-vlm", modelName)
		}
		callCount.Add(1)
		content, ok := messages[0].Content.([]interface{})
		if !ok || len(content) != 2 {
			t.Fatalf("messages[0].Content = %#v, want multimodal payload", messages[0].Content)
		}
		promptBlock, ok := content[0].(map[string]any)
		if !ok {
			t.Fatalf("prompt block = %T, want map[string]any", content[0])
		}
		prompt, _ := promptBlock["text"].(string)
		answer := "Recognized " + prompt + "\n\n--- Page ---"
		return &modelModule.ChatResponse{Answer: &answer}, nil
	}

	path := filepath.Join("..", "..", "..", "test", "benchmark", "test_docs", "Doc1.pdf")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}

	setups := defaultSetups()
	setups["pdf"]["parse_method"] = "CustomVLM"
	c := &ParserComponent{setups: setups}

	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"binary":    data,
		"file_type": "pdf",
		"name":      "Doc1.pdf",
		"tenant_id": "tenant-vision",
	})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}

	file, ok := out["file"].(map[string]any)
	if !ok {
		t.Fatalf("file metadata missing: %T", out["file"])
	}
	pageCount, ok := file["page_count"].(int)
	if !ok || pageCount < 1 {
		t.Fatalf("file.page_count = %#v, want positive int", file["page_count"])
	}
	if got := int(callCount.Load()); got != pageCount {
		t.Fatalf("vision call count = %d, want %d", got, pageCount)
	}

	jsonDocs, ok := out["json"].([]parser.DocItem)
	jsonItems := parser.ItemsToMaps(jsonDocs)
	if !ok || len(jsonItems) == 0 {
		t.Fatalf("json payload missing or empty: %T", out["json"])
	}
	if got, _ := jsonItems[0]["text"].(string); !strings.Contains(got, "Recognized Describe page 1.") {
		t.Fatalf("json[0].text = %q, want rendered vision answer", got)
	}
	if positions, ok := jsonItems[0]["_pdf_positions"].([][]any); !ok || len(positions) == 0 {
		t.Fatalf("json[0]._pdf_positions = %#v, want normalized page positions", jsonItems[0]["_pdf_positions"])
	}
}
