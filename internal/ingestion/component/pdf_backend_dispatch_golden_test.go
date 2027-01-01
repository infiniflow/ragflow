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
	"strings"
	"testing"

	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"

	"gorm.io/gorm"
)

// goldenRouteCapture records the resolver a backend reached and the model
// reference it was handed, so the characterization table can lock routing
// decisions without running any OCR service.
type goldenRouteCapture struct {
	called   string
	modelRef string
}

// installGoldenSeams swaps every routing seam and the backend execution
// adapters, restoring them on cleanup. Stubbing the adapters keeps golden
// tests purely about routing decisions: no backend can reach the network.
func installGoldenSeams(t *testing.T, cap *goldenRouteCapture, uuids map[string]string, ocrProviders map[string]string) {
	t.Helper()
	errProbe := errors.New("golden probe")
	resolver := func(name string) func(context.Context, *gorm.DB, string, string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
		return func(_ context.Context, _ *gorm.DB, _, ref string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
			if cap.called == "" {
				cap.called = name
			}
			cap.modelRef = ref
			return nil, "", "", nil, errProbe
		}
	}
	probe := func(name string) func(context.Context, *gorm.DB, string, string) bool {
		return func(_ context.Context, _ *gorm.DB, _, selector string) bool { return selector == uuids[name] }
	}
	origBackends := dedicatedBackends
	origMiners := resolveMinerUModelForDispatch
	origPaddle := resolvePaddleOCRModelForDispatch
	origSoMark := resolveSoMarkModelForDispatch
	origMonkey := resolveMonkeyOCRModelForDispatch
	origConfig := resolveModelConfig
	origTenant := resolveTenantOCRModelByProvider
	origOCRProvider := selectedPDFOCRProvider
	origUUIDs := []func(context.Context, *gorm.DB, string, string) bool{
		isMinerULayoutModelID, isPaddleOCRLayoutModelID, isSoMarkLayoutModelID,
		isUnlimitedOCRLayoutModelID, isMonkeyOCRLayoutModelID, isMonkeyOCRv2LayoutModelID,
	}
	t.Cleanup(func() {
		dedicatedBackends = origBackends
		resolveMinerUModelForDispatch, resolvePaddleOCRModelForDispatch = origMiners, origPaddle
		resolveSoMarkModelForDispatch, resolveMonkeyOCRModelForDispatch = origSoMark, origMonkey
		resolveModelConfig, resolveTenantOCRModelByProvider = origConfig, origTenant
		selectedPDFOCRProvider = origOCRProvider
		isMinerULayoutModelID, isPaddleOCRLayoutModelID, isSoMarkLayoutModelID = origUUIDs[0], origUUIDs[1], origUUIDs[2]
		isUnlimitedOCRLayoutModelID, isMonkeyOCRLayoutModelID, isMonkeyOCRv2LayoutModelID = origUUIDs[3], origUUIDs[4], origUUIDs[5]
	})
	resolveMinerUModelForDispatch = resolver("mineru")
	resolvePaddleOCRModelForDispatch = resolver("paddleocr")
	resolveSoMarkModelForDispatch = resolver("somark")
	resolveMonkeyOCRModelForDispatch = resolver("monkeyocr")
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType, _ string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		if cap.called == "" {
			cap.called = "model-config"
		}
		return nil, "", "", nil, 0, errProbe
	}
	resolveTenantOCRModelByProvider = func(_ context.Context, _ *gorm.DB, _, provider string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		if cap.called == "" {
			cap.called = strings.ToLower(provider)
		}
		return nil, "", "", nil, 0, errProbe
	}
	isMinerULayoutModelID = probe("mineru")
	isPaddleOCRLayoutModelID = probe("paddleocr")
	isSoMarkLayoutModelID = probe("somark")
	isUnlimitedOCRLayoutModelID = probe("unlimited-ocr-2")
	isMonkeyOCRLayoutModelID = probe("monkeyocr")
	isMonkeyOCRv2LayoutModelID = probe("monkeyocrv2")
	selectedPDFOCRProvider = func(_ context.Context, _ *gorm.DB, _, selector string) (string, error) {
		return ocrProviders[selector], nil
	}

	// Replace every execution adapter with a stub that records which backend
	// was selected and the modelRef it received, then returns a sentinel in
	// Warnings. A soft backend (SoMark) reports handled=false to preserve its
	// fall-through semantics; all others report handled=true.
	stubbed := make([]pdfBackend, len(origBackends))
	for i, backend := range origBackends {
		name, soft := backend.name, backend.soft
		stubbed[i] = backend
		stubbed[i].dispatch = func(a dispatchArgs) (parser.ParseResult, bool, error) {
			cap.called = name
			cap.modelRef = a.modelRef
			res := parser.ParseResult{Warnings: []string{"golden-dispatch-stub:" + name}}
			return res, !soft, nil
		}
	}
	dedicatedBackends = stubbed
}

