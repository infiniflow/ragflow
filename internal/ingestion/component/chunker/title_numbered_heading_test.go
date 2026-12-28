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

	mixedLong := "7. 总结并记录结果。说明服务版本、运行模式、HTTP、JSON、REST、gRPC 响应状态和异常字段，保留调用日志。"
	mixedNoPeriodLong := "7. 检查系统配置参数并同步记录 HTTP、JSON、REST、gRPC 接口返回指标与日志完整性结果清单"
	shortSentence := "1. 确认本地环境与依赖服务已启动。"
	shortSemicolon := "2. 检查配置文件；记录异常日志"
	multiSentence := "3. 为什么请求超时？请检查网络设置。"
	shortMixedHeading := "1. RAGFlow API 接口说明"
	questionHeading := "2. 什么是 RAGFlow？"
	emphaticHeading := "3. 注意！！"

	records := []lineRecord{
		{text: shortMixedHeading, docType: "text"},
		{text: questionHeading, docType: "text"},
		{text: emphaticHeading, docType: "text"},
		{text: mixedLong, docType: "text"},
		{text: mixedNoPeriodLong, docType: "text"},
		{text: shortSentence, docType: "text"},
		{text: shortSemicolon, docType: "text"},
		{text: multiSentence, docType: "text"},
	}

	levels := resolveTitleLevels(records, p)
	if levels[0] == bodyLevel {
		t.Errorf("short mixed CJK/ASCII heading %q should stay a heading", shortMixedHeading)
	}
	if levels[1] == bodyLevel {
		t.Errorf("short question heading %q should stay a heading", questionHeading)
	}
	if levels[2] == bodyLevel {
		t.Errorf("short emphatic heading %q should stay a heading", emphaticHeading)
	}
	for _, idx := range []int{3, 4, 5, 6, 7} {
		if levels[idx] != bodyLevel {
			t.Errorf("body line %d (%q) got level %d, want bodyLevel", idx, records[idx].text, levels[idx])
		}
	}
}

