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

//go:build !ee

package admin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"

	"github.com/gin-gonic/gin"
)

func TestReportsPreservesHeartbeatResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)
	previousStore := GlobalServerStore
	GlobalServerStore = &ServerStore{servers: make(map[string]*common.BaseMessage)}
	t.Cleanup(func() { GlobalServerStore = previousStore })

	for _, tt := range []struct {
		name    string
		body    string
		status  int
		code    common.ErrorCode
		message string
		data    map[string]any
	}{
		{
			name:    "valid heartbeat retains nonzero code and data",
			body:    `{"report_type":"heartbeat","server_id":"reports-test","server_type":"api"}`,
			status:  http.StatusOK,
			code:    common.CodeLicenseValid,
			message: "License valid",
			data:    map[string]any{},
		},
		{
			name:    "service error retains code and message",
			body:    `{"report_type":"heartbeat","server_id":"reports-test","server_type":"invalid"}`,
			status:  http.StatusOK,
			code:    common.CodeErrorServerStatus,
			message: "unknown server type: invalid",
		},
		{
			name:    "unsupported report remains an HTTP error",
			body:    `{"report_type":"metric"}`,
			status:  http.StatusBadRequest,
			code:    common.CodeBadRequest,
			message: "Unsupported report type: metric",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, "/api/v1/admin/reports", strings.NewReader(tt.body))
			ctx.Request.Header.Set("Content-Type", "application/json")

			(&Handler{service: &Service{}}).Reports(ctx)

			var response struct {
				Code    common.ErrorCode `json:"code"`
				Message string           `json:"message"`
				Data    map[string]any   `json:"data"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
				t.Fatalf("decode response: %v", err)
			}
			if recorder.Code != tt.status || response.Code != tt.code || response.Message != tt.message || !reflect.DeepEqual(response.Data, tt.data) {
				t.Fatalf("status = %d, response = %s; want status %d, code %d, message %q, data %#v", recorder.Code, recorder.Body.String(), tt.status, tt.code, tt.message, tt.data)
			}
		})
	}
}

func TestReportsHardening(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newTestAdminHandler := func(t *testing.T) http.Handler {
		t.Helper()
		previousStore := GlobalServerStore
		GlobalServerStore = &ServerStore{servers: make(map[string]*common.BaseMessage)}
		t.Cleanup(func() { GlobalServerStore = previousStore })

		engine := gin.New()
		return NewRouter(&Handler{service: &Service{}}).Setup(engine)
	}

	t.Run("stamps server receipt timestamp so future client timestamp cannot evade stale cleanup", func(t *testing.T) {
		handler := newTestAdminHandler(t)
		before := time.Now()

		req := httptest.NewRequest(
			http.MethodPost,
			"/api/v1/admin/reports",
			strings.NewReader(`{"report_type":"heartbeat","server_id":"future-node","server_type":"api","timestamp":"2099-01-01T00:00:00Z"}`),
		)
		req.Header.Set("Content-Type", "application/json")
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		after := time.Now()

		if resp.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body = %s", resp.Code, http.StatusOK, resp.Body.String())
		}
		info, ok := GlobalServerStore.GetServerInfo("future-node")
		if !ok {
			t.Fatal("future-node missing from GlobalServerStore")
		}
		if info.Timestamp.Before(before) || info.Timestamp.After(after) {
			t.Fatalf("stored timestamp = %s, want server receipt time within [%s, %s]", info.Timestamp, before, after)
		}

		time.Sleep(2 * time.Millisecond)
		GlobalServerStore.CleanupStaleStatuses(time.Millisecond)
		if _, stillPresent := GlobalServerStore.GetServerInfo("future-node"); stillPresent {
			t.Fatalf("future-node still present after CleanupStaleStatuses (timestamp=%s)", info.Timestamp)
		}
	})

	t.Run("rejects empty and oversized server_id or metadata", func(t *testing.T) {
		handler := newTestAdminHandler(t)

		cases := []struct {
			name string
			body string
		}{
			{
				name: "blank server_id",
				body: `{"report_type":"heartbeat","server_id":"   ","server_type":"api"}`,
			},
			{
				name: "oversized server_id",
				body: fmt.Sprintf(`{"report_type":"heartbeat","server_id":%q,"server_type":"api"}`, strings.Repeat("s", 129)),
			},
			{
				name: "oversized host",
				body: fmt.Sprintf(`{"report_type":"heartbeat","server_id":"node-1","server_type":"api","host":%q}`, strings.Repeat("h", 256)),
			},
			{
				name: "oversized version",
				body: fmt.Sprintf(`{"report_type":"heartbeat","server_id":"node-1","server_type":"api","version":%q}`, strings.Repeat("v", 129)),
			},
			{
				name: "out-of-range port",
				body: `{"report_type":"heartbeat","server_id":"node-1","server_type":"api","port":70000}`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/reports", strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
				resp := httptest.NewRecorder()
				handler.ServeHTTP(resp, req)
				if resp.Code != http.StatusBadRequest {
					t.Fatalf("%s: status = %d, want %d; body = %s", tc.name, resp.Code, http.StatusBadRequest, resp.Body.String())
				}
			})
		}

		if got := len(GlobalServerStore.ListInfos()); got != 0 {
			t.Fatalf("GlobalServerStore len = %d, want 0", got)
		}
	})

	t.Run("accepts only one JSON value per heartbeat", func(t *testing.T) {
		const heartbeat = `{"report_type":"heartbeat","server_id":"node-1","server_type":"api"}`
		for _, tc := range []struct {
			name   string
			suffix string
			status int
		}{
			{"trailing garbage", "xyz", http.StatusBadRequest},
			{"second JSON value", "\n{}", http.StatusBadRequest},
			{"trailing whitespace", " \t\r\n", http.StatusOK},
		} {
			t.Run(tc.name, func(t *testing.T) {
				handler := newTestAdminHandler(t)
				req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/reports", strings.NewReader(heartbeat+tc.suffix))
				req.Header.Set("Content-Type", "application/json")
				resp := httptest.NewRecorder()
				handler.ServeHTTP(resp, req)
				if resp.Code != tc.status {
					t.Errorf("status = %d, want %d; body = %s", resp.Code, tc.status, resp.Body.String())
				}
				if _, stored := GlobalServerStore.GetServerInfo("node-1"); stored != (tc.status == http.StatusOK) {
					t.Errorf("heartbeat stored = %t, want %t", stored, tc.status == http.StatusOK)
				}
			})
		}
	})

	t.Run("rejects oversized JSON request body with 413 for fixed and chunked transfers", func(t *testing.T) {
		t.Setenv("MAX_JSON_CONTENT_LENGTH", "256")
		handler := newTestAdminHandler(t)

		payload := []byte(fmt.Sprintf(
			`{"report_type":"heartbeat","server_id":"oversized-node","server_type":"api","ext":%q}`,
			strings.Repeat("x", 300),
		))

		fixedReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/reports", bytes.NewReader(payload))
		fixedReq.Header.Set("Content-Type", "application/json")
		fixedResp := httptest.NewRecorder()
		handler.ServeHTTP(fixedResp, fixedReq)
		if fixedResp.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("fixed Content-Length status = %d, want %d; body = %s", fixedResp.Code, http.StatusRequestEntityTooLarge, fixedResp.Body.String())
		}

		chunkedReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/reports", bytes.NewReader(payload))
		chunkedReq.ContentLength = -1
		chunkedReq.TransferEncoding = []string{"chunked"}
		chunkedReq.Header.Set("Content-Type", "application/json")
		chunkedResp := httptest.NewRecorder()
		handler.ServeHTTP(chunkedResp, chunkedReq)
		if chunkedResp.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("chunked status = %d, want %d; body = %s", chunkedResp.Code, http.StatusRequestEntityTooLarge, chunkedResp.Body.String())
		}

		trailingWS := []byte(`{"report_type":"heartbeat","server_id":"trailing-ws-node","server_type":"api"}` + strings.Repeat(" ", 300))
		trailingReq := httptest.NewRequest(http.MethodPost, "/api/v1/admin/reports", bytes.NewReader(trailingWS))
		trailingReq.ContentLength = -1
		trailingReq.TransferEncoding = []string{"chunked"}
		trailingReq.Header.Set("Content-Type", "application/json")
		trailingResp := httptest.NewRecorder()
		handler.ServeHTTP(trailingResp, trailingReq)
		if trailingResp.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("chunked trailing whitespace status = %d, want %d; body = %s", trailingResp.Code, http.StatusRequestEntityTooLarge, trailingResp.Body.String())
		}

		if _, exists := GlobalServerStore.GetServerInfo("oversized-node"); exists {
			t.Fatal("oversized-node should not be stored in GlobalServerStore")
		}
		if _, exists := GlobalServerStore.GetServerInfo("trailing-ws-node"); exists {
			t.Fatal("trailing-ws-node should not be stored in GlobalServerStore")
		}
	})

	t.Run("returns 413 for chunked body overflow across other admin JSON handlers", func(t *testing.T) {
		t.Setenv("MAX_JSON_CONTENT_LENGTH", "64")
		h := &Handler{service: &Service{}}
		oversizedBody := fmt.Sprintf(`{"username":"a@example.com","password":%q}`, strings.Repeat("p", 128))

		for _, tc := range []struct {
			name   string
			invoke func(*gin.Context)
		}{
			{name: "CreateUser", invoke: h.CreateUser},
			{name: "SetVariable", invoke: h.SetVariable},
			{name: "UpdateUserActivateStatus", invoke: h.UpdateUserActivateStatus},
		} {
			t.Run(tc.name, func(t *testing.T) {
				engine := gin.New()
				engine.Use(requestBodyLimitMiddleware())
				engine.POST("/test/:user_id", tc.invoke)

				req := httptest.NewRequest(http.MethodPost, "/test/user-1", strings.NewReader(oversizedBody))
				req.ContentLength = -1
				req.TransferEncoding = []string{"chunked"}
				req.Header.Set("Content-Type", "application/json")
				resp := httptest.NewRecorder()
				engine.ServeHTTP(resp, req)
				if resp.Code != http.StatusRequestEntityTooLarge {
					t.Fatalf("%s chunked overflow status = %d, want %d; body = %s", tc.name, resp.Code, http.StatusRequestEntityTooLarge, resp.Body.String())
				}
			})
		}
	})

	t.Run("caps ServerStore capacity by evicting oldest entries with deterministic server_id tie-break", func(t *testing.T) {
		handler := newTestAdminHandler(t)
		const totalNodes = 1030

		for i := 0; i < totalNodes; i++ {
			body := fmt.Sprintf(`{"report_type":"heartbeat","server_id":"node-%04d","server_type":"api"}`, i)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/reports", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
			if resp.Code != http.StatusOK {
				t.Fatalf("node %d: status = %d, want %d", i, resp.Code, http.StatusOK)
			}
		}

		if got := len(GlobalServerStore.ListInfos()); got > 1024 {
			t.Fatalf("GlobalServerStore len = %d, want <= 1024", got)
		}
		if _, ok := GlobalServerStore.GetServerInfo("node-0000"); ok {
			t.Fatal("expected oldest entry node-0000 to be evicted at capacity")
		}
		if _, ok := GlobalServerStore.GetServerInfo("node-1029"); !ok {
			t.Fatal("expected newest entry node-1029 to remain in GlobalServerStore")
		}

		tieStore := &ServerStore{
			servers:    make(map[string]*common.BaseMessage),
			maxEntries: 3,
		}
		sameTS := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
		for _, id := range []string{"node-c", "node-a", "node-b"} {
			if err := tieStore.UpdateServerInfo(id, &common.BaseMessage{
				ServerName: id,
				ServerType: common.ServerTypeAPI,
				Timestamp:  sameTS,
			}); err != nil {
				t.Fatalf("UpdateServerInfo(%s): %v", id, err)
			}
		}
		if err := tieStore.UpdateServerInfo("node-d", &common.BaseMessage{
			ServerName: "node-d",
			ServerType: common.ServerTypeAPI,
			Timestamp:  sameTS.Add(time.Second),
		}); err != nil {
			t.Fatalf("UpdateServerInfo(node-d): %v", err)
		}
		if _, ok := tieStore.GetServerInfo("node-a"); ok {
			t.Fatal("expected smallest server_id node-a to be evicted on equal-timestamp tie")
		}
		for _, keep := range []string{"node-b", "node-c", "node-d"} {
			if _, ok := tieStore.GetServerInfo(keep); !ok {
				t.Fatalf("expected %s to remain after equal-timestamp tie-break", keep)
			}
		}
	})
}
