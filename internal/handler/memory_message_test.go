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
		"pool=200",
		"raw_quota=0",
		"topic_quota=8",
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
	for _, value := range []string{"-1", "1.5", "bad", "", "9999999999999999999999999"} {
		jsonValue := value
		if value == "bad" || value == "" {
			jsonValue = fmt.Sprintf("%q", value)
		}
		body := fmt.Sprintf(`{"question":"What happened?","raw_agent_chars":%s}`, jsonValue)
		for _, req := range []*http.Request{
			httptest.NewRequest(http.MethodGet, "/memories/m/facts?raw_agent_chars="+value, nil),
			httptest.NewRequest(http.MethodPost, "/memories/m/answer", strings.NewReader(body)),
		} {
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			var response struct{ Code common.ErrorCode }
			if json.Unmarshal(w.Body.Bytes(), &response) != nil || w.Code != http.StatusBadRequest || response.Code != common.CodeArgumentError {
				t.Errorf("%s value %q: status=%d response=%s", req.Method, value, w.Code, w.Body.String())
			}
		}
	}
}
