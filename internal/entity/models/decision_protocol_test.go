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
	"encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"ragflow/internal/common"
)

func TestOpenAIDecideProtocol(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/decisions" {
			t.Errorf("request = %s %s, want POST /v1/decisions", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var got map[string]any
		if err := json.Unmarshal(body, &got); err != nil {
			t.Error(err)
			return
		}
		want := map[string]any{
			"model": "decision-model", "input": `{"message":"hello"}`,
			"questions": []any{
				map[string]any{"name": "approved", "type": "predicate", "instructions": "Approved?\nCriteria: {\"true\":\"allow\",\"false\":\"deny\"}"},
				map[string]any{"name": "route", "type": "choice", "instructions": "Choose route", "choices": []any{
					map[string]any{"value": "accept", "description": "Accept request"},
					map[string]any{"value": "reject"},
				}},
				map[string]any{"name": "severity", "type": "score", "instructions": "Rate severity", "levels": []any{
					map[string]any{"label": "low"}, map[string]any{"label": "high"},
				}},
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("payload = %#v, want %#v", got, want)
		}
		_, _ = io.WriteString(w, `{
			"id":"openai-request",
			"answers":[
				{"name":"approved","type":"predicate","probability":0.8},
				{"name":"route","type":"choice","choice":"accept","confidence":0.9,
				 "probabilities":[{"value":"accept","probability":0.9},{"value":"reject","probability":0.1}]},
				{"name":"severity","type":"score","score":0.75,
				 "probabilities":[{"value":0,"label":"low","probability":0.25},{"value":1,"label":"high","probability":0.75}]}
			],
			"usage":{"input_tokens":12,"output_tokens":4}
		}`)
	}))
	defer server.Close()

	var driver ModelDriver = NewOpenAIModel(map[string]string{"default": server.URL}, URLSuffix{})
	usage := &common.ModelUsage{}
	got, err := driver.Decide(t.Context(), new("decision-model"), &DecideRequest{
		State: map[string]string{"message": "hello"},
		Questions: map[string]Question{
			"approved": Noul{Instructions: "Approved?", Criteria: &NoulCriteria{True: "allow", False: "deny"}},
			"route":    Choice{Instructions: "Choose route", Criteria: map[string]any{"accept": "Accept request", "reject": nil}},
			"severity": Score{Instructions: "Rate severity", Criteria: []string{"low", "high"}},
		},
	}, &APIConfig{ApiKey: new("test-key")}, usage)
	if err != nil {
		t.Fatal(err)
	}
	want := &DecideResponse{ID: "openai-request", Answers: map[string]DecisionAnswer{
		"approved": {Type: "noul", Noul: new(0.8)},
		"route":    {Type: "choice", Choice: new("accept"), Confidence: new(0.9), Probabilities: map[string]float64{"accept": 0.9, "reject": 0.1}},
		"severity": {Type: "score", Score: new(0.75), Probabilities: map[string]float64{"0": 0.25, "1": 0.75}, Legend: map[string]string{"0": "low", "1": "high"}},
	}}
	want.Usage.InputTokens, want.Usage.OutputTokens = 12, 4
	if !reflect.DeepEqual(got, want) {
		t.Errorf("response = %#v, want %#v", got, want)
	}
	if usage.RequestID != "openai-request" || usage.Type != "decision" || usage.InputTokens != 12 || usage.OutputTokens != 4 || usage.TotalTokens != 16 {
		t.Errorf("recorded usage = %+v", usage)
	}
}

