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

func TestLatin1InCJKRun(t *testing.T) {
	t.Run("ActualText corruption — detected", func(t *testing.T) {
		// Issue #22469: pdf_oxide re-encodes /ActualText through the current
		// font, replacing common Han characters with Latin-1 letters.
		corrupted := "谢国良是干ç么的，谢国良主要负责Ø项工作，日常负责ä务管理。"
		if !Latin1InCJKRun(corrupted) {
			t.Error("Latin-1 letters inside a CJK run should be detected")
		}
	})
	t.Run("single hit suffices", func(t *testing.T) {
		if !Latin1InCJKRun("一ç人") {
			t.Error("a single sandwiched Latin-1 char is certain evidence and should be detected")
		}
	})
	t.Run("mixed-script Latin words — not detected", func(t *testing.T) {
		// Accented Latin letters in legitimate Latin words adjacent to CJK
		// are fine: the corrupted char must sit INSIDE a Han run.
		for _, s := range []string{
			"中文 café 学习",
			" naïve 海报",
			"使用 Größe 版本",
			"vis-à-vis 模式",
		} {
			if Latin1InCJKRun(s) {
				t.Errorf("legitimate mixed-script text flagged: %q", s)
			}
		}
	})
	t.Run("CJK-adjacent math signs — not detected", func(t *testing.T) {
		// ° ± × ÷ are not letters, so they never trigger detection.
		for _, s := range []string{
			"温度 25°C 今天",
			"面积 3×4 米",
			"误差 5÷2 米",
			"偏差 ±1 米",
			"角度 90° 范围",
		} {
			if Latin1InCJKRun(s) {
				t.Errorf("legitimate sign flagged: %q", s)
			}
		}
	})
	t.Run("legitimate CJK separators — not detected", func(t *testing.T) {
		// The interpunct (间隔号), NBSP and soft hyphen are legitimate between
		// two CJK characters and must not route clean pages to OCR.
		for _, s := range []string{
			"迈克尔·乔丹",
			"让·保罗",
			"北京·上海",
			"中文 排版",
			"中文­排版",
		} {
			if Latin1InCJKRun(s) {
				t.Errorf("legitimate separator flagged: %q", s)
			}
		}
	})
	t.Run("plain CJK and pure Latin — not detected", func(t *testing.T) {
		for _, s := range []string{
			"谢国良是干什么的",
			"a completely english page about nothing in particular",
			"café crème und Größe",
			"",
		} {
			if Latin1InCJKRun(s) {
				t.Errorf("clean text flagged: %q", s)
			}
		}
	})
	t.Run("run boundaries — not detected", func(t *testing.T) {
		// A Latin-1 char at the very start/end, or with only one CJK
		// neighbour, lacks the sandwich shape.
		for _, s := range []string{
			"ç中文",  // no left neighbour
			"中文ç",  // no right neighbour
			"中aç文", // Latin letter on the left breaks the run
			"中ça文", // Latin letter on the right breaks the run
		} {
			if Latin1InCJKRun(s) {
				t.Errorf("non-sandwich shape flagged: %q", s)
			}
		}
	})
}

func TestIsGarbledPageLatin1InCJKRun(t *testing.T) {
	// A page whose text layer carries the #22469 corruption must be routed
	// to OCR, including when OcrCanRepresent would otherwise keep it (the
	// recogniser alphabet covers Latin+CJK, so the coverage gate passes).
	corrupted := "谢国良是干ç么的，负责ä务管理。"
	var chars []pdf.TextChar
	for _, r := range corrupted {
		chars = append(chars, pdf.TextChar{Text: string(r), FontName: "SimSun"})
	}
	// Pad to the 20-char page minimum with clean CJK context.
	for len(chars) < 25 {
		chars = append(chars, pdf.TextChar{Text: "测", FontName: "SimSun"})
	}
	if !IsGarbledPage(chars) {
		t.Error("page with Latin-1-inside-CJK corruption should be flagged garbled")
	}

	// The same page without corruption stays clean.
	var clean []pdf.TextChar
	for _, r := range "谢国良是干什么的，负责事务管理，日常巡检设备运行状态并记录日志。" {
		clean = append(clean, pdf.TextChar{Text: string(r), FontName: "SimSun"})
	}
	for len(clean) < 25 {
		clean = append(clean, pdf.TextChar{Text: "测", FontName: "SimSun"})
	}
	if IsGarbledPage(clean) {
		t.Error("clean CJK page should not be flagged garbled")
	}
}
