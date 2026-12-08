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
	"context"
	"encoding/json"
	"testing"
)

func TestExtractThinkContent(t *testing.T) {
	tests := []struct {
		name          string
		content       string
		wantReasoning *string
		wantAnswer    string
	}{
		{
			name:          "no tags",
			content:       "Billing",
			wantReasoning: nil,
			wantAnswer:    "Billing",
		},
		{
			name:          "full block",
			content:       "<think>\nthe user asks about an invoice\n</think>\n\nBilling",
			wantReasoning: new("the user asks about an invoice\n"),
			wantAnswer:    "Billing",
		},
		{
			// DeepSeek-R1 and QwQ chat templates end the generation prompt
			// with "<think>\n", so the completion starts inside the block and
			// only the closing tag comes back.
			name:          "opening tag prefilled by the chat template",
			content:       "The user asks about an invoice.\n</think>\n\nBilling",
			wantReasoning: new("The user asks about an invoice.\n"),
			wantAnswer:    "Billing",
		},
		{
			name:          "closing tag before a later opening tag",
			content:       "reasoning\n</think>\n\nanswer mentions <think> literally",
			wantReasoning: new("reasoning\n"),
			wantAnswer:    "answer mentions <think> literally",
		},
		{
			name:          "unclosed block is left alone",
			content:       "<think>still thinking",
			wantReasoning: nil,
			wantAnswer:    "<think>still thinking",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := tt.content
			reasoning, answer := extractThinkContent(&content)
			if (reasoning == nil) != (tt.wantReasoning == nil) {
				t.Fatalf("reasoning = %v, want %v", thinkText(reasoning), thinkText(tt.wantReasoning))
			}
			if reasoning != nil && *reasoning != *tt.wantReasoning {
				t.Fatalf("reasoning = %q, want %q", *reasoning, *tt.wantReasoning)
			}
			if answer == nil || *answer != tt.wantAnswer {
				t.Fatalf("answer = %v, want %q", thinkText(answer), tt.wantAnswer)
			}
		})
	}
}

// TestHandleNonStreamingResponsePrefilledThinkTag checks the shared
// OpenAI-compatible handler end to end: a reasoning model whose template
// prefilled "<think>" must not hand its chain of thought back as the answer.
func TestHandleNonStreamingResponsePrefilledThinkTag(t *testing.T) {
	body, err := json.Marshal(map[string]any{
		"choices": []any{map[string]any{
			"message": map[string]any{
				"role":    "assistant",
				"content": "The user asks about an invoice, so this is billing.\n</think>\n\nBilling",
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := HandleNonStreamingResponse(context.Background(), body, nil, nil, OpenAIParserConfig)
	if err != nil {
		t.Fatalf("HandleNonStreamingResponse: %v", err)
	}
	if got := thinkText(resp.Answer); got != "Billing" {
		t.Fatalf("Answer = %q, want %q", got, "Billing")
	}
	if got := thinkText(resp.ReasonContent); got != "The user asks about an invoice, so this is billing.\n" {
		t.Fatalf("ReasonContent = %q", got)
	}
}

func thinkText(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}
