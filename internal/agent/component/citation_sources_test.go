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
	"fmt"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/agent/component/prompts"
	"ragflow/internal/agent/runtime"
	"ragflow/internal/tokenizer"
)

func TestLimitCitationSources_StopsAtBudget(t *testing.T) {
	sources := []prompts.CitationSource{
		{ID: "a", Content: strings.Repeat("alpha ", 20)},
		{ID: "b", Content: strings.Repeat("beta ", 20)},
		{ID: "c", Content: strings.Repeat("gamma ", 20)},
	}
	first := tokenizer.NumTokensFromString(sources[0].ID) + tokenizer.NumTokensFromString(sources[0].Content)
	second := tokenizer.NumTokensFromString(sources[1].ID) + tokenizer.NumTokensFromString(sources[1].Content)

	kept := limitCitationSources(sources, first+second-1)
	if len(kept) != 1 || kept[0].ID != "a" {
		t.Fatalf("kept = %#v, want only the first source", kept)
	}
	if all := limitCitationSources(sources, first+second+1); len(all) != 2 {
		t.Fatalf("kept = %d, want 2", len(all))
	}
}

func TestLimitCitationSources_OverlappingSearchAndRetrieval(t *testing.T) {
	a := prompts.CitationSource{ID: "a", Content: "alpha"}
	b := prompts.CitationSource{ID: "b", Content: "beta"}
	budget := tokenizer.NumTokensFromString(a.ID) + tokenizer.NumTokensFromString(a.Content) +
		tokenizer.NumTokensFromString(b.ID) + tokenizer.NumTokensFromString(b.Content)

	// Search found a, and the canvas already holds a and b.
	kept := limitCitationSources([]prompts.CitationSource{a, a, b}, budget)
	if !slices.Equal(kept, []prompts.CitationSource{a, b}) {
		t.Fatalf("kept = %v, want a and b once each", kept)
	}
	_, ids := prompts.CitationPlusPrompt(kept, "")
	if got := filterCitationMarkers("answer [ID:b][ID:unknown]", ids); got != "answer [ID:b]" {
		t.Fatalf("filtered answer = %q", got)
	}
}

func TestLimitCitationSources_PreservesDistinctPassages(t *testing.T) {
	sources := []prompts.CitationSource{
		{ID: "a", Content: "Shuttle schedule"},
		{ID: "a", Content: "Shuttle fares"},
		{ID: "b", Content: "Shuttle schedule"},
		{ID: " a ", Content: "Shuttle schedule"},
	}
	if got := limitCitationSources(sources, 100); !slices.Equal(got, sources[:3]) {
		t.Fatalf("kept = %v, want the first three distinct passages in order", got)
	}
}

func TestLimitCitationSources_KeepsFirstOversizedSource(t *testing.T) {
	sources := []prompts.CitationSource{{ID: "a", Content: strings.Repeat("x", 50000)}}
	if kept := limitCitationSources(sources, 1); len(kept) != 1 {
		t.Fatalf("kept = %d, want the first oversized source", len(kept))
	}
}

func TestLimitCitationSources_SkipsEmpty(t *testing.T) {
	sources := []prompts.CitationSource{
		{ID: "", Content: "no id"},
		{ID: "empty-content", Content: "   "},
		{ID: "ok", Content: "body"},
	}
	kept := limitCitationSources(sources, 30000)
	if len(kept) != 1 || kept[0].ID != "ok" {
		t.Fatalf("kept = %#v, want only the valid source", kept)
	}
}