func allUUIDs() map[string]string {
	return map[string]string{
		"mineru": "uuid-mineru", "paddleocr": "uuid-paddleocr", "somark": "uuid-somark",
		"unlimited-ocr-2": "uuid-unlimited-ocr-2", "monkeyocr": "uuid-monkeyocr", "monkeyocrv2": "uuid-monkeyocrv2",
	}
}

// goldenRoute returns the backend recorded by the stubbed execution adapter.
// No branch-specific error text is consulted: the route is read directly from
// the adapter that actually ran.
func goldenRoute(t *testing.T, tenantID, field, value string, uuids map[string]string, ocr map[string]string) (string, string, bool, error) {
	t.Helper()
	cap := &goldenRouteCapture{}
	installGoldenSeams(t, cap, uuids, ocr)
	_, handled, err := dispatchPDFBackend(t.Context(), nil, "s.pdf", []byte("%PDF-1.4"), tenantID, schema.ParserSetup{field: value})
	return cap.called, cap.modelRef, handled, err
}

// Locks the accepted name forms. The parser-named instance on a different
// provider is adversarial: a wrong provider check would route it anyway.
func TestGolden_PDFBackendRouteForms(t *testing.T) {
	for _, tc := range []struct{ route, field, value string }{
		{"mineru", "parse_method", "mineru"},
		{"mineru", "parse_method", "MINERU"},
		{"mineru", "parse_method", "model-x@default@MinerU"},
		{"mineru", "layout_recognizer", "model-x@default@MinerU"},
		{"paddleocr", "parse_method", "paddleocr"},
		{"paddleocr", "layout_recognizer", "model-x@default@PaddleOCR"},
		{"somark", "parse_method", "somark"},
		{"somark", "layout_recognizer", "model-x@default@SoMark"},
		{"unlimited-ocr-2", "parse_method", "unlimited-ocr-2"},
		{"unlimited-ocr-2", "parse_method", "model-x@default@Unlimited-OCR-2"},
		{"unlimited-ocr-2", "layout_recognizer", "model-x@default@Unlimited-OCR-2"},
		{"monkeyocr", "parse_method", "monkeyocr"},
		{"monkeyocr", "parse_method", "model-x@default@MonkeyOCR"},
		{"monkeyocrv2", "parse_method", "monkeyocrv2"},
		{"monkeyocrv2", "layout_recognizer", "model-x@default@MonkeyOCRv2"},
	} {
		t.Run(tc.route+"/"+tc.field+"/"+tc.value, func(t *testing.T) {
			route, _, _, _ := goldenRoute(t, "tenant", tc.field, tc.value, nil, nil)
			if route != tc.route {
				t.Fatalf("route = %q, want %q", route, tc.route)
			}
		})
	}
	// Adversarial: instance named like a parser but served by another provider.
	route, _, _, _ := goldenRoute(t, "tenant", "layout_recognizer", "model-x@paddleocr-prod@Nace", nil, nil)
	if strings.Contains(route, "paddleocr") {
		t.Fatalf("parser-named instance routed to %q", route)
	}
}

// Locks the per-backend tenant policy: three require a tenant, two proceed
// without one, and SoMark falls through when the tenant is absent.
func TestGolden_PDFBackendTenantPolicy(t *testing.T) {
	for backend, want := range map[string]string{
		"mineru":    "parser: MinerU requires tenant_id",
		"monkeyocr": "parser: MonkeyOCR requires tenant_id",
		"paddleocr": "parser: PaddleOCR requires tenant_id",
	} {
		t.Run(backend+"/empty-tenant", func(t *testing.T) {
			_, _, handled, err := goldenRoute(t, "", "parse_method", backend, nil, nil)
			if err == nil || err.Error() != want || !handled {
				t.Fatalf("handled=%v err=%v, want handled=true err=%q", handled, err, want)
			}
		})
	}
	for _, backend := range []string{"monkeyocrv2", "unlimited-ocr-2"} {
		t.Run(backend+"/empty-tenant", func(t *testing.T) {
			route, _, _, _ := goldenRoute(t, "", "parse_method", backend, nil, nil)
			if route != backend {
				t.Fatalf("route = %q, want %q (empty tenant must not block it)", route, backend)
			}
		})
	}
	t.Run("somark/empty-tenant-falls-through", func(t *testing.T) {
		route, _, handled, err := goldenRoute(t, "", "parse_method", "somark", nil, nil)
		if err != nil || handled || route != "" {
			t.Fatalf("route=%q handled=%v err=%v, want fall-through", route, handled, err)
		}
	})
	t.Run("somark/no-instance-falls-through", func(t *testing.T) {
		// The resolver seam fails, so the SoMark branch reports handled=false
		// and must fall through rather than turning a missing instance into an
		// error for the caller.
		route, _, handled, err := goldenRoute(t, "tenant", "parse_method", "somark", nil, nil)
		if route != "somark" || handled || err != nil {
			t.Fatalf("route=%q handled=%v err=%v, want SoMark attempt then fall-through", route, handled, err)
		}
	})
}

