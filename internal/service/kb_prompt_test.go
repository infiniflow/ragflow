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
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/common"
	"ragflow/internal/tokenizer"
)

func TestKbPrompt_Empty(t *testing.T) {
	if got := KbPrompt(nil, 100); got != "" {
		t.Errorf("expected empty for nil chunks")
	}
	if got := KbPrompt([]SourcedChunk{}, 100); got != "" {
		t.Errorf("expected empty for empty chunks")
	}
	if got := KbPrompt([]SourcedChunk{{Content: "x"}}, 0); got != "" {
		t.Errorf("expected empty for maxTokens=0")
	}
	if got := KbPrompt([]SourcedChunk{{Content: "x"}}, -1); got != "" {
		t.Errorf("expected empty for maxTokens=-1")
	}
}

func TestKbPrompt_Format(t *testing.T) {
	chunks := []SourcedChunk{{
		ID:      "abc",
		Content: "chunk content here",
		DocName: "Test Document",
		URL:     "http://example.com",
	}}
	result := KbPrompt(chunks, 10000)
	if result == "" {
		t.Fatal("expected non-empty prompt")
	}
	// The ID line carries the chunk's position, not its chunk id: the client
	// resolves a citation marker by indexing the reference with that number.
	if !contains(result, "ID: 0") {
		t.Errorf("missing ID line: %s", result)
	}
	if contains(result, "ID: abc") {
		t.Errorf("the block id must be the chunk position, not the chunk id: %s", result)
	}
	// Verify title
	if !contains(result, "Title: Test Document") {
		t.Errorf("missing title: %s", result)
	}
	// Verify URL
	if !contains(result, "URL: http://example.com") {
		t.Errorf("missing URL: %s", result)
	}
	// Verify content
	if !contains(result, "chunk content here") {
		t.Errorf("missing content: %s", result)
	}
	// Verify unicode box-drawing chars
	if !contains(result, "├──") {
		t.Errorf("missing tree drawing: %s", result)
	}
}

func TestKbPrompt_TokenLimit(t *testing.T) {
	chunks := []SourcedChunk{
		{ID: "1", Content: "a very long content that takes many tokens "},
		{ID: "2", Content: "second chunk content here"},
	}
	// Compute limit dynamically so the test works with both the C++
	// tokenizer and the rune-based fallback.
	entryTokens := tokenizer.NumTokensFromString(formatChunkEntry(chunks[0], 0))
	maxToks := int(float64(entryTokens+1) / 0.97) // just enough for first
	result := KbPrompt(chunks, maxToks)
	if !contains(result, "ID: 0") {
		t.Error("first chunk should be included")
	}
	if contains(result, "ID: 1") {
		t.Error("second chunk should be excluded under tight limit")
	}
}

func TestKbPrompt_DocMetadata(t *testing.T) {
	chunks := []SourcedChunk{{
		ID:      "abc",
		Content: "content",
		DocumentMetadata: map[string]interface{}{
			"author": "test author",
			"year":   "2024",
		},
	}}
	result := KbPrompt(chunks, 10000)
	if !contains(result, "author: test author") {
		t.Errorf("missing metadata author: %s", result)
	}
	if !contains(result, "year: 2024") {
		t.Errorf("missing metadata year: %s", result)
	}
}

func TestKbPrompt_NoDocNameOrURL(t *testing.T) {
	chunks := []SourcedChunk{{
		ID:      "simple",
		Content: "plain content",
	}}
	result := KbPrompt(chunks, 10000)
	if contains(result, "Title:") {
		t.Error("should not have title when empty")
	}
	if contains(result, "URL:") {
		t.Error("should not have URL when empty")
	}
}

