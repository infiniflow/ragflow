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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/server/config"
	"ragflow/internal/service"
)

func TestIsMemoryServiceNotFound(t *testing.T) {
	notFoundErr := &service.ResourceNotFoundError{Resource: "Memory", ID: "memory-1"}
	if !isMemoryServiceNotFound(fmt.Errorf("wrapped: %w", notFoundErr)) {
		t.Fatal("expected wrapped service not found error to map to not found")
	}
	messageNotFoundErr := &service.ResourceNotFoundError{Resource: "Message", ID: "message-1"}
	if isMemoryServiceNotFound(messageNotFoundErr) {
		t.Fatal("expected non-memory resource not found error to avoid memory 404 mapping")
	}
	if isMemoryServiceNotFound(fmt.Errorf("backend index does not exist")) {
		t.Fatal("backend text should not map to not found without service error type")
	}
}

func TestParseMemoryMessagePath(t *testing.T) {
	tests := []struct {
		name          string
		value         string
		wantMemoryID  string
		wantMessageID int64
		wantErr       bool
	}{
		{name: "valid", value: "memory-1:42", wantMemoryID: "memory-1", wantMessageID: 42},
		{name: "empty", value: "", wantErr: true},
		{name: "missing message id", value: "memory-1:", wantErr: true},
		{name: "missing memory id", value: ":42", wantErr: true},
		{name: "invalid message id", value: "memory-1:not-int", wantErr: true},
		{name: "negative message id", value: "memory-1:-1", wantErr: true},
		{name: "too many separators", value: "memory-1:2:3", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			memoryID, messageID, err := parseMemoryMessagePath(tt.value)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if memoryID != tt.wantMemoryID || messageID != tt.wantMessageID {
				t.Fatalf("got (%q, %d), want (%q, %d)", memoryID, messageID, tt.wantMemoryID, tt.wantMessageID)
			}
		})
	}
}

func TestForgetMessageRejectsMalformedPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	h := NewMemoryHandler(service.NewMemoryService(dao.DB, engine.Get()))
	router.DELETE("/api/v1/messages/:memory_message", func(c *gin.Context) {
		c.Set("user", &entity.User{ID: "user-1"})
		h.ForgetMessage(c)
	})

	req := httptest.NewRequest(http.MethodDelete, "/api/v1/messages/memory-1:not-int", nil)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}

	var res map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if code := common.ErrorCode(res["code"].(float64)); code != common.CodeArgumentError {
		t.Fatalf("code = %v, want %v; body=%s", code, common.CodeArgumentError, w.Body.String())
	}
}

func TestSearchMessageRejectsInvalidSimilarity(t *testing.T) {
	for _, field := range []string{"similarity_threshold", "keywords_similarity_weight"} {
		for _, value := range []string{"-0.1", "1.1", "invalid", "nan", "inf"} {
			t.Run(field+value, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Set("user", &entity.User{ID: "user-1"})
				c.Request = httptest.NewRequest("GET", "/messages/search?"+field+"="+value, nil)
				(&MemoryHandler{}).SearchMessage(c)
				var payload struct{ Code int }
				if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
					t.Fatal(err)
				}
				if payload.Code != 101 {
					t.Fatalf("response=%s", w.Body.String())
				}
			})
		}
	}
}

