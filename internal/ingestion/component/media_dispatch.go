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

// Media dispatch runs image OCR, table structure recognition, optional vision
// enhancement, audio transcription, and video dispatch at the component layer.

package component

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"go.uber.org/zap"

	agentruntime "ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	imageparser "ragflow/internal/deepdoc/parser/image"
	deepdocpdf "ragflow/internal/deepdoc/parser/pdf"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"

	"gorm.io/gorm"
)

// Video dispatch: IMAGE2TEXT vision chat ---

// errVideoInputUnsupported marks a driver that has no video_url support. It is
// a capability mismatch, not member ill-health, so group failover must not flip
// the member inactive for it.
var errVideoInputUnsupported = errors.New("video input is not supported by the selected model")

type videoInputUnsupportedError struct {
	provider string
}

func (e *videoInputUnsupportedError) Error() string {
	return fmt.Sprintf("parser: video model provider %q does not support video input; select a vision model served through vLLM or an OpenAI-API-compatible provider", e.provider)
}

func (e *videoInputUnsupportedError) Is(target error) bool {
	return target == errVideoInputUnsupported
}

func maybeDispatchVideo(
	ctx context.Context,
	db *gorm.DB,
	fileType utility.FileType,
	filename string,
	binary []byte,
	inputs map[string]any,
	setups map[string]schema.ParserSetup,
	vision visionSettings,
) (parser.ParseResult, bool, error) {
	if fileType != utility.FileTypeVIDEO {
		return parser.ParseResult{}, false, nil
	}
	setup, ok := setups["video"]
	if !ok {
		return parser.ParseResult{}, false, nil
	}

	tenantID := getStringOr(inputs, "tenant_id", "")
	if tenantID == "" {
		return parser.ParseResult{}, true, fmt.Errorf("parser: video requires tenant_id")
	}
	if len(binary) == 0 {
		return parser.ParseResult{}, true, fmt.Errorf("parser: video payload is empty")
	}

	// A video has no other text source, so its vision description always runs
	// regardless of enable_vision_enhancement, just as audio always runs ASR.
	lang := resolveVisionLanguage(inputs, vision.language)
	prompt := common.FirstNonEmpty(vision.systemPrompt, getStringOr(setup, "prompt", ""))
	if prompt == "" {
		prompt = defaultVideoVisionPrompt(lang)
	} else {
		prompt += "\n\n" + visionResponseLanguageInstruction(lang)
	}
	dataURI := "data:" + videoMIME(filename) + ";base64," + base64.StdEncoding.EncodeToString(binary)
	messages := []modelModule.Message{{
		Role: "user",
		Content: []interface{}{
			map[string]any{"type": "video_url", "video_url": map[string]any{"url": dataURI}},
			map[string]any{"type": "text", "text": prompt},
		},
	}}
	visionFlag := true

	modelRef := vision.modelID
	var target *visionTarget
	var answer string
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeImage2Text, modelRef,
		func(ctx context.Context) (*visionTarget, error) {
			target = nil
			t, err := resolveVisionTarget(ctx, db, tenantID, modelRef, "video")
			if err != nil {
				return nil, fmt.Errorf("parser: video vision model: %w", err)
			}
			return t, nil
		}, nil,
		func(ctx context.Context, t *visionTarget) error {
			target = t
			if !modelModule.SupportsVideoURL(t.driver) {
				return &videoInputUnsupportedError{provider: t.driver.Name()}
			}
			chatModel := modelModule.NewChatModel(t.driver, &t.modelName, t.apiConfig)
			finish := agentruntime.TrackIO(ctx, "Parser", "VLM", "media=video")
			r, invErr := chatModel.ChatWithMessages(ctx, messages, &modelModule.ChatConfig{Vision: &visionFlag}, nil)
			finish()
			if invErr != nil {
				return fmt.Errorf("parser: video vision model: %w", invErr)
			}
			if r != nil && r.Answer != nil {
				answer = *r.Answer
			}
			return nil
		},
		func(t *visionTarget) string { return t.modelID },
		func(failErr error) bool {
			return target != nil && target.fromGroup && groupModelFailoverCanRetry(failErr)
		})
	if err != nil {
		return parser.ParseResult{}, true, err
	}
	text := strings.TrimSpace(answer)
	if text == "" {
		return parser.ParseResult{}, true, fmt.Errorf("parser: video vision model returned an empty description")
	}
	return parser.ParseResult{JSON: []parser.DocItem{parser.NewTextJSONItem(text)}}, true, nil
}

