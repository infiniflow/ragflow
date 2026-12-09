package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

func TestParseListMemoryFactsParamsPreservesZeroQuotas(t *testing.T) {
	gin.SetMode(gin.TestMode)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/memories/mem-1/facts?raw_quota=0&topic_quota=0&entity_quota=0", nil)
	_, params, ok := parseListMemoryFactsParams(c)
	if !ok {
		t.Fatalf("parseListMemoryFactsParams() rejected explicit 0 quotas: %s", w.Body.String())
	}
	for _, key := range []string{"raw_quota", "topic_quota", "entity_quota"} {
		value, exists := params[key]
		if !exists {
			t.Fatalf("params[%q] omitted, explicit 0 must survive", key)
		}
		if value != 0 {
			t.Fatalf("params[%q] = %#v, want 0", key, value)
		}
	}

	wOmitted := httptest.NewRecorder()
	cOmitted, _ := gin.CreateTestContext(wOmitted)
	cOmitted.Request = httptest.NewRequest(http.MethodGet, "/memories/mem-1/facts?raw_quota=6", nil)
	_, paramsOmitted, ok := parseListMemoryFactsParams(cOmitted)
	if !ok {
		t.Fatalf("parseListMemoryFactsParams() failed: %s", wOmitted.Body.String())
	}
	if paramsOmitted["raw_quota"] != 6 {
		t.Fatalf("params[raw_quota] = %#v, want 6", paramsOmitted["raw_quota"])
	}
	if _, exists := paramsOmitted["topic_quota"]; exists {
		t.Fatalf("omitted topic_quota unexpectedly populated: %#v", paramsOmitted["topic_quota"])
	}

	for _, query := range []string{"raw_quota=-1", "topic_quota=bad", "entity_quota=-3"} {
		t.Run("reject_"+query, func(t *testing.T) {
			wErr := httptest.NewRecorder()
			cErr, _ := gin.CreateTestContext(wErr)
			cErr.Params = gin.Params{{Key: "memory_id", Value: "mem-1"}}
			cErr.Request = httptest.NewRequest(http.MethodGet, "/memories/mem-1/facts?"+query, nil)
			(&MemoryHandler{}).ListMemoryFacts(cErr)
			var payload struct{ Code int }
			if err := json.Unmarshal(wErr.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if payload.Code != int(common.CodeArgumentError) {
				t.Fatalf("code = %d, want %d; body=%s", payload.Code, common.CodeArgumentError, wErr.Body.String())
			}
		})
	}
}
