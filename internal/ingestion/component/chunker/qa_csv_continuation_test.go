package chunker

import (
	"encoding/json"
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
		name   string
		data   string
		answer string
		second string
	}{
		{"comma", "q1,a1\ncontinued\nq2,a2\n", "a1\ncontinued", "a2"},
		{"semicolon", "q1;a1\ncontinued\nq2;a2\n", "a1\ncontinued", "a2"},
		{"pipe", "q1|a1\ncontinued\nq2|a2\n", "a1\ncontinued", "a2"},
		{"tab", "q1\ta1\ncontinued\nq2\ta2\n", "a1\ncontinued", "a2"},
		{"embedded semicolons", "q1,a1;x;y\ncontinued\nq2,a2;x;y\n", "a1;x;y\ncontinued", "a2;x;y"},
		{"consistent embedded semicolons", "q1,a1;x;y\ncontinued;x;y\nq2,a2;x;y\n", "a1;x;y\ncontinued;x;y", "a2;x;y"},
		{"embedded commas", "q1;a1,x,y\ncontinued\nq2;a2,x,y\n", "a1,x,y\ncontinued", "a2,x,y"},
		{"empty answer", "q1,a1\nempty question,\nq2,a2\n", "a1", "a2"},
		{"trailing empty column", "q1,a1,\nempty question,,\nq2,a2,\n", "a1", "a2"},
		{"trailing empty column with continuation", "q1;a1;\ncontinued\nq2;a2;\n", "a1\ncontinued", "a2"},
		{"wider row retains its text", "q1,a1\nextra,part,three\nq2,a2\n", "a1\nextra,part,three", "a2"},
		{"quoted multiline", "q1,\"a1\nmore\"\ncontinued\nq2,a2\n", "a1\nmore\ncontinued", "a2"},
	} {
		for _, qaMode := range []bool{false, true} {
			if !qaMode && (tc.name == "consistent embedded semicolons" || tc.name == "embedded commas" || tc.name == "embedded semicolons") {
				continue // Explicit QA mode can disambiguate competing separators.
			}
			mode := "standalone"
			if qaMode {
				mode = "qa mode"
			}
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				p := parser.NewCSVParser()
				p.QAPairs = qaMode
				res := p.ParseWithResult(t.Context(), "qa.csv", []byte(tc.data))
				if res.Err != nil {
					t.Fatalf("ParseWithResult: %v", res.Err)
				}

				wire, err := json.Marshal(res.JSON)
				if err != nil {
					t.Fatal(err)
				}
				var items []schema.ChunkDoc
				if err := json.Unmarshal(wire, &items); err != nil {
					t.Fatal(err)
				}

				comp, err := NewQAChunker(map[string]any{"lang": "english"})
				if err != nil {
					t.Fatal(err)
				}
				out, err := comp.Invoke(t.Context(), nil, map[string]any{
					"name":          "qa.csv",
					"file_type":     "csv",
					"output_format": "json",
					"json":          items,
				})
				if err != nil {
					t.Fatal(err)
				}
				chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
				if !ok || len(chunks) != 2 {
					t.Fatalf("chunks = %#v, want the two complete Q&A pairs", out["chunks"])
				}
				if got, _ := chunks[0]["text"].(string); got != "Question: q1\tAnswer: "+tc.answer {
					t.Errorf("first chunk = %q, want the continuation folded into its answer", got)
				}
				if got, _ := chunks[1]["text"].(string); got != "Question: q2\tAnswer: "+tc.second {
					t.Errorf("second chunk = %q", got)
				}
				top, _ := chunks[1]["top_int"].([]any)
				if len(top) != 1 || top[0] != float64(2) {
					t.Errorf("second chunk top_int = %v, want [2] (third source row)", chunks[1]["top_int"])
				}
			})
		}
	}
}
