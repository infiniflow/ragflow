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
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// joinURL keeps a single API version segment when the base URL the user pasted
// already carries the one the provider's url_suffix adds. MiniMax is the
// motivating case: suffix "v1/text/chatcompletion_v2" over a base URL that
// OpenAI-compatible habits make people fill in as "https://api.minimaxi.com/v1"
// would otherwise request /v1/v1/text/chatcompletion_v2.
func TestJoinURL(t *testing.T) {
	cases := []struct {
		name    string
		base    string
		suffix  string
		want    string
		comment string
	}{
		{"versionless base", "https://api.minimaxi.com", "v1/text/chatcompletion_v2", "https://api.minimaxi.com/v1/text/chatcompletion_v2", "conf default: base has no version"},
		{"base carries v1", "https://api.minimaxi.com/v1", "v1/text/chatcompletion_v2", "https://api.minimaxi.com/v1/text/chatcompletion_v2", "the bug: base duplicated the suffix's version"},
		{"trailing slashes", "https://api.minimaxi.com/v1/", "v1/text/chatcompletion_v2", "https://api.minimaxi.com/v1/text/chatcompletion_v2", ""},
		{"leading slash on suffix", "https://api.minimaxi.com/v1", "/v1/text/chatcompletion_v2", "https://api.minimaxi.com/v1/text/chatcompletion_v2", ""},
		{"whitespace", " https://api.minimaxi.com/v1/ ", " v1/text/chatcompletion_v2 ", "https://api.minimaxi.com/v1/text/chatcompletion_v2", ""},
		{"different versions kept", "https://host/v1", "v2/chat", "https://host/v1/v2/chat", "only an identical version segment is dropped"},
		{"openai style untouched", "https://api.openai.com/v1", "chat/completions", "https://api.openai.com/v1/chat/completions", "suffix without a version must not lose the base's /v1"},
		{"non version segment kept", "https://host/api", "api/x", "https://host/api/api/x", "only version segments are deduplicated"},
		{"version-like host kept", "http://v1:8080", "v1/chat", "http://v1:8080/v1/chat", "host name is not a path segment"},
		{"empty base", "", "v1/models", "v1/models", ""},
		{"empty suffix", "https://api.minimaxi.com/v1", "", "https://api.minimaxi.com/v1", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := joinURL(tc.base, tc.suffix); got != tc.want {
				t.Errorf("joinURL(%q, %q)=%q, want %q %s", tc.base, tc.suffix, got, tc.want, tc.comment)
			}
		})
	}
}

func TestBaseModelEndpointURLUsesConfiguredBase(t *testing.T) {
	base := BaseModel{BaseURL: map[string]string{"default": "https://api.minimaxi.com"}}
	defaultURL, err := base.EndpointURL(nil, "v1/text/chatcompletion_v2")
	if err != nil {
		t.Fatalf("EndpointURL: %v", err)
	}
	if defaultURL != "https://api.minimaxi.com/v1/text/chatcompletion_v2" {
		t.Errorf("EndpointURL(nil)=%q, want conf base joined with suffix", defaultURL)
	}

	apiKey := "key"
	userURL, err := base.EndpointURL(&APIConfig{BaseURL: ptr("https://api.minimax.io/v1"), ApiKey: &apiKey}, "v1/text/chatcompletion_v2")
	if err != nil {
		t.Fatalf("EndpointURL: %v", err)
	}
	if userURL != "https://api.minimax.io/v1/text/chatcompletion_v2" {
		t.Errorf("EndpointURL(user base)=%q, want the user base without a duplicated version", userURL)
	}
}

// fetchModelList returns the entries of "data". A missing URL suffix, a refused
// key and an answer without a list are errors.
func TestFetchModelList(t *testing.T) {
	cases := []struct {
		name    string
		suffix  string
		status  int
		answer  string
		want    []string
		wantErr string
	}{
		{"list", " /models/ ", http.StatusOK, `{"data":[{"id":"a"},{"id":"b"}]}`, []string{"a", "b"}, ""},
		{"empty list", "models", http.StatusOK, `{"data":[]}`, nil, ""},
		{"no suffix", " / ", http.StatusOK, `{"data":[]}`, nil, "test: models URL suffix is not configured"},
		{"refused key", "models", http.StatusUnauthorized, `{"data":[]}`, nil, "status 401"},
		{"no list", "models", http.StatusOK, `{"success":true}`, nil, "invalid models list format"},
		{"no JSON", "models", http.StatusOK, `<html></html>`, nil, "failed to parse response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newStaticServer(t, "GET /models", tc.status, tc.answer)
			base := &BaseModel{BaseURL: map[string]string{"default": server.URL}, URLSuffix: URLSuffix{Models: tc.suffix}, httpClient: server.Client()}
			items, err := fetchModelList[ModelListItem](t.Context(), base, "test", &APIConfig{ApiKey: &testAPIKey})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err=%v, want %q", err, tc.wantErr)
				}
				return
			}
			var got []string
			for _, item := range items {
				got = append(got, item.ID)
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Errorf("models=%v err=%v, want %v", got, err, tc.want)
			}
		})
	}
}