// videoMIME maps every video container in utility's backend video extension
// set to its MIME type, defaulting to video/mp4.
func videoMIME(filename string) string {
	switch strings.ToLower(strings.TrimPrefix(filepath.Ext(strings.TrimSpace(filename)), ".")) {
	case "mp4":
		return "video/mp4"
	case "avi":
		return "video/x-msvideo"
	case "mkv":
		return "video/x-matroska"
	case "mov":
		return "video/quicktime"
	case "webm":
		return "video/webm"
	case "flv":
		return "video/x-flv"
	case "mpeg", "mpg", "mpe", "mpa", "dat":
		return "video/mpeg"
	case "wmv":
		return "video/x-ms-wmv"
	case "3gp", "3gpp":
		return "video/3gpp"
	case "rm", "rmvb":
		return "application/vnd.rn-realmedia"
	case "asf", "asx":
		return "video/x-ms-asf"
	case "wvx":
		return "video/x-ms-wvx"
	default:
		return "video/mp4"
	}
}

// maybeDispatchImage extracts local or selected-model OCR (native text for SVG)
// and emits structured table/text/figure items when the page pipeline finds
// them. Without a table it keeps the single whole-image item; with a table it
// emits text and table/figure crops instead, matching PDF page output.
func maybeDispatchImage(
	ctx context.Context,
	p parser.ParseResultProducer,
	db *gorm.DB,
	fileType utility.FileType,
	filename string,
	binary []byte,
	inputs map[string]any,
	setups map[string]schema.ParserSetup,
	enableVisionEnhancement bool,
	vision visionSettings,
) (parser.ParseResult, bool, error) {
	if fileType != utility.FileTypeVISUAL {
		return parser.ParseResult{}, false, nil
	}
	setup, ok := setups["image"]
	if !ok {
		return parser.ParseResult{}, false, nil
	}
	// The image setup reaches this point in the unified contract (normalized at
	// the parser boundary): parse_method is an engine token, layout_recognizer
	// is the engine's instance/model reference, and image_vision_model_id is the
	// per-image VLM override. Direct callers must supply the same shape.
	engine := strings.TrimSpace(getStringOr(setup, "parse_method", "deepdoc"))
	instanceRef := strings.TrimSpace(getStringOr(setup, "layout_recognizer", ""))
	useOCR := imageSetupRunsOCR(setup)
	release, err := parser.AcquireImageMedia(ctx)
	if err != nil {
		return parser.ParseResult{}, true, err
	}
	defer release()
	if len(binary) == 0 || len(binary) > media.ImageMaxBytes() {
		return parser.ParseResult{}, true, fmt.Errorf("parser: image payload exceeds size limits")
	}
	sourceSize := len(binary)
	if mime := media.MetafileMIMEForExtension(strings.ToLower(filepath.Ext(filename))); mime != "" {
		if _, raster, transcoded, err := media.TranscodeImage(ctx, mime, binary); err != nil {
			return parser.ParseResult{}, true, fmt.Errorf("parser: %w", err)
		} else if transcoded {
			binary = raster
		}
	}
	// SVG carries its text in the document, so XML text is extracted first.
	// When an image transcoder is registered for SVG, rasterize it so vision
	// enhancement, chunk image display, and OCR fallback (when XML text is
	// empty, e.g. path-outlined text) work uniformly.
	isSVG := isSVGFilename(filename)
	var text string
	var ocrErr error
	var blocks []imageparser.Block
	var rasterizedMIME string
	var rasterizedData []byte
	var svgTranscodeErr error
	if isSVG {
		text, err = extractSVGText(ctx, binary)
		if err != nil {
			return parser.ParseResult{}, true, err
		}
		if outMIME, outData, transcoded, terr := media.TranscodeImage(ctx, "image/svg+xml", binary); transcoded {
			if err := ctx.Err(); err != nil {
				return parser.ParseResult{}, true, err
			}
			if terr != nil {
				svgTranscodeErr = terr
			} else if strings.HasPrefix(outMIME, "image/") && outMIME != "image/svg+xml" && len(outData) > 0 {
				if len(outData) > media.ImageMaxBytes() {
					svgTranscodeErr = fmt.Errorf("rasterized image exceeds %d-byte limit", media.ImageMaxBytes())
				} else {
					rasterizedMIME = outMIME
					rasterizedData = outData
				}
			}
		}
		if len(rasterizedData) > 0 && useOCR && strings.TrimSpace(text) == "" {
			var img image.Image
			if engine == "deepdoc" {
				img, ocrErr = decodeDispatchImage(rasterizedData, true)
			}
			if ocrErr == nil {
				text, blocks, ocrErr = runImageOCR(ctx, db, engine, instanceRef, inputs, img, rasterizedData, release)
			}
		}
	} else {
		img, err := decodeDispatchImage(binary, useOCR && engine == "deepdoc")
		if err != nil {
			return parser.ParseResult{}, true, err
		}
		if useOCR {
			text, blocks, ocrErr = runImageOCR(ctx, db, engine, instanceRef, inputs, img, binary, release)
		}
	}
	release()
	parsed := dispatchParse(ctx, p, fileType, filename, binary, setups, progress.Window{})
	if parsed.Err != nil {
		return parsed, true, parsed.Err
	}
	if len(parsed.JSON) == 0 {
		return parsed, true, fmt.Errorf("parser: image parser returned no image item")
	}
	if parsed.File != nil && len(binary) != sourceSize {
		parsed.File["size"] = sourceSize
	}
	imageItem := parsed.JSON[0].ToMap()
	if len(rasterizedData) > 0 {
		imageItem["image"] = "data:" + rasterizedMIME + ";base64," + base64.StdEncoding.EncodeToString(rasterizedData)
	}
	imageData, _ := imageItem["image"].(string)
	hasTables := imageHasTables(blocks)
	var items []parser.DocItem
	if hasTables {
		items = imageBlockItems(blocks)
	} else {
		imageItem["text"] = text
		items = []parser.DocItem{parser.DocItemFromMap(imageItem)}
	}
	if svgTranscodeErr != nil {
		parsed.Warnings = append(parsed.Warnings, fmt.Sprintf("image SVG rasterization unavailable: %v", svgTranscodeErr))
	}
	if ocrErr != nil {
		if errors.Is(ocrErr, errImageInstanceResolution) {
			return parsed, true, ocrErr
		}
		parsed.Warnings = append(parsed.Warnings, fmt.Sprintf("image OCR unavailable: %v", ocrErr))
	} else if isSVG && strings.TrimSpace(text) == "" && !hasTables {
		parsed.Warnings = append(parsed.Warnings, "image SVG contains no text")
	} else if useOCR && strings.TrimSpace(text) == "" && !hasTables {
		parsed.Warnings = append(parsed.Warnings, "image OCR returned no text")
	}
	if !useOCR && !enableVisionEnhancement {
		// Neither text source is enabled: local OCR is off and the vision
		// description is not permitted. The item still carries the image, but the
		// Tokenizer's retrievability filter drops chunks that have no text and no
		// surrounding context, so this document indexes nothing. Say so instead of
		// silently returning an empty result.
		parsed.Warnings = append(parsed.Warnings,
			"image has no text source: OCR is off and vision enhancement is disabled, so the Tokenizer will discard this item")
	}
	if err := ctx.Err(); err != nil {
		return parsed, true, err
	}
	if enableVisionEnhancement && isSVG && len(rasterizedData) == 0 {
		// Vision providers take raster images; raw SVG is not sent to them.
		parsed.Warnings = append(parsed.Warnings, "image VLM enhancement skipped: SVG is not rasterized for vision models")
	} else if enableVisionEnhancement {
		// The per-image VLM reference overrides the global model only while OCR
		// is off — that is what the control's help text promises, and OCR-on
		// captions should follow the global choice. The stored override is kept
		// so turning OCR off again restores it. Empty means "use the global
		// vlm.llm_id"; parse_method is an engine token, never a VLM selector.
		// describeImage resolves the tenant default when neither is set.
		imageVision := vision
		if !useOCR {
			if ref := strings.TrimSpace(getStringOr(setup, "image_vision_model_id", "")); ref != "" {
				imageVision.modelID = ref
			}
		}
		description, warnings := describeImage(ctx, db, imageData, getStringOr(inputs, "tenant_id", ""), setup, inputs, imageVision)
		parsed.Warnings = append(parsed.Warnings, warnings...)
		if description != "" {
			if hasTables {
				if imageData != "" {
					items = append(items, parser.ImageItem{Text: description, Image: imageData})
				} else {
					items = append(items, parser.NewTextJSONItem(description))
				}
			} else {
				imageItem["text"] = text
				appendItemText(imageItem, description)
				items[0] = parser.DocItemFromMap(imageItem)
			}
		} else if strings.TrimSpace(text) == "" && !hasTables {
			// Enhancement was permitted and the model produced nothing usable,
			// so the item still has no text at all. Without this the chunk is
			// dropped downstream with no trace, which is what the two other
			// empty-text warnings above exist to prevent.
			parsed.Warnings = append(parsed.Warnings,
				"image has no searchable text: the vision model returned no description, so the Tokenizer will discard this item")
		}
	}
	parsed.JSON = items
	return parsed, true, nil
}

