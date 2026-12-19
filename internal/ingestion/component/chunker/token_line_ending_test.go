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
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

// TestTokenChunkerLineEndingParity feeds the same document with LF, CRLF and CR
// line endings and requires identical chunks. The expected chunks are spelled
// out so that "equally wrong" outputs cannot pass.
func TestTokenChunkerLineEndingParity(t *testing.T) {
	type testCase struct {
		name     string
		fileType string
		params   map[string]any
		items    []string
		want     []string
	}
	cases := []testCase{
		{
			name:     "custom delimiter inside one item",
			fileType: "eml",
			params:   map[string]any{"delimiters": []string{"`\n\n`"}},
			items:    []string{"Alpha\nstill one paragraph\n\nBeta paragraph\n"},
			want:     []string{"Alpha\nstill one paragraph", "Beta paragraph"},
		},
		{
			name:     "custom delimiter spanning two items",
			fileType: "eml",
			params:   map[string]any{"delimiters": []string{"`\n\n`"}},
			items:    []string{"Alpha\nstill one paragraph\n", "\nBeta paragraph\n"},
			want:     []string{"Alpha\nstill one paragraph", "Beta paragraph"},
		},
		{
			name:     "custom delimiter configured with CRLF",
			fileType: "eml",
			params:   map[string]any{"delimiters": []string{"`\r\n\r\n`"}},
			items:    []string{"Alpha\nstill one paragraph\n\nBeta paragraph\n"},
			want:     []string{"Alpha\nstill one paragraph", "Beta paragraph"},
		},
		{
			name:     "bare delimiter",
			fileType: "eml",
			params:   map[string]any{"delimiters": []string{"\n"}},
			items:    []string{"Alpha\nstill one paragraph\n\nBeta paragraph\n"},
			want:     []string{"Alpha\nstill one paragraph\n\nBeta paragraph\n"},
		},
		{
			name:     "children delimiter without a main delimiter",
			fileType: "eml",
			params:   map[string]any{"delimiters": []string{}, "children_delimiters": []string{"`\n\n`"}},
			items:    []string{"Alpha\nstill one paragraph\n\nBeta paragraph"},
			want:     []string{"Alpha\nstill one paragraph", "Beta paragraph"},
		},
		{
			name:     "children delimiter starting with CR in a text file",
			fileType: "txt",
			params:   map[string]any{"delimiters": []string{"\n"}, "children_delimiters": []string{"`\rX`"}},
			items:    []string{"A\nXB"},
			want:     []string{"A", "B"},
		},
	}
	// A plain-text item takes the sentence fallback only for the "\n" delimiter,
	// so every spelling of that delimiter has to reach it.
	for _, delimiter := range []string{"\n", "\r\n", "\r"} {
		cases = append(cases, testCase{
			name:     fmt.Sprintf("text file with bare delimiter %q", delimiter),
			fileType: "txt",
			params:   map[string]any{"chunk_token_size": 8, "delimiters": []any{delimiter}},
			items:    []string{"Alpha beta gamma!\nIs it? Yes it is here now"},
			want:     []string{"Alpha beta gamma!\nIs it?", " Yes it is here now"},
		})
	}
	for _, tc := range cases {
		for _, ending := range []struct{ name, newline string }{{"LF", "\n"}, {"CRLF", "\r\n"}, {"CR", "\r"}} {
			t.Run(tc.name+"/"+ending.name, func(t *testing.T) {
				items := make([]map[string]any, len(tc.items))
				for i, text := range tc.items {
					items[i] = map[string]any{
						"text":         strings.ReplaceAll(text, "\n", ending.newline),
						"doc_type_kwd": "text",
					}
				}
				got := chunkTexts(invokeTokenChunks(t, tc.params, map[string]any{
					"name": "doc." + tc.fileType, "file_type": tc.fileType, "output_format": "json", "json": items,
				}))
				if !slices.Equal(got, tc.want) {
					t.Fatalf("chunks = %q, want %q", got, tc.want)
				}
			})
		}
	}
}

