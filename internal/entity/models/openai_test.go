//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package models

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func newOpenAIForTest(baseURL string) *OpenAIModel {
	return NewOpenAIModel(
		map[string]string{"default": baseURL},
		URLSuffix{
			Chat:      "chat/completions",
			Models:    "models",
			Embedding: "embeddings",
			ASR:       "audio/transcriptions",
			TTS:       "audio/speech",
		},
	)
}

func TestOpenAIConfigAdvertisedAudioModelsHaveSuffixes(t *testing.T) {
	raw, err := os.ReadFile("../../../conf/models/openai.json")
	if err != nil {
		t.Fatalf("read openai config: %v", err)
	}

	var cfg struct {
		URLSuffix URLSuffix `json:"url_suffix"`
		Models    []struct {
			Name       string   `json:"name"`
			ModelTypes []string `json:"model_types"`
		} `json:"models"`
	}
	if err = json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("unmarshal openai config: %v", err)
	}

	if cfg.URLSuffix.ASR != "audio/transcriptions" {
		t.Fatalf("ASR suffix=%q, want audio/transcriptions", cfg.URLSuffix.ASR)
	}
	if cfg.URLSuffix.TTS != "audio/speech" {
		t.Fatalf("TTS suffix=%q, want audio/speech", cfg.URLSuffix.TTS)
	}

	var hasASR, hasTTS bool
	for _, model := range cfg.Models {
		for _, modelType := range model.ModelTypes {
			if model.Name == "gpt-transcribe" && modelType == "asr" {
				hasASR = true
			}
			if model.Name == "gpt-realtime-2.1-mini" && modelType == "tts" {
				hasTTS = true
			}
		}
	}
	if !hasASR {
		t.Fatal("openai config should advertise gpt-transcribe as ASR")
	}
	if !hasTTS {
		t.Fatal("openai config should advertise gpt-realtime-2.1-mini as TTS")
	}
}

func TestOpenAITranscribeAudioPostsMultipartToAudioEndpoint(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s, want POST", r.Method)
		}
		if r.URL.Path != "/audio/transcriptions" {
			t.Errorf("path=%s, want /audio/transcriptions", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization=%q, want Bearer test-key", got)
		}
		if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "multipart/form-data") {
			t.Errorf("Content-Type=%q, want multipart/form-data", got)
		}

		if err := r.ParseMultipartForm(1024 * 1024); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}

		if got := r.FormValue("model"); got != "gpt-transcribe" {
			t.Errorf("model=%q, want gpt-transcribe", got)
		}
		if got := r.FormValue("temperature"); got != "0.2" {
			t.Errorf("temperature=%q, want 0.2", got)
		}

		languages := r.MultipartForm.Value["languages[]"]
		if len(languages) != 3 {
			t.Errorf("languages[]=%v, want 3 values", languages)
		}

		gotLanguages := map[string]bool{}
		for _, language := range languages {
			gotLanguages[language] = true
		}
		for _, want := range []string{"de", "en", "fr"} {
			if !gotLanguages[want] {
				t.Errorf("languages[]=%v, missing %q", languages, want)
			}
		}

		keywords := r.MultipartForm.Value["keywords[]"]
		if len(keywords) != 2 || keywords[0] != "RAGFlow" || keywords[1] != "OpenAI" {
			t.Errorf("keywords[]=%v, want [RAGFlow OpenAI]", keywords)
		}

		file, _, err := r.FormFile("file")
		if err != nil {
			t.Errorf("FormFile: %v", err)
			http.Error(w, "missing file", http.StatusBadRequest)
			return
		}
		defer file.Close()

		content, err := io.ReadAll(file)
		if err != nil {
			t.Errorf("read upload: %v", err)
			http.Error(w, "read upload failed", http.StatusBadRequest)
			return
		}
		if string(content) != "audio-bytes" {
			t.Errorf("file content=%q, want audio-bytes", string(content))
		}

		_ = json.NewEncoder(w).Encode(map[string]string{"text": "hello world"})
	}))
	defer srv.Close()

	audioPath := t.TempDir() + "/sample.wav"
	if err := os.WriteFile(audioPath, []byte("audio-bytes"), 0600); err != nil {
		t.Fatalf("write audio fixture: %v", err)
	}

	apiKey := "test-key"
	model := "gpt-transcribe"

	resp, err := newOpenAIForTest(srv.URL).TranscribeAudio(
		ctx,
		&model,
		&audioPath,
		&APIConfig{ApiKey: &apiKey},
		&ASRConfig{Params: map[string]interface{}{
			"temperature": 0.2,
			"language":    "de",
			"languages":   []interface{}{"en", "fr"},
			"keywords":    []interface{}{"RAGFlow", "OpenAI"},
		}},
		nil,
	)
	if err != nil {
		t.Fatalf("TranscribeAudio: %v", err)
	}
	if resp.Text != "hello world" {
		t.Fatalf("Text=%q, want hello world", resp.Text)
	}
}

