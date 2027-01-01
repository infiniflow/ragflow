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
	"testing"

	"ragflow/internal/ingestion/component"
	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/media"
	"ragflow/internal/parser/parser"
	"ragflow/internal/utility"
)

func markdownQARows(t *testing.T, mode, source string) []map[string]any {
	t.Helper()
	ctx := media.WithCache(t.Context(), &chunkerMediaCache{})
	if mode == schema.ImageReferences {
		ctx = parser.WithInlineImages(ctx)
	}
	p, _, err := parser.GetParser(utility.FileTypeMarkdown, nil)
	if err != nil {
		t.Fatal(err)
	}
	result := p.ParseWithResult(ctx, "manual.md", []byte(source))
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	c, err := NewQAChunker(map[string]any{schema.ImageStrategyKey: mode, "lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	ctx = component.WithImageUploadRun(ctx, &component.ImageUploadRun{})
	out, err := c.Invoke(ctx, nil, map[string]any{"name": "manual.md", "file_type": "md", "json": result.JSON})
	if err != nil {
		t.Fatal(err)
	}
	return outputChunks(t, out)
}

func checkMarkdownQAPair(t *testing.T, mode, source, want string, offset int) {
	t.Helper()
	rows := markdownQARows(t, mode, source)
	if len(rows) != 1 || rows[0]["text"] != want {
		t.Fatalf("want one pair %q, got %v", want, rows)
	}
	figs, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
	if offset < 0 {
		if rows[0]["media_ref"] != nil || len(figs) != 0 {
			t.Errorf("unexpected media on plain text: %v", rows)
		}
		return
	}
	if mode == schema.ImageStandard {
		if rows[0]["media_ref"] == nil {
			t.Error("lost Markdown media")
		}
		return
	}
	if len(figs) != 1 || figs[0].Offset != offset || figs[0].Source.Text != "diagram" {
		t.Errorf("expected one diagram at %d, got %+v", offset, figs)
	}
}

func TestQAChunkerMarkdownImageParagraphs(t *testing.T) {
	const image = "![diagram](data:image/png;base64," + pngBase64 + ")"
	for _, mode := range []string{schema.ImageStandard, schema.ImageReferences} {
		for _, tc := range []struct {
			name, source, want string
			offset             int
		}{
			{"question", "Q: Look " + image + "\n\nA: Yes", "Question: Look\tAnswer: Yes", len("Question: Look")},
			{"question with comma", "Q: Look, here " + image + "\n\nA: Yes", "Question: Look, here\tAnswer: Yes", len("Question: Look, here")},
			{"answer", "Q: Look\n\nA: Yes " + image, "Question: Look\tAnswer: Yes", len("Question: Look\tAnswer: Yes")},
			{"answer label only", "Q: Look\nA: " + image + "\nYes", "Question: Look\tAnswer: Yes", len("Question: Look\tAnswer: ")},
			{"question label only", "Q: " + image + "\nLook\nA: Yes", "Question: Look\tAnswer: Yes", len("Question: ")},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				checkMarkdownQAPair(t, mode, tc.source, tc.want, tc.offset)
			})
		}
	}
}

func TestQAChunkerMarkdownImageFallback(t *testing.T) {
	const good = "![good](data:image/png;base64," + pngBase64 + ")"
	const bad = "![bad](data:image/png;base64,!)"
	for _, tc := range []struct {
		name, images, question string
		resolved               int
	}{
		{"later failure", good + " " + bad, "Look  bad", 1},
		{"first failure", bad + " " + good, "Look bad", 1},
		{"both resolved", good + " " + good, "Look", 2},
		{"neither resolved", bad + " " + bad, "Look bad bad", 0},
	} {
		for _, mode := range []string{schema.ImageStandard, schema.ImageReferences} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				rows := markdownQARows(t, mode, "Q: Look "+tc.images+"\n\nA: Yes")
				want := "Question: " + tc.question + "\tAnswer: Yes"
				if len(rows) != 1 || rows[0]["text"] != want {
					t.Fatalf("want %q, got %v", want, rows)
				}
				if mode == schema.ImageStandard {
					if (rows[0]["media_ref"] != nil) != (tc.resolved > 0) {
						t.Errorf("unexpected Standard image: %v", rows)
					}
					return
				}
				figs, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
				if len(figs) != tc.resolved {
					t.Errorf("got %d images, want %d", len(figs), tc.resolved)
				}
			})
		}
	}
}