// TestParseMemoryRetrievalWeights pins the shared query-string defaults and the
// explicit boundary values: omitting either knob yields 0.2 / 0.7, while an
// explicit 0 or 1 is a legitimate request and out-of-range values are rejected
// with the same argument message every endpoint uses.
func TestParseMemoryRetrievalWeights(t *testing.T) {
	for _, tc := range []struct {
		name       string
		query      string
		wantThresh float64
		wantWeight float64
	}{
		{name: "defaults", query: "", wantThresh: 0.2, wantWeight: 0.7},
		{name: "explicit zero and one", query: "?similarity_threshold=0&keywords_similarity_weight=1", wantThresh: 0, wantWeight: 1},
		{name: "explicit one and zero", query: "?similarity_threshold=1&keywords_similarity_weight=0", wantThresh: 1, wantWeight: 0},
		{name: "mid values", query: "?similarity_threshold=0.35&keywords_similarity_weight=0.6", wantThresh: 0.35, wantWeight: 0.6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, "/x"+tc.query, nil)
			threshold, weight, ok := parseMemoryRetrievalWeights(context)
			if !ok {
				t.Fatalf("valid request rejected: %s", recorder.Body.String())
			}
			if threshold != tc.wantThresh || weight != tc.wantWeight {
				t.Fatalf("weights = %v/%v, want %v/%v", threshold, weight, tc.wantThresh, tc.wantWeight)
			}
		})
	}

	for _, tc := range []struct {
		query   string
		message string
	}{
		{query: "similarity_threshold=-0.1", message: "similarity_threshold must be a finite number between 0 and 1"},
		{query: "similarity_threshold=1.1", message: "similarity_threshold must be a finite number between 0 and 1"},
		{query: "similarity_threshold=nan", message: "similarity_threshold must be a finite number between 0 and 1"},
		{query: "similarity_threshold=inf", message: "similarity_threshold must be a finite number between 0 and 1"},
		{query: "similarity_threshold=bad", message: "similarity_threshold must be a finite number between 0 and 1"},
		{query: "keywords_similarity_weight=-0.1", message: "keywords_similarity_weight must be a finite number between 0 and 1"},
		{query: "keywords_similarity_weight=1.1", message: "keywords_similarity_weight must be a finite number between 0 and 1"},
		{query: "keywords_similarity_weight=nan", message: "keywords_similarity_weight must be a finite number between 0 and 1"},
		{query: "keywords_similarity_weight=inf", message: "keywords_similarity_weight must be a finite number between 0 and 1"},
		{query: "keywords_similarity_weight=bad", message: "keywords_similarity_weight must be a finite number between 0 and 1"},
	} {
		t.Run(tc.query, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, "/x?"+tc.query, nil)
			if _, _, ok := parseMemoryRetrievalWeights(context); ok {
				t.Fatalf("%s was accepted", tc.query)
			}
			var payload struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Code != int(common.CodeArgumentError) || payload.Message != tc.message {
				t.Fatalf("payload = %+v, want code 101 message %q", payload, tc.message)
			}
		})
	}
}

// TestParseMemoryPageLimit pins the bounded page parameter: defaults differ per
// endpoint, 1 and 100 are inclusive bounds, and anything else is rejected with
// the key-specific message.
func TestParseMemoryPageLimit(t *testing.T) {
	for _, tc := range []struct {
		name      string
		key       string
		fallback  int
		query     string
		want      int
		wantError string
	}{
		{name: "top_n default", key: "top_n", fallback: 5, query: "", want: 5},
		{name: "limit default", key: "limit", fallback: 10, query: "", want: 10},
		{name: "top_n low bound", key: "top_n", fallback: 5, query: "?top_n=1", want: 1},
		{name: "top_n high bound", key: "top_n", fallback: 5, query: "?top_n=100", want: 100},
		{name: "limit low bound", key: "limit", fallback: 10, query: "?limit=1", want: 1},
		{name: "limit high bound", key: "limit", fallback: 10, query: "?limit=100", want: 100},
		{name: "top_n zero", key: "top_n", fallback: 5, query: "?top_n=0", wantError: "top_n must be between 1 and 100"},
		{name: "top_n above cap", key: "top_n", fallback: 5, query: "?top_n=101", wantError: "top_n must be between 1 and 100"},
		{name: "top_n not a number", key: "top_n", fallback: 5, query: "?top_n=lots", wantError: "top_n must be between 1 and 100"},
		{name: "limit zero", key: "limit", fallback: 10, query: "?limit=0", wantError: "limit must be between 1 and 100"},
		{name: "limit above cap", key: "limit", fallback: 10, query: "?limit=101", wantError: "limit must be between 1 and 100"},
		{name: "limit not a number", key: "limit", fallback: 10, query: "?limit=lots", wantError: "limit must be between 1 and 100"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, "/x"+tc.query, nil)
			got, ok := parseMemoryPageLimit(context, tc.key, tc.fallback)
			if tc.wantError != "" {
				if ok {
					t.Fatalf("%s was accepted as %d", tc.query, got)
				}
				var payload struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
				}
				if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
					t.Fatal(err)
				}
				if payload.Code != int(common.CodeArgumentError) || payload.Message != tc.wantError {
					t.Fatalf("payload = %+v, want code 101 message %q", payload, tc.wantError)
				}
				return
			}
			if !ok || got != tc.want {
				t.Fatalf("limit = %d ok=%v, want %d", got, ok, tc.want)
			}
		})
	}
}

