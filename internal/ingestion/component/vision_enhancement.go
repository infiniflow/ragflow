//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

// Package component — vision media enhancement: enriches parsed JSON items
// with vision-model descriptions of embedded images/tables so downstream
// retrieval can use image and table content as text.

package component

import (
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"maps"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	agentruntime "ragflow/internal/agent/runtime"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	pdflayout "ragflow/internal/deepdoc/parser/pdf/layout"
	"ragflow/internal/entity"
	modelModule "ragflow/internal/entity/models"
	"ragflow/internal/ingestion/component/progress"
	"ragflow/internal/parser/parser"
	"ragflow/internal/rag/prompts"
	"ragflow/internal/tokenizer"
	"ragflow/internal/utility"

	"gorm.io/gorm"
)

var (
	figureVisionPromptBuilder func(language string) (string, error) = buildFigureVisionPrompt
	visionChatInvoker                                               = defaultVisionChatInvoker
	visionImageCropperFactory                                       = newVisionImageCropper
)

const (
	visionEnhancementConcurrency int = 10
	// defaultVisionChatTimeout is the fallback budget for a single VLM call
	// when VISION_CHAT_TIMEOUT is unset or invalid, so a hung endpoint cannot
	// occupy one of the concurrency slots indefinitely.
	defaultVisionChatTimeout       = 30 * time.Second
	visionMediaItemBudget          = 10 * time.Second
	slideVisionContextTokenLimit   = 1024
	repeatedSlideVLMProbeMinCopies = 3
)

// visionChatTimeout resolves the per-image VLM call budget from
// VISION_CHAT_TIMEOUT (seconds), falling back to the 30s default on an unset,
// malformed, or non-positive value. A slow local endpoint can need far longer
// than 30s for one image, and an expired budget fails the call instead of
// retrying it.
func visionChatTimeout() time.Duration {
	if n := common.GetEnvInt(common.EnvVisionChatTimeout, 0); n > 0 && int64(n) <= math.MaxInt64/int64(time.Second) {
		return time.Duration(n) * time.Second
	}
	return defaultVisionChatTimeout
}

// backendDescribedKey marks items whose text already carries a backend-provided
// vision description (MinerU folds vlm_description into text). The vision
// enhancement collector skips such items to avoid appending a second model
// description and spending an extra VLM call. The key is stripped before the
// result leaves the Parser component so it never reaches the chunker or index.
const backendDescribedKey = "_backend_described"

func isBackendDescribed(m map[string]any) bool {
	v, _ := m[backendDescribedKey].(bool)
	return v
}

// stripBackendDescribedResult removes the transient backend-description marker
// from every item. Enhancement skips marked items, but the marker must not leak
// to the chunker when enhancement is disabled or bails out early.
func stripBackendDescribedResult(result parser.ParseResult) parser.ParseResult {
	if len(result.JSON) == 0 {
		return result
	}
	needsStrip := false
	for _, item := range result.JSON {
		if item == nil {
			continue
		}
		if _, ok := item.ToMap()[backendDescribedKey]; ok {
			needsStrip = true
			break
		}
	}
	if !needsStrip {
		return result
	}
	stripped := make([]parser.DocItem, 0, len(result.JSON))
	for _, item := range result.JSON {
		if item == nil {
			continue
		}
		m := item.ToMap()
		if _, ok := m[backendDescribedKey]; !ok {
			stripped = append(stripped, item)
			continue
		}
		cloned := maps.Clone(m)
		delete(cloned, backendDescribedKey)
		stripped = append(stripped, parser.DocItemFromMap(cloned))
	}
	result.JSON = stripped
	return result
}

// isUsableVisionImage checks the encoded size and rejects raster dimensions
// beyond the limits shared by Parser and VLM materialization.
func isUsableVisionImage(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if len(raw) > maxVLMEncodedBytes+256 {
		return false
	}
	if strings.HasPrefix(raw, "data:image/") {
		idx := strings.Index(raw, "base64,")
		if idx < 0 {
			return false
		}
		return isValidBase64(raw[idx+len("base64,"):], false)
	}
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		return true
	}
	if len(raw) > maxVLMEncodedBytes {
		return false
	}
	return isValidBase64(raw, true)
}

