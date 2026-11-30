package chunker

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestTokenCustomCrossItemDelimiter(t *testing.T) {
	for _, tc := range []struct {
		delimiter string
		items     []string
	}{
		{"\n\n", []string{"A\n", "\nB"}},
		{".*\n[]", []string{"A.*", "[]B"}},
		{"段\n落", []string{"A段", "落B"}},
		{"\n", []string{"A ", " B"}},
		{"#", []string{"A", "#", "B"}},
		{"\n\n", []string{"A\n", "\n", "B"}},
	} {
		t.Run(tc.delimiter+strings.Join(tc.items, "|"), func(t *testing.T) {
			var items []map[string]any
			for _, text := range tc.items {
				items = append(items, map[string]any{"text": text, "doc_type_kwd": "text"})
			}
			params := map[string]any{"delimiters": []string{"`" + tc.delimiter + "`"}}
			got := chunkTexts(invokeTokenChunks(t, params, map[string]any{"name": "a.docx", "output_format": "json", "json": items}))
			want := []string{"A", "B"}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %q want %q", got, want)
			}
		})
	}
}

func TestTokenCustomBoundaryBeforeInternalDelimiter(t *testing.T) {
	params := map[string]any{"delimiters": []string{"`a\na`"}}
	got := chunkTexts(invokeTokenChunks(t, params, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{{"text": "Xa", "doc_type_kwd": "text"}, {"text": "a\naY", "doc_type_kwd": "text"}}}))
	want := chunkTexts(invokeTokenChunks(t, params, map[string]any{"name": "a.txt", "output_format": "text", "text": "Xa\na\naY"}))
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestTokenCustomMergedMetadata(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		first := map[string]any{"text": "A", "doc_type_kwd": "text"}
		if conflict {
			first["page_number"] = 1
		}
		got := invokeTokenChunks(t, map[string]any{"delimiters": []string{"`#`"}}, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{first, {"text": "B", "doc_type_kwd": "text", "page_number": 2, "source": "second"}}})
		if conflict {
			if len(got) != 2 {
				t.Fatalf("conflicting pages merged: %v", got)
			}
		} else {
			if len(got) != 1 || got[0]["source"] != "second" || got[0]["page_number"] == nil {
				t.Fatalf("metadata lost: %v", got)
			}
		}
	}
}

func TestTokenCustomWhitespaceAndTokenParity(t *testing.T) {
	params := map[string]any{"delimiters": []string{"`#`"}}
	for _, text := range []string{" A # B ", " # # ", " A "} {
		jsonChunks := invokeTokenChunks(t, params, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{{"text": text, "doc_type_kwd": "text"}}})
		textChunks := invokeTokenChunks(t, params, map[string]any{"name": "a.txt", "output_format": "text", "text": text})
		if !reflect.DeepEqual(chunkTexts(jsonChunks), chunkTexts(textChunks)) {
			t.Fatalf("text mismatch: %v / %v", jsonChunks, textChunks)
		}
		for _, chunk := range jsonChunks {
			if fmt.Sprint(chunk["tk_nums"]) != fmt.Sprint(tokenizeStr(chunk["text"].(string))) {
				t.Fatalf("stale token count: %v", chunk)
			}
		}
	}
}

func TestTokenCustomDelimiterOnlyAndMedia(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{"delimiters": []string{"`#`"}}, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{
		{"text": "#", "doc_type_kwd": "text"},
		{"text": "A", "doc_type_kwd": "text", "_pdf_positions": [][]int{{1, 0, 10, 0, 10}}},
		{"text": "B", "doc_type_kwd": "text"},
		{"text": "image", "doc_type_kwd": "image", "img_id": "image-id"},
		{"text": "C", "doc_type_kwd": "text"},
	}})
	if want := []string{"A\nB", "image", "C"}; !reflect.DeepEqual(chunkTexts(chunks), want) {
		t.Fatalf("chunks: %v", chunks)
	}
	if chunks[0]["_pdf_positions"] == nil || chunks[1]["img_id"] != "image-id" {
		t.Fatalf("source metadata lost: %v", chunks)
	}
}

func TestTokenCustomEmptyDelimiter(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{"delimiters": []string{"``"}}, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{{"text": "A", "doc_type_kwd": "text"}}})
	if !reflect.DeepEqual(chunkTexts(chunks), []string{"A"}) {
		t.Fatalf("chunks: %v", chunks)
	}
}

func TestTokenCustomBlankTextPreservesMedia(t *testing.T) {
	chunks := invokeTokenChunks(t, map[string]any{"delimiters": []string{"`#`"}}, map[string]any{"name": "a.docx", "output_format": "json", "json": []map[string]any{{"text": " ", "doc_type_kwd": "text", "img_id": "image-id"}}})
	if len(chunks) != 1 || chunks[0]["img_id"] != "image-id" {
		t.Fatalf("media lost: %v", chunks)
	}
}
