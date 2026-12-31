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
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/cloudwego/eino/schema"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	"gorm.io/gorm"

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

func mergeCitationFlags(p *AgentParam, inputs map[string]any) {
	if v, ok := boolFrom(inputs, "cite"); ok {
		p.Cite = v
	}
	if v, ok := boolFrom(inputs, "cite_first_pass"); ok {
		p.CiteFirstPass = v
	}
}

func prepareFirstPassCitations(p *AgentParam, state *runtime.CanvasState, evidence *agenttool.SearchEvidence, images []string) firstPassCitations {
	if !p.CiteFirstPass || evidence == nil || len(images) != 0 {
		return nil
	}
	seen := visibleCitationSources(*p, state)
	if len(seen) > 0 {
		p.SystemPrompt = appendPromptText(p.SystemPrompt, firstPassCitationPrompt)
	}
	return seen
}

func groundAgentAnswer(ctx context.Context, db *gorm.DB, p AgentParam, evidence *agenttool.SearchEvidence, seen firstPassCitations, msg *schema.Message) (string, string, error) {
	content := msg.Content
	if !p.Cite {
		return content, "", nil
	}
	var sources []prompts.CitationSource
	if evidence != nil {
		for _, hit := range evidence.Chunks() {
			sources = append(sources, prompts.CitationSource{ID: hit.ID, Content: hit.Content})
		}
	}
	chunks := limitCitationSources(append(sources, chunksFromState(ctx)...), citationGroundingSourceTokenBudget)
	// Only a request that actually showed the model citation instructions
	// needs draft filtering and buffered Markdown repair.
	p.CiteFirstPass = len(seen) > 0
	if !p.CiteFirstPass {
		return groundCitationDraft(ctx, db, p, content, msg.ReasoningContent, chunks)
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if len(msg.ToolCalls) == 0 && seen.supports(content, chunks) {
		return content, "applied", ctx.Err()
	}
	// Grounding can fall back to its input. Remove unverified markers,
	// but give a marker-only answer one chance to recover.
	if draft := stripDraftCitations(content); hasCitationProse(draft) {
		content = draft
	}
	answer, status, err := groundCitationDraft(ctx, db, p, content, msg.ReasoningContent, chunks)
	if err != nil {
		return "", "", err
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	if !hasCitationProse(stripDraftCitations(answer)) {
		return "", "", errors.New("component: Agent citation grounding produced no answer text")
	}
	return answer, status, nil
}

func groundCitationDraft(ctx context.Context, db *gorm.DB, p AgentParam, content, thinking string, chunks []prompts.CitationSource) (string, string, error) {
	if len(chunks) == 0 {
		return content, "no_chunks", nil
	}
	grounded, err := applyCitationGrounding(ctx, db, p, content, thinking, chunks)
	if err != nil {
		if ctx.Err() != nil || runtime.AgentMessageEventsEmitted(ctx) {
			return "", "", fmt.Errorf("component: Agent citation grounding stream: %w", err)
		}
		return content, "error: " + err.Error(), nil
	}
	if grounded != content {
		return grounded, "applied", nil
	}
	return content, "", nil
}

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

// An internal punctuation mark can be part of an abbreviation or name ("Yahoo!").
// Splitting there could turn "No Yahoo! customers ..." into a positive claim.
var citationPassageEnd = regexp.MustCompile(`。|[.!?！？]\s*$`)

// Only accept dotted initials in an opening noun phrase. In "ship to the
// U.S. eBay purchases ..." the period could end an uncited sentence even
// though the next word starts with a lowercase letter.
const openingInitialism = `(?:(?:(?:No|All|Some|Any|Each|Every|Most|Many|Few) )?(?:[A-Z]\.){2,} [a-z]+\b)?`

var citedSentence = regexp.MustCompile(`^(` + openingInitialism + `(?:[^\[\]\r\n.!?。！？]|[0-9]\.[0-9])*?) ?\[ID:([A-Za-z0-9_-]+)\]([.!?。！？])`)

func (seen firstPassCitations) supports(answer string, current []prompts.CitationSource) bool {
	// Parse before trimming: four spaces can make a quotation a code block.
	if len(seen) == 0 || !strings.Contains(answer, "[ID:") {
		return false
	}
	if _, literal := citationProse(answer); literal {
		return false
	}
	supported := seen.supportedSentences(current)
	return len(supported) > 0 && matchesCitedPassages(strings.TrimSpace(answer), supported)
}

func (seen firstPassCitations) supportedSentences(current []prompts.CitationSource) map[prompts.CitationSource]bool {
	supported := make(map[prompts.CitationSource]bool)
	for _, source := range current {
		text, ok := seen[source.ID]
		if !ok {
			continue
		}
		if text != source.Content {
			return nil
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
	return supported
}

func matchesCitedPassages(answer string, supported map[prompts.CitationSource]bool) bool {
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

// Filter only ordinary text. Goldmark omits link destinations, titles and
// reference definitions from text nodes. Leave those source bytes untouched.
// A marker can cross text nodes, a soft break or emphasis delimiters
// (for example, [ID:_draft_]). Keep those pieces in one filter pass.
func citationProse(answer string) ([]text.Segment, bool) {
	var spans []text.Segment
	var literal bool
	add := func(seg text.Segment) {
		// A block quote repeats its prefix after a soft line break.
		if last := len(spans) - 1; last >= 0 && strings.Trim(answer[spans[last].Stop:seg.Start], "*_> \t\r\n") == "" {
			spans[last].Stop = seg.Stop
			return
		}
		spans = append(spans, seg)
	}
	doc := draftMarkdown.Parse(text.NewReader([]byte(answer)))
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch node := n.(type) {
		case *ast.CodeBlock, *ast.FencedCodeBlock, *ast.CodeSpan, *ast.Link, *ast.Image, *ast.AutoLink:
			literal = true
			return ast.WalkSkipChildren, nil
		case *ast.Text:
			add(node.Segment)
		case *ast.HTMLBlock:
			// Goldmark puts the prose following a standalone <br> in
			// this block too, with no child Text nodes.
			lines := node.Lines()
			for i := 0; i < lines.Len(); i++ {
				add(lines.At(i))
			}
			if node.HasClosure() {
				add(node.ClosureLine)
			}
		}
		return ast.WalkContinue, nil
	})
	return spans, literal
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
	spans, _ := citationProse(answer)
	for _, span := range spans {
		result.WriteString(answer[start:span.Start])
		result.WriteString(filter(answer[span.Start:span.Stop]))
		start = span.Stop
	}
	result.WriteString(answer[start:])
	return result.String()
}
