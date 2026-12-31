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

package chunker

import (
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/schema"
)

// numberedHeadingLevels mirrors the last level family shipped in the Book,
// Paper, Laws and Manual templates. The final pattern uses Python's `{,n}`
// repetition, which Go's regexp does not accept.
var numberedHeadingLevels = [][]string{{
	`第[零一二三四五六七八九十百0-9]+章`,
	`第[零一二三四五六七八九十百0-9]+节`,
	`[零一二三四五六七八九十百]+[ 、]`,
	`[\(（][零一二三四五六七八九十百]+[\)）]`,
	`[\(（][0-9]{,2}[\)）]`,
}}

func numberedHeadingParam() *titleChunkerParam {
	p := &titleChunkerParam{}
	p.Update(map[string]any{"levels": numberedHeadingLevels, "hierarchy": 5})
	return p
}

// TestCompileLevelPatternAcceptsPythonRepetition pins the dialect fix: Python's
// re reads `{,n}` as `{0,n}`, Go's RE2 reads the braces literally, so a pattern
// copied from a Python config compiled but never matched.
func TestCompileLevelPatternAcceptsPythonRepetition(t *testing.T) {
	re := compileLevelPattern(`[\(（][0-9]{,2}[\)）]`)
	if re == nil {
		t.Fatal("compileLevelPattern returned nil")
	}
	for _, line := range []string{"(1) 概述", "（12） 方法"} {
		if !re.MatchString(line) {
			t.Errorf("pattern did not match %q; `{,n}` was treated literally", line)
		}
	}
	if re.MatchString("(123) 超出两位") {
		t.Error("pattern matched a three-digit marker; `{,2}` must bound the repetition")
	}
}

// TestResolveTitleLevels_NumberedHeadingNeedsShortText pins the second half of
// the fix. Enabling the `(1)` family makes every numbered paragraph a heading
// candidate, which is what #21585 reports: a ~300-rune numbered paragraph is
// body text, so it must stay at body level while a short numbered heading is
// promoted.
func TestResolveTitleLevels_NumberedHeadingNeedsShortText(t *testing.T) {
	long := "(1)社区口腔健康教育：是在社区范围内，以增进居民口腔健康为目标，通过有组织的社会活动，普及口腔健康知识，" +
		"提高居民自我口腔保健意识和能力，改善口腔健康状况的综合性健康教育活动，内容包括口腔健康检查、口腔卫生指导、" +
		"窝沟封闭、局部用氟、早期龋齿充填等适宜技术，并对重点人群实施分类管理。"
	records := []lineRecord{
		{text: "(三) 实施口腔卫生服务", docType: "text"},
		{text: "(1) 健康教育与健康促进", docType: "text"},
		{text: long, docType: "text"},
	}
	levels := resolveTitleLevels(records, numberedHeadingParam())
	if levels[0] == bodyLevel {
		t.Errorf("short numbered heading %q was not promoted", records[0].text)
	}
	if levels[1] == bodyLevel {
		t.Errorf("short numbered heading %q was not promoted", records[1].text)
	}
	if levels[2] != bodyLevel {
		t.Errorf("long numbered paragraph (level %d) must stay body text, not become a heading", levels[2])
	}
}

// TestHierarchyTitleChunker_LongNumberedParagraphNotRepeated pins the user
// visible outcome from #21585: with include_heading_content the heading text is
// prepended to every chunk under it, so a body paragraph promoted to a heading
// is copied into several chunks.
func TestHierarchyTitleChunker_LongNumberedParagraphNotRepeated(t *testing.T) {
	long := "(1)社区口腔健康教育：是在社区范围内，以增进居民口腔健康为目标，通过有组织的社会活动，普及口腔健康知识，" +
		"提高居民自我口腔保健意识和能力，改善口腔健康状况的综合性健康教育活动，内容包括口腔健康检查、口腔卫生指导、" +
		"窝沟封闭、局部用氟、早期龋齿充填等适宜技术，并对重点人群实施分类管理。"
	var b strings.Builder
	b.WriteString("(三) 实施口腔卫生服务\n")
	b.WriteString("基层医疗卫生机构应当组织开展口腔健康教育。\n")
	b.WriteString(long + "\n")
	for i := 0; i < 8; i++ {
		b.WriteString("后续段落" + strings.Repeat("内容", 60) + "，补充说明。\n")
	}

	c, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy":               5,
		"include_heading_content": true,
		"levels":                  numberedHeadingLevels,
	})
	if err != nil {
		t.Fatalf("NewHierarchyTitleChunker: %v", err)
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{"name": "doc.txt", "json": []map[string]any{{"text": b.String(), "doc_type_kwd": "text"}}})
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok {
		t.Fatal("ChunkCarrierToMaps failed")
	}
	appearances := 0
	for _, ck := range chunks {
		text, _ := ck["text"].(string)
		appearances += strings.Count(text, long)
	}
	if appearances != 1 {
		t.Fatalf("long numbered paragraph appears in %d chunk texts, want exactly 1", appearances)
	}
}

