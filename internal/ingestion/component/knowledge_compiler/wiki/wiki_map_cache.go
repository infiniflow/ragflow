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

package wiki

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	ragflowcommon "ragflow/internal/common"
	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

const wikiMapActiveStateSchemaVersion = "topic-path-v2"

type wikiMapChunkVersion struct {
	index       int
	chunk       common.Chunk
	key         string
	contentHash string
}

// runVersionedMap reuses immutable per-chunk MAP results and only submits cache
// misses to the LLM. Results are split back to one payload per source chunk so
// a later active snapshot can add or retract evidence at chunk granularity.
func (p *wikiPipeline) runVersionedMap() error {
	templateFingerprint, err := p.wikiMapTemplateFingerprint()
	if err != nil {
		return err
	}
	llmFingerprint := wikiMapHash(p.llmID)
	p.activeStateKey = wikiMapHash(strings.Join([]string{
		p.tenantID, p.datasetID, p.docID, templateFingerprint, llmFingerprint,
		wikiMapActiveStateSchemaVersion, "active",
	}, "\x00"))
	p.previousActiveState = wikiMapActiveSnapshot{Chunks: map[string]wikiMapActiveChunk{}}
	if activeStore, ok := p.deps.WikiMapVersions.(common.WikiMapActiveStateStore); ok {
		payload, err := activeStore.GetWikiMapActiveState(p.ctx, p.tenantID, p.datasetID, p.activeStateKey)
		if err != nil {
			return fmt.Errorf("wiki: load active MAP state: %w", err)
		}
		if len(payload) > 0 {
			if err := json.Unmarshal(payload, &p.previousActiveState); err != nil {
				return fmt.Errorf("wiki: decode active MAP state: %w", err)
			}
		}
	}
	if p.previousActiveState.Chunks == nil {
		p.previousActiveState.Chunks = map[string]wikiMapActiveChunk{}
	}

	versions := make([]wikiMapChunkVersion, 0, len(p.inputs.Chunks))
	keys := make([]string, 0, len(p.inputs.Chunks))
	for i, chunk := range p.inputs.Chunks {
		if strings.TrimSpace(chunk.ID) == "" {
			continue
		}
		contentHash := wikiMapHash(common.FirstNonEmpty(chunk.Text, chunk.Content))
		key := wikiMapHash(strings.Join([]string{
			p.tenantID,
			p.datasetID,
			p.docID,
			chunk.ID,
			contentHash,
			templateFingerprint,
			llmFingerprint,
		}, "\x00"))
		versions = append(versions, wikiMapChunkVersion{index: i, chunk: chunk, key: key, contentHash: contentHash})
		keys = append(keys, key)
	}

	cached, err := p.deps.WikiMapVersions.GetWikiMapVersions(p.ctx, p.tenantID, p.datasetID, keys)
	if err != nil {
		return fmt.Errorf("wiki: load MAP versions: %w", err)
	}

	extracts := make([]wikiExtract, len(p.inputs.Chunks))
	resolved := make([]bool, len(p.inputs.Chunks))
	misses := make([]common.Chunk, 0, len(versions))
	versionByChunkID := make(map[string]wikiMapChunkVersion, len(versions))
	for _, version := range versions {
		versionByChunkID[version.chunk.ID] = version
		payload, ok := cached[version.key]
		if !ok {
			misses = append(misses, version.chunk)
			continue
		}
		if err := json.Unmarshal(payload, &extracts[version.index]); err != nil {
			return fmt.Errorf("wiki: decode MAP version %s for chunk %s: %w", version.key, version.chunk.ID, err)
		}
		// Stamp the effective compiler mode on the in-memory extract. The mode is
		// part of the dataset FINALIZE contract and cache rows remain immutable.
		extracts[version.index].Mode = p.wikiMode()
		resolved[version.index] = true
	}

	// Persist each completed MAP batch immediately so a later batch failure or
	// cancellation does not discard already-paid LLM work. The final compile
	// still requires all batches; this only makes the cache resumable.
	var saveMu sync.Mutex
	saveBatch := func(batch []common.Chunk, extract wikiExtract) {
		perChunk := splitWikiExtractByChunk(extract, batch)
		versions := make([]common.WikiMapVersion, 0, len(batch))
		for _, chunk := range batch {
			version, ok := versionByChunkID[chunk.ID]
			if !ok {
				continue
			}
			payload, err := json.Marshal(perChunk[chunk.ID])
			if err != nil {
				ragflowcommon.Warn("wiki: encode MAP version failed",
					zap.String("chunk_id", chunk.ID), zap.Error(err))
				continue
			}
			versions = append(versions, common.WikiMapVersion{
				Key:                 version.key,
				TenantID:            p.tenantID,
				DatasetID:           p.datasetID,
				DocumentID:          p.docID,
				ChunkID:             chunk.ID,
				ContentHash:         version.contentHash,
				TemplateFingerprint: templateFingerprint,
				LLMFingerprint:      llmFingerprint,
				Payload:             payload,
			})
		}
		if len(versions) == 0 {
			return
		}
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(p.ctx), 30*time.Second)
		defer cancel()
		saveMu.Lock()
		defer saveMu.Unlock()
		if err := p.deps.WikiMapVersions.PutWikiMapVersions(saveCtx, versions); err != nil {
			ragflowcommon.Warn("wiki: save MAP batch versions failed; continuing without this batch in cache",
				zap.String("dataset_id", p.datasetID), zap.String("doc_id", p.docID), zap.Error(err))
		}
	}
	mapBatchWithCache := func(batch []common.Chunk) (wikiExtract, error) {
		extract, err := p.mapBatch(batch)
		if err != nil {
			return wikiExtract{}, err
		}
		saveBatch(batch, extract)
		return extract, nil
	}
	batches := common.PackBatches(misses, wikiMapTokenBudget, p.deps.Tokenizer)
	batchExtracts, err := runMapBatches(p.ctx, p.deps.BatchSubmitter, batches, p.deps.Progress.Sub(0, 6).Sub(0, 2), mapBatchWithCache)
	if err != nil {
		return err
	}
	for i, batch := range batches {
		if i >= len(batchExtracts) {
			return fmt.Errorf("wiki: MAP batch result missing at index %d", i)
		}
		perChunk := splitWikiExtractByChunk(batchExtracts[i], batch)
		for _, chunk := range batch {
			version, ok := versionByChunkID[chunk.ID]
			if !ok {
				continue
			}
			extracts[version.index] = perChunk[chunk.ID]
			resolved[version.index] = true
		}
	}

	// Chunks without a stable id cannot form a reusable cache identity. Keep the
	// old batched behavior for them instead of inventing positional ids.
	var uncacheable []common.Chunk
	for i, chunk := range p.inputs.Chunks {
		if resolved[i] {
			continue
		}
		uncacheable = append(uncacheable, chunk)
	}
	uncacheableBatches := common.PackBatches(uncacheable, wikiMapTokenBudget, p.deps.Tokenizer)
	uncachedExtracts, err := runMapBatches(p.ctx, p.deps.BatchSubmitter, uncacheableBatches, p.deps.Progress.Sub(0, 6).Sub(1, 2), p.mapBatch)
	if err != nil {
		return err
	}

	for _, extract := range extracts {
		if wikiExtractHasContent(extract) {
			p.mapExtracts = append(p.mapExtracts, extract)
		}
	}
	p.mapExtracts = append(p.mapExtracts, uncachedExtracts...)
	p.nextActiveState = wikiMapActiveSnapshot{Chunks: make(map[string]wikiMapActiveChunk, len(versions))}
	currentChunkIDs := make(map[string]struct{}, len(versions))
	for _, version := range versions {
		currentChunkIDs[version.chunk.ID] = struct{}{}
		extract := extracts[version.index]
		p.nextActiveState.Chunks[version.chunk.ID] = wikiMapActiveChunk{Key: version.key, Extract: extract}
		previous, existed := p.previousActiveState.Chunks[version.chunk.ID]
		if !existed || previous.Key != version.key {
			p.mapChanged = true
			p.addAffectedExtractTerms(previous.Extract)
			p.addAffectedExtractTerms(extract)
		}
	}
	for chunkID, previous := range p.previousActiveState.Chunks {
		if _, active := currentChunkIDs[chunkID]; active {
			continue
		}
		p.mapChanged = true
		p.addAffectedExtractTerms(previous.Extract)
	}
	if len(uncacheable) > 0 {
		p.mapChanged = true
		for _, extract := range uncachedExtracts {
			p.addAffectedExtractTerms(extract)
		}
	}
	return nil
}

