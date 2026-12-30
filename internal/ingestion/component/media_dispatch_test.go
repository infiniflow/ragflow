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
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

type pictureOCRAnalyzer struct {
	deepdoctype.DocAnalyzer
	empty bool
}

func (*pictureOCRAnalyzer) Health() bool { return true }

func (*pictureOCRAnalyzer) Table() deepdoctype.TableBuilder { return deepdoctype.NoopTableBuilder{} }

func (*pictureOCRAnalyzer) DLA(context.Context, image.Image) ([]deepdoctype.DLARegion, error) {
	return nil, nil
}

func (*pictureOCRAnalyzer) TSR(context.Context, image.Image) ([]deepdoctype.TSRCell, error) {
	return nil, nil
}

func (a *pictureOCRAnalyzer) OCRDetect(ctx context.Context, img image.Image) ([]deepdoctype.OCRBox, error) {
	if a.empty {
		return nil, nil
	}
	return []deepdoctype.OCRBox{{X0: 1, Y0: 1, X1: 9, Y1: 1, X2: 9, Y2: 9, X3: 1, Y3: 9}}, nil
}

func (*pictureOCRAnalyzer) OCRRecognize(ctx context.Context, img image.Image) ([]deepdoctype.OCRText, error) {
	return []deepdoctype.OCRText{{Text: "OCR text"}}, nil
}

func TestMaybeDispatchImageOCRIndependentOfVision(t *testing.T) {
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
	imageSetup, ok := params["image"].(map[string]any)
	if !ok {
		t.Fatal("picture template parser params carry no image setup")
	}
	if _, has := imageSetup["parse_method"]; has {
		t.Fatal("picture template image setup must use ocr_enabled, not parse_method")
	}
	original := deepdoctype.NativeDocAnalyzerFactory
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{}, true }
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	data := picturePNG(t)
	// ocr_enabled is the OCR switch and vision enhancement is an independent
	// toggle. The picture template ships with the switch shape, so the merged
	// setup carries ocr_enabled and parse_method is ignored even though the
	// defaults still list parse_method:"ocr".
	for _, tc := range []struct {
		name    string
		ocr     bool
		enabled bool
		tenant  string
		want    string
	}{
		{"ocr-only", true, false, "", "OCR text"},
		{"ocr-and-vision", true, true, "t1", "OCR text\ncaptured"},
		{"ocr-vision-unavailable", true, true, "", "OCR text"},
		{"ocr-off", false, false, "", ""},
		{"vision-only", false, true, "t1", "captured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			originalResolver := resolveTenantModelByType
			resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
				return &imagePromptCaptureDriver{}, "vision", "", &modelModule.APIConfig{}, 0, nil
			}
			t.Cleanup(func() { resolveTenantModelByType = originalResolver })
			imageSetup["ocr_enabled"] = tc.ocr
			// NewParserComponent replaces params["image"] with a normalized
			// map; rebind the original setup each iteration so the test drives
			// the value it just set.
			params["image"] = imageSetup
			params["enable_vision_enhancement"] = tc.enabled
			component, err := NewParserComponent(params)
			if !tc.ocr && !tc.enabled {
				// Neither text source is configured: construction must fail
				// instead of producing an index-nothing pipeline.
				if err == nil || !strings.Contains(err.Error(), "no text source") {
					t.Fatalf("err = %v, want no-text-source construction error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			pc := component.(*ParserComponent)
			result, err := pc.Invoke(t.Context(), nil, map[string]any{"name": "photo.png", "file_type": "image", "binary": data, "tenant_id": tc.tenant})
			if err != nil {
				t.Fatal(err)
			}
			jsonDocs := result["json"].([]parser.DocItem)
			items := parser.ItemsToMaps(jsonDocs)
			if len(items) != 1 || items[0]["text"] != tc.want {
				t.Fatalf("items = %+v, want text %q", items, tc.want)
			}
			if items[0]["image"] == "" || items[0]["doc_type_kwd"] != "image" {
				t.Fatalf("missing image attachment: %+v", items)
			}
		})
	}
}

// TestMaybeDispatchImage_ParseMethodModelDoesNotOverrideGlobalEnhancement
// supersedes the #20668 behaviour, which treated a model named in the image
// parse_method as its own VLM permission and ran the description even with
// enable_vision_enhancement off. That bypass existed only because the old
// contract offered no other way to ask for a description. The image dropdown and
// its model picker are gone now: the switch is the single permission, and
// parse_method names at most which model to use once that permission is granted
// (see TestMaybeDispatchImage_UsesConfiguredVLMModel).
func TestMaybeDispatchImage_ParseMethodModelDoesNotOverrideGlobalEnhancement(t *testing.T) {
	originalModelResolver := resolveModelConfig
	originalTenantResolver := resolveTenantModelByType
	t.Cleanup(func() {
		resolveModelConfig = originalModelResolver
		resolveTenantModelByType = originalTenantResolver
	})

	tenantResolverCalled := false
	resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		tenantResolverCalled = true
		return nil, "", "", nil, 0, nil
	}

	// The VLM model resolver must not be consulted at all: with enhancement off
	// nothing is permitted to call a vision model, whichever model parse_method
	// happens to name.
	resolveModelConfigCalled := false
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType, _ string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		resolveModelConfigCalled = true
		return &imagePromptCaptureDriver{}, "custom-vlm", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := defaultSetups()
	setups["image"]["ocr_enabled"] = false
	setups["image"]["image_vision_model_id"] = "custom-vlm@provider"

	res, dispatched, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"photo.png",
		picturePNG(t),
		map[string]any{"tenant_id": "t1"},
		setups,
		false, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !dispatched {
		t.Fatal("expected dispatched=true for VISUAL file")
	}
	if resolveModelConfigCalled {
		t.Error("model resolution happened with enhancement off")
	}
	if tenantResolverCalled {
		t.Error("tenant default resolver must not be called when enhancement is off")
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1", len(res.JSON))
	}
	text, _ := res.JSON[0].ToMap()["text"].(string)
	if strings.TrimSpace(text) != "" {
		t.Fatalf("image item text = %q, want empty: enhancement is off and OCR is off", text)
	}
	// The image itself is still carried; only the description is withheld, so
	// turning the switch on later recovers the caption without a re-upload.
	if res.JSON[0].ToMap()["image"] == "" || res.JSON[0].ToMap()["doc_type_kwd"] != "image" {
		t.Fatalf("image attachment lost: %+v", res.JSON[0])
	}
	// #20668 reported this exact configuration producing zero chunks with no
	// explanation. The answer is now a warning rather than a permission bypass.
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "the Tokenizer will discard this item") {
		t.Fatalf("silent empty result: expected a no-text-source warning, got %v", res.Warnings)
	}
}

// TestMaybeDispatchImage_OCRWithoutEnhancementSkipsVision pins the other side
// of the contract: parse_method "ocr" with enhancement off keeps running OCR
// and must not resolve any vision model.
func TestMaybeDispatchImage_OCRWithoutEnhancementSkipsVision(t *testing.T) {
	originalAnalyzer := deepdoctype.NativeDocAnalyzerFactory
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{}, true }
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = originalAnalyzer })

	originalModelResolver := resolveModelConfig
	t.Cleanup(func() { resolveModelConfig = originalModelResolver })
	resolveModelConfigCalled := false
	resolveModelConfig = func(context.Context, *gorm.DB, string, entity.ModelType, string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		resolveModelConfigCalled = true
		return nil, "", "", nil, 0, nil
	}

	setups := defaultSetups()
	setups["image"]["ocr_enabled"] = true
	res, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), dao.DB, utility.FileTypeVISUAL, "photo.png", picturePNG(t), map[string]any{"tenant_id": "t1"}, setups, false, visionSettings{})
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if resolveModelConfigCalled {
		t.Fatal("resolveModelConfig must not be called for parse_method=ocr without enhancement")
	}
	if len(res.JSON) != 1 || res.JSON[0].ToMap()["text"] != "OCR text" {
		t.Fatalf("res = %+v, want OCR text", res.JSON)
	}
}

