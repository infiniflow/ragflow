package knowledge_compile

import (
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/entity"
)

// SetError bounds the stored diagnostic to 4000 bytes. The cut must fall
// between characters so error_msg stays valid UTF-8 for multi-byte text.
func TestSQLSchedulerSetErrorCutsOnCharacterBoundary(t *testing.T) {
	s := newSQLTestScheduler(t)
	if err := s.db.Create(&entity.KnowledgeCompileDataset{
		DatasetID:  "kb",
		TenantID:   "tenant",
		ClaimToken: "token",
	}).Error; err != nil {
		t.Fatal(err)
	}

	stored := func(t *testing.T) string {
		t.Helper()
		var row entity.KnowledgeCompileDataset
		if err := s.db.Where("dataset_id = ?", "kb").First(&row).Error; err != nil {
			t.Fatal(err)
		}
		return row.ErrorMsg
	}

	// 4000 is not a multiple of 3, so byte 4000 lands inside a 3-byte character.
	if err := s.SetError(t.Context(), "kb", "token", strings.Repeat("错", 2000)); err != nil {
		t.Fatal(err)
	}
	got := stored(t)
	if !utf8.ValidString(got) {
		t.Fatalf("error_msg is not valid UTF-8: ends in %q", got[len(got)-6:])
	}
	if len(got) > 4000 {
		t.Fatalf("error_msg is %d bytes, want at most 4000", len(got))
	}
	if want := strings.Repeat("错", 1333); got != want {
		t.Fatalf("error_msg has %d characters, want 1333", utf8.RuneCountInString(got))
	}

	if err := s.SetError(t.Context(), "kb", "token", strings.Repeat("a", 5000)); err != nil {
		t.Fatal(err)
	}
	if got := stored(t); got != strings.Repeat("a", 4000) {
		t.Fatalf("ASCII bound changed: %d bytes", len(got))
	}
}