// TestSearchMessageRejectsInvalidTopN pins the endpoint-level limit check on
// /messages/search, including the documented default of 5.
func TestSearchMessageRejectsInvalidTopN(t *testing.T) {
	for _, query := range []string{"top_n=0", "top_n=101", "top_n=abc"} {
		t.Run(query, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Set("user", &entity.User{ID: "user-1"})
			c.Request = httptest.NewRequest("GET", "/messages/search?"+query, nil)
			(&MemoryHandler{}).SearchMessage(c)
			var payload struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Code != int(common.CodeArgumentError) || payload.Message != "top_n must be between 1 and 100" {
				t.Fatalf("response=%s", w.Body.String())
			}
		})
	}
}

// TestParseListMemoryFactsParamsRejectsExperimentKnobs pins the split between
// the two retrieval paths. The ablation knobs (which arm ran, how the arms were
// combined, how deep the pool went, how the page was allocated) are accepted
// only on the internal retrieve endpoint. GET /facts names the offending knob
// instead of dropping it: a silently ignored setting reads as "this knob has no
// effect", which is the worst possible answer for an experiment.
func TestParseListMemoryFactsParamsRejectsExperimentKnobs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, query := range []string{
		"fusion=rrf",
		"arms=semantic",
		"boosts=none",
		"raw_quota=0",
		"topic_quota=8",
		"overview_quota=4",
		"entity_quota=0",
		"observation_quota=0.4",
		"evidence_floor=0.1",
		"superseded_last=on",
	} {
		t.Run(query, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, "/memories/mem-1/facts?"+query, nil)
			if _, _, ok := parseListMemoryFactsParams(context); ok {
				t.Fatalf("%s was accepted on the public endpoint", query)
			}
			var payload struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Code != int(common.CodeArgumentError) {
				t.Fatalf("code = %d, want %d", payload.Code, common.CodeArgumentError)
			}
			if !strings.Contains(payload.Message, "internal/memories") {
				t.Fatalf("message does not point at the internal endpoint: %q", payload.Message)
			}
		})
	}
}

// TestParseListMemoryFactsParamsKeepsProductParameters pins that the split did
// not take the product parameters with it: a temporal filter and a page size
// still parse on /facts.
func TestParseListMemoryFactsParamsKeepsProductParameters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet,
		"/memories/mem-1/facts?as_of=2024-06-01T00:00:00&query_date=2024-06-02T00:00:00&limit=20", nil)
	_, params, ok := parseListMemoryFactsParams(context)
	if !ok {
		t.Fatalf("product parameters were rejected: %s", recorder.Body.String())
	}
	if params["as_of"] != "2024-06-01T00:00:00" || params["query_date"] != "2024-06-02T00:00:00" {
		t.Fatalf("temporal parameters = %v / %v", params["as_of"], params["query_date"])
	}
	if params["top_n"] != 20 {
		t.Fatalf("top_n = %v, want 20", params["top_n"])
	}
}

// TestParseListMemoryFactsParamsIgnoresRetiredQueryParams pins the agreed
// compatibility behaviour for the two query keys that used to name removed
// knobs: they are ignored rather than rejected, and they never reach the
// retrieval parameters.
func TestParseListMemoryFactsParamsIgnoresRetiredQueryParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, query := range []string{"pool=200", "rule_quota=8", "pool=200&rule_quota=8"} {
		t.Run(query, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, "/memories/mem-1/facts?"+query, nil)
			_, params, ok := parseListMemoryFactsParams(context)
			if !ok {
				t.Fatalf("retired query parameter %q was rejected: %s", query, recorder.Body.String())
			}
			if _, present := params["pool"]; present {
				t.Fatalf("pool leaked into retrieve parameters: %v", params)
			}
			if _, present := params["rule_quota"]; present {
				t.Fatalf("rule_quota leaked into retrieve parameters: %v", params)
			}
			if params["top_n"] != 10 {
				t.Fatalf("default limit = %v, want 10", params["top_n"])
			}
		})
	}
}