// imagePromptCaptureDriver embeds ModelDriver so it satisfies the interface
// without listing every method; only ChatWithMessages is overridden to record
// the messages the image branch selected.
type imagePromptCaptureDriver struct {
	modelModule.ModelDriver
	mu       sync.Mutex
	captured []modelModule.Message
	ctxErr   error
}

func (d *imagePromptCaptureDriver) ChatWithMessages(ctx context.Context, modelName string, messages []modelModule.Message, apiConfig *modelModule.APIConfig, chatModelConfig *modelModule.ChatConfig, usage *common.ModelUsage) (*modelModule.ChatResponse, error) {
	d.mu.Lock()
	d.captured = append(d.captured, messages...)
	d.ctxErr = ctx.Err()
	d.mu.Unlock()
	ans := "captured"
	return &modelModule.ChatResponse{Answer: &ans}, nil
}

// blankAnswerVisionDriver models a vision model that answers successfully but
// with no usable text, which must still leave a trace behind.
type blankAnswerVisionDriver struct {
	modelModule.ModelDriver
}

func (blankAnswerVisionDriver) ChatWithMessages(context.Context, string, []modelModule.Message, *modelModule.APIConfig, *modelModule.ChatConfig, *common.ModelUsage) (*modelModule.ChatResponse, error) {
	blank := "   "
	return &modelModule.ChatResponse{Answer: &blank}, nil
}

// firstUserText extracts the text of the first "text" content part from the
// first captured user message. It scans parts by the "type" discriminator so
// the test stays valid regardless of part ordering (image_url may precede text).
func firstUserText(msgs []modelModule.Message) (string, bool) {
	if len(msgs) == 0 {
		return "", false
	}
	parts, ok := msgs[0].Content.([]interface{})
	if !ok || len(parts) == 0 {
		return "", false
	}
	for _, raw := range parts {
		part, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if part["type"] != "text" {
			continue
		}
		if txt, ok := part["text"].(string); ok {
			return txt, true
		}
	}
	return "", false
}

// TestMaybeDispatchImage_UsesSystemPrompt pins that the image branch reads the
// `system_prompt` setup key (Python/DSL contract), not `prompt`. Before the fix
// the branch read setup["prompt"] which is empty for image, so the VLM received
// the hardcoded default instead of the user-configured value.
func TestMaybeDispatchImage_UsesSystemPrompt(t *testing.T) {
	origResolver := resolveTenantModelByType
	defer func() { resolveTenantModelByType = origResolver }()

	drv := &imagePromptCaptureDriver{}
	resolveTenantModelByType = func(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "img-model", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := defaultSetups()
	// The image family's contract key is system_prompt.
	// Also set a legacy `prompt` sentinel to assert system_prompt wins
	// when both keys are present (regression guard against re-reading
	// setup["prompt"], which is the video-family key, not image).
	setups["image"]["prompt"] = "legacy prompt"
	setups["image"]["system_prompt"] = "自定义视觉提示"

	ctx := t.Context()
	res, dispatched, err := maybeDispatchImage(ctx, parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		map[string]any{"tenant_id": "t1"},
		setups,
		true, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !dispatched {
		t.Fatalf("expected dispatched=true for VISUAL file")
	}
	// After the output-shape fix the image branch returns JSON items
	// (OutputFormat=="json"), not a bare Text field. The combined text
	// now lives in JSON[0]["text"]; the legacy res.Text is no longer
	// populated for the image family.
	if !res.Produced() {
		t.Fatalf("produced = %t, want json (image family is always structured)", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1 (image result must be a single JSON item)", len(res.JSON))
	}
	if txt, _ := res.JSON[0].ToMap()["text"].(string); txt == "" {
		t.Fatalf("expected non-empty combined text in JSON[0][\"text\"]")
	}

	got, ok := firstUserText(drv.captured)
	if !ok {
		t.Fatalf("no user text captured in VLM messages: %#v", drv.captured)
	}
	if !strings.Contains(got, "自定义视觉提示") || !strings.Contains(got, "Respond in English.") {
		t.Fatalf("VLM user text = %q, want the configured prompt and default response language", got)
	}
}

func TestMaybeDispatchImage_DefaultPromptUsesDatasetLanguage(t *testing.T) {
	origResolver := resolveTenantModelByType
	defer func() { resolveTenantModelByType = origResolver }()

	drv := &imagePromptCaptureDriver{}
	resolveTenantModelByType = func(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "img-model", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := defaultSetups()
	setups["image"]["lang"] = "Chinese"
	setups["image"]["system_prompt"] = ""

	_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		map[string]any{"tenant_id": "t1", "lang": "Japanese"},
		setups,
		true, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}

	got, ok := firstUserText(drv.captured)
	if !ok {
		t.Fatalf("no user text captured in VLM messages: %#v", drv.captured)
	}
	if !strings.Contains(got, "Respond in Japanese.") {
		t.Fatalf("VLM user text = %q, want dataset language instruction", got)
	}
	if strings.Contains(got, "Respond in Chinese.") {
		t.Fatalf("VLM user text = %q, setup fallback overrode dataset language", got)
	}
}

func TestMaybeDispatchImage_ExplicitLanguageOverridesDatasetLanguage(t *testing.T) {
	origResolver := resolveTenantModelByType
	defer func() { resolveTenantModelByType = origResolver }()

	drv := &imagePromptCaptureDriver{}
	resolveTenantModelByType = func(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "img-model", "", &modelModule.APIConfig{}, 0, nil
	}

	_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		map[string]any{"tenant_id": "t1", "lang": "Japanese"},
		defaultSetups(),
		true,
		visionSettings{language: "French"},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}

	got, ok := firstUserText(drv.captured)
	if !ok {
		t.Fatalf("no user text captured in VLM messages: %#v", drv.captured)
	}
	if !strings.Contains(got, "Respond in French.") {
		t.Fatalf("VLM user text = %q, want explicit enhancement language", got)
	}
	if strings.Contains(got, "Respond in Japanese.") {
		t.Fatalf("VLM user text = %q, dataset language overrode the explicit enhancement language", got)
	}
}

// TestMaybeDispatchImage_GlobalVisionPromptDrivesImage locks the moved
// contract: the image description reads its prompt from the global vlm block,
// and a legacy per-family value only applies when the global one is unset.
// Captions follow the explicit enhancement language when set, otherwise the
// knowledge base language (see TestMaybeDispatchImage_DefaultPromptUsesDatasetLanguage).
func TestMaybeDispatchImage_GlobalVisionPromptDrivesImage(t *testing.T) {
	origResolver := resolveTenantModelByType
	defer func() { resolveTenantModelByType = origResolver }()

	for _, tc := range []struct {
		name         string
		inputs       map[string]any
		familyLang   string
		globalPrompt string
		familyPrompt string
		language     string
		want         string
		wantLanguage string
	}{
		{
			name:         "global prompt wins over the family value",
			inputs:       map[string]any{"tenant_id": "t1", "lang": "Japanese"},
			globalPrompt: "global prompt",
			familyPrompt: "family prompt",
			language:     "French",
			want:         "global prompt",
			wantLanguage: "Respond in French.",
		},
		{
			name:         "family prompt still applies when global is unset",
			inputs:       map[string]any{"tenant_id": "t1", "lang": "Japanese"},
			familyPrompt: "family prompt",
			want:         "family prompt",
			wantLanguage: "Respond in Japanese.",
		},
		{
			name:       "language comes from the dataset, not the enhancement settings",
			inputs:     map[string]any{"tenant_id": "t1", "lang": "Japanese"},
			familyLang: "Chinese",
			want:       "Respond in Japanese.",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			drv := &imagePromptCaptureDriver{}
			resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
				return drv, "img-model", "", &modelModule.APIConfig{}, 0, nil
			}
			setups := defaultSetups()
			setups["image"]["lang"] = tc.familyLang
			setups["image"]["system_prompt"] = tc.familyPrompt
			_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), dao.DB, utility.FileTypeVISUAL, "test.png", picturePNG(t),
				tc.inputs, setups, true,
				visionSettings{systemPrompt: tc.globalPrompt, language: tc.language},
			)
			if err != nil {
				t.Fatalf("maybeDispatchImage: %v", err)
			}
			got, ok := firstUserText(drv.captured)
			if !ok {
				t.Fatalf("no user text captured: %#v", drv.captured)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("VLM user text = %q, want %q", got, tc.want)
			}
			if tc.wantLanguage != "" && !strings.Contains(got, tc.wantLanguage) {
				t.Fatalf("VLM user text = %q, want %q", got, tc.wantLanguage)
			}
		})
	}
}

