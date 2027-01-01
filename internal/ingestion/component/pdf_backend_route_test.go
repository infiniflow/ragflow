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
	"bytes"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component/schema"
)

func TestSelectDedicatedBackendSelections(t *testing.T) {
	for _, tc := range []struct {
		name, field, value, wantBackend, wantRef string
	}{
		{"mineru bare", keyParseMethod, "mineru", "mineru", ""},
		{"mineru composite", keyParseMethod, "model-x@default@MinerU", "mineru", "model-x@default@MinerU"},
		{"mineru uuid", keyLayoutRecognizer, "uuid-mineru", "mineru", "uuid-mineru"},
		{"unlimited bare", keyParseMethod, "unlimited-ocr-2", "unlimited-ocr-2", ""},
		{"unlimited composite", keyLayoutRecognizer, "model-x@default@Unlimited-OCR-2", "unlimited-ocr-2", "model-x@default@Unlimited-OCR-2"},
		{"monkeyocr bare", keyParseMethod, "monkeyocr", "monkeyocr", ""},
		{"monkeyocrv2 bare", keyParseMethod, "monkeyocrv2", "monkeyocrv2", ""},
		{"paddle composite no ref", keyLayoutRecognizer, "model-x@default@PaddleOCR", "paddleocr", ""},
		{"paddle uuid", keyParseMethod, "uuid-paddleocr", "paddleocr", "uuid-paddleocr"},
		{"somark bare", keyParseMethod, "somark", "somark", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &goldenRouteCapture{}
			installGoldenSeams(t, cap, allUUIDs(), nil)
			sel := selectDedicatedBackend(t.Context(), nil, "tenant", schema.ParserSetup{tc.field: tc.value})
			if sel == nil {
				t.Fatal("no dedicated backend selected")
			}
			if sel.backend.name != tc.wantBackend {
				t.Fatalf("backend = %q, want %q", sel.backend.name, tc.wantBackend)
			}
			if sel.modelRef != tc.wantRef {
				t.Fatalf("modelRef = %q, want %q", sel.modelRef, tc.wantRef)
			}
		})
	}
}

func TestPaddleOCRExplicitMethodKeepsInstance(t *testing.T) {
	db := seedImageOCRDB(t, "PaddleOCR.local", "http://127.0.0.1:18001", "http://127.0.0.1:18002")
	// Select both models so a fallback to the first one cannot mask a lost ID.
	for _, id := range []string{"model-a", "model-b"} {
		for _, tc := range []struct {
			name  string
			setup schema.ParserSetup
		}{
			{"layout_only", schema.ParserSetup{keyLayoutRecognizer: id}},
			{"method_only", schema.ParserSetup{keyParseMethod: id}},
			{"explicit_method", schema.ParserSetup{keyParseMethod: "paddleocr", keyLayoutRecognizer: id}},
		} {
			t.Run(tc.name+"/"+id, func(t *testing.T) {
				sel := selectDedicatedBackend(t.Context(), db, "tenant-1", tc.setup)
				if sel == nil || sel.backend.name != "paddleocr" {
					t.Fatal("expected the PaddleOCR backend")
				}
				if sel.modelRef != id {
					t.Errorf("PaddleOCR modelRef = %q, want %q", sel.modelRef, id)
				}
				_, _, got, _, err := defaultResolvePaddleOCRModelForDispatch(t.Context(), db, "tenant-1", sel.modelRef)
				if err != nil {
					t.Fatal(err)
				}
				if got != id {
					t.Errorf("resolved PaddleOCR model = %q, want %q", got, id)
				}
			})
		}
	}
}

func TestPaddleOCRProviderSelection(t *testing.T) {
	db, requests := imageOCRFixture(t, "PaddleOCR.local", false)
	// Only B is active, so the provider default is independent of row order.
	if err := db.Model(&entity.TenantModel{}).Where("id = ?", "model-a").Update("status", "inactive").Error; err != nil {
		t.Fatal(err)
	}
	for _, layout := range []string{"", "  ", "PaddleOCR", "model@default@PaddleOCR"} {
		t.Run(layout, func(t *testing.T) {
			before := len(requests.list())
			setup := schema.ParserSetup{keyParseMethod: "paddleocr", keyLayoutRecognizer: layout}
			_, handled, err := dispatchSinglePDF(t.Context(), db, "doc.pdf", makeTestPDF(1), "tenant-1", setup)
			if !handled || err != nil || len(requests.list()) != before+1 {
				t.Fatalf("expected provider default for %q, handled=%v err=%v", layout, handled, err)
			}
		})
	}
}

