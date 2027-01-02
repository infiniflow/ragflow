package cli

import (
	"testing"
)

// A valueless -o/--output must be rejected instead of silently consuming
// the next token (which loses an argument) or being ignored.
func TestParseArgsCommandModeRejectsValuelessOutput(t *testing.T) {
	if _, err := ParseArgs([]string{"LIST DATASETS", "-o"}); err == nil {
		t.Fatalf("expected an error for -o without a value, got none")
	} else if err.Error() != "-o requires an output format" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseArgsAPIRejectsValuelessOutput(t *testing.T) {
	_, err := ParseArgs([]string{"--api", "LIST DATASETS", "-o"})
	if err == nil {
		t.Fatalf("expected an error for -o without a value, got none")
	}
	if err.Error() != "-o requires an output format" {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := ParseArgs([]string{"--api", "-o", "--host", "127.0.0.1:9380", "LIST DATASETS"}); err == nil {
		t.Fatalf("expected an error for -o followed by a flag, got none")
	} else if err.Error() != "-o requires an output format" {
		t.Fatalf("unexpected error: %v", err)
	}
}