func contains(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func TestKbPrompt_TokenLimitAccurate(t *testing.T) {
	// Verify truncation uses tokenizer.NumTokensFromString by computing the limit
	// dynamically from the actual token count (works in both fallback
	// and C++ tokenizer environments).
	chunks := []SourcedChunk{
		{ID: "1", Content: "hello"},
		{ID: "2", Content: "world"},
	}
	entryTokens := tokenizer.NumTokensFromString(formatChunkEntry(chunks[0], 0))
	maxToks := int(float64(entryTokens+1) / 0.97) // just enough for first entry
	result := KbPrompt(chunks, maxToks)
	if !contains(result, "ID: 0") {
		t.Error("first chunk should fit")
	}
	if contains(result, "ID: 1") {
		t.Errorf("second chunk should be excluded: result = %q", result)
	}
}

func TestKbPrompt_AllFit(t *testing.T) {
	chunks := []SourcedChunk{
		{ID: "1", Content: "a"},
		{ID: "2", Content: "b"},
	}
	result := KbPrompt(chunks, 1000)
	if !contains(result, "ID: 0") || !contains(result, "ID: 1") {
		t.Error("both chunks should fit under generous limit")
	}
}

// TestKBPromptRendersPythonBlockShape pins the block shape to Python's
// _kb_block() (rag/prompts/generator.py:140): ID, Title, URL, metadata lines and
// Content, with embedded newlines in the single-line fields collapsed to spaces.
func TestKBPromptRendersPythonBlockShape(t *testing.T) {
	svc := &ChatPipelineService{}
	chunks := []map[string]interface{}{
		{
			"id":                  "a",
			"docnm_kwd":           "规范.docx",
			"content_with_weight": "正文",
		},
		{
			"id":                  "b",
			"docnm_kwd":           "多行\n标题.docx",
			"url":                 "https://example.com/x\n",
			"document_metadata":   map[string]interface{}{"author": "a\nb"},
			"content_with_weight": "第二块",
		},
	}

	blocks := svc.kbPrompt(map[string]interface{}{"chunks": chunks}, 8000, "", nil)
	if len(blocks) != 2 {
		t.Fatalf("blocks = %d, want 2", len(blocks))
	}

	if want := "\nID: 0\n├── Title: 规范.docx\n└── Content:\n正文"; blocks[0] != want {
		t.Errorf("block 0 = %q, want %q", blocks[0], want)
	}

	second := blocks[1]
	for _, want := range []string{
		"\nID: 1\n",
		"├── Title: 多行 标题.docx\n",
		"├── URL: https://example.com/x \n",
		"├── author: a b\n",
		"└── Content:\n第二块",
	} {
		if !strings.Contains(second, want) {
			t.Errorf("block 1 = %q, missing %q", second, want)
		}
	}
	if strings.Contains(second, "\n标题.docx") || strings.Contains(second, "a\nb") {
		t.Errorf("block 1 kept raw newlines in a single-line field: %q", second)
	}
}

func TestKBPromptCompressionKeepsEvidenceAndPoolIDs(t *testing.T) {
	early := strings.Repeat("The newsletter covers routine travel expenses. ", 60)
	body := early + "The cobalt refund deadline is 42 days. " + early
	chunks := []map[string]any{
		{"id": "skip", "content_with_weight": ""},
		{"id": "policy", "doc_id": "d1", "docnm_kwd": "Policy", "content_with_weight": body,
			"document_metadata": map[string]any{"year": 2026}},
		{"id": "exception", "doc_id": "d2", "content": "Exceptions require a signed receipt."},
	}
	info := map[string]any{"chunks": chunks}
	svc := &ChatPipelineService{}
	const question = "What is the COBALT refund deadline?"
	for _, tc := range []struct {
		name      string
		room, cap int
	}{{"configured limit", 8192, 100}, {"smaller model window", 100, 8192}} {
		t.Run(tc.name, func(t *testing.T) {
			blocks := svc.kbPrompt(info, tc.room, question, newKnowledgeCompression(tc.cap, ""))
			prompt := "\n------\n" + strings.Join(blocks, "\n\n------\n\n")
			if n := tokenizer.NumTokensFromString(prompt); n > 100 {
				t.Fatalf("rendered knowledge uses %d tokens, want <= 100", n)
			}
			if len(blocks) != 2 || !strings.HasPrefix(blocks[0], "\nID: 1\n") || !strings.HasPrefix(blocks[1], "\nID: 2\n") {
				t.Fatalf("lost pool positions: %q", blocks)
			}
			for _, want := range []string{"Title: Policy", "year: 2026", "The cobalt refund deadline is 42 days.", "Exceptions require a signed receipt."} {
				if !strings.Contains(prompt, want) {
					t.Fatalf("missing %q in %q", want, prompt)
				}
			}
			refs := chunksFormat(chunksFromKBInfos(info))
			if refs[1]["id"] != "policy" || refs[1]["content"] != body || refs[2]["id"] != "exception" {
				t.Fatal("the citation no longer opens the complete original chunk")
			}
		})
	}
}

func TestKBPromptCompressionDoesNotRewriteFittingBlocks(t *testing.T) {
	info := map[string]any{"chunks": []map[string]any{
		{"content": "An exact quote.\n\n  Preserve whitespace. ", "url": "https://example.org"},
		{"content": "第二份材料。"},
	}}
	svc := &ChatPipelineService{}
	full := svc.kbPrompt(info, 8192, "", nil)
	original := strings.Join(full, "\n\n------\n\n")
	limit := tokenizer.NumTokensFromString("\n------\n" + original)
	got := svc.kbPrompt(info, 8192, "quote", newKnowledgeCompression(limit, ""))
	if strings.Join(got, "\n\n------\n\n") != original {
		t.Fatalf("changed content at exact fit: %q", got)
	}
	if got := svc.kbPrompt(info, 8192, "quote", newKnowledgeCompression(1, "")); len(got) != 0 {
		t.Fatal("a one-token budget should not emit a partial header")
	}
}

func TestKBPromptCompressionUsesDistinctTermsAndValidText(t *testing.T) {
	svc := &ChatPipelineService{}
	for _, tc := range []struct{ name, query, filler, answer string }{
		{"repeated term", "cobalt refund deadline", " refund", " The cobalt refund deadline is 42 days."},
		{"field name", "rerank_candidates_count", " rerank candidates count", " rerank_candidates_count defaults to 64."},
		{"multibyte boundaries", "退货期限", "🌻快递", "退货期限为七天。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			filler := strings.Repeat(tc.filler, 90)
			text := filler + tc.answer + filler
			info := map[string]any{"chunks": []map[string]any{
				{"docnm_kwd": strings.Repeat("expensive title ", 80), "content": "skip this header"},
				{"content": text},
			}}
			got := svc.kbPrompt(info, 4096, tc.query, newKnowledgeCompression(80, ""))
			if len(got) != 1 || !strings.HasPrefix(got[0], "\nID: 1\n") {
				t.Fatalf("lost source position after oversized header: %q", got)
			}
			_, excerpt, ok := strings.Cut(got[0], "└── Content:\n")
			if !ok || !utf8.ValidString(excerpt) || !strings.Contains(text, excerpt) || !strings.Contains(excerpt, tc.answer) {
				t.Fatalf("want a verbatim excerpt around %q, got %q", tc.answer, excerpt)
			}
			if n := tokenizer.NumTokensFromString("\n------\n" + got[0]); n > 80 {
				t.Fatalf("used %d tokens, want <= 80", n)
			}
		})
	}
}

