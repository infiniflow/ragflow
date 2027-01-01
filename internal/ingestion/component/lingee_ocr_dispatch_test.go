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
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

func lingeeOCRTestResponse(markdown string) string {
	body, _ := json.Marshal(map[string]any{
		"code":     0,
		"message":  "任务成功",
		"warnings": []string{},
		"data": map[string]any{
			"task_id": "lingee-dispatch",
			"error":   nil,
			"result": map[string]any{
				"file_name": "fixture.pdf",
				"outputs":   map[string]any{"markdown": markdown},
			},
			"metadata": map[string]any{"page_num": 3},
		},
	})
	return string(body)
}

func TestLingeeOCRPDFSelectedPage(t *testing.T) {
	db, composite, _ := tenantPDFParserFixture(t, "Lingee-OCR")
	var calls atomic.Int32

	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/parse/sync" {
			t.Errorf("request = %s %s, want POST /v1/parse/sync", r.Method, r.URL.Path)
		}
		if r.FormValue("api_key") != "fixture-key-b" || r.FormValue("output_formats") != "markdown" {
			t.Errorf("form api_key=%q output_formats=%q", r.FormValue("api_key"), r.FormValue("output_formats"))
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		defer file.Close()
		config, err := png.DecodeConfig(file)
		if err != nil || header.Filename != "document.png" {
			t.Errorf("expected a rendered page, got %q: %v", header.Filename, err)
		} else if config.Width != 625 || config.Height != 833 {
			t.Errorf("page 2 raster = %dx%d, want 625x833", config.Width, config.Height)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, lingeeOCRTestResponse("# Invoice\n\n<table><tr><td>Qty</td></tr><tr><td>12</td></tr></table>"))
	}))
	defer server.Close()
	trustLingeeOCRTestServer(t, server)
	setPageOCRFixtureEndpoint(t, db, server.URL)

	pdf := makeTestPDFWithPageSizes([][2]int{{612, 792}, {300, 400}, {500, 600}})
	for _, ref := range []string{"model-b", composite} {
		setup := schema.ParserSetup{"parse_method": "lingee-ocr", "layout_recognizer": ref, "pages": []any{[]any{2, 2}}}
		res, handled, err := maybeDispatchPDFVision(t.Context(), db, utility.FileTypePDF, "file.pdf", pdf, map[string]any{"tenant_id": "tenant-1"}, map[string]schema.ParserSetup{"pdf": setup})
		if !handled || err != nil || res.Err != nil {
			t.Fatalf("ref %s: handled=%v err=%v result=%v", ref, handled, err, res.Err)
		}
		checkOvisOCR3Invoice(t, res)
	}
	if calls.Load() != 2 {
		t.Errorf("sent %d parse requests, want one per selector", calls.Load())
	}
}

func TestLingeeOCRImageDispatch(t *testing.T) {
	withSSRFBypass(t)
	var hits atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v1/parse/sync" {
			t.Errorf("path = %q, want /v1/parse/sync", r.URL.Path)
		}
		if r.FormValue("api_key") != "fixture-key-b" || r.FormValue("output_formats") != "markdown" {
			t.Errorf("form api_key=%q output_formats=%q", r.FormValue("api_key"), r.FormValue("output_formats"))
		}
		if _, _, err := r.FormFile("file"); err != nil {
			t.Errorf("FormFile: %v", err)
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, lingeeOCRTestResponse("Lingee image text"))
	}))
	defer server.Close()
	trustLingeeOCRTestServer(t, server)
	decoy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unselected instance was called: %s", r.URL.Path)
		http.Error(w, "wrong instance", http.StatusBadRequest)
	}))
	defer decoy.Close()

	db := seedImageOCRDB(t, "Lingee-OCR", decoy.URL, server.URL)
	setups := imageSwitchSetups(t, true)
	setups["image"]["parse_method"] = "paddleocr"
	setups["image"]["layout_recognizer"] = "model-b"
	res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), db, utility.FileTypeVISUAL,
		"invoice.png", picturePNG(t), map[string]any{"tenant_id": "tenant-1"}, setups, false, visionSettings{})
	if err != nil || !handled || hits.Load() != 1 {
		t.Fatalf("handled=%v err=%v hits=%d", handled, err, hits.Load())
	}
	if len(res.JSON) == 0 || !strings.Contains(res.JSON[0].ToMap()["text"].(string), "Lingee image text") {
		t.Fatalf("unexpected parse result: %+v", res.JSON)
	}
}

func TestLingeeOCRFailoverClassification(t *testing.T) {
	withSSRFBypass(t)
	model := "Lingee-OCR"
	for _, tc := range []struct {
		code      int
		wantRetry bool
	}{
		{code: 1133, wantRetry: false},
		{code: 1137, wantRetry: true},
		{code: 1101, wantRetry: true},
		{code: 1124, wantRetry: true},
	} {
		t.Run(fmt.Sprint(tc.code), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = fmt.Fprintf(w, `{"code":%d,"message":"fixture failure","data":null}`, tc.code)
			}))
			defer server.Close()
			driver := modelModule.NewLingeeOCRModel(map[string]string{"default": server.URL}, modelModule.URLSuffix{OCR: "parse/sync"})
			_, err := driver.OCRFile(t.Context(), &model, picturePNG(t), nil, &modelModule.APIConfig{}, nil, nil)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("code %d", tc.code)) {
				t.Fatalf("error = %v, want code %d", err, tc.code)
			}
			if got := ocrFailoverCanRetry(err); got != tc.wantRetry {
				t.Fatalf("ocrFailoverCanRetry = %v, want %v", got, tc.wantRetry)
			}
		})
	}
}
