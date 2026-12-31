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
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"

	"gorm.io/gorm"
)

func TestUnlimitedOCRPDFInstance(t *testing.T) {
	const provider = "Unlimited-OCR-2"
	t.Setenv(common.EnvUnlimitedOCRServerURL, "")
	t.Setenv(common.EnvUnlimitedOCRAPIServer, "")
	db, _, _ := tenantPDFParserFixture(t, provider)
	// Stop after the first request. Selecting both instances makes the test
	// independent of which one a provider-only lookup would pick.
	requests := make(chan string, 4)
	for _, id := range []string{"a", "b"} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer fixture-key-"+id {
				t.Errorf("wrong credential for instance %s", id)
			}
			requests <- id
			http.Error(w, "route observed", http.StatusBadRequest)
		}))
		t.Cleanup(server.Close)
		config := map[string]any{"extra": fmt.Sprintf(`{"base_url":%q}`, server.URL)}
		if id == "a" {
			config = map[string]any{"extra": "{}", "api_key": fmt.Sprintf(`{"unlimited_ocr_apiserver":%q,"unlimited_ocr_api_key":"fixture-key-a"}`, server.URL)}
		}
		if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-"+id).Updates(config).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"a", "b"} {
		ref := "model-" + id
		composite := provider + "-model@" + id + "@" + provider
		for _, setup := range []schema.ParserSetup{
			{keyParseMethod: "unlimited-ocr-2", keyLayoutRecognizer: ref},
			{keyParseMethod: "unlimited_ocr", keyLayoutRecognizer: ref},
			{keyParseMethod: "Unlimited-OCR", keyLayoutRecognizer: ref},
			{keyParseMethod: "unlimited-ocr-2", keyLayoutRecognizer: composite},
			{keyParseMethod: provider + "-model@" + id + "@unlimited_ocr"},
			{keyParseMethod: provider + "-model@a@" + provider, keyLayoutRecognizer: ref},
			{keyLayoutRecognizer: ref},
			{keyParseMethod: ref},
			{keyParseMethod: composite},
			{keyLayoutRecognizer: composite},
		} {
			_, handled, err := dispatchSinglePDF(t.Context(), db, "sample.pdf", []byte("pdf"), "tenant-1", setup)
			if !handled || len(requests) != 1 {
				t.Fatalf("%v: handled=%v, requests=%d, err=%v", setup, handled, len(requests), err)
			}
			if got := <-requests; got != id {
				t.Errorf("%v: sent to instance %s, want %s", setup, got, id)
			}
		}
	}
}

func TestUnlimitedOCRPDFEndpointPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name, ref, token, setup, env, want string
	}{
		{"engine uses setup", "", "", "/setup", "/env", "/setup"},
		{"engine uses environment", "", "", "", "/env", "/env"},
		{"tenant credential uses environment", "", "key-b", "/setup", "/env", "/env"},
		{"tenant credential requires trusted URL", "", "key-b", "/setup", "", ""},
		{"explicit instance uses its own URL", "model-b", "key-b", "/setup", "/env", "/instance"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _, _ := tenantPDFParserFixture(t, "Unlimited-OCR-2")
			if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-a").Update("status", "disabled").Error; err != nil {
				t.Fatal(err)
			}
			requests := make(chan pdfParserRequest, 4)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- pdfParserRequest{Path: r.URL.Path, Authorization: r.Header.Get("Authorization")}
				http.Error(w, "route observed", http.StatusBadRequest)
			}))
			t.Cleanup(server.Close)
			url := func(path string) string {
				if path == "" {
					return ""
				}
				return server.URL + path
			}
			t.Setenv(common.EnvUnlimitedOCRServerURL, url(tc.env))
			t.Setenv(common.EnvUnlimitedOCRAPIServer, "")
			key := fmt.Sprintf(`{"unlimited_ocr_apiserver":%q,"unlimited_ocr_api_key":%q}`, url("/instance"), tc.token)
			if err := db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-b").Updates(map[string]any{"extra": "{}", "api_key": key}).Error; err != nil {
				t.Fatal(err)
			}
			setup := schema.ParserSetup{keyParseMethod: "unlimited-ocr-2", "unlimited_ocr_server_url": url(tc.setup)}
			if tc.ref != "" {
				setup[keyLayoutRecognizer] = tc.ref
			}
			_, handled, err := dispatchSinglePDF(t.Context(), db, "sample.pdf", makeTestPDF(1), "tenant-1", setup)
			assertUnlimitedOCREndpoint(t, requests, handled, err, tc.want, tc.token)
		})
	}
}