func TestFilterCitationMarkers(t *testing.T) {
	cases := []struct {
		name    string
		content string
		allowed []string
		want    string
	}{
		{"keeps allowed", "answer [ID:good] more", []string{"good"}, "answer [ID:good] more"},
		{"drops unknown", "a [ID:good] b [ID:bad] c", []string{"good"}, "a [ID:good] b  c"},
		{"normalizes whitespace", "[ID: good ]", []string{"good"}, "[ID:good]"},
		{"drops empty id", "[ID:]", []string{"good"}, ""},
		{"drops all when no sources", "[ID:good]", nil, ""},
		{"leaves plain brackets", "see [note]", []string{"good"}, "see [note]"},
		{"leaves an unclosed marker before a markdown link", "answer [ID:oops more [link] end", []string{"good"}, "answer [ID:oops more [link] end"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := filterCitationMarkers(tc.content, tc.allowed); got != tc.want {
				t.Fatalf("filterCitationMarkers(%q) = %q, want %q", tc.content, got, tc.want)
			}
		})
	}
}

func TestCitationMarkerStreamFilter_SplitMarkers(t *testing.T) {
	filter := newCitationMarkerStreamFilter([]string{"abc123"})
	var out strings.Builder
	for _, delta := range []string{"answer [ID:a", "bc", "123] done"} {
		out.WriteString(filter.Push(delta))
	}
	out.WriteString(filter.Flush())
	if got, want := out.String(), "answer [ID:abc123] done"; got != want {
		t.Fatalf("streamed = %q, want %q", got, want)
	}
}

func TestCitationMarkerStreamFilter_DropsSplitInvalidMarker(t *testing.T) {
	filter := newCitationMarkerStreamFilter([]string{"good"})
	var out strings.Builder
	for _, delta := range []string{"keep [ID:ba", "d] text"} {
		out.WriteString(filter.Push(delta))
	}
	out.WriteString(filter.Flush())
	if got, want := out.String(), "keep  text"; got != want {
		t.Fatalf("streamed = %q, want %q", got, want)
	}
}

func TestCitationMarkerStreamFilter_FlushRules(t *testing.T) {
	filter := newCitationMarkerStreamFilter([]string{"good"})
	if got := filter.Push("see ["); got != "see " {
		t.Fatalf("Push held the partial bracket, got %q", got)
	}
	if got := filter.Flush(); got != "[" {
		t.Fatalf("Flush = %q, want the literal bracket", got)
	}

	unclosed := newCitationMarkerStreamFilter([]string{"good"})
	if got := unclosed.Push("answer [ID:good"); got != "answer " {
		t.Fatalf("Push held the unclosed marker, got %q", got)
	}
	if got := unclosed.Flush(); got != "[ID:good" {
		t.Fatalf("Flush = %q, want the unclosed marker left literal", got)
	}
}

func TestCitationMarkerStreamFilter_KeepsTextAfterUnclosedMarker(t *testing.T) {
	filter := newCitationMarkerStreamFilter([]string{"good"})
	var out strings.Builder
	for _, delta := range []string{"answer ", "[ID:good", " more text"} {
		out.WriteString(filter.Push(delta))
	}
	out.WriteString(filter.Flush())

	content := "answer [ID:good more text"
	want := filterCitationMarkers(content, []string{"good"})
	if got := out.String(); got != want {
		t.Fatalf("streamed = %q, want %q", got, want)
	}
	if !strings.Contains(out.String(), "more text") {
		t.Fatalf("streamed = %q, want the text after the unclosed marker", out.String())
	}
}

func TestCitationMarkerStreamFilter_BoundsLongCandidate(t *testing.T) {
	filter := newCitationMarkerStreamFilter([]string{"good"})
	long := "[ID:" + strings.Repeat("x", citationMarkerMaxLength)

	got := filter.Push(long) + filter.Flush()
	if got == "" {
		t.Fatal("Push buffered an over-long non-marker instead of emitting it")
	}
	if want := filterCitationMarkers(long, []string{"good"}); got != want {
		t.Fatalf("streamed = %q, want %q", got, want)
	}
}

