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

package templates

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

//go:embed *.json
var templateFS embed.FS

var (
	registryOnce sync.Once
	registry     []*entity.CanvasTemplate
	registryErr  error
)

// List returns independent copies of the embedded agent template catalogue.
func List() ([]*entity.CanvasTemplate, error) {
	registryOnce.Do(func() {
		entries, err := templateFS.ReadDir(".")
		if err != nil {
			registryErr = err
			return
		}
		ids := make(map[string]bool, len(entries))
		for _, entry := range entries {
			// compiler.json is a bare pipeline DSL fixture, not a catalogue entry.
			if entry.Name() == "compiler.json" {
				continue
			}
			raw, err := templateFS.ReadFile(entry.Name())
			if err != nil {
				registryErr = fmt.Errorf("read agent template %s: %w", entry.Name(), err)
				return
			}
			tmpl, err := parseCanvasTemplateFile(raw)
			if err != nil {
				registryErr = fmt.Errorf("parse agent template %s: %w", entry.Name(), err)
				return
			}
			if tmpl.ID == "" || tmpl.Title == nil || tmpl.DSL == nil {
				registryErr = fmt.Errorf("agent template %s requires id, title and dsl", entry.Name())
				return
			}
			if ids[tmpl.ID] {
				registryErr = fmt.Errorf("duplicate agent template id %q", tmpl.ID)
				return
			}
			ids[tmpl.ID] = true
			registry = append(registry, tmpl)
		}
	})
	if registryErr != nil {
		return nil, registryErr
	}
	templates := make([]*entity.CanvasTemplate, len(registry))
	for i, tmpl := range registry {
		copy := *tmpl
		copy.Title = common.DeepCopyMap(tmpl.Title)
		copy.Description = common.DeepCopyMap(tmpl.Description)
		copy.DSL = common.DeepCopyMap(tmpl.DSL)
		copy.CanvasTypes = common.DeepCopySlice(tmpl.CanvasTypes)
		if tmpl.Avatar != nil {
			avatar := *tmpl.Avatar
			copy.Avatar = &avatar
		}
		if tmpl.CanvasType != nil {
			canvasType := *tmpl.CanvasType
			copy.CanvasType = &canvasType
		}
		templates[i] = &copy
	}
	return templates, nil
}

func parseCanvasTemplateFile(raw []byte) (*entity.CanvasTemplate, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var data map[string]any
	if err := decoder.Decode(&data); err != nil {
		return nil, err
	}

	tmpl := &entity.CanvasTemplate{
		CanvasCategory: "agent_canvas",
	}

	switch id := data["id"].(type) {
	case string:
		tmpl.ID = strings.TrimSpace(id)
	case json.Number:
		tmpl.ID = id.String()
	default:
		return nil, fmt.Errorf("id must be a string or number")
	}
	if v, ok := data["title"].(map[string]any); ok {
		tmpl.Title = v
	}
	if v, ok := data["description"].(map[string]any); ok {
		tmpl.Description = v
	}
	if v, ok := data["avatar"].(string); ok && v != "" {
		tmpl.Avatar = &v
	}
	if v, ok := data["canvas_category"].(string); ok && v != "" {
		tmpl.CanvasCategory = v
	}

	canvasTypes := collectCanvasTypes(data["canvas_type"], data["canvas_types"])
	if len(canvasTypes) > 0 {
		tmpl.CanvasTypes = canvasTypes
		if first, ok := canvasTypes[0].(string); ok {
			tmpl.CanvasType = &first
		}
	}

	if v, ok := data["dsl"].(map[string]any); ok {
		tmpl.DSL = v
	}

	return tmpl, nil
}

func collectCanvasTypes(rawType, rawTypes any) entity.JSONSlice {
	seen := make(map[string]struct{})
	var result entity.JSONSlice

	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if _, ok := seen[s]; ok {
			return
		}
		seen[s] = struct{}{}
		result = append(result, s)
	}

	if s, ok := rawType.(string); ok {
		add(s)
	}

	switch v := rawTypes.(type) {
	case []any:
		for _, item := range v {
			if s, ok := item.(string); ok {
				add(s)
			}
		}
	case []string:
		for _, s := range v {
			add(s)
		}
	case string:
		add(v)
	}

	return result
}
