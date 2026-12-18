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

package pipeline

import (
	"fmt"
	"strings"

	"ragflow/internal/agent/canvas"
	"ragflow/internal/common"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

// An intermediate PageChunker carries figure offsets through slide grouping.
// Other chunkers may discard the source boundaries needed for inline figures.
func supportsImageReferences(c *canvas.Canvas, id string, raw map[string]any) bool {
	node := c.Components[id]
	families := []string{"pdf", "docx", "doc", "html", "markdown", "slides", "epub"}
	switch node.Obj.ComponentName {
	case common.ComponentNameTableChunker:
		families = []string{"spreadsheet"}
	case common.ComponentNameGeneralChunker, common.ComponentNameTokenChunker,
		common.ComponentNameTitleChunker, common.ComponentNameManualChunker,
		common.ComponentNameGroupTitleChunker, common.ComponentNameHierarchyTitleChunker,
		common.ComponentNameQAChunker, common.ComponentNameOneChunker, common.ComponentNamePageChunker:
	default:
		return false
	}
	for _, target := range node.Downstream {
		if strings.HasSuffix(c.Components[target].Obj.ComponentName, "Chunker") {
			return false
		}
	}
	if len(node.Upstream) != 1 {
		return false
	}
	parserID := node.Upstream[0]
	parent := c.Components[parserID]
	if parent.Obj.ComponentName == common.ComponentNamePageChunker && node.Obj.ComponentName != common.ComponentNameTableChunker {
		if len(parent.Upstream) != 1 || len(parent.Downstream) != 1 || parent.Downstream[0] != id {
			return false
		}
		parserID = parent.Upstream[0]
		parent = c.Components[parserID]
	}
	if parent.Obj.ComponentName != common.ComponentNameParser {
		return false
	}
	params := schema.FlattenLegacyParserSetups(parent.Obj.Params)
	overrides, _ := raw[parserID].(map[string]any)
	overrides = schema.FlattenLegacyParserSetups(overrides)
	for _, family := range families {
		// Parser overrides for undeclared families are dropped by cleanComponentParams.
		v, declared := params[family]
		if !declared {
			continue
		}
		if override, ok := overrides[family]; ok {
			v = override
		}
		setup, ok := v.(map[string]any)
		if !ok {
			continue
		}
		method, _ := setup["parse_method"].(string)
		method = strings.ToLower(strings.TrimSpace(method))
		if family == "spreadsheet" {
			// Only the local XLSX parser supplies worksheet and row anchors.
			return method == "" || method == "deepdoc" || method == "deepdoc parser" || method == "excelize"
		}
		if family == "pdf" && parser.IsPlainTextPDFMethod(method) {
			continue
		}
		switch method {
		case "flowchart", "mindmap", "text", "plain_text":
			continue
		}
		return true
	}
	return false
}

func setImageStrategyDefault(dsl map[string]any) {
	c, err := canvas.DecodeFromDSL(dsl)
	if err != nil {
		return
	}
	chunkerIDs := make(map[string]struct{})
	for id, node := range c.Components {
		if !supportsImageReferences(c, id, nil) {
			continue
		}
		params := node.Obj.Params
		if params == nil {
			continue
		}
		if _, ok := params[schema.ImageStrategyKey]; !ok {
			params[schema.ImageStrategyKey] = schema.ImageStandard
		}
		chunkerIDs[id] = struct{}{}
	}
	graph, _ := dsl["graph"].(map[string]any)
	nodes, _ := graph["nodes"].([]any)
	for _, raw := range nodes {
		node, _ := raw.(map[string]any)
		id, _ := node["id"].(string)
		if _, found := chunkerIDs[id]; !found {
			continue
		}
		data, _ := node["data"].(map[string]any)
		form, _ := data["form"].(map[string]any)
		if form == nil && data != nil {
			form = map[string]any{}
			data["form"] = form
		}
		if _, ok := form[schema.ImageStrategyKey]; form != nil && !ok {
			form[schema.ImageStrategyKey] = schema.ImageStandard
		}
	}
}

func effectiveImageStrategy(params, overrides map[string]any) any {
	if v, ok := overrides[schema.ImageStrategyKey]; ok {
		return v
	}
	return params[schema.ImageStrategyKey]
}

func validateImageNodes(c *canvas.Canvas, raw map[string]any) (bool, error) {
	enabled := false
	for id, v := range raw {
		params, _ := v.(map[string]any)
		if _, exists := c.Components[id]; !exists && params[schema.ImageStrategyKey] != nil {
			return false, fmt.Errorf("%s: unknown chunk image strategy node", id)
		}
	}
	for id, node := range c.Components {
		overrides, _ := raw[id].(map[string]any)
		if node.Obj.Params[schema.ForwardImageSource] != nil || overrides[schema.ForwardImageSource] != nil {
			return false, fmt.Errorf("%s: %s is reserved for pipeline execution", id, schema.ForwardImageSource)
		}
		strategy := effectiveImageStrategy(node.Obj.Params, overrides)
		if strategy == nil {
			continue
		}
		if err := schema.ValidateImageStrategy(strategy); err != nil {
			return false, fmt.Errorf("%s: %w", id, err)
		}
		if strategy == schema.ImageReferences {
			if !supportsImageReferences(c, id, raw) {
				return false, fmt.Errorf("%s: chunk image references require an image-capable parser and a final chunker with source boundaries", id)
			}
			enabled = true
		}
	}
	return enabled, nil
}

// ValidateCanvasOptions allows disconnected draft nodes while validating their option values.
func ValidateCanvasOptions(dsl map[string]any, draft bool) error {
	components, _ := dsl["components"].(map[string]any)
	for id, v := range components {
		node, _ := v.(map[string]any)
		obj, _ := node["obj"].(map[string]any)
		params, _ := obj["params"].(map[string]any)
		if params == nil {
			params, _ = node["params"].(map[string]any)
		}
		if params[schema.ForwardImageSource] != nil {
			return fmt.Errorf("%s: %s is reserved for pipeline execution", id, schema.ForwardImageSource)
		}
		strategy := params[schema.ImageStrategyKey]
		if strategy == nil {
			continue
		}
		if !draft {
			c, err := canvas.DecodeFromDSL(dsl)
			if err != nil {
				return err
			}
			_, err = validateImageNodes(c, nil)
			return err
		}
		if err := schema.ValidateImageStrategy(strategy); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
	}
	return nil
}

func (p *Pipeline) prepareImageNodes(overrides map[string]any) (bool, error) {
	enabled, err := validateImageNodes(p.canvas, overrides)
	if err != nil || !enabled {
		return false, err
	}
	for id, node := range p.canvas.Components {
		if node.Obj.ComponentName != common.ComponentNamePageChunker || len(node.Downstream) != 1 {
			continue
		}
		target := node.Downstream[0]
		child, _ := overrides[target].(map[string]any)
		if effectiveImageStrategy(p.canvas.Components[target].Obj.Params, child) == schema.ImageReferences {
			params, _ := overrides[id].(map[string]any)
			params = cloneMapOrEmpty(params)
			params[schema.ForwardImageSource] = true
			overrides[id] = params
		}
	}
	return true, nil
}
