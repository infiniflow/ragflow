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

package models

import (
	"slices"
	"testing"
)

func TestQueryTextsAddsTheQwen3EmbeddingInstruction(t *testing.T) {
	texts := []string{"what does ragflow do", "who maintains it"}
	instructed := []string{qwen3EmbeddingQueryInstruction + texts[0], qwen3EmbeddingQueryInstruction + texts[1]}
	cases := []struct {
		model string
		want  []string
	}{
		{"Qwen/Qwen3-Embedding-0.6B", instructed},
		{"qwen/qwen3-embedding-8b", instructed},
		{"Qwen/Qwen3-Embedding-8B-batch", instructed},
		{"qwen3-embedding:0.6b", instructed},
		{"Qwen/Qwen3-VL-Embedding-8B", texts},
		{"BAAI/bge-m3", texts},
	}
	for _, tc := range cases {
		model := tc.model
		if got := queryTexts(&model, texts); !slices.Equal(got, tc.want) {
			t.Errorf("queryTexts(%q) = %q, want %q", tc.model, got, tc.want)
		}
	}
	if got := queryTexts(nil, texts); !slices.Equal(got, texts) {
		t.Errorf("queryTexts(nil) = %q, want the texts unchanged", got)
	}
	if texts[0] != "what does ragflow do" || texts[1] != "who maintains it" {
		t.Errorf("caller's texts changed to %q", texts)
	}
}

// TestEmbedSendsTheQwen3EmbeddingInstructionOnlyWithQueries drives Embed with a
// model name the catalog does not list (an Ollama tag), so the calibrated counter
// is used and no tokenizer asset is needed.
func TestEmbedSendsTheQwen3EmbeddingInstructionOnlyWithQueries(t *testing.T) {
	const text = "what does ragflow do"
	for _, tc := range []struct {
		name  string
		query bool
		want  string
	}{
		{"query", true, qwen3EmbeddingQueryInstruction + text},
		{"document", false, text},
	} {
		t.Run(tc.name, func(t *testing.T) {
			driver := &recordingEmbedDriver{}
			model := newEmbedModel(t, driver, "", 8192)
			modelName := "qwen3-embedding:0.6b"
			model.ModelName = &modelName

			if _, err := model.Embed(t.Context(), EmbedRequest{Texts: []string{text}, Query: tc.query}, nil, nil); err != nil {
				t.Fatalf("Embed: %v", err)
			}
			if len(driver.attempts) != 1 || !slices.Equal(driver.attempts[0], []string{tc.want}) {
				t.Errorf("driver attempts = %q, want one request with %q", driver.attempts, tc.want)
			}
		})
	}
}
