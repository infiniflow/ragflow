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
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/cloudwego/eino/schema"

	"ragflow/internal/agent/chat"
	"ragflow/internal/entity/models"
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

var errAgentContextBudgetExceeded = errors.New("agent: selected model context exceeded")

// fitModelInput changes only the model-facing copy. Recorded evidence remains intact.
func (m *roundLimitedChatModel) fitModelInput(input []*schema.Message) ([]*schema.Message, error) {
	if m.contextLength <= 0 {
		return input, nil
	}
	budget := chat.ContextFitBudget(m.contextLength) - m.outputTokens - m.toolSchemaTokens
	if budget <= 0 {
		return nil, fmt.Errorf("%w by tool definitions and reserved output tokens", errAgentContextBudgetExceeded)
	}
	total := m.modelInputTokens(input)
	if total <= budget {
		return input, nil
	}

	fitted, fits := m.trimAgentHistory(input, budget)
	if fits {
		return fitted, nil
	}
	if len(fitted) != len(input) {
		total = m.modelInputTokens(fitted)
	}
	// Reduce the largest results first. If several are oversized, earlier
	// ones may be omitted entirely so later results can retain a preview.
	for _, r := range sortedToolOutputs(fitted) {
		anySearch := strings.HasPrefix(r.name, "anysearch_")
		omission := `{"_ERROR":"AnySearch output omitted because the selected model has insufficient remaining context. Request fewer results or split the batch."}`
		if !anySearch {
			subject := "Tool output"
			if r.name != "" {
				subject += " from " + r.name
			}
			encoded, _ := json.Marshal(map[string]string{"_ERROR": subject + " omitted because the selected model has insufficient remaining context. Narrow the query or split the request."})
			omission = string(encoded)
		}
		original := fitted[r.index]
		copied := *original
		copied.UserInputMultiContent = nil
		for _, part := range fitted[r.index].UserInputMultiContent {
			if part.Type != schema.ChatMessagePartTypeText {
				copied.UserInputMultiContent = append(copied.UserInputMultiContent, part)
			}
		}
		// The driver uses multipart blocks in preference to Content.
		copied.Content = ""
		if len(copied.UserInputMultiContent) > 0 {
			copied.UserInputMultiContent = append(copied.UserInputMultiContent, schema.MessageInputPart{Type: schema.ChatMessagePartTypeText})
		}
		setToolOutput(&copied, omission)
		// Keep small results when the omission notice would cost more.
		before := m.modelInputTokens([]*schema.Message{original})
		after := m.modelInputTokens([]*schema.Message{&copied})
		if before <= after {
			continue
		}
		fitted[r.index] = &copied
		// Only this result changed. Use its delta to skip full request scans
		// until a fit is possible, then verify across JSON token boundaries.
		total -= before - after
		if total > budget {
			continue
		}
		resultBudget := budget - total + after
		if !anySearch && m.fitToolPreview(r, &copied, resultBudget) && m.modelInputTokens(fitted) <= budget {
			return fitted, nil
		}
		setToolOutput(&copied, omission)
		total = m.modelInputTokens(fitted)
		if total <= budget {
			return fitted, nil
		}
	}
	// Deltas can overestimate the final size at token boundaries.
	if m.modelInputTokens(fitted) <= budget {
		return fitted, nil
	}
	return nil, fmt.Errorf("%w after trimming history and omitting tool outputs; shorten the conversation or select a larger context window", errAgentContextBudgetExceeded)
}

