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

package component

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/cloudwego/eino/schema"

	"ragflow/internal/tokenizer"
)

func agentToolSchemaTokens(tools []*schema.ToolInfo) (int, error) {
	var definitions []map[string]any
	for _, info := range tools {
		if info == nil {
			continue
		}
		definition := map[string]any{"name": info.Name, "description": info.Desc}
		if info.ParamsOneOf != nil {
			parameters, err := info.ParamsOneOf.ToJSONSchema()
			if err != nil {
				return 0, err
			}
			definition["parameters"] = parameters
		}
		definitions = append(definitions, map[string]any{"type": "function", "function": definition})
	}
	encoded, err := json.Marshal(definitions)
	if err != nil {
		return 0, err
	}
	return tokenizer.NumTokensFromString(string(encoded)), nil
}

// fitAnySearchInput bounds model-facing copies; recorded tool output and sources stay intact.
func (m *roundLimitedChatModel) fitAnySearchInput(input []*schema.Message) ([]*schema.Message, error) {
	if m.contextLength <= 0 {
		return input, nil
	}
	names := make(map[string]string)
	for _, msg := range input {
		if msg != nil {
			for _, call := range msg.ToolCalls {
				names[call.ID] = call.Function.Name
			}
		}
	}
	type candidate struct{ index, tokens int }
	var candidates []candidate
	for i, msg := range input {
		if msg == nil || msg.Role != schema.Tool {
			continue
		}
		name := msg.ToolName
		if name == "" {
			name = names[msg.ToolCallID]
		}
		if name == "anysearch_search" || name == "anysearch_discover" || name == "anysearch_extract" {
			candidates = append(candidates, candidate{index: i})
		}
	}
	if len(candidates) == 0 {
		return input, nil
	}
	budget := int(float64(m.contextLength)*0.97) - m.outputTokens - m.toolSchemaTokens
	requestTokens := func(messages []*schema.Message) (int, error) {
		// Estimate text as in chat.FitMessages; image tokens depend on the
		// provider and image dimensions, not the length of their data URI.
		textOnly := make([]*schema.Message, len(messages))
		for i, msg := range messages {
			if msg == nil {
				continue
			}
			copied := *msg
			copied.UserInputMultiContent = nil
			for _, part := range msg.UserInputMultiContent {
				if part.Type == schema.ChatMessagePartTypeText {
					copied.UserInputMultiContent = append(copied.UserInputMultiContent, part)
				}
			}
			textOnly[i] = &copied
		}
		encoded, err := json.Marshal(textOnly)
		if err != nil {
			return 0, err
		}
		return tokenizer.NumTokensFromString(string(encoded)), nil
	}
	used, err := requestTokens(input)
	if err != nil {
		return nil, err
	}
	if used <= budget {
		return input, nil
	}
	// Rank the serialized observations in the same unit as the model's budget.
	for i, c := range candidates {
		encoded, _ := json.Marshal(input[c.index].Content) // a string always marshals
		candidates[i].tokens = tokenizer.NumTokensFromString(string(encoded))
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int { return cmp.Compare(b.tokens, a.tokens) })
	fitted := append([]*schema.Message(nil), input...)
	for _, c := range candidates {
		index := c.index
		copied := *fitted[index]
		copied.Content = `{"_ERROR":"AnySearch output omitted because the selected model has insufficient remaining context. Request fewer results or split the batch."}`
		fitted[index] = &copied
		remaining, err := requestTokens(fitted)
		if err != nil {
			return nil, err
		}
		if remaining <= budget {
			return fitted, nil
		}
		if remaining < used {
			used = remaining
		} else {
			fitted[index] = input[index]
		}
	}
	return nil, fmt.Errorf("agent: messages and tool definitions exceed the selected model context after omitting AnySearch output; shorten the conversation or select a larger context window")
}
