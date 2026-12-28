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

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/service"

	"github.com/gin-gonic/gin"
)

func retrieveContext(t *testing.T) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	return context, recorder
}

func decodeBody(t *testing.T, recorder *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response %q: %v", recorder.Body.String(), err)
	}
	return body
}

// TestMemoryRetrieveParamsClampsLimitOverMax pins the cap rule: asking for more
// than a page is worth returns the largest page instead of failing the request.
// A hard error used to make a whole run fail with empty answers and a written
// summary, which read like a score of zero rather than a rejected flag.
func TestMemoryRetrieveParamsClampsLimitOverMax(t *testing.T) {
	context, _ := retrieveContext(t)
	params, ok := memoryRetrieveParams(context, &memoryRetrieveRequest{Query: "q", Limit: 120})
	if !ok {
		t.Fatalf("limit above the cap was rejected: %s", context.Errors.String())
	}
	if got := params.Limit; got != memoryRetrieveLimitMax {
		t.Fatalf("top_n = %v, want %d", got, memoryRetrieveLimitMax)
	}
}

func TestMemoryRetrieveParamsAcceptsOverrides(t *testing.T) {
	context, _ := retrieveContext(t)
	request := &memoryRetrieveRequest{
		Query: "q",
		Limit: 5,
		Overrides: map[string]interface{}{
			"fusion":            "rrf",
			"topic_quota":       float64(8),
			"observation_quota": 0.4,
			"superseded_last":   "on",
			"arms":              "semantic,bm25",
		},
	}
	params, ok := memoryRetrieveParams(context, request)
	if !ok {
		t.Fatalf("retrieve rejected the overrides: %s", context.Errors.String())
	}
	if *params.Overrides.TopicQuota != 8 {
		t.Fatalf("integer overrides = %v, want 8", *params.Overrides.TopicQuota)
	}
	if *params.Overrides.ObservationQuota != 0.4 || *params.Overrides.Fusion != "rrf" || *params.Overrides.SupersededLast != "on" {
		t.Fatalf("overrides = %v", params)
	}
}

// TestMemoryRetrieveParamsRejectsRetiredOverrides pins that the two retired
// knobs no longer have any effect: they must fail like any unknown override
// rather than being accepted and silently dropped.
func TestMemoryRetrieveParamsRejectsRetiredOverrides(t *testing.T) {
	for _, key := range []string{"pool", "rule_quota"} {
		t.Run(key, func(t *testing.T) {
			context, recorder := retrieveContext(t)
			request := &memoryRetrieveRequest{Query: "q", Limit: 5, Overrides: map[string]interface{}{key: float64(200)}}
			if _, ok := memoryRetrieveParams(context, request); ok {
				t.Fatalf("retired override %q was accepted", key)
			}
			body := decodeBody(t, recorder)
			if code := body["code"]; code != float64(101) {
				t.Fatalf("code = %v, want 101", code)
			}
			if message, _ := body["message"].(string); message != "unknown override: "+key {
				t.Fatalf("message = %q, want unknown override: %s", message, key)
			}
		})
	}
}

// TestMemoryRetrieveParamsDefaultsAndBounds pins the contract of the body
// endpoint: the documented default page size, clamping above the cap, explicit
// zero weights kept intact, and out-of-range weights rejected.
func TestMemoryRetrieveParamsDefaultsAndBounds(t *testing.T) {
	context, _ := retrieveContext(t)
	params, ok := memoryRetrieveParams(context, &memoryRetrieveRequest{Query: "q"})
	if !ok {
		t.Fatalf("default request rejected: %s", context.Errors.String())
	}
	if params.Limit != 20 || params.Offset != 0 {
		t.Fatalf("defaults = top_n %v offset %v, want 20/0", params.Limit, params.Offset)
	}
	if *params.SimilarityThreshold != memorySimilarityThresholdDefault ||
		*params.KeywordsSimilarityWeight != memoryKeywordsSimilarityWeightDefault {
		t.Fatalf("default weights = %v/%v, want 0.2/0.7", *params.SimilarityThreshold, *params.KeywordsSimilarityWeight)
	}

	zero, one := 0.0, 1.0
	contextExplicit, _ := retrieveContext(t)
	explicitParams, ok := memoryRetrieveParams(contextExplicit, &memoryRetrieveRequest{
		Query:               "q",
		Limit:               20,
		Offset:              3,
		SimilarityThreshold: &zero,
		KeywordsSimilarityW: &one,
	})
	if !ok {
		t.Fatalf("explicit boundary weights rejected: %s", contextExplicit.Errors.String())
	}
	if *explicitParams.SimilarityThreshold != 0.0 || *explicitParams.KeywordsSimilarityWeight != 1.0 {
		t.Fatalf("explicit weights = %v/%v, want 0/1", *explicitParams.SimilarityThreshold, *explicitParams.KeywordsSimilarityWeight)
	}
	if explicitParams.Offset != 3 {
		t.Fatalf("offset = %v, want 3", explicitParams.Offset)
	}

	for _, tc := range []struct {
		name        string
		threshold   *float64
		keywords    *float64
		offset      int
		wantMessage string
	}{
		{name: "threshold above one", threshold: floatPtr(1.1), wantMessage: "similarity_threshold must be a finite number between 0 and 1"},
		{name: "threshold below zero", threshold: floatPtr(-0.1), wantMessage: "similarity_threshold must be a finite number between 0 and 1"},
		{name: "keyword weight above one", keywords: floatPtr(1.5), wantMessage: "keywords_similarity_weight must be a finite number between 0 and 1"},
		{name: "keyword weight below zero", keywords: floatPtr(-0.01), wantMessage: "keywords_similarity_weight must be a finite number between 0 and 1"},
		{name: "negative offset", offset: -1, wantMessage: "offset must be greater than or equal to 0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			context, recorder := retrieveContext(t)
			request := &memoryRetrieveRequest{
				Query:               "q",
				Limit:               5,
				Offset:              tc.offset,
				SimilarityThreshold: tc.threshold,
				KeywordsSimilarityW: tc.keywords,
			}
			if _, ok := memoryRetrieveParams(context, request); ok {
				t.Fatal("invalid retrieve request was accepted")
			}
			body := decodeBody(t, recorder)
			if body["code"] != float64(101) || body["message"] != tc.wantMessage {
				t.Fatalf("response = %v, want code 101 message %q", body, tc.wantMessage)
			}
		})
	}
}