func TestCitationMarkerStreamFilter_MatchesFinalFilter(t *testing.T) {
	allowed := []string{"good", "a2d067519c9e0db1"}
	cases := []struct {
		name    string
		content string
		splits  []int
	}{
		{name: "valid marker", content: "answer [ID:good] done", splits: []int{7, 12}},
		{name: "invalid marker", content: "keep [ID:bad] text", splits: []int{9}},
		{name: "unclosed marker", content: "answer [ID:good more text", splits: []int{7, 15}},
		{name: "over-long marker", content: "[ID:" + strings.Repeat("x", citationMarkerMaxLength+10) + "] tail", splits: []int{20, 40}},
		{name: "plain brackets", content: "see [note] and [", splits: []int{5}},
		{name: "unclosed marker before a markdown link", content: "answer [ID:oops more [link] end", splits: []int{7}},
		{name: "no markers", content: "just answer text", splits: []int{4}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := filterCitationMarkers(tc.content, allowed)
			filter := newCitationMarkerStreamFilter(allowed)
			var out strings.Builder
			prev := 0
			for _, cut := range tc.splits {
				if cut <= prev || cut >= len(tc.content) {
					continue
				}
				out.WriteString(filter.Push(tc.content[prev:cut]))
				prev = cut
			}
			out.WriteString(filter.Push(tc.content[prev:]))
			out.WriteString(filter.Flush())
			if got := out.String(); got != want {
				t.Fatalf("streamed = %q, want %q", got, want)
			}
		})
	}
}

func TestFilterCitationMarkers_LeavesOverlongMarkerLiteral(t *testing.T) {
	id := strings.Repeat("a", citationMarkerMaxLength)
	overlong := "[ID:" + id + "]"
	if got := filterCitationMarkers(overlong, []string{id}); got != overlong {
		t.Fatalf("filterCitationMarkers(overlong) = %q, want it left literal", got)
	}
}