func assertUnlimitedOCREndpoint(t *testing.T, requests <-chan pdfParserRequest, handled bool, err error, want, token string) {
	t.Helper()
	if want == "" {
		if !handled || err == nil || !strings.Contains(err.Error(), "tenant credential requires a server URL") || len(requests) != 0 {
			t.Fatalf("handled=%v, requests=%d, err=%v", handled, len(requests), err)
		}
		return
	}
	if !handled || len(requests) != 1 {
		t.Fatalf("handled=%v, requests=%d, err=%v", handled, len(requests), err)
	}
	wantAuth := ""
	if token != "" {
		wantAuth = "Bearer " + token
	}
	if got := <-requests; got.Path != want+"/file_parse" || got.Authorization != wantAuth {
		t.Errorf("got %s with %q, want %s/file_parse with %q", got.Path, got.Authorization, want, wantAuth)
	}
}

func TestUnlimitedOCRPDFRejectsInvalidSelection(t *testing.T) {
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("invalid selection reached fallback endpoint")
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(fallback.Close)
	t.Setenv(common.EnvUnlimitedOCRServerURL, fallback.URL)
	for _, tc := range []struct {
		name, tenant, provider string
		mutate                 func(*gorm.DB) error
	}{
		{"wrong tenant", "tenant-2", "Unlimited-OCR-2", nil},
		{"different owner", "tenant-1", "Unlimited-OCR-2", func(db *gorm.DB) error {
			return db.Model(&entity.TenantModelProvider{}).Where("id = ?", "provider").Update("user_id", "other").Error
		}},
		{"missing tenant", "", "Unlimited-OCR-2", nil},
		{"other parser", "tenant-1", "SoMark", nil},
		{"other OCR", "tenant-1", "MonkeyOCRv2", nil},
		{"PaddleOCR", "tenant-1", "PaddleOCR.local", nil},
		{"OvisOCR3", "tenant-1", "OvisOCR3", nil},
		{"disabled model", "tenant-1", "Unlimited-OCR-2", func(db *gorm.DB) error {
			return db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("status", "disabled").Error
		}},
		{"invalid model settings", "tenant-1", "Unlimited-OCR-2", func(db *gorm.DB) error {
			return db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("extra", "[]").Error
		}},
		{"wrong type", "tenant-1", "Unlimited-OCR-2", func(db *gorm.DB) error {
			return db.Model(&entity.TenantModel{}).Where("id = ?", "model-b").Update("model_type", int(entity.ModelTypeImage2Text)).Error
		}},
		{"inactive instance", "tenant-1", "Unlimited-OCR-2", func(db *gorm.DB) error {
			return db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-b").Update("status", "inactive").Error
		}},
		{"foreign instance", "tenant-1", "Unlimited-OCR-2", func(db *gorm.DB) error {
			return db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-b").Update("provider_id", "other").Error
		}},
		{"no endpoint", "tenant-1", "Unlimited-OCR-2", func(db *gorm.DB) error {
			return db.Model(&entity.TenantModelInstance{}).Where("id = ?", "instance-b").Update("extra", "{}").Error
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, composite, requests := tenantPDFParserFixture(t, tc.provider)
			if tc.mutate != nil {
				if err := tc.mutate(db); err != nil {
					t.Fatal(err)
				}
			}
			for _, ref := range []string{"model-b", composite} {
				setup := schema.ParserSetup{keyParseMethod: "unlimited-ocr-2", keyLayoutRecognizer: ref}
				_, handled, err := dispatchSinglePDF(t.Context(), db, "sample.pdf", []byte("pdf"), tc.tenant, setup)
				if !handled || err == nil || len(requests) != 0 {
					t.Fatalf("ref=%s: handled=%v err=%v requests=%d", ref, handled, err, len(requests))
				}
			}
		})
	}
}