// TestMaybeDispatchImage_ReturnsJSONWithImage pins the output-shape fix:
// the image branch must return a JSON item carrying the `image` attachment
// (data URI) and `doc_type_kwd:"image"`, mirroring Python
// rag/app/picture.py:71-72. Before the fix the branch returned a bare Text
// string with JSON=nil, dropping the image attachment and (on the default
// json path) causing OneChunker/TokenChunker to reject the payload.
func TestMaybeDispatchImage_ReturnsJSONWithImage(t *testing.T) {
	origResolver := resolveTenantModelByType
	defer func() { resolveTenantModelByType = origResolver }()

	drv := &imagePromptCaptureDriver{}
	resolveTenantModelByType = func(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "img-model", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := defaultSetups()
	ctx := t.Context()
	res, dispatched, err := maybeDispatchImage(ctx, parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		map[string]any{"tenant_id": "t1"},
		setups,
		true, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !dispatched {
		t.Fatalf("expected dispatched=true")
	}
	if !res.Produced() {
		t.Fatalf("produced = %t, want json", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1", len(res.JSON))
	}
	item := res.JSON[0].ToMap()
	if got, _ := item["doc_type_kwd"].(string); got != "image" {
		t.Errorf("doc_type_kwd = %q, want \"image\"", got)
	}
	img, _ := item["image"].(string)
	if !strings.HasPrefix(img, "data:") || !strings.Contains(img, ";base64,") {
		t.Errorf("image = %q, want a data URI (data:<mime>;base64,<b64>)", img)
	}
	if txt, _ := item["text"].(string); txt == "" {
		t.Errorf("text field empty; want non-empty VLM description")
	}
}

// TestMaybeDispatchImage_HardcodesJSONOutput verifies the image family
// always emits structured JSON items. Python rag/app/picture.py:chunk()
// has no output format concept — it always returns a structured doc.
func TestMaybeDispatchImage_HardcodesJSONOutput(t *testing.T) {
	origResolver := resolveTenantModelByType
	defer func() { resolveTenantModelByType = origResolver }()

	drv := &imagePromptCaptureDriver{}
	resolveTenantModelByType = func(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "img-model", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := defaultSetups()
	ctx := t.Context()
	res, _, err := maybeDispatchImage(ctx, parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		map[string]any{"tenant_id": "t1"},
		setups,
		true, visionSettings{},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !res.Produced() {
		t.Fatalf("produced = %t, want json", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1", len(res.JSON))
	}
}

// audioTranscribeDriver is a mock ModelDriver whose TranscribeAudio returns a
// fixed transcription, so maybeDispatchAudio can be exercised without a real
// ASR provider.
type audioTranscribeDriver struct {
	modelModule.ModelDriver
	transcription string
}

func (d *audioTranscribeDriver) TranscribeAudio(ctx context.Context, _ *string, _ *string, _ *modelModule.APIConfig, _ *modelModule.ASRConfig, _ *common.ModelUsage) (*modelModule.ASRResponse, error) {
	return &modelModule.ASRResponse{Text: d.transcription}, nil
}

// TestMaybeDispatchAudio_JSONCarriesTranscription pins that the ASR
// transcription is carried in the JSON items (not only in the Text field).
// Before the fix the branch returned Text only with an empty JSON slice, and
// the Invoke switch silently dropped the transcription because it has no
// "json" branch.
func TestMaybeDispatchAudio_JSONCarriesTranscription(t *testing.T) {
	origResolver := resolveTenantModelByType
	defer func() { resolveTenantModelByType = origResolver }()

	const want = "hello world"
	drv := &audioTranscribeDriver{transcription: want}
	resolveTenantModelByType = func(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "asr-model", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := defaultSetups()

	ctx := t.Context()
	res, dispatched, err := maybeDispatchAudio(
		ctx,
		dao.DB,
		utility.FileTypeAURAL,
		"test.mp3",
		[]byte("fake-audio"),
		map[string]any{"tenant_id": "t1"},
		setups,
	)
	if err != nil {
		t.Fatalf("maybeDispatchAudio: %v", err)
	}
	if !dispatched {
		t.Fatalf("expected dispatched=true for AURAL file")
	}
	if !res.Produced() {
		t.Fatalf("produced = %t, want json", res.Produced())
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1 (transcription must be carried as a JSON item)", len(res.JSON))
	}
	if got, _ := res.JSON[0].ToMap()["text"].(string); got != want {
		t.Fatalf("JSON[0].text = %q, want %q", got, want)
	}
	if got, _ := res.JSON[0].ToMap()["doc_type_kwd"].(string); got != "text" {
		t.Fatalf("JSON[0].doc_type_kwd = %q, want text", got)
	}
}

// TestMaybeDispatchAudio_DefaultOutputFormatJson covers that
// maybeDispatchAudio always returns a JSON transcription item.
func TestMaybeDispatchAudio_DefaultOutputFormatJson(t *testing.T) {
	const want = "hello world"
	drv := &audioTranscribeDriver{transcription: want}
	orig := resolveTenantModelByType
	defer func() { resolveTenantModelByType = orig }()
	resolveTenantModelByType = func(ctx context.Context, db *gorm.DB, tenantID string, modelType entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "asr-model", "", &modelModule.APIConfig{}, 0, nil
	}
	setups := map[string]schema.ParserSetup{"audio": {}}
	res, dispatched, err := maybeDispatchAudio(
		context.Background(),
		nil,
		utility.FileTypeAURAL,
		"test.mp3",
		[]byte("fake-audio"),
		map[string]any{"tenant_id": "t1"},
		setups,
	)
	if err != nil {
		t.Fatalf("maybeDispatchAudio: %v", err)
	}
	if !dispatched {
		t.Fatal("expected dispatched=true for AURAL file")
	}
	if !res.Produced() {
		t.Fatalf("default produced = %t, want true", res.Produced())
	}
}

func TestMaybeDispatchImage_UsesConfiguredVLMModel(t *testing.T) {
	origTenantResolver := resolveTenantModelByType
	origModelResolver := resolveModelConfig
	t.Cleanup(func() {
		resolveTenantModelByType = origTenantResolver
		resolveModelConfig = origModelResolver
	})

	tenantResolverCalled := false
	resolveTenantModelByType = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		tenantResolverCalled = true
		return nil, "", "", nil, 0, nil
	}

	var gotRef string
	var gotType entity.ModelType
	drv := &imagePromptCaptureDriver{}
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, modelType entity.ModelType, ref string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		gotRef = ref
		gotType = modelType
		return drv, "custom-vlm", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := defaultSetups()
	setups["image"]["ocr_enabled"] = false
	setups["image"]["image_vision_model_id"] = "custom-vlm@provider"

	_, dispatched, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(),
		dao.DB,
		utility.FileTypeVISUAL,
		"test.png",
		picturePNG(t),
		map[string]any{"tenant_id": "t1"},
		setups,
		true, visionSettings{modelID: "global-vision-model"},
	)
	if err != nil {
		t.Fatalf("maybeDispatchImage: %v", err)
	}
	if !dispatched {
		t.Fatal("expected dispatched=true for VISUAL file")
	}
	if gotRef != "custom-vlm@provider" {
		t.Errorf("model ref = %q, want %q", gotRef, "custom-vlm@provider")
	}
	if gotType != entity.ModelTypeImage2Text {
		t.Errorf("model type = %q, want %q", gotType, entity.ModelTypeImage2Text)
	}
	if tenantResolverCalled {
		t.Error("tenant default resolver must not be called when image parse_method names a VLM model")
	}
}

func TestMaybeDispatchAudio_UsesConfiguredModel(t *testing.T) {
	origTenantResolver := resolveTenantModelByType
	origModelResolver := resolveModelConfig
	t.Cleanup(func() {
		resolveTenantModelByType = origTenantResolver
		resolveModelConfig = origModelResolver
	})

	tenantResolverCalled := false
	resolveTenantModelByType = func(_ context.Context, _ *gorm.DB, _ string, _ entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		tenantResolverCalled = true
		return nil, "", "", nil, 0, nil
	}

	var gotRef string
	var gotType entity.ModelType
	drv := &audioTranscribeDriver{transcription: "transcribed"}
	resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, modelType entity.ModelType, ref string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		gotRef = ref
		gotType = modelType
		return drv, "custom-asr", "", &modelModule.APIConfig{}, 0, nil
	}

	setups := map[string]schema.ParserSetup{
		"audio": {"vlm": map[string]any{"llm_id": "custom-asr@provider"}},
	}
	res, dispatched, err := maybeDispatchAudio(
		t.Context(),
		dao.DB,
		utility.FileTypeAURAL,
		"test.mp3",
		[]byte("fake-audio"),
		map[string]any{"tenant_id": "t1"},
		setups,
	)
	if err != nil {
		t.Fatalf("maybeDispatchAudio: %v", err)
	}
	if !dispatched {
		t.Fatal("expected dispatched=true for AURAL file")
	}
	if gotRef != "custom-asr@provider" {
		t.Errorf("model ref = %q, want %q", gotRef, "custom-asr@provider")
	}
	if gotType != entity.ModelTypeSpeech2Text {
		t.Errorf("model type = %q, want %q", gotType, entity.ModelTypeSpeech2Text)
	}
	if tenantResolverCalled {
		t.Error("tenant default resolver must not be called when audio setup vlm.llm_id is set")
	}
	if len(res.JSON) != 1 || res.JSON[0].ToMap()["text"] != "transcribed" {
		t.Fatalf("unexpected audio result: %#v", res.JSON)
	}
}

// TestImageDecoders_RegisteredFormats checks that the component package can
// decode WebP, BMP, TIFF, PNG, JPEG, and GIF payloads.
func TestImageDecoders_RegisteredFormats(t *testing.T) {
	// Fixed binary fixtures for supported image formats.
	const (
		webpB64 = "UklGRiQAAABXRUJQVlA4IBgAAAAwAQCdASoBAAEAD8D+JaQAA3AA/ua1AAA="
		bmpB64  = "Qk1GAAAAAAAAADYAAAAoAAAAAgAAAAIAAAABACAAAAAAABAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAD/AP8AAP//AAAAAA=="
		tiffB64 = "SUkqABgAAAD/AAD/AAAAAAAAAAAA/wD/DQAAAQMAAQAAAAIAAAABAQMAAQAAAAIAAAACAQMABAAAALoAAAADAQMAAQAAAAEAAAAGAQMAAQAAAAIAAAARAQQAAQAAAAgAAAAVAQMAAQAAAAQAAAAWAQMAAQAAAAIAAAAXAQQAAQAAABAAAAAaAQUAAQAAAMIAAAAbAQUAAQAAAMoAAAAoAQMAAQAAAAIAAABSAQMAAQAAAAEAAAAAAAAACAAIAAgACABIAAAAAQAAAEgAAAABAAAA"
		pngB64  = "iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAYAAABytg0kAAAAFElEQVR4nGP8z8Dwn4GBgYGJAQoAHxcCAk+Uzr4AAAAASUVORK5CYII="
		jpegB64 = "/9j/4AAQSkZJRgABAQAAAQABAAD/2wBDAAgGBgcGBQgHBwcJCQgKDBQNDAsLDBkSEw8UHRofHh0aHBwgJC4nICIsIxwcKDcpLDAxNDQ0Hyc5PTgyPC4zNDL/2wBDAQgJCQwLDBgNDRgyIRwhMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjIyMjL/wAARCAACAAIDASIAAhEBAxEB/8QAHwAAAQUBAQEBAQEAAAAAAAAAAAECAwQFBgcICQoL/8QAtRAAAgEDAwIEAwUFBAQAAAF9AQIDAAQRBRIhMUEGE1FhByJxFDKBkaEII0KxwRVS0fAkM2JyggkKFhcYGRolJicoKSo0NTY3ODk6Q0RFRkdISUpTVFVWV1hZWmNkZWZnaGlqc3R1dnd4eXqDhIWGh4iJipKTlJWWl5iZmqKjpKWmp6ipqrKztLW2t7i5usLDxMXGx8jJytLT1NXW19jZ2uHi4+Tl5ufo6erx8vP09fb3+Pn6/8QAHwEAAwEBAQEBAQEBAQAAAAAAAAECAwQFBgcICQoL/8QAtREAAgECBAQDBAcFBAQAAQJ3AAECAxEEBSExBhJBUQdhcRMiMoEIFEKRobHBCSMzUvAVYnLRChYkNOEl8RcYGRomJygpKjU2Nzg5OkNERUZHSElKU1RVVldYWVpjZGVmZ2hpanN0dXZ3eHl6goOEhYaHiImKkpOUlZaXmJmaoqOkpaanqKmqsrO0tba3uLm6wsPExcbHyMnK0tPU1dbX2Nna4uPk5ebn6Onq8vP09fb3+Pn6/9oADAMBAAIRAxEAPwDi6KKK+UP38//Z"
		gifB64  = "R0lGODdhAgACAIEAAP8AAAAAAAAAAAAAACwAAAAAAgACAAAIBgABCAQQEAA7"
	)

	tests := []struct {
		format string
		b64    string
	}{
		{"webp", webpB64},
		{"bmp", bmpB64},
		{"tiff", tiffB64},
		{"png", pngB64},
		{"jpeg", jpegB64},
		{"gif", gifB64},
	}

	for _, tc := range tests {
		t.Run(tc.format, func(t *testing.T) {
			raw, err := base64.StdEncoding.DecodeString(tc.b64)
			if err != nil {
				t.Fatalf("failed to decode test %s base64: %v", tc.format, err)
			}
			decoded, format, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("image.Decode failed for %s: %v", tc.format, err)
			}
			if format != tc.format {
				t.Errorf("image.Decode format = %q, want %q", format, tc.format)
			}
			if decoded == nil {
				t.Errorf("image.Decode returned nil image for %s", tc.format)
			}
		})
	}
}

func TestMaybeDispatchImageWithoutOCRTextKeepsImage(t *testing.T) {
	original := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	for _, available := range []bool{false, true} {
		deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{empty: true}, available }
		for _, ocrOn := range []bool{true, false} {
			setups := defaultSetups()
			setups["image"]["ocr_enabled"] = ocrOn
			result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t), nil, setups, false, visionSettings{})
			if err != nil {
				t.Fatal(err)
			}
			if !handled || len(result.JSON) != 1 || result.JSON[0].ToMap()["text"] != "" || result.JSON[0].ToMap()["image"] == "" || len(result.Warnings) == 0 {
				t.Fatalf("ocr %v, available %v: result = %+v, handled = %v", ocrOn, available, result, handled)
			}
		}
	}
}