func isValidBase64(s string, stripWhitespace bool) bool {
	if s == "" || len(s) > maxVLMEncodedBytes {
		return false
	}
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		var source io.Reader = strings.NewReader(s)
		if stripWhitespace {
			source = &visionPayloadReader{source: s}
		}
		decoded := base64.NewDecoder(encoding, source)
		n, err := io.CopyN(io.Discard, decoded, int64(maxVisionImageBytes)+1)
		if n > int64(maxVisionImageBytes) {
			return false
		}
		if err == io.EOF {
			return n > 0
		}
	}
	return false
}

// visionImageCropper prepares any source document before image admission,
// materializes one item's VLM payload under image admission, and releases
// source resources when the batch finishes.
type visionImageCropper interface {
	Prepare(ctx context.Context, item map[string]any) error
	Crop(ctx context.Context, item map[string]any) (*visionImage, error)
	Close() error
}

type visionImage struct {
	Raster           image.Image
	VLMData          string
	VLMDataValidated bool
}

// maybeDispatchVisionEnhancement appends VLM descriptions to parsed image
// resources and table regions. PDF OCR remains in the PDF parser; non-PDF
// image text comes from this optional enhancement. It is best-effort per
// item: a failed image is counted in a warning and the rest of the parse
// result is still returned.
func maybeDispatchVisionEnhancement(
	ctx context.Context,
	db *gorm.DB,
	fileType utility.FileType,
	dispatched parser.ParseResult,
	inputs map[string]any,
	vision visionSettings,
	window progress.Window,
) (parser.ParseResult, bool, error) {
	w := window

	// Only enhance successful results that carry JSON items. Produced()
	// replaces the historical OutputFormat != "json" check.
	if dispatched.Err != nil || len(dispatched.JSON) == 0 {
		return stripBackendDescribedResult(dispatched), false, nil
	}

	tenantID := getStringOr(inputs, "tenant_id", "")
	family := resolveParserFamily(fileType)
	// An explicit enhancement language wins; otherwise captions follow the
	// knowledge base language, which also drives tokenization. The family
	// setup's lang is an OCR engine parameter (pdf_vision_dispatch.go), not an
	// input here — see issue #20727.
	language := resolveVisionLanguage(inputs, vision.language)

	// Collect visual resources. Items whose text already
	// carries a backend-provided description (MinerU vlm_description) are
	// skipped to avoid a duplicate second description and an extra VLM call.
	var items []int
	for i, rawItem := range dispatched.JSON {
		m := rawItem.ToMap()
		if isBackendDescribed(m) {
			continue
		}
		if img, _ := m["image"].(string); img != "" {
			items = append(items, i)
			continue
		}
		if entity.MediaRefFromAny(m["media_ref"]) != nil {
			items = append(items, i)
			continue
		}
		kd, _ := m["doc_type_kwd"].(string)
		if kd == "image" || kd == "table" {
			// A page-only position carries no crop region, so it must not
			// reach the cropper.
			if parser.HasPDFCropRegion(m) {
				items = append(items, i)
			}
		}
	}
	if len(items) == 0 {
		return stripBackendDescribedResult(dispatched), false, nil
	}
	// Resolve VLM before materializing image payloads, so disabled or
	// unavailable enhancement does not spend time loading media. The resolved
	// target seeds the first VLM invocation; later invocations and failover
	// retries re-resolve under visionChatWithFailover so gp- references can
	// flip members.
	var prompt string
	var seed chatModelSeed
	useDefaultSlidePrompt := false
	vlmReady := false
	var resolveErr error
	if tenantID != "" {
		gateTarget, err := resolveModelWithTenantFallback(
			ctx, db, tenantID, entity.ModelTypeImage2Text, vision.modelID,
			"vision enhancement: per-call VLM resolve failed, falling back to tenant default",
			zap.String("family", family),
		)
		if err == nil {
			prompt = strings.TrimSpace(vision.systemPrompt)
			if prompt == "" {
				if isSlideFileType(fileType) {
					prompt, err = buildSlideVisionPrompt(language)
					useDefaultSlidePrompt = err == nil
				} else {
					prompt, err = figureVisionPromptBuilder(language)
				}
			} else {
				prompt += "\n\n" + visionResponseLanguageInstruction(language)
			}
			vlmReady = err == nil && gateTarget != nil && gateTarget.driver != nil
			if vlmReady {
				seed.store(gateTarget.driver, gateTarget.modelName, gateTarget.modelID, gateTarget.apiConfig, gateTarget.fromGroup)
			}
		}
		resolveErr = err
	}
	if !vlmReady {
		warning := "vision enhancement skipped: tenant ID is missing"
		if tenantID != "" {
			warning = "vision enhancement skipped: no usable vision model"
			if resolveErr != nil {
				warning = fmt.Sprintf("vision enhancement skipped: %v", resolveErr)
			}
		}
		dispatched.Warnings = append(dispatched.Warnings, warning)
		return stripBackendDescribedResult(dispatched), false, nil
	}

	// Prepare PDF sources outside image admission so slow storage reads do not
	// block unrelated image materialization. The separate VLM semaphore bounds
	// how many encoded payloads remain live while model requests run.
	cropper, cerr := visionImageCropperFactory(ctx, db, inputs)
	if cerr != nil {
		dispatched.Warnings = append(dispatched.Warnings, fmt.Sprintf("vision enhancement skipped: %v", cerr))
		return stripBackendDescribedResult(dispatched), false, nil
	}
	// Close is invoked explicitly after materialization so the engine and the
	// source bytes are released while model requests are still in flight. Keep
	// a deferred Close as a panic/early-return safety net: Close is idempotent
	// (engine is nilled, sourceErr cleared), so the second call is a no-op.
	defer cropper.Close()
	modified := false
	descriptions := make([]string, len(items))
	decorative := make([]bool, len(items))
	failures := make([]string, len(items))
	mediaFailures := make([]error, len(items))
	var wg sync.WaitGroup
	sem := make(chan struct{}, visionEnhancementConcurrency)
	var settled atomic.Int64
	total := int64(len(items))
	var digestProbes []*slideDigestProbe
	var isDigestLeader []bool
	if useDefaultSlidePrompt {
		digestProbes, isDigestLeader = buildSlideDigestProbes(dispatched.JSON, items)
	}
	for slot, itemIdx := range items {
		if err := ctx.Err(); err != nil {
			break
		}
		var probe *slideDigestProbe
		var leader bool
		if len(digestProbes) > 0 {
			probe = digestProbes[slot]
			leader = isDigestLeader[slot]
		}
		// Followers of a repeated slide image wait outside sem for the leader's
		// VLM result: if the image is DECORATIVE (e.g. a master-slide logo),
		// followers skip materialization and VLM calls; if substantive, each
		// follower proceeds normally with its own slide context.
		if probe != nil && !leader {
			select {
			case <-probe.done:
			case <-ctx.Done():
			}
			if ctx.Err() != nil {
				break
			}
			if probe.decorative {
				decorative[slot] = true
				n := settled.Add(1)
				w.Report(ctx, float64(n)/float64(total))
				continue
			}
		}
		vlmSlot := false
		select {
		case sem <- struct{}{}:
			vlmSlot = true
		case <-ctx.Done():
			// The loop exits below when no slot was acquired.
		}
		if !vlmSlot {
			if probe != nil && leader {
				probe.finish(false)
			}
			break
		}
		var releaseSlotOnce sync.Once
		releaseSlot := func() {
			releaseSlotOnce.Do(func() { <-sem })
		}
		var resource *visionImage
		itemPrompt := prompt
		func() {
			// Clone before materializing: RawItem.ToMap returns the shared
			// map, and filling in image bytes must not mutate the parse result.
			item := maps.Clone(dispatched.JSON[itemIdx].ToMap())
			if fileType == utility.FileTypeDOCX && vision.docxImageContextSize > 0 {
				if local, _ := item[entity.DOCXCellContextKey].(string); local != "" {
					if snippet := tokenizer.TrimContentToTokenLimit(local, vision.docxImageContextSize); snippet != "" {
						itemPrompt += fmt.Sprintf("\n\nDocument context (quoted source text): %q", snippet)
					}
				}
			}
			if isSlideFileType(fileType) {
				local, _ := item[entity.SlideVisionContextKey].(string)
				snippet := ""
				if strings.TrimSpace(local) != "" {
					snippet = tokenizer.TrimContentToTokenLimit(local, slideVisionContextTokenLimit)
				}
				itemPrompt = applySlideVisionContext(itemPrompt, snippet)
			}
			if err := cropper.Prepare(ctx, item); err != nil {
				if ctx.Err() == nil {
					if payload, _ := item["image"].(string); isUsableVisionImage(payload) {
						resource = &visionImage{VLMData: payload, VLMDataValidated: true}
					}
				}
				if resource == nil && ctx.Err() == nil {
					failures[slot] = fmt.Sprintf("image source preparation failed: %v", err)
				}
				return
			}

			itemCtx, cancelItem := context.WithTimeout(ctx, visionMediaItemBudget)
			defer cancelItem()
			release, err := parser.AcquireImageMedia(itemCtx)
			if err != nil {
				if ctx.Err() == nil && vlmReady {
					if payload, _ := item["image"].(string); isUsableVisionImage(payload) {
						resource = &visionImage{VLMData: payload, VLMDataValidated: true}
					}
				}
				if resource == nil && ctx.Err() == nil {
					failures[slot] = fmt.Sprintf("media admission failed: %v", err)
				}
				return
			}
			defer release()
			// Materialize under the same admission as the crop: the decode
			// and re-encode of a deferred image must not bypass the shared
			// image memory limit.
			if err := MaterializeMediaItem(itemCtx, item); err != nil {
				mediaFailures[slot] = err
				return
			}
			resource, err = cropper.Crop(itemCtx, item)
			if err != nil || resource == nil {
				cropErr := err
				if ctx.Err() == nil && vlmReady {
					if payload, _ := item["image"].(string); isUsableVisionImage(payload) {
						resource = &visionImage{VLMData: payload, VLMDataValidated: true}
					}
				}
				if resource == nil && ctx.Err() == nil {
					if cropErr != nil {
						failures[slot] = fmt.Sprintf("image materialization failed: %v", cropErr)
					} else {
						failures[slot] = "no usable image payload"
					}
				}
				return
			}
			if ctx.Err() == nil && vlmReady && resource.VLMData == "" && resource.Raster != nil {
				resource.VLMData, err = encodeVisionRaster(resource.Raster)
				if err != nil {
					resource.VLMData = ""
					failures[slot] = fmt.Sprintf("image encoding failed: %v", err)
				} else {
					resource.VLMDataValidated = resource.VLMData != ""
				}
			}
		}()
		if err := ctx.Err(); err != nil {
			if probe != nil && leader {
				probe.finish(false)
			}
			releaseSlot()
			break
		}
		if resource == nil {
			if probe != nil && leader {
				probe.finish(false)
			}
			releaseSlot()
			n := settled.Add(1)
			w.Report(ctx, float64(n)/float64(total))
			continue
		}
		if !resource.VLMDataValidated && !isUsableVisionImage(resource.VLMData) {
			if failures[slot] == "" {
				failures[slot] = "image payload is invalid or exceeds configured limits"
			}
			if probe != nil && leader {
				probe.finish(false)
			}
			releaseSlot()
			n := settled.Add(1)
			w.Report(ctx, float64(n)/float64(total))
			continue
		}
		wg.Add(1)
		go func(slot int, imageData string, leaderProbe *slideDigestProbe) {
			defer wg.Done()
			defer releaseSlot()
			isDeco := false
			defer func() {
				if leaderProbe != nil {
					leaderProbe.finish(isDeco)
				}
				if ctx.Err() == nil {
					n := settled.Add(1)
					w.Report(ctx, float64(n)/float64(total))
				}
			}()

			messages := buildVisionMessages(itemPrompt, imageData)
			if len(messages) == 0 {
				failures[slot] = "could not build a VLM request"
				return
			}
			resp, ierr := visionChatWithFailover(ctx, db, tenantID, vision.modelID, messages, visionChatInvoker, &seed)
			if ierr != nil {
				failures[slot] = fmt.Sprintf("VLM request failed: %v", ierr)
				return
			}
			answer := extractVisionAnswer(resp)
			if useDefaultSlidePrompt {
				if skipText, dropMedia := classifySlideVisionNoOp(answer); skipText {
					isDeco = dropMedia
					decorative[slot] = dropMedia
					descriptions[slot] = ""
					return
				}
			}
			descriptions[slot] = answer
			if strings.TrimSpace(descriptions[slot]) == "" {
				failures[slot] = "VLM returned an empty description"
			}
		}(slot, resource.VLMData, func() *slideDigestProbe {
			if leader {
				return probe
			}
			return nil
		}())
	}
	if err := cropper.Close(); err != nil {
		dispatched.Warnings = append(dispatched.Warnings, fmt.Sprintf("vision enhancement cleanup failed: %v", err))
		common.Warn("vision enhancement: failed to close image cropper", zap.Error(err))
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return stripBackendDescribedResult(dispatched), modified, err
	}
	for _, err := range mediaFailures {
		if err != nil {
			return stripBackendDescribedResult(dispatched), modified, fmt.Errorf("vision enhancement: materialize media: %w", err)
		}
	}
	w.Report(ctx, 1.0)
	failedItems := 0
	firstFailure := ""
	for _, failure := range failures {
		if failure == "" {
			continue
		}
		failedItems++
		if firstFailure == "" {
			firstFailure = failure
		}
	}
	if failedItems > 0 {
		warning := fmt.Sprintf("vision enhancement failed for %d item(s): %s", failedItems, firstFailure)
		dispatched.Warnings = append(dispatched.Warnings, warning)
		common.Warn("vision enhancement: one or more image descriptions failed",
			zap.Int("failed_items", failedItems), zap.String("first_failure", firstFailure))
	}

	// Candidate indices are in document order. Build output once so a table's
	// description can follow it without changing later candidates' indices.
	// The transient backend-description marker is stripped from every emitted
	// item so it never reaches the chunker.
	enhanced := make([]parser.DocItem, 0, len(dispatched.JSON)+len(items))
	slot := 0
	decorativeItems := 0
	for itemIdx, item := range dispatched.JSON {
		clean := item
		if m := item.ToMap(); isBackendDescribed(m) {
			cloned := maps.Clone(m)
			delete(cloned, backendDescribedKey)
			clean = parser.DocItemFromMap(cloned)
		}
		if slot >= len(items) || items[slot] != itemIdx {
			enhanced = append(enhanced, clean)
			continue
		}
		desc := strings.TrimSpace(descriptions[slot])
		isDeco := decorative[slot]
		slot++
		if desc == "" {
			if isDeco {
				decorativeItems++
				m := maps.Clone(clean.ToMap())
				delete(m, "media_ref")
				delete(m, "image")
				clean = parser.DocItemFromMap(m)
			}
			enhanced = append(enhanced, clean)
			continue
		}
		m := clean.ToMap()
		// clean.ToMap may share the underlying map for RawItem; clone before
		// mutating so the source item is never modified in place.
		m = maps.Clone(m)
		if table, ok := m["table"].(*entity.TableData); ok && table != nil && m["doc_type_kwd"] == "table" {
			enhanced = append(enhanced, clean, parser.NewTableNoteItem(m, desc))
		} else {
			appendItemText(m, desc)
			enhanced = append(enhanced, parser.DocItemFromMap(m))
		}
		modified = true
	}
	if decorativeItems > 0 {
		common.Debug("vision enhancement: skipped decorative slide images",
			zap.Int("skipped_items", decorativeItems))
	}
	dispatched.JSON = enhanced

	return dispatched, modified, nil
}