// runImageOCR runs local DeepDoc OCR/layout parsing or a selected remote OCR
// model against one image. When a remote OCR model is selected, release is
// called early so media admission does not span database lookup or network I/O.
// errImageInstanceResolution marks a failure to resolve an explicitly selected
// DeepDoc instance. Unlike an OCR execution failure it is a configuration error
// and must fail the parse instead of being downgraded to a warning. A failure
// with an empty reference is treated as an OCR execution failure and degrades to
// a warning at the dispatch boundary (maybeDispatchImage).
var errImageInstanceResolution = errors.New("deepdoc instance resolution failed")

// resolveImagePageServiceHook resolves a page-level parser for the image path.
// A nil result keeps the in-process analyzer path; a routing build installs it
// so remote instances use the unified /parse/page protocol.
var resolveImagePageServiceHook = func(_ context.Context, _ *gorm.DB, _ string, _ string) (deepdocpdf.PageParser, error) {
	// The default (non-routing) build parses images in-process through the same
	// PageParser seam as PDF; a local parser here keeps runImageOCR on the single
	// unified pipeline. A routing build replaces this hook to select remote.
	return deepdocpdf.NewLocalPageParser(
		deepdocpdf.NewParser(deepdoctype.DefaultParserConfig()),
		deepdoctype.NativeDocAnalyzerFactory,
	), nil
}