type unhealthyPictureOCRAnalyzer struct {
	deepdoctype.DocAnalyzer
}

func (*unhealthyPictureOCRAnalyzer) Health() bool { return false }

func (*unhealthyPictureOCRAnalyzer) Table() deepdoctype.TableBuilder {
	return deepdoctype.NoopTableBuilder{}
}

func TestMaybeDispatchImageUnhealthyOCRKeepsImage(t *testing.T) {
	original := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	// OCR methods are unimplemented: calling them would panic.
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
		return &unhealthyPictureOCRAnalyzer{}, true
	}
	result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t), nil, defaultSetups(), false, visionSettings{})
	if err != nil || result.Err != nil {
		t.Fatalf("unhealthy OCR should degrade without an error: err = %v, result.Err = %v", err, result.Err)
	}
	if !handled || len(result.JSON) != 1 || result.JSON[0].ToMap()["text"] != "" || result.JSON[0].ToMap()["image"] == "" {
		t.Fatalf("unhealthy OCR should retain an image without text: result = %+v, handled = %v", result, handled)
	}
	// An unhealthy analyzer fails explicitly, is downgraded to a warning at the
	// dispatch boundary, and the image is still retained without text.
	joined := strings.Join(result.Warnings, "\n")
	if !strings.Contains(joined, "image OCR unavailable") || !strings.Contains(joined, "analyzer unavailable") {
		t.Fatalf("missing unhealthy OCR warning: %v", result.Warnings)
	}
}