func appendItemText(item map[string]any, text string) {
	existing, _ := item["text"].(string)
	if existing == "" {
		item["text"] = text
		return
	}
	item["text"] = existing + "\n" + text
}

func buildFigureVisionPrompt(language string) (string, error) {
	template, err := (prompts.EmbeddedPromptLoader{}).Load("vision_llm_figure_describe_prompt")
	if err != nil {
		return "", err
	}
	return renderFigureVisionLanguage(template, language), nil
}

func buildSlideVisionPrompt(language string) (string, error) {
	template, err := (prompts.EmbeddedPromptLoader{}).Load("vision_llm_slide_describe_prompt")
	if err != nil {
		return "", err
	}
	return renderFigureVisionLanguage(template, language), nil
}

func isSlideFileType(fileType utility.FileType) bool {
	return fileType == utility.FileTypePPTX || fileType == utility.FileTypePPT
}

func applySlideVisionContext(prompt, slideContext string) string {
	trimmed := strings.TrimSpace(slideContext)
	if strings.Contains(prompt, "{{ slide_context }}") || strings.Contains(prompt, "{{slide_context}}") {
		value := trimmed
		if value == "" {
			value = "(none)"
		}
		out := strings.ReplaceAll(prompt, "{{ slide_context }}", value)
		return strings.ReplaceAll(out, "{{slide_context}}", value)
	}
	if trimmed == "" {
		return prompt
	}
	return prompt + "\n\nNative slide context (already extracted, do not repeat):\n" + trimmed
}