func wikiExtractHasContent(extract wikiExtract) bool {
	return len(extract.Entities) > 0 || len(extract.Concepts) > 0 || len(extract.Claims) > 0 || len(extract.Relations) > 0 || len(extract.Topics) > 0
}

// wikiPromptCacheScope captures the run/model settings that affect
// LLM-generated wiki artifacts. Cache keys hash this scope together with the
// exact rendered prompts, so an interrupted run can reuse completed PLAN and
// reconcile responses instead of paying for a second, possibly different LLM
// answer that would also invalidate downstream REFINE cache keys.
type wikiPromptCacheScope struct {
	TenantID       string              `json:"tenant_id"`
	DatasetID      string              `json:"dataset_id"`
	DocumentID     string              `json:"document_id"`
	TemplateID     string              `json:"template_id"`
	Language       string              `json:"language"`
	LLMID          string              `json:"llm_id"`
	Mode           string              `json:"mode"`
	ChatSettings   common.ChatSettings `json:"chat_settings"`
	ModelContext   int                 `json:"model_context"`
	ModelMaxOutput int                 `json:"model_max_output"`
}

type wikiPromptTextResult struct {
	Content string `json:"content"`
}

func (p *wikiPipeline) promptCacheScope() wikiPromptCacheScope {
	return wikiPromptCacheScope{
		TenantID:       p.tenantID,
		DatasetID:      p.datasetID,
		DocumentID:     p.docID,
		TemplateID:     p.param.TemplateID,
		Language:       p.param.Language,
		LLMID:          p.llmID,
		Mode:           p.wikiMode(),
		ChatSettings:   p.param.ChatSettings,
		ModelContext:   p.deps.ModelContextLen,
		ModelMaxOutput: p.deps.ModelMaxOutput,
	}
}