func (m *roundLimitedChatModel) trimAgentHistory(input []*schema.Message, budget int) ([]*schema.Message, bool) {
	// A user message starts a turn. Keep the system prefix and never split
	// an assistant's calls from their results or drop the last user turn.
	start := 0
	for start < len(input) && input[start] != nil && input[start].Role == schema.System {
		start++
	}
	var turns []int
	for i := start; i < len(input); i++ {
		if msg := input[i]; msg != nil && msg.Role == schema.User {
			turns = append(turns, i)
		}
	}
	if len(turns) > 0 && turns[0] == start {
		turns = turns[1:]
	}
	if len(turns) == 0 {
		return append([]*schema.Message(nil), input...), false
	}
	suffix := func(i int) []*schema.Message {
		return append(input[:start:start], input[turns[i]:]...)
	}
	cut := sort.Search(len(turns), func(i int) bool { return m.modelInputTokens(suffix(i)) <= budget })
	return suffix(min(cut, len(turns)-1)), cut < len(turns)
}

type toolOutput struct {
	index      int
	name, text string
}

func sortedToolOutputs(fitted []*schema.Message) []toolOutput {
	names := make(map[string]string)
	var results []toolOutput
	for i, msg := range fitted {
		if msg == nil {
			continue
		}
		for _, call := range msg.ToolCalls {
			names[call.ID] = call.Function.Name
		}
		if msg.Role != schema.Tool {
			continue
		}
		name := msg.ToolName
		if name == "" {
			name = names[msg.ToolCallID]
		}
		var parts []string
		if msg.Content != "" {
			parts = append(parts, msg.Content)
		}
		for _, part := range msg.UserInputMultiContent {
			if part.Type == schema.ChatMessagePartTypeText {
				parts = append(parts, part.Text)
			}
		}
		results = append(results, toolOutput{i, name, strings.Join(parts, "\n")})
	}
	sort.SliceStable(results, func(i, j int) bool { return len(results[i].text) > len(results[j].text) })
	return results
}

// setToolOutput writes to a private copy whose last multipart block is text.
func setToolOutput(msg *schema.Message, text string) {
	if parts := msg.UserInputMultiContent; len(parts) > 0 {
		parts[len(parts)-1].Text = text
	} else {
		msg.Content = text
	}
}

func (m *roundLimitedChatModel) fitToolPreview(r toolOutput, msg *schema.Message, budget int) bool {
	single := []*schema.Message{msg}
	setToolOutput(msg, "")
	space := budget - m.modelInputTokens(single)
	if space <= 0 {
		return false
	}
	name := r.name
	if name == "" {
		name = "unknown"
	}
	preview := tokenizer.TrimContentToTokenLimit(r.text, space)
	best := searchToolPreview(preview, func(prefix string) string {
		encoded, _ := json.Marshal(map[string]any{
			"_truncated": true, "tool": name,
			"note":    "Tool output truncated to fit model context window.",
			"preview": prefix,
		})
		text := string(encoded)
		setToolOutput(msg, text)
		if m.modelInputTokens(single) > budget {
			return ""
		}
		return text
	})
	if best == "" {
		return false
	}
	setToolOutput(msg, best)
	return true
}

// Search on rune boundaries and check the serialized request, including JSON escaping.
func searchToolPreview(text string, encodeIfFits func(string) string) string {
	const minPreviewRunes = 256
	runes := []rune(text)
	var best string
	for lo, hi := minPreviewRunes, len(runes); lo <= hi; {
		mid := lo + (hi-lo)/2
		if encoded := encodeIfFits(string(runes[:mid])); encoded != "" {
			best = encoded
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best
}

// Media cost depends on the provider, not the length of a base64 data URI.
func (m *roundLimitedChatModel) modelInputTokens(messages []*schema.Message) int {
	inner, ok := m.ToolCallingChatModel.(*models.EinoChatModel)
	replay := ok && inner.ReplaysAssistantReasoning()
	textOnly := append([]*schema.Message(nil), messages...)
	for i, msg := range messages {
		if msg == nil || (len(msg.UserInputMultiContent) == 0 && msg.ReasoningContent == "") {
			continue
		}
		copied := *msg
		if !replay || msg.Role != schema.Assistant {
			copied.ReasoningContent = ""
		}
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
		return math.MaxInt
	}
	return tokenizer.NumTokensFromString(string(encoded))
}