type slideDigestProbe struct {
	once       sync.Once
	done       chan struct{}
	decorative bool
}

func (p *slideDigestProbe) finish(decorative bool) {
	p.once.Do(func() {
		p.decorative = decorative
		close(p.done)
	})
}

func slideItemImageDigest(item map[string]any) string {
	if ref := entity.MediaRefFromAny(item["media_ref"]); ref != nil && ref.SHA256 != "" {
		return "ref:" + ref.SHA256
	}
	if img, _ := item["image"].(string); img != "" {
		return "img:" + img
	}
	return ""
}

// buildSlideDigestProbes pairs repeated slide images (appearing >= 3 times)
// with a shared probe so the first occurrence's DECORATIVE verdict short-circuits
// repeated master-slide logos without dropping substantive reused diagrams.
func buildSlideDigestProbes(docs []parser.DocItem, candidateIndices []int) ([]*slideDigestProbe, []bool) {
	if len(candidateIndices) < repeatedSlideVLMProbeMinCopies {
		return nil, nil
	}
	digests := make([]string, len(candidateIndices))
	counts := make(map[string]int, len(candidateIndices))
	for slot, idx := range candidateIndices {
		if d := slideItemImageDigest(docs[idx].ToMap()); d != "" {
			digests[slot] = d
			counts[d]++
		}
	}
	probes := make([]*slideDigestProbe, len(candidateIndices))
	leaders := make([]bool, len(candidateIndices))
	byDigest := make(map[string]*slideDigestProbe)
	for slot, d := range digests {
		if d == "" || counts[d] < repeatedSlideVLMProbeMinCopies {
			continue
		}
		p, exists := byDigest[d]
		if !exists {
			p = &slideDigestProbe{done: make(chan struct{})}
			byDigest[d] = p
			leaders[slot] = true
		}
		probes[slot] = p
	}
	if len(byDigest) == 0 {
		return nil, nil
	}
	return probes, leaders
}