func TestMaybeDispatchImageRejectsUndecodableBytes(t *testing.T) {
	for _, ocrOn := range []bool{true, false} {
		setups := defaultSetups()
		setups["image"]["ocr_enabled"] = ocrOn
		_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", []byte("bad image"), nil, setups, false, visionSettings{})
		if err == nil || !strings.Contains(err.Error(), "decode") {
			t.Fatalf("ocr=%v: error = %v, want decode error", ocrOn, err)
		}
	}

}

func TestMaybeDispatchImageReleasesAdmissionAfterPanic(t *testing.T) {
	original := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
		panic("OCR analyzer panic")
	}
	data := picturePNG(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("expected OCR analyzer panic")
			}
		}()
		_, _, _ = maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", data, nil, defaultSetups(), false, visionSettings{})
	}()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for range deepdocpdf.DeepDocConcurrency() {
		release, err := parser.AcquireImageMedia(ctx)
		if err != nil {
			t.Fatalf("image admission leaked after panic: %v", err)
		}
		defer release()
	}
}

func TestMaybeDispatchImageDecodesRasterOnlyForOCR(t *testing.T) {
	const magic = "picture-dispatch-raster-test"
	image.RegisterFormat(magic, magic,
		func(io.Reader) (image.Image, error) { return nil, errors.New("raster decoding requested") },
		func(io.Reader) (image.Config, error) { return image.Config{Width: 12, Height: 12}, nil })
	original := resolveModelConfig
	t.Cleanup(func() { resolveModelConfig = original })
	resolveModelConfig = func(context.Context, *gorm.DB, string, entity.ModelType, string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return &imagePromptCaptureDriver{}, "vision", "", &modelModule.APIConfig{}, 0, nil
	}
	for _, tc := range []struct {
		name  string
		ocrOn bool
	}{
		{name: "vlm", ocrOn: false},
		{name: "ocr", ocrOn: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setups := defaultSetups()
			setups["image"]["ocr_enabled"] = tc.ocrOn
			result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL,
				"photo.png", []byte(magic), map[string]any{"tenant_id": "t1"}, setups, true, visionSettings{modelID: "vlm@Provider"})
			if tc.ocrOn {
				if err == nil || !strings.Contains(err.Error(), "raster decoding requested") {
					t.Fatalf("error = %v, want raster decode error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !handled || len(result.JSON) != 1 || result.JSON[0].ToMap()["text"] != "captured" || result.JSON[0].ToMap()["image"] == "" {
				t.Fatalf("VLM result = %+v, handled = %v", result, handled)
			}
		})
	}
}

// TestMaybeDispatchImageOCRSwitch drives the new ocr_enabled shape (no
// parse_method) directly. It locks the switch semantics the dropdown used to
// encode: OCR on runs local OCR regardless of vision enhancement; OCR off with
// enhancement off yields an empty-text image that is still kept, plus a warning
// naming the dead configuration (the #20424 degradation, now diagnosable); OCR
// off with enhancement on runs only the VLM.
// The presence of ocr_enabled must also override a stale parse_method:"ocr".
func TestMaybeDispatchImageOCRSwitch(t *testing.T) {
	original := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() { deepdoctype.NativeDocAnalyzerFactory = original })
	origResolver := resolveTenantModelByType
	t.Cleanup(func() { resolveTenantModelByType = origResolver })
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) { return &pictureOCRAnalyzer{}, true }
	resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return &imagePromptCaptureDriver{}, "vision", "", &modelModule.APIConfig{}, 0, nil
	}

	ocrSetups := func(on bool) map[string]schema.ParserSetup {
		setups := defaultSetups()
		delete(setups["image"], "parse_method")
		setups["image"]["ocr_enabled"] = on
		return setups
	}

	t.Run("ocr-on", func(t *testing.T) {
		res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
			map[string]any{"tenant_id": "t1"}, ocrSetups(true), false, visionSettings{})
		if err != nil || !handled {
			t.Fatalf("err = %v, handled = %v", err, handled)
		}
		if res.JSON[0].ToMap()["text"] != "OCR text" {
			t.Fatalf("text = %v, want OCR text", res.JSON[0].ToMap()["text"])
		}
	})
	t.Run("ocr-off-no-enhancement-keeps-empty", func(t *testing.T) {
		res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
			map[string]any{"tenant_id": "t1"}, ocrSetups(false), false, visionSettings{})
		if err != nil || !handled {
			t.Fatalf("err = %v, handled = %v", err, handled)
		}
		if res.JSON[0].ToMap()["text"] != "" || res.JSON[0].ToMap()["image"] == "" {
			t.Fatalf("want empty text with image retained, got %#v", res.JSON[0])
		}
		if len(res.Warnings) == 0 {
			t.Fatalf("OCR off + enhancement off must warn that the item has no text source, got %v", res.Warnings)
		}
		if !strings.Contains(strings.Join(res.Warnings, "\n"), "the Tokenizer will discard this item") {
			t.Fatalf("missing no-text-source warning: %v", res.Warnings)
		}
	})
	t.Run("ocr-off-vision-only", func(t *testing.T) {
		res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
			map[string]any{"tenant_id": "t1"}, ocrSetups(false), true, visionSettings{})
		if err != nil || !handled {
			t.Fatalf("err = %v, handled = %v", err, handled)
		}
		if res.JSON[0].ToMap()["text"] != "captured" {
			t.Fatalf("text = %v, want captured (VLM only)", res.JSON[0].ToMap()["text"])
		}
	})
	t.Run("switch-beats-stale-ocr-model-id", func(t *testing.T) {
		setups := defaultSetups()
		setups["image"]["ocr_enabled"] = false
		setups["image"]["ocr_model_id"] = "stale-model@Provider" // retired key: dispatch must ignore it
		res, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
			map[string]any{"tenant_id": "t1"}, setups, false, visionSettings{})
		if err != nil {
			t.Fatal(err)
		}
		if res.JSON[0].ToMap()["text"] != "" {
			t.Fatalf("ocr_enabled:false must override a stale ocr_model_id, got text %v", res.JSON[0].ToMap()["text"])
		}
	})
}

