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
	"net/url"
	"reflect"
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

func searchParseContext(t *testing.T, target string) (*gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	context, recorder := retrieveContext(t)
	context.Request = httptest.NewRequest(http.MethodGet, target, nil)
	return context, recorder
}

func TestSearchMessageQueryContract(t *testing.T) {
	c, _ := searchParseContext(t, "/api/v1/messages/search?"+
		"memory_id=m1,m2&memory_id=m2&message_type=raw,memory_facts&message_type=observation"+
		"&query=%20where%20%20&top_n=40&offset=3&agent_id=a&session_id=s&user_id=u"+
		"&query_date=2026-03-15&as_of=2026-02-15&valid_at_from=2026-02-01&valid_at_to=2026-02-28"+
		"&raw_agent_chars=0&overrides[arms]=semantic,bm25&overrides[boosts]=none"+
		"&overrides[fusion]=RRF&overrides[transcript_quota]=0&overrides[overview_quota]=8"+
		"&overrides[topic_quota]=0&overrides[entity_quota]=0&overrides[observation_quota]=0.1"+
		"&overrides[evidence_floor]=0&overrides[superseded_last]=off")
	c.Request.Header.Set(memoryFactTraceHeader, " trace-1 ")
	got, ok := parseMemorySearchRequest(c)
	want := service.MemorySearchRequest{
		MemoryIDs: []string{"m1", "m2", "m2"}, Query: " where  ",
		Limit: 40, Offset: 3, Types: []string{"raw", "memory_facts", "observation"},
		AgentID: "a", SessionID: "s", UserID: "u", FactTraceID: "trace-1",
		QueryDate: "2026-03-15", AsOf: "2026-02-15", ValidAtFrom: "2026-02-01", ValidAtTo: "2026-02-28",
		SimilarityThreshold: new(0.2), KeywordsSimilarityWeight: new(0.7), RawAgentChars: new(0),
		Overrides: service.MemorySearchOverrides{
			Arms: new("semantic,bm25"), Boosts: new("none"), Fusion: new("rrf"),
			TranscriptQuota: new(0), OverviewQuota: new(8), TopicQuota: new(0),
			EntityQuota: new(0), ObservationQuota: new(0.1), EvidenceFloor: new(0.0), SupersededLast: new("off"),
		},
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func TestSearchMessageDefaults(t *testing.T) {
	c, _ := searchParseContext(t, "/api/v1/messages/search")
	got, ok := parseMemorySearchRequest(c)
	if !ok || got.Query != "" || got.Limit != 20 || got.Offset != 0 ||
		got.RawAgentChars != nil || len(got.Types) != 0 || len(got.MemoryIDs) != 0 || got.FactTraceID != "" ||
		got.SimilarityThreshold == nil || *got.SimilarityThreshold != memorySimilarityThresholdDefault ||
		got.KeywordsSimilarityWeight == nil || *got.KeywordsSimilarityWeight != memoryKeywordsSimilarityWeightDefault {
		t.Fatalf("unexpected defaults %+v", got)
	}
}

func TestSearchMessageRepeatedAndCommaParseConsistently(t *testing.T) {
	repeated, _ := searchParseContext(t, "/api/v1/messages/search?memory_id=m1&memory_id=m2&message_type=raw&message_type=memory_facts")
	repeatedReq, ok := parseMemorySearchRequest(repeated)
	if !ok {
		t.Fatal("repeated query rejected")
	}
	comma, _ := searchParseContext(t, "/api/v1/messages/search?memory_id=m1,m2&message_type=raw,memory_facts")
	commaReq, ok := parseMemorySearchRequest(comma)
	if !ok {
		t.Fatal("comma query rejected")
	}
	if !reflect.DeepEqual(repeatedReq.MemoryIDs, commaReq.MemoryIDs) || !reflect.DeepEqual(repeatedReq.Types, commaReq.Types) {
		t.Fatalf("repeated=%+v comma=%+v", repeatedReq, commaReq)
	}
}

func TestSearchMessageQueryValidation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		query       string
		status      int
		wantMessage string
	}{
		{name: "top_n zero", query: "top_n=0", wantMessage: "top_n must be between 1 and 100"},
		{name: "top_n above cap", query: "top_n=101", wantMessage: "top_n must be between 1 and 100"},
		{name: "top_n not a number", query: "top_n=lots", wantMessage: "top_n must be between 1 and 100"},
		{name: "negative offset", query: "offset=-1", wantMessage: "offset must be greater than or equal to 0"},
		{name: "bad offset", query: "offset=many", wantMessage: "offset must be greater than or equal to 0"},
		{name: "threshold above one", query: "similarity_threshold=1.1", wantMessage: "similarity_threshold must be a finite number between 0 and 1"},
		{name: "threshold not a number", query: "similarity_threshold=bad", wantMessage: "similarity_threshold must be a finite number between 0 and 1"},
		{name: "keyword weight below zero", query: "keywords_similarity_weight=-0.1", wantMessage: "keywords_similarity_weight must be a finite number between 0 and 1"},
		{name: "unknown override", query: "overrides[pool]=2", wantMessage: "unknown override: pool"},
		{name: "retired raw_quota override", query: "overrides[raw_quota]=2", wantMessage: "unknown override: raw_quota"},
		{name: "bad fusion", query: "overrides[fusion]=magic", wantMessage: "fusion must be one of rrf, weighted_sum"},
		{name: "bad superseded_last", query: "overrides[superseded_last]=maybe", wantMessage: "superseded_last must be one of on, off"},
		{name: "negative quota", query: "overrides[topic_quota]=-1", wantMessage: "topic_quota must be a non-negative integer"},
		{name: "non-numeric quota", query: "overrides[topic_quota]=many", wantMessage: "topic_quota must be a non-negative integer"},
		{name: "ratio out of range", query: "overrides[observation_quota]=1.5", wantMessage: "observation_quota must be a finite number between 0 and 1"},
		{name: "malformed override key", query: "overrides=fusion", wantMessage: "unknown override: overrides"},
		{name: "malformed bracket", query: "overrides[fusion=rrf", wantMessage: "unknown override: overrides[fusion"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, recorder := searchParseContext(t, "/api/v1/messages/search?"+tc.query)
			if _, ok := parseMemorySearchRequest(c); ok {
				t.Fatalf("%s was accepted", tc.query)
			}
			body := decodeBody(t, recorder)
			if body["code"] != float64(101) || body["message"] != tc.wantMessage {
				t.Fatalf("response = %v, want code 101 message %q", body, tc.wantMessage)
			}
		})
	}
}

