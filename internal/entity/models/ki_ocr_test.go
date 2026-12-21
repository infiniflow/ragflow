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

package models

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestKiOCRProviderConfigAndOCRFile(t *testing.T) {
	withSSRFBypass(t)

	if err := InitProviderManager(providerConfDir(t)); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}
	provider := GetProviderManager().FindProvider("Ki-OCR")
	if provider == nil {
		t.Fatal("Ki-OCR provider not found in conf/models")
	}
	if provider.ModelDriver == nil || provider.ModelDriver.Name() != "ki-ocr" {
		t.Fatalf("Ki-OCR ModelDriver=%T name=%v", provider.ModelDriver, provider.ModelDriver)
	}
	if len(provider.Models) != 1 || !provider.Models[0].ModelTypeMap["ocr"] {
		t.Fatalf("Ki-OCR models=%+v, want one ocr model", provider.Models)
	}

	var submitKey, pollKey, submittedFile, outputFormats string
	pollCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/parse/async":
			reader, err := r.MultipartReader()
			if err != nil {
				t.Errorf("MultipartReader: %v", err)
				return
			}
			for {
				part, err := reader.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Errorf("NextPart: %v", err)
					return
				}
				value, _ := io.ReadAll(part)
				switch part.FormName() {
				case "api_key":
					submitKey = string(value)
				case "file":
					submittedFile = part.FileName()
				case "output_formats":
					outputFormats = string(value)
				}
			}
			_, _ = w.Write([]byte(`{"code":0,"message":"accepted","data":{"task_id":"ki-task-1"}}`))
		case "/v1/parse/async_check":
			pollCalls++
			_ = r.ParseForm()
			pollKey = r.FormValue("api_key")
			if got := r.FormValue("task_id"); got != "ki-task-1" {
				t.Errorf("task_id = %q, want ki-task-1", got)
			}
			_, _ = w.Write([]byte(`{
				"code": 0,
				"message": "查询成功",
				"data": {
					"task_id": "ki-task-1",
					"status": "success",
					"result": {
						"file_name": "sample.pdf",
						"outputs": {
							"json": {
								"pages": [
									{
										"page_num": 0,
										"page_size": {"w": 1000, "h": 1400},
										"blocks": [
											{"type": "title", "title_level": 1, "content": "Ki-OCR Title", "bbox": [10, 20, 500, 60]},
											{"type": "text", "content": "Ki-OCR body.", "bbox": [10, 80, 500, 120]},
											{"type": "table", "content": "<table><tr><td>Cell</td></tr></table>", "bbox": [10, 150, 900, 300]},
											{"type": "blank", "content": "", "bbox": [0, 0, 10, 10]}
										]
									}
								]
							}
						}
					}
				}
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	baseURL := server.URL + "/v1"
	driver := provider.ModelDriver.NewInstance(map[string]string{"default": baseURL})
	if driver == nil || driver.Name() != "ki-ocr" {
		t.Fatalf("NewInstance driver=%v", driver)
	}
	modelName := "Ki-OCR"
	resp, err := driver.OCRFile(t.Context(), &modelName, []byte("%PDF-1.4\nKi-OCR test"), nil,
		&APIConfig{BaseURL: &baseURL}, nil, nil)
	if err != nil {
		t.Fatalf("OCRFile: %v", err)
	}
	if submitKey != "ki-ocr" || pollKey != "ki-ocr" {
		t.Fatalf("api_key submit/poll = %q/%q, want local fallback key", submitKey, pollKey)
	}
	if submittedFile != "document.pdf" || outputFormats != "json" {
		t.Fatalf("submit file/formats = %q/%q", submittedFile, outputFormats)
	}
	if resp == nil || resp.Text == nil {
		t.Fatal("OCRFile returned no text")
	}
	if got := *resp.Text; got == "" || !strings.Contains(got, "Ki-OCR Title") || !strings.Contains(got, "Ki-OCR body.") {
		t.Fatalf("text = %q, want Ki-OCR title and body", got)
	}
	if len(resp.Pages) != 1 {
		t.Fatalf("pages = %+v, want one page", resp.Pages)
	}
	page := resp.Pages[0]
	if page.Index != 0 || page.Width != 1000 || page.Height != 1400 {
		t.Fatalf("page = %+v, want index 0 1000x1400", page)
	}
	if len(page.Blocks) != 3 {
		t.Fatalf("blocks = %+v, want title/text/table", page.Blocks)
	}
	if page.Blocks[0].Label != "doc_title" || !reflect.DeepEqual(page.Blocks[0].BBox, []float64{10, 20, 500, 60}) {
		t.Fatalf("title block = %+v", page.Blocks[0])
	}

	before := pollCalls
	verifier, ok := any(driver).(interface {
		VerifyOCRConnection(context.Context, *APIConfig) error
	})
	if !ok {
		t.Fatal("Ki-OCR driver does not implement VerifyOCRConnection")
	}
	if err := verifier.VerifyOCRConnection(t.Context(), &APIConfig{BaseURL: &baseURL}); err != nil {
		t.Fatalf("VerifyOCRConnection: %v", err)
	}
	if pollCalls != before {
		t.Fatalf("verification polled the task %d time(s), want 0", pollCalls-before)
	}
}