// Locks modelRef forwarding: composite selectors and resolved UUIDs are
// forwarded, bare names are not, and PaddleOCR forwards only resolved UUIDs.
func TestGolden_PDFBackendModelRef(t *testing.T) {
	for _, tc := range []struct {
		name, route, field, value, want string
	}{
		{"bare-name", "mineru", "parse_method", "mineru", ""},
		{"composite", "mineru", "parse_method", "model-x@default@MinerU", "model-x@default@MinerU"},
		{"uuid", "mineru", "parse_method", "uuid-mineru", "uuid-mineru"},
		{"paddle-string-match", "paddleocr", "layout_recognizer", "model-x@default@PaddleOCR", ""},
		{"paddle-uuid", "paddleocr", "parse_method", "uuid-paddleocr", "uuid-paddleocr"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route, ref, _, _ := goldenRoute(t, "tenant", tc.field, tc.value, allUUIDs(), nil)
			if route != tc.route {
				t.Fatalf("route = %q, want %q", route, tc.route)
			}
			if ref != tc.want {
				t.Fatalf("modelRef = %q, want %q", ref, tc.want)
			}
		})
	}
}

// Locks the VLM tail: an engine-only setup hands back handled=false, selected
// OCR providers dispatch, XiaomiOCR falls through, and the generic path needs
// a tenant.
func TestGolden_PDFBackendVisionTail(t *testing.T) {
	t.Run("engine-only-not-vlm", func(t *testing.T) {
		_, _, handled, err := goldenRoute(t, "tenant", "parse_method", "deepdoc", nil, nil)
		if err != nil || handled {
			t.Fatalf("handled=%v err=%v, want fall-through", handled, err)
		}
	})
	t.Run("selected-ocr-provider", func(t *testing.T) {
		_, _, handled, _ := goldenRoute(t, "tenant", "parse_method", "custom-ocr", nil, map[string]string{"custom-ocr": "Nace"})
		if !handled {
			t.Fatal("handled=false for a selected OCR provider")
		}
	})
	t.Run("xiaomi-sentinel", func(t *testing.T) {
		_, _, handled, err := goldenRoute(t, "tenant", "parse_method", "xiaomi", nil, map[string]string{"xiaomi": "XiaomiOCR"})
		if err != nil || handled {
			t.Fatalf("handled=%v err=%v, want XiaomiOCR fall-through", handled, err)
		}
	})
	t.Run("ovisocr2-sentinel", func(t *testing.T) {
		_, _, handled, err := goldenRoute(t, "tenant", "parse_method", "ovis", nil, map[string]string{"ovis": "OvisOCR2"})
		if err != nil || handled {
			t.Fatalf("handled=%v err=%v, want OvisOCR2 fall-through", handled, err)
		}
	})
	t.Run("generic-vlm-needs-tenant", func(t *testing.T) {
		_, _, handled, err := goldenRoute(t, "", "parse_method", "custom-vlm", nil, nil)
		if err == nil || !handled || !strings.Contains(err.Error(), "requires tenant_id to resolve VLM model") {
			t.Fatalf("handled=%v err=%v, want VLM tenant error", handled, err)
		}
	})
}

// The golden fixture must never drive a real OCR call. With a stubbed
// execution adapter, the captured result carries a sentinel from the stub
// instead of a network error from the real Unlimited-OCR dispatch.
func TestGolden_DispatchAdaptersAreStubbed(t *testing.T) {
	cap := &goldenRouteCapture{}
	installGoldenSeams(t, cap, allUUIDs(), nil)
	res, handled, err := dispatchPDFBackend(t.Context(), nil, "s.pdf", []byte("%PDF-1.4"), "", schema.ParserSetup{keyParseMethod: "unlimited-ocr-2"})
	if err != nil {
		t.Fatalf("stubbed dispatch must not error, got %v", err)
	}
	if !handled {
		t.Fatal("stubbed dispatch must report handled=true")
	}
	if len(res.Warnings) != 1 || res.Warnings[0] != "golden-dispatch-stub:unlimited-ocr-2" {
		t.Fatalf("Warnings = %v, want [golden-dispatch-stub:unlimited-ocr-2]", res.Warnings)
	}
}
