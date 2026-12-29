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
	"strings"

	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/pipeline"
	"ragflow/internal/server/config"
)

// resolveMemoryWindowOptions reads the MemoryMessage node params from the
// built-in memory pipeline canvas for kind and applies them to windowing.
// The canvas node is the front-end source of truth; the deployment config
// remains a fallback (and an explicit non-default WindowChars still wins so
// operators can tune it without editing the template).
func resolveMemoryWindowOptions(kind string, ingest config.MemoryIngestConfig) component.MemoryWindowOptions {
	defaults := config.DefaultMemoryIngestConfig()
	fallbackChars := ingest.WindowChars
	if fallbackChars <= 0 {
		fallbackChars = defaults.WindowChars
	}
	opts := component.DefaultMemoryWindowOptions()
	opts.WindowChars = fallbackChars

	params := memoryMessageParamsFromDSL(memoryPipelineDSLForKind(kind))
	if len(params) == 0 {
		return opts
	}
	parsed, err := component.ParseMemoryWindowOptions(params, fallbackChars)
	if err != nil {
		return opts
	}
	explicitChars := ingest.WindowChars > 0 && ingest.WindowChars != defaults.WindowChars
	if !explicitChars {
		opts.WindowChars = parsed.WindowChars
	}
	opts.WindowTurns = parsed.WindowTurns
	opts.WindowGapMinutes = parsed.WindowGapMinutes
	return opts
}

// memoryPipelineDSLForKind finds the built-in memory pipeline canvas whose
// Compiler targets kind. There is one memory pipeline per compile kind
// (memory_pipeline_<kind>.json).
func memoryPipelineDSLForKind(kind string) map[string]any {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return nil
	}
	registry, err := pipeline.DefaultRegistry()
	if err != nil || registry == nil {
		return nil
	}
	for _, meta := range registry.List().BuiltinPipelines {
		if meta == nil || meta.Kind != pipeline.BuiltinPipelineKindMemory {
			continue
		}
		tpl, ok := registry.Get(meta.ParserID)
		if !ok || tpl == nil {
			continue
		}
		if memoryPipelineTargetsKind(tpl.DSL, kind) {
			return tpl.DSL
		}
	}
	return nil
}

func memoryPipelineTargetsKind(dsl map[string]any, kind string) bool {
	components, _ := dsl["components"].(map[string]any)
	for _, raw := range components {
		comp, _ := raw.(map[string]any)
		obj, _ := comp["obj"].(map[string]any)
		params, _ := obj["params"].(map[string]any)
		for _, key := range []string{"builtin_compiler_id", "compilation_template_id"} {
			if target, _ := params[key].(string); strings.EqualFold(strings.TrimSpace(target), kind) {
				return true
			}
		}
	}
	return false
}

func memoryMessageParamsFromDSL(dsl map[string]any) map[string]any {
	components, _ := dsl["components"].(map[string]any)
	for _, raw := range components {
		comp, _ := raw.(map[string]any)
		obj, _ := comp["obj"].(map[string]any)
		name, _ := obj["component_name"].(string)
		if !strings.EqualFold(strings.TrimSpace(name), "MemoryMessage") {
			continue
		}
		params, _ := obj["params"].(map[string]any)
		return params
	}
	return nil
}

func (s *MemoryMessageService) memoryWindowOptionsForKind(kind string) component.MemoryWindowOptions {
	ingest := config.DefaultMemoryIngestConfig()
	if s != nil && s.memories != nil {
		ingest = s.memories.effectiveIngestConfig()
	}
	return resolveMemoryWindowOptions(kind, ingest)
}

func (s *MemoryMessageService) memoryWindowOptionsForMemory(mem *CreateMemoryResponse) component.MemoryWindowOptions {
	if mem == nil {
		return s.memoryWindowOptionsForKind("")
	}
	kinds := resolveMemoryCompileKinds(mem.MemoryType)
	kind := ""
	if len(kinds) > 0 {
		kind = kinds[0]
	}
	return s.memoryWindowOptionsForKind(kind)
}
