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
	"reflect"
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

func TestExtractorQuestionsReachTokenizerEmbedding(t *testing.T) {
	const body = "Equipment operates continuously for 24 hours."
	const questions = "When may equipment stop?\nWhat is the operating period?"
	for _, tc := range []struct {
		name     string
		fields   []string
		chunk    map[string]any
		wantText string
		wantLLM  int32
		enabled  bool
	}{
		{"generated_questions", []string{"questions"}, map[string]any{"text": body}, questions, 1, true},
		{"generated_questions_and_text", []string{"questions", "text"}, map[string]any{"text": body}, questions + body, 1, true},
		{"retained_questions", []string{"questions"}, map[string]any{"text": body, "question_kwd": []string{"Existing question?", "Another question?"}}, "Existing question?\nAnother question?", 0, true},
		{"empty_canonical_uses_generated_questions", []string{"questions"}, map[string]any{"text": body, "questions": "", "question_kwd": []string{"Retained question?"}}, "Retained question?", 0, true},
		{"canonical_questions_take_priority", []string{"questions"}, map[string]any{"text": body, "questions": "Explicit question?", "question_kwd": []string{"Extracted question?"}}, "Explicit question?", 0, true},
		{"default_text_is_unchanged", nil, map[string]any{"text": body}, body, 1, true},
		{"no_questions_uses_selected_text", []string{"questions", "text"}, map[string]any{"text": body}, body, 0, false},
		{"empty_question_list_uses_selected_text", []string{"questions", "text"}, map[string]any{"text": body, "question_kwd": []string{}}, body, 0, true},
		{"invalid_question_list_uses_selected_text", []string{"questions", "text"}, map[string]any{"text": body, "question_kwd": 42}, body, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			llm := withStubChatInvoker(t, stubResponse{Content: questions})
			extractor := &ExtractorComponent{Param: schema.ExtractorParam{
				LLMID:     "test-chat",
				Questions: schema.QuestionExtractConfig{Enabled: tc.enabled, TopN: 2},
			}}
			extracted, err := extractor.Invoke(t.Context(), nil, map[string]any{"chunks": []map[string]any{tc.chunk}})
			if err != nil {
				t.Fatalf("extract: %v", err)
			}
			if llm.Calls() != tc.wantLLM {
				t.Fatalf("LLM calls = %d, want %d", llm.Calls(), tc.wantLLM)
			}
			encoder := newStubEmbedder(2)
			encoder.resultsByCall = []embeddingCallResult{{vectors: [][]float64{{3, 5}}}}
			params := map[string]any{"search_method": []string{"embedding"}}
			if tc.fields != nil {
				params["fields"] = tc.fields
			}
			tokenizer, err := NewTokenizerComponentWithResolver(params, func(context.Context, string, string) (Embedder, string, error) {
				return encoder, "", nil
			})
			if err != nil {
				t.Fatal(err)
			}
			extracted["kb_id"] = "test-kb"
			out, err := tokenizer.Invoke(t.Context(), nil, extracted)
			if err != nil {
				t.Fatalf("tokenize extracted questions: %v", err)
			}
			if want := [][]string{{tc.wantText}}; !reflect.DeepEqual(encoder.callInputs, want) {
				t.Errorf("embedding inputs = %q, want %q", encoder.callInputs, want)
			}
			chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
			if !ok || len(chunks) != 1 {
				t.Fatalf("chunks = %v, want one chunk", out["chunks"])
			}
			doc, err := schema.ChunkDocFromMap(chunks[0])
			if err != nil {
				t.Fatal(err)
			}
			if got := vecOf(t, doc, "q_2_vec"); !reflect.DeepEqual(got, []float64{3, 5}) {
				t.Errorf("vector = %v, want [3 5]", got)
			}
		})
	}
}

func TestGeneratedQuestionChangesInvalidateEmbeddingCache(t *testing.T) {
	comp, encoder := withStubEmbedder(t, 2)
	comp.param.Fields = []string{"questions"}
	encoder.resultsByCall = []embeddingCallResult{
		{vectors: [][]float64{{1, 2}}},
		{vectors: [][]float64{{3, 4}}},
	}
	store := newMemCacheStore()
	chunk := func(question string) []schema.ChunkDoc {
		doc, err := schema.ChunkDocFromMap(map[string]any{
			"id": "same-chunk", "text": "unchanged body", "question_kwd": []string{question},
		})
		if err != nil {
			t.Fatal(err)
		}
		return []schema.ChunkDoc{doc}
	}
	for i, question := range []string{"First question?", "Changed question?", "Changed question?"} {
		out, _, err := comp.embedChunks(t.Context(), "tenant", "kb", "", chunk(question), store)
		if err != nil {
			t.Fatalf("pass %d: %v", i, err)
		}
		want := []float64{3, 4}
		if i == 0 {
			want = []float64{1, 2}
		}
		if got := vecOf(t, out[0], "q_2_vec"); !reflect.DeepEqual(got, want) {
			t.Errorf("pass %d vector = %v, want %v", i, got, want)
		}
	}
	if encoder.calls.Load() != 2 {
		t.Errorf("encoder calls = %d, want two misses and one cache hit", encoder.calls.Load())
	}
	if got, want := encoder.callInputs, [][]string{{"First question?"}, {"Changed question?"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("embedding inputs = %q, want %q", got, want)
	}
}
