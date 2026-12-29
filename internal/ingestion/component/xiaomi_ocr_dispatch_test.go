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
	"time"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"

	"gorm.io/gorm"
)

type wholePageDispatchCase struct {
	provider        string
	parseMethod     string
	promptSubstring string
	wantThinking    bool
	responseBody    string
	wantCell0       string
}

var wholePageDispatchCases = []wholePageDispatchCase{
	{
		provider:        "XiaomiOCR",
		parseMethod:     "xiaomiocr",
		promptSubstring: "OTSL",
		wantThinking:    true,
		responseBody:    `{"choices":[{"finish_reason":"stop","message":{"content":"# Analysis\n\nMass is \\(mc^2\\).\n\n<fcel>A<fcel>B<nl><fcel>first\nsecond\n\n<fcel>\\(x+y\\)<nl>"}}]}`,
		wantCell0:       "first\nsecond",
	},
	{
		provider:        "OvisOCR2",
		parseMethod:     "ovisocr2",
		promptSubstring: "<table>...</table>",
		wantThinking:    false,
		responseBody:    `{"choices":[{"finish_reason":"stop","message":{"content":"# Analysis\n\nMass is \\(mc^2\\).\n\n<img src=\"images/bbox_10_20_200_300.jpg\" />\n\n<table><tr><td>A</td><td>B</td></tr><tr><td>first</td><td>\\(x+y\\)</td></tr></table>"}}]}`,
		wantCell0:       "first",
	},
}