func TestPageOCRRejectsUnlimitedOCRSelectors(t *testing.T) {
	db, composite, requests := tenantPDFParserFixture(t, "Unlimited-OCR-2")
	pdf := makeTestPDF(1)
	for _, engine := range []string{"OvisOCR3", "XiaomiOCR"} {
		for _, ref := range []string{"model-b", composite} {
			setup := schema.ParserSetup{keyParseMethod: strings.ToLower(engine), keyLayoutRecognizer: ref}
			_, handled, err := dispatchSinglePDF(t.Context(), db, "sample.pdf", pdf, "tenant-1", setup)
			if !handled || err == nil || !strings.Contains(err.Error(), "requires a "+engine+" OCR model") || len(requests) != 0 {
				t.Fatalf("%s with %q: handled=%v err=%v requests=%d", engine, ref, handled, err, len(requests))
			}
		}
	}
}

func TestUnlimitedOCRPDFExplicitSelector(t *testing.T) {
	const group = "gp-11111111111111111111111111111111"
	setup := schema.ParserSetup{keyParseMethod: "unlimited-ocr-2", keyLayoutRecognizer: group}
	sel := selectDedicatedBackend(t.Context(), nil, "tenant-1", setup)
	if sel == nil || sel.backend.name != "unlimited-ocr-2" || sel.modelRef != group {
		t.Fatalf("group selection lost: %+v", sel)
	}
	setup[keyLayoutRecognizer] = "unlimited_ocr"
	if got := selectDedicatedBackend(t.Context(), nil, "", setup); got == nil || got.modelRef != "" {
		t.Fatalf("repeated engine name selected an instance: %+v", got)
	}
	db, _, requests := tenantPDFParserFixture(t, "Unlimited-OCR-2")
	// A catalog entry alone must not resurrect a deleted tenant model.
	for _, ref := range []any{
		"missing",
		"Unlimited-OCR-2@b@Unlimited-OCR-2",
		"Unlimited-OCR-2-model@Unlimited-OCR-2", // No default instance.
		[]string{"model-b"},
	} {
		setup[keyLayoutRecognizer] = ref
		_, handled, err := dispatchSinglePDF(t.Context(), db, "sample.pdf", []byte("pdf"), "tenant-1", setup)
		if !handled || err == nil || len(requests) != 0 {
			t.Fatalf("ref=%v: handled=%v err=%v requests=%d", ref, handled, err, len(requests))
		}
	}
}

func TestDispatchUnlimitedOCR2PDFEndToEnd(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file_parse":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    0,
				"msg":     "Task accepted",
				"task_id": "test_task_123",
				"data": map[string]any{
					"task_id": "test_task_123",
				},
			})
		case "/tasks/test_task_123/result":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":  0,
				"msg":   "success",
				"state": "done",
				"results": map[string]any{
					"test.pdf": map[string]any{
						"md_content": "# Unlimited-OCR-2 Result\n\nRecognized text content from Baidu Unlimited-OCR-2.",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	setup := schema.ParserSetup{
		"unlimited_ocr_server_url": mockServer.URL,
	}

	result, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		nil,
		"test.pdf",
		[]byte("%PDF-1.4 test"),
		"",
		setup,
		"",
	)
	if err != nil {
		t.Fatalf("dispatchUnlimitedOCR2PDF: %v", err)
	}
	if result.Err != nil {
		t.Fatalf("result error: %v", result.Err)
	}
	if len(result.JSON) == 0 {
		t.Fatalf("expected non-empty JSON items in result")
	}

	found := false
	for _, it := range result.JSON {
		m := it.ToMap()
		if text, ok := m["text"].(string); ok && strings.Contains(text, "Unlimited-OCR-2 Result") {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("expected parsed items to contain 'Unlimited-OCR-2 Result', got items: %#v", result.JSON)
	}
}

func TestDispatchUnlimitedOCR2PDF_ExplicitModelRefError(t *testing.T) {
	db, _, _ := tenantPDFParserFixture(t, "Unlimited-OCR-2")
	disabled := errors.New("model disabled or not found")
	origResolver := resolveModelConfig
	t.Cleanup(func() { resolveModelConfig = origResolver })

	resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType, _ string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return nil, "", "", nil, 0, disabled
	}

	setup := schema.ParserSetup{
		"unlimited_ocr_server_url": "http://127.0.0.1:18000",
	}

	_, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		db,
		"test.pdf",
		[]byte("%PDF-1.4 test"),
		"tenant-1",
		setup,
		"explicit-model-id",
	)
	if !errors.Is(err, disabled) {
		t.Fatalf("expected model resolution error, got %v", err)
	}
}