func runImageOCR(
	ctx context.Context,
	db *gorm.DB,
	engine string,
	instanceRef string,
	inputs map[string]any,
	img image.Image,
	rawBytes []byte,
	release func(),
) (string, []imageparser.Block, error) {
	if engine != "paddleocr" {
		ref := strings.TrimSpace(instanceRef)
		tenantID := getStringOr(inputs, "tenant_id", "")
		// Remote instances use the unified page-level service. A nil parser
		// violates the hook contract and fails loud below.
		if pageParser, perr := resolveImagePageServiceHook(ctx, db, tenantID, ref); perr != nil {
			if ref != "" {
				return "", nil, fmt.Errorf("%w: %v", errImageInstanceResolution, perr)
			}
			return "", nil, perr
		} else if pageParser != nil {
			finish := agentruntime.TrackIO(ctx, "DeepDOC", "image page parse", "media=image")
			blocks, err := imageparser.ParseViaPageService(ctx, img, pageParser)
			finish()
			if err != nil {
				return "", nil, err
			}
			return imageBlockText(blocks), blocks, nil
		}
		// The unified page-service hook always returns a parser, so reaching
		// here would mean a resolver returned (nil, nil) — fail loud.
		return "", nil, fmt.Errorf("%w: no image page parser resolved", errImageInstanceResolution)
	}
	release()
	finish := agentruntime.TrackIO(ctx, "Parser", "OCR model", "media=image backend=selected")
	text, err := extractSelectedImageOCR(ctx, db, getStringOr(inputs, "tenant_id", ""), instanceRef, rawBytes)
	finish()
	return text, nil, err
}