func TestResolveOutlineLevels_DOCXStructuredHeadingsSurviveLongDocument(t *testing.T) {
	outline := []outlineEntry{
		{title: "第一章 总则", level: 0},
		{title: "1.1 适用范围", level: 1},
		{title: "第二章 流程", level: 0},
		{title: "2.1 处理步骤", level: 1},
	}
	records := make([]lineRecord, 0, 220)
	records = append(records,
		lineRecord{text: "第一章 总则", docType: "text", layout: "heading"},
		lineRecord{text: "1.1 适用范围", docType: "text", layout: "heading"},
		lineRecord{text: "第一章 总则", docType: "text"}, // body line matching heading text must not be promoted
	)
	for i := 0; i < 100; i++ {
		records = append(records, lineRecord{text: "1. 普通编号正文条目内容说明。", docType: "text"})
	}
	records = append(records,
		lineRecord{text: "第二章 流程", docType: "text", layout: "heading"},
		lineRecord{text: "2.1 处理步骤", docType: "text", layout: "heading"},
	)
	for i := 0; i < 100; i++ {
		records = append(records, lineRecord{text: "普通正文段落内容。", docType: "text"})
	}

	levels, mostLevel, ok := resolveOutlineLevelsWithMode(records, outline, true)
	if !ok {
		t.Fatal("expected multi-level structured DOCX outline to be accepted on a long document")
	}
	if mostLevel != 2 {
		t.Errorf("mostLevel = %d, want 2", mostLevel)
	}
	if levels[0] != 1 || levels[1] != 2 {
		t.Errorf("leading heading levels = [%d, %d], want [1, 2]", levels[0], levels[1])
	}
	if levels[2] != bodyLevel {
		t.Errorf("plain body line matching heading text got level %d, want bodyLevel", levels[2])
	}
	if levels[3] != bodyLevel {
		t.Errorf("numbered body line got level %d, want bodyLevel", levels[3])
	}
	if levels[103] != 1 || levels[104] != 2 {
		t.Errorf("second chapter heading levels = [%d, %d], want [1, 2]", levels[103], levels[104])
	}

	// A lone cover heading on a long document must still fall back to regex detection.
	singleLevelOutline := []outlineEntry{{title: "文档封面标题", level: 0}}
	singleRecords := append([]lineRecord{{text: "文档封面标题", docType: "text", layout: "heading"}}, records[3:]...)
	if _, _, ok := resolveOutlineLevelsWithMode(singleRecords, singleLevelOutline, true); ok {
		t.Error("single-level sparse heading must still respect the 3% sparsity guard")
	}

	// Unmatched structured outline (for example when an inline image splits a
	// heading into fragments) must fall back rather than marking all records body.
	splitRecords := []lineRecord{
		{text: "1.", docType: "text", layout: "heading"},
		{text: "Introduction", docType: "text", layout: "heading"},
		{text: "Body text", docType: "text"},
	}
	if _, _, ok := resolveOutlineLevelsWithMode(splitRecords, []outlineEntry{{title: "1. Introduction", level: 0}}, true); ok {
		t.Error("zero-match single-level structured outline should fall back")
	}

	// Partial match with an inline-image-split heading must keep asserted
	// fragments classified as headings instead of demoting them to body text.
	partialRecords := []lineRecord{
		{text: "Overview", docType: "text", layout: "heading"},
		{text: "1.", docType: "text", layout: "heading"},
		{text: "Introduction", docType: "text", layout: "heading"},
		{text: "Body text", docType: "text"},
	}
	partialOutline := []outlineEntry{
		{title: "Overview", level: 0},
		{title: "1. Introduction", level: 1},
	}
	partialLevels, partialMost, partialOK := resolveOutlineLevelsWithMode(partialRecords, partialOutline, true)
	if !partialOK {
		t.Fatal("expected partial structured outline match to succeed")
	}
	if partialMost != 2 {
		t.Errorf("partialMost = %d, want 2", partialMost)
	}
	if partialLevels[0] != 1 || partialLevels[1] != 2 || partialLevels[2] != 2 || partialLevels[3] != bodyLevel {
		t.Errorf("partialLevels = %v, want [1 2 2 bodyLevel]", partialLevels)
	}

	// Three-level structured outline must report 1-based mostLevel == 3 so
	// Heading 3 still starts its own section when hierarchy is unset.
	threeOutline := []outlineEntry{
		{title: "Chapter 1", level: 0},
		{title: "Section 1.1", level: 1},
		{title: "Topic 1.1.1", level: 2},
	}
	threeRecords := []lineRecord{
		{text: "Chapter 1", docType: "text", layout: "heading"},
		{text: "Section 1.1", docType: "text", layout: "heading"},
		{text: "Topic 1.1.1", docType: "text", layout: "heading"},
		{text: "Body text.", docType: "text"},
	}
	threeLevels, threeMost, threeOK := resolveOutlineLevelsWithMode(threeRecords, threeOutline, true)
	if !threeOK || threeMost != 3 || threeLevels[0] != 1 || threeLevels[1] != 2 || threeLevels[2] != 3 {
		t.Errorf("three-level structured outline = (%v, %d, %v), want ([1 2 3 body], 3, true)", threeLevels, threeMost, threeOK)
	}
}

func TestResolveOutlineLevels_MixedLayoutPDFBookmarksPreserved(t *testing.T) {
	outline := []outlineEntry{
		{title: "Introduction", level: 0},
		{title: "Methods", level: 0},
	}
	records := []lineRecord{
		{text: "# Introduction", docType: "text", layout: "heading"},
		{text: "Methods", docType: "text", layout: "text"},
	}
	levels, _, ok := resolveOutlineLevels(records, outline)
	if !ok {
		t.Fatal("expected mixed-layout PDF bookmark outline to be accepted")
	}
	if levels[0] != 1 || levels[1] != 1 {
		t.Errorf("mixed-layout PDF bookmark levels = %v, want [1 1]", levels)
	}

	upstream, err := decodeChunkerFromUpstream(map[string]any{
		"name": "paper.pdf",
		"file": map[string]any{
			"format": "pdf",
			"outline": []any{
				map[string]any{"title": "Introduction", "level": 0},
				map[string]any{"title": "Methods", "level": 0},
			},
		},
	})
	if err != nil {
		t.Fatalf("decodeChunkerFromUpstream: %v", err)
	}
	lc := newLevelContextForUpstream(records, upstream, defaultsTitlePtr())
	if got := lc.Levels(); got[0] != 1 || got[1] != 1 {
		t.Errorf("upstream PDF outline levels = %v, want [1 1]", got)
	}
}