func wikiPromptCacheKey(version string, scope wikiPromptCacheScope, systemPrompt, userPrompt string) string {
	payload, err := json.Marshal(struct {
		Version      string               `json:"version"`
		Scope        wikiPromptCacheScope `json:"scope"`
		SystemPrompt string               `json:"system_prompt"`
		UserPrompt   string               `json:"user_prompt"`
	}{version, scope, systemPrompt, userPrompt})
	if err != nil {
		return ""
	}
	return wikiMapHash(version + "\x00" + string(payload))
}

// getCachedPromptResult reads one prompt-keyed wiki cache row. Cache failures
// are best-effort: a miss falls back to the LLM instead of failing the run.
func (p *wikiPipeline) getCachedPromptResult(ctx context.Context, key string) ([]byte, bool) {
	if p.deps.WikiMapVersions == nil || key == "" || strings.TrimSpace(p.tenantID) == "" || strings.TrimSpace(p.datasetID) == "" {
		return nil, false
	}
	cached, err := p.deps.WikiMapVersions.GetWikiMapVersions(ctx, p.tenantID, p.datasetID, []string{key})
	if err != nil {
		ragflowcommon.Warn("wiki: load cached prompt result failed; recomputing",
			zap.String("dataset_id", p.datasetID), zap.String("doc_id", p.docID), zap.Error(err))
		return nil, false
	}
	payload, ok := cached[key]
	if !ok || len(payload) == 0 {
		return nil, false
	}
	return payload, true
}

