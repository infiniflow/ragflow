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
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"

	"gorm.io/gorm"
)

func TestOvisOCR2PDFDispatch(t *testing.T) {
	db, composite, _ := tenantPDFParserFixture(t, "OvisOCR2")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-key-b" {
			t.Errorf("unexpected endpoint or authentication: %s %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		var req struct {
			Model    string
			Messages []struct {
				Role    string
				Content []struct {
					Type, Text string
					Image      struct{ URL string } `json:"image_url"`
				}
			}
			Template  map[string]bool `json:"chat_template_kwargs"`
			MaxTokens int             `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		thinking, ok := req.Template["enable_thinking"]
		if req.Model != "OvisOCR2-model" || !ok || thinking || req.MaxTokens < 8192 ||
			len(req.Messages) != 1 || req.Messages[0].Role != "user" || len(req.Messages[0].Content) != 2 {
			t.Error("invalid OvisOCR2 request")
			return
		}
		content := req.Messages[0].Content
		b64, ok := strings.CutPrefix(content[0].Image.URL, "data:image/png;base64,")
		if !ok || content[0].Type != "image_url" || content[1].Type != "text" ||
			!strings.Contains(content[1].Text, "natural human reading order") ||
			!strings.Contains(content[1].Text, "<table>") {
			t.Error("missing page image or OvisOCR2 prompt")
			return
		}
		img, err := png.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(b64)))
		if err != nil || img.Width < 1 || img.Height < 1 || max(img.Width, img.Height) > 2880 {
			t.Errorf("bad raster size: %+v, %v", img, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"content":"# Ovis Heading\n\nMass is $E=mc^2$.\n\n<img src=\"images/bbox_1_2_3_4.jpg\" />\n\n<table><tr><td>A</td><td>B</td></tr></table>"}}],"usage":{"prompt_tokens":11,"completion_tokens":7,"total_tokens":18}}`))
	}))
	defer server.Close()
	setOvisOCR2FixtureEndpoint(t, db, server.URL)

	for _, tc := range []struct{ name, ref string }{{"model ID", "model-b"}, {"composite selector", composite}} {
		t.Run(tc.name, func(t *testing.T) {
			setup := schema.ParserSetup{
				"parse_method":      "ovisocr2",
				"layout_recognizer": tc.ref,
				"pages":             []any{[]any{2, 2}},
			}
			res, handled, err := maybeDispatchPDFVision(t.Context(), db, utility.FileTypePDF, "fixture.pdf", makeTestPDF(3), map[string]any{"tenant_id": "tenant-1"}, map[string]schema.ParserSetup{"pdf": setup})
			if err != nil || !handled || res.Err != nil {
				t.Fatalf("handled=%v, err=%v, result=%v", handled, err, res.Err)
			}
			var heading, formula, table bool
			for _, item := range res.JSON {
				fields := item.ToMap()
				if fields["page_number"] != 2 {
					t.Errorf("wrong source page: %v", fields)
				}
				text, _ := fields["text"].(string)
				heading = heading || strings.Contains(text, "Ovis Heading")
				formula = formula || strings.Contains(text, "E=mc^2")
				if strings.Contains(text, "bbox_") {
					t.Errorf("visual region tag leaked into text: %q", text)
				}
				if td, ok := fields["table"].(*entity.TableData); ok && td != nil && td.Page == 2 && len(td.Grid) == 1 && len(td.Grid[0]) == 2 {
					table = td.Grid[0][0].Text == "A" && td.Grid[0][1].Text == "B"
				}
			}
			if !heading || !formula || !table || res.File["page_count"] != 3 {
				t.Fatalf("unexpected result: %+v, %v", res.JSON, res.File)
			}
		})
	}
	t.Run("DeepDoc engine takes precedence", func(t *testing.T) {
		setup := schema.ParserSetup{"parse_method": "deepdoc", "layout_recognizer": composite}
		_, handled, err := maybeDispatchPDFVision(t.Context(), db, utility.FileTypePDF, "fixture.pdf", makeTestPDF(3), map[string]any{"tenant_id": "tenant-1"}, map[string]schema.ParserSetup{"pdf": setup})
		if handled || err != nil {
			t.Fatalf("DeepDoc must bypass external OCR: handled=%v, err=%v", handled, err)
		}
	})
	if calls.Load() != 2 {
		t.Fatalf("sent %d pages, want one per invocation", calls.Load())
	}
}

func TestOvisOCR2ImageOCR(t *testing.T) {
	withSSRFBypass(t)
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		var req struct {
			Messages []struct {
				Content []struct {
					Type, Text string
					Image      struct{ URL string } `json:"image_url"`
				}
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		if len(req.Messages) != 1 || len(req.Messages[0].Content) != 2 ||
			!strings.HasPrefix(req.Messages[0].Content[0].Image.URL, "data:image/png;base64,") {
			t.Error("invalid image OCR request")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"Ovis image text"}}]}`)
	}))
	defer server.Close()
	db := seedImageOCRDB(t, "OvisOCR2", server.URL, server.URL)
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-b").Update("extra", fmt.Sprintf(`{"base_url":%q}`, server.URL+"/v1")).Error; err != nil {
		t.Fatal(err)
	}
	setups := imageSwitchSetups(t, true)
	setups["image"]["parse_method"] = "paddleocr"
	setups["image"]["layout_recognizer"] = "model-b"
	res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), db, utility.FileTypeVISUAL, "invoice.png", picturePNG(t), map[string]any{"tenant_id": "tenant-1"}, setups, false, visionSettings{})
	if err != nil || !handled || hits.Load() != 1 || len(res.JSON) == 0 {
		t.Fatalf("handled=%v err=%v hits=%d result=%+v", handled, err, hits.Load(), res)
	}
	if got, _ := res.JSON[0].ToMap()["text"].(string); got != "Ovis image text" {
		t.Fatalf("OCR text = %q", got)
	}
}

func setOvisOCR2FixtureEndpoint(t *testing.T, db *gorm.DB, serverURL string) {
	t.Helper()
	extra, _ := json.Marshal(map[string]string{"base_url": serverURL + "/v1"})
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-b").Update("extra", string(extra)).Error; err != nil {
		t.Fatal(err)
	}
}
