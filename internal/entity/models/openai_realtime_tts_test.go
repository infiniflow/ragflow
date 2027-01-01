//
//  Copyright 2027 The InfiniFlow Authors. All Rights Reserved.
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
	"context"
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func realtimeServer(t *testing.T, requests chan<- map[string]any, events ...map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/realtime" || r.URL.Query().Get("model") != "gpt-realtime-2.1-mini" {
			t.Errorf("url=%s, want /realtime?model=gpt-realtime-2.1-mini", r.URL)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization=%q, want Bearer test-key", got)
		}
		upgrader := websocket.Upgrader{}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer conn.Close()
		for created := false; !created; {
			var request map[string]any
			if err := conn.ReadJSON(&request); err != nil {
				t.Errorf("read request: %v", err)
				return
			}
			created = request["type"] == "response.create"
			if requests != nil {
				requests <- request
			}
		}
		for _, event := range events {
			if err := conn.WriteJSON(event); err != nil {
				return
			}
		}
		// Hold the connection until the client closes it.
		_, _, _ = conn.ReadMessage()
	}))
	t.Cleanup(srv.Close)
	return srv
}

func audioDelta(pcm string) map[string]any {
	return map[string]any{"type": "response.output_audio.delta", "delta": base64.StdEncoding.EncodeToString([]byte(pcm))}
}

func responseDone(status string) map[string]any {
	return map[string]any{"type": "response.done", "response": map[string]any{"status": status}}
}

func realtimeSpeechCall(ctx context.Context, srv *httptest.Server, config *TTSConfig) (*TTSResponse, error) {
	model := "gpt-realtime-2.1-mini"
	text := "hello"
	key := "test-key"
	driver := NewOpenAIModel(map[string]string{"default": srv.URL}, URLSuffix{TTS: "audio/speech"})
	return driver.AudioSpeech(ctx, &model, &text, &APIConfig{ApiKey: &key}, config, nil)
}

func voiceConfig(format string) *TTSConfig {
	return &TTSConfig{Format: format, Params: map[string]interface{}{"voice": "marin", "speed": 1.25}}
}

func TestOpenAIRealtimeTTSReturnsWAV(t *testing.T) {
	withSSRFBypass(t)
	requests := make(chan map[string]any, 2)
	srv := realtimeServer(t, requests,
		map[string]any{"type": "session.updated"},
		map[string]any{"type": "response.created"},
		audioDelta("ab"), audioDelta("cd"), responseDone("completed"))

	got, err := realtimeSpeechCall(t.Context(), srv, voiceConfig("mp3"))
	if err != nil {
		t.Fatalf("AudioSpeech: %v", err)
	}
	if got.MediaType != "audio/wav" {
		t.Errorf("MediaType=%q, want audio/wav", got.MediaType)
	}
	if len(got.Audio) != 48 || string(got.Audio[:4]) != "RIFF" || string(got.Audio[44:]) != "abcd" {
		t.Fatalf("audio=%q, want a 44-byte header and abcd", got.Audio)
	}
	if size := binary.LittleEndian.Uint32(got.Audio[40:44]); size != 4 {
		t.Errorf("data size=%d, want 4", size)
	}

	update := <-requests
	if update["type"] != "session.update" {
		t.Fatalf("first event=%v, want session.update", update)
	}
	session := update["session"].(map[string]any)
	speed := session["audio"].(map[string]any)["output"].(map[string]any)["speed"]
	if session["type"] != "realtime" || speed != 1.25 {
		t.Errorf("session=%v, want a realtime session with speed 1.25", session)
	}

	response := (<-requests)["response"].(map[string]any)
	output := response["audio"].(map[string]any)["output"].(map[string]any)
	if output["voice"] != "marin" {
		t.Errorf("output=%v, want voice marin", output)
	}
	if _, ok := output["speed"]; ok {
		t.Errorf("output=%v, want no speed: response.create does not accept it", output)
	}
	if response["conversation"] != "none" || !strings.HasPrefix(response["instructions"].(string), openAIRealtimeReadAloud) {
		t.Errorf("response=%v, want an out-of-band read-aloud request", response)
	}
	content := response["input"].([]any)[0].(map[string]any)["content"].([]any)[0].(map[string]any)
	if content["text"] != "hello" {
		t.Errorf("text=%v, want hello", content["text"])
	}
}

func TestOpenAIRealtimeTTSReturnsRawPCM(t *testing.T) {
	withSSRFBypass(t)
	srv := realtimeServer(t, nil, audioDelta("ab"), responseDone("completed"))

	got, err := realtimeSpeechCall(t.Context(), srv, voiceConfig("pcm"))
	if err != nil {
		t.Fatalf("AudioSpeech: %v", err)
	}
	if got.MediaType != "audio/pcm" || string(got.Audio) != "ab" {
		t.Fatalf("got %q %q, want audio/pcm ab", got.MediaType, got.Audio)
	}
}

func TestOpenAIRealtimeTTSStream(t *testing.T) {
	withSSRFBypass(t)
	for format, want := range map[string][]string{"pcm": {"ab", "cd"}, "wav": {string(pcm16MonoWAV([]byte("abcd"), openAIRealtimeSampleRate))}} {
		srv := realtimeServer(t, nil, audioDelta("ab"), audioDelta("cd"), responseDone("completed"))
		model, text, key := "gpt-realtime-2.1-mini", "hello", "test-key"
		driver := NewOpenAIModel(map[string]string{"default": srv.URL}, URLSuffix{TTS: "audio/speech"})
		var chunks []string
		err := driver.AudioSpeechWithSender(t.Context(), &model, &text, &APIConfig{ApiKey: &key}, voiceConfig(format), nil, func(chunk, _ *string) error {
			chunks = append(chunks, *chunk)
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if strings.Join(chunks, "|") != strings.Join(want, "|") {
			t.Errorf("%s: chunks=%q, want %q", format, chunks, want)
		}
	}
}

func TestOpenAIRealtimeTTSErrors(t *testing.T) {
	withSSRFBypass(t)
	cases := map[string]struct {
		events []map[string]any
		want   string
	}{
		"error event":    {[]map[string]any{{"type": "error", "error": map[string]any{"message": "invalid voice"}}}, "invalid voice"},
		"cut short":      {[]map[string]any{audioDelta("ab"), responseDone("incomplete")}, "response incomplete"},
		"no audio":       {[]map[string]any{responseDone("completed")}, "no audio"},
		"never finishes": {[]map[string]any{audioDelta("ab")}, "context deadline exceeded"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := realtimeServer(t, nil, tc.events...)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			_, err := realtimeSpeechCall(ctx, srv, voiceConfig("mp3"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err=%v, want %q", err, tc.want)
			}
		})
	}
}

func TestOpenAIRealtimeTTSRequiresVoice(t *testing.T) {
	withSSRFBypass(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	_, err := realtimeSpeechCall(t.Context(), srv, &TTSConfig{Format: "mp3"})
	if err == nil || !strings.Contains(err.Error(), "voice is required") {
		t.Fatalf("err=%v, want voice is required", err)
	}
}
