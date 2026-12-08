//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package component

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/task/indexdoc"
	"ragflow/internal/tokenizer"
)

func TestTokenizerQuestionKeywordNormalizationBeforeIndexing(t *testing.T) {
	tokenizer.SetEngineType("infinity")
	t.Cleanup(func() { tokenizer.SetEngineType("") })

	const body = "The equipment operates continuously."
	for _, mode := range []struct {
		name     string
		methods  []string
		fullText bool
	}{
		{"embedding_only", []string{"embedding"}, false},
		{"full_text_and_embedding", []string{"full_text", "embedding"}, true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			for _, tc := range []struct {
				name           string
				field          string
				enrichment     map[string]any
				extract        bool
				wantQ          []string
				wantK          []string
				input          string
				retainedTokens map[string]string
			}{
				{
					name: "generated_questions", field: "questions", extract: true,
					wantQ: []string{"When does it run?", "What uses power?"},
					wantK: []string{"drive", "motor"},
					input: "When does it run?\nWhat uses power?",
				},
				{
					name: "generated_keywords", field: "keywords", extract: true,
					wantQ: []string{"When does it run?", "What uses power?"},
					wantK: []string{"drive", "motor"},
					input: "drive,motor",
				},
				{
					name: "retained_lists", field: "keywords",
					enrichment: map[string]any{
						"questions": "", "keywords": "",
						"question_kwd":  []string{"Oil, coolant and power?", "Who runs it?"},
						"important_kwd": []string{"drive, belts", "motor"},
						"question_tks":  "oil coolant power who runs",
						"important_tks": "drive belts motor",
					},
					retainedTokens: map[string]string{
						"question_tks": "oil coolant power who runs", "important_tks": "drive belts motor",
					},
					wantQ: []string{"Oil, coolant and power?", "Who runs it?"},
					wantK: []string{"drive, belts", "motor"},
					input: "drive, belts,motor",
				},
				{
					name: "explicit_questions_override_old_list", field: "questions",
					enrichment: map[string]any{
						"questions":    "Is it on?\nIs it hot?",
						"question_kwd": []string{"Old question"}, "question_tks": "old question tokens",
					},
					wantQ: []string{"Is it on?", "Is it hot?"},
					input: "Is it on?\nIs it hot?",
				},
				{
					name: "explicit_keywords_override_old_list", field: "keywords",
					enrichment: map[string]any{
						"keywords":      "drive,,motor；housing",
						"important_kwd": []string{"Old keyword"}, "important_tks": "old keyword tokens",
					},
					wantK: []string{"drive", "", "motor；housing"},
					input: "drive,,motor；housing",
				},
				{
					name: "orphaned_tokens_without_terms",
					enrichment: map[string]any{
						"question_tks": "old question tokens", "important_tks": "old keyword tokens",
					},
					input: body,
				},
				{
					name: "default_text_selection",
					enrichment: map[string]any{
						"questions": "Canonical question?", "question_kwd": []string{"Old question"},
						"keywords": "explicit,keyword", "important_kwd": []string{"Old keyword"},
					},
					wantQ: []string{"Canonical question?"},
					wantK: []string{"explicit", "keyword"},
					input: body,
				},
			} {
				t.Run(tc.name, func(t *testing.T) {
					chunk := map[string]any{"text": body}
					for key, value := range tc.enrichment {
						chunk[key] = value
					}
					in := map[string]any{"output_format": "chunks", "chunks": []map[string]any{chunk}}
					if tc.extract {
						llm := withStubChatInvoker(t,
							stubResponse{Content: "drive, motor"},
							stubResponse{Content: "When does it run?\nWhat uses power?"},
						)
						extractor := &ExtractorComponent{Param: schema.ExtractorParam{
							LLMID:     "test-chat",
							Keywords:  schema.KeywordExtractConfig{Enabled: true, TopN: 2},
							Questions: schema.QuestionExtractConfig{Enabled: true, TopN: 2},
						}}
						var err error
						in, err = extractor.Invoke(t.Context(), nil, in)
						if err != nil || llm.Calls() != 2 {
							t.Fatalf("Extractor: err=%v, LLM calls=%d, want 2", err, llm.Calls())
						}
					}
					in["kb_id"] = "test-kb"
					encoder := newStubEmbedder(2)
					params := map[string]any{"search_method": mode.methods}
					if tc.field != "" {
						params["fields"] = []string{tc.field}
					}
					component, err := NewTokenizerComponentWithResolver(params, func(context.Context, string, string) (Embedder, string, error) {
						return encoder, "", nil
					})
					if err != nil {
						t.Fatal(err)
					}
					out, err := component.Invoke(t.Context(), nil, in)
					if err != nil {
						t.Fatal(err)
					}
					if len(encoder.callInputs) != 1 || !slices.Equal(encoder.callInputs[0], []string{tc.input}) {
						t.Errorf("embedding inputs = %q, want [%q]", encoder.callInputs, tc.input)
					}

					docs := indexdoc.NormalizeChunks(out)
					if len(docs) != 1 {
						t.Fatalf("index input has %d chunks, want 1", len(docs))
					}
					if _, err := indexdoc.ProcessChunksForPipeline(docs, "test-doc", "equipment.txt", time.Time{}); err != nil {
						t.Fatalf("pre-index processing: %v", err)
					}
					doc := docs[0]
					if got, ok := doc["q_2_vec"].([]float64); !ok || !slices.Equal(got, []float64{1, 0}) {
						t.Errorf("index embedding = %v, want [1 0]", doc["q_2_vec"])
					}
					if doc["content_with_weight"] != body {
						t.Errorf("indexed body = %q, want %q", doc["content_with_weight"], body)
					}
					for _, check := range []struct {
						source, list, tokens, separator string
						want                            []string
					}{
						{"questions", "question_kwd", "question_tks", "\n", tc.wantQ},
						{"keywords", "important_kwd", "important_tks", ",", tc.wantK},
					} {
						if _, ok := doc[check.source]; ok {
							t.Errorf("index carried source field %q", check.source)
						}
						if got, _ := doc[check.list].([]string); !slices.Equal(got, check.want) {
							t.Errorf("indexed %s = %q, want %q", check.list, got, check.want)
						}
						if len(check.want) == 0 {
							if got, ok := doc[check.tokens]; ok {
								t.Errorf("indexed %s = %q, want absent with no source terms", check.tokens, got)
							}
						} else if mode.fullText {
							if want := strings.Join(check.want, check.separator); doc[check.tokens] != want {
								t.Errorf("indexed %s = %q, want %q", check.tokens, doc[check.tokens], want)
							}
						} else if want, ok := tc.retainedTokens[check.tokens]; ok {
							if got := doc[check.tokens]; got != want {
								t.Errorf("indexed %s = %q, want retained %q", check.tokens, got, want)
							}
						} else if raw, _ := doc[check.tokens].(string); strings.HasPrefix(raw, "old ") {
							t.Errorf("conflicting tokens carried into index: %s = %q", check.tokens, raw)
						}
					}
				})
			}
		})
	}
}