// TestMaybeDispatchImageBlankVisionDescriptionWarns covers the third way an
// image can end up with no text: enhancement is permitted, OCR is off, and the
// model answers with nothing usable. The chunk is discarded downstream, so the
// dispatch has to say so rather than return a silent empty item.
func TestMaybeDispatchImageBlankVisionDescriptionWarns(t *testing.T) {
	origResolver := resolveTenantModelByType
	origAnalyzer := deepdoctype.NativeDocAnalyzerFactory
	t.Cleanup(func() {
		resolveTenantModelByType = origResolver
		deepdoctype.NativeDocAnalyzerFactory = origAnalyzer
	})
	// OCR is off, so the analyzer must never run.
	deepdoctype.NativeDocAnalyzerFactory = func() (deepdoctype.DocAnalyzer, bool) {
		panic("OCR analyzer must not be used with the switch off")
	}
	resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return blankAnswerVisionDriver{}, "vision", "", &modelModule.APIConfig{}, 0, nil
	}

	res, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil, utility.FileTypeVISUAL, "photo.png", picturePNG(t),
		map[string]any{"tenant_id": "t1"}, imageSwitchSetups(t, false), true, visionSettings{})
	if err != nil || !handled {
		t.Fatalf("err = %v, handled = %v", err, handled)
	}
	if text, _ := res.JSON[0].ToMap()["text"].(string); strings.TrimSpace(text) != "" {
		t.Fatalf("text = %q, want empty", text)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "the Tokenizer will discard this item") {
		t.Fatalf("blank description must warn, got %v", res.Warnings)
	}
}

// imageSwitchSetups returns the image family in the new contract shape: the
// OCR choice lives in ocr_enabled and parse_method is gone.
func imageSwitchSetups(_ *testing.T, ocrEnabled bool) map[string]schema.ParserSetup {
	setups := defaultSetups()
	delete(setups["image"], "parse_method")
	setups["image"]["ocr_enabled"] = ocrEnabled
	return setups
}

func picturePNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 12, 12))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

// videoTestDriver records the video description request while satisfying only
// the methods the video branch calls. Embedding ModelDriver supplies the rest
// of the interface.
type videoTestDriver struct {
	modelModule.ModelDriver
	name          string
	supportsVideo bool
	mu            sync.Mutex
	calls         int
	modelName     string
	messages      []modelModule.Message
	config        *modelModule.ChatConfig
	answer        string
	err           error
}

func (d *videoTestDriver) Name() string { return d.name }

func (d *videoTestDriver) SupportsVideoURL() bool { return d.supportsVideo }

func (d *videoTestDriver) ChatWithMessages(ctx context.Context, modelName string, messages []modelModule.Message, apiConfig *modelModule.APIConfig, chatModelConfig *modelModule.ChatConfig, usage *common.ModelUsage) (*modelModule.ChatResponse, error) {
	d.mu.Lock()
	d.calls++
	d.modelName = modelName
	d.messages = append([]modelModule.Message(nil), messages...)
	d.config = chatModelConfig
	d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	ans := d.answer
	return &modelModule.ChatResponse{Answer: &ans}, nil
}

func TestMaybeDispatchVideoRequestAndResult(t *testing.T) {
	origResolver := resolveTenantModelByType
	t.Cleanup(func() { resolveTenantModelByType = origResolver })

	drv := &videoTestDriver{name: "vLLM", supportsVideo: true, answer: "a video description"}
	resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "video-model", "model-id", &modelModule.APIConfig{}, 0, nil
	}

	data := []byte("mp4-bytes")
	setups := defaultSetups()
	setups["video"]["prompt"] = "Describe the scene"
	res, handled, err := maybeDispatchVideo(t.Context(), nil, utility.FileTypeVIDEO, "clip.mp4", data,
		map[string]any{"tenant_id": "t1", "lang": "Japanese"}, setups, visionSettings{})
	if err != nil || !handled {
		t.Fatalf("err = %v, handled = %v", err, handled)
	}
	if drv.calls != 1 {
		t.Fatalf("calls = %d, want 1", drv.calls)
	}
	if drv.modelName != "video-model" {
		t.Fatalf("modelName = %q, want video-model", drv.modelName)
	}
	if drv.config == nil || drv.config.Vision == nil || !*drv.config.Vision {
		t.Fatalf("config = %#v, want Vision=true", drv.config)
	}
	if len(drv.messages) != 1 || drv.messages[0].Role != "user" {
		t.Fatalf("messages = %#v, want one user message", drv.messages)
	}
	parts, ok := drv.messages[0].Content.([]interface{})
	if !ok || len(parts) != 2 {
		t.Fatalf("content = %#v, want two content blocks", drv.messages[0].Content)
	}
	videoPart, ok := parts[0].(map[string]any)
	if !ok || videoPart["type"] != "video_url" {
		t.Fatalf("first block = %#v, want video_url", parts[0])
	}
	videoURL, ok := videoPart["video_url"].(map[string]any)
	if !ok {
		t.Fatalf("video_url = %#v, want object", videoPart["video_url"])
	}
	wantURI := "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(data)
	if videoURL["url"] != wantURI {
		t.Fatalf("video url = %#v, want %q", videoURL["url"], wantURI)
	}
	textPart, ok := parts[1].(map[string]any)
	if !ok || textPart["type"] != "text" {
		t.Fatalf("second block = %#v, want text", parts[1])
	}
	if textPart["text"] != "Describe the scene\n\nRespond in Japanese." {
		t.Fatalf("prompt = %#v", textPart["text"])
	}
	if len(res.JSON) != 1 {
		t.Fatalf("JSON len = %d, want 1", len(res.JSON))
	}
	item := res.JSON[0].ToMap()
	if item["text"] != "a video description" || item["doc_type_kwd"] != "text" {
		t.Fatalf("item = %#v, want text item with description", item)
	}
}