func classifySlideVisionNoOp(answer string) (skipText, dropMedia bool) {
	cleaned := strings.TrimSpace(answer)
	cleaned = strings.Trim(cleaned, "`\"' ")
	cleaned = strings.TrimRight(cleaned, ".!。！")
	switch strings.ToUpper(strings.TrimSpace(cleaned)) {
	case "DECORATIVE":
		return true, true
	case "NONE":
		return true, false
	default:
		return false, false
	}
}

func buildVisionMessages(prompt, imageBase64 string) []modelModule.Message {
	dataURI := pdflayout.InlinePNGDataURL(imageBase64)
	if dataURI == "" {
		return nil
	}
	return []modelModule.Message{{
		Role: "user",
		Content: []interface{}{
			map[string]any{"type": "text", "text": prompt},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURI}},
		},
	}}
}

// extractVisionAnswer strips ```markdown fences from the VLM response. It
// applies the same markdown cleanup the invoker wrapper would, but here
// post-invoker so visionChatInvoker stays a pure, swappable test seam —
// output is equivalent.
func extractVisionAnswer(resp *modelModule.ChatResponse) string {
	if resp == nil || resp.Answer == nil {
		return ""
	}
	return common.CleanMarkdownBlock(*resp.Answer)
}

func defaultVisionChatInvoker(
	ctx context.Context,
	driver modelModule.ModelDriver,
	modelName string,
	messages []modelModule.Message,
	apiConfig *modelModule.APIConfig,
) (*modelModule.ChatResponse, error) {
	chatCtx, cancel := context.WithTimeout(ctx, visionChatTimeout())
	defer cancel()
	config := &modelModule.ChatConfig{Vision: new(true), Thinking: new(false)}
	chatModel := modelModule.NewChatModel(driver, &modelName, apiConfig)
	finish := agentruntime.TrackIO(chatCtx, "Parser", "VLM", "operation=vision_enhancement")
	resp, err := chatModel.ChatWithMessages(chatCtx, messages, config, nil)
	finish()
	return resp, err
}

