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

package service

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/tokenizer"
)

const (
	knowledgePrefix    = "\n------\n"
	knowledgeSeparator = "\n\n------\n\n"
)

// Both the context window and the configured cap cover all insertions.
func knowledgeInsertions(template string) int {
	return max(strings.Count(template, "{knowledge}"), 1)
}

type knowledgeCompression struct {
	perInsertion int
	visible      citationScope
}

func newKnowledgeCompression(tokens int, template string) *knowledgeCompression {
	if tokens <= 0 {
		return nil
	}
	// A positive total can leave zero tokens per slot. Keep compression on.
	return &knowledgeCompression{perInsertion: tokens / knowledgeInsertions(template)}
}

// Fitting can trim the system message after compression. Match complete
// blocks in retrieval order, preserving gaps in the original pool. A full
// copy in an earlier template slot is enough to keep a citation visible.
func (scope citationScope) restrictToPrompt(prompt string, blocks []string) {
	for index, kept := range scope {
		if !kept {
			continue
		}
		if len(blocks) == 0 {
			clear(scope[index:])
			return
		}
		_, rest, found := strings.Cut(prompt, blocks[0])
		if !found {
			clear(scope[index:])
			return
		}
		prompt = rest
		blocks = blocks[1:]
	}
}

type knowledgePassage struct {
	index        int
	header, text string
	tokens       []int
	allowance    int
}

// compressKnowledge changes only the text presented to the model. Headers
// already carry the positions in the original reference pool, including gaps.
func compressKnowledge(passages []knowledgePassage, question string, limit int, visible citationScope) []string {
	if len(passages) == 0 || limit <= 0 {
		return nil
	}

	// BPE can merge tokens across a separator. Check for an exact fit
	// before charging each passage separately or dropping any source.
	blocks := make([]string, len(passages))
	for i, p := range passages {
		blocks[i] = p.header + p.text
	}
	if knowledgeTokens(blocks) <= limit {
		for _, p := range passages {
			visible[p.index] = true
		}
		return blocks
	}
	clear(blocks)

	// Reserve headers and a useful minimum excerpt in retrieval order.
	// A large title or metadata field must never leave a dangling header.
	const minExcerpt = 24
	remaining := limit
	var kept []*knowledgePassage
	for i := range passages {
		if remaining == 0 {
			break
		}
		p := &passages[i]
		prefix := knowledgeSeparator
		if len(kept) == 0 {
			prefix = knowledgePrefix
		}
		headerCost := tokenizer.NumTokensFromString(prefix + p.header)
		if headerCost >= remaining {
			continue
		}
		tokens, ok := tokenizer.EncodeCL100KTokens(p.text)
		if !ok {
			return nil
		}
		p.allowance = min(minExcerpt, len(tokens))
		if len(kept) == 0 {
			p.allowance = min(p.allowance, remaining-headerCost)
		}
		if p.allowance == 0 || headerCost+p.allowance > remaining {
			continue
		}
		p.tokens = tokens
		remaining -= headerCost + p.allowance
		kept = append(kept, p)
	}

	// Share the rest evenly. Settle short passages first so their unused
	// share goes to longer passages, without reordering the prompt.
	bySize := slices.Clone(kept)
	slices.SortStableFunc(bySize, func(a, b *knowledgePassage) int { return len(a.tokens) - len(b.tokens) })
	for i, p := range bySize {
		extra := min(len(p.tokens)-p.allowance, remaining/(len(bySize)-i))
		p.allowance += extra
		remaining -= extra
	}

	terms := knowledgeTerms(question)
	blocks = blocks[:0]
	for _, p := range kept {
		text := p.text
		if p.allowance < len(p.tokens) {
			text = knowledgeExcerpt(p.tokens, terms, p.allowance)
		}
		if strings.TrimSpace(text) != "" {
			kept[len(blocks)] = p
			blocks = append(blocks, p.header+text)
		}
	}
	// BPE costs are not additive across a cut or a separator. Check what
	// will actually be inserted, including the first block's prefix.
	for len(blocks) > 0 && knowledgeTokens(blocks) > limit {
		blocks = blocks[:len(blocks)-1]
	}
	// Mark only blocks that survived both excerpting and the final BPE check.
	for _, p := range kept[:len(blocks)] {
		visible[p.index] = true
	}
	return blocks
}

func knowledgeTokens(blocks []string) int {
	return tokenizer.NumTokensFromString(knowledgePrefix + strings.Join(blocks, knowledgeSeparator))
}

// Keep identifiers such as rerank_candidates_count intact. For unsegmented
// Han text, overlapping character pairs let a question match part of a line.
func knowledgeTerms(text string) map[string]bool {
	terms := make(map[string]bool)
	addWord := func(word string) {
		// Match simple plurals ("defaults" and "default") without
		// splitting or stemming field names such as "dataset_ids".
		if len(word) > 4 && !strings.Contains(word, "_") && !strings.HasSuffix(word, "ss") {
			word = strings.TrimSuffix(word, "s")
		}
		terms[word] = true
	}
	text = strings.ToLower(text)
	wordStart, prevHan := -1, -1
	for i, r := range text {
		han := unicode.Is(unicode.Han, r)
		if !han && (unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_') {
			if wordStart < 0 {
				wordStart = i
			}
			prevHan = -1
			continue
		}
		if wordStart >= 0 {
			addWord(text[wordStart:i])
			wordStart = -1
		}
		if han {
			if prevHan >= 0 {
				terms[text[prevHan:i+utf8.RuneLen(r)]] = true
			}
			prevHan = i
		} else {
			prevHan = -1
		}
	}
	if wordStart >= 0 {
		addWord(text[wordStart:])
	}
	return terms
}

// Score overlapping windows by distinct query terms, giving more weight
// to long, specific terms. Leave room around the winning window for context.
// Ties (including no matches) keep the earliest excerpt.
func knowledgeExcerpt(tokens []int, terms map[string]bool, limit int) string {
	width := max(1, limit/2)
	best, start := 0, 0
	for i := 0; i < len(tokens); i += max(1, width/2) {
		text := tokenizer.DecodeCL100KTokens(tokens[i:min(i+width, len(tokens))])
		score := 0
		for word := range knowledgeTerms(text) {
			if terms[word] {
				score += utf8.RuneCountInString(word)
			}
		}
		if score > best {
			best = score
			start = min(max(0, i-(limit-width)/2), len(tokens)-limit)
		}
	}
	// A token boundary can bisect a multi-byte rune at either end.
	return strings.ToValidUTF8(tokenizer.DecodeCL100KTokens(tokens[start:start+limit]), "")
}