// TestResolveTitleLevels_LongNumberedParagraphWithSpaceStaysBody: the marker
// delimiter is often the line's only space, so a space must not exempt a long
// numbered paragraph from the length guard.
func TestResolveTitleLevels_LongNumberedParagraphWithSpaceStaysBody(t *testing.T) {
	long := "(1) 社区口腔健康教育：是在社区范围内，以增进居民口腔健康为目标，通过有组织的社会活动，普及口腔健康知识，" +
		"提高居民自我口腔保健意识和能力，改善口腔健康状况的综合性健康教育活动，内容包括口腔健康检查、口腔卫生指导、" +
		"窝沟封闭、局部用氟、早期龋齿充填等适宜技术，并对重点人群实施分类管理。"
	records := []lineRecord{
		{text: "(1) 健康教育与健康促进", docType: "text"},
		{text: long, docType: "text"},
	}
	levels := resolveTitleLevels(records, numberedHeadingParam())
	if levels[0] == bodyLevel {
		t.Errorf("short numbered heading %q was not promoted", records[0].text)
	}
	if levels[1] != bodyLevel {
		t.Errorf("long numbered paragraph with a space after the marker (level %d) must stay body text", levels[1])
	}
}

// TestResolveTitleLevels_BulletFallbackSkipsLongNumberedParagraph: when no
// regex family wins, the Chunker-1.7 bullet fallback promotes numbered lines.
// It must apply the same length guard, otherwise a document with no short
// heading turns every long numbered paragraph into a heading.
func TestResolveTitleLevels_BulletFallbackSkipsLongNumberedParagraph(t *testing.T) {
	long := "(1) 社区口腔健康教育：是在社区范围内，以增进居民口腔健康为目标，通过有组织的社会活动，普及口腔健康知识，" +
		"提高居民自我口腔保健意识和能力，改善口腔健康状况的综合性健康教育活动。"
	records := []lineRecord{
		{text: "(2) 概述", docType: "text"},
		{text: long, docType: "text"},
	}
	p := &titleChunkerParam{}
	p.Update(map[string]any{"hierarchy": 3})
	levels := resolveTitleLevels(records, p)
	if levels[0] == bodyLevel {
		t.Errorf("short bullet %q was not promoted by the bullet fallback", records[0].text)
	}
	if levels[1] != bodyLevel {
		t.Errorf("long numbered paragraph (level %d) must stay body text in the bullet fallback", levels[1])
	}
}

// TestResolveTitleLevels_MultiWordNumberedHeadingStaysHeading: the space fix is
// scoped to space-free CJK runs, so a long multi-word numbered heading keeps
// its level.
func TestResolveTitleLevels_MultiWordNumberedHeadingStaysHeading(t *testing.T) {
	records := []lineRecord{
		{text: "(1) Overview of the System Architecture and Its Components", docType: "text"},
	}
	levels := resolveTitleLevels(records, numberedHeadingParam())
	if levels[0] == bodyLevel {
		t.Error("long multi-word numbered heading was demoted to body text")
	}
}

// TestResolveTitleLevels_LongMarkdownHeadingStaysHeading: an explicit ATX
// marker is structural, so the length guard must not demote it.
func TestResolveTitleLevels_LongMarkdownHeadingStaysHeading(t *testing.T) {
	p := &titleChunkerParam{}
	p.Update(map[string]any{"levels": [][]string{{`^#[^#]`, `^##[^#]`}}})
	records := []lineRecord{
		{text: "# A Comprehensive Survey of Methods for Efficient Retrieval Augmented Generation in Production Systems", docType: "text"},
		{text: "body text", docType: "text"},
	}
	levels := resolveTitleLevels(records, p)
	if levels[0] == bodyLevel {
		t.Error("long markdown heading was demoted to body text")
	}
	if levels[1] != bodyLevel {
		t.Errorf("body line level = %d, want body", levels[1])
	}
}

