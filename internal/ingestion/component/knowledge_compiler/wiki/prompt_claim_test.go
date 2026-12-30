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
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/knowledge_compiler/internal/templatetest"
)

func TestWikiMapPromptClaimGuidance(t *testing.T) {
	tests := []struct {
		name   string
		fields []any
		want   []string
	}{
		{
			name: "canonical fields",
			fields: []any{
				map[string]any{"statement": "  Extract only audited financial claims.  ", "subject": "Use the legal entity name."},
				map[string]any{"statement": "Keep the reporting period.", "subject": "Do not use department aliases."},
			},
			want: []string{
				"- Claim statement guidance: Extract only audited financial claims.\nKeep the reporting period.",
				"- Claim subject guidance: Use the legal entity name.\nDo not use department aliases.",
			},
		},
		{
			name:   "missing subject retains its default",
			fields: []any{map[string]any{"statement": "Extract only dated claims."}},
			want:   []string{"- Claim statement guidance: Extract only dated claims.", "- Claim subject guidance: entity or concept that the claim is about"},
		},
		{
			name:   "empty fields retain defaults",
			fields: []any{},
			want:   []string{"- Claim statement guidance: factual statement", "- Claim subject guidance: entity or concept that the claim is about"},
		},
		{
			name: "blank fields retain defaults",
			fields: []any{
				map[string]any{"statement": " \n ", "subject": ""},
				nil,
			},
			want: []string{"- Claim statement guidance: factual statement", "- Claim subject guidance: entity or concept that the claim is about"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := map[string]any{"claim": map[string]any{"fields": tt.fields}}
			prompt, _ := buildWikiMapPrompt("doc-1", nil, cfg, "English")
			for _, want := range tt.want {
				if !strings.Contains(prompt, want) {
					t.Errorf("MAP prompt missing claim guidance %q", want)
				}
			}
		})
	}
}

func TestWikiMapPromptConceptGuidance(t *testing.T) {
	cfg := map[string]any{"concept": map[string]any{"fields": []any{
		map[string]any{"term": "  Audit  ", "definition_excerpt": "Independent review"},
		map[string]any{"term": "Revenue", "definition_excerpt": "Sales income"},
	}}}
	prompt, _ := buildWikiMapPrompt("doc-1", nil, cfg, "English")
	for _, want := range []string{
		"- Concept term guidance: Audit|Revenue",
		"- Concept definition guidance: Audit:Independent review\nRevenue:Sales income",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("MAP prompt missing concept guidance %q", want)
		}
	}
}

func TestWikiMapPromptUsesBuiltinClaimGuidance(t *testing.T) {
	cfg := templatetest.LoadConfig(t, "wiki.yaml")
	prompt, _ := buildWikiMapPrompt("doc-1", nil, cfg, "English")
	templatetest.CheckFields(t, cfg, "claim", prompt, "statement", "subject")
}