func TestPaddleOCRInvalidLayoutDoesNotUseCloudDefault(t *testing.T) {
	db, requests := imageOCRFixture(t, "PaddleOCR", false)
	for _, layout := range []string{"PaddleOCR.local", "missing@default@SoMark", "instance-b"} {
		t.Run(layout, func(t *testing.T) {
			setup := schema.ParserSetup{keyParseMethod: "paddleocr", keyLayoutRecognizer: layout}
			_, handled, err := dispatchSinglePDF(t.Context(), db, "doc.pdf", makeTestPDF(1), "tenant-1", setup)
			if !handled || err == nil || len(requests.list()) != 0 {
				t.Fatalf("expected rejection without a cloud request, handled=%v err=%v", handled, err)
			}
		})
	}
}

func TestPaddleOCRExplicitMethodDispatch(t *testing.T) {
	for _, provider := range []string{"PaddleOCR.local", "PaddleOCR"} {
		t.Run(provider, func(t *testing.T) {
			db, requests := imageOCRFixture(t, provider, false)
			setup := schema.ParserSetup{keyParseMethod: " PaddleOCR ", keyLayoutRecognizer: " model-b "}
			data := makeTestPDF(1)
			_, handled, err := dispatchSinglePDF(t.Context(), db, "doc.pdf", data, "tenant-1", setup)
			if !handled || err != nil {
				t.Fatalf("handled=%v err=%v", handled, err)
			}
			got := requests.list()
			if len(got) == 0 || got[0].auth != "Bearer fixture-key-b" || !bytes.Equal(got[0].content, data) {
				t.Fatal("selected instance did not receive the PDF with its own credentials")
			}
		})
	}
}

func TestPaddleOCRExplicitMethodAccess(t *testing.T) {
	db, requests := imageOCRFixture(t, "PaddleOCR.local", false)
	counts := imageOCRModelLookupCounts(t, db)
	reject := func(ref string) string {
		t.Helper()
		setup := schema.ParserSetup{keyParseMethod: "paddleocr", keyLayoutRecognizer: ref}
		_, handled, err := dispatchSinglePDF(t.Context(), db, "doc.pdf", makeTestPDF(1), "tenant-2", setup)
		if !handled || err == nil {
			t.Fatalf("expected rejection for %q, handled=%v err=%v", ref, handled, err)
		}
		return err.Error()
	}
	missing, foreign := reject("missing-model"), reject("model-b")
	if missing != foreign || !strings.Contains(strings.ToLower(foreign), "not found") {
		t.Errorf("foreign model is distinguishable: foreign=%q missing=%q", foreign, missing)
	}
	if counts["tenant_model_instance"] != 0 || len(requests.list()) != 0 {
		t.Fatal("inaccessible model triggered an instance lookup or OCR request")
	}
}

func TestPaddleOCRExplicitMethodNoFallback(t *testing.T) {
	for _, tc := range []struct {
		name, table, id, field string
		value                  any
	}{
		{"missing model", "tenant_model", "model-b", "id", "deleted-model"},
		{"disabled model", "tenant_model", "model-b", "status", "inactive"},
		{"wrong type", "tenant_model", "model-b", "model_type", int(entity.ModelTypeChat)},
		{"disabled instance", "tenant_model_instance", "instance-b", "status", "inactive"},
		{"wrong instance provider", "tenant_model_instance", "instance-b", "provider_id", "other"},
		{"different OCR engine", "tenant_model_provider", "provider", "provider_name", "MinerU"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, requests := imageOCRFixture(t, "PaddleOCR.local", false)
			if err := db.Table(tc.table).Where("id = ?", tc.id).Update(tc.field, tc.value).Error; err != nil {
				t.Fatal(err)
			}
			setup := schema.ParserSetup{keyParseMethod: "paddleocr", keyLayoutRecognizer: "model-b"}
			_, handled, err := dispatchSinglePDF(t.Context(), db, "doc.pdf", makeTestPDF(1), "tenant-1", setup)
			if !handled || err == nil || !strings.Contains(err.Error(), "PaddleOCR") || len(requests.list()) != 0 {
				t.Fatalf("expected PaddleOCR rejection without a request, handled=%v err=%v", handled, err)
			}
		})
	}
}

