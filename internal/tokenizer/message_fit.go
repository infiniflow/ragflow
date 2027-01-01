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

package tokenizer

import (
	"slices"
)

// Message is the minimal representation the fitter needs. Both the agent's
// schema.Message and ingestion's eschema.Message convert to this.
type Message struct {
	// Role is "system", "user", "assistant", etc. Only "system" receives
	// special treatment during fitting.
	Role string
	// Content is the text content that may be truncated.
	Content string
}

// Fit trims msgs so the kept messages fit within budget. budget is the
// caller-chosen token ceiling for the whole conversation — the agent LLM and
// ingestion Extractor both pass the chat model's context window
// (content_length), not the generation cap (max_output).
//
// It returns the kept messages in original order (trimmed when necessary),
// their original indices into msgs, and the kept messages' total token count.
// msgs itself is never modified, and dropped entries are simply absent from
// kept/keptIdx — no empty-content sentinel is used. A message that is kept but
// trimmed to empty (e.g. the system share collapses to 0 when the last message
// alone fills the budget) is still reported as kept.
//
// Strategy (an exact budget match counts as fitting, and the system share is
// spread across every retained system message):
//  1. If everything fits, return as-is.
//  2. Keep all system messages + the last non-system message, drop the
//     rest; if that fits, return.
//  3. If still over, trim proportionally:
//     - System dominates (>80% of tokens) → preserve the last message,
//     give the remaining budget to the system messages.
//     - Otherwise → preserve the system messages, give the remaining
//     budget to the last.
//     - Single message → trim to budget directly.
//
// budget <= 0 defaults to 8192.
func Fit(msgs []Message, budget int) (kept []Message, keptIdx []int, count int) {
	if budget <= 0 {
		budget = 8192
	}
	if len(msgs) == 0 {
		return nil, nil, 0
	}

	// Step 1: everything fits (an exact budget match counts as fitting).
	if total := countTokens(msgs); total <= budget {
		kept = slices.Clone(msgs)
		keptIdx = make([]int, len(msgs))
		for i := range keptIdx {
			keptIdx[i] = i
		}
		return kept, keptIdx, total
	}

	// Step 2: keep all system messages and the last non-system message.
	// Budget the system messages together, but remember how many came
	// before the last turn so we can put it back in its original position.
	sys := make([]Message, 0, len(msgs))
	keptIdx = make([]int, 0, len(msgs))
	lastNonSystem, insertAt := -1, 0
	for i := range msgs {
		if msgs[i].Role == "system" {
			sys = append(sys, msgs[i])
			keptIdx = append(keptIdx, i)
		} else {
			lastNonSystem, insertAt = i, len(sys)
		}
	}

	sysCounts := make([]int, len(sys))
	systemTokens := 0
	for i := range sys {
		sysCounts[i] = NumTokensFromString(sys[i].Content)
		systemTokens += sysCounts[i]
	}
	if lastNonSystem < 0 {
		trimSystems(sys, budget, sysCounts)
		return sys, keptIdx, countTokens(sys)
	}

	last := msgs[lastNonSystem]
	lastTokens := NumTokensFromString(last.Content)
	total := systemTokens + lastTokens
	if total > budget {
		// Step 3: trim proportionally. Preserve the last turn first when
		// system messages account for more than 80% of the tokens.
		systemBudget := min(systemTokens, budget)
		if float64(systemTokens)/float64(total) > 0.8 {
			systemBudget = max(0, budget-lastTokens)
		}
		trimSystems(sys, systemBudget, sysCounts)
		last.Content = TrimContentToTokenLimit(last.Content, budget-systemBudget)
		total = countTokens(sys) + NumTokensFromString(last.Content)
	}
	kept = slices.Insert(sys, insertAt, last)
	keptIdx = slices.Insert(keptIdx, insertAt, lastNonSystem)
	return kept, keptIdx, total
}

// trimSystems trims each system message so their combined token count fits
// within budget. The budget is allocated in proportion to each message's
// original token count, with the last message taking any remainder so the
// total never exceeds budget. counts, when provided, holds the precomputed
// token count of each message (Fit already computed them); nil re-computes.
func trimSystems(sys []Message, budget int, counts []int) {
	if len(sys) == 0 {
		return
	}
	if budget <= 0 {
		for i := range sys {
			sys[i].Content = ""
		}
		return
	}
	useCounts := counts != nil && len(counts) == len(sys)
	total := 0
	if useCounts {
		total = sumInts(counts)
	} else {
		for i := range sys {
			total += NumTokensFromString(sys[i].Content)
		}
	}
	if total <= 0 {
		return
	}
	remaining := budget
	for i := range sys {
		limit := remaining
		if i < len(sys)-1 {
			// Only read the cached count when it is actually valid; otherwise
			// recompute from the original content. Indexing counts[i] before
			// this guard would panic on a nil/short counts slice even though
			// the fallback exists.
			var tokens int
			if useCounts {
				tokens = counts[i]
			} else {
				tokens = NumTokensFromString(sys[i].Content)
			}
			limit = int(float64(budget) * float64(tokens) / float64(total))
			if limit > remaining {
				limit = remaining
			}
		}
		sys[i].Content = TrimContentToTokenLimit(sys[i].Content, limit)
		remaining -= NumTokensFromString(sys[i].Content)
	}
}

func sumInts(xs []int) int {
	s := 0
	for _, x := range xs {
		s += x
	}
	return s
}

func countTokens(msgs []Message) int {
	total := 0
	for i := range msgs {
		total += NumTokensFromString(msgs[i].Content)
	}
	return total
}