func TestDispatchUnlimitedOCR2PDF_AuthFailureStopsPolling(t *testing.T) {
	callCount := 0
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file_parse":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    0,
				"msg":     "Task accepted",
				"task_id": "test_auth_fail",
			})
		case "/tasks/test_auth_fail/result":
			callCount++
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":401,"msg":"unauthorized"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	setup := schema.ParserSetup{
		"unlimited_ocr_server_url": mockServer.URL,
	}

	start := time.Now()
	_, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		nil,
		"test.pdf",
		[]byte("%PDF-1.4 test"),
		"",
		setup,
		"",
	)
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected error on 401, got nil")
	}
	if !errors.Is(err, modelModule.ErrTaskAuthorization) {
		t.Fatalf("expected ErrTaskAuthorization, got: %v", err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("polling took %s, expected immediate return on 401", elapsed)
	}
	if callCount > 2 {
		t.Fatalf("ShowTask called %d times, expected immediate stop", callCount)
	}
}

func TestDispatchUnlimitedOCR2PDF_WithContentListVisualGrounding(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file_parse":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    0,
				"msg":     "Task accepted",
				"task_id": "task_grounding",
				"data": map[string]any{
					"task_id": "task_grounding",
				},
			})
		case "/tasks/task_grounding/result":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":  0,
				"msg":   "success",
				"state": "done",
				"results": map[string]any{
					"grounding.pdf": map[string]any{
						"md_content": "# Grounding Title\n\nGrounding paragraph.\n\n| Col 1 | Col 2 |\n| --- | --- |\n| Cell 1 | Cell 2 |",
						"content_list": []map[string]any{
							{
								"type":     "title",
								"text":     "Grounding Title",
								"page_idx": 0,
								"bbox":     []float64{100, 100, 800, 200},
							},
							{
								"type":     "text",
								"text":     "Grounding paragraph.",
								"page_idx": 0,
								"bbox":     []float64{100, 220, 800, 400},
							},
							{
								"type":       "table",
								"table_body": "<table><tr><td>Col 1</td><td>Col 2</td></tr></table>",
								"page_idx":   0,
								"bbox":       []float64{100, 420, 800, 700},
							},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	setup := schema.ParserSetup{
		"unlimited_ocr_server_url": mockServer.URL,
	}

	pdfPath := filepath.Join("..", "..", "deepdoc", "parser", "pdf", "pdfium", "testdata", "page_sizes.pdf")
	pdfBinary, err := os.ReadFile(pdfPath)
	if err != nil {
		pdfBinary = []byte("%PDF-1.4 test")
	}

	result, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		nil,
		"grounding.pdf",
		pdfBinary,
		"",
		setup,
		"",
	)
	if err != nil {
		t.Fatalf("dispatchUnlimitedOCR2PDF with visual grounding: %v", err)
	}
	if result.Err != nil {
		t.Fatalf("result error: %v", result.Err)
	}
	if len(result.JSON) < 3 {
		t.Fatalf("expected at least 3 structured items, got %d", len(result.JSON))
	}

	sizes, pageSizesErr := mineruPageSizes(context.Background(), pdfBinary)
	titleFound := false
	tableFound := false
	for _, it := range result.JSON {
		m := it.ToMap()
		layout, _ := m["layout"].(string)
		if layout == "title" || layout == "heading" {
			titleFound = true
			text, _ := m["text"].(string)
			stripped := strings.TrimSpace(strings.TrimLeft(text, "# "))
			if stripped != "Grounding Title" {
				t.Errorf("expected title text 'Grounding Title', got %q", text)
			}
			if lvl, _ := m["heading_level"].(int); lvl != 1 {
				t.Errorf("expected heading_level 1, got %v", m["heading_level"])
			}
			if pageNo, _ := m["page_number"].(int); pageNo != 1 {
				t.Errorf("expected page_number 1, got %v", pageNo)
			}
			if pageSizesErr == nil && len(sizes) > 0 {
				posRaw, ok := m["positions"].([][]any)
				if !ok || len(posRaw) == 0 {
					t.Fatalf("expected positions in title under CGO, got %#v", m["positions"])
				}
				row := posRaw[0]
				if len(row) != 5 {
					t.Fatalf("expected 5-element position row, got %#v", row)
				}
				if page, _ := row[0].(int); page != 1 {
					t.Errorf("expected position page 1, got %v", page)
				}
				left, _ := row[1].(float64)
				right, _ := row[2].(float64)
				top, _ := row[3].(float64)
				bottom, _ := row[4].(float64)
				if math.Abs(left-59.55) > 1e-2 || math.Abs(right-476.4) > 1e-2 || math.Abs(top-84.2) > 1e-2 || math.Abs(bottom-168.4) > 1e-2 {
					t.Errorf("unexpected visual grounding positions: %v, want approx [1 59.55 476.4 84.2 168.4]", row)
				}
			} else {
				// Non-CGO environment: verify positions are cleanly omitted without failure
				if _, ok := m["positions"]; ok {
					t.Errorf("expected no positions without CGO page sizes, got %#v", m["positions"])
				}
			}
		}
		if layout == "table" || m["doc_type_kwd"] == "table" {
			tableFound = true
		}
	}

	if !titleFound {
		t.Errorf("expected title item in parsed JSON")
	}
	if !tableFound {
		t.Errorf("expected table item in parsed JSON")
	}
}

func TestDispatchUnlimitedOCR2PDF_CrossPageTablePreserved(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file_parse":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    0,
				"msg":     "Task accepted",
				"task_id": "task_crosspage",
				"data": map[string]any{
					"task_id": "task_crosspage",
				},
			})
		case "/tasks/task_crosspage/result":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":  0,
				"msg":   "success",
				"state": "done",
				"results": map[string]any{
					"report.pdf": map[string]any{
						"md_content": "# Financial Report\n\nExecutive summary of quarterly earnings.\n\n| Quarter | Revenue | Profit | Margin |\n| --- | --- | --- | --- |\n| Q1 | 100M | 20M | 20% |\n| Q2 | 120M | 25M | 20.8% |\n| Q3 | 140M | 30M | 21.4% |\n| Q4 | 160M | 35M | 21.9% |",
						"content_list": []map[string]any{
							{
								"type":     "title",
								"text":     "Financial Report",
								"page_idx": 0,
								"bbox":     []float64{100, 100, 800, 150},
							},
							{
								"type":     "text",
								"text":     "Executive summary of quarterly earnings.",
								"page_idx": 0,
								"bbox":     []float64{100, 160, 800, 220},
							},
							{
								"type":       "table",
								"table_body": "<table><tr><th>Quarter</th><th>Revenue</th><th>Profit</th><th>Margin</th></tr><tr><td>Q1</td><td>100M</td><td>20M</td><td>20%</td></tr><tr><td>Q2</td><td>120M</td><td>25M</td><td>20.8%</td></tr></table>",
								"page_idx":   0,
								"bbox":       []float64{100, 240, 800, 700},
							},
							{
								"type":       "append_table",
								"table_body": "<table><tr><td>Q3</td><td>140M</td><td>30M</td><td>21.4%</td></tr><tr><td>Q4</td><td>160M</td><td>35M</td><td>21.9%</td></tr></table>",
								"page_idx":   1,
								"bbox":       []float64{100, 100, 800, 500},
							},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	setup := schema.ParserSetup{
		"unlimited_ocr_server_url": mockServer.URL,
	}

	pdfPath := filepath.Join("..", "..", "deepdoc", "parser", "pdf", "pdfium", "testdata", "page_sizes.pdf")
	pdfBinary, err := os.ReadFile(pdfPath)
	if err != nil {
		pdfBinary = []byte("%PDF-1.4 test")
	}

	result, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		nil,
		"report.pdf",
		pdfBinary,
		"",
		setup,
		"",
	)
	if err != nil {
		t.Fatalf("dispatchUnlimitedOCR2PDF: %v", err)
	}
	if result.Err != nil {
		t.Fatalf("result error: %v", result.Err)
	}

	// Verify page count extracted from multi-page content_list
	if pageCount, ok := result.File["page_count"].(int); !ok || pageCount != 2 {
		t.Errorf("expected page_count 2, got %v", result.File["page_count"])
	}

	// Verify single table item in parsed JSON despite 2 table entries in content_list
	tableCount := 0
	var tableItem map[string]any
	for _, it := range result.JSON {
		m := it.ToMap()
		if m["doc_type_kwd"] == "table" || m["layout"] == "table" {
			tableCount++
			tableItem = m
		}
		if layout, _ := m["layout"].(string); layout == "title" || layout == "heading" {
			if lvl, _ := m["heading_level"].(int); lvl != 1 {
				t.Errorf("expected title heading_level 1, got %v", m["heading_level"])
			}
		}
	}
	if tableCount != 1 {
		t.Fatalf("expected exactly 1 merged table item, got %d", tableCount)
	}

	// Verify table has positions spanning both pages when page sizes are available
	sizes, pageSizesErr := mineruPageSizes(context.Background(), pdfBinary)
	if pageSizesErr == nil && len(sizes) > 0 {
		posRaw, ok := tableItem["_pdf_positions"].([][]any)
		if !ok || len(posRaw) < 2 {
			t.Fatalf("expected at least 2 position rows for cross-page table, got %#v", tableItem["_pdf_positions"])
		}
		pagesSeen := map[int]bool{}
		for _, row := range posRaw {
			if p, ok := row[0].(int); ok {
				pagesSeen[p] = true
			}
		}
		if !pagesSeen[1] || !pagesSeen[2] {
			t.Errorf("expected positions on both page 1 and page 2, got pages: %v", pagesSeen)
		}
	}
}

func TestDispatchUnlimitedOCR2PDF_StackedTablesPreserved(t *testing.T) {
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file_parse":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    0,
				"msg":     "Task accepted",
				"task_id": "task_stacked",
				"data": map[string]any{
					"task_id": "task_stacked",
				},
			})
		case "/tasks/task_stacked/result":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":  0,
				"msg":   "success",
				"state": "done",
				"results": map[string]any{
					"stacked.pdf": map[string]any{
						"md_content": "# Summary\n\n| Item | Count |\n| --- | --- |\n| A | 1 |\n\n| Metric | Value |\n| --- | --- |\n| Speed | 100 |",
						"content_list": []map[string]any{
							{
								"type":     "title",
								"text":     "Summary",
								"page_idx": 0,
								"bbox":     []float64{100, 50, 800, 90},
							},
							{
								"type":       "table",
								"table_body": "<table><tr><th>Item</th><th>Count</th></tr><tr><td>A</td><td>1</td></tr></table>",
								"page_idx":   0,
								"bbox":       []float64{100, 100, 800, 300},
							},
							{
								"type":       "table",
								"table_body": "<table><tr><th>Metric</th><th>Value</th></tr><tr><td>Speed</td><td>100</td></tr></table>",
								"page_idx":   0,
								"bbox":       []float64{100, 350, 800, 550},
							},
						},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockServer.Close()

	setup := schema.ParserSetup{
		"unlimited_ocr_server_url": mockServer.URL,
	}

	pdfPath := filepath.Join("..", "..", "deepdoc", "parser", "pdf", "pdfium", "testdata", "page_sizes.pdf")
	pdfBinary, err := os.ReadFile(pdfPath)
	if err != nil {
		pdfBinary = []byte("%PDF-1.4 test")
	}

	result, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		nil,
		"stacked.pdf",
		pdfBinary,
		"",
		setup,
		"",
	)
	if err != nil {
		t.Fatalf("dispatchUnlimitedOCR2PDF: %v", err)
	}
	if result.Err != nil {
		t.Fatalf("result error: %v", result.Err)
	}

	var tables []map[string]any
	for _, it := range result.JSON {
		m := it.ToMap()
		if m["doc_type_kwd"] == "table" || m["layout"] == "table" {
			tables = append(tables, m)
		}
	}
	if len(tables) != 2 {
		t.Fatalf("expected 2 distinct table items for stacked tables, got %d", len(tables))
	}

	sizes, pageSizesErr := mineruPageSizes(context.Background(), pdfBinary)
	if pageSizesErr == nil && len(sizes) > 0 {
		pos1, ok1 := tables[0]["_pdf_positions"].([][]any)
		pos2, ok2 := tables[1]["_pdf_positions"].([][]any)
		if !ok1 || len(pos1) == 0 {
			t.Fatalf("expected positions in table 1, got %#v", tables[0]["_pdf_positions"])
		}
		if !ok2 || len(pos2) == 0 {
			t.Fatalf("expected positions in table 2, got %#v", tables[1]["_pdf_positions"])
		}
		top1, _ := pos1[0][3].(float64)
		top2, _ := pos2[0][3].(float64)
		if top1 == top2 {
			t.Errorf("expected distinct vertical positions for stacked tables, got top1=%v top2=%v", top1, top2)
		}
	}
}