func TestKnowledgeCompressionTokenSetting(t *testing.T) {
	for _, tc := range []struct {
		value any
		valid bool
	}{
		{0, true}, {512.0, true}, {float64(1<<53 - 1), true}, {float64(1 << 53), false}, {-1, false}, {2.5, false}, {"128", false}, {true, false}, {nil, false},
	} {
		err := validatePromptConfigParameters(map[string]any{"knowledge_compression_tokens": tc.value})
		if (err == nil) != tc.valid {
			t.Errorf("value %#v: valid = %t, got error %v", tc.value, tc.valid, err)
		}
	}
}

func TestKnowledgeCompressionRequestJSON(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"0", 0}, {"1024", 1024}, {"-1", -1}, {"1.5", -1}, {"1e-400", -1}, {"1.00000000000000001", -1},
		{"9007199254740992", -1}, {"9223372036854775807", -1}, {"9223372036854775808", -1}, {"9007199254740992.1", -1},
		{`"1024"`, -1}, {"true", -1}, {"null", -1},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			// The REST handlers preserve the original JSON number.
			decoder := json.NewDecoder(strings.NewReader(`{"prompt_config":{"knowledge_compression_tokens":` + tc.raw + `}}`))
			decoder.UseNumber()
			var request map[string]any
			if err := decoder.Decode(&request); err != nil {
				t.Fatal(err)
			}
			config, ok := mapFromValue(request["prompt_config"])
			if !ok {
				t.Fatal("missing prompt config")
			}
			err := validatePromptConfigParameters(config)
			if tc.want < 0 {
				if err == nil {
					t.Fatal("accepted invalid compression budget")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got, valid := knowledgeCompressionTokens(config["knowledge_compression_tokens"]); !valid || got != tc.want {
				t.Fatalf("compression budget = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestKnowledgeCompressionLiteralParameters(t *testing.T) {
	svc := &ChatPipelineService{}
	const template = "{topic} / {knowledge} / {quote} / {other}"
	// Neither the parameter nor the retrieved text is part of the template.
	// Whichever key is visited first, recursive replacement corrupts one.
	params := map[string]any{"topic": "use {knowledge}", "knowledge": "read {topic}"}
	got := svc.formatPrompt(template, params)
	if got != "use {knowledge} / read {topic} /   / {other}" {
		t.Fatalf("expanded parameter content: %q", got)
	}
	base := "use {knowledge} /   /   / {other}"
	want := 1000 - tokenizer.NumTokensFromString(base)
	if got := svc.knowledgeTokenBudget(1000, template, params, false, 0); got != want {
		t.Fatalf("remaining knowledge budget = %d, want %d", got, want)
	}
}

func TestKnowledgeCompressionSharesTotalAcrossSlots(t *testing.T) {
	svc := &ChatPipelineService{}
	info := map[string]any{"chunks": []map[string]any{{"content": strings.Repeat("policy ", 300)}}}
	for _, template := range []string{"Answer.", "{knowledge}", "{knowledge} and {knowledge}"} {
		compression := newKnowledgeCompression(151, template)
		blocks := svc.kbPrompt(info, 8192, "policy", compression)
		copies := max(1, strings.Count(template, "{knowledge}"))
		if len(blocks) == 0 || copies*knowledgeTokens(blocks) > 151 {
			t.Fatalf("knowledge exceeds total cap for %q: %v", template, blocks)
		}
	}
	// An enabled cap smaller than the number of slots cannot fall back to
	// uncapped retrieval or look like an empty search.
	c := newKnowledgeCompression(1, "{knowledge}{knowledge}")
	if got := svc.kbPrompt(info, 8192, "policy", c); len(got) != 0 || !c.visible.budgetExhausted() {
		t.Fatalf("tiny cap: got %v with scope %v", got, c.visible)
	}
	miss := newKnowledgeCompression(1, "{knowledge}")
	if got := svc.kbPrompt(nil, 8192, "policy", miss); len(got) != 0 || len(miss.visible) != 0 || miss.visible.budgetExhausted() {
		t.Fatalf("empty search: got %v with scope %v", got, miss.visible)
	}
}

func TestCompressedKnowledgeRestrictsCitationsWithoutRenumbering(t *testing.T) {
	svc := &ChatPipelineService{}
	chunks := []map[string]any{
		{"id": "hidden", "doc_id": "d0", "docnm_kwd": strings.Repeat("large ", 200), "content": "excluded", "vector": []float64{1, 0}},
		{"id": "kept", "doc_id": "d1", "content": "Visible evidence.", "vector": []float64{0.8, 0.6}},
	}
	info := map[string]any{"chunks": chunks}
	c := newKnowledgeCompression(64, "{knowledge}")
	blocks := svc.kbPrompt(info, 8192, "evidence", c)
	if len(blocks) != 1 || !strings.HasPrefix(blocks[0], "\nID: 1\n") {
		t.Fatalf("expected only the second chunk: %q", blocks)
	}
	timer, _ := newTimerAndPrompt()
	answer := svc.decorateAnswer(t.Context(), "Source [ID:0](ID: 1)", info, "", nil, 0, timer,
		nil, 0, true, nil, "", nil, "", nil, true, c.visible)
	if answer.Answer != "Source [ID:1]" {
		t.Fatalf("unexpected citations: %q", answer.Answer)
	}
	refs := answer.Reference["chunks"].([]map[string]any)
	if len(refs) != 2 || refs[1]["id"] != "kept" || refs[1]["content"] != "Visible evidence." {
		t.Fatalf("citation no longer opens the original chunk: %#v", refs)
	}
	filter := citationStreamFilter{scope: c.visible}
	stream := filter.write("Source [ID:") + filter.write("٠][ID:") + filter.write("1]") + filter.flush()
	if stream != answer.Answer {
		t.Fatalf("stream = %q, final = %q", stream, answer.Answer)
	}

	// The omitted passage is a perfect vector match. It must not win the
	// automatic citation or displace the visible passage's original index.
	scoring := c.visible.scoringChunks(chunks)
	vectors := [][]float64{chunkVector(scoring[0]), chunkVector(scoring[1])}
	const text = "This answer needs a source."
	sentences, indices := splitAnswer(text)
	_, ids := InsertCitationsWithVectors(text, NewSourcedChunks(scoring), [][]float64{{1, 0}}, vectors, sentences, indices)
	if len(ids) != 1 || ids[0] != 1 || chunks[0]["id"] != "hidden" {
		t.Fatalf("cited %v, want original ID 1", ids)
	}
}

// Fitting keeps a prefix of the system message. A retained header without
// its passage must not grant permission to cite the original chunk.
func TestKnowledgeCompressionFittedScope(t *testing.T) {
	svc := &ChatPipelineService{}
	blocks := []string{"\nID: 1\nfirst source", "\nID: 2\nsecond source"}
	inserted := knowledgePrefix + strings.Join(blocks, knowledgeSeparator)
	first := strings.Repeat("rules ", 256) + knowledgePrefix + blocks[0]
	original := first + knowledgeSeparator + blocks[1]
	messages := []map[string]any{
		{"role": "system", "content": original},
		{"role": "user", "content": "question"},
	}
	limit := tokenizer.NumTokensFromString(first+knowledgeSeparator) + tokenizer.NumTokensFromString("question")
	_, fitted := svc.messageFitIn(messages, limit)
	prompt := svc.stringContent(fitted[0])
	if !strings.Contains(prompt, blocks[0]) || strings.Contains(prompt, blocks[1]) {
		t.Fatalf("invalid trim fixture: %q", prompt)
	}
	for _, tc := range []struct {
		prompt string
		want   string
	}{
		{prompt, "[ID:1]"},
		{first + knowledgeSeparator + "\nID: 2\nsecond", "[ID:1]"},
		{inserted + first, "[ID:1][ID:2]"},
		{"rules only", ""},
	} {
		mask := citationScope{false, true, true}
		mask.restrictToPrompt(tc.prompt, blocks)
		if got := mask.budgetExhausted(); got != (tc.want == "") {
			t.Fatalf("unexpected budget refusal %t for scope %v", got, mask)
		}
		if got := mask.filter("[ID:0][ID:1][ID:2]"); got != tc.want {
			t.Fatalf("got %q, want %q", got, tc.want)
		}
	}
}

func TestCompressionNeedsEvidenceAfterMessageFit(t *testing.T) {
	svc := &ChatPipelineService{}
	scope := citationScope{false}
	question := "question"
	system := "rules"
	limit := tokenizer.NumTokensFromString(system) + tokenizer.NumTokensFromString(question)
	for _, tc := range []struct {
		name, attachment, model, factory string
		limit                            int
		wantExhausted                    bool
	}{
		{"all text trimmed", " attached evidence", "", "", limit, true},
		{"only whitespace", "   ", "", "", 1024, true},
		{"partial attachment", " attached evidence", "", "", limit + 1, false},
		{"text retained", " attached evidence", "", "", 1024, false},
		{"image dropped by model", "", "chat", "", limit, true},
		{"image retained", "", "image2text", "", limit, false},
		{"inline image", "", "image2text", "gemini", limit, false},
		{"source image", "", "image2text", "anthropic", limit, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			messages := []map[string]any{
				{"role": "system", "content": system},
				{"role": "user", "content": question + tc.attachment},
			}
			_, fitted := svc.messageFitIn(messages, tc.limit)
			if tc.model != "" {
				kept, _ := gateImageAttachments("test", tc.model, []string{"data:image/png;base64,YWJj"})
				converted, err := common.ConvertLastUserMsgToMultimodal(fitted[1], kept, tc.factory)
				if err != nil {
					t.Fatal(err)
				}
				fitted[1] = converted
			}
			exhausted := scope.budgetExhausted() && !hasFittedAttachment(fitted, len(question))
			if exhausted != tc.wantExhausted {
				t.Fatalf("budget exhausted = %t, want %t for fitted message %v", exhausted, tc.wantExhausted, fitted[1])
			}
		})
	}
}

func TestCompressionOnlyCountsRetainedHistoryImages(t *testing.T) {
	svc := &ChatPipelineService{}
	image, err := common.ConvertLastUserMsgToMultimodal(
		map[string]any{"role": "user", "content": "previous"},
		[]string{"https://example.org/image.png"}, "gemini",
	)
	if err != nil {
		t.Fatal(err)
	}
	messages := []map[string]any{
		{"role": "system", "content": "rules"}, image,
		{"role": "assistant", "content": strings.Repeat("history ", 80)},
		{"role": "user", "content": "question"},
	}
	if !hasFittedAttachment(messages, -1) {
		t.Fatal("missing retained history image")
	}
	_, fitted := svc.messageFitIn(messages, 32)
	if hasFittedAttachment(fitted, -1) {
		t.Fatal("discarded history exempted an empty prompt")
	}
}
