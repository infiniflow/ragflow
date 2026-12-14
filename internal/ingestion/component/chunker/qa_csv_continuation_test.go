package chunker

import (
	"context"
	"testing"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/parser/parser"
)

// TestCSVQAOneCellContinuationKeepsPairs covers a comma-, semicolon-, pipe- or
// tab-delimited CSV whose middle record is a single continuation cell. The
// parser must still detect the real separator instead of emitting a one-column
// table; the QA chunker then folds the continuation into the previous answer
// while keeping the following question attached to its own source row.
func TestCSVQAOneCellContinuationKeepsPairs(t *testing.T) {
	for _, tc := range []struct {
		name string
		sep  string
	}{
		{"comma", ","},
		{"semicolon", ";"},
		{"pipe", "|"},
		{"tab", "\t"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := "q1" + tc.sep + "a1\ncontinued\nq2" + tc.sep + "a2\n"
			res := parser.NewCSVParser().ParseWithResult(context.Background(), "qa.csv", []byte(data))
			if res.Err != nil {
				t.Fatalf("ParseWithResult: %v", res.Err)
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
			chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
			if !ok || len(chunks) != 2 {
				t.Fatalf("chunks = %#v, want the two complete Q&A pairs", out["chunks"])
			}
			if got, _ := chunks[0]["text"].(string); got != "Question: q1\tAnswer: a1\ncontinued" {
				t.Errorf("first chunk = %q, want the continuation folded into its answer", got)
			}
			if got, _ := chunks[1]["text"].(string); got != "Question: q2\tAnswer: a2" {
				t.Errorf("second chunk = %q", got)
			}
			top, _ := chunks[1]["top_int"].([]any)
			if len(top) != 1 || top[0] != float64(2) {
				t.Errorf("second chunk top_int = %v, want [2] (third source row)", chunks[1]["top_int"])
			}
		})
	}
}