func TestSearchMessageRawAgentCharsQuery(t *testing.T) {
	c, _ := searchParseContext(t, "/api/v1/messages/search?raw_agent_chars=0")
	got, ok := parseMemorySearchRequest(c)
	if !ok || got.RawAgentChars == nil || *got.RawAgentChars != 0 {
		t.Fatalf("explicit zero raw_agent_chars was lost: %+v", got)
	}
	for _, value := range []string{"-1", "1.5", "bad", "", "null", "9999999999999999999999999"} {
		c, recorder := searchParseContext(t, "/api/v1/messages/search?raw_agent_chars="+value)
		if _, ok := parseMemorySearchRequest(c); ok {
			t.Fatalf("raw_agent_chars=%q was accepted", value)
		}
		if recorder.Code != http.StatusBadRequest || decodeBody(t, recorder)["code"] != float64(101) ||
			decodeBody(t, recorder)["message"] != invalidRawAgentChars {
			t.Fatalf("raw_agent_chars=%q response=%s", value, recorder.Body.String())
		}
	}
}

func TestSearchMessageValidatesQueryMessageTypes(t *testing.T) {
	c, _ := searchParseContext(t, "/api/v1/messages/search?message_type=raw,memory_facts,observation,memory_topics,memory_transcript,entity,link")
	types := []string{"raw", "memory_facts", "observation", "memory_topics", "memory_transcript", "entity", "link"}
	if got, ok := parseMemorySearchRequest(c); !ok || !reflect.DeepEqual(got.Types, types) {
		t.Fatal(got)
	}
	for _, bad := range []string{"MEMORY_FACTS", "Memory_Facts", "facts", "memory_entity", "memory_link"} {
		c, recorder := searchParseContext(t, "/api/v1/messages/search?message_type="+url.QueryEscape(bad))
		if _, ok := parseMemorySearchRequest(c); ok || decodeBody(t, recorder)["code"] != float64(101) {
			t.Errorf("accepted %q", bad)
		}
	}
}