func TestQAChunkerMarkdownSharedParagraph(t *testing.T) {
	const image = "![diagram](data:image/png;base64," + pngBase64 + ")"
	for owner, source := range []string{
		"Q: First\n\nA: One " + image + "\nQ: Second\n\nA: Two",
		"Q: First\n\nA: One\nQ: Second " + image + "\n\nA: Two",
	} {
		rows := markdownQARows(t, schema.ImageStandard, source)
		if len(rows) != 2 || rows[0]["text"] != "Question: First\tAnswer: One" || rows[1]["text"] != "Question: Second\tAnswer: Two" {
			t.Fatalf("unexpected pairs: %v", rows)
		}
		if rows[owner]["media_ref"] == nil || rows[1-owner]["media_ref"] != nil {
			t.Errorf("only pair %d should carry the image: %v", owner, rows)
		}
	}
}

func TestQAChunkerMarkdownHeadings(t *testing.T) {
	const image = "![diagram](data:image/png;base64," + pngBase64 + ")"
	const question = "Question: What is shown?"
	const pair = question + "\tAnswer: A circuit."
	for _, mode := range []string{schema.ImageStandard, schema.ImageReferences} {
		for _, tc := range []struct {
			name, source, want string
			offset             int
		}{
			{"plain", "# Q: What is shown?\n\nA: A circuit.", pair, -1},
			{"question", "# Q: What is shown? " + image + "\n\nA: A circuit.", pair, len(question)},
			{"answer", "Q: What is shown?\n\n## A: A circuit. " + image, pair, len(pair)},
			{"inline", "### Q: What " + image + "is shown?\n\nA: A circuit.", pair, len("Question: What ")},
			{"continuation", "Q: What is shown?\n\n## Detail " + image + "\n\nA: A circuit.", question + "\n## Detail\tAnswer: A circuit.", len(question + "\n## Detail")},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				checkMarkdownQAPair(t, mode, tc.source, tc.want, tc.offset)
			})
		}
	}
}

func TestQAChunkerMarkdownFigureCaption(t *testing.T) {
	const image = "![Q: caption](data:image/png;base64," + pngBase64 + ")"
	for _, mode := range []string{schema.ImageStandard, schema.ImageReferences} {
		for _, caption := range []string{image, "# " + image} {
			rows := markdownQARows(t, mode, "Q: Look\n\n"+caption+"\n\nA: Yes")
			if len(rows) != 1 || rows[0]["text"] != "Question: Look\tAnswer: Yes" {
				t.Errorf("%s: a standalone caption changed the pair: %v", mode, rows)
			}
		}
	}
}

func TestQAChunkerMarkdownImageOnlyLine(t *testing.T) {
	const image = "![diagram](data:image/png;base64," + pngBase64 + ")"
	const prefix = "Question: First?\tAnswer: Start"
	rows := markdownQARows(t, schema.ImageReferences, "Q: First?\nA: Start\n"+image+"\nYes")
	if len(rows) != 1 || rows[0]["text"] != prefix+"\nYes" {
		t.Fatalf("image-only line changed the answer: %v", rows)
	}
	figs, _ := rows[0][schema.ChunkFiguresKey].([]schema.ChunkFigure)
	if len(figs) != 1 || figs[0].Offset != len(prefix) {
		t.Fatalf("expected a single image after Start, got %+v", figs)
	}
	rows = markdownQARows(t, schema.ImageReferences, "Q: Unanswered?\nA: "+image)
	if len(rows) != 1 || rows[0]["doc_type_kwd"] != "image" {
		t.Fatalf("incomplete pair must leave the image standalone: %v", rows)
	}
}