// TestParseListMemoryFactsParamsDefaultsAndBounds pins the query-string
// contract: default limit 10, bounds enforced with parameter errors, default
// weights, and explicit 0/1 accepted.
func TestParseListMemoryFactsParamsDefaultsAndBounds(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(http.MethodGet, "/memories/mem-1/facts", nil)
	_, params, ok := parseListMemoryFactsParams(context)
	if !ok {
		t.Fatalf("default request rejected: %s", recorder.Body.String())
	}
	if params["top_n"] != 10 || params["offset"] != 0 {
		t.Fatalf("default page = top_n %v offset %v, want 10/0", params["top_n"], params["offset"])
	}
	if params["similarity_threshold"] != memorySimilarityThresholdDefault ||
		params["keywords_similarity_weight"] != memoryKeywordsSimilarityWeightDefault {
		t.Fatalf("default weights = %v/%v", params["similarity_threshold"], params["keywords_similarity_weight"])
	}

	recorderExplicit := httptest.NewRecorder()
	contextExplicit, _ := gin.CreateTestContext(recorderExplicit)
	contextExplicit.Request = httptest.NewRequest(http.MethodGet,
		"/memories/mem-1/facts?limit=100&offset=5&similarity_threshold=0&keywords_similarity_weight=1", nil)
	_, explicitParams, explicitOK := parseListMemoryFactsParams(contextExplicit)
	if !explicitOK {
		t.Fatalf("explicit boundary request rejected: %s", recorderExplicit.Body.String())
	}
	if params := explicitParams; params["top_n"] != 100 || params["offset"] != 5 ||
		params["similarity_threshold"] != 0.0 || params["keywords_similarity_weight"] != 1.0 {
		t.Fatalf("explicit params = %v", explicitParams)
	}

	for _, query := range []string{"limit=0", "limit=101", "limit=lots", "offset=-1"} {
		t.Run(query, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			context, _ := gin.CreateTestContext(recorder)
			context.Request = httptest.NewRequest(http.MethodGet, "/memories/mem-1/facts?"+query, nil)
			if _, _, ok := parseListMemoryFactsParams(context); ok {
				t.Fatalf("%s was accepted", query)
			}
			var payload struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Code != int(common.CodeArgumentError) {
				t.Fatalf("code = %d, want %d", payload.Code, common.CodeArgumentError)
			}
		})
	}
}

func TestMemoryRawAgentCharsParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		query string
		want  any
	}{
		{"", nil},
		{"?raw_agent_chars=0", 0},
		{"?raw_agent_chars=300", 300},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodGet, "/facts"+tc.query, nil)
		_, params, ok := parseListMemoryFactsParams(c)
		if !ok || params["raw_agent_chars"] != tc.want || params["raw_quota"] != nil {
			t.Errorf("%q: unexpected facts parameters %v", tc.query, params)
		}
	}
}

func TestMemoryRejectsInvalidRawAgentChars(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &MemoryHandler{}
	router := gin.New()
	router.GET("/memories/:memory_id/facts", h.ListMemoryFacts)
	router.POST("/memories/:memory_id/answer", h.AnswerMemory)
	router.POST("/memories/:memory_id/retrieve", h.RetrieveMemoryFacts)
	router.POST("/internal/memories/:memory_id/retrieve", h.RetrieveMemoryFacts)
	for _, value := range []string{"-1", "1.5", "bad", "", "null", "9999999999999999999999999"} {
		jsonValue := value
		if value == "bad" || value == "" {
			jsonValue = fmt.Sprintf("%q", value)
		}
		body := fmt.Sprintf(`{"question":"What happened?","raw_agent_chars":%s}`, jsonValue)
		for _, req := range []*http.Request{
			httptest.NewRequest(http.MethodGet, "/memories/m/facts?raw_agent_chars="+value, nil),
			httptest.NewRequest(http.MethodPost, "/memories/m/answer", strings.NewReader(body)),
			httptest.NewRequest(http.MethodPost, "/memories/m/retrieve", strings.NewReader(body)),
			httptest.NewRequest(http.MethodPost, "/internal/memories/m/retrieve", strings.NewReader(body)),
		} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			var response struct{ Code common.ErrorCode }
			if json.Unmarshal(w.Body.Bytes(), &response) != nil || w.Code != http.StatusBadRequest || response.Code != common.CodeArgumentError {
				t.Errorf("%s %s value %q: status=%d response=%s", req.Method, req.URL.Path, value, w.Code, w.Body.String())
			}
		}
	}
}

