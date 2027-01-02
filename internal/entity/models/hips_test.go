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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

var hipsSpec = compatibleProviderSpec{
	name: "hips", configFile: "hips.json", chatModel: "glm-5.4",
	construct: registerDriver(NewHIPSModel),
	// Trimmed entries of the model list. The pinned copy, the image model and
	// the model the key may not call are left out of the listing.
	modelList: `{"object":"list","data":[
		{"id":"qwen3.8-27b","hips":{"task":"chat","modality":{"input":["text","image"],"output":["text"]},
		 "context_length":262144,"max_output_tokens":32768,"tool_calls":{"state":"validated"},"pinned_ids":["qwen3.8-27b-1"]}},
		{"id":"qwen3.8-27b-1","hips":{"task":"chat","modality":{"input":["text","image"],"output":["text"]},
		 "context_length":262144,"max_output_tokens":32768,"tool_calls":{"state":"validated"},"pinned_ids":["qwen3.8-27b-1"]}},
		{"id":"new-embedder","hips":{"task":"embedding","modality":null,"context_length":8192}},
		{"id":"kokoro-82m","hips":{"task":"speech","modality":null}},
		{"id":"voxtral-mini-3b-2507","hips":{"task":"transcription","modality":null}},
		{"id":"flux-1.1-pro","hips":{"task":"image_generation","modality":null}},
		{"id":"closed-model","hips":{"task":"chat","modality":{"input":["text"],"output":["text"]},"allowed":false}}
	]}`,
	wantModels: []ListModelResponse{
		{
			Name: "qwen3.8-27b", ContextLength: ptr(262144), MaxOutput: ptr(32768),
			ModelTypes: []string{modelTypeChat, modelTypeVision}, Features: []string{FeatureTools}, FeaturesDeclared: true,
		},
		{Name: "new-embedder", ContextLength: ptr(8192), ModelTypes: []string{modelTypeEmbedding}},
		{Name: "kokoro-82m", ModelTypes: []string{modelTypeTTS}},
		{Name: "voxtral-mini-3b-2507", ModelTypes: []string{modelTypeASR}},
	},
}

func TestHIPSProvider(t *testing.T) {
	testCompatibleProvider(t, hipsSpec)
}

func TestHIPSChatLeavesOutDoSample(t *testing.T) {
	gateway := newCompatibleGateway(t, hipsSpec)
	for _, stream := range []bool{false, true} {
		body := gateway.sentChatBody(t, "glm-5.4", &ChatConfig{DoSample: ptr(true), Temperature: ptr(0.5)}, stream)
		if _, sent := body["do_sample"]; sent {
			t.Errorf("stream=%t sent do_sample: %v", stream, body)
		}
		if body["temperature"] != 0.5 {
			t.Errorf("stream=%t temperature=%v", stream, body["temperature"])
		}
	}
}

func TestHIPSChatJSONMode(t *testing.T) {
	gateway := newCompatibleGateway(t, hipsSpec)
	for _, tc := range []struct {
		model string
		sent  bool
	}{
		{model: "glm-5.4", sent: true},
		{model: "gpt-oss-120b", sent: false},
	} {
		for _, stream := range []bool{false, true} {
			body := gateway.sentChatBody(t, tc.model, &ChatConfig{JSONMode: ptr(true)}, stream)
			if _, sent := body["response_format"]; sent != tc.sent {
				t.Errorf("%s stream=%t: %v", tc.model, stream, body)
			}
		}
	}
}

func TestHIPSSpeechVoice(t *testing.T) {
	withSSRFBypass(t)
	var sent map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent = nil
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decode speech payload: %v", err)
		}
		_, _ = w.Write([]byte("audio"))
	}))
	defer srv.Close()

	model := NewHIPSModel(map[string]string{"default": srv.URL}, URLSuffix{TTS: "audio/speech"})
	name, text := "kokoro-82m", "hello"
	for _, tc := range []struct {
		params map[string]any
		voice  any
	}{
		{params: nil, voice: nil},
		{params: map[string]any{"voice": "af_heart", "lang": "en"}, voice: "af_heart"},
	} {
		config := &TTSConfig{Format: "mp3", Params: tc.params}
		if _, err := model.AudioSpeech(t.Context(), &name, &text, &APIConfig{ApiKey: &testAPIKey}, config, nil); err != nil {
			t.Fatal(err)
		}
		if sent["voice"] != tc.voice || sent["response_format"] != "mp3" || sent["model"] != name || sent["input"] != text {
			t.Errorf("params=%v sent %v", tc.params, sent)
		}
		if _, ok := sent["lang"]; ok {
			t.Errorf("params=%v sent lang: %v", tc.params, sent)
		}
	}
}