func TestOpenAITranscribeAudioRejectsUnsupportedSubtitleFormats(t *testing.T) {
	withSSRFBypass(t)

	requestReceived := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestReceived = true
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer srv.Close()

	audioPath := t.TempDir() + "/sample.wav"
	if err := os.WriteFile(audioPath, []byte("audio-bytes"), 0600); err != nil {
		t.Fatalf("write audio fixture: %v", err)
	}

	apiKey := "test-key"
	model := "gpt-transcribe"

	for _, format := range []string{"srt", "vtt"} {
		t.Run(format, func(t *testing.T) {
			requestReceived = false

			_, err := newOpenAIForTest(srv.URL).TranscribeAudio(
				t.Context(),
				&model,
				&audioPath,
				&APIConfig{ApiKey: &apiKey},
				&ASRConfig{Params: map[string]interface{}{
					"response_format": format,
				}},
				nil,
			)

			if err == nil {
				t.Fatalf("expected %q response format to be rejected", format)
			}
			if !strings.Contains(err.Error(), "not supported") {
				t.Errorf("error=%q, want unsupported format error", err)
			}
			if requestReceived {
				t.Errorf("HTTP request was sent for unsupported format %q", format)
			}
		})
	}
}

func TestOpenAITranscribeAudioWithSenderStreamsDeltas(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s, want POST", r.Method)
		}
		if r.URL.Path != "/audio/transcriptions" {
			t.Errorf("path=%s, want /audio/transcriptions", r.URL.Path)
		}
		if got := r.Header.Get("Accept"); got != "text/event-stream" {
			t.Errorf("Accept=%q, want text/event-stream", got)
		}
		if err := r.ParseMultipartForm(1024 * 1024); err != nil {
			t.Errorf("ParseMultipartForm: %v", err)
			http.Error(w, "bad multipart", http.StatusBadRequest)
			return
		}
		if got := r.FormValue("stream"); got != "true" {
			t.Errorf("stream=%q, want true", got)
		}
		if got := r.FormValue("model"); got != "gpt-transcribe" {
			t.Errorf("model=%q, want gpt-transcribe", got)
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("data: {\"type\":\"transcript.text.delta\",\"delta\":\"hello\"}\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: {\"type\":\"transcript.text.delta\",\"delta\":\" world\"}\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = w.Write([]byte("data: {\"type\":\"transcript.text.done\",\"text\":\"hello world\"}\n\n"))
	}))
	defer srv.Close()

	audioPath := t.TempDir() + "/sample.wav"
	if err := os.WriteFile(audioPath, []byte("audio-bytes"), 0600); err != nil {
		t.Fatalf("write audio fixture: %v", err)
	}

	apiKey := "test-key"
	model := "gpt-transcribe"
	var chunks []string
	err := newOpenAIForTest(srv.URL).TranscribeAudioWithSender(
		ctx,
		&model,
		&audioPath,
		&APIConfig{ApiKey: &apiKey},
		nil,
		nil,
		func(content, _ *string) error {
			if content != nil {
				chunks = append(chunks, *content)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("TranscribeAudioWithSender: %v", err)
	}
	if got := strings.Join(chunks, ""); got != "hello world[DONE]" {
		t.Fatalf("streamed text=%q, want hello world[DONE]", got)
	}
}

func TestOpenAIAudioSpeechPostsJSONToAudioEndpoint(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s, want POST", r.Method)
		}
		if r.URL.Path != "/audio/speech" {
			t.Errorf("path=%s, want /audio/speech", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization=%q, want Bearer test-key", got)
		}
		if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/json") {
			t.Errorf("Content-Type=%q, want application/json", got)
		}

		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if body["model"] != "tts-1" {
			t.Errorf("model=%v, want tts-1", body["model"])
		}
		if body["input"] != "hello" {
			t.Errorf("input=%v, want hello", body["input"])
		}
		if body["voice"] != "alloy" {
			t.Errorf("voice=%v, want alloy", body["voice"])
		}
		if body["response_format"] != "wav" {
			t.Errorf("response_format=%v, want wav", body["response_format"])
		}
		if body["speed"] != 1.25 {
			t.Errorf("speed=%v, want 1.25", body["speed"])
		}

		_, _ = w.Write([]byte("audio-bytes"))
	}))
	defer srv.Close()

	apiKey := "test-key"
	model := "tts-1"
	input := "hello"
	resp, err := newOpenAIForTest(srv.URL).AudioSpeech(
		ctx,
		&model,
		&input,
		&APIConfig{ApiKey: &apiKey},
		&TTSConfig{
			Format: "wav",
			Params: map[string]interface{}{
				"voice": "alloy",
				"speed": 1.25,
			},
		},
		nil,
	)
	if err != nil {
		t.Fatalf("AudioSpeech: %v", err)
	}
	if string(resp.Audio) != "audio-bytes" {
		t.Fatalf("Audio=%q, want audio-bytes", string(resp.Audio))
	}
}