func defaultsTitlePtr() *titleChunkerParam {
	p := defaultsTitle()
	return &p
}

func TestResolveOutlineLevels_WordSimilarAndRepeatedHeadings(t *testing.T) {
	outline := []outlineEntry{
		{title: "1. 系统接口调用与异常处理说明", level: 0},
		{title: "1.1 系统接口调用与异常处理说明", level: 1},
		{title: "Overview", level: 0},
		{title: "Overview", level: 1},
	}
	records := []lineRecord{
		{text: "1. 系统接口调用与异常处理说明", docType: "text", layout: "heading"},
		{text: "正文段落一。", docType: "text"},
		{text: "1.1 系统接口调用与异常处理说明", docType: "text", layout: "heading"},
		{text: "正文段落二。", docType: "text"},
		{text: "Overview", docType: "text", layout: "heading"},
		{text: "Overview", docType: "text", layout: "heading"},
	}

	levels, _, ok := resolveOutlineLevelsWithMode(records, outline, true)
	if !ok {
		t.Fatal("expected structured Word outline to be accepted")
	}
	if levels[0] != 1 || levels[2] != 2 || levels[4] != 1 || levels[5] != 2 {
		t.Errorf("levels = %v, want heading levels [1, 2, 1, 2] at [0, 2, 4, 5]", levels)
	}

	// Verify both doc and docx upstream metadata enable structured matching.
	for _, format := range []string{"docx", "doc"} {
		upstream, err := decodeChunkerFromUpstream(map[string]any{
			"name": "spec." + format,
			"file": map[string]any{
				"format": format,
				"outline": []any{
					map[string]any{"title": "1. 系统接口调用与异常处理说明", "level": 0},
					map[string]any{"title": "1.1 系统接口调用与异常处理说明", "level": 1},
				},
			},
		})
		if err != nil {
			t.Fatalf("%s decodeChunkerFromUpstream: %v", format, err)
		}
		lc := newLevelContextForUpstream(records[:4], upstream, defaultsTitlePtr())
		if got := lc.Levels(); got[0] != 1 || got[1] != bodyLevel || got[2] != 2 || got[3] != bodyLevel {
			t.Errorf("%s upstream levels = %v, want [1 body 2 body]", format, got)
		}
	}
}

func TestResolveTitleLevels_BulletFallbackInlineChineseClauses(t *testing.T) {
	records := []lineRecord{
		{text: "一、适用范围。", docType: "text"},
		{text: "二、办理流程。", docType: "text"},
	}
	p := &titleChunkerParam{}
	p.Update(map[string]any{"hierarchy": 3, "include_heading_content": false})
	levels := resolveTitleLevels(records, p)
	if levels[0] != 3 || levels[1] != 3 {
		t.Errorf("bullet fallback levels with include_heading_content=false = %v, want [3 3]", levels)
	}

	p.IncludeHeadingContent = true
	levels = resolveTitleLevels(records, p)
	if levels[0] != bodyLevel || levels[1] != bodyLevel {
		t.Errorf("bullet fallback levels with include_heading_content=true = %v, want [body body]", levels)
	}
}

func TestHasBodySentencePunct_LongPunctuationRun(t *testing.T) {
	trailing := "1. Attention " + strings.Repeat("!", 4000)
	if hasBodySentencePunct(trailing) {
		t.Error("trailing exclamation run should remain allowed")
	}
	if !hasBodySentencePunct(trailing + " Follow up.") {
		t.Error("prose after exclamation run must be rejected as body sentence punctuation")
	}
}

func TestOutlineSimilarity_SingleRuneExactMatch(t *testing.T) {
	if got := outlineSimilarity("序", "序"); got != 1 {
		t.Errorf("outlineSimilarity(single rune exact) = %v, want 1", got)
	}
}