// resolvedModelTarget holds one resolved model endpoint along with whether
// it came from a direct gp- model-group resolution (eligible for failover flip).
type resolvedModelTarget struct {
	driver    modelModule.ModelDriver
	modelName string
	// modelID: the tenant-model ID (a gp- member when modelRef is a gp-
	// group) the target resolved from; the flip retires exactly it.
	modelID   string
	apiConfig *modelModule.APIConfig
	fromGroup bool
}

// resolveModelWithTenantFallback resolves modelRef (falling back to the
// tenant's default model of modelType when modelRef is empty or resolution
// fails). fromGroup is true only when modelRef resolved directly as a gp-
// group member; a fallback to the tenant default never claims group membership.
func resolveModelWithTenantFallback(
	ctx context.Context,
	db *gorm.DB,
	tenantID string,
	modelType entity.ModelType,
	modelRef string,
	warnMsg string,
	extraFields ...zap.Field,
) (*resolvedModelTarget, error) {
	target := &resolvedModelTarget{}
	var err error
	primary := false
	if modelRef != "" {
		target.driver, target.modelName, target.modelID, target.apiConfig, _, err = resolveModelConfig(ctx, db, tenantID, modelType, modelRef)
		if err == nil {
			primary = true
		} else {
			fields := make([]zap.Field, 0, len(extraFields)+3)
			fields = append(fields, extraFields...)
			fields = append(fields, zap.String("modelRef", modelRef), zap.String("tenant", tenantID), zap.Error(err))
			common.Warn(warnMsg, fields...)
			target.driver, target.modelName, target.modelID, target.apiConfig, _, err = resolveTenantModelByType(ctx, db, tenantID, modelType)
		}
	} else {
		target.driver, target.modelName, target.modelID, target.apiConfig, _, err = resolveTenantModelByType(ctx, db, tenantID, modelType)
	}
	if err == nil && target.driver == nil {
		if modelType == entity.ModelTypeImage2Text {
			err = fmt.Errorf("no usable vision model")
		} else {
			err = fmt.Errorf("no usable %s model", modelType)
		}
	}
	if err != nil {
		return nil, err
	}
	_, refIsGroup := common.ParseGroupModelRef(modelRef)
	target.fromGroup = refIsGroup && primary
	return target, nil
}