// decodeDispatchImage validates dimensions and raster limits for all image
// sources, decoding pixels only when local DeepDoc OCR needs them.
func decodeDispatchImage(data []byte, decodeRaster bool) (image.Image, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("parser: decode image: %w", err)
	}
	if config.Width <= 0 || config.Height <= 0 {
		return nil, fmt.Errorf("parser: image has invalid dimensions %dx%d", config.Width, config.Height)
	}
	// Length/width are unbounded (mirrors ); the decoded
	// raster byte ceiling is opt-in via RAGFLOW_IMAGE_RASTER_MAX_BYTES (0 =
	// unlimited).
	if err := parser.CheckImageRasterLimit(config.Width, config.Height); err != nil {
		return nil, fmt.Errorf("parser: %w", err)
	}
	// VLM and PaddleOCR consume the original bytes; only DeepDoc needs a raster.
	if !decodeRaster {
		return nil, nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("parser: decode image: %w", err)
	}
	return img, nil
}

// imageBlockText is the flat OCR text used by the single-image fallback and
// the vision-description path. Table content stays in the table items.
func imageBlockText(blocks []imageparser.Block) string {
	texts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Kind != imageparser.BlockText && block.Kind != imageparser.BlockImage {
			continue
		}
		if text := strings.TrimSpace(block.Text); text != "" {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, "\n")
}

func imageHasTables(blocks []imageparser.Block) bool {
	for _, block := range blocks {
		if block.Kind == imageparser.BlockTable && block.Table != nil {
			return true
		}
	}
	return false
}

func imageBlockItems(blocks []imageparser.Block) []parser.DocItem {
	items := make([]parser.DocItem, 0, len(blocks))
	for _, block := range blocks {
		switch block.Kind {
		case imageparser.BlockText:
			if strings.TrimSpace(block.Text) == "" {
				continue
			}
			items = append(items, parser.TextItem{Text: block.Text})
		case imageparser.BlockTable:
			if block.Table == nil {
				continue
			}
			extra := map[string]any{"layout": "table"}
			if uri := encodeMediaImage(block.Image); uri != "" {
				extra["image"] = uri
			}
			items = append(items, parser.TableItem{Table: block.Table, Extra: extra})
		case imageparser.BlockImage:
			if uri := encodeMediaImage(block.Image); uri != "" {
				items = append(items, parser.ImageItem{
					Text:  block.Text,
					Image: uri,
					Extra: map[string]any{"layout": "figure"},
				})
			}
		}
	}
	return items
}