func TestGetEndpointsValidateCanonicalMessageTypes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setupMemoryMessageTestDB := func() *MemoryHandler {
		return NewMemoryHandler(service.NewMemoryService(dao.DB, engine.Get()))
	}
	h := setupMemoryMessageTestDB()

	for _, query := range []string{
		"?message_type=MEMORY_FACTS",
		"?message_type=memory_facts,Raw",
		"?message_type=facts",
	} {
		for _, ep := range []struct {
			name string
			call func(*gin.Context)
			path string
		}{
			{"facts", h.ListMemoryFacts, "/memories/mem-1/facts" + query},
			{"search", h.SearchMessage, "/messages/search" + query},
		} {
			t.Run(ep.name+query, func(t *testing.T) {
				w := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(w)
				c.Set("user", &entity.User{ID: "user-1"})
				c.Params = gin.Params{{Key: "memory_id", Value: "mem-1"}}
				c.Request = httptest.NewRequest(http.MethodGet, ep.path, nil)
				ep.call(c)
				var payload struct{ Code int }
				if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
					t.Fatal(err)
				}
				if payload.Code != int(common.CodeArgumentError) {
					t.Fatalf("%s %s: response=%s, want code 101", ep.name, query, w.Body.String())
				}
			})
		}
	}

	// Repeated and comma-separated canonical lowercase values remain accepted.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/memories/mem-1/facts?message_type=raw,memory_facts&message_type=observation", nil)
	filterDict, _, ok := parseListMemoryFactsParams(c)
	if !ok {
		t.Fatalf("canonical GET list rejected: %s", w.Body.String())
	}
	got, _ := filterDict["message_type"].([]string)
	if strings.Join(got, ",") != "raw,memory_facts,observation" {
		t.Fatalf("parsed message_type = %v", got)
	}
}

