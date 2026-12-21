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
			"pool":              float64(200),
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
	if params["pool"] != 200 || params["topic_quota"] != 8 {
		t.Fatalf("integer overrides = %v/%v, want 200/8", params["pool"], params["topic_quota"])
	}
	if params["observation_quota"] != 0.4 || params["fusion"] != "rrf" || params["superseded_last"] != "on" {
		t.Fatalf("overrides = %v", params)
	}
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
		"non-numeric":  {"pool": "many"},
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
	request := &memoryRetrieveRequest{Query: "q", Limit: 5, AgentID: "agent-1", SessionID: "sess-1", UserID: "user-1"}
	filterDict, _, ok := memoryRetrieveParams(context, request, false)
	if !ok {
		t.Fatalf("filters rejected: %s", context.Errors.String())
	}
	for key, want := range map[string]string{"agent_id": "agent-1", "session_id": "sess-1", "user_id": "user-1"} {
		if got := filterDict[key]; got != want {
			t.Fatalf("filterDict[%s] = %v, want %s", key, got, want)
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
