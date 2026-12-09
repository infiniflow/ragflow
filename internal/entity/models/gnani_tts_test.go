package models

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGnaniTimbreOptions(t *testing.T) {
	name, text := "timbre-v2.5", "hello"
	b, mt, err := gnaniSpeechBody(&name, &text, &TTSConfig{Format: "wav", Params: map[string]any{"voice": "Ambuja", "language": "hi-IN", "lang": "en-IN", "speed": 0.9, "sample_rate": 16000}})
	if err != nil {
		t.Fatal(err)
	}
	if mt != "audio/wav" || b["voice"] != "Ambuja" || b["language"] != "hi-IN" || b["speed"] != 0.9 || b["audio_config"].(map[string]any)["sample_rate"] != 16000 {
		t.Fatalf("wrong options: %v, %s", b, mt)
	}
}

func TestGnaniTimbreDispatcherLanguage(t *testing.T) {
	name, text := "timbre-v3.0", "hello"
	for _, tc := range []struct {
		params map[string]any
		want   string
	}{{nil, "auto"}, {map[string]any{"lang": "hi-IN"}, "hi-IN"}} {
		body, _, err := gnaniSpeechBody(&name, &text, &TTSConfig{Params: tc.params})
		if err != nil || body["language"] != tc.want {
			t.Fatalf("language = %v, want %q, err = %v", body["language"], tc.want, err)
		}
	}
}

func TestGnaniTimbreStream(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		name, data string
		wantErr    bool
	}{
		{"complete", "data: {\"audio\":\"/wA=\"}\n\ndata: {\"is_final\":true}\n", false},
		{"audio in final event", "data: {\"audio\":\"/wA=\",\"is_final\":true}\n\ndata: invalid after completion\n", false},
		{"final without audio", "data: {\"is_final\":true}\n", true},
		{"truncated", "data: {\"audio\":\"/wA=\"}\n", true},
		{"error", "data: {\"error\":\"synthesis failed\"}\n", true},
		{"invalid audio", "data: {\"audio\":\"!\"}\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v1/tts/sse" || r.Header.Get("X-API-Key-ID") != testAPIKey {
					t.Error("wrong endpoint or auth")
				}
				_, _ = w.Write([]byte(tc.data))
			}))
			defer s.Close()
			m := newGnaniModel(map[string]string{"default": s.URL}, URLSuffix{})
			n, txt := "timbre-v3.0", "hello"
			var audio bytes.Buffer
			done := false
			err := m.AudioSpeechWithSender(t.Context(), &n, &txt, &APIConfig{ApiKey: &testAPIKey}, nil, nil, func(chunk, _ *string) error {
				if chunk == nil {
					return errors.New("missing chunk")
				}
				if *chunk == "[DONE]" {
					done = true
				} else {
					audio.WriteString(*chunk)
				}
				return nil
			})
			if (err != nil) != tc.wantErr || done == tc.wantErr {
				t.Fatalf("done=%v err=%v", done, err)
			}
			if !tc.wantErr && !bytes.Equal(audio.Bytes(), []byte{255, 0}) {
				t.Fatal("incorrect audio bytes")
			}
		})
	}
}