func TestPaddleOCRMethodRejectsConflictingParserID(t *testing.T) {
	for _, provider := range []string{"SoMark", "OpenDataLoader"} {
		t.Run(provider, func(t *testing.T) {
			db, _, requests := tenantPDFParserFixture(t, provider)
			setup := schema.ParserSetup{keyParseMethod: "paddleocr", keyLayoutRecognizer: "model-b"}
			_, handled, err := dispatchSinglePDF(t.Context(), db, "doc.pdf", makeTestPDF(1), "tenant-1", setup)
			if !handled || err == nil || !strings.Contains(err.Error(), "PaddleOCR") || len(requests) != 0 {
				t.Fatalf("expected rejection before upload, handled=%v err=%v requests=%d", handled, err, len(requests))
			}
		})
	}
}

func TestSelectDedicatedBackendNoMatchAndTenantPolicy(t *testing.T) {
	t.Run("no match", func(t *testing.T) {
		cap := &goldenRouteCapture{}
		installGoldenSeams(t, cap, allUUIDs(), nil)
		sel := selectDedicatedBackend(t.Context(), nil, "tenant", schema.ParserSetup{keyParseMethod: "deepdoc"})
		if sel != nil {
			t.Fatalf("unexpected selection %q", sel.backend.name)
		}
	})
	t.Run("mineru selected even without tenant", func(t *testing.T) {
		cap := &goldenRouteCapture{}
		installGoldenSeams(t, cap, allUUIDs(), nil)
		sel := selectDedicatedBackend(t.Context(), nil, "", schema.ParserSetup{keyParseMethod: "mineru"})
		if sel == nil || sel.backend.name != "mineru" {
			t.Fatalf("MinerU selection with empty tenant = %v", sel)
		}
	})
	t.Run("somark skipped without tenant", func(t *testing.T) {
		cap := &goldenRouteCapture{}
		installGoldenSeams(t, cap, allUUIDs(), nil)
		sel := selectDedicatedBackend(t.Context(), nil, "", schema.ParserSetup{keyParseMethod: "somark"})
		if sel != nil {
			t.Fatalf("SoMark must be skipped without tenant, got %q", sel.backend.name)
		}
	})
}

func TestResolveVisionBackendKinds(t *testing.T) {
	for _, tc := range []struct {
		name, method, tenant, provider string
		want                           visionKind
		wantModel                      string
	}{
		{"engine-only", "deepdoc", "tenant", "", visionNone, ""},
		{"selected ocr", "custom-ocr", "tenant", "Nace", visionSelectedOCR, "custom-ocr"},
		{"xiaomi sentinel", "xiaomi", "tenant", "XiaomiOCR", visionExplicitOCRBypass, "xiaomi"},
		{"ovisocr2 sentinel", "ovis", "tenant", "OvisOCR2", visionExplicitOCRBypass, "ovis"},
		{"generic vlm", "custom-vlm", "tenant", "", visionGeneric, "custom-vlm"},
		{"generic vlm empty tenant", "custom-vlm", "", "", visionGeneric, "custom-vlm"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cap := &goldenRouteCapture{}
			ocr := map[string]string{}
			if tc.provider != "" {
				ocr[tc.method] = tc.provider
			}
			installGoldenSeams(t, cap, allUUIDs(), ocr)
			sel, err := resolveVisionBackend(t.Context(), nil, tc.tenant, schema.ParserSetup{keyParseMethod: tc.method})
			if err != nil {
				t.Fatal(err)
			}
			if sel == nil {
				if tc.want != visionNone {
					t.Fatalf("kind = none, want %v", tc.want)
				}
				return
			}
			if sel.kind != tc.want {
				t.Fatalf("kind = %v, want %v", sel.kind, tc.want)
			}
			if sel.modelID != tc.wantModel {
				t.Fatalf("modelID = %q, want %q", sel.modelID, tc.wantModel)
			}
			if sel.kind == visionSelectedOCR && sel.provider != tc.provider {
				t.Fatalf("provider = %q, want %q", sel.provider, tc.provider)
			}
		})
	}
}