// ParseListModel feeds the provider-model list endpoint whose merge treats
// remote entries as authoritative: every returned entry must carry non-empty
// model types. Catalog hits are normalized; catalog misses fall back to
// name-based inference (defaulting to chat), mirroring Python's
// OpenAIAPICompatible._format_model_list.
func TestParseListModelAssignsModelTypes(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "aliyun.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	got := ParseListModel(ModelList{Models: []ModelListItem{
		{ID: "qwen3-vl-plus"},             // catalog hit: chat+vlm+ocr -> chat+vlm
		{ID: "qwen-vl-plus"},              // catalog hit: chat+vlm
		{ID: "qwen3-vl-flash-2099-01-01"}, // miss: future dated variant -> inferred
		{ID: "gpt-4o-2099-01-01"},         // miss -> inferred
		{ID: "text-embedding-v4"},         // miss -> inferred
		{ID: "qwen3-reranker-2099"},       // miss -> inferred
		{ID: "some-unknown-model"},        // miss -> default chat
		{ID: " qwen-vl-max-2099-01-01 "},  // trimmed, miss -> inferred
		{ID: " "},                         // skipped
	}})

	want := map[string][]string{
		"qwen3-vl-plus":             {"chat", "vlm"},
		"qwen-vl-plus":              {"chat", "vlm"},
		"qwen3-vl-flash-2099-01-01": {"chat", "vlm"},
		"gpt-4o-2099-01-01":         {"chat", "vlm"},
		"text-embedding-v4":         {"embedding"},
		"qwen3-reranker-2099":       {"rerank"},
		"some-unknown-model":        {"chat"},
		"qwen-vl-max-2099-01-01":    {"chat", "vlm"},
	}

	if len(got) != len(want) {
		t.Fatalf("ParseListModel returned %d entries, want %d (blank IDs skipped)", len(got), len(want))
	}

	for _, m := range got {
		wantTypes, ok := want[m.Name]
		if !ok {
			t.Fatalf("unexpected entry %q in result", m.Name)
		}
		if !slices.Equal(m.ModelTypes, wantTypes) {
			t.Errorf("model %q: ModelTypes = %v, want %v", m.Name, m.ModelTypes, wantTypes)
		}
	}

	// Catalog metadata still flows through on a hit (qwen3-vl-plus declares
	// max_output 8192 in conf/all_models.json).
	for _, m := range got {
		if m.Name == "qwen3-vl-plus" {
			if m.MaxOutput == nil || *m.MaxOutput != 8192 {
				t.Errorf("qwen3-vl-plus: MaxOutput = %v, want 8192", m.MaxOutput)
			}
		}
	}
}

func TestParseListModelPrefersRemoteContextLength(t *testing.T) {
	dir, restore := setupProviderTestDir(t, "moonshot.json")
	defer restore()

	if err := InitProviderManager(dir); err != nil {
		t.Fatalf("InitProviderManager: %v", err)
	}

	remoteContextLength := 123456
	got := ParseListModel(ModelList{Models: []ModelListItem{
		{ID: "kimi-k2.6", ContextLength: &remoteContextLength},
	}})
	if len(got) != 1 {
		t.Fatalf("ParseListModel returned %d entries, want 1", len(got))
	}
	if got[0].ContextLength == nil || *got[0].ContextLength != remoteContextLength {
		t.Fatalf("ContextLength = %v, want remote %d", got[0].ContextLength, remoteContextLength)
	}
}

// The knowledge compiler asks for JSON mode on every GenJSON call, but the
// provider body only carried it once ChatConfig.JSONMode reached this builder;
// without the field the endpoints replied with prose and the compile failed
// with "LLM response is not parseable JSON" (#22402).
func TestBuildRequestBodyJSONMode(t *testing.T) {
	on := true
	off := false
	body := buildRequestBody(&ChatConfig{JSONMode: &on}, "m", []Message{{Role: "user", Content: "x"}}, false)
	format, ok := body["response_format"].(map[string]any)
	if !ok || format["type"] != "json_object" {
		t.Fatalf("response_format = %v, want json_object", body["response_format"])
	}

	for name, cfg := range map[string]*ChatConfig{"unset": {}, "explicitly off": {JSONMode: &off}} {
		body := buildRequestBody(cfg, "m", []Message{{Role: "user", Content: "x"}}, false)
		if _, present := body["response_format"]; present {
			t.Errorf("%s: response_format must stay absent, got %v", name, body["response_format"])
		}
	}
}

