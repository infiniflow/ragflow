package models

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestGnaniPrisma(t *testing.T) {
	withSSRFBypass(t)
	file := filepath.Join(t.TempDir(), "silence.wav")
	if err := os.WriteFile(file, []byte("RIFF\x10\x00\x00\x00WAVEfmt "), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, model, language string }{
		{"prisma-v3.0", "prisma-v3.0", "indic-auto"},
		{"prisma-v2.5", "", "en-IN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/stt/v3" || r.Header.Get("X-API-Key-ID") != testAPIKey {
					t.Error("wrong endpoint or authentication")
				}
				if err := r.ParseMultipartForm(1 << 20); err != nil {
					t.Error(err)
					return
				}
				if r.FormValue("language_code") != tc.language || r.FormValue("model") != tc.model || (tc.model == "" && r.MultipartForm.Value["model"] != nil) {
					t.Errorf("form=%v", r.MultipartForm.Value)
				}
				if len(r.MultipartForm.File["audio_file"]) != 1 {
					t.Error("missing audio")
				}
				fmt.Fprint(w, `{"success":true,"transcript":""}`)
			}))
			defer s.Close()
			m := gnaniCatalogDriver(t).NewInstance(map[string]string{"default": s.URL})
			resp, err := m.TranscribeAudio(t.Context(), &tc.name, &file, &APIConfig{ApiKey: &testAPIKey}, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if resp.Text != "" {
				t.Fatal("silence must be preserved")
			}
		})
	}
}

func TestGnaniPrismaBatch(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	var server *httptest.Server
	server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if path == "/signed" {
			if r.Header.Get("X-API-Key-ID") != "" {
				t.Error("sent Gnani key to storage")
			}
			fmt.Fprint(w, `{"full_transcript":"long recording"}`)
			return
		}
		if r.Header.Get("X-API-Key-ID") != testAPIKey {
			t.Error("missing Gnani key")
		}
		switch path {
		case "/stt/v3":
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"type":"MAX_AUDIO_DURATION_EXCEEDED"}}`)
		case "/stt/v3/batch/jobs":
			if r.FormValue("config") != `{"language_code":"en-IN","model":"prisma-v2.5"}` {
				t.Error("invalid batch config")
			}
			fmt.Fprintf(w, `{"job_id":%q,"status":"CREATED"}`, id)
		case "/stt/v3/batch/jobs/" + id + "/start":
			fmt.Fprint(w, `{"status":"COMPLETED"}`)
		case "/stt/v3/batch/jobs/" + id + "/files":
			fmt.Fprintf(w, `{"data":[{"transcript_url":%q}]}`, server.URL+"/signed")
		default:
			t.Errorf("unexpected URL %v", path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m := newGnaniModel(map[string]string{"default": server.URL}, URLSuffix{ASR: "stt/v3"})
	m.baseModel.httpClient = server.Client()
	file := filepath.Join(t.TempDir(), "test.wav")
	if err := os.WriteFile(file, []byte("RIFF\x10\x00\x00\x00WAVEfmt "), 0600); err != nil {
		t.Fatal(err)
	}
	name := "prisma-v2.5"
	resp, err := m.TranscribeAudio(t.Context(), &name, &file, &APIConfig{ApiKey: &testAPIKey}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Text != "long recording" {
		t.Fatal(resp.Text)
	}
}
