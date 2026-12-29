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

package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/ingestion/component"
	_ "ragflow/internal/ingestion/component/knowledge_compiler"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/pipeline"
	"ragflow/internal/permission"
)

// memoryPipelineNodeIDs locates the MemoryMessage and Compiler nodes in the
// memory pipeline canvas so run-level overrides address the actual node ids
// (which come from the editable DSL).
func memoryPipelineNodeIDs(dsl map[string]any) (string, string, error) {
	components, _ := dsl["components"].(map[string]any)
	var memoryMessageID, compilerID string
	for id, raw := range components {
		comp, _ := raw.(map[string]any)
		obj, _ := comp["obj"].(map[string]any)
		name, _ := obj["component_name"].(string)
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "memorymessage":
			memoryMessageID = id
		case "compiler":
			compilerID = id
		}
	}
	if memoryMessageID == "" || compilerID == "" {
		return "", "", fmt.Errorf("memory pipeline is missing MemoryMessage or Compiler node")
	}
	return memoryMessageID, compilerID, nil
}

// compileMemoryKindViaPipeline executes the memory pipeline canvas for one
// kind: Begin -> MemoryMessage (windowing/prompt chunks) -> Compiler
// (compilation). The code only supplies run inputs/overrides and converts the
// compiler's raw products into extracted memory items; rendering, windowing,
// prompting, compilation, checkpointing and model calls all run through the
// pipeline components.
func (s *MemoryMessageService) compileMemoryKindViaPipeline(
	ctx context.Context,
	mem *CreateMemoryResponse,
	kind string,
	llmRef string,
	taskID string,
	clock memoryConversationClock,
	turns []MemoryTurn,
	earlier string,
) ([]extractedMemory, error) {
	template, err := builtinMemoryTemplate(kind)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPermanentMemoryTask, err)
	}
	templateConfig := withObservationTime(map[string]any(template.Config), clock)
	kccommon.GetMap(templateConfig, "options")["temperature"] = mem.Temperature
	templateConfig = withMemoryPromptOverrides(templateConfig, mem)

	dsl := memoryPipelineDSLForKind(kind)
	if dsl == nil {
		return nil, fmt.Errorf("%w: memory pipeline for %s not found", errPermanentMemoryTask, kind)
	}
	memoryMessageID, compilerID, err := memoryPipelineNodeIDs(dsl)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errPermanentMemoryTask, err)
	}
	dslBytes, err := json.Marshal(dsl)
	if err != nil {
		return nil, fmt.Errorf("%w: encode memory pipeline %s: %w", errPermanentMemoryTask, kind, err)
	}
	pipe, err := pipeline.NewPipelineFromDSL(dslBytes, taskID)
	if err != nil {
		return nil, fmt.Errorf("%w: compile memory pipeline %s: %w", errPermanentMemoryTask, kind, err)
	}

	messages := make([]map[string]any, 0, len(turns))
	for _, turn := range turns {
		messages = append(messages, map[string]any{
			"user_input":               turn.UserInput,
			"agent_response":           turn.AgentResponse,
			"created_at":               turn.CreatedAt,
			"original_conversation_at": turn.OriginalConversationAt,
		})
	}
	windowOptions := s.memoryWindowOptionsForKind(kind)
	inputs := map[string]any{
		"tenant_id":       mem.TenantID,
		"memory_id":       mem.ID,
		"dataset_id":      memoryCompileScope(mem.ID),
		"doc_id":          taskID,
		"task_id":         taskID,
		"messages":        messages,
		"earlier_context": earlier,
		"scope":           memoryScopeContext(mem),
	}

	run := func(attempt int) (map[string]any, error) {
		overrideParams := map[string]any{
			memoryMessageID: map[string]any{
				"window_chars":       windowOptions.WindowChars,
				"window_turns":       windowOptions.WindowTurns,
				"window_gap_minutes": windowOptions.WindowGapMinutes,
			},
			compilerID: map[string]any{
				"resolved_template": kccommon.TemplateInfo{
					ID:     template.ID,
					Kind:   template.Kind,
					Config: templateConfig,
				},
				"llm_id":                 llmRef,
				"embedding_model":        mem.EmbdID,
				"temperature":            mem.Temperature,
				"temperatureEnabled":     true,
				"chunks_per_batch":       1,
				"map_checkpoint_attempt": attempt,
				"emit_compiled_products": true,
			},
		}
		runCtx := permission.WithTenantID(ctx, mem.TenantID)
		if s.kvrocksClient != nil {
			runCtx = kccommon.WithMapCheckpointStore(runCtx, s.kvrocksClient)
		}
		return pipe.Run(runCtx, inputs, overrideParams)
	}

	parse := func(out map[string]any) ([]extractedMemory, []kccommon.Chunk, error) {
		terminal := out
		if raw, ok := out[compilerID]; ok {
			if mapped, ok := raw.(map[string]any); ok {
				terminal = mapped
			}
		}
		chunks := decodeMemoryPromptChunks(terminal["chunks"])
		sources, err := decodeMemoryWindowSources(terminal["window_sources"])
		if err != nil {
			return nil, nil, err
		}
		products := decodeMemoryCompiledProducts(terminal["compiled_products"])
		items := memoryItemsFromProducts(products, kind, taskID, clock.at, memoryScopeContext(mem), sources)
		return items, chunks, nil
	}

	wrapErr := func(err error) error {
		if errors.Is(err, kccommon.ErrConfigUnavailable) || errors.Is(err, errModelConfigUnavailable) {
			return fmt.Errorf("%w: %w: resolve compile deps: %w", errPermanentMemoryTask, errModelConfigUnavailable, err)
		}
		return fmt.Errorf("%w: pipeline %s: %w", errMemoryChatCall, kind, err)
	}

	out, err := run(0)
	if err != nil {
		return nil, wrapErr(err)
	}
	items, chunks, err := parse(out)
	if err != nil {
		return nil, err
	}
	if len(items) > 0 || !memoryChunksHaveSubstance(chunks) {
		return items, nil
	}
	for attempt := 1; attempt <= memoryEmptyExtractionRetries && len(items) == 0; attempt++ {
		common.Warn(fmt.Sprintf(
			"memory: %s extracted nothing from %s (%d rune(s), attempt %d/%d), re-reading the window",
			kind, taskID, memoryChunkRunes(chunks), attempt, memoryEmptyExtractionRetries,
		))
		out, err = run(attempt)
		if err != nil {
			return nil, wrapErr(err)
		}
		items, chunks, err = parse(out)
		if err != nil {
			return nil, err
		}
	}
	return items, nil
}