func TestDispatchUnlimitedOCR2PDF_TenantCredential_NoCallerOverride(t *testing.T) {
	callerHit := false
	callerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callerHit = true
		http.Error(w, "should not be called", http.StatusForbidden)
	}))
	defer callerServer.Close()

	envHit := false
	envServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		envHit = true
		switch r.URL.Path {
		case "/file_parse":
			auth := r.Header.Get("Authorization")
			if auth != "Bearer secret-tenant-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    0,
				"msg":     "success",
				"task_id": "env_task_123",
			})
		case "/tasks/env_task_123/result":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":  0,
				"msg":   "success",
				"state": "done",
				"results": map[string]any{
					"test.pdf": map[string]any{
						"md_content": "# Clean Secure Content",
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer envServer.Close()

	origEnv := os.Getenv(common.EnvUnlimitedOCRServerURL)
	t.Setenv(common.EnvUnlimitedOCRServerURL, envServer.URL)
	defer os.Setenv(common.EnvUnlimitedOCRServerURL, origEnv)

	origResolver := resolveTenantOCRModelByProvider
	t.Cleanup(func() { resolveTenantOCRModelByProvider = origResolver })

	token := "secret-tenant-token"
	resolveTenantOCRModelByProvider = func(ctx context.Context, db *gorm.DB, tenantID, providerName string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		driver := modelModule.NewUnlimitedOCRModel(
			map[string]string{"default": envServer.URL},
			modelModule.URLSuffix{DocumentParse: "file_parse", Task: "tasks"},
		)
		return driver, "Unlimited-OCR-2", "", &modelModule.APIConfig{
			ApiKey: &token,
		}, 0, nil
	}

	setup := schema.ParserSetup{
		"unlimited_ocr_server_url": callerServer.URL,
	}

	result, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		nil,
		"test.pdf",
		[]byte("%PDF-1.4 test"),
		"tenant-sec-1",
		setup,
		"",
	)
	if err != nil {
		t.Fatalf("dispatchUnlimitedOCR2PDF unexpected error: %v", err)
	}
	if result.Err != nil {
		t.Fatalf("result error: %v", result.Err)
	}

	if callerHit {
		t.Errorf("security violation: caller-supplied server was contacted with tenant credential")
	}
	if !envHit {
		t.Errorf("expected deployment environment server to be contacted")
	}
}

