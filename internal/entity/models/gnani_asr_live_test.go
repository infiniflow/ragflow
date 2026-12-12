//go:build manual

package models

import (
	"os"
	"strings"
	"testing"
)

// Supply a spoken WAV or MP3. A recording over 30 seconds also exercises Batch.
func TestGnaniLivePrisma(t *testing.T) {
	file := os.Getenv("GNANI_TEST_AUDIO")
	if file == "" {
		t.Skip("set GNANI_TEST_AUDIO to a recording with speech")
	}
	m, c := gnaniLive(t)
	for _, name := range []string{"prisma-v3.0", "prisma-v2.5"} {
		t.Run(name, func(t *testing.T) {
			resp, err := m.TranscribeAudio(t.Context(), &name, &file, c, &ASRConfig{Params: map[string]any{"language_code": "en-IN"}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(resp.Text) == "" {
				t.Fatal("missing transcript")
			}
			t.Logf("received %d characters", len([]rune(resp.Text)))
		})
	}
}
