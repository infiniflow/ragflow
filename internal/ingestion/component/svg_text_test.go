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
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	"gorm.io/gorm"

	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

//go:embed testdata/picture_text.svg
var pictureSVGFixture []byte

const pictureSVGFixtureText = "HELLO WORLD\nQuarterly revenue\nR&D budget\nNode label\nSecond line"

func TestExtractSVGText(t *testing.T) {
	for _, tc := range []struct {
		name string
		svg  string
		want string
	}{
		{"fixture", string(pictureSVGFixture), pictureSVGFixtureText},
		{"inline tspans stay on one line", `<svg xmlns="http://www.w3.org/2000/svg"><text>Hel<tspan fill="red">lo</tspan> there</text></svg>`, "Hello there"},
		{"tspans that only set x stay on one line", `<svg><text y="10"><tspan x="0">H</tspan><tspan x="8">i</tspan></text></svg>`, "Hi"},
		{"whitespace is collapsed", "<svg><text>\n  a \t b\n</text></svg>", "a b"},
		{"tooltip inside text is ignored", `<svg><text><title>tooltip</title>kept</text></svg>`, "kept"},
		{"prefixed namespace", `<s:svg xmlns:s="http://www.w3.org/2000/svg"><s:text>kept</s:text></s:svg>`, "kept"},
		{"doctype entities", `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [<!ENTITY ns_svg "http://www.w3.org/2000/svg"><!ENTITY label 'kept'>]><svg xmlns="&ns_svg;"><text>&label;</text></svg>`, "kept"},
		{"utf-8 byte order mark", "\xef\xbb\xbf<?xml version=\"1.0\" encoding=\"UTF-8\"?><svg><text>kept</text></svg>", "kept"},
		{"cdata", `<svg><text><![CDATA[1 < 2]]></text></svg>`, "1 < 2"},
		{"text outside text elements is ignored", `<svg><title>t</title><desc>d</desc><g>stray</g><text>kept</text></svg>`, "kept"},
		{"style and script are ignored", `<svg><foreignObject><div xmlns="http://www.w3.org/1999/xhtml"><style>p{}</style><script>x()</script>kept</div></foreignObject></svg>`, "kept"},
		{"table cells stay apart", `<svg><foreignObject><table xmlns="http://www.w3.org/1999/xhtml"><tr><th>h</th><td>a</td><td>b</td></tr></table><dl xmlns="http://www.w3.org/1999/xhtml"><dt>t</dt><dd>d</dd></dl></foreignObject></svg>`, "h\na\nb\nt\nd"},
		{"definitions are not rendered", `<svg><defs><text>def</text></defs><symbol><text>sym</text></symbol><clipPath><text>clip</text></clipPath><mask><text>mask</text></mask><text>kept</text></svg>`, "kept"},
		{"hidden elements are ignored", `<svg><text display="none">a</text><g style="fill:red; display : none"><text>b</text></g><text>kept<tspan style="display:none">c</tspan></text></svg>`, "kept"},
		{"switch renders its first child only", `<svg><switch><foreignObject><div xmlns="http://www.w3.org/1999/xhtml">label</div></foreignObject><text>fallback</text></switch><switch><g/><a><text>Text is not SVG</text></a></switch><text>kept</text></svg>`, "label\nkept"},
		{"nested switch", `<svg><switch><g><switch><text>a</text><text>b</text></switch><text>c</text></g><text>d</text></switch></svg>`, "a\nc"},
		{"line break element", `<svg><foreignObject><div xmlns="http://www.w3.org/1999/xhtml">a<br/>b</div></foreignObject></svg>`, "a\nb"},
		{"non-utf8 encoding", "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><svg><text>caf\xe9</text></svg>", "café"},
		{"no text", `<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := extractSVGText(t.Context(), []byte(tc.svg))
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("text = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExtractSVGTextRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		name string
		svg  string
		want string
	}{
		{"not xml", "\x89PNG\r\n\x1a\n", "decode SVG"},
		{"empty document", "<?xml version=\"1.0\"?>", "no root element"},
		{"unclosed element", `<svg><text>a</text>`, "decode SVG"},
		{"mismatched tags", `<svg><text>a</g></svg>`, "decode SVG"},
		{"undefined entity", `<svg><text>&undefined;</text></svg>`, "decode SVG"},
		{"other root", `<html><body>a</body></html>`, `root element is "html"`},
		{"excessive nesting", "<svg>" + strings.Repeat("<g>", maxSVGDepth), "nest deeper"},
		{"entity expansion", `<!DOCTYPE svg [<!ENTITY a "` + strings.Repeat("x", 1<<20) + `">]><svg><text>` + strings.Repeat("&a;", 64) + `</text></svg>`, "entity expansion"},
		{"too many entities", `<!DOCTYPE svg [` + strings.Repeat(`<!ENTITY a "x">`, maxSVGEntities+1) + `]><svg/>`, "more than"},
		{"entities in a transcoded document", "<?xml version=\"1.0\" encoding=\"ISO-8859-1\"?><!DOCTYPE svg [<!ENTITY a \"x\">]><svg><text>&a;</text></svg>", "invalid character entity"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := extractSVGText(t.Context(), []byte(tc.svg))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("text = %q, error = %v, want error containing %q", got, err, tc.want)
			}
		})
	}
}

func TestExtractSVGTextHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := extractSVGText(ctx, pictureSVGFixture); err == nil {
		t.Fatal("expected a cancellation error")
	}
}

func withSVGTranscoderForTest(t *testing.T, fn media.ImageTranscoder) {
	t.Helper()
	prev := media.RegisterImageTranscoder("image/svg+xml", fn)
	t.Cleanup(func() {
		media.RegisterImageTranscoder("image/svg+xml", prev)
	})
}

func tinyTestPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.Set(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestMaybeDispatchImageSVG runs the picture template on an SVG when no SVG
// transcoder is registered. The text comes from the document itself, so it
// needs neither the local OCR analyzer nor a vision model, and the raw SVG is
// never sent to a vision provider.
func TestMaybeDispatchImageSVG(t *testing.T) {
	withSVGTranscoderForTest(t, nil)
	templateData, err := os.ReadFile("../pipeline/template/ingestion_pipeline_picture.json")
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		DSL struct {
			Components map[string]struct {
				Obj struct{ Params map[string]any }
			}
		}
	}
	if err := json.Unmarshal(templateData, &template); err != nil {
		t.Fatal(err)
	}
	params := template.DSL.Components["Parser:ViewsCaptureLight"].Obj.Params
	original := deepdoctype.NativeDocAnalyzerFactory
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
		t.Error("SVG must not reach the raster OCR analyzer")
		return nil, false
	}
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	for _, tc := range []struct {
		name    string
		ocr     bool
		enabled bool
	}{
		{"vision disabled", true, false},
		{"vision enabled", true, true},
		{"ocr off", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			driver := &imagePromptCaptureDriver{}
			originalTenant, originalConfig := resolveTenantModelByType, resolveModelConfig
			resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
				return driver, "vision", "", &modelModule.APIConfig{}, 0, nil
			}
			resolveModelConfig = func(context.Context, *gorm.DB, string, entity.ModelType, string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
				return driver, "vision", "", &modelModule.APIConfig{}, 0, nil
			}
			t.Cleanup(func() { resolveTenantModelByType, resolveModelConfig = originalTenant, originalConfig })
			params["image"].(map[string]any)["ocr_enabled"] = tc.ocr
			params["enable_vision_enhancement"] = tc.enabled
			component, err := NewParserComponent(params)
			if err != nil {
				t.Fatal(err)
			}
			pc := component.(*ParserComponent)
			result, err := pc.Invoke(t.Context(), nil, map[string]any{"name": "diagram.svg", "file_type": "image", "binary": pictureSVGFixture, "tenant_id": "t1"})
			if err != nil {
				t.Fatal(err)
			}
			jsonDocs, _ := result["json"].([]parser.DocItem)
			items := parser.ItemsToMaps(jsonDocs)
			if len(items) != 1 || items[0]["text"] != pictureSVGFixtureText {
				t.Fatalf("items = %+v, want text %q", items, pictureSVGFixtureText)
			}
			payload, _ := items[0]["image"].(string)
			if !strings.HasPrefix(payload, "data:image/svg+xml;base64,") || items[0]["doc_type_kwd"] != "image" {
				t.Fatalf("missing SVG image attachment: %+v", items)
			}
			if len(driver.captured) != 0 {
				t.Fatalf("raw SVG was sent to the vision model: %#v", driver.captured)
			}
		})
	}
}

func TestMaybeDispatchImageSVGWarnings(t *testing.T) {
	withSVGTranscoderForTest(t, nil)
	driver := &imagePromptCaptureDriver{}
	original := resolveTenantModelByType
	resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return driver, "vision", "", &modelModule.APIConfig{}, 0, nil
	}
	t.Cleanup(func() { resolveTenantModelByType = original })
	textless := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect width="1" height="1"/></svg>`)
	result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "shape.SVG", textless, map[string]any{"tenant_id": "t1"}, defaultSetups(), true, visionSettings{})
	if err != nil {
		t.Fatal(err)
	}
	if !handled || len(result.JSON) != 1 || result.JSON[0].ToMap()["text"] != "" || result.JSON[0].ToMap()["image"] == "" {
		t.Fatalf("result = %+v, handled = %v", result, handled)
	}
	if len(driver.captured) != 0 {
		t.Fatalf("raw SVG was sent to the vision model: %#v", driver.captured)
	}
	warnings := strings.Join(result.Warnings, "\n")
	for _, want := range []string{"image SVG contains no text", "image VLM enhancement skipped: SVG is not rasterized"} {
		if !strings.Contains(warnings, want) {
			t.Fatalf("warnings = %q, want %q", warnings, want)
		}
	}
}