func TestDispatchUnlimitedOCR2PDF_TenantCredentialFailsClosedWithoutURL(t *testing.T) {
	callerHit := false
	callerServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callerHit = true
		http.Error(w, "should not be reached", http.StatusInternalServerError)
	}))
	defer callerServer.Close()

	t.Setenv(common.EnvUnlimitedOCRServerURL, "")
	t.Setenv(common.EnvUnlimitedOCRAPIServer, "")

	origResolver := resolveTenantOCRModelByProvider
	t.Cleanup(func() { resolveTenantOCRModelByProvider = origResolver })

	token := "secret-tenant-token"
	resolveTenantOCRModelByProvider = func(ctx context.Context, db *gorm.DB, tenantID, providerName string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		driver := modelModule.NewUnlimitedOCRModel(
			map[string]string{"default": "http://placeholder"},
			modelModule.URLSuffix{DocumentParse: "file_parse", Task: "tasks"},
		)
		return driver, "Unlimited-OCR-2", "", &modelModule.APIConfig{
			ApiKey: &token,
		}, 0, nil
	}

	setup := schema.ParserSetup{
		"unlimited_ocr_server_url": callerServer.URL,
	}

	_, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		nil,
		"test.pdf",
		[]byte("%PDF-1.4 test"),
		"tenant-sec-fail-closed",
		setup,
		"",
	)
	if err == nil {
		t.Fatalf("expected error when tenant credential has no model URL and environmentURL is empty, got nil")
	}
	expectedMsg := "Unlimited-OCR-2 tenant credential requires a server URL on the model or " + common.EnvUnlimitedOCRServerURL
	if !strings.Contains(err.Error(), expectedMsg) {
		t.Fatalf("expected error containing %q, got: %v", expectedMsg, err)
	}
	if callerHit {
		t.Errorf("security violation: caller-supplied server was contacted")
	}
}

