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

package parser

import (
	"reflect"
	"testing"
)

// TestRemoveContentsTable covers the plain-text rules that HTML, DOC and DOCX
// share. It locates a TOC heading (contents/目录/目次/...), drops it, then drops
// the following entries that share a common prefix with the first TOC entry.
func TestRemoveContentsTable(t *testing.T) {
	cases := []struct {
		name  string
		items []map[string]any
		eng   bool
		want  []map[string]any
	}{
		{
			name:  "no TOC heading → unchanged",
			items: []map[string]any{{"text": "Intro"}, {"text": "Body"}},
			eng:   false,
			want:  []map[string]any{{"text": "Intro"}, {"text": "Body"}},
		},
		{
			name: "Chinese 目录 heading + first TOC entry removed",
			items: []map[string]any{
				{"text": "前言"},
				{"text": "目录"},
				{"text": "第一章 概述"},
				{"text": "第二章 方法"},
				{"text": "正文开始"},
			},
			eng: false,
			// Python remove_contents_table drops the heading and the
			// first entry after it (prefix "第一章"). Subsequent
			// entries with a different prefix ("第二章") are kept
			// because re.match("第一章", "第二章 方法") fails.
			want: []map[string]any{
				{"text": "前言"},
				{"text": "第二章 方法"},
				{"text": "正文开始"},
			},
		},
		{
			name: "multi-word Table of Contents heading + first TOC entry removed",
			items: []map[string]any{
				{"text": "Intro"},
				{"text": "Table of  Contents"},
				{"text": "Chapter 1 Overview"},
				{"text": "Chapter 2 Method"},
				{"text": "Body starts"},
			},
			eng: true,
			want: []map[string]any{
				{"text": "Intro"},
				{"text": "Chapter 2 Method"},
				{"text": "Body starts"},
			},
		},
		{
			name: "Chapter 10A is not the start of Chapter 1",
			items: []map[string]any{
				{"text": "Contents"},
				{"text": "Chapter 1 Counting 1 ... 10 ..... 1"},
				{"text": "Chapter 2 Method ..... 5"},
				{"text": "Chapter 10A Results ..... 80"},
				{"text": "Chapter 1: Counting 1 ... 10"},
				{"text": "Body starts"},
			},
			eng: true,
			want: []map[string]any{
				{"text": "Chapter 1: Counting 1 ... 10"},
				{"text": "Body starts"},
			},
		},
		{
			name: "numeric prefix collision must not consume body text",
			items: []map[string]any{
				{"text": "Contents"},
				{"text": "Chapter 1 Overview ..... 1"},
				{"text": "Chapter 10 Results ..... 80"},
				{"text": "Chapter 10.1 Details ..... 81"},
				{"text": ""},
				{"text": "Chapter 11 Index ..... 90"},
				{"text": "Chapter 10 describes values 1 ... 100"},
				{"text": "1 Overview"},
				{"text": "Important body"},
				{"text": "Chapter 1 describes the introduction"},
			},
			eng: true,
			want: []map[string]any{
				{"text": "Chapter 10 describes values 1 ... 100"},
				{"text": "1 Overview"},
				{"text": "Important body"},
				{"text": "Chapter 1 describes the introduction"},
			},
		},
		{
			name: "suffixed labels followed by a nested body heading",
			items: []map[string]any{
				{"text": "Contents"},
				{"text": "Chapter 1A Intro ..... 1"},
				{"text": "Chapter 10A Results ..... 5"},
				{"text": "Chapter 1.1 Counting 1 ... 10"},
			},
			eng:  true,
			want: []map[string]any{{"text": "Chapter 1.1 Counting 1 ... 10"}},
		},
		{
			name: "page number goes backwards after the first entry",
			items: []map[string]any{
				{"text": "Contents"},
				{"text": "Chapter 1 Overview ..... 20"},
				{"text": "Chapter 10 describes values 1 ... 10"},
			},
			eng:  true,
			want: []map[string]any{{"text": "Chapter 10 describes values 1 ... 10"}},
		},
		{
			name: "English Contents heading + first TOC entry removed",
			items: []map[string]any{
				{"text": "Intro"},
				{"text": "Contents"},
				{"text": "Chapter 1 Overview"},
				{"text": "Chapter 2 Method"},
				{"text": "Body starts"},
			},
			eng: true,
			want: []map[string]any{
				{"text": "Intro"},
				{"text": "Chapter 2 Method"},
				{"text": "Body starts"},
			},
		},
		{
			name: "目录 heading with no following entry → heading dropped only",
			items: []map[string]any{
				{"text": "前言"},
				{"text": "目录"},
			},
			eng: false,
			want: []map[string]any{
				{"text": "前言"},
			},
		},
		{
			name: "prefix-matching subsequent entries collapse non-matching gap",
			items: []map[string]any{
				{"text": "前言"},
				{"text": "目录"},
				{"text": "第一节 概述"},
				{"text": "杂项"},
				{"text": "第一节 背景"},
				{"text": "正文"},
			},
			eng: false,
			// prefix="第一节"; after dropping heading + first entry,
			// scan finds "第一节 背景" at j=2 (gap "杂项" at j=1);
			// Python deletes [i, j) = the gap, keeps the match.
			want: []map[string]any{
				{"text": "前言"},
				{"text": "第一节 背景"},
				{"text": "正文"},
			},
		},
		{
			name:  "empty input → unchanged",
			items: nil,
			eng:   false,
			want:  nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := removeContentsTable(tc.items, tc.eng)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestIsEnglishTexts classifies text as English when >80% of sampled segments
// are ASCII.
func TestIsEnglishTexts(t *testing.T) {
	cases := []struct {
		name  string
		texts []string
		want  bool
	}{
		{name: "empty", texts: nil, want: false},
		{name: "all english", texts: []string{"Chapter One", "Section Two", "Body text here"}, want: true},
		{name: "all chinese", texts: []string{"第一章 概述", "第二章 方法", "正文内容"}, want: false},
		{name: "mostly english (>80%)", texts: []string{
			"Introduction to the system", "Background and related work",
			"Methodology details", "Evaluation results", "Conclusion",
			"第一章", // single CJK line among 6 (>80% english)
		}, want: true},
		{name: "exactly 80% english", texts: []string{
			"Introduction", "Background", "Method", "Conclusion", "第一章",
		}, want: false}, // 4/5 == 80% is NOT > 80%
		{name: "mostly chinese (<80% english)", texts: []string{
			"第一章 概述", "第二章 方法", "第三章 结果", "English abstract only",
		}, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isEnglishTexts(tc.texts); got != tc.want {
				t.Errorf("isEnglishTexts(%v) = %v, want %v", tc.texts, got, tc.want)
			}
		})
	}
}

// TestRemoveTOCWordEnglishDetection verifies English content uses the 2-word
// TOC prefix, so "Chapter 2 Method" is NOT over-deleted (a 3-character prefix
// would have dropped it).
func TestRemoveTOCWordEnglishDetection(t *testing.T) {
	items := []map[string]any{
		{"text": "Intro"},
		{"text": "Contents"},
		{"text": "Chapter 1 Overview"},
		{"text": "Chapter 2 Method"},
		{"text": "Body starts"},
	}
	if !isEnglishItems(items) {
		t.Fatalf("expected isEnglishItems=true for English content")
	}
	got := removeContentsTable(items, isEnglishItems(items))
	want := []map[string]any{
		{"text": "Intro"},
		{"text": "Chapter 2 Method"},
		{"text": "Body starts"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("English TOC detection: got %v, want %v", got, want)
	}
}

// TestRemoveContentsTableKeepsMarkup pins that the HTML/DOC/DOCX contract is unchanged:
// markup markers are part of the text there, so a marked heading is not a TOC.
func TestRemoveContentsTableKeepsMarkup(t *testing.T) {
	items := []map[string]any{
		{"text": "# 目录"},
		{"text": "* 第一章 概述"},
		{"text": "正文"},
	}
	got := removeContentsTable(items, false)
	if !reflect.DeepEqual(got, items) {
		t.Errorf("got %v, want unchanged %v", got, items)
	}
}
