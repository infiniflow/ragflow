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

package util

import (
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

func TestLatin1InCJKRun(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{"normal chinese", "【PRD】调度信息展示优化", false},
		{"normal english", "Hello World", false},
		{"chinese with spaced accent", "中文 café 学习", false},
		{"chinese with adjacent latin word", "使用café版本", false},
		{"legitimate symbol", "温度25°C，3×4÷2", false},
		{"middle dot in name", "张三·李四", false},
		{"date", "2026年10月15日", false},
		{"chromium skia single latin1", "负责Ø项工作", true},
		{"chromium skia accented", "干ç么", true},
		{"wps type3 title", "【PRD】调度信息展ç⁄”优", true},
		{"wps type3 multi-char", "千寻客æ•需求", true},
		{"wps type3 brackets", "产品æ„案", true},
		{"wps type3 currency", "占ç¤管理", true},
		{"wps type3 quote", "第ä‚个", true},
		{"wps type3 nbsp", "务æ\u00a0法", true},
		{"wps type3 yen", "记录æ¥期", true},
		{"space inserted by page text", "中ç⁄” 文", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Latin1InCJKRun(tt.text); got != tt.want {
				t.Errorf("Latin1InCJKRun(%q) = %v, want %v", tt.text, got, tt.want)
			}
		})
	}
}

func TestIsGarbledPage_ActualTextLatin1(t *testing.T) {
	clean := "正常的中文内容用于绕过最小字符数检查和扫描噪声判断正常中文内容已足够长"
	chars := make([]pdf.TextChar, 0, len([]rune(clean)))
	for _, r := range clean {
		chars = append(chars, pdf.TextChar{Text: string(r)})
	}
	if IsGarbledPage(chars) {
		t.Fatalf("clean page reported as garbled")
	}
	corrupted := append([]pdf.TextChar{}, chars...)
	corrupted[5] = pdf.TextChar{Text: "ç⁄”"}
	if !IsGarbledPage(corrupted) {
		t.Fatalf("ActualText-corrupted page not reported as garbled")
	}
}

func TestIsGarbledChar(t *testing.T) {
	tests := []struct {
		name string
		ch   string
		want bool
	}{
		{"empty", "", false},
		{"normal ascii", "A", false},
		{"normal chinese", "你", false},
		{"PUA char E000", "", true},
		{"PUA char F8FF", "", true},
		{"replacement char", "�", true},
		{"null control", "\x00", true},
		{"tab", "\t", false},
		{"newline", "\n", false},
		{"normal single byte", "z", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsGarbledChar(tt.ch)
			if got != tt.want {
				t.Errorf("IsGarbledChar(%q) = %v, want %v", tt.ch, got, tt.want)
			}
		})
	}
}

func TestIsGarbledText(t *testing.T) {
	tests := []struct {
		name      string
		text      string
		threshold float64
		want      bool
	}{
		{"empty", "", 0.5, false},
		{"normal text", "正常文本", 0.5, false},
		{"all garbled", "", 0.5, true},
		{"one garbled in many", "ABDEFGHI", 0.5, false},
		{"half garbled strict", "AB", 0.5, true},
		{"half garbled loose", "AB", 0.7, false},
		{"english text", "Hello World", 0.5, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsGarbledText(tt.text, tt.threshold)
			if got != tt.want {
				t.Errorf("IsGarbledText(%q, %v) = %v, want %v", tt.text, tt.threshold, got, tt.want)
			}
		})
	}
}

func TestHasSubsetFontPrefix(t *testing.T) {
	tests := []struct {
		name     string
		fontName string
		want     bool
	}{
		{"subset prefix", "DY1+Z1QDm1-1", true},
		{"short subset", "AB+SimSun", true},
		{"no prefix", "SimSun", false},
		{"empty", "", false},
		{"just plus", "+SimSun", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := HasSubsetFontPrefix(tt.fontName)
			if got != tt.want {
				t.Errorf("HasSubsetFontPrefix(%q) = %v, want %v", tt.fontName, got, tt.want)
			}
		})
	}
}

func TestIsGarbledByFontEncoding(t *testing.T) {
	t.Run("too few chars", func(t *testing.T) {
		chars := make([]pdf.TextChar, 10)
		if IsGarbledByFontEncoding(chars, 20) {
			t.Error("should return false when below minChars threshold")
		}
	})
	t.Run("subset font with ascii — garbled", func(t *testing.T) {
		var chars []pdf.TextChar
		for i := 0; i < 30; i++ {
			chars = append(chars, pdf.TextChar{Text: "!", FontName: "DY1+SimSun"})
		}
		chars = append(chars, pdf.TextChar{Text: "你", FontName: "DY1+SimSun"})
		if !IsGarbledByFontEncoding(chars, 20) {
			t.Error("should detect garbled font encoding")
		}
	})
	t.Run("regular CJK text — not garbled", func(t *testing.T) {
		var chars []pdf.TextChar
		for i := 0; i < 30; i++ {
			chars = append(chars, pdf.TextChar{Text: "测试文本内容", FontName: "SimSun"})
		}
		if IsGarbledByFontEncoding(chars, 20) {
			t.Error("should not flag regular CJK text as garbled")
		}
	})
	t.Run("normal English text — not garbled", func(t *testing.T) {
		var chars []pdf.TextChar
		for i := 0; i < 30; i++ {
			chars = append(chars, pdf.TextChar{Text: "Hello world text content here", FontName: "Times-Roman"})
		}
		if IsGarbledByFontEncoding(chars, 20) {
			t.Error("should not flag regular English text as garbled")
		}
	})
}