func TestApplyCitationGrounding_FiltersUnknownIDs(t *testing.T) {
	inv := &groundingStreamingInvoker{groundingTestInvoker: groundingTestInvoker{
		responses: []string{"answer [ID:good] [ID:bad]"},
	}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	state := runtime.NewCanvasState("run-filter", "task-filter")
	ctx := runtime.WithState(t.Context(), state)
	var streamed string
	ctx = runtime.WithAgentMessageEmitter(ctx, func(content, _ string) {
		streamed += content
	})

	got, err := applyCitationGrounding(ctx, nil, AgentParam{ModelID: "stub", Cite: true}, "original", "", []prompts.CitationSource{
		{ID: "good", Content: "source body"},
	})
	if err != nil {
		t.Fatalf("applyCitationGrounding: %v", err)
	}
	if want := "answer [ID:good] "; got != want {
		t.Fatalf("returned content = %q, want %q", got, want)
	}
	if streamed != got {
		t.Fatalf("streamed = %q, want the filtered content %q", streamed, got)
	}
}

func TestFitCitationGroundingPrompt_SkipsWhenInstructionsOrAnswerFillBudget(t *testing.T) {
	const contextLength = 4000
	sources := []prompts.CitationSource{{ID: "s1", Content: "source body"}}
	for _, tc := range []struct {
		name         string
		instructions string
		answer       string
	}{
		{"instructions fill budget", strings.Repeat("instruction ", 5000), "answer"},
		{"answer fills budget", "Keep the answer short.", strings.Repeat("answer ", 5000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, ok := fitCitationGroundingPrompt(tc.instructions, tc.answer, sources, contextLength); ok {
				t.Fatal("fitCitationGroundingPrompt reported fit for an oversized request")
			}
		})
	}
}

func TestFitCitationGroundingPrompt_LimitsSourcesToRemainingBudget(t *testing.T) {
	const contextLength = 4000
	budget := citationGroundingBudget(contextLength)
	instructions := "Keep the user's language."
	answer := "original answer"
	small := prompts.CitationSource{ID: "a", Content: "alpha source"}
	large := prompts.CitationSource{ID: "b", Content: strings.Repeat("beta ", 5000)}

	rendered, ids, ok := fitCitationGroundingPrompt(instructions, answer, []prompts.CitationSource{small, large}, contextLength)
	if !ok {
		t.Fatal("fitCitationGroundingPrompt skipped despite the first source fitting")
	}
	if !slices.Equal(ids, []string{"a"}) {
		t.Fatalf("ids = %v, want [a]", ids)
	}
	if !strings.Contains(rendered, "ID: a") || strings.Contains(rendered, "ID: b") {
		t.Fatalf("rendered prompt included the wrong sources")
	}
	total := tokenizer.NumTokensFromString(rendered) + tokenizer.NumTokensFromString(answer)
	if total > budget {
		t.Fatalf("rendered request = %d tokens, budget = %d", total, budget)
	}
}

func TestFitCitationGroundingPrompt_DropsTailWhenFormattingOverflowsRawFit(t *testing.T) {
	const contextLength = 4000
	budget := citationGroundingBudget(contextLength)
	answer := "original answer"
	base, _ := prompts.CitationPlusPrompt(nil, "")
	remaining := budget - tokenizer.NumTokensFromString(base) - tokenizer.NumTokensFromString(answer)
	if remaining <= 0 {
		t.Fatalf("test setup has no source budget: remaining = %d", remaining)
	}

	// Fill the raw source budget exactly: limitCitationSources sees only ID
	// and content tokens, so it keeps every source below.
	body := "alpha beta gamma delta epsilon"
	var sources []prompts.CitationSource
	rawUsed := 0
	for i := 0; ; i++ {
		source := prompts.CitationSource{ID: fmt.Sprintf("s%d", i), Content: body}
		rawTokens := tokenizer.NumTokensFromString(source.ID) + tokenizer.NumTokensFromString(source.Content)
		if rawUsed+rawTokens > remaining {
			break
		}
		sources = append(sources, source)
		rawUsed += rawTokens
	}
	if len(sources) < 2 {
		t.Fatalf("test setup needs multiple sources, got %d", len(sources))
	}
	if kept := limitCitationSources(sources, remaining); len(kept) != len(sources) {
		t.Fatalf("raw token budget kept %d/%d sources, want all", len(kept), len(sources))
	}
	allRendered, _ := prompts.CitationPlusPrompt(sources, "")
	if total := tokenizer.NumTokensFromString(allRendered) + tokenizer.NumTokensFromString(answer); total <= budget {
		t.Fatalf("test setup did not overflow with formatting: total = %d, budget = %d", total, budget)
	}

	rendered, ids, ok := fitCitationGroundingPrompt("", answer, sources, contextLength)
	if !ok {
		t.Fatal("fitCitationGroundingPrompt skipped despite a fitting prefix")
	}
	if len(ids) == 0 || len(ids) >= len(sources) {
		t.Fatalf("kept %d/%d sources, want a non-empty proper prefix", len(ids), len(sources))
	}
	for i, id := range ids {
		if id != sources[i].ID {
			t.Fatalf("ids[%d] = %q, want %q", i, id, sources[i].ID)
		}
	}
	if total := tokenizer.NumTokensFromString(rendered) + tokenizer.NumTokensFromString(answer); total > budget {
		t.Fatalf("rendered request = %d tokens, budget = %d", total, budget)
	}
	nextRendered, _ := prompts.CitationPlusPrompt(sources[:len(ids)+1], "")
	if total := tokenizer.NumTokensFromString(nextRendered) + tokenizer.NumTokensFromString(answer); total <= budget {
		t.Fatalf("next prefix also fits (%d <= %d), want the longest fitting prefix", total, budget)
	}
}

func TestFitCitationGroundingPrompt_SkipsOversizedOnlySource(t *testing.T) {
	sources := []prompts.CitationSource{{ID: "a", Content: strings.Repeat("x ", 5000)}}
	if _, _, ok := fitCitationGroundingPrompt("", "answer", sources, 4000); ok {
		t.Fatal("fitCitationGroundingPrompt kept an oversized only source instead of skipping")
	}
}

func TestApplyCitationGrounding_SkipsOversizedRequest(t *testing.T) {
	inv := &groundingTestInvoker{responses: []string{"grounded"}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	got, err := applyCitationGrounding(t.Context(), nil, AgentParam{
		ModelID:       "stub",
		Cite:          true,
		SystemPrompt:  strings.Repeat("instruction ", 5000),
		contextLength: 4000,
	}, "original answer", "", []prompts.CitationSource{{ID: "0", Content: "source body"}})
	if err != nil {
		t.Fatalf("applyCitationGrounding: %v", err)
	}
	if got != "original answer" {
		t.Fatalf("content = %q, want original answer", got)
	}
	if inv.calls != 0 {
		t.Fatalf("grounding calls = %d, want 0", inv.calls)
	}
}

func TestApplyCitationGrounding_TrimsSourcesForBudget(t *testing.T) {
	inv := &groundingTestInvoker{responses: []string{"grounded answer [ID:a]"}}
	prev := getDefaultChatInvoker()
	SetDefaultChatInvoker(inv)
	defer SetDefaultChatInvoker(prev)

	const contextLength = 4000
	answer := "original answer"
	got, err := applyCitationGrounding(t.Context(), nil, AgentParam{
		ModelID:       "stub",
		Cite:          true,
		SystemPrompt:  "Keep the user's language.",
		contextLength: contextLength,
	}, answer, "", []prompts.CitationSource{
		{ID: "a", Content: "alpha source"},
		{ID: "b", Content: strings.Repeat("beta ", 5000)},
	})
	if err != nil {
		t.Fatalf("applyCitationGrounding: %v", err)
	}
	if got != "grounded answer [ID:a]" {
		t.Fatalf("content = %q", got)
	}
	if inv.calls != 1 {
		t.Fatalf("grounding calls = %d, want 1", inv.calls)
	}
	systemPrompt := inv.lastReq.Messages[0].Content
	if !strings.Contains(systemPrompt, "ID: a") || strings.Contains(systemPrompt, "ID: b") {
		t.Fatalf("grounding prompt included the wrong sources")
	}
	total := tokenizer.NumTokensFromString(systemPrompt) + tokenizer.NumTokensFromString(inv.lastReq.Messages[1].Content)
	if budget := citationGroundingBudget(contextLength); total > budget {
		t.Fatalf("grounding request = %d tokens, budget = %d", total, budget)
	}
}

func TestFitCitationGroundingPrompt_CountsRenderedInstructions(t *testing.T) {
	const contextLength = 4000
	budget := citationGroundingBudget(contextLength)
	base, _ := prompts.CitationPlusPrompt(nil, "")
	baseTokens := tokenizer.NumTokensFromString(base)
	target := budget - baseTokens + 10
	instructions := tokenizer.TrimContentToTokenLimit(strings.Repeat("keep ", budget*2), target)
	if got := tokenizer.NumTokensFromString(instructions); got > budget {
		t.Fatalf("instruction text uses %d tokens, want at most budget %d", got, budget)
	}
	if got := tokenizer.NumTokensFromString(mustCitationPrompt(t, instructions)); got <= budget {
		t.Fatalf("rendered prompt uses %d tokens, want over budget %d", got, budget)
	}
	sources := []prompts.CitationSource{{ID: "a", Content: "small source"}}
	if _, _, ok := fitCitationGroundingPrompt(instructions, "answer", sources, contextLength); ok {
		t.Fatal("fitCitationGroundingPrompt ignored the rendered instructions wrapper in the budget")
	}
}

func mustCitationPrompt(t *testing.T, instructions string) string {
	t.Helper()
	rendered, _ := prompts.CitationPlusPrompt(nil, instructions)
	return rendered
}
