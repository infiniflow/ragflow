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
	"strings"
	"testing"
)

func TestTokenize_KeepsAccentedLatinWordsWhole(t *testing.T) {
	prepareCloseRaceTest(t)
	if err := Init(smallPoolConfig()); err != nil {
		t.Fatalf("Failed to initialize pool: %v", err)
	}
	defer Close()

	tests := []struct {
		lang  string
		input string
		want  string
	}{
		{"Vietnamese", "tôi đang học tiếng Việt", "tôi đang học tiếng việt"},
		// Upper case gives the same tokens, so it matches a query that went
		// through strings.ToLower.
		{"Vietnamese", "TÔI ĐANG HỌC TIẾNG VIỆT", "tôi đang học tiếng việt"},
		{"Vietnamese", "ĐƯỜNG PHỐ HÀ NỘI", "đường phố hà nội"},
		// Vietnamese has no Snowball stemmer and runs with the English one,
		// which must leave accented words alone: "ngày" (day) and "ngài" (sir)
		// are different words.
		{"Vietnamese", "ngày ngài", "ngày ngài"},
		{"Vietnamese", "thư ƠN ƯỚC", "thư ơn ước"},
		{"English", "naïve café Łódź știință", "naïve café łódź știință"},
		{"English", "中文 tiếng việt 学习", "中文 tiếng việt 学习"},
		// A language's own stemmer sees the whole word.
		{"French", "résumés cafés ÉQUIPE", "résum caf équip"},
		{"German", "Häuser Straße", "haus strass"},
		{"Portuguese", "ações", "açõ"},
	}
	for _, tt := range tests {
		got, err := New(tt.lang).Tokenize(tt.input)
		if err != nil {
			t.Fatalf("Tokenize(%s, %q) unexpected error: %v", tt.lang, tt.input, err)
		}
		if got != tt.want {
			t.Errorf("Tokenize(%s, %q) = %q, want %q", tt.lang, tt.input, got, tt.want)
		}
	}

	fine, err := New("Vietnamese").FineGrainedTokenize("中文 ngày 学习")
	if err != nil {
		t.Fatalf("FineGrainedTokenize unexpected error: %v", err)
	}
	if want := "中文 ngày 学习"; fine != want {
		t.Errorf("FineGrainedTokenize = %q, want %q", fine, want)
	}

	tokens, err := New("Vietnamese").TokenizeWithPosition("NGÀY")
	if err != nil {
		t.Fatalf("TokenizeWithPosition unexpected error: %v", err)
	}
	if len(tokens) != 1 || tokens[0].Text != "ngày" || tokens[0].Offset != 0 || tokens[0].EndOffset != 5 {
		t.Errorf("TokenizeWithPosition(NGÀY) = %v, want one token ngày at [0, 5)", tokens)
	}
}

// Analyzers are pooled: a language without a stemmer must not inherit the
// stemmer, or the diacritics folding, of the language served before it.
func TestTokenize_LanguageWithoutStemmerResetsAnalyzerState(t *testing.T) {
	prepareCloseRaceTest(t)
	if err := Init(smallPoolConfig()); err != nil {
		t.Fatalf("Failed to initialize pool: %v", err)
	}
	defer Close()

	const input = "bữa sáng running dogs"
	for _, previous := range []string{"Hungarian", "Finnish", "Czech"} {
		if _, err := New(previous).Tokenize(input); err != nil {
			t.Fatalf("Tokenize(%s) unexpected error: %v", previous, err)
		}
		got, err := New("Vietnamese").Tokenize(input)
		if err != nil {
			t.Fatalf("Tokenize(Vietnamese) unexpected error: %v", err)
		}
		if want := "bữa sáng run dog"; got != want {
			t.Errorf("Tokenize(Vietnamese) after %s = %q, want %q", previous, got, want)
		}
	}
}

// Queries are lower-cased with strings.ToLower before they are tokenized, and
// documents are not, so upper- and lower-case spellings must give the same
// tokens. The analyzer alone splits a word at "İ" and never folds the letter.
func TestTokenize_FoldsDottedCapitalI(t *testing.T) {
	prepareCloseRaceTest(t)
	if err := Init(smallPoolConfig()); err != nil {
		t.Fatalf("Failed to initialize pool: %v", err)
	}
	defer Close()

	tests := []struct {
		lang  string
		input string
		want  string
	}{
		{"English", "İstanbul İZMİR", "istanbul izmir"},
		{"English", "ŞİRKET İzin Politikası", "şirket izin politikası"},
		{"Turkish", "İstanbul İZMİR", "istanbul izmir"},
		// The stemmer gets the whole word: şirket, şirketi and ŞİRKETİ match.
		{"Turkish", "ŞİRKET ŞİRKETİ", "şirket şirket"},
		// Decomposed form, as in macOS file names.
		{"English", "I\u0307zmir", "izmir"},
		// Only the dotted capital is folded here; "ı" stays a letter of its own.
		{"English", "ışık", "ışık"},
	}
	for _, tt := range tests {
		// The document spelling, then the same text as a query.
		for _, input := range []string{tt.input, strings.ToLower(tt.input)} {
			got, err := New(tt.lang).Tokenize(input)
			if err != nil {
				t.Fatalf("Tokenize(%s, %q) unexpected error: %v", tt.lang, input, err)
			}
			if got != tt.want {
				t.Errorf("Tokenize(%s, %+q) = %q, want %q", tt.lang, input, got, tt.want)
			}
		}
	}
}