func TestOpenAIAudioSpeechRequiresVoice(t *testing.T) {
	withSSRFBypass(t)
	apiKey := "test-key"
	model := "tts-1"
	input := "hello"
	ctx := t.Context()

	_, err := newOpenAIForTest("http://unused").AudioSpeech(
		ctx,
		&model,
		&input,
		&APIConfig{ApiKey: &apiKey},
		nil,
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "voice is required") {
		t.Fatalf("err=%v, want voice is required", err)
	}
}

func TestOpenAIAudioSpeechRejectsNonStringVoice(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	apiKey := "test-key"
	model := "tts-1"
	input := "hello"

	_, err := newOpenAIForTest("http://unused").AudioSpeech(
		ctx,
		&model,
		&input,
		&APIConfig{ApiKey: &apiKey},
		&TTSConfig{Params: map[string]interface{}{"voice": 123}},
		nil,
	)
	if err == nil || !strings.Contains(err.Error(), "voice is required") {
		t.Fatalf("err=%v, want voice is required", err)
	}
}

func TestOpenAIChatWithMessagesBoundsErrorResponseBody(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, strings.Repeat("x", int(maxModelErrorBodyBytes)+1))
	}))
	defer srv.Close()

	apiKey := "test-key"
	_, err := newOpenAIForTest(srv.URL).ChatWithMessages(
		ctx,
		"gpt-4o-mini",
		[]Message{{Role: "user", Content: "hello"}},
		&APIConfig{ApiKey: &apiKey},
		nil,
		nil,
	)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "API request failed with status 502") {
		t.Fatalf("err=%v, want status 502", err)
	}
	if !strings.Contains(err.Error(), "failed to read error response") {
		t.Fatalf("err=%v, want failed to read error response", err)
	}
	if !strings.Contains(err.Error(), "response body exceeds") {
		t.Fatalf("err=%v, want response body exceeds", err)
	}
}

func TestOpenAIListModelsBoundsErrorResponseBody(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, strings.Repeat("x", int(maxModelErrorBodyBytes)+1))
	}))
	defer srv.Close()

	apiKey := "test-key"
	_, err := newOpenAIForTest(srv.URL).ListModels(ctx, &APIConfig{ApiKey: &apiKey})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "API request failed with status 502") {
		t.Fatalf("err=%v, want status 502", err)
	}
	if !strings.Contains(err.Error(), "failed to read error response") {
		t.Fatalf("err=%v, want failed to read error response", err)
	}
	if !strings.Contains(err.Error(), "response body exceeds") {
		t.Fatalf("err=%v, want response body exceeds", err)
	}
}

