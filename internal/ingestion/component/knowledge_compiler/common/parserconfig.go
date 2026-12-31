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

// Get mirrors _struct_get: case-insensitive lookup against the first
// matching key. Returns nil when no key is present.
func Get(cfg map[string]any, keys ...string) any {
	if cfg == nil {
		return nil
	}
	for _, k := range keys {
		if v, ok := cfg[k]; ok {
			return v
		}
		kl := strings.ToLower(k)
		for ck, v := range cfg {
			if strings.ToLower(ck) == kl {
				return v
			}
		}
	}
	return nil
}

// GetMap is Get narrowed to a map value (nil when absent or not a map).
func GetMap(cfg map[string]any, key string) map[string]any {
	if m, ok := Get(cfg, key).(map[string]any); ok {
		return m
	}
	return nil
}

// Localize resolves a multilingual config value to the requested language.
// Mirrors _struct_localize
//   - string              → returned as-is
//   - []string / []any    → numbered lines ("1. item\n2. item")
//   - map[string]string   → value for lang, else "en" (only when lang != "en")
//   - map[string]any      → lang then "en", each recursively localized
//
// There is deliberately no arbitrary-first-value fallback: returns ""
// when neither the requested language nor "en" is present, and silently
// picking an unrelated language would drift the rendered prompts.
func Localize(value any, lang string) string {
	switch v := value.(type) {
	case string:
		return v
	case []string:
		return numberedJoin(v)
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			parts = append(parts, fmt.Sprint(item))
		}
		return numberedJoin(parts)
	case map[string]string:
		if s, ok := v[lang]; ok {
			return s
		}
		if lang != "en" {
			return v["en"]
		}
		return ""
	case map[string]any:
		if raw, ok := v[lang]; ok {
			if out := Localize(raw, lang); out != "" {
				return out
			}
		}
		if lang != "en" {
			if raw, ok := v["en"]; ok {
				return Localize(raw, "en")
			}
		}
		return ""
	default:
		return ""
	}
}

// numberedJoin renders a list config value the way _struct_localize
// does: "1. first\n2. second\n...".
func numberedJoin(items []string) string {
	var b strings.Builder
	for i, item := range items {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d. %s", i+1, item)
	}
	return b.String()
}

// TemplateFields reads the fields of a template section from decoded JSON or a typed map slice.
func TemplateFields(cfg map[string]any) []any {
	if fields, ok := cfg["fields"].([]any); ok {
		return fields
	}
	if fields, ok := cfg["fields"].([]map[string]any); ok {
		out := make([]any, 0, len(fields))
		for _, f := range fields {
			out = append(out, f)
		}
		return out
	}
	return nil
}

// NormalizeGuidanceLanguage maps the compiler language setting to a template localization key.
func NormalizeGuidanceLanguage(language string) string {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "chinese", "zh":
		return "zh"
	case "english", "en":
		return "en"
	default:
		return language
	}
}

// LocalizeGuidance picks the first nonblank value from the configured
// language key, its short code, and English.
func LocalizeGuidance(value any, language string) string {
	for _, key := range []string{language, NormalizeGuidanceLanguage(language), "en"} {
		var text string
		switch v := value.(type) {
		case map[string]any:
			text = guidanceText(v[key], key)
		case map[string]string:
			text = v[key]
		default:
			return guidanceText(value, language)
		}
		if strings.TrimSpace(text) != "" {
			return text
		}
	}
	return ""
}

// Filter before numbering so a blank list cannot supply a rule consisting of "1.".
func guidanceText(value any, language string) string {
	switch v := value.(type) {
	case []string:
		return numberedGuidance(v)
	case []any:
		return numberedGuidance(v)
	default:
		return Localize(value, language)
	}
}

func numberedGuidance[T any](items []T) string {
	lines := make([]string, 0, len(items))
	for _, item := range items {
		// Formatting collections as "map[]" or "[]" would block fallback.
		if text := StringOf(item); strings.TrimSpace(text) != "" {
			lines = append(lines, text)
		}
	}
	return numberedJoin(lines)
}

// RenderTypeGuidance formats types in declaration order using the compiler's localization rules.
func RenderTypeGuidance(fields []any, language string, localize func(any, string) string) string {
	var lines []string
	for _, raw := range fields {
		field, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		typeName, _ := field["type"].(string)
		if s, ok := field["type"].(fmt.Stringer); ok {
			typeName = s.String()
		}
		typeName = strings.TrimSpace(typeName)
		if typeName == "" {
			continue
		}
		line := typeName
		if description := strings.TrimSpace(localize(field["description"], language)); description != "" {
			line += ": " + description
		}
		if rule := strings.TrimSpace(localize(field["rule"], language)); rule != "" {
			line += "\n" + rule
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