func encodeMediaImage(img image.Image) string {
	if img == nil {
		return ""
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// visionTarget is one resolved IMAGE2TEXT target for an image or video
// description call.
type visionTarget struct {
	driver    modelModule.ModelDriver
	modelName string
	// modelID: the tenant-model ID (a gp- member when modelRef is a gp-
	// group) the target resolved from; the flip retires exactly it.
	modelID   string
	apiConfig *modelModule.APIConfig
	// fromGroup: the target was resolved from the gp- group member. A
	// fallback to the tenant default says nothing about any member's
	// health, so its failures must not flip one.
	fromGroup bool
}

// resolveVisionTarget resolves the per-call IMAGE2TEXT target or the tenant
// default, logging a per-call fallback warning when the explicit reference
// does not resolve. media names the calling dispatch in that warning.
func resolveVisionTarget(ctx context.Context, db *gorm.DB, tenantID, modelRef, media string) (*visionTarget, error) {
	target := &visionTarget{}
	var err error
	primary := false
	if modelRef != "" {
		target.driver, target.modelName, target.modelID, target.apiConfig, _, err = resolveModelConfig(ctx, db, tenantID, entity.ModelTypeImage2Text, modelRef)
		if err == nil {
			primary = true
		} else {
			common.Warn(fmt.Sprintf("media dispatch %s: per-call VLM resolve failed, falling back to tenant default", media),
				zap.String("modelRef", modelRef), zap.String("tenant", tenantID), zap.Error(err))
			target.driver, target.modelName, target.modelID, target.apiConfig, _, err = resolveTenantModelByType(ctx, db, tenantID, entity.ModelTypeImage2Text)
		}
	} else {
		target.driver, target.modelName, target.modelID, target.apiConfig, _, err = resolveTenantModelByType(ctx, db, tenantID, entity.ModelTypeImage2Text)
	}
	if err == nil && target.driver == nil {
		err = fmt.Errorf("no usable vision model")
	}
	if err != nil {
		return nil, err
	}
	_, refIsGroup := common.ParseGroupModelRef(modelRef)
	target.fromGroup = refIsGroup && primary
	return target, nil
}

func describeImage(
	ctx context.Context,
	db *gorm.DB,
	dataURI string,
	tenantID string,
	setup schema.ParserSetup,
	inputs map[string]any,
	vision visionSettings,
) (string, []string) {
	// --- Optional VLM description ---
	// An explicit enhancement language wins; otherwise captions follow the
	// knowledge base language, which also drives tokenization. The family
	// setup's lang is not consulted here because it is an OCR engine input
	// (see pdf_vision_dispatch.go).
	lang := resolveVisionLanguage(inputs, vision.language)
	if tenantID == "" {
		return "", []string{"image VLM enhancement skipped: tenant ID is missing"}
	}

	// Use the selected description model or the tenant default. Group
	// failover: resolution errors are terminal; only an invocation that
	// actually targeted a resolved gp- member flips it inactive and replays.
	modelRef := vision.modelID

	// The global enhancement prompt wins; the image family's legacy system_prompt
	// (the key the parser's image branch used) stays readable for canvases
	// saved before the move. Do NOT read setup["prompt"] here — that key is for
	// the video family, not image.
	prompt := common.FirstNonEmpty(vision.systemPrompt, getStringOr(setup, "system_prompt", ""))
	if prompt == "" {
		prompt = defaultImageVisionPrompt(lang)
	} else {
		prompt += "\n\n" + visionResponseLanguageInstruction(lang)
	}
	messages := []modelModule.Message{{
		Role: "user",
		Content: []interface{}{
			map[string]any{"type": "text", "text": prompt},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURI}},
		},
	}}
	visionFlag := true
	var target *visionTarget
	var resp *modelModule.ChatResponse
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeImage2Text, modelRef,
		func(ctx context.Context) (*visionTarget, error) {
			target = nil
			return resolveVisionTarget(ctx, db, tenantID, modelRef, "image")
		}, nil,
		func(ctx context.Context, t *visionTarget) error {
			target = t
			chatModel := modelModule.NewChatModel(t.driver, &t.modelName, t.apiConfig)
			finish := agentruntime.TrackIO(ctx, "Parser", "VLM", "media=image")
			r, invErr := chatModel.ChatWithMessages(ctx, messages, &modelModule.ChatConfig{Vision: &visionFlag}, nil)
			finish()
			resp = r
			return invErr
		},
		func(t *visionTarget) string { return t.modelID },
		func(failErr error) bool {
			return target != nil && target.fromGroup && groupModelFailoverCanRetry(failErr)
		})
	if err != nil {
		return "", []string{fmt.Sprintf("image VLM enhancement failed: %v", err)}
	}
	vlmText := ""
	if resp != nil && resp.Answer != nil {
		vlmText = strings.TrimSpace(*resp.Answer)
	}

	return vlmText, nil
}

// Audio dispatch: SPEECH2TEXT transcription ---
// Mirrors chunk()
//   - Writes the audio binary to a temp file (extension-preserving)
//   - Calls the tenant's SPEECH2TEXT model via TranscribeAudio()
//   - Returns the transcription as text