func TestOpenAIAudioSpeechBoundsErrorResponseBody(t *testing.T) {
	withSSRFBypass(t)
	ctx := t.Context()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, strings.Repeat("x", int(maxModelErrorBodyBytes)+1))
	}))
	defer srv.Close()

	apiKey := "test-key"
	model := "tts-1"
	input := "hello"

	_, err := newOpenAIForTest(srv.URL).AudioSpeech(
		ctx,
		&model,
		&input,
		&APIConfig{ApiKey: &apiKey},
		&TTSConfig{Params: map[string]interface{}{"voice": "alloy"}},
		nil,
	)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "failed to read error response body") {
		t.Fatalf("err=%v, want failed to read error response body", err)
	}
	if !strings.Contains(err.Error(), "response body exceeds") {
		t.Fatalf("err=%v, want response body exceeds", err)
	}
}

func openAIAudioSpeechChunks(t *testing.T, baseURL, model string, params map[string]interface{}) string {
	t.Helper()
	apiKey := "test-key"
	input := "hello"
	var chunks []string
	err := newOpenAIForTest(baseURL).AudioSpeechWithSender(
		t.Context(),
		&model,
		&input,
		&APIConfig{ApiKey: &apiKey},
		&TTSConfig{Params: params},
		nil,
		func(content, _ *string) error {
			if content != nil {
				chunks = append(chunks, *content)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("AudioSpeechWithSender: %v", err)
	}
	return strings.Join(chunks, "")
}

func TestOpenAIAudioSpeechWithSenderStreamsRawAudio(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method=%s, want POST", r.Method)
		}
		if r.URL.Path != "/audio/speech" {
			t.Errorf("path=%s, want /audio/speech", r.URL.Path)
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if body["model"] != "tts-1" {
			t.Errorf("model=%v, want tts-1", body["model"])
		}
		if body["input"] != "hello" {
			t.Errorf("input=%v, want hello", body["input"])
		}
		if body["voice"] != "alloy" {
			t.Errorf("voice=%v, want alloy", body["voice"])
		}
		if body["stream_format"] != "audio" {
			t.Errorf("stream_format=%v, want audio", body["stream_format"])
		}

		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("audio-"))
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = w.Write([]byte("bytes"))
	}))
	defer srv.Close()

	if got := openAIAudioSpeechChunks(t, srv.URL, "tts-1", map[string]interface{}{"voice": "alloy"}); got != "audio-bytes" {
		t.Fatalf("streamed audio=%q, want audio-bytes", got)
	}
}

func TestOpenAIAudioSpeechWithSenderStreamsSSEAudioDeltas(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "text/event-stream" {
			t.Errorf("Accept=%q, want text/event-stream", got)
		}
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if body["stream_format"] != "sse" {
			t.Errorf("stream_format=%v, want sse", body["stream_format"])
		}

		w.Header().Set("Content-Type", "text/event-stream")
		chunk := base64.StdEncoding.EncodeToString([]byte("audio-bytes"))
		_, _ = w.Write([]byte("data: {\"type\":\"speech.audio.delta\",\"audio\":\"" + chunk + "\"}\n\n"))
		_, _ = w.Write([]byte("data: {\"type\":\"speech.audio.done\"}\n\n"))
	}))
	defer srv.Close()

	got := openAIAudioSpeechChunks(t, srv.URL, "gpt-4o-mini-tts", map[string]interface{}{
		"voice":         "alloy",
		"stream_format": "sse",
	})
	if got != "audio-bytes" {
		t.Fatalf("streamed audio=%q, want audio-bytes", got)
	}
}

func TestOpenAIReasoningModelsRejectLegacyParameters(t *testing.T) {
	withSSRFBypass(t)
	for _, model := range []string{"gpt-5", "gpt-5-mini", "gpt-5.6-luna", "gpt-6-luna", "o1", "o3-mini", "o4-mini"} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%v", model, stream), func(t *testing.T) {
				server := newReasoningFamilyChatServer(t, func(t *testing.T, body map[string]interface{}, w http.ResponseWriter) {
					for _, key := range []string{"temperature", "top_p", "max_tokens"} {
						if _, ok := body[key]; ok {
							http.Error(w, "unsupported parameter: "+key, http.StatusBadRequest)
							return
						}
					}
					if body["max_completion_tokens"] != float64(512) {
						t.Errorf("max_completion_tokens=%v", body["max_completion_tokens"])
					}
					if stream {
						w.Header().Set("Content-Type", "text/event-stream")
						_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
					} else {
						_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"},"finish_reason":"stop"}]}`)
					}
				})
				defer server.Close()
				temperature, topP, tokens := 0.2, 0.8, 512
				runThinkingPayloadRequest(t, newOpenAIForTest(server.URL), model, stream, &ChatConfig{Temperature: &temperature, TopP: &topP, MaxTokens: &tokens})
			})
		}
	}
}

