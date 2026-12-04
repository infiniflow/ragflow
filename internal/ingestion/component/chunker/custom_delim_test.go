package chunker

import (
	"context"
	"ragflow/internal/ingestion/component/schema"
	"slices"
	"strings"
	"testing"
)

// custom_delim_test pins the backtick-wrapped (custom) delimiter behavior of
// TokenChunker: a backtick delimiter is an explicit split instruction, not text
// to preserve, so it is DROPPED from the chunk text (mirroring Python's
// _split_text_by_pattern). Bare (non-backtick) delimiters are retained
// losslessly.
//
// Plain text/markdown/html inputs must not gain doc_type_kwd merely because a
// custom delimiter is configured: Python emits only text for those paths.
// Structured JSON inputs keep their source doc_type_kwd.

const backtickNewline = "`\n`"

func invokeTokenChunks(t *testing.T, params, input map[string]any) []map[string]any {
	t.Helper()
	c, err := NewTokenChunker(params)
	if err != nil {
		t.Fatalf("NewTokenChunker: %v", err)
	}
	out, err := c.Invoke(context.Background(), nil, input)
	if err != nil {
		t.Fatalf("Invoke: %v", err)
	}
	if msg, ok := out["_ERROR"].(string); ok && msg != "" {
		t.Fatalf("Go returned _ERROR: %s", msg)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	return chunks
}

func chunkTexts(chunks []map[string]any) []string {
	out := make([]string, 0, len(chunks))
	for _, c := range chunks {
		if s, ok := c["text"].(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// assertPlainCustomDelimiterMetadata checks the metadata contract shared by
// plain text, Markdown, and HTML custom-delimiter paths.
func assertPlainCustomDelimiterMetadata(t *testing.T, chunks []map[string]any) {
	t.Helper()
	for i, chunk := range chunks {
		if _, ok := chunk["doc_type_kwd"]; ok {
			t.Errorf("chunk[%d] must not synthesize doc_type_kwd: %v", i, chunk)
		}
	}
}

// TestCustomDelimTextNormalizesCRLF covers a custom (backtick) delimiter applied
// to a CRLF document. Python normalizes line endings before it branches
// (naive_merge replaces "\r\n" and "\r" with "\n" on every section first), so a
// "\n\n" delimiter still splits Windows text. The custom branch in Go split the
// raw text: "\r\n\r\n" never matches "\n\n", the whole document stayed one
// segment, and the chunk text kept its carriage returns.
func TestCustomDelimTextNormalizesCRLF(t *testing.T) {
	params := map[string]any{"chunk_token_size": float64(128), "delimiters": []string{"`\n\n`"}}
	input := map[string]any{
		"name": "crlf.txt", "output_format": "text",
		"text": "Alpha\r\nstill one paragraph\r\n\r\nBeta paragraph\r\n",
	}
	chunks := invokeTokenChunks(t, params, input)
	got := chunkTexts(chunks)
	want := []string{"Alpha\nstill one paragraph", "Beta paragraph"}
	if !slices.Equal(got, want) {
		t.Fatalf("chunk texts: want %q got %q", want, got)
	}
}

// TestCustomDelimCRLFDelimiterStillSplits guards the delimiter side of the same
// normalization: a delimiter that itself contains CRLF ("`\r\n\r\n`") must parse
// to its LF twin, because the document text is normalized before splitting. With
// the text normalized but the delimiter left as-is, the delimiter stopped
// matching and the whole document collapsed into one chunk — a regression the
// reviewer caught on this change.
func TestCustomDelimCRLFDelimiterStillSplits(t *testing.T) {
	params := map[string]any{"chunk_token_size": float64(128), "delimiters": []string{"`\r\n\r\n`"}}
	input := map[string]any{
		"name": "crlf.txt", "output_format": "text",
		"text": "Alpha\r\nstill one paragraph\r\n\r\nBeta paragraph\r\n",
	}
	got := chunkTexts(invokeTokenChunks(t, params, input))
	want := []string{"Alpha\nstill one paragraph", "Beta paragraph"}
	if !slices.Equal(got, want) {
		t.Fatalf("chunk texts: want %q got %q", want, got)
	}
}

// TestCustomDelimSpansTwoItemsNormalizesCRLF covers a delimiter that straddles an
// item boundary. mergeCustomDelimiterItems decides that boundary from the raw
// item text, so with CRLF items the window held "\r\n\r\n" and the "\n\n"
// delimiter never matched: the CRLF document emitted one chunk while its LF twin
// emitted two. The two twins must agree.
func TestCustomDelimSpansTwoItemsNormalizesCRLF(t *testing.T) {
	params := map[string]any{"chunk_token_size": float64(128), "delimiters": []string{"`\n\n`"}}
	mk := func(sep string) []string {
		items := []map[string]any{
			{"text": "Alpha" + sep + "still one paragraph" + sep, "doc_type_kwd": "text"},
			{"text": sep + "Beta paragraph" + sep, "doc_type_kwd": "text"},
		}
		return chunkTexts(invokeTokenChunks(t, params, map[string]any{
			"name": "d.txt", "file_type": "txt", "output_format": "json", "json": items,
		}))
	}
	lf := mk("\n")
	crlf := mk("\r\n")
	want := []string{"Alpha\nstill one paragraph", "Beta paragraph"}
	if !slices.Equal(lf, want) {
		t.Fatalf("LF twin: want %q got %q", want, lf)
	}
	if !slices.Equal(crlf, want) {
		t.Fatalf("CRLF twin: want %q got %q", want, crlf)
	}
}

// TestTokenJSONNoDelimiterKeepsItemVerbatim pins the no-delimiter JSON branch to
// the reference behavior: naive_merge_with_images does not normalize a text item
// when no delimiter is configured, so a CRLF item keeps its CR. An empty
// delimiter list is passed explicitly because the parameter defaults to ["\n"].
func TestTokenJSONNoDelimiterKeepsItemVerbatim(t *testing.T) {
	out := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": float64(128), "delimiters": []string{},
	}, map[string]any{
		"name": "t.docx", "file_type": "docx", "output_format": "json",
		"json": []map[string]any{{"text": "Alpha.\r\nBeta.", "doc_type_kwd": "text"}},
	})
	got := chunkTexts(out)
	if len(got) != 1 || got[0] != "Alpha.\r\nBeta." {
		t.Fatalf("chunks = %q, want [\"Alpha.\\r\\nBeta.\"]", got)
	}
}

// TestTokenJSONBareDelimiterNormalizesCRLF covers the bare-delimiter JSON branch:
// a "\n" delimiter splits the normalized text and the retained delimiters
// reassemble it losslessly, without carriage returns.
func TestTokenJSONBareDelimiterNormalizesCRLF(t *testing.T) {
	out := invokeTokenChunks(t, map[string]any{
		"chunk_token_size": float64(128), "delimiters": []string{"\n"},
	}, map[string]any{
		"name": "t.docx", "file_type": "docx", "output_format": "json",
		"json": []map[string]any{{"text": "Alpha.\r\nBeta.\r\nGamma.", "doc_type_kwd": "text"}},
	})
	got := chunkTexts(out)
	if len(got) != 1 || got[0] != "Alpha.\nBeta.\nGamma." {
		t.Fatalf("chunks = %q, want [\"Alpha.\\nBeta.\\nGamma.\"]", got)
	}
}

// TestCustomDelimJSONNormalizesCRLF is the JSON-path counterpart: a structured
// text item carrying CRLF must be normalized before the delimiter split, as
// naive_merge_with_images does.
func TestCustomDelimJSONNormalizesCRLF(t *testing.T) {
	params := map[string]any{"chunk_token_size": float64(128), "delimiters": []string{"`\n\n`"}}
	input := map[string]any{
		"name": "crlf.txt", "file_type": "txt", "output_format": "json",
		"json": []map[string]any{
			{"text": "Alpha\r\nstill one paragraph\r\n\r\nBeta paragraph\r\n", "doc_type_kwd": "text"},
		},
	}
	chunks := invokeTokenChunks(t, params, input)
	var got []string
	for _, c := range chunkTexts(chunks) {
		got = append(got, strings.ReplaceAll(c, "\r", ""))
	}
	// What matters here is that the CRLF document split on "\n\n" and no
	// carriage return survived; the segments themselves are trimmed.
	want := []string{"Alpha\nstill one paragraph", "Beta paragraph"}
	if !slices.Equal(got, want) {
		t.Fatalf("chunk texts: want %q got %q (raw %q)", want, got, chunkTexts(chunks))
	}
	for i, c := range chunkTexts(chunks) {
		if strings.Contains(c, "\r") {
			t.Errorf("chunk[%d] still carries CR: %q", i, c)
		}
	}
}

// TestCustomDelimTextChildrenKeepDelimiters covers primary and child splitting
// in combination: child chunks remain unstructured and every delimiter
// (primary "::" and children "--") is kept.
func TestCustomDelimTextChildrenKeepDelimiters(t *testing.T) {
	params := map[string]any{
		"chunk_token_size":    float64(128),
		"delimiters":          []string{"`::`"},
		"children_delimiters": []string{"--"},
	}
	input := map[string]any{
		"name": "t", "output_format": "text",
		"text": "alpha--beta::gamma--delta",
	}
	chunks := invokeTokenChunks(t, params, input)

	// The custom primary ("`::`") delimiter is DROPPED, so "::" vanishes from
	// the joined text; the bare children delimiter "--" is RETAINED (lossless).
	if got := joinedText(chunks); got != "alpha--betagamma--delta" {
		t.Fatalf("joined text failed: got %q", got)
	}
	want := []string{"alpha--", "beta", "gamma--", "delta"}
	if got := chunkTexts(chunks); !slices.Equal(got, want) {
		t.Fatalf("chunk texts: want %v got %v", want, got)
	}
	assertPlainCustomDelimiterMetadata(t, chunks)
}

// TestCustomDelimTextKeepsDelimiter reproduces token__text_backtick under the
// lossless contract: the backtick-newline delimiter is retained at the end of
// every segment.
func TestCustomDelimTextDropsDelimiter(t *testing.T) {
	params := map[string]any{"chunk_token_size": float64(128), "delimiters": []string{backtickNewline}}
	input := map[string]any{
		"name": "t", "output_format": "text",
		"text": "first sentence here\nsecond sentence here\nthird sentence here",
	}
	chunks := invokeTokenChunks(t, params, input)

	// The custom ("`\n`") delimiter is DROPPED, so each segment loses its
	// trailing newline.
	want := []string{"first sentence here", "second sentence here", "third sentence here"}
	if len(chunks) != len(want) {
		t.Fatalf("chunk count: want %d got %d (%v)", len(want), len(chunks), chunkTexts(chunks))
	}
	for i, w := range want {
		got := chunks[i]["text"].(string)
		if got != w {
			t.Errorf("chunk[%d] text: want %q got %q", i, w, got)
		}
	}
	assertPlainCustomDelimiterMetadata(t, chunks)
}

// TestCustomDelimJSONKeepsDelimiter reproduces token__json_backtick under the
// lossless contract: the primary (custom backtick) delimiter is kept on every
// chunk text, and the joined output reproduces the source exactly.
func TestCustomDelimJSONDropsDelimiter(t *testing.T) {
	params := map[string]any{"chunk_token_size": float64(128), "delimiters": []string{backtickNewline}}
	input := map[string]any{
		"name": "t", "output_format": "json",
		"json": []map[string]any{
			{"text": "first segment line one\nfirst segment line two", "doc_type_kwd": "text"},
			{"text": "second segment line one\nsecond segment line two", "doc_type_kwd": "text"},
		},
	}
	chunks := invokeTokenChunks(t, params, input)

	// The custom ("`\n`") delimiter is DROPPED (Python-compatible split
	// instruction), so the joined output is the bare segment texts with no
	// inter-segment newline.
	if got := joinedText(chunks); got != "first segment line onefirst segment line twosecond segment line onesecond segment line two" {
		t.Fatalf("joined text failed: got %q", got)
	}
	for i, w := 0, []string{
		"first segment line one", "first segment line two",
		"second segment line one", "second segment line two",
	}; i < len(w); i++ {
		got := chunks[i]["text"].(string)
		if got != w[i] {
			t.Errorf("chunk[%d] text: want %q got %q", i, w[i], got)
		}
	}
	for i, chunk := range chunks {
		if kd, _ := chunk["doc_type_kwd"].(string); kd != "text" {
			t.Errorf("chunk[%d] doc_type_kwd: structured JSON must keep it, want %q got %q", i, "text", kd)
		}
	}
}

// TestCustomDelimMarkdownKeepsDelimiter reproduces token__markdown_backtick
// under the lossless contract: the markdown text is split on the
// backtick-newline delimiter and every chunk keeps its delimiter, so the joined
// output reproduces the markdown source exactly.
func TestCustomDelimMarkdownDropsDelimiter(t *testing.T) {
	params := map[string]any{"chunk_token_size": float64(128), "delimiters": []string{backtickNewline}}
	input := map[string]any{
		"name": "t", "output_format": "markdown",
		"markdown": "# Title\n\nParagraph one.\n\nParagraph two.",
	}
	chunks := invokeTokenChunks(t, params, input)
	// The custom ("`\n`") delimiter is DROPPED, so the paragraphs are joined
	// with the newline separator removed.
	if got := joinedText(chunks); got != "# TitleParagraph one.Paragraph two." {
		t.Fatalf("joined text failed: got %q", got)
	}
	assertPlainCustomDelimiterMetadata(t, chunks)
}

// TestCustomDelimHTMLKeepsDelimiter reproduces token__html_backtick under the
// lossless contract.
func TestCustomDelimHTMLDropsDelimiter(t *testing.T) {
	params := map[string]any{"chunk_token_size": float64(128), "delimiters": []string{backtickNewline}}
	input := map[string]any{
		"name": "t", "output_format": "html",
		"html": "<p>one</p>\n<p>two</p>\n<p>three</p>",
	}
	chunks := invokeTokenChunks(t, params, input)
	// The custom ("`\n`") delimiter is DROPPED, so the <p> blocks are joined
	// with the newline separator removed.
	if got := joinedText(chunks); got != "<p>one</p><p>two</p><p>three</p>" {
		t.Fatalf("joined text failed: got %q", got)
	}
	assertPlainCustomDelimiterMetadata(t, chunks)
}