func decodeMemoryPromptChunks(raw any) []kccommon.Chunk {
	var maps []map[string]any
	switch value := raw.(type) {
	case []map[string]any:
		maps = value
	case []any:
		maps = make([]map[string]any, 0, len(value))
		for _, item := range value {
			if m, ok := item.(map[string]any); ok {
				maps = append(maps, m)
			}
		}
	}
	chunks := make([]kccommon.Chunk, 0, len(maps))
	for _, m := range maps {
		id, _ := m["id"].(string)
		text, _ := m["text"].(string)
		chunks = append(chunks, kccommon.Chunk{ID: id, Text: text})
	}
	return chunks
}

func decodeMemoryWindowSources(raw any) (map[string]memoryFactSource, error) {
	sources := map[string]memoryFactSource{}
	encoded, ok := raw.(string)
	if !ok || strings.TrimSpace(encoded) == "" {
		return sources, nil
	}
	var infos []component.MemoryWindowSourceInfo
	if err := json.Unmarshal([]byte(encoded), &infos); err != nil {
		return nil, fmt.Errorf("%w: decode memory window sources: %w", errMemoryChatCall, err)
	}
	for _, info := range infos {
		sources[info.WindowID] = memoryFactSourceFromInfo(info)
	}
	return sources, nil
}

func decodeMemoryCompiledProducts(raw any) []kccommon.Product {
	var maps []map[string]any
	switch value := raw.(type) {
	case []map[string]any:
		maps = value
	case []any:
		maps = make([]map[string]any, 0, len(value))
		for _, item := range value {
			if m, ok := item.(map[string]any); ok {
				maps = append(maps, m)
			}
		}
	}
	products := make([]kccommon.Product, 0, len(maps))
	for _, m := range maps {
		content, _ := m["content"].(string)
		meta := map[string]any{}
		if ids, ok := m["source_chunk_ids"]; ok {
			meta["source_chunk_ids"] = ids
		}
		products = append(products, kccommon.Product{Content: content, Meta: meta})
	}
	return products
}