func verifyWholePageDispatchRequest(t *testing.T, r *http.Request, tc wholePageDispatchCase) {
	t.Helper()
	if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-key-b" {
		t.Errorf("unexpected endpoint or authentication: %s", r.URL.Path)
		return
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
		Template map[string]bool `json:"chat_template_kwargs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Error(err)
		return
	}
	if req.Model != tc.provider+"-model" || len(req.Messages) != 1 || req.Messages[0].Role != "user" || len(req.Messages[0].Content) != 2 {
		t.Error("invalid OCR request")
		return
	}
	if tc.wantThinking {
		if thinking, ok := req.Template["enable_thinking"]; !ok || thinking {
			t.Error("expected enable_thinking=false")
		}
	}
	verifyWholePageDispatchContent(t, req.Messages[0].Content[0].Type, req.Messages[0].Content[0].Image.URL, req.Messages[0].Content[1].Type, req.Messages[0].Content[1].Text, tc.promptSubstring)
}

func verifyWholePageDispatchContent(t *testing.T, imgType, imgURL, textType, prompt, wantPrompt string) {
	t.Helper()
	b64, ok := strings.CutPrefix(imgURL, "data:image/png;base64,")
	if !ok || imgType != "image_url" || textType != "text" || !strings.Contains(prompt, wantPrompt) {
		t.Error("missing image or whole-page prompt")
		return
	}
	img, err := png.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(b64)))
	if err != nil || img.Width < 1 || img.Height < 1 || max(img.Width, img.Height) > 2048 {
		t.Errorf("bad raster size: %+v, %v", img, err)
	}
}

func isExpectedWholePageTable(td *entity.TableData, wantCell0 string) bool {
	return td.Page == 2 && len(td.Grid) == 2 && len(td.Grid[1]) == 2 &&
		td.Grid[1][0].Text == wantCell0 && td.Grid[1][1].Text == "$x+y$"
}

func assertWholePageSelectedResult(t *testing.T, res parser.ParseResult, wantCell0 string) {
	t.Helper()
	var heading, formula, table bool
	tableCount := 0
	for _, item := range res.JSON {
		fields := item.ToMap()
		if fields["page_number"] != 2 {
			t.Errorf("wrong source page: %v", fields)
		}
		text, _ := fields["text"].(string)
		heading = heading || strings.Contains(text, "Analysis")
		formula = formula || strings.Contains(text, "mc^2")
		if td, ok := fields["table"].(*entity.TableData); ok && td != nil {
			tableCount++
			table = isExpectedWholePageTable(td, wantCell0)
		}
	}
	if !heading || !formula || !table || tableCount != 1 || res.File["page_count"] != 3 {
		t.Fatalf("unexpected result: %+v, %v", res.JSON, res.File)
	}
}

func assertWholePageIndexedPage(t *testing.T, res parser.ParseResult, wantPage int) {
	t.Helper()
	docs, _, err := schema.ChunkDocsFromDocItem(res.JSON)
	if err != nil {
		t.Fatal(err)
	}
	chunks := schema.ChunkDocsToMaps(docs)
	if len(chunks) != len(res.JSON) {
		t.Fatalf("got %d chunks for %d parser items", len(chunks), len(res.JSON))
	}
	if _, err := indexdoc.ProcessChunksForPipeline(chunks, "doc", "fixture.pdf", time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	for _, chunk := range chunks {
		if pages, _ := chunk["page_num_int"].([]int); len(pages) != 1 || pages[0] != wantPage {
			t.Errorf("indexed pages = %v, want [%d] for %v", pages, wantPage, chunk)
		}
	}
}

func TestWholePageOCRPDFSelectedPage(t *testing.T) {
	for _, tc := range wholePageDispatchCases {
		t.Run(tc.provider, func(t *testing.T) {
			db, composite, _ := tenantPDFParserFixture(t, tc.provider)
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				verifyWholePageDispatchRequest(t, r, tc)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.responseBody))
			}))
			defer server.Close()
			setWholePageOCRFixtureEndpoint(t, db, server.URL)

			for _, sel := range []struct{ name, ref string }{{"model ID", "model-b"}, {"composite selector", composite}} {
				t.Run(sel.name, func(t *testing.T) {
					setup := schema.ParserSetup{
						"parse_method":      tc.parseMethod,
						"layout_recognizer": sel.ref,
						"pages":             []any{[]any{2, 2}},
					}
					res, handled, err := maybeDispatchPDFVision(t.Context(), db, utility.FileTypePDF, "fixture.pdf", makeTestPDF(3), map[string]any{"tenant_id": "tenant-1"}, map[string]schema.ParserSetup{"pdf": setup})
					if err != nil || !handled || res.Err != nil {
						t.Fatalf("handled=%v, err=%v, result=%v", handled, err, res.Err)
					}
					assertWholePageSelectedResult(t, res, tc.wantCell0)
					assertWholePageIndexedPage(t, res, 2)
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
		})
	}
}

func TestXiaomiOCRPDFPreservesSeparateTables(t *testing.T) {
	for _, tc := range []struct {
		name, markdown string
		wantItems      int
	}{
		{"adjacent", "<fcel>A\n\n<fcel>B<nl>", 2},
		{"with paragraph", "<fcel>A\n\nBetween tables.\n\n<fcel>B<nl>", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, composite, _ := tenantPDFParserFixture(t, "XiaomiOCR")
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = fmt.Fprintf(w, `{"choices":[{"finish_reason":"stop","message":{"content":%q}}]}`, tc.markdown)
			}))
			defer server.Close()
			setWholePageOCRFixtureEndpoint(t, db, server.URL)

			setups := map[string]schema.ParserSetup{
				"pdf": {"parse_method": "xiaomiocr", "layout_recognizer": composite},
			}
			inputs := map[string]any{"tenant_id": "tenant-1"}
			res, handled, err := maybeDispatchPDFVision(t.Context(), db, utility.FileTypePDF, "fixture.pdf", makeTestPDF(1), inputs, setups)
			if err != nil || !handled || res.Err != nil {
				t.Fatalf("handled=%v, err=%v, result=%v", handled, err, res.Err)
			}
			if len(res.JSON) != tc.wantItems {
				t.Fatalf("want %d items, got %+v", tc.wantItems, res.JSON)
			}
			if tc.wantItems == 3 {
				if text := res.JSON[1].ToMap()["text"]; text != "Between tables." {
					t.Fatalf("paragraph = %q, want %q", text, "Between tables.")
				}
			}
			for index, want := range map[int]string{0: "A", tc.wantItems - 1: "B"} {
				fields := res.JSON[index].ToMap()
				table, ok := fields["table"].(*entity.TableData)
				if !ok || table == nil || table.Page != 1 || len(table.Grid) != 1 ||
					len(table.Grid[0]) != 1 || table.Grid[0][0].Text != want {
					t.Errorf("item %d = %+v, want one cell containing %q on page 1", index, fields, want)
				}
			}
		})
	}
}

func setWholePageOCRFixtureEndpoint(t *testing.T, db *gorm.DB, serverURL string) {
	t.Helper()
	extra, _ := json.Marshal(map[string]string{"base_url": serverURL + "/v1"})
	if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-b").Update("extra", string(extra)).Error; err != nil {
		t.Fatal(err)
	}
}
