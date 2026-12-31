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

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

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

// Only accept dotted initials in an opening noun phrase. In "ship to the
// U.S. eBay purchases ..." the period could end an uncited sentence even
// though the next word starts with a lowercase letter.
const openingInitialism = `(?:(?:(?:No|All|Some|Any|Each|Every|Most|Many|Few) )?(?:[A-Z]\.){2,} [a-z]+\b)?`

var citedSentence = regexp.MustCompile(`^(` + openingInitialism + `(?:[^\[\]\r\n.!?。！？]|[0-9]\.[0-9])*?) ?\[ID:([A-Za-z0-9_-]+)\]([.!?。！？])`)

func (seen firstPassCitations) supports(answer string, current []prompts.CitationSource) bool {
	// Parse before trimming: four spaces can make a quotation a code block.
	if len(seen) == 0 || !strings.Contains(answer, "[ID:") || len(citationLiterals(answer)) != 0 {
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
		if match == nil || strings.TrimSpace(match[1]) == "" || (id != "" && id != match[2]) {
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

var draftCitation = regexp.MustCompile(`\\?` + citationGroundingMarkerCaptureRe.String())
var draftMarkdown = goldmark.DefaultParser()

// Use source offsets rather than rendering Markdown again. Link labels are
// literals only when the parser recognized a link, not for "(see policy)".
func citationLiterals(answer string) []text.Segment {
	var spans []text.Segment
	doc := draftMarkdown.Parse(text.NewReader([]byte(answer)))
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			if lines := n.Lines(); lines.Len() > 0 {
				spans = append(spans, text.NewSegment(lines.At(0).Start, lines.At(lines.Len()-1).Stop))
			}
		case *ast.Text:
			switch node.Parent().(type) {
			case *ast.CodeSpan, *ast.Link, *ast.Image:
				spans = append(spans, node.Segment)
			}
		}
		return ast.WalkContinue, nil
	})
	return spans
}

func stripDraftCitations(answer string) string {
	return filterMarkdownCitations(answer, nil)
}

// A nil allowlist removes all prose citations before the repair call.
func filterMarkdownCitations(answer string, allowed map[string]struct{}) string {
	if !strings.Contains(answer, "[ID:") {
		return answer
	}
	filter := func(prose string) string {
		return draftCitation.ReplaceAllStringFunc(prose, func(s string) string {
			marker := strings.TrimPrefix(s, "\\")
			if len(marker) > citationMarkerMaxLength {
				return s
			}
			return filterCitationMarkersWithSet(marker, allowed)
		})
	}

	var result strings.Builder
	start := 0
	for _, span := range citationLiterals(answer) {
		result.WriteString(filter(answer[start:span.Start]))
		result.WriteString(answer[span.Start:span.Stop])
		start = span.Stop
	}
	result.WriteString(filter(answer[start:]))
	return result.String()
}