func TestBuildRequestBodyRepetitionPenalty(t *testing.T) {
	for _, stream := range []bool{false, true} {
		for _, penalty := range []float64{1, 1.2} {
			body := buildRequestBody(&ChatConfig{RepetitionPenalty: &penalty}, "m", nil, stream)
			if got := body["repetition_penalty"]; got != penalty {
				t.Errorf("stream=%t: repetition_penalty = %v, want %v", stream, got, penalty)
			}
			if _, present := body["frequency_penalty"]; present {
				t.Errorf("stream=%t: unexpected frequency_penalty in %v", stream, body)
			}
		}
		body := buildRequestBody(&ChatConfig{}, "m", nil, stream)
		if got, present := body["repetition_penalty"]; present {
			t.Errorf("stream=%t: repetition_penalty = %v, want omitted", stream, got)
		}
	}
}

// IsRequestRejected gates failover: a refused payload (HTTP 4xx other than
// the transient 408/429 and the member-health 401/402/403) fails identically
// on any group member, so it must not deactivate one. 401/402/403 describe
// the member itself (credentials, quota, access), so they stay flip-eligible.
// 5xx and unclassified errors keep the conservative flip behavior.
//
// wantRejected is the expected IsRequestRejected result. Failover callers
// derive their retry decision as !IsRequestRejected, so wantRejected=false
// means the error flips to the next group member; wantRejected=true means
// the retry is blocked.
func TestIsRequestRejected(t *testing.T) {
	cases := []struct {
		name         string
		err          error
		wantRejected bool
	}{
		{"nil", nil, false},
		{"plain error", errors.New("connection refused"), false},
		{"400 bad request", &APIStatusError{Status: http.StatusBadRequest}, true},
		{"401 unauthorized", &APIStatusError{Status: http.StatusUnauthorized}, false},        // member-health: flip to next member
		{"402 payment required", &APIStatusError{Status: http.StatusPaymentRequired}, false}, // member-health: flip to next member
		{"403 forbidden", &APIStatusError{Status: http.StatusForbidden}, false},              // member-health: flip to next member
		{"413 payload too large", &APIStatusError{Status: http.StatusRequestEntityTooLarge}, true},
		{"422 unprocessable", &APIStatusError{Status: http.StatusUnprocessableEntity}, true},
		{"408 request timeout", &APIStatusError{Status: http.StatusRequestTimeout}, false},
		{"429 rate limited", &APIStatusError{Status: http.StatusTooManyRequests}, false},
		{"500 server error", &APIStatusError{Status: http.StatusInternalServerError}, false},
		{"503 unavailable", &APIStatusError{Status: http.StatusServiceUnavailable}, false},
		{"wrapped 400", fmt.Errorf("rerank failed: %w", &APIStatusError{Status: 400}), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsRequestRejected(tc.err); got != tc.wantRejected {
				t.Fatalf("IsRequestRejected(%v) = %v, want %v", tc.err, got, tc.wantRejected)
			}
		})
	}
}

// An empty stop list must not reach the provider: OpenAI-compatible gateways
// translate "stop": [] into an empty stop-sequence field that some backends
// reject (Amazon Bedrock through LiteLLM answers "This model doesn't support
// the stopSequences field" for Qwen3 and gpt-oss). Omitting it is equivalent
// to sending no stop sequence.
func TestBuildRequestBodyStop(t *testing.T) {
	empty := []string{}
	stops := []string{"###"}
	for name, cfg := range map[string]*ChatConfig{"unset": {}, "empty": {Stop: &empty}} {
		body := buildRequestBody(cfg, "m", []Message{{Role: "user", Content: "x"}}, false)
		if _, present := body["stop"]; present {
			t.Errorf("%s: stop must stay absent, got %v", name, body["stop"])
		}
	}
	body := buildRequestBody(&ChatConfig{Stop: &stops}, "m", []Message{{Role: "user", Content: "x"}}, false)
	if got, ok := body["stop"].([]string); !ok || len(got) != 1 || got[0] != "###" {
		t.Fatalf("stop = %v, want [###]", body["stop"])
	}
}