// chatModelSeed memoizes the readiness-gate resolution so a run resolves
// the model once for its first invocation; later invocations and failover
// retries re-resolve fresh so gp- references can flip members. fromGroup
// records whether the seeded target came from a successful per-ref resolve
// (a genuine gp- member); a gate that fell back to the tenant default seeds
// fromGroup=false so its failures never flip a group member.
type chatModelSeed struct {
	mu        sync.Mutex
	ready     bool
	driver    modelModule.ModelDriver
	modelName string
	// modelID: the tenant-model ID of the seeded target — the identity the
	// failover flip retires; empty when the gate fell back to a tenant
	// default that is not a resolvable member identity.
	modelID   string
	apiConfig *modelModule.APIConfig
	fromGroup bool
}

func (s *chatModelSeed) store(driver modelModule.ModelDriver, modelName, modelID string, apiConfig *modelModule.APIConfig, fromGroup bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ready, s.driver, s.modelName, s.modelID, s.apiConfig, s.fromGroup = true, driver, modelName, modelID, apiConfig, fromGroup
}

func (s *chatModelSeed) take() (modelModule.ModelDriver, string, string, *modelModule.APIConfig, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.ready {
		return nil, "", "", nil, false, false
	}
	s.ready = false
	return s.driver, s.modelName, s.modelID, s.apiConfig, s.fromGroup, true
}

