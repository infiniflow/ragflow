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

package common

import (
	"fmt"
	"strings"
)

// NormalizeImageSetup maps a setups["image"] block onto the unified contract:
//
//	ocr_enabled:           bool
//	parse_method:          "deepdoc" | "paddleocr"
//	layout_recognizer:     instance/model reference
//	image_vision_model_id: per-image VLM reference (empty = global)
//
// The retired ocr_model_id and deepdoc_instance_id keys are consumed and never
// emitted. The function is pure: it does not mutate setup, and normalizing an
// already-normalized result is a no-op. It is shared by the parser boundary,
// the stored-config migration, and the frontend contract so a legacy canvas
// gets the same interpretation everywhere.
//
// The ocr_enabled switch decides the contract: when present it is authoritative
// and parse_method is an engine token (any other value is dead data and an
// error). When absent the reader falls back to the legacy reading where
// "ocr"/empty selects local OCR and any other value is a VLM model reference.
func NormalizeImageSetup(setup map[string]any) (map[string]any, error) {
	if err := validateImageSetupTypes(setup); err != nil {
		return nil, err
	}

	hasSwitch := false
	switchValue := false
	if raw, exists := setup["ocr_enabled"]; exists {
		hasSwitch = true
		switchValue = raw.(bool)
	}

	method := trimStringValue(setup["parse_method"])
	ocrModel := trimStringValue(setup["ocr_model_id"])
	instance := trimStringValue(setup["deepdoc_instance_id"])
	layout := trimStringValue(setup["layout_recognizer"])
	perImageVLM := trimStringValue(setup["image_vision_model_id"])

	engine, useOCR, err := resolveImageEngine(hasSwitch, switchValue, method, ocrModel, layout, perImageVLM)
	if err != nil {
		return nil, err
	}

	// A legacy VLM reference moves into the per-image field; an explicit field
	// always wins. Under the new contract parse_method is never a VLM ref.
	if !hasSwitch && !useOCR && perImageVLM == "" {
		perImageVLM = method
	}

	// ocr_model_id names a PaddleOCR model and forces the paddleocr engine.
	// A non-empty layout_recognizer is kept as that engine's model reference;
	// otherwise the retired field supplies it.
	if ocrModel != "" {
		engine = "paddleocr"
		if layout == "" {
			layout = ocrModel
		}
	} else if engine == "deepdoc" && layout == "" && instance != "" {
		// The retired deepdoc_instance_id only feeds the default engine.
		layout = instance
	}
	// For paddleocr, deepdoc_instance_id is dead data and is dropped.
	// An explicit paddleocr engine with no model reference is a configuration
	// error (D2): fail at construction instead of silently falling back.
	if engine == "paddleocr" && layout == "" {
		return nil, fmt.Errorf("image setup: paddleocr engine requires layout_recognizer")
	}

	out := make(map[string]any, len(setup)+4)
	for k, v := range setup {
		switch k {
		case "ocr_enabled", "parse_method", "ocr_model_id", "deepdoc_instance_id", "layout_recognizer", "image_vision_model_id":
			continue
		}
		out[k] = v
	}
	out["ocr_enabled"] = useOCR
	out["parse_method"] = engine
	out["layout_recognizer"] = layout
	out["image_vision_model_id"] = perImageVLM
	return out, nil
}

func validateImageSetupTypes(setup map[string]any) error {
	if raw, ok := setup["ocr_enabled"]; ok {
		if _, ok := raw.(bool); !ok {
			return fmt.Errorf("image setup: ocr_enabled must be a boolean")
		}
	}
	for _, key := range []string{
		"parse_method", "ocr_model_id", "deepdoc_instance_id",
		"layout_recognizer", "image_vision_model_id",
	} {
		if raw, ok := setup[key]; ok {
			if _, ok := raw.(string); !ok {
				return fmt.Errorf("image setup: %s must be a string", key)
			}
		}
	}
	return nil
}

func trimStringValue(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(s)
}

func resolveImageEngine(hasSwitch bool, switchValue bool, method, ocrModel, layout, perImageVLM string) (engine string, useOCR bool, err error) {
	if hasSwitch {
		useOCR = switchValue
		switch {
		case method == "", strings.EqualFold(method, "ocr"):
			engine = "deepdoc"
		case strings.EqualFold(method, "deepdoc"):
			if ocrModel != "" {
				return "", false, fmt.Errorf("image setup: parse_method deepdoc conflicts with ocr_model_id")
			}
			engine = "deepdoc"
		case strings.EqualFold(method, "paddleocr"):
			engine = "paddleocr"
		default:
			return "", false, fmt.Errorf("image setup: parse_method %q is not an engine token", method)
		}
		return engine, useOCR, nil
	}

	// Legacy (no switch): engine tokens in parse_method were VLM references.
	if method == "" || strings.EqualFold(method, "ocr") {
		return "deepdoc", true, nil
	}
	if (strings.EqualFold(method, "deepdoc") || strings.EqualFold(method, "paddleocr")) &&
		(layout != "" || perImageVLM != "") {
		return "", false, fmt.Errorf("image setup: engine token parse_method requires ocr_enabled")
	}
	return "deepdoc", false, nil
}