func floatPtr(value float64) *float64 {
	return &value
}

// TestMemoryRetrieveParamsRejectsBadOverrides pins the validation: an unknown
// knob must not quietly mean "use the default", because that is how an
// experiment ends up reporting "no effect" for a setting it never applied.
func TestMemoryRetrieveParamsRejectsBadOverrides(t *testing.T) {
	for name, overrides := range map[string]map[string]interface{}{
		"unknown key":  {"denial_channel": "on"},
		"removed knob": {"topic_layout": "sequence"},
		"bad enum":     {"fusion": "magic"},
		"ratio out of": {"observation_quota": 1.5},
		"negative int": {"topic_quota": -1},
		"non-numeric":  {"topic_quota": "many"},
	} {
		context, _ := retrieveContext(t)
		request := &memoryRetrieveRequest{Query: "q", Limit: 5, Overrides: overrides}
		if _, ok := memoryRetrieveParams(context, request); ok {
			t.Fatalf("%s: override was accepted", name)
		}
	}
}

func TestRetrieveJSONContract(t *testing.T) {
	c, _ := retrieveContext(t)
	c.Request = httptest.NewRequest(http.MethodPost, "/memories/m/retrieve", strings.NewReader(`{
 "query":"q","limit":40,"agent_id":"a","session_id":"s","user_id":"u",
 "host":"codex-desktop",
 "query_date":"2026-03-15","as_of":"2026-02-15","valid_at_from":"2026-02-01","valid_at_to":"2026-02-28",
 "profile":"unknown","raw_quota":99,"extra":true,"raw_agent_chars":0,
 "overrides":{"arms":"semantic,bm25","boosts":"none","fusion":"RRF","raw_quota":0,
 "overview_quota":8,"topic_quota":0,"entity_quota":0,"observation_quota":0.1,
 "evidence_floor":0,"superseded_last":"off"}}`))
	c.Request.Header.Set(memoryFactTraceHeader, " trace-1 ")
	var body memoryRetrieveRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		t.Fatal(err)
	}
	got, ok := memoryRetrieveParams(c, &body)
	want := service.MemoryRetrieveRequest{
		Query: "q", Limit: 40, AgentID: "a", SessionID: "s", UserID: "u", Host: "codex", FactTraceID: "trace-1",
		QueryDate: "2026-03-15", AsOf: "2026-02-15", ValidAtFrom: "2026-02-01", ValidAtTo: "2026-02-28",
		SimilarityThreshold: new(0.2), KeywordsSimilarityWeight: new(0.7), RawAgentChars: new(0),
		Overrides: service.MemoryRetrieveOverrides{Arms: new("semantic,bm25"), Boosts: new("none"), Fusion: new("rrf"), RawQuota: new(0), OverviewQuota: new(8), TopicQuota: new(0), EntityQuota: new(0), ObservationQuota: new(0.1), EvidenceFloor: new(0.0), SupersededLast: new("off")},
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestRetrieveOmittedFields(t *testing.T) {
	for _, body := range []string{`{}`, `{"limit":-2,"types":[],"profile":"x","raw_quota":10,"overrides":{"raw_quota":null}}`} {
		c, _ := retrieveContext(t)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		var request memoryRetrieveRequest
		if err := c.ShouldBindJSON(&request); err != nil {
			t.Fatal(err)
		}
		got, ok := memoryRetrieveParams(c, &request)
		if !ok || got.Query != "" || got.Limit != 20 || got.RawAgentChars != nil || got.Overrides.RawQuota != nil || len(got.Types) != 0 || got.FactTraceID != "" {
			t.Fatalf("unexpected request %+v", got)
		}
	}
}

func TestRetrieveTypes(t *testing.T) {
	c, _ := retrieveContext(t)
	types := []string{"raw", "memory_facts", "observation", "memory_topics", "memory_transcript", "entity", "link"}
	if got, ok := memoryRetrieveParams(c, &memoryRetrieveRequest{Types: types}); !ok || !reflect.DeepEqual(got.Types, types) {
		t.Fatal(got)
	}
	for _, bad := range []string{"MEMORY_FACTS", "Memory_Facts", "memory_facts,raw", " memory_facts ", "", "facts", "memory_entity", "memory_link"} {
		c, w := retrieveContext(t)
		if _, ok := memoryRetrieveParams(c, &memoryRetrieveRequest{Types: []string{bad}}); ok || decodeBody(t, w)["code"] != float64(101) {
			t.Errorf("accepted %q", bad)
		}
	}
}