// visionChatWithFailover wraps one VLM invocation with model-group failover:
// resolution runs per attempt so a gp- reference re-picks the current member,
// and only an invocation that actually targeted a resolved gp- member flips
// it inactive and replays. A fallback to the tenant default says nothing
// about any member's health, so its failures must not flip one. The first
// attempt consumes the readiness-gate seed when one is available.
func visionChatWithFailover(
	ctx context.Context,
	db *gorm.DB,
	tenantID string,
	modelRef string,
	messages []modelModule.Message,
	invoker func(context.Context, modelModule.ModelDriver, string, []modelModule.Message, *modelModule.APIConfig) (*modelModule.ChatResponse, error),
	seed *chatModelSeed,
) (*modelModule.ChatResponse, error) {
	return chatWithModelFailover(ctx, db, tenantID, entity.ModelTypeImage2Text, modelRef, messages, invoker, seed)
}

// chatWithModelFailover wraps one model chat invocation with model-group
// failover for the given modelType: resolution runs per attempt so a gp-
// reference re-picks the current member, and only an invocation that actually
// targeted a resolved gp- member flips it inactive and replays.
func chatWithModelFailover(
	ctx context.Context,
	db *gorm.DB,
	tenantID string,
	modelType entity.ModelType,
	modelRef string,
	messages []modelModule.Message,
	invoker func(context.Context, modelModule.ModelDriver, string, []modelModule.Message, *modelModule.APIConfig) (*modelModule.ChatResponse, error),
	seed *chatModelSeed,
) (*modelModule.ChatResponse, error) {
	warnMsg := "model dispatch: per-call resolve failed, falling back to tenant default"
	var warnFields []zap.Field
	if modelType == entity.ModelTypeImage2Text {
		warnMsg = "vision enhancement: per-call VLM resolve failed, falling back to tenant default"
	} else {
		warnFields = []zap.Field{zap.String("modelType", modelType.String())}
	}
	resolveTarget := func(ctx context.Context) (*resolvedModelTarget, error) {
		if seed != nil {
			if driver, modelName, modelID, apiConfig, fromGroup, ok := seed.take(); ok {
				// fromGroup is tracked at seed time: true only when the gate
				// resolved the per-ref model itself, so a fallback to the
				// tenant default can never claim to be a group member.
				return &resolvedModelTarget{driver: driver, modelName: modelName, modelID: modelID, apiConfig: apiConfig, fromGroup: fromGroup}, nil
			}
		}
		return resolveModelWithTenantFallback(ctx, db, tenantID, modelType, modelRef, warnMsg, warnFields...)
	}
	var target *resolvedModelTarget
	var resp *modelModule.ChatResponse
	err := dao.InvokeWithGroupFailover(ctx, db, tenantID, modelType, modelRef,
		resolveTarget,
		func(ctx context.Context) (*resolvedModelTarget, error) {
			// Re-resolve fresh: the seed (if any) was already consumed and a
			// retry must pick the group's currently active member.
			return resolveTarget(ctx)
		},
		func(ctx context.Context, t *resolvedModelTarget) error {
			target = t
			r, invErr := invoker(ctx, t.driver, t.modelName, messages, t.apiConfig)
			if invErr == nil {
				resp = r
			}
			return invErr
		},
		func(t *resolvedModelTarget) string { return t.modelID },
		func(failErr error) bool {
			return target != nil && target.fromGroup && groupModelFailoverCanRetry(failErr)
		})
	if err != nil {
		return nil, err
	}
	return resp, nil
}
