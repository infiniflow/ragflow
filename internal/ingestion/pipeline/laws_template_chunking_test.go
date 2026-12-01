package pipeline

import (
	"slices"
	"testing"

	"ragflow/internal/ingestion/component/chunker"
	"ragflow/internal/ingestion/component/schema"
)

func TestLawsTemplateDottedSectionsKeepTheirOwnBody(t *testing.T) {
	dsl, err := LoadBuiltinDSL("laws")
	if err != nil {
		t.Fatal(err)
	}
	specs, err := ExtractAllComponentParams([]byte(dsl))
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(specs, func(s ComponentParamsSchema) bool {
		return s.ComponentName == chunker.ComponentNameTitleChunker
	})
	if i < 0 {
		t.Fatal("Laws template has no TitleChunker")
	}
	c, err := chunker.NewTitleChunker(specs[i].ParamsDefaults)
	if err != nil {
		t.Fatal(err)
	}

	const first = "1.1 Scope\nThis regulation applies to suppliers."
	const second = "1.2 Records that a supplier must retain when transferring goods to another licensed operator\nKeep the original receipt."
	out, err := c.Invoke(t.Context(), nil, map[string]any{
		"name": "regulation.txt", "text": first + "\n" + second,
	})
	if err != nil {
		t.Fatal(err)
	}
	chunks, ok := schema.ChunkCarrierToMaps(out["chunks"])
	if !ok || len(chunks) != 2 {
		t.Fatalf("expected two sections, got %#v", out)
	}
	for i, want := range []string{first + "\n", second + "\n"} {
		if got := chunks[i]["text"]; got != want {
			t.Errorf("chunk %d = %q, want %q", i, got, want)
		}
	}
}