func TestMaybeDispatchImageRejectsInvalidSVG(t *testing.T) {
	for _, ocr := range []bool{true, false} {
		setups := defaultSetups()
		setups["image"]["ocr_enabled"] = ocr
		_, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "broken.svg", []byte(`<svg><text>a</svg>`), nil, setups, false, visionSettings{})
		if !handled || err == nil || !strings.Contains(err.Error(), "parser: decode SVG") {
			t.Fatalf("ocr %v: handled = %v, error = %v, want SVG decode error", ocr, handled, err)
		}
		_, _, err = maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "empty.svg", nil, nil, setups, false, visionSettings{})
		if err == nil || !strings.Contains(err.Error(), "size limits") {
			t.Fatalf("ocr %v: error = %v, want size limit error", ocr, err)
		}
	}
}

func TestMaybeDispatchImageSVGWithTranscoder(t *testing.T) {
	pngBytes := tinyTestPNGBytes(t)

	t.Run("text SVG sends PNG to VLM and skips OCR", func(t *testing.T) {
		withSVGTranscoderForTest(t, func(context.Context, []byte) (string, []byte, error) {
			return "image/png", pngBytes, nil
		})
		origFactory := deepdoctype.NativeDocAnalyzerFactory
		deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
			t.Error("SVG with native XML text must not invoke raster OCR")
			return nil, false
		}
		t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = origFactory })

		driver := &imagePromptCaptureDriver{}
		origTenant := resolveTenantModelByType
		resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
			return driver, "vision", "", &modelModule.APIConfig{}, 0, nil
		}
		t.Cleanup(func() { resolveTenantModelByType = origTenant })

		result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "diagram.svg", pictureSVGFixture, map[string]any{"tenant_id": "t1"}, defaultSetups(), true, visionSettings{})
		if err != nil || !handled || len(result.JSON) != 1 {
			t.Fatalf("result = %+v, handled = %v, err = %v", result, handled, err)
		}
		item := result.JSON[0].ToMap()
		if got, _ := item["image"].(string); !strings.HasPrefix(got, "data:image/png;base64,") {
			t.Fatalf("image = %q, want data:image/png;base64,...", got)
		}
		wantText := pictureSVGFixtureText + "\ncaptured"
		if got, _ := item["text"].(string); got != wantText {
			t.Fatalf("text = %q, want %q", got, wantText)
		}
		if len(driver.captured) != 1 {
			t.Fatalf("captured VLM calls = %d, want 1", len(driver.captured))
		}
	})

	t.Run("textless SVG falls back to OCR when enabled", func(t *testing.T) {
		withSVGTranscoderForTest(t, func(context.Context, []byte) (string, []byte, error) {
			return "image/png", pngBytes, nil
		})
		origFactory := deepdoctype.NativeDocAnalyzerFactory
		deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
			return &pictureOCRAnalyzer{}, true
		}
		t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = origFactory })

		textless := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16"><path d="M0 0L16 16"/></svg>`)
		result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "outlined.svg", textless, map[string]any{"tenant_id": "t1"}, defaultSetups(), false, visionSettings{})
		if err != nil || !handled || len(result.JSON) != 1 {
			t.Fatalf("result = %+v, handled = %v, err = %v", result, handled, err)
		}
		item := result.JSON[0].ToMap()
		if got, _ := item["text"].(string); got != "OCR text" {
			t.Fatalf("text = %q, want %q", got, "OCR text")
		}
		if got, _ := item["image"].(string); !strings.HasPrefix(got, "data:image/png;base64,") {
			t.Fatalf("image = %q, want PNG data URI", got)
		}
		if len(result.Warnings) != 0 {
			t.Fatalf("warnings = %v, want none", result.Warnings)
		}
	})

	t.Run("textless SVG table falls back to OCR table item", func(t *testing.T) {
		tablePNG := tablePicturePNG(t)
		withSVGTranscoderForTest(t, func(context.Context, []byte) (string, []byte, error) {
			return "image/png", tablePNG, nil
		})
		origFactory := deepdoctype.NativeDocAnalyzerFactory
		deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
			return &pictureTableAnalyzer{}, true
		}
		t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = origFactory })

		textless := []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="240" height="140"><rect width="240" height="140"/></svg>`)
		result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "table.svg", textless, map[string]any{"tenant_id": "t1"}, defaultSetups(), false, visionSettings{})
		if err != nil || !handled || len(result.JSON) != 1 {
			t.Fatalf("result = %+v, handled = %v, err = %v", result, handled, err)
		}
		item := result.JSON[0].ToMap()
		if item["doc_type_kwd"] != "table" {
			t.Fatalf("doc_type_kwd = %v, want table", item["doc_type_kwd"])
		}
		table, ok := item["table"].(*entity.TableData)
		if !ok || table == nil || table.HeaderRows != 1 || len(table.Grid) != 2 || len(table.Grid[0]) != 2 {
			t.Fatalf("table = %#v", item["table"])
		}
		if table.Grid[0][0].Text != "Name" || table.Grid[1][1].Text != "42" {
			t.Fatalf("table grid = %+v", table.Grid)
		}
		if len(result.Warnings) != 0 {
			t.Fatalf("warnings = %v, want none", result.Warnings)
		}
	})

	t.Run("transcoder failure degrades gracefully", func(t *testing.T) {
		withSVGTranscoderForTest(t, func(context.Context, []byte) (string, []byte, error) {
			return "", nil, errors.New("render boom")
		})
		driver := &imagePromptCaptureDriver{}
		origTenant := resolveTenantModelByType
		resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
			return driver, "vision", "", &modelModule.APIConfig{}, 0, nil
		}
		t.Cleanup(func() { resolveTenantModelByType = origTenant })

		result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "diagram.svg", pictureSVGFixture, map[string]any{"tenant_id": "t1"}, defaultSetups(), true, visionSettings{})
		if err != nil || !handled || len(result.JSON) != 1 {
			t.Fatalf("result = %+v, handled = %v, err = %v", result, handled, err)
		}
		item := result.JSON[0].ToMap()
		if got, _ := item["text"].(string); got != pictureSVGFixtureText {
			t.Fatalf("text = %q, want %q", got, pictureSVGFixtureText)
		}
		if got, _ := item["image"].(string); !strings.HasPrefix(got, "data:image/svg+xml;base64,") {
			t.Fatalf("image = %q, want original SVG data URI", got)
		}
		if len(driver.captured) != 0 {
			t.Fatalf("VLM should not be called after rasterization failure")
		}
		warnings := strings.Join(result.Warnings, "\n")
		for _, want := range []string{"image SVG rasterization unavailable", "image VLM enhancement skipped: SVG is not rasterized"} {
			if !strings.Contains(warnings, want) {
				t.Fatalf("warnings = %q, want %q", warnings, want)
			}
		}
	})
}