func TestAnswerMemoryReportsInvalidArguments(t *testing.T) {
	db := setupProviderHandlerTestDB(t)
	seedProviderHandlerModel(t, db)
	if err := db.AutoMigrate(&entity.Memory{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Memory{ID: "m", Name: "Memory", TenantID: "tenant-1", UserID: "user-1"}).Error; err != nil {
		t.Fatal(err)
	}
	handler := NewMemoryHandler(service.NewMemoryService(db, nil))
	router := gin.New()
	router.POST("/memories/:memory_id/answer", handler.AnswerMemory)

	for _, tc := range []struct{ body, field string }{
		{`{"question":"What happened?","types":["not found"]}`, "message_type"},
		{`{"question":"What happened?","as_of":"yesterday"}`, "as_of"},
		{`{"question":"What happened?","max_tokens":7}`, "max_tokens"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/memories/m/answer", strings.NewReader(tc.body))
		req = req.WithContext(permission.WithIdentity(t.Context(), "user-1", "tenant-1"))
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		resp := decodeBody(t, recorder)
		if resp["code"] != float64(common.CodeArgumentError) || !strings.Contains(fmt.Sprint(resp["message"]), tc.field) {
			t.Errorf("%s: got %s, want argument error for %s", tc.body, recorder.Body.String(), tc.field)
		}
	}
}

func TestAddMessageIngestLimits(t *testing.T) {
	db := setupProviderHandlerTestDB(t)
	seedProviderHandlerModel(t, db)
	if err := db.AutoMigrate(&entity.Memory{}, &entity.Task{}, &entity.MemoryTask{}, &entity.MemoryConsolidation{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Memory{ID: "a", Name: "Memory", TenantID: "tenant-1", UserID: "user-1", Permissions: "me"}).Error; err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultMemoryIngestConfig()
	cfg.MaxMemoryIDs, cfg.MaxBatchTurns, cfg.MaxBatchChars = 1, 2, 4
	h := NewMemoryHandler(service.NewMemoryService(db, nil, service.WithMemoryIngestConfig(cfg)))
	router := gin.New()
	router.POST("/api/v1/messages", h.AddMessage)

	var queued int64
	for _, tc := range []struct {
		name   string
		body   string
		code   common.ErrorCode
		detail string
	}{
		{"too many distinct IDs", `"memory_id":["a, a","b"],"user_input":"问","agent_response":"答"`, common.CodeArgumentError, "max_memory_ids"},
		{"too many turns", `"memory_id":"a","messages":[{"user_input":"问"},{"user_input":"问"},{"user_input":"问"}]`, common.CodeArgumentError, "max_batch_turns"},
		{"too many runes in the batch", `"memory_id":"a","messages":[{"user_input":"问问","agent_response":"🙂"},{"user_input":"问","agent_response":"答"}]`, common.CodeArgumentError, "max_batch_chars"},
		{"too many runes in a single turn", `"memory_id":"a","user_input":"问🙂问","agent_response":"答答"`, common.CodeArgumentError, "max_batch_chars"},
		{"at the caps with repeated IDs", `"memory_id":["a, a"," a "],"messages":[{"user_input":"问🙂"},{"agent_response":"答答"}]`, common.CodeServerError, "message store is not initialized"},
		{"single turn at the rune cap", `"memory_id":"a","user_input":"问🙂","agent_response":"答答"`, common.CodeServerError, "message store is not initialized"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"agent_id":"agent-1","session_id":"session-1",` + tc.body + "}"
			req := httptest.NewRequest(http.MethodPost, "/api/v1/messages", strings.NewReader(body))
			req = req.WithContext(permission.WithIdentity(t.Context(), "user-1", "tenant-1"))
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			resp := decodeBody(t, recorder)
			if resp["code"] != float64(tc.code) || !strings.Contains(fmt.Sprint(resp["message"]), tc.detail) {
				t.Fatalf("response = %s, want code %d and %s", recorder.Body, tc.code, tc.detail)
			}
			// Requests within the caps reach the queue. The nil document store
			// then fails the raw write, leaving the task available to count.
			if tc.code == common.CodeServerError {
				queued++
			}
			var failed int64
			if err := db.Model(&entity.MemoryTask{}).Where("state = ? AND attempt_count = 0", entity.MemoryTaskStateFailed).Count(&failed).Error; err != nil || failed != queued {
				t.Fatalf("failed raw writes %d, want %d: %v", failed, queued, err)
			}
			for _, model := range []any{&entity.Task{}, &entity.MemoryTask{}} {
				var count int64
				if err := db.Model(model).Count(&count).Error; err != nil || count != queued {
					t.Fatalf("%T count = %d, err = %v, want %d", model, count, err, queued)
				}
			}
		})
	}
}

type consolidationResetStore struct {
	mockDocEngine
	engineType string
	cleared    bool
}

func (e *consolidationResetStore) GetType() string { return e.engineType }

func (e *consolidationResetStore) UpdateChunks(_ context.Context, _ map[string]any, values map[string]any, _, _ string) error {
	if engine.IsOceanBaseFamily(e.engineType) {
		e.cleared = values["remove"] == "consolidation_failed_at"
	} else {
		e.cleared = values["consolidation_failed_at"] == ""
	}
	return nil
}

func TestMemoryConsolidationEndpointsReportInsertFailure(t *testing.T) {
	db := setupProviderHandlerTestDB(t)
	seedProviderHandlerModel(t, db)
	if err := db.AutoMigrate(&entity.Memory{}, &entity.Task{}, &entity.MemoryTask{}, &entity.MemoryConsolidation{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&entity.Memory{ID: "m", Name: "memory", TenantID: "tenant-1", UserID: "user-1", Permissions: "me"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TRIGGER reject_task BEFORE INSERT ON memory_task BEGIN SELECT RAISE(FAIL, 'cannot queue'); END").Error; err != nil {
		t.Fatal(err)
	}
	store := &consolidationResetStore{engineType: "seekdb"}
	h := NewMemoryHandler(service.NewMemoryService(db, store))
	router := gin.New()
	router.POST("/memories/:memory_id/consolidate", h.TriggerMemoryConsolidation)
	router.POST("/memories/:memory_id/consolidation/reset", h.ResetMemoryConsolidation)
	for _, path := range []string{"consolidate", "consolidation/reset"} {
		req := httptest.NewRequest(http.MethodPost, "/memories/m/"+path, nil)
		req = req.WithContext(permission.WithIdentity(t.Context(), "user-1", "tenant-1"))
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		resp := decodeBody(t, recorder)
		if resp["code"] != float64(common.CodeServerError) || !strings.Contains(fmt.Sprint(resp["message"]), "cannot queue") {
			t.Fatalf("%s: %v", path, resp)
		}
	}
	if !store.cleared {
		t.Fatal("reset never reached the row store")
	}
	for _, model := range []any{&entity.Task{}, &entity.MemoryTask{}, &entity.MemoryConsolidation{}} {
		var n int64
		if err := db.Model(model).Count(&n).Error; err != nil || n != 0 {
			t.Fatalf("partial insert %T: %d, %v", model, n, err)
		}
	}
}