func TestMaybeDispatchVideoPromptPrecedence(t *testing.T) {
	origResolver := resolveTenantModelByType
	t.Cleanup(func() { resolveTenantModelByType = origResolver })

	for _, tc := range []struct {
		name       string
		inputs     map[string]any
		global     string
		family     string
		language   string
		wantPrompt string
	}{
		{
			name:       "global prompt and explicit language win",
			inputs:     map[string]any{"tenant_id": "t1", "lang": "Japanese"},
			global:     "global prompt",
			family:     "family prompt",
			language:   "French",
			wantPrompt: "global prompt\n\nRespond in French.",
		},
		{
			name:       "family prompt with dataset language",
			inputs:     map[string]any{"tenant_id": "t1", "lang": "Japanese"},
			family:     "family prompt",
			wantPrompt: "family prompt\n\nRespond in Japanese.",
		},
		{
			name:       "default prompt with dataset language",
			inputs:     map[string]any{"tenant_id": "t1", "lang": "Chinese"},
			wantPrompt: defaultVideoVisionPrompt("Chinese"),
		},
		{
			name:       "explicit language overrides dataset for default prompt",
			inputs:     map[string]any{"tenant_id": "t1", "lang": "Japanese"},
			language:   "French",
			wantPrompt: defaultVideoVisionPrompt("French"),
		},
		{
			name:       "default prompt language",
			inputs:     map[string]any{"tenant_id": "t1"},
			wantPrompt: defaultVideoVisionPrompt("English"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			drv := &videoTestDriver{name: "vLLM", supportsVideo: true, answer: "captured"}
			resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
				return drv, "vision", "", &modelModule.APIConfig{}, 0, nil
			}
			setups := defaultSetups()
			setups["video"]["prompt"] = tc.family
			_, handled, err := maybeDispatchVideo(t.Context(), nil, utility.FileTypeVIDEO, "clip.mp4", []byte("video-bytes"),
				tc.inputs, setups, visionSettings{systemPrompt: tc.global, language: tc.language})
			if err != nil || !handled {
				t.Fatalf("err = %v, handled = %v", err, handled)
			}
			got, ok := firstUserText(drv.messages)
			if !ok {
				t.Fatalf("no text block captured: %#v", drv.messages)
			}
			if got != tc.wantPrompt {
				t.Fatalf("prompt = %q, want %q", got, tc.wantPrompt)
			}
		})
	}
}

func TestMaybeDispatchVideoExplicitModelAndFallback(t *testing.T) {
	origTenant := resolveTenantModelByType
	origModel := resolveModelConfig
	t.Cleanup(func() {
		resolveTenantModelByType = origTenant
		resolveModelConfig = origModel
	})

	t.Run("explicit model reference is used", func(t *testing.T) {
		drv := &videoTestDriver{name: "vLLM", supportsVideo: true, answer: "explicit"}
		var gotRef string
		var gotType entity.ModelType
		tenantCalled := false
		resolveModelConfig = func(_ context.Context, _ *gorm.DB, _ string, modelType entity.ModelType, ref string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
			gotRef = ref
			gotType = modelType
			return drv, "custom-vlm", "custom-id", &modelModule.APIConfig{}, 0, nil
		}
		resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
			tenantCalled = true
			return nil, "", "", nil, 0, errors.New("must not be called")
		}
		res, handled, err := maybeDispatchVideo(t.Context(), nil, utility.FileTypeVIDEO, "clip.mp4", []byte("video-bytes"),
			map[string]any{"tenant_id": "t1"}, defaultSetups(), visionSettings{modelID: "custom@Provider"})
		if err != nil || !handled {
			t.Fatalf("err = %v, handled = %v", err, handled)
		}
		if gotRef != "custom@Provider" || gotType != entity.ModelTypeImage2Text {
			t.Fatalf("resolved ref=%q type=%q", gotRef, gotType)
		}
		if tenantCalled {
			t.Fatal("tenant default resolver must not be called when explicit ref resolves")
		}
		if drv.modelName != "custom-vlm" || res.JSON[0].ToMap()["text"] != "explicit" {
			t.Fatalf("modelName=%q res=%v", drv.modelName, res.JSON)
		}
	})

	t.Run("unresolved explicit reference falls back to tenant default", func(t *testing.T) {
		drv := &videoTestDriver{name: "vLLM", supportsVideo: true, answer: "fallback"}
		tenantCalled := false
		resolveModelConfig = func(context.Context, *gorm.DB, string, entity.ModelType, string) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
			return nil, "", "", nil, 0, errors.New("missing model")
		}
		resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
			tenantCalled = true
			return drv, "tenant-default", "tenant-id", &modelModule.APIConfig{}, 0, nil
		}
		res, handled, err := maybeDispatchVideo(t.Context(), nil, utility.FileTypeVIDEO, "clip.mp4", []byte("video-bytes"),
			map[string]any{"tenant_id": "t1"}, defaultSetups(), visionSettings{modelID: "missing@Provider"})
		if err != nil || !handled {
			t.Fatalf("err = %v, handled = %v", err, handled)
		}
		if !tenantCalled || drv.modelName != "tenant-default" || res.JSON[0].ToMap()["text"] != "fallback" {
			t.Fatalf("tenantCalled=%v modelName=%q res=%v", tenantCalled, drv.modelName, res.JSON)
		}
	})
}

func TestMaybeDispatchVideoUnsupportedDriver(t *testing.T) {
	origResolver := resolveTenantModelByType
	t.Cleanup(func() { resolveTenantModelByType = origResolver })

	drv := &videoTestDriver{name: "Google", supportsVideo: false, answer: "must not be called"}
	resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "gemini-model", "", &modelModule.APIConfig{}, 0, nil
	}
	_, handled, err := maybeDispatchVideo(t.Context(), nil, utility.FileTypeVIDEO, "clip.mp4", []byte("video-bytes"),
		map[string]any{"tenant_id": "t1"}, defaultSetups(), visionSettings{})
	if !handled {
		t.Fatal("handled = false, want true")
	}
	if err == nil {
		t.Fatal("err = nil, want unsupported driver error")
	}
	if !strings.Contains(err.Error(), `parser: video model provider "Google" does not support video input`) {
		t.Fatalf("err = %v", err)
	}
	if !errors.Is(err, errVideoInputUnsupported) {
		t.Fatalf("err = %v, want errVideoInputUnsupported", err)
	}
	if groupModelFailoverCanRetry(err) || groupModelFailoverCanRetry(errVideoInputUnsupported) {
		t.Fatal("unsupported video input must not be retryable for group failover")
	}
	if drv.calls != 0 {
		t.Fatalf("ChatWithMessages calls = %d, want 0", drv.calls)
	}
}

func TestMaybeDispatchVideoErrors(t *testing.T) {
	origResolver := resolveTenantModelByType
	t.Cleanup(func() { resolveTenantModelByType = origResolver })

	providerErr := errors.New("provider failed")

	tests := []struct {
		name      string
		inputs    map[string]any
		binary    []byte
		resolver  func() (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error)
		wantText  string
		wantIsErr error
	}{
		{
			name:     "missing tenant",
			inputs:   map[string]any{},
			binary:   []byte("video-bytes"),
			wantText: "tenant_id",
		},
		{
			name:     "empty payload",
			inputs:   map[string]any{"tenant_id": "t1"},
			binary:   nil,
			wantText: "empty",
		},
		{
			name:   "no usable model",
			inputs: map[string]any{"tenant_id": "t1"},
			binary: []byte("video-bytes"),
			resolver: func() (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
				return nil, "", "", nil, nil
			},
			wantText: "no usable vision model",
		},
		{
			name:   "blank answer",
			inputs: map[string]any{"tenant_id": "t1"},
			binary: []byte("video-bytes"),
			resolver: func() (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
				return &videoTestDriver{name: "vLLM", supportsVideo: true, answer: "   "}, "video-model", "", &modelModule.APIConfig{}, nil
			},
			wantText: "empty description",
		},
		{
			name:   "provider error wrapped",
			inputs: map[string]any{"tenant_id": "t1"},
			binary: []byte("video-bytes"),
			resolver: func() (modelModule.ModelDriver, string, string, *modelModule.APIConfig, error) {
				return &videoTestDriver{name: "vLLM", supportsVideo: true, err: providerErr}, "video-model", "", &modelModule.APIConfig{}, nil
			},
			wantText:  "provider failed",
			wantIsErr: providerErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
				if tc.resolver == nil {
					t.Error("model resolver must not be called")
					return nil, "", "", nil, 0, errors.New("unexpected resolver call")
				}
				drv, name, id, cfg, err := tc.resolver()
				return drv, name, id, cfg, 0, err
			}
			_, handled, err := maybeDispatchVideo(t.Context(), nil, utility.FileTypeVIDEO, "clip.mp4", tc.binary,
				tc.inputs, defaultSetups(), visionSettings{})
			if !handled {
				t.Fatal("handled = false, want true")
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantText) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantText)
			}
			if tc.wantIsErr != nil && !errors.Is(err, tc.wantIsErr) {
				t.Fatalf("err = %v, want errors.Is(%v)", err, tc.wantIsErr)
			}
		})
	}
}