// TestTokenChunkerSplitsParsedEmail covers the parser that hands CRLF text to
// the chunker in production: mail bodies use CRLF on the wire and the email
// parser keeps it.
func TestTokenChunkerSplitsParsedEmail(t *testing.T) {
	eml := strings.ReplaceAll("From: a@example.com\nTo: b@example.com\nSubject: s\nContent-Type: text/plain\n\n"+
		"Alpha\nstill one paragraph\n\nBeta paragraph\n", "\n", "\r\n")
	parsed := parser.NewEmailParser().ParseWithResult(context.Background(), "mail.eml", []byte(eml))
	if parsed.Err != nil {
		t.Fatalf("parse: %v", parsed.Err)
	}
	items := make([]map[string]any, 0, len(parsed.JSON))
	for _, item := range parsed.JSON {
		items = append(items, item.ToMap())
	}
	got := chunkTexts(invokeTokenChunks(t, map[string]any{"delimiters": []string{"`\n\n`"}}, map[string]any{
		"name": "mail.eml", "file_type": "eml", "output_format": "json", "json": items,
	}))
	if len(got) != 2 || got[0] != "Alpha\nstill one paragraph" || !strings.HasPrefix(got[1], "Beta paragraph\n") {
		t.Fatalf("chunks = %q, want the two body paragraphs split", got)
	}
	if strings.Contains(strings.Join(got, ""), "\r") {
		t.Fatalf("chunks = %q, want no carriage return", got)
	}
}

// TestTokenChunkerNewlinesKeepFigureAnchors requires an inline figure to stay
// on the same character when its paragraph loses carriage returns.
func TestTokenChunkerNewlinesKeepFigureAnchors(t *testing.T) {
	const lf = "a\nb\nc\n图d\n\nsecond\npart"
	for _, anchor := range []string{"d\n\n", "part"} {
		for _, newline := range []string{"\n", "\r\n"} {
			text := strings.ReplaceAll(lf, "\n", newline)
			prefix, _, _ := strings.Cut(text, strings.ReplaceAll(anchor, "\n", newline))
			source := &schema.ChunkDoc{DocType: "image", Image: "data:image/png;base64,AA=="}
			upstream := schema.ChunkerFromUpstream{Chunks: []schema.ChunkDoc{{
				DocType: "text",
				Text:    text,
				Figures: []schema.ChunkFigure{{Source: source, Offset: visibleLength(prefix)}},
			}}}
			component, err := NewTokenChunker(map[string]any{"delimiters": []string{"`\n\n`"}})
			if err != nil {
				t.Fatal(err)
			}
			chunker := component.(*TokenChunkerComponent)
			out := chunker.invokeJSONPayload(context.Background(), nil, upstream, compileDelimPattern(chunker.param.Delimiters), nil)

			found := false
			for _, chunk := range out["chunks"].([]map[string]any) {
				figures, _ := chunk[schema.ChunkFiguresKey].([]schema.ChunkFigure)
				for _, figure := range figures {
					found = true
					body := []rune(chunk["text"].(string))
					want := strings.TrimSpace(anchor)
					if rest := string(body[figure.Offset:]); rest != want {
						t.Errorf("newline %q: figure sits before %q, want %q", newline, rest, want)
					}
				}
			}
			if !found {
				t.Errorf("newline %q: figure lost", newline)
			}
			if upstream.Chunks[0].Text != text || upstream.Chunks[0].Figures[0].Offset != visibleLength(prefix) {
				t.Errorf("newline %q: upstream item was modified", newline)
			}
		}
	}
}

// TestNormalizeItemNewlinesFigureOffsets covers the offsets a plain count of
// line breaks gets wrong: they ignore parser tags and may exceed the text.
func TestNormalizeItemNewlinesFigureOffsets(t *testing.T) {
	const tag = "@@1\t1.0\t2.0\t3.0\t4.0##"
	items := []schema.ChunkDoc{{
		DocType: "text",
		Text:    tag + "a\r\nb\r\nc",
		Figures: []schema.ChunkFigure{{Offset: 1}, {Offset: 6}, {Offset: 99}},
	}}
	got := normalizeItemNewlines(items)[0]
	if want := tag + "a\nb\nc"; got.Text != want {
		t.Errorf("text = %q, want %q", got.Text, want)
	}
	for i, want := range []int{1, 4, 5} {
		if got.Figures[i].Offset != want {
			t.Errorf("figure %d offset = %d, want %d", i, got.Figures[i].Offset, want)
		}
	}
}

