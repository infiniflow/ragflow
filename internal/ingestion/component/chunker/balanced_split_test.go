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
	"reflect"
	"strings"
	"testing"
)

func TestSplitByDelim_BalancedEnclosures(t *testing.T) {
	pat := compileDelimPattern([]string{"\n", "!", "?", ";", "。", "；", "！", "？"})

	cases := []struct {
		name string
		text string
		want []string
	}{
		{
			name: "chinese parens with semicolons",
			text: "执行数据同步（如超时；网络中断；配额不足）。下一步检查日志。",
			want: []string{
				"执行数据同步（如超时；网络中断；配额不足）。",
				"下一步检查日志。",
			},
		},
		{
			name: "ascii parens and nested brackets",
			text: "Check inputs (e.g., mode A; mode B [default; strict]). Continue.",
			want: []string{
				"Check inputs (e.g., mode A; mode B [default; strict]). Continue.",
			},
		},
		{
			name: "directional quotes keep full quotation intact",
			text: "系统提示：“连接超时；请重试！”。随后自动断开。",
			want: []string{
				"系统提示：“连接超时；请重试！”。",
				"随后自动断开。",
			},
		},
		{
			name: "unclosed opener does not swallow later sentences",
			text: "（注：此处漏写右括号。第一句；第二句。",
			want: []string{
				"（注：此处漏写右括号。",
				"第一句；",
				"第二句。",
			},
		},
		{
			name: "unclosed opener resets at blank line",
			text: "（未闭合段落\n\n第一句。第二句（保留；内部）。第三句。",
			want: []string{
				"（未闭合段落\n",
				"\n",
				"第一句。",
				"第二句（保留；内部）。",
				"第三句。",
			},
		},
		{
			name: "directional single quotes ignore word-internal curly apostrophe",
			text: "Note: ‘It’s ready; try again!’ Next.",
			want: []string{
				"Note: ‘It’s ready; try again!’ Next.",
			},
		},
		{
			name: "directional single quotes adjacent to Han characters remain closed",
			text: "提示‘甲；乙’然后继续。",
			want: []string{
				"提示‘甲；乙’然后继续。",
			},
		},
		{
			name: "ascii apostrophes do not suppress splits",
			text: "It's ready; user's config loaded! Done.",
			want: []string{
				"It's ready;",
				" user's config loaded!",
				" Done.",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := splitByDelim(tc.text, pat, true)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("splitByDelim(%q) =\n got: %#v\nwant: %#v", tc.text, got, tc.want)
			}
			if reconstructed := strings.Join(got, ""); reconstructed != tc.text {
				t.Fatalf("lossless reconstruction failed: got %q, want %q", reconstructed, tc.text)
			}
		})
	}
}

func TestSplitByDelim_CustomDropModeIgnoresEnclosures(t *testing.T) {
	pat := compileDelimPattern([]string{"`###`"})
	got := splitByDelim("(left###right)", pat, false)
	want := []string{"(left", "right)"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("custom delimiter split = %#v, want %#v", got, want)
	}
}

func TestGeneralChunker_PreservesParentheticalSemicolonClauses(t *testing.T) {
	const src = "系统支持多种常见文档格式（包括 PDF 文件；Word 文档；Excel 表格；Markdown 笔记）。记录解析结果并导出日志。"
	component, err := NewGeneralChunker(map[string]any{
		"chunk_token_size": 16,
		"delimiters":       []string{"\n", "!", "?", ";", "。", "；", "！", "？"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := component.Invoke(t.Context(), nil, map[string]any{
		"name":          "guide.docx",
		"file_type":     "docx",
		"output_format": "json",
		"json":          []map[string]any{{"text": src, "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	texts := outputTexts(t, out)
	if len(texts) != 2 {
		t.Fatalf("got %d chunks %#v, want 2 sentence-level chunks", len(texts), texts)
	}
	if texts[0] != "系统支持多种常见文档格式（包括 PDF 文件；Word 文档；Excel 表格；Markdown 笔记）。" {
		t.Errorf("chunk[0] broke parenthetical clause: %q", texts[0])
	}
	if texts[1] != "记录解析结果并导出日志。" {
		t.Errorf("chunk[1] = %q", texts[1])
	}
	if strings.Join(texts, "") != src {
		t.Fatalf("reconstructed text mismatch: %q", strings.Join(texts, ""))
	}
}

func TestTitleSentenceSplit_PreservesBalancedEnclosures(t *testing.T) {
	const src = "See Annex A (Rev. 1; Section 2. Details apply). Next sentence."
	got := titleSentenceSplit(src)
	want := []string{
		"See Annex A (Rev. 1; Section 2. Details apply). ",
		"Next sentence.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("titleSentenceSplit = %#v, want %#v", got, want)
	}
}

func TestTokenChunker_PreservesParentheticalClauseAcrossSplit(t *testing.T) {
	const prefix = "开始执行批处理任务并初始化系统配置参数与连接池设置，确保各项依赖服务状态正常可用。"
	const middle = "支持常见格式（包括 PDF 文件；Word 文档；Excel 表格；Markdown 笔记）。"
	const suffix = "记录解析结果并导出日志。"
	const src = prefix + middle + suffix

	chunks := driveChunker(t, map[string]any{
		"chunk_token_size": float64(45),
		"delimiters":       []string{"\n", "!", "?", ";", "。", "；", "！", "？"},
	}, map[string]any{
		"name":          "rules.txt",
		"output_format": "json",
		"json":          []map[string]any{{"text": src, "doc_type_kwd": "text"}},
	})
	if got := joinChunks(chunks); got != src {
		t.Fatalf("lossless reconstruction failed: got %q, want %q", got, src)
	}
	foundIntact := false
	for _, ck := range chunks {
		text, _ := ck["text"].(string)
		if strings.Contains(text, middle) {
			foundIntact = true
			break
		}
	}
	if !foundIntact {
		gotTexts := make([]string, len(chunks))
		for i, ck := range chunks {
			gotTexts[i], _ = ck["text"].(string)
		}
		t.Fatalf("TokenChunker split inside parenthetical clause: %#v", gotTexts)
	}
}

func TestGeneralChunker_CustomChildrenDelimiterIgnoresEnclosures(t *testing.T) {
	component, err := NewGeneralChunker(map[string]any{
		"chunk_token_size":    512,
		"delimiters":          []string{},
		"children_delimiters": []string{"`###`"},
	})
	if err != nil {
		t.Fatal(err)
	}
	out, err := component.Invoke(t.Context(), nil, map[string]any{
		"name":          "guide.txt",
		"file_type":     "txt",
		"output_format": "json",
		"json":          []map[string]any{{"text": "(left###right)", "doc_type_kwd": "text"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	texts := outputTexts(t, out)
	want := []string{"(left###", "right)"}
	if !reflect.DeepEqual(texts, want) {
		t.Fatalf("custom children_delimiters chunks = %#v, want %#v", texts, want)
	}
}

func TestFindBalancedSplitIndices_LinearOnUnmatchedClosers(t *testing.T) {
	pat := compileDelimPattern([]string{";"})
	text := strings.Repeat("[", 40000) + strings.Repeat(")", 40000) + ";"
	idxs := findBalancedSplitIndices(text, pat)
	if len(idxs) != 1 || idxs[0][0] != len(text)-1 {
		t.Fatalf("got %v, want single trailing semicolon match", idxs)
	}
}