func maybeDispatchAudio(
	ctx context.Context,
	db *gorm.DB,
	fileType utility.FileType,
	filename string,
	binary []byte,
	inputs map[string]any,
	setups map[string]schema.ParserSetup,
) (parser.ParseResult, bool, error) {
	if fileType != utility.FileTypeAURAL {
		return parser.ParseResult{}, false, nil
	}
	setup, ok := setups["audio"]
	if !ok {
		return parser.ParseResult{}, false, nil
	}
	tenantID := getStringOr(inputs, "tenant_id", "")
	if tenantID == "" {
		return parser.ParseResult{}, true,
			fmt.Errorf("parser: audio requires tenant_id")
	}

	modelRef := configuredAudioModelID(setup)
	// Group failover: resolution and temp-file errors are terminal; only an
	// invocation that actually targeted a resolved gp- member flips it
	// inactive and replays.
	type asrTarget struct {
		driver    modelModule.ModelDriver
		modelName string
		// modelID: the tenant-model ID (a gp- member when modelRef is a gp-
		// group) the target resolved from; the flip retires exactly it.
		modelID   string
		apiConfig *modelModule.APIConfig
		// fromGroup: the target was resolved from the gp- group member. A
		// fallback to the tenant default says nothing about any member's
		// health, so its failures must not flip one.
		fromGroup bool
	}
	resolveTarget := func(ctx context.Context) (*asrTarget, error) {
		target := &asrTarget{}
		var err error
		primary := false
		if modelRef != "" {
			target.driver, target.modelName, target.modelID, target.apiConfig, _, err = resolveModelConfig(ctx, db, tenantID, entity.ModelTypeSpeech2Text, modelRef)
			if err == nil {
				primary = true
			} else {
				common.Warn("media dispatch audio: per-call ASR resolve failed, falling back to tenant default",
					zap.String("modelRef", modelRef), zap.String("tenant", tenantID), zap.Error(err))
				target.driver, target.modelName, target.modelID, target.apiConfig, _, err = resolveTenantModelByType(ctx, db, tenantID, entity.ModelTypeSpeech2Text)
			}
		} else {
			target.driver, target.modelName, target.modelID, target.apiConfig, _, err = resolveTenantModelByType(ctx, db, tenantID, entity.ModelTypeSpeech2Text)
		}
		if err != nil {
			return nil, fmt.Errorf("parser: audio speech2text model: %w", err)
		}
		_, refIsGroup := common.ParseGroupModelRef(modelRef)
		target.fromGroup = refIsGroup && primary
		return target, nil
	}

	tmpFile, err := writeTempAudioFile(filename, binary)
	if err != nil {
		return parser.ParseResult{}, true,
			fmt.Errorf("parser: audio temp file: %w", err)
	}
	defer os.Remove(tmpFile)

	var target *asrTarget
	var transcription string
	err = dao.InvokeWithGroupFailover(ctx, db, tenantID, entity.ModelTypeSpeech2Text, modelRef,
		func(ctx context.Context) (*asrTarget, error) {
			target = nil
			return resolveTarget(ctx)
		}, nil,
		func(ctx context.Context, t *asrTarget) error {
			target = t
			asrModel := modelModule.NewASRModel(t.driver, &t.modelName, t.apiConfig)
			finish := agentruntime.TrackIO(ctx, "Parser", "ASR", "media=audio")
			resp, invErr := asrModel.Transcribe(ctx, &tmpFile, nil, nil)
			finish()
			if invErr != nil {
				return fmt.Errorf("Parser: audio transcription: %w", invErr)
			}
			if resp != nil {
				transcription = resp.Text
			}
			return nil
		},
		func(t *asrTarget) string { return t.modelID },
		func(failErr error) bool {
			return target != nil && target.fromGroup && groupModelFailoverCanRetry(failErr)
		})
	if err != nil {
		return parser.ParseResult{}, true, err
	}

	return parser.ParseResult{
		JSON: []parser.DocItem{parser.NewTextJSONItem(transcription)},
	}, true, nil
}

// writeTempAudioFile writes binary to a temp file preserving the
// original extension so the ASR provider can detect the format.
func writeTempAudioFile(filename string, binary []byte) (string, error) {
	ext := filepath.Ext(filename)
	tmp, err := os.CreateTemp("", "ragflow_audio_*"+ext)
	if err != nil {
		return "", err
	}
	defer tmp.Close()
	if _, err := tmp.Write(binary); err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}