type openAIRequestCompatibilityCase struct {
	model, effort              string
	sampling, completionTokens bool
}

func assertOpenAIRequestParameters(t *testing.T, body map[string]interface{}, tc openAIRequestCompatibilityCase, tokens int) {
	t.Helper()
	for _, key := range []string{"temperature", "top_p"} {
		if _, ok := body[key]; ok != tc.sampling {
			t.Errorf("%s present=%v, want %v", key, ok, tc.sampling)
		}
	}
	tokenKey, absentKey := "max_tokens", "max_completion_tokens"
	if tc.completionTokens {
		tokenKey, absentKey = absentKey, tokenKey
	}
	if body[tokenKey] != float64(tokens) {
		t.Errorf("%s=%v, want %d", tokenKey, body[tokenKey], tokens)
	}
	if _, ok := body[absentKey]; ok {
		t.Errorf("unexpected %s", absentKey)
	}
	effort, sent := body["reasoning_effort"]
	if want := tc.effort != "" && tc.completionTokens; sent != want {
		t.Errorf("reasoning_effort present=%v, want %v", sent, want)
	}
	if sent && effort != tc.effort {
		t.Errorf("reasoning_effort=%v, want %s", effort, tc.effort)
	}
}

func TestOpenAIRequestParameterCompatibility(t *testing.T) {
	withSSRFBypass(t)
	cases := []openAIRequestCompatibilityCase{
		{"gpt-4.1-mini", "", true, false},
		{"gpt-4o-mini", "high", true, false},
		{"gpt-5.1", "", true, true},
		{"gpt-5.2", "", true, true},
		{"gpt-5.2-pro", "", false, true},
		{"gpt-5.4-mini", "", true, true},
		{"gpt-5.4-nano", "high", false, true},
		{"gpt-5.5", "", false, true},
		{"gpt-5.6-luna", "none", true, true},
		{"gpt-6-luna", "none", true, true},
		{"gpt-5.2", "high", false, true},
		{"gpt-5-chat-latest", "", true, true},
		{"gpt-5.1-chat-latest", "", true, true},
		{"gpt-5-mini-2025-08-07", "", false, true},
		{"o3-mini-2025-01-31", "", false, true},
		{"qwen3-8b", "", true, false},
		{"gpt-50-custom", "", true, false},
		{"o10-custom", "", true, false},
	}
	for _, tc := range cases {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s/stream=%v", tc.model, tc.effort, stream), func(t *testing.T) {
				bodies := make(chan map[string]interface{}, 1)
				server := newThinkingPayloadServer(t, bodies)
				defer server.Close()
				temperature, topP, tokens := 0.2, 0.8, 512
				cfg := &ChatConfig{Temperature: &temperature, TopP: &topP, MaxTokens: &tokens}
				if tc.effort != "" {
					cfg.Effort = &tc.effort
				}
				runThinkingPayloadRequest(t, newOpenAIForTest(server.URL), tc.model, stream, cfg)
				body := <-bodies
				assertOpenAIRequestParameters(t, body, tc, tokens)
				if *cfg.Temperature != temperature || *cfg.TopP != topP || *cfg.MaxTokens != tokens {
					t.Error("request changed caller config")
				}
			})
		}
	}
}

func TestOpenAIRequestWithoutConfigOmitsOptionalParameters(t *testing.T) {
	for _, model := range []string{"gpt-5", "gpt-5.6-luna", "gpt-6-luna", "o4-mini", "gpt-4o-mini"} {
		for _, cfg := range []*ChatConfig{nil, {}} {
			body := buildOpenAIRequestBody(cfg, model, []Message{{Role: "user", Content: "hello"}}, false)
			for _, key := range []string{"temperature", "top_p", "max_tokens", "max_completion_tokens", "reasoning_effort"} {
				if _, ok := body[key]; ok {
					t.Errorf("%s: unexpected %s", model, key)
				}
			}
		}
	}
}
