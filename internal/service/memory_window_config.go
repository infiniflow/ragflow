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

	"ragflow/internal/ingestion/pipeline"
)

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
