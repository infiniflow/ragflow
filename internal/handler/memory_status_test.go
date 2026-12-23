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
	"testing"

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
	_, params, ok := memoryRetrieveParams(context, &memoryRetrieveRequest{Query: "q", Limit: 120}, false)
	if !ok {
		t.Fatalf("limit above the cap was rejected: %s", context.Errors.String())
	}
	if got := params["top_n"]; got != memoryRetrieveLimitMax {
		t.Fatalf("top_n = %v, want %d", got, memoryRetrieveLimitMax)
	}
}

// TestMemoryRetrieveParamsRejectsOverridesOnThePublicPath pins the split: the
// ablation knobs are not part of the public retrieval contract, so a public
// request naming one is an error rather than a silently ignored field.
func TestMemoryRetrieveParamsRejectsOverridesOnThePublicPath(t *testing.T) {
	context, recorder := retrieveContext(t)
	request := &memoryRetrieveRequest{Query: "q", Limit: 5, Overrides: map[string]interface{}{"fusion": "rrf"}}
	if _, _, ok := memoryRetrieveParams(context, request, false); ok {
		t.Fatal("public retrieve accepted an override")
	}
	if code := decodeBody(t, recorder)["code"]; code != float64(101) {
		t.Fatalf("code = %v, want 101", code)
	}
}

