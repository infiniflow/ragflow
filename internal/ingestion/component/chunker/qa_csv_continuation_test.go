package chunker

import (
	"strings"
	"testing"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

func parseCSVQA(t *testing.T, input string) []map[string]any {
	t.Helper()
	res := parser.NewCSVParser().ParseWithResult(t.Context(), "qa.csv", []byte(input))
	if res.Err != nil {
		t.Fatal(res.Err)
	}

	comp, err := NewQAChunker(map[string]any{"lang": "english"})
	if err != nil {
		t.Fatal(err)
	}
	out, err := comp.Invoke(t.Context(), nil, map[string]any{
		"name":          "qa.csv",
		"file_type":     "csv",
		"output_format": "json",
		"json":          res.JSON,
	})
	if err != nil {
		t.Fatal(err)
	}
	chunks, _ := schema.ChunkCarrierToMaps(out["chunks"])
	return chunks
}

func TestCSVQAContinuationDoesNotHideTheDelimiter(t *testing.T) {
	for _, sep := range []string{",", ";", "\t", "|"} {
		input := strings.ReplaceAll("q1,a1\ncontinued\nq2,a2\nunanswered,\n", ",", sep)
		chunks := parseCSVQA(t, input)
		if len(chunks) != 2 || chunks[0]["text"] != "Question: q1\tAnswer: a1\ncontinued" ||
			chunks[1]["text"] != "Question: q2\tAnswer: a2" {
			t.Errorf("delimiter %q: expected two pairs with a continuation on the first, got %#v", sep, chunks)
			continue
		}
		// The continuation contributes to the answer but still occupies a source row.
		top, ok := chunks[1]["top_int"].([]any)
		if !ok || len(top) != 1 || top[0] != float64(2) {
			t.Errorf("delimiter %q: second question top_int = %#v, want [2]", sep, chunks[1]["top_int"])
		}
	}
}