func TestUnlimitedOCR2RequestTimeout(t *testing.T) {
	// 1. Default fallback is 30 minutes
	t.Setenv(common.EnvUnlimitedOCRTimeout, "")
	if got := unlimitedOCR2RequestTimeout(schema.ParserSetup{}, nil); got != 30*time.Minute {
		t.Fatalf("expected default 30m, got %v", got)
	}

	// 2. Environment variable override
	t.Setenv(common.EnvUnlimitedOCRTimeout, "900")
	if got := unlimitedOCR2RequestTimeout(schema.ParserSetup{}, nil); got != 15*time.Minute {
		t.Fatalf("expected 15m from env, got %v", got)
	}

	// 3. APIConfig override takes precedence over environment variable
	apiKeyJSON := `{"unlimited_ocr_timeout": 600}`
	apiConfig := &modelModule.APIConfig{ApiKey: &apiKeyJSON}
	if got := unlimitedOCR2RequestTimeout(schema.ParserSetup{}, apiConfig); got != 10*time.Minute {
		t.Fatalf("expected 10m from apiConfig, got %v", got)
	}

	// 4. Setup parameter takes precedence over APIConfig and environment variable
	setup := schema.ParserSetup{"unlimited_ocr_timeout": 120}
	if got := unlimitedOCR2RequestTimeout(setup, apiConfig); got != 2*time.Minute {
		t.Fatalf("expected 2m from setup, got %v", got)
	}
}