func TestMaybeDispatchVideoPassThrough(t *testing.T) {
	original := resolveTenantModelByType
	t.Cleanup(func() { resolveTenantModelByType = original })
	resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		t.Fatal("model resolver must not be called for a pass-through")
		return nil, "", "", nil, 0, nil
	}
	inputs := map[string]any{"tenant_id": "t1"}

	_, handled, err := maybeDispatchVideo(t.Context(), nil, utility.FileTypeVIDEO, "clip.mov", []byte("mov-bytes"), inputs, map[string]schema.ParserSetup{}, visionSettings{})
	if handled || err != nil {
		t.Fatalf("handled = %v, err = %v, want pass-through without a video setup", handled, err)
	}
	_, handled, err = maybeDispatchVideo(t.Context(), nil, utility.FileTypeVISUAL, "photo.jpg", []byte("jpeg-bytes"), inputs, defaultSetups(), visionSettings{})
	if handled || err != nil {
		t.Fatalf("handled = %v, err = %v, want pass-through for non-video files", handled, err)
	}
}

func TestVideoMIME(t *testing.T) {
	for _, tc := range []struct {
		filename string
		want     string
	}{
		{"clip.mp4", "video/mp4"},
		{"clip.MOV", "video/quicktime"},
		{"clip.avi", "video/x-msvideo"},
		{"clip.mkv", "video/x-matroska"},
		{"clip.webm", "video/webm"},
		{"clip.flv", "video/x-flv"},
		{"clip.mpeg", "video/mpeg"},
		{"clip.mpg", "video/mpeg"},
		{"clip.wmv", "video/x-ms-wmv"},
		{"clip.3gp", "video/3gpp"},
		{"clip.3gpp", "video/3gpp"},
		{"clip.rm", "application/vnd.rn-realmedia"},
		{"clip.rmvb", "application/vnd.rn-realmedia"},
		{"clip.asf", "video/x-ms-asf"},
		{"clip.dat", "video/mpeg"},
		{"clip.asx", "video/x-ms-asf"},
		{"clip.wvx", "video/x-ms-wvx"},
		{"clip.mpe", "video/mpeg"},
		{"clip.mpa", "video/mpeg"},
		{"clip.unknown", "video/mp4"},
		{"no-extension", "video/mp4"},
	} {
		if got := videoMIME(tc.filename); got != tc.want {
			t.Errorf("videoMIME(%q) = %q, want %q", tc.filename, got, tc.want)
		}
	}
}

func TestParserComponentInvokeVideoWithPictureConfig(t *testing.T) {
	origResolver := resolveTenantModelByType
	t.Cleanup(func() { resolveTenantModelByType = origResolver })

	drv := &videoTestDriver{name: "vLLM", supportsVideo: true, answer: "video description"}
	resolveTenantModelByType = func(context.Context, *gorm.DB, string, entity.ModelType) (modelModule.ModelDriver, string, string, *modelModule.APIConfig, int, error) {
		return drv, "video-model", "", &modelModule.APIConfig{}, 0, nil
	}

	component, err := NewParserComponent(map[string]any{
		"enable_vision_enhancement": false,
		"vlm":                       map[string]any{"llm_id": ""},
		"image":                     map[string]any{"ocr_enabled": true},
		"video":                     map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := component.Invoke(t.Context(), nil, map[string]any{
		"name":      "movie.mp4",
		"file_type": "video",
		"binary":    []byte("mp4-bytes"),
		"tenant_id": "t1",
	})
	if err != nil {
		t.Fatal(err)
	}
	items, ok := out["json"].([]parser.DocItem)
	if !ok || len(items) != 1 {
		t.Fatalf("json = %T/%d, want one text item", out["json"], len(items))
	}
	if got := items[0].ToMap()["text"]; got != "video description" {
		t.Fatalf("text = %#v, want video description", got)
	}
}

// T9: an empty instance reference failing to resolve must degrade to a warning
// and keep the image, matching the baseline empty-ref policy.
func TestMaybeDispatchImageEmptyRefHookErrorDegrades(t *testing.T) {
	prev := resolveImagePageServiceHook
	t.Cleanup(func() { resolveImagePageServiceHook = prev })
	resolveImagePageServiceHook = func(context.Context, *gorm.DB, string, string) (deepdocpdf.PageParser, error) {
		return nil, errors.New("inference endpoint unreachable")
	}
	result, handled, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil,
		utility.FileTypeVISUAL, "photo.png", picturePNG(t), nil, defaultSetups(), false, visionSettings{})
	if err != nil || result.Err != nil {
		t.Fatalf("empty ref hook error must degrade to warning, got err=%v result.Err=%v", err, result.Err)
	}
	if !handled || len(result.JSON) != 1 {
		t.Fatalf("handled = %v, json len = %d, want image retained", handled, len(result.JSON))
	}
	item := result.JSON[0].ToMap()
	if item["text"] != "" || item["image"] == "" {
		t.Fatalf("image item = %+v, want empty text and retained image", item)
	}
	joined := strings.Join(result.Warnings, "\n")
	if !strings.Contains(joined, "image OCR unavailable") || !strings.Contains(joined, "inference endpoint unreachable") {
		t.Fatalf("warnings = %q, want the OCR degradation warning", joined)
	}
}

// T9: an explicit instance reference failing to resolve is a configuration
// error and must fail the parse.
func TestMaybeDispatchImageExplicitRefHookErrorFails(t *testing.T) {
	prev := resolveImagePageServiceHook
	t.Cleanup(func() { resolveImagePageServiceHook = prev })
	resolveImagePageServiceHook = func(context.Context, *gorm.DB, string, string) (deepdocpdf.PageParser, error) {
		return nil, errors.New("invalid instance")
	}
	setups := defaultSetups()
	setups["image"]["layout_recognizer"] = "tenant-model-id"
	_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil,
		utility.FileTypeVISUAL, "photo.png", picturePNG(t), nil, setups, false, visionSettings{})
	if !errors.Is(err, errImageInstanceResolution) {
		t.Fatalf("err = %v, want errImageInstanceResolution", err)
	}
}

// T9 regression guard: a hook returning (nil, nil) violates its contract and
// must fail loud instead of falling back silently.
func TestMaybeDispatchImageNilParserFailsLoud(t *testing.T) {
	prev := resolveImagePageServiceHook
	t.Cleanup(func() { resolveImagePageServiceHook = prev })
	resolveImagePageServiceHook = func(context.Context, *gorm.DB, string, string) (deepdocpdf.PageParser, error) {
		return nil, nil
	}
	_, _, err := maybeDispatchImage(t.Context(), parser.NewPictureParser(), nil,
		utility.FileTypeVISUAL, "photo.png", picturePNG(t), nil, defaultSetups(), false, visionSettings{})
	if !errors.Is(err, errImageInstanceResolution) {
		t.Fatalf("err = %v, want errImageInstanceResolution for (nil, nil) hook", err)
	}
}
