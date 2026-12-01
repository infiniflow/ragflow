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
	"slices"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

func TestTitleLevels_AssertedHeadingsSelectTheirRuleGroup(t *testing.T) {
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^Note "}, {"^Chapter [0-9]+", "^Section [0-9]+"}}
	records := []lineRecord{
		{text: "Chapter 1 How to Restore a System After Losing Both of Its Primary Storage Devices", docType: "text", layout: "heading"},
		{text: "Section 1 How the Operator Verifies That the Restored System Contains All the Required Records", docType: "text", layout: "heading"},
		{text: "Note this date.", docType: "text"},
	}
	if got := resolveTitleLevels(records, p); !slices.Equal(got, []int{1, 2, bodyLevel}) {
		t.Errorf("chapter, section and note levels = %v", got)
	}
}

func TestHierarchyTitleChunker_SiblingSectionsKeepTheirContent(t *testing.T) {
	const first = "1、跨区域生产系统在故障切换期间的数据一致性校验与业务恢复后的完整性验收要求"
	const second = "2、维护人员完成设备清单核验后应当在操作记录中确认所有备用节点均已正常启动"
	const third = "3、主节点与备用节点恢复通信之后对故障期间产生的全部业务记录进行复核的流程"
	c, err := NewHierarchyTitleChunker(map[string]any{
		"levels": [][]string{{"^第[一二]章", "^[0-9]+、"}}, "hierarchy": 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{"第一章运行手册", first, "核对归档记录。", second, third, "记录差异。", "4、结束"}
	out, err := c.Invoke(t.Context(), nil, map[string]any{"name": "manual.txt", "text": strings.Join(lines, "\n")})
	if err != nil {
		t.Fatal(err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok {
		t.Fatalf("invalid chunks: %v", out["_ERROR"])
	}
	var texts []string
	for _, chunk := range chunks {
		texts = append(texts, strings.TrimSpace(chunk["text"].(string)))
	}
	want := []string{
		"第一章运行手册\n" + first + "\n核对归档记录。",
		"第一章运行手册\n" + second,
		"第一章运行手册\n" + third + "\n记录差异。",
		"第一章运行手册\n4、结束",
	}
	if !slices.Equal(texts, want) {
		t.Errorf("section contents = %q, want %q", texts, want)
	}
}

func TestTitleLevels_LongTitlesWithSubsections(t *testing.T) {
	chapter := "第二章跨区域生产系统在故障切换期间的数据一致性校验与业务恢复后的完整性验收要求"
	for _, tc := range []struct {
		rules                []string
		first, second, child string
	}{
		{[]string{"^第[一二]章", "^第[一二]节"}, "第一章总则", chapter, "第一节实施条件"},
		{[]string{"^第[一二]章", "^第[一二]节"}, "第一章总则", strings.Replace(chapter, "数据一致性", "数据 一致性", 1), "第一节实施条件"},
		{[]string{"^Chapter [0-9]+", "^Section [0-9]+"}, "Chapter 1 Overview", "Chapter 2 How to Restore a System After Losing Both of Its Primary Storage Devices", "Section 1 Preconditions"},
	} {
		p := &titleChunkerParam{}
		p.Levels = [][]string{tc.rules}
		levels := resolveTitleLevels(lineRecordsFromText(strings.Join([]string{tc.first, tc.second, tc.child}, "\n")), p)
		if !slices.Equal(levels, []int{1, 1, 2}) {
			t.Errorf("levels for %q = %v", tc.second, levels)
		}
	}
}

func TestTitleLevels_IsolatedNumberedProseStaysBody(t *testing.T) {
	const paragraph = "2、当采集端上报的数据与数据库中的校验记录可能存在差异时，首先记录当前状态并通知责任人。"
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^第[一二]章", "^[0-9]+、"}}
	for _, tc := range []struct {
		name  string
		text  string
		index int
	}{
		{"no content under item", "1、概述\n" + paragraph + "\n3、总结", 1},
		{"isolated with an internal space", strings.Replace(paragraph, "数据库", "数据 库", 1) + "\n核对记录。", 0},
		{"different parent", "第一章总则\n1、概述\n第二章执行\n" + paragraph + "\n核对记录。", 3},
		{"number restarted", "2、概述\n" + paragraph + "\n核对记录。", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveTitleLevels(lineRecordsFromText(tc.text), p)[tc.index]; got != bodyLevel {
				t.Errorf("numbered paragraph was promoted to level %d", got)
			}
		})
	}
}

func TestTitleLevels_AssertedHeadingsKeepBuiltinLevels(t *testing.T) {
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^# "}}
	records := []lineRecord{
		{text: "前言", docType: "text", layout: "heading"},
		{text: "第一章总则", docType: "text", layout: "heading"},
		{text: "第一节范围", docType: "text", layout: "heading"},
	}
	if got, want := resolveTitleLevels(records, p), []int{1, 2, 3}; !slices.Equal(got, want) {
		t.Errorf("preface, chapter and section levels = %v, want %v", got, want)
	}
}

func TestHierarchyTitleChunker_BuiltinSiblingsStayUnderTheirParent(t *testing.T) {
	const paragraph = "2. Use the checklist to record the name of every operator who attended the briefing."
	c, err := NewHierarchyTitleChunker(map[string]any{
		"levels": [][]string{{"^# "}}, "hierarchy": 2, "include_heading_content": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	items := []map[string]any{
		{"text": "Preparation", "doc_type_kwd": "text", "layout": "heading"},
		{"text": "1. Overview", "doc_type_kwd": "text"},
		{"text": "Prepare the documents.", "doc_type_kwd": "text"},
		{"text": "Execution", "doc_type_kwd": "text", "layout": "heading"},
		{"text": "Execution overview.", "doc_type_kwd": "text"},
		{"text": paragraph, "doc_type_kwd": "text"},
		{"text": "Follow the handbook.", "doc_type_kwd": "text"},
	}
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name": "manual.docx", "output_format": "json", "json": items,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := outputTexts(t, out)
	for i := range got {
		got[i] = strings.TrimSpace(got[i])
	}
	want := []string{
		"Preparation\n1. Overview\nPrepare the documents.",
		"Execution\nExecution overview.\n" + paragraph + "\nFollow the handbook.",
	}
	if !slices.Equal(got, want) {
		t.Errorf("section contents = %q, want %q", got, want)
	}
}

func TestTitleLevels_ConfiguredSiblingsAfterUnmatchedHeading(t *testing.T) {
	const paragraph = "2. Use the checklist to record the name of every operator who attended the briefing."
	const heading = "2. Operating procedures for restoring the primary backup infrastructure after a complete regional outage"
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^# ", "^[0-9]+[.] "}}
	for _, tc := range []struct {
		name, candidate string
		nextSibling     bool
		want            int
	}{
		{"numbered prose", paragraph, false, bodyLevel},
		{"numbered prose before another section", paragraph, true, bodyLevel},
		{"long section title", heading, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := []string{"# Manual", "1. Overview", "Prepare the documents.", "Execution", "Execution overview.", tc.candidate, "Follow the handbook."}
			want := []int{1, 2, bodyLevel, 3, bodyLevel, tc.want, bodyLevel}
			if tc.nextSibling {
				lines = append(lines, "3. Make sure every operator signs the completed checklist before returning it to the supervisor.",
					"Keep the original.", strings.Replace(heading, "2.", "4.", 1), "Submit the report.")
				want = append(want, bodyLevel, bodyLevel, 2, bodyLevel)
			}
			records := lineRecordsFromText(strings.Join(lines, "\n"))
			records[3].layout = "heading"
			if got := resolveTitleLevels(records, p); !slices.Equal(got, want) {
				t.Errorf("levels = %v, want %v", got, want)
			}
		})
	}
}

func TestTitleLevels_ZeroPaddedAssertedHeading(t *testing.T) {
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^Chapter", "^[0-9]+[.] "}}
	records := []lineRecord{{text: "01. Operating conditions", layout: "heading", docType: "text"}}
	if level := resolveTitleLevels(records, p)[0]; level != 2 {
		t.Errorf("asserted section level = %d, want 2", level)
	}
}

func TestTitleLevels_MultiwordHeadingWithChineseName(t *testing.T) {
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^Chapter", "^[0-9]+[.] "}}
	records := lineRecordsFromText("1. Installing the 北京 Extension for the Development Environment")
	if level := resolveTitleLevels(records, p)[0]; level != 2 {
		t.Errorf("multiword heading level = %d, want 2", level)
	}
}

func TestTitleLevels_RepeatedLabelNeedsSectionContent(t *testing.T) {
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^Note:"}}
	lines := []string{"Note: Overview", "Introduction.", "Note: this long sentence provides more information about the surrounding text and belongs to the current section.", "Note: Summary", "Conclusion."}
	if got := resolveTitleLevels(lineRecordsFromText(strings.Join(lines, "\n")), p)[2]; got != bodyLevel {
		t.Errorf("note without its own body was promoted to level %d", got)
	}
}

func TestHierarchyTitleChunker_MarkdownSectionsOwnTheirOrderedLists(t *testing.T) {
	const first = "# Workflows\n\n## Build\n\n1. Open the editor.\n2. Create the workflow.\n3. Save the draft.\n4. Publish the workflow."
	const second = "## Import\n\nChoose a template."
	md, err := parser.NewMarkdownParser(parser.GoMarkdown)
	if err != nil {
		t.Fatal(err)
	}
	result := md.ParseWithResult(t.Context(), "guide.md", []byte(first+"\n\n"+second))
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	var items []map[string]any
	for _, item := range result.JSON {
		items = append(items, item.ToMap())
	}
	c, err := NewHierarchyTitleChunker(map[string]any{
		"levels": [][]string{{"^#[^#]", "^##[^#]"}, {"^[0-9]+[.] "}}, "hierarchy": 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{strings.ReplaceAll(first, "\n\n", "\n"), "# Workflows\n## Import\nChoose a template."}
	for _, input := range []map[string]any{
		{"name": "guide.md", "output_format": "json", "json": items},
		{"name": "guide.txt", "text": first + "\n\n" + second},
	} {
		out, err := c.Invoke(t.Context(), nil, input)
		if err != nil {
			t.Fatal(err)
		}
		got := outputTexts(t, out)
		for i := range got {
			got[i] = strings.TrimSpace(got[i])
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s sections = %q, want %q", input["name"], got, want)
		}
	}
}

func TestTitleLevels_BlockKindsKeepTheirContent(t *testing.T) {
	const long = "2、当业务系统同时在两个区域产生重复的标记之后必须保存当前的日志并上报运行负责人。"
	for _, tc := range []struct{ layout, text string }{
		{"code", long}, {"quote", long}, {"list", long},
		{"code", "2、打印日志"}, {"quote", "2、引用原文"},
		{"code", "执行示例如下。" + strings.Repeat("样例数据", 12) + "："},
	} {
		p := &titleChunkerParam{}
		p.Levels = [][]string{{"^[0-9]+、"}}
		rows := lineRecordsFromText("1、输入规范\n读取输入。\n" + tc.text + "\n3、输出规范\n保存结果。")
		rows[2].layout = tc.layout
		if got := resolveTitleLevels(rows, p)[2]; got != bodyLevel {
			t.Errorf("%s block %q became level %d", tc.layout, tc.text, got)
		}
	}
}

func TestTitleLevels_RestartedChineseListIsNotSiblingEvidence(t *testing.T) {
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^第[一二]章", "^（[一二]）"}}
	lines := "第一章准备\n（一）值班人员在所有监控终端上传的实时数据出现持续差异时应当先记录当前告警并联系服务负责人。\n参见值班表。\n（一）当业务系统同时在两个区域产生重复的标记之后必须保存当前的日志并上报运行负责人。\n参见监控台。"
	got := resolveTitleLevels(lineRecordsFromText(lines), p)
	if got[1] != bodyLevel || got[3] != bodyLevel {
		t.Errorf("repeated list markers became headings: %v", got)
	}
}

func TestTitleLevels_ChineseEnumerationConfirmsOnlyConsecutiveSections(t *testing.T) {
	const title = "跨区域认证服务的访问权限校验及故障恢复过程中的完整操作步骤与归档说明"
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^（[一二三四五六七八九十百零]+）"}}
	for _, tc := range []struct {
		first, next string
		want        int
	}{
		{"九", "十", 1}, {"十", "十一", 1}, {"九十九", "一百", 1},
		{"十", "一", bodyLevel}, {"九", "十一", bodyLevel},
	} {
		rows := lineRecordsFromText("（" + tc.first + "）概述\n实施范围。\n（" + tc.next + "）" + title + "\n核对清单。")
		if got := resolveTitleLevels(rows, p)[2]; got != tc.want {
			t.Errorf("after %q, %q level = %d, want %d", tc.first, tc.next, got, tc.want)
		}
	}
}

func TestTitleLevels_ExplicitSectionLabelsCanStandAlone(t *testing.T) {
	const name = " OAuth 2.0 跨区域认证服务的访问权限校验及故障恢复流程与完整操作说明"
	for _, tc := range []struct {
		name, section, pattern string
		lines                  []string
	}{
		{"only section", "第一节" + name, "^第[一二]节", nil},
		{"skipped section", "第3节" + name, "^第[0-9]+节", []string{"第1节授权概述", "适用范围。"}},
		{"version in heading", "第2节" + name, "^第[0-9]+节.*$", []string{"第1节授权概述", "适用范围。"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &titleChunkerParam{}
			p.Levels = [][]string{{"^第一章", tc.pattern}}
			lines := append([]string{"第一章接入指南"}, tc.lines...)
			lines = append(lines, tc.section, "确认请求成功。")
			got := resolveTitleLevels(lineRecordsFromText(strings.Join(lines, "\n")), p)
			if got[len(lines)-2] != 2 {
				t.Errorf("section %q level = %d, want 2", tc.section, got[len(lines)-2])
			}
		})
	}
}

func TestTitleLevels_NumberedPrefixIsIndependentOfRuleLength(t *testing.T) {
	const text = "1.1 准备\n检查设备。\n1.2 在安装版本 6.3 之前对跨区域服务的备用节点执行访问校验和设备完整性检查\n填写记录。"
	for _, tc := range []struct {
		name  string
		rules []string
		text  string
		level int
	}{
		{"full ordinal", []string{"^[0-9]+[.][0-9]+ "}, text, 1},
		{"full line", []string{"^[0-9]+[.][0-9]+ .*$"}, text, 1},
		{"built-in numbering", []string{"^# "}, text, 3},
		{"compact dotted numbering", []string{"^# "}, strings.NewReplacer("1.1 ", "1.1", "1.2 ", "1.2").Replace(text), 3},
		{"digit-only rule", []string{"^[0-9]+"}, "1 Overview\nFirst body.\n2\tHow to verify all the recovered records before the regional service is restarted\nSecond body.", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &titleChunkerParam{}
			p.Levels = [][]string{tc.rules}
			got := resolveTitleLevels(lineRecordsFromText(tc.text), p)
			if want := []int{tc.level, bodyLevel, tc.level, bodyLevel}; !slices.Equal(got, want) {
				t.Errorf("levels = %v, want %v", got, want)
			}
		})
	}
}

func TestTitleLevels_LiteralLabelKeepsNumbersInItsText(t *testing.T) {
	p := &titleChunkerParam{}
	p.Levels = [][]string{{"^Note "}}
	text := "Note 1. Overview\nFirst body.\nNote 9. Details of the steps required to verify that every recovered record is present\nSecond body."
	got := resolveTitleLevels(lineRecordsFromText(text), p)
	if want := []int{1, bodyLevel, 1, bodyLevel}; !slices.Equal(got, want) {
		t.Errorf("levels = %v, want %v", got, want)
	}
}

func TestTitleLevels_ProseCannotSupplyItsOwnHeadingEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, rule, first, second string
	}{
		{"numbered paragraphs", "^[0-9]+、",
			"1、值班人员在所有监控终端上传的实时数据出现持续差异时应当先记录当前告警并联系服务负责人 oncall@example.com。",
			"2、当业务系统同时在两个区域产生重复的标记之后必须保存当前的日志并上报运行负责人。"},
		{"references to the same chapter", "^第[0-9]+章",
			"第3章规定当两个服务的监控数据持续出现差异时，值班人员应当保留原始记录并上报。",
			"第3章还规定值班人员在服务恢复后应当分别检查各个系统的运行状态并附上完整证据。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &titleChunkerParam{}
			p.Levels = [][]string{{"^总则", tc.rule}}
			want := []int{1, bodyLevel, bodyLevel, bodyLevel, bodyLevel}
			for _, tag := range []string{"", "@@1\t10\t20\t30\t40##"} {
				records := lineRecordsFromText(strings.Join([]string{"总则", tc.first + tag, "详见交接单。", tc.second + tag, "详见监控台。"}, "\n"))
				if got := resolveTitleLevels(records, p); !slices.Equal(got, want) {
					t.Errorf("numbered prose levels with tag %q = %v, want %v", tag, got, want)
				}
			}
		})
	}
}
