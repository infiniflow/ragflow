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
	"regexp"
	"strings"
	"unicode"

	"ragflow/internal/agent/component/prompts"
	"ragflow/internal/agent/runtime"
	agenttool "ragflow/internal/agent/tool"
)

const firstPassCitationPrompt = "If the retrieved passages directly answer the question in the requested language and format, " +
	"quote complete sentences verbatim. Insert one [ID:...] from the corresponding passage just before each sentence's final punctuation. " +
	"Otherwise answer normally without citation markers."

// firstPassCitations binds an ID to the exact text visible before this call.
// Other canvas branches may add or replace sources while the model is running.
type firstPassCitations map[string]string

func visibleCitationSources(p AgentParam, state *runtime.CanvasState) firstPassCitations {
	if len(p.Tools) > 0 || len(p.SubAgents) > 0 || len(p.OutputStructure) > 0 {
		return nil
	}
	if selections, ok := p.MCP.([]any); p.MCP != nil && (!ok || len(selections) > 0) {
		return nil
	}

	system, user := p.SystemPrompt+"\n", p.UserPrompt+"\n"
	visible := make(firstPassCitations)
	for _, chunk := range state.GetRetrievalChunks() {
		id, _ := chunk["id"].(string)
		content, _ := chunk["content"].(string)
		name, _ := chunk["document_name"].(string)
		if id == "" || strings.TrimSpace(content) == "" || len(id)+len("[ID:]") > citationMarkerMaxLength {
			continue
		}
		if original, ok := chunk["chunk_id"].(string); ok && original != id {
			continue
		}
		marker := "[ID:" + id + "]"
		count := strings.Count(system, marker) + strings.Count(user, marker)
		if count == 0 {
			continue
		}
		// Each appearance of this ID must introduce its own full block.
		// A bare ID elsewhere in the prompt cannot bind an unrelated passage.
		block := agenttool.RenderRetrievalChunks([]agenttool.RetrievalChunk{{ID: id, Content: content, DocumentName: name}})
		if count == strings.Count(system, block)+strings.Count(user, block) {
			visible[id] = content
		}
	}
	return visible
}

// An internal period can end an abbreviation ("No U.S. residents ...").
// Require the whole passage across such periods, including its qualifiers.
var citationPassageEnd = regexp.MustCompile(`[。！？]|[!?](?:\s|$)|\.\s*$`)
var citedSentence = regexp.MustCompile(`^((?:[^\[\]\r\n.!?。！？]|[0-9]\.[0-9])+?) ?\[ID:([A-Za-z0-9_-]+)\]([.!?。！？])`)

func (seen firstPassCitations) supports(answer string, current []prompts.CitationSource) bool {
	if len(seen) == 0 {
		return false
	}
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return false
	}
	supported := make(map[prompts.CitationSource]bool)
	for _, source := range current {
		text, ok := seen[source.ID]
		if !ok {
			continue
		}
		if text != source.Content {
			return false
		}
		start := 0
		for _, end := range citationPassageEnd.FindAllStringIndex(text, -1) {
			sentence := strings.TrimSpace(text[start:end[1]])
			if hasCitationProse(sentence) {
				supported[prompts.CitationSource{ID: source.ID, Content: sentence}] = true
			}
			start = end[1]
		}
	}

	var passage strings.Builder
	var id string
	for answer != "" {
		match := citedSentence.FindStringSubmatch(answer)
		if match == nil || (id != "" && id != match[2]) {
			return false
		}
		id = match[2]
		passage.WriteString(match[1])
		passage.WriteString(match[3])
		rest := answer[len(match[0]):]
		answer = strings.TrimLeftFunc(rest, unicode.IsSpace)
		// A marker inside a decimal or abbreviation is not a sentence boundary.
		if match[3] == "." && answer != "" && len(rest) == len(answer) {
			return false
		}
		if supported[prompts.CitationSource{ID: id, Content: passage.String()}] {
			passage.Reset()
			id = ""
		} else if match[3] == "." {
			// A quotation may continue only with the same source and spacing.
			passage.WriteString(rest[:len(rest)-len(answer)])
		} else {
			return false
		}
	}
	return id == ""
}

func hasCitationProse(text string) bool {
	return strings.ContainsFunc(text, unicode.IsLetter) || strings.ContainsFunc(text, unicode.IsNumber)
}

// Match code spans, fences and Markdown links as a whole so marker-shaped
// literals inside them survive a failed grounding attempt.
var draftCitation = regexp.MustCompile("(?s)```.*?(?:```|$)|~~~.*?(?:~~~|$)|`[^`\n]*`|" +
	`\[[^\]\n]*\]\([^\n)]*\)|\\?` + citationGroundingMarkerCaptureRe.String())

func stripDraftCitations(answer string) string {
	return draftCitation.ReplaceAllStringFunc(answer, func(s string) string {
		marker := strings.TrimPrefix(s, "\\")
		if strings.HasPrefix(marker, "[ID:") && strings.HasSuffix(marker, "]") && len(marker) <= citationMarkerMaxLength {
			return ""
		}
		return s
	})
}