// TestMemoryRetrieveParamsAcceptsOverridesInternally pins the internal path and
// the type coercion: a JSON number arrives as float64 and must still reach the
// service as the integer the quota expects.
func TestMemoryRetrieveParamsAcceptsOverridesInternally(t *testing.T) {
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
	_, params, ok := memoryRetrieveParams(context, request, true)
	if !ok {
		t.Fatalf("internal retrieve rejected the overrides: %s", context.Errors.String())
	}
	if params["topic_quota"] != 8 {
		t.Fatalf("integer overrides = %v, want 8", params["topic_quota"])
	}
	if params["observation_quota"] != 0.4 || params["fusion"] != "rrf" || params["superseded_last"] != "on" {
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
			if _, _, ok := memoryRetrieveParams(context, request, true); ok {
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
	_, params, ok := memoryRetrieveParams(context, &memoryRetrieveRequest{Query: "q"}, false)
	if !ok {
		t.Fatalf("default request rejected: %s", context.Errors.String())
	}
	if params["top_n"] != 20 || params["offset"] != 0 {
		t.Fatalf("defaults = top_n %v offset %v, want 20/0", params["top_n"], params["offset"])
	}
	if params["similarity_threshold"] != memorySimilarityThresholdDefault ||
		params["keywords_similarity_weight"] != memoryKeywordsSimilarityWeightDefault {
		t.Fatalf("default weights = %v/%v, want 0.2/0.7", params["similarity_threshold"], params["keywords_similarity_weight"])
	}

	zero, one := 0.0, 1.0
	contextExplicit, _ := retrieveContext(t)
	_, explicitParams, ok := memoryRetrieveParams(contextExplicit, &memoryRetrieveRequest{
		Query:               "q",
		Limit:               20,
		Offset:              3,
		SimilarityThreshold: &zero,
		KeywordsSimilarityW: &one,
	}, false)
	if !ok {
		t.Fatalf("explicit boundary weights rejected: %s", contextExplicit.Errors.String())
	}
	if explicitParams["similarity_threshold"] != 0.0 || explicitParams["keywords_similarity_weight"] != 1.0 {
		t.Fatalf("explicit weights = %v/%v, want 0/1", explicitParams["similarity_threshold"], explicitParams["keywords_similarity_weight"])
	}
	if explicitParams["offset"] != 3 {
		t.Fatalf("offset = %v, want 3", explicitParams["offset"])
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
			if _, _, ok := memoryRetrieveParams(context, request, false); ok {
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
		if _, _, ok := memoryRetrieveParams(context, request, true); ok {
			t.Fatalf("%s: override was accepted", name)
		}
	}
}

// TestMemoryExperimentKnobsMatchOverrides pins the single source of truth: the
// names rejected on the public endpoint and the names accepted as overrides are
// the same set, so a knob cannot be accepted but undocumented, or documented
// but rejected.
func TestMemoryExperimentKnobsMatchOverrides(t *testing.T) {
	if len(memoryExperimentKnobs) != len(memoryRetrieveOverrides) {
		t.Fatalf("knob list has %d names, override map has %d", len(memoryExperimentKnobs), len(memoryRetrieveOverrides))
	}
	for _, name := range memoryExperimentKnobs {
		if _, ok := memoryRetrieveOverrides[name]; !ok {
			t.Fatalf("knob %q has no override definition", name)
		}
	}
}

// TestMemoryRetrieveParamsKeepsFiltersAndRejectsUnknownProfile pins two fixes
// from review: the POST body dropped agent_id/session_id/user_id that /facts
// accepted, and profile was accepted without selecting anything.
func TestMemoryRetrieveParamsKeepsFiltersAndRejectsUnknownProfile(t *testing.T) {
	context, _ := retrieveContext(t)
	request := &memoryRetrieveRequest{
		Query: "q", Limit: 5, AgentID: "agent-1", SessionID: "sess-1", UserID: "user-1",
		QueryDate: "2026-03-15", AsOf: "2026-02-15T00:00:00Z",
		ValidAtFrom: "2026-02-01T00:00:00Z", ValidAtTo: "2026-02-28T23:59:59Z",
	}
	filterDict, params, ok := memoryRetrieveParams(context, request, false)
	if !ok {
		t.Fatalf("filters rejected: %s", context.Errors.String())
	}
	for key, want := range map[string]string{"agent_id": "agent-1", "session_id": "sess-1", "user_id": "user-1"} {
		if got := filterDict[key]; got != want {
			t.Fatalf("filterDict[%s] = %v, want %s", key, got, want)
		}
	}

	for key, want := range map[string]string{
		"query_date": request.QueryDate, "as_of": request.AsOf,
		"valid_at_from": request.ValidAtFrom, "valid_at_to": request.ValidAtTo,
	} {
		if got := params[key]; got != want {
			t.Errorf("params[%s] = %v, want %s", key, got, want)
		}
	}

	contextDefault, _ := retrieveContext(t)
	if _, _, ok := memoryRetrieveParams(contextDefault, &memoryRetrieveRequest{Query: "q", Profile: "default"}, false); !ok {
		t.Fatalf("default profile rejected: %s", contextDefault.Errors.String())
	}

	contextUnknown, recorder := retrieveContext(t)
	if _, _, ok := memoryRetrieveParams(contextUnknown, &memoryRetrieveRequest{Query: "q", Profile: "high_recall"}, false); ok {
		t.Fatal("unknown profile was accepted")
	}
	if code := decodeBody(t, recorder)["code"]; code != float64(101) {
		t.Fatalf("code = %v, want 101", code)
	}
}

func TestMemoryRetrieveParamsKeepsRawAgentChars(t *testing.T) {
	for _, internal := range []bool{false, true} {
		for _, tc := range []struct {
			limit *int
			want  interface{}
		}{
			{nil, nil},
			{new(0), 0},
			{new(300), 300},
		} {
			context, _ := retrieveContext(t)
			_, params, ok := memoryRetrieveParams(context, &memoryRetrieveRequest{RawAgentChars: optionalMemoryRawAgentChars{value: tc.limit}}, internal)
			if !ok || params["raw_agent_chars"] != tc.want {
				t.Errorf("internal=%v: got params %v, want raw_agent_chars=%v", internal, params, tc.want)
			}
		}
	}
}

func TestMemoryRetrieveParamsValidatesCanonicalTypesAndQuotaConflicts(t *testing.T) {
	// All 7 canonical lowercase types are accepted.
	allCanonical := []string{"raw", "memory_facts", "observation", "memory_topics", "memory_transcript", "entity", "link"}
	for _, internal := range []bool{false, true} {
		c, _ := retrieveContext(t)
		if _, _, ok := memoryRetrieveParams(c, &memoryRetrieveRequest{Query: "q", Types: allCanonical}, internal); !ok {
			t.Fatalf("internal=%v rejected canonical types", internal)
		}
		// Empty slice is treated as omitted.
		cEmpty, _ := retrieveContext(t)
		filter, _, ok := memoryRetrieveParams(cEmpty, &memoryRetrieveRequest{Query: "q", Types: []string{}}, internal)
		if !ok {
			t.Fatalf("internal=%v rejected empty types", internal)
		}
		if _, exists := filter["message_type"]; exists {
			t.Fatalf("empty types leaked into filter: %v", filter)
		}
	}

	// Uppercase, embedded comma, spaces, empty items, and unknown names are rejected.
	for _, bad := range [][]string{
		{"MEMORY_FACTS"},
		{"Memory_Facts"},
		{"memory_facts,raw"},
		{" memory_facts "},
		{""},
		{"facts"},
		{"memory_entity"},
		{"memory_link"},
	} {
		for _, internal := range []bool{false, true} {
			c, rec := retrieveContext(t)
			if _, _, ok := memoryRetrieveParams(c, &memoryRetrieveRequest{Query: "q", Types: bad}, internal); ok {
				t.Fatalf("internal=%v accepted invalid types %v", internal, bad)
			}
			if code := decodeBody(t, rec)["code"]; code != float64(101) {
				t.Fatalf("code = %v, want 101", code)
			}
		}
	}

	// Internal overview_quota is accepted alone; mutual exclusion with topic_quota returns 101.
	cOverview, _ := retrieveContext(t)
	_, params, ok := memoryRetrieveParams(cOverview, &memoryRetrieveRequest{
		Query: "q", Overrides: map[string]interface{}{"overview_quota": float64(3)},
	}, true)
	if !ok || params["overview_quota"] != 3 {
		t.Fatalf("overview_quota rejected or malformed: ok=%v params=%v", ok, params)
	}
	cMutex, recMutex := retrieveContext(t)
	if _, _, ok := memoryRetrieveParams(cMutex, &memoryRetrieveRequest{
		Query: "q", Overrides: map[string]interface{}{"topic_quota": float64(2), "overview_quota": float64(2)},
	}, true); ok {
		t.Fatal("topic_quota and overview_quota both > 0 must be rejected")
	}
	if code := decodeBody(t, recMutex)["code"]; code != float64(101) {
		t.Fatalf("code = %v, want 101", code)
	}

	// Explicit quota > 0 conflicting with types whitelist returns 101; explicit 0 is legal.
	for _, tc := range []struct {
		name      string
		types     []string
		overrides map[string]interface{}
		wantOK    bool
	}{
		{"facts + topic_quota=2", []string{"memory_facts"}, map[string]interface{}{"topic_quota": float64(2)}, false},
		{"facts + overview_quota=2", []string{"memory_facts"}, map[string]interface{}{"overview_quota": float64(2)}, false},
		{"facts + raw_quota=2", []string{"memory_facts"}, map[string]interface{}{"raw_quota": float64(2)}, false},
		{"raw + raw_quota=2", []string{"raw"}, map[string]interface{}{"raw_quota": float64(2)}, false},
		{"facts + entity_quota=2", []string{"memory_facts"}, map[string]interface{}{"entity_quota": float64(2)}, false},
		{"facts + zero quotas", []string{"memory_facts"}, map[string]interface{}{"topic_quota": float64(0), "overview_quota": float64(0), "raw_quota": float64(0), "entity_quota": float64(0)}, true},
		{"transcript + raw_quota=2", []string{"memory_transcript"}, map[string]interface{}{"raw_quota": float64(2)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := retrieveContext(t)
			_, _, ok := memoryRetrieveParams(c, &memoryRetrieveRequest{Query: "q", Types: tc.types, Overrides: tc.overrides}, true)
			if ok != tc.wantOK {
				t.Fatalf("ok=%v want=%v body=%s", ok, tc.wantOK, rec.Body.String())
			}
			if !tc.wantOK && decodeBody(t, rec)["code"] != float64(101) {
				t.Fatalf("want code 101, got %s", rec.Body.String())
			}
		})
	}
}

func TestMemoryRetrieveParamsKeepsFactTraceHeader(t *testing.T) {
	for _, internal := range []bool{false, true} {
		for _, tc := range []struct {
			name   string
			header string
			want   interface{}
		}{
			{name: "omitted", header: "", want: nil},
			{name: "blank", header: "   ", want: nil},
			{name: "trimmed", header: " trace-123_abc ", want: "trace-123_abc"},
		} {
			c, _ := retrieveContext(t)
			c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
			if tc.header != "" {
				c.Request.Header.Set(memoryFactTraceHeader, tc.header)
			}
			_, params, ok := memoryRetrieveParams(c, &memoryRetrieveRequest{Query: "q"}, internal)
			if !ok {
				t.Fatalf("internal=%v %s: rejected unexpectedly", internal, tc.name)
			}
			if params["fact_trace_id"] != tc.want {
				t.Errorf("internal=%v %s: fact_trace_id = %v, want %v", internal, tc.name, params["fact_trace_id"], tc.want)
			}
		}
	}
}