// TestTokenChunkerWithoutDelimiterKeepsText pins that nothing is rewritten when
// no delimiter will split the text.
func TestTokenChunkerWithoutDelimiterKeepsText(t *testing.T) {
	const text = "Alpha\r\nBeta"
	got := chunkTexts(invokeTokenChunks(t, map[string]any{"delimiters": []string{}}, map[string]any{
		"name": "mail.eml", "file_type": "eml", "output_format": "json",
		"json": []map[string]any{{"text": text, "doc_type_kwd": "text"}},
	}))
	if !slices.Equal(got, []string{text}) {
		t.Fatalf("chunks = %q, want [%q]", got, text)
	}
}

// TestGeneralChunkerSplitsOnCRLFDelimiter covers the General chunker, which
// always normalizes text and therefore never matched a delimiter holding CR.
func TestGeneralChunkerSplitsOnCRLFDelimiter(t *testing.T) {
	for _, newline := range []string{"\n", "\r\n"} {
		component, err := NewGeneralChunker(map[string]any{"delimiters": "`\r\n\r\n`"})
		if err != nil {
			t.Fatal(err)
		}
		out, err := component.Invoke(context.Background(), nil, map[string]any{
			"name": "doc.txt", "file_type": "txt", "output_format": "json",
			"json": []map[string]any{{"text": strings.ReplaceAll("Alpha\n\nBeta", "\n", newline), "doc_type_kwd": "text"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
		if got := chunkTexts(chunks); !slices.Equal(got, []string{"Alpha", "Beta"}) {
			t.Errorf("newline %q: chunks = %q, want [Alpha Beta]", newline, got)
		}
	}
}

// TestGeneralChunkerCRLFMatchesLF covers the two readers of unsplit text: DOCX
// record grouping and the figure anchors.
func TestGeneralChunkerCRLFMatchesLF(t *testing.T) {
	run := func(t *testing.T, delimiter, fileType string, docs []schema.ChunkDoc) []map[string]any {
		t.Helper()
		component, err := NewGeneralChunker(map[string]any{"delimiters": []string{delimiter}})
		if err != nil {
			t.Fatal(err)
		}
		out, err := component.Invoke(context.Background(), nil, map[string]any{
			"name": "doc." + fileType, "file_type": fileType, "output_format": "chunks", "chunks": docs,
		})
		if err != nil {
			t.Fatal(err)
		}
		chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
		return chunks
	}
	for _, newline := range []string{"\n", "\r\n"} {
		var records []schema.ChunkDoc
		for _, text := range []string{"\nQ one", "answer", "\nQ two", "answer two"} {
			records = append(records, schema.ChunkDoc{DocType: "text", Text: strings.ReplaceAll(text, "\n", newline)})
		}
		for _, delimiter := range []string{"`\nQ`", "`\r\nQ`"} {
			got := chunkTexts(run(t, delimiter, "docx", records))
			if want := []string{"one\nanswer", "two\nanswer two"}; !slices.Equal(got, want) {
				t.Errorf("newline %q, delimiter %q: records = %q, want %q", newline, delimiter, got, want)
			}
		}

		body := strings.ReplaceAll("l1\nl2\nl3\nend", "\n", newline)
		chunks := run(t, "`\n\n`", "txt", []schema.ChunkDoc{{
			DocType: "text",
			Text:    body + newline + newline + "second",
			Figures: []schema.ChunkFigure{{
				Source: &schema.ChunkDoc{DocType: "image", Image: "data:image/png;base64,AA=="},
				Offset: visibleLength(body),
			}},
		}})
		figures, _ := chunks[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
		if len(chunks) != 2 || len(figures) != 1 || figures[0].Offset != len("l1\nl2\nl3\nend") {
			t.Errorf("newline %q: first chunk figures = %+v of %d chunks, want one right after its text", newline, figures, len(chunks))
		}
	}
}