type mockNonUnlimitedDriver struct {
	modelModule.ModelDriver
}

func (m *mockNonUnlimitedDriver) Name() string {
	return "openai"
}

func TestDispatchUnlimitedOCR2PDF_MismatchedDriverFails(t *testing.T) {
	origResolver := resolveTenantOCRModelByProvider
	t.Cleanup(func() { resolveTenantOCRModelByProvider = origResolver })

	resolveTenantOCRModelByProvider = func(ctx context.Context, db *gorm.DB, tenantID, providerName string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return &mockNonUnlimitedDriver{}, "gpt-4o", "", &modelModule.APIConfig{}, 0, nil
	}

	_, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		nil,
		"test.pdf",
		[]byte("%PDF-1.4 test"),
		"tenant-1",
		schema.ParserSetup{},
		"",
	)
	if err == nil {
		t.Fatal("expected error for mismatched driver, got nil")
	}
	if !strings.Contains(err.Error(), "requires an Unlimited-OCR-2 OCR model; found \"openai\"") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestDispatchUnlimitedOCR2PDF_ResolutionErrorSurfacedWithoutFallbackURL(t *testing.T) {
	t.Setenv(common.EnvUnlimitedOCRServerURL, "")
	t.Setenv(common.EnvUnlimitedOCRAPIServer, "")

	origResolver := resolveTenantOCRModelByProvider
	t.Cleanup(func() { resolveTenantOCRModelByProvider = origResolver })

	resolveTenantOCRModelByProvider = func(ctx context.Context, db *gorm.DB, tenantID, providerName string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return nil, "", "", nil, 0, fmt.Errorf("tenant %s has no active %s OCR model", tenantID, providerName)
	}

	_, err := dispatchUnlimitedOCR2PDF(
		context.Background(),
		nil,
		"test.pdf",
		[]byte("%PDF-1.4 test"),
		"tenant-1",
		schema.ParserSetup{},
		"",
	)
	if err == nil {
		t.Fatal("expected error when model resolution fails and no fallback URL, got nil")
	}
	if !strings.Contains(err.Error(), "has no active Unlimited-OCR-2 OCR model") {
		t.Fatalf("unexpected error message: %v", err)
	}
}