func (p *wikiPipeline) putCachedPromptResult(ctx context.Context, key, chunkID, contentHash string, payload []byte) {
	if p.deps.WikiMapVersions == nil || key == "" || len(payload) == 0 || strings.TrimSpace(p.tenantID) == "" || strings.TrimSpace(p.datasetID) == "" {
		return
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	versions := []common.WikiMapVersion{{
		Key:                 key,
		TenantID:            p.tenantID,
		DatasetID:           p.datasetID,
		DocumentID:          p.docID,
		ChunkID:             chunkID,
		ContentHash:         contentHash,
		TemplateFingerprint: p.param.TemplateID,
		LLMFingerprint:      p.llmID,
		Payload:             payload,
	}}
	if err := p.deps.WikiMapVersions.PutWikiMapVersions(saveCtx, versions); err != nil {
		ragflowcommon.Warn("wiki: save cached prompt result failed; continuing",
			zap.String("dataset_id", p.datasetID), zap.String("doc_id", p.docID), zap.String("chunk_id", chunkID), zap.Error(err))
	}
}

func (p *wikiPipeline) wikiMapTemplateFingerprint() (string, error) {
	mapConfig := p.param.TemplateConfig
	if configured, ok := p.inputs.VariantSpecific["parser_config"].(map[string]any); ok {
		mapConfig = configured
	}
	// Existing MAP results used generic defaults for canonical claim fields.
	// Refresh only configurations whose claim guidance now renders differently.
	claimGuidanceFormat := ""
	claimFields := wikiTemplateFields(mapConfig, "claim")
	if wikiJoinFields(claimFields, "statement", "\n") != "" || wikiJoinFields(claimFields, "subject", "\n") != "" {
		claimGuidanceFormat = "statement-subject-v1"
	}
	typeGuidanceFormat := ""
	typeGuidanceLanguage := ""
	if len(wikiTemplateFields(mapConfig, "entity")) > 0 || len(wikiTemplateFields(mapConfig, "relation")) > 0 {
		typeGuidanceFormat = "type-description-rule-v1"
		if normalized := normalizeWikiGuidanceLanguage(p.param.Language); normalized != p.param.Language {
			typeGuidanceLanguage = normalized
		}
	}
	payload, err := json.Marshal(struct {
		TemplateID           string         `json:"template_id"`
		TemplateConfig       map[string]any `json:"template_config"`
		Language             string         `json:"language"`
		SystemPrompt         string         `json:"system_prompt"`
		UserTemplate         string         `json:"user_template"`
		ClaimGuidanceFormat  string         `json:"claim_guidance_format,omitempty"`
		TypeGuidanceFormat   string         `json:"type_guidance_format,omitempty"`
		TypeGuidanceLanguage string         `json:"type_guidance_language,omitempty"`
	}{
		TemplateID:           p.param.TemplateID,
		TemplateConfig:       mapConfig,
		Language:             p.param.Language,
		SystemPrompt:         wikiMapSystem,
		UserTemplate:         wikiMapUserTemplate,
		ClaimGuidanceFormat:  claimGuidanceFormat,
		TypeGuidanceFormat:   typeGuidanceFormat,
		TypeGuidanceLanguage: typeGuidanceLanguage,
	})
	if err != nil {
		return "", fmt.Errorf("wiki: fingerprint MAP template: %w", err)
	}
	return wikiMapHash(string(payload)), nil
}

func wikiMapHash(value string) string {
	return ragflowcommon.SHA256Hex(value)
}

func splitWikiExtractByChunk(extract wikiExtract, batch []common.Chunk) map[string]wikiExtract {
	out := make(map[string]wikiExtract, len(batch))
	known := make(map[string]struct{}, len(batch))
	for _, chunk := range batch {
		if chunk.ID != "" {
			known[chunk.ID] = struct{}{}
			out[chunk.ID] = wikiExtract{}
		}
	}

	for _, entity := range extract.Entities {
		for _, chunkID := range wikiMapItemChunkIDs(entity.SourceChunkIDs, known) {
			part := out[chunkID]
			entityCopy := entity
			entityCopy.SourceChunkIDs = []string{chunkID}
			part.Entities = append(part.Entities, entityCopy)
			out[chunkID] = part
		}
	}
	for _, concept := range extract.Concepts {
		for _, chunkID := range wikiMapItemChunkIDs(concept.SourceChunkIDs, known) {
			part := out[chunkID]
			conceptCopy := concept
			conceptCopy.SourceChunkIDs = []string{chunkID}
			part.Concepts = append(part.Concepts, conceptCopy)
			out[chunkID] = part
		}
	}
	for _, claim := range extract.Claims {
		for _, chunkID := range wikiMapItemChunkIDs(claim.SourceChunkIDs, known) {
			part := out[chunkID]
			claimCopy := claim
			claimCopy.SourceChunkIDs = []string{chunkID}
			part.Claims = append(part.Claims, claimCopy)
			out[chunkID] = part
		}
	}
	for _, relation := range extract.Relations {
		for _, chunkID := range wikiMapItemChunkIDs(relation.SourceChunkIDs, known) {
			part := out[chunkID]
			relationCopy := relation
			relationCopy.SourceChunkIDs = []string{chunkID}
			part.Relations = append(part.Relations, relationCopy)
			out[chunkID] = part
		}
	}
	for _, topic := range extract.Topics {
		for _, chunkID := range wikiMapItemChunkIDs(topic.SourceChunkIDs, known) {
			part := out[chunkID]
			topicCopy := topic
			topicCopy.SourceChunkIDs = []string{chunkID}
			part.Topics = append(part.Topics, topicCopy)
			out[chunkID] = part
		}
	}
	return out
}

func wikiMapItemChunkIDs(sourceChunkIDs []string, known map[string]struct{}) []string {
	if len(sourceChunkIDs) == 0 {
		out := make([]string, 0, len(known))
		for chunkID := range known {
			out = append(out, chunkID)
		}
		sort.Strings(out)
		return out
	}
	out := make([]string, 0, len(sourceChunkIDs))
	seen := make(map[string]struct{}, len(sourceChunkIDs))
	for _, chunkID := range sourceChunkIDs {
		if _, ok := known[chunkID]; !ok {
			continue
		}
		if _, duplicate := seen[chunkID]; duplicate {
			continue
		}
		seen[chunkID] = struct{}{}
		out = append(out, chunkID)
	}
	return out
}
