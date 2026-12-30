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

// Package templatetest loads built-in templates for knowledge compiler tests.
package templatetest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// LoadConfig reads a built-in template relative to the compiler variant under test.
func LoadConfig(t testing.TB, filename string) map[string]any {
	t.Helper()
	path := filepath.Join("..", "..", "..", "knowledge_compile", "templates", filename)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var template struct {
		Config map[string]any `yaml:"config"`
	}
	if err := yaml.Unmarshal(data, &template); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	return template.Config
}

// CheckFields checks the rendered text against the YAML independently of the compiler's field lookup.
func CheckFields(t testing.TB, cfg map[string]any, section, text string, keys ...string) {
	t.Helper()
	spec, _ := cfg[section].(map[string]any)
	fields, _ := spec["fields"].([]any)
	if len(fields) == 0 {
		t.Fatalf("built-in template has no %s fields", section)
	}
	for i, raw := range fields {
		field, _ := raw.(map[string]any)
		for _, key := range keys {
			value, _ := field[key].(string)
			want := strings.TrimSpace(value)
			if want == "" {
				t.Fatalf("missing built-in %s.fields[%d].%s", section, i, key)
			}
			if !strings.Contains(text, want) {
				t.Errorf("missing guidance for %s.fields[%d].%s: %q", section, i, key, want)
			}
		}
	}
}
