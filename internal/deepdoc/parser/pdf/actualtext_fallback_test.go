//go:build cgo

package pdf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func actualTextFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("pdfium", "testdata", "actualtext_type3.pdf"))
	if err != nil {
		t.Fatalf("read actualtext fixture: %v", err)
	}
	return data
}

func TestExtractCharsRepairsActualTextCorruption(t *testing.T) {
	data := actualTextFixture(t)
	eng, err := NewEngine(data)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	defer eng.Close()

	chars, err := eng.ExtractChars(0)
	if err != nil {
		t.Fatalf("ExtractChars: %v", err)
	}
	var text strings.Builder
	for _, c := range chars {
		text.WriteString(c.Text)
	}
	got := text.String()
	if !strings.Contains(got, "中示文") {
		t.Fatalf("ExtractChars text = %q, want it to contain %q", got, "中示文")
	}
	if strings.ContainsAny(got, "çæ") {
		t.Fatalf("ExtractChars text still contains ActualText mojibake: %q", got)
	}
}

func TestPlainTextRepairsActualTextCorruption(t *testing.T) {
	data := actualTextFixture(t)
	items, _, err := PlainText(data, [][]int{{1, 1}})
	if err != nil {
		t.Fatalf("PlainText: %v", err)
	}
	if len(items) != 1 {
		t.Fatalf("PlainText returned %d items, want 1", len(items))
	}
	got, _ := items[0]["text"].(string)
	if !strings.Contains(got, "中示文") {
		t.Fatalf("PlainText text = %q, want it to contain %q", got, "中示文")
	}
	if strings.ContainsAny(got, "çæ") {
		t.Fatalf("PlainText text still contains ActualText mojibake: %q", got)
	}
}