func TestResolveTitleLevels_InlineChineseClauses(t *testing.T) {
	records := []lineRecord{
		{text: "一、本通知所称跨国公司，是指以资本为联结纽带、由境内外母公司及其控股子公司组成的企业联合体。", docType: "text"},
		{text: "二、符合条件的跨国公司应当按照本通知的规定，向所在地主管部门提交相关材料并完成必要的登记手续。", docType: "text"},
	}
	p := numberedHeadingParam()
	p.IncludeHeadingContent = false
	for i, level := range resolveTitleLevels(records, p) {
		if level != 3 {
			t.Errorf("clause %d level = %d, want 3", i+1, level)
		}
	}

	chunker, err := NewHierarchyTitleChunker(map[string]any{
		"hierarchy":               2,
		"levels":                  numberedHeadingLevels,
		"include_heading_content": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := chunker.Invoke(t.Context(), nil, map[string]any{
		"name": "regulation.txt",
		"json": []map[string]any{{"text": records[0].text + "\n" + records[1].text, "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) != len(records) {
		t.Fatalf("chunks = %#v, want one chunk per clause", chunks)
	}
	for i, chunk := range chunks {
		text, _ := chunk["text"].(string)
		if strings.TrimSpace(text) != records[i].text {
			t.Errorf("chunk %d text = %q, want %q", i+1, chunk["text"], records[i].text)
		}
	}

	p.IncludeHeadingContent = true
	for i, level := range resolveTitleLevels(records, p) {
		if level != bodyLevel {
			t.Errorf("clause %d level = %d with heading content enabled, want body", i+1, level)
		}
	}
}

func TestResolveTitleLevels_MixedCJKAndASCIIParagraphStaysBody(t *testing.T) {
	bookLevels := [][]string{{
		`第[0-9]+章`,
		`第[0-9]+节`,
		`[0-9]{1,2}[\. 、]`,
		`[0-9]{1,2}\.[0-9]{1,2}($|[^a-zA-Z/%~.-])`,
		`[0-9]{1,2}\.[0-9]{1,2}\.[0-9]{1,2}`,
	}}
	p := &titleChunkerParam{}
	p.Update(map[string]any{
		"levels":                  bookLevels,
		"hierarchy":               5,
		"include_heading_content": true,
	})

	headings := []string{
		"1. RAGFlow API 接口说明",
		"1.1 Overview",
		"1.2.3 Deployment Guide",
		"1.2.3. RAGFlow v2.0 API",
		"2. 什么是 RAGFlow？",
		"3. 注意！！",
	}
	bodyLines := []string{
		"7. 总结并记录结果。说明服务版本、运行模式、HTTP、JSON、REST、gRPC 响应状态和异常字段，保留调用日志。",
		"7. 检查系统配置参数并同步记录 HTTP、JSON、REST、gRPC 接口返回指标与日志完整性结果清单",
		"1. 确认本地环境与依赖服务已启动。",
		"2. 检查配置文件；记录异常日志",
		"3. 为什么请求超时？请检查网络设置。",
		"1. Confirm the configuration. Check the logs.",
		"1. 确认本地环境与依赖服务已启动.",
		"2. 检查配置文件; 记录异常日志",
	}

	records := make([]lineRecord, 0, len(headings)+len(bodyLines))
	for _, s := range headings {
		records = append(records, lineRecord{text: s, docType: "text"})
	}
	for _, s := range bodyLines {
		records = append(records, lineRecord{text: s, docType: "text"})
	}

	levels := resolveTitleLevels(records, p)
	for i, s := range headings {
		if levels[i] == bodyLevel {
			t.Errorf("heading %d (%q) should stay a heading, got bodyLevel", i, s)
		}
	}
	for i, s := range bodyLines {
		idx := len(headings) + i
		if levels[idx] != bodyLevel {
			t.Errorf("body line %d (%q) got level %d, want bodyLevel", idx, s, levels[idx])
		}
	}
}

func TestResolveTitleLevels_ExceptionsKeepHeadingWithSentencePunct(t *testing.T) {
	t.Run("markdown ATX heading", func(t *testing.T) {
		p := &titleChunkerParam{}
		p.Update(map[string]any{
			"levels":                  [][]string{{`^#[^#]`}},
			"hierarchy":               2,
			"include_heading_content": true,
		})
		records := []lineRecord{{text: "# 1. Confirm the configuration. Check the logs.", docType: "text"}}
		if got := resolveTitleLevels(records, p); got[0] != 1 {
			t.Errorf("ATX heading level = %d, want 1", got[0])
		}
	})

	t.Run("legal article exception", func(t *testing.T) {
		p := &titleChunkerParam{}
		p.Update(map[string]any{
			"levels":                  [][]string{{`^第[零一二三四五六七八九十百0-9]+条`}},
			"hierarchy":               2,
			"include_heading_content": true,
		})
		records := []lineRecord{{text: "第一条 确认本地环境与依赖服务已启动。", docType: "text"}}
		if got := resolveTitleLevels(records, p); got[0] != 1 {
			t.Errorf("legal article heading level = %d, want 1", got[0])
		}
	})
}

func TestResolveTitleLevels_BulletFallbackInlineChineseClauses(t *testing.T) {
	records := []lineRecord{
		{text: "一、适用范围。", docType: "text"},
		{text: "二、办理流程。", docType: "text"},
		{text: "三、本通知所称跨国公司，是指以资本为联结纽带、由境内外母公司及其控股子公司组成的企业联合体。", docType: "text"},
	}
	p := &titleChunkerParam{}
	p.Update(map[string]any{"hierarchy": 3, "include_heading_content": false})
	levels := resolveTitleLevels(records, p)
	for i, lvl := range levels {
		if lvl != 3 {
			t.Errorf("bullet fallback clause %d with include_heading_content=false = %d, want 3", i+1, lvl)
		}
	}

	p.IncludeHeadingContent = true
	levels = resolveTitleLevels(records, p)
	for i, lvl := range levels {
		if lvl != bodyLevel {
			t.Errorf("bullet fallback clause %d with include_heading_content=true = %d, want bodyLevel", i+1, lvl)
		}
	}
}

func TestResolveTitleLevels_LongPunctuationRun(t *testing.T) {
	bookLevels := [][]string{{`[0-9]{1,2}[\. 、]`}}
	p := &titleChunkerParam{}
	p.Update(map[string]any{"levels": bookLevels, "hierarchy": 3, "include_heading_content": true})

	trailing := "1. Attention " + strings.Repeat("!", 4000)
	records := []lineRecord{
		{text: trailing, docType: "text"},
		{text: trailing + " Follow up.", docType: "text"},
	}
	levels := resolveTitleLevels(records, p)
	if levels[0] == bodyLevel {
		t.Error("trailing exclamation run should remain allowed")
	}
	if levels[1] != bodyLevel {
		t.Errorf("prose after exclamation run got level %d, want bodyLevel", levels[1])
	}
}

// TestMatchRegexLevelDoesNotRecompilePerLine: matchRegexLevel runs once per
// candidate line for every level pattern of every group, so recompiling the
// patterns each time turns a long plain-text file into millions of
// regexp.Compile calls.
func TestMatchRegexLevelDoesNotRecompilePerLine(t *testing.T) {
	group := []string{
		`第[零一二三四五六七八九十百0-9]+(分?编|部分)`,
		`第[零一二三四五六七八九十百0-9]+章`,
		`第[零一二三四五六七八九十百0-9]+节`,
		`[\(（][0-9]{,2}[\)）]`,
	}
	if lvl := matchRegexLevel("ab", group, true); lvl != 0 {
		t.Fatalf("unexpected level %d", lvl)
	}
	allocs := testing.AllocsPerRun(200, func() {
		_ = matchRegexLevel("ab", group, true)
	})
	if allocs > 10 {
		t.Fatalf("matchRegexLevel allocates %.0f objects per line: the level patterns are compiled again for every line", allocs)
	}
	if lvl := matchRegexLevel("第三章 总则", group, true); lvl != 2 {
		t.Fatalf("cached patterns must still match: level = %d, want 2", lvl)
	}
}
