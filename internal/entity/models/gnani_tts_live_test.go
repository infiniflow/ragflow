//go:build manual

package models

import (
	"bytes"
	"testing"
)

func TestGnaniLiveTimbre(t *testing.T) {
	m, c := gnaniLive(t)
	for _, n := range []string{"timbre-v3.0", "timbre-v2.5"} {
		t.Run(n, func(t *testing.T) {
			text := "The train to Delhi leaves the station at seven in the morning."
			cfg := &TTSConfig{Format: "wav", Params: map[string]any{"language": "en-IN", "sample_rate": 16000}}
			r, err := m.AudioSpeech(t.Context(), &n, &text, c, cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Audio) <= 44 || string(r.Audio[:4]) != "RIFF" || r.MediaType != "audio/wav" {
				t.Fatal("missing WAV audio")
			}
			var audio bytes.Buffer
			err = m.AudioSpeechWithSender(t.Context(), &n, &text, c, cfg, nil, func(chunk, _ *string) error {
				if chunk != nil && *chunk != "[DONE]" {
					audio.WriteString(*chunk)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if audio.Len() <= 44 || !bytes.HasPrefix(audio.Bytes(), []byte("RIFF")) {
				t.Fatal("invalid streamed WAV")
			}
		})
	}
}