func TestGeminiDecideProtocol(t *testing.T) {
	withSSRFBypass(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1beta/decisions" {
			t.Errorf("request = %s %s, want POST /v1beta/decisions", r.Method, r.URL.Path)
		}
		if r.Header.Get("x-goog-api-key") != "test-key" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected authentication headers: %v", r.Header)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var got map[string]any
		if err := json.Unmarshal(body, &got); err != nil {
			t.Error(err)
			return
		}
		want := map[string]any{
			"model": "decision-model", "input": "hello",
			"questions": map[string]any{
				"approved": map[string]any{
					"type": "noul", "instructions": "Approved?",
					"criteria": map[string]any{"true_description": "allow", "false_description": "deny"},
				},
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("payload = %#v, want %#v", got, want)
		}
		_, _ = io.WriteString(w, `{
			"request_id":"gemini-request",
			"answers":{"approved":{"type":"noul","noul":0.8,"confidence":0.7}},
			"usage":{"total_input_tokens":15,"total_output_tokens":3}
		}`)
	}))
	defer server.Close()

	var driver ModelDriver = NewGoogleModel(map[string]string{"default": server.URL}, URLSuffix{})
	usage := &common.ModelUsage{}
	got, err := driver.Decide(t.Context(), new("decision-model"), &DecideRequest{
		State: "hello",
		Questions: map[string]Question{
			"approved": &Noul{Instructions: "Approved?", Criteria: &NoulCriteria{True: "allow", False: "deny"}},
		},
	}, &APIConfig{ApiKey: new("test-key")}, usage)
	if err != nil {
		t.Fatal(err)
	}
	want := &DecideResponse{RequestID: "gemini-request", Answers: map[string]DecisionAnswer{
		"approved": {Type: "noul", Noul: new(0.8), Confidence: new(0.7)},
	}}
	want.Usage.InputTokens, want.Usage.OutputTokens = 15, 3
	if !reflect.DeepEqual(got, want) {
		t.Errorf("response = %#v, want %#v", got, want)
	}
	if usage.RequestID != "gemini-request" || usage.InputTokens != 15 || usage.OutputTokens != 3 || usage.TotalTokens != 18 {
		t.Errorf("recorded usage = %+v", usage)
	}
}

func TestGatewayDecideProtocols(t *testing.T) {
	withSSRFBypass(t)
	for _, tc := range []struct {
		provider string
		basePath string
		path     string
	}{
		{provider: "aimlapi.com", path: "/v1/decisions"},
		{provider: "OpenRouter", basePath: "/api/v1", path: "/api/alpha/decisions"},
		{provider: "Shengsuanyun", basePath: "/api/v1", path: "/api/v1/decisions"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != tc.path {
					t.Errorf("request = %s %s, want POST %s", r.Method, r.URL.Path, tc.path)
				}
				if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
					t.Errorf("Authorization = %q", got)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return
				}
				var got map[string]any
				if err := json.Unmarshal(body, &got); err != nil {
					t.Error(err)
					return
				}
				want := map[string]any{
					"model": "decision-model", "state": map[string]any{"message": "hello"},
					"questions": map[string]any{
						"approved": map[string]any{"type": "noul", "instructions": "Approved?", "criteria": map[string]any{"true": "allow", "false": "deny"}},
						"route":    map[string]any{"type": "choice", "instructions": "Choose route", "criteria": map[string]any{"accept": "Accept request", "reject": "Reject request"}},
						"severity": map[string]any{"type": "score", "instructions": "Rate severity", "criteria": []any{"low", "high"}},
					},
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("payload = %#v, want %#v", got, want)
				}
				_, _ = io.WriteString(w, `{
					"id":"gateway-request",
					"answers":{
						"approved":{"type":"noul","noul":0.8},
						"route":{"type":"choice","choice":"accept","probabilities":{"accept":0.8,"reject":0.2},"confidence":0.9},
						"severity":{"type":"score","score":1,"probabilities":{"0":0.1,"1":0.9},"legend":{"0":"low","1":"high"}}
					},
					"usage":{"input_tokens":20,"output_tokens":5}
				}`)
			}))
			defer server.Close()

			driver, err := NewModelFactory().CreateModelDriver(tc.provider, map[string]string{"default": server.URL + tc.basePath}, URLSuffix{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := driver.Decide(t.Context(), new("decision-model"), &DecideRequest{
				State: map[string]string{"message": "hello"},
				Questions: map[string]Question{
					"approved": Noul{Instructions: "Approved?", Criteria: &NoulCriteria{True: "allow", False: "deny"}},
					"route":    &Choice{Instructions: "Choose route", Criteria: map[string]string{"accept": "Accept request", "reject": "Reject request"}},
					"severity": &Score{Instructions: "Rate severity", Criteria: []string{"low", "high"}},
				},
			}, &APIConfig{ApiKey: new("test-key")}, nil)
			if err != nil {
				t.Fatal(err)
			}
			want := &DecideResponse{ID: "gateway-request", Answers: map[string]DecisionAnswer{
				"approved": {Type: "noul", Noul: new(0.8)},
				"route":    {Type: "choice", Choice: new("accept"), Probabilities: map[string]float64{"accept": 0.8, "reject": 0.2}, Confidence: new(0.9)},
				"severity": {Type: "score", Score: new(1.0), Probabilities: map[string]float64{"0": 0.1, "1": 0.9}, Legend: map[string]string{"0": "low", "1": "high"}},
			}}
			want.Usage.InputTokens, want.Usage.OutputTokens = 20, 5
			if !reflect.DeepEqual(got, want) {
				t.Errorf("response = %#v, want %#v", got, want)
			}
		})
	}
}
