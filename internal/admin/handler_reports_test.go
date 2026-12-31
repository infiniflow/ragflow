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
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"ragflow/internal/common"

	"github.com/gin-gonic/gin"
)

const reportsPath = "/api/v1/admin/reports"

func newReportsHandler(t *testing.T) http.Handler {
	t.Helper()
	gin.SetMode(gin.TestMode)
	previousStore := GlobalServerStore
	GlobalServerStore = &ServerStore{servers: make(map[string]*common.BaseMessage)}
	t.Cleanup(func() { GlobalServerStore = previousStore })
	return NewRouter(&Handler{service: &Service{}}).Setup(gin.New())
}

func TestReportsPreservesHeartbeatResponse(t *testing.T) {
	handler := newReportsHandler(t)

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
			recorder := serveAdminJSON(handler, http.MethodPost, reportsPath, tt.body, false)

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

func TestReportsHardeningReceiptTime(t *testing.T) {
	handler := newReportsHandler(t)
	const body = `{"report_type":"heartbeat","server_id":"future-node","server_type":"api","timestamp":"2099-01-01T00:00:00Z"}`
	before := time.Now()
	resp := serveAdminJSON(handler, http.MethodPost, reportsPath, body, false)
	after := time.Now()

	if resp.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body = %s", resp.Code, resp.Body.String())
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
}

func TestReportsHardeningInvalidMetadata(t *testing.T) {
	handler := newReportsHandler(t)
	for _, tc := range []struct {
		name string
		body string
	}{
		{"blank server_id", `{"report_type":"heartbeat","server_id":"   ","server_type":"api"}`},
		{"oversized server_id", fmt.Sprintf(`{"report_type":"heartbeat","server_id":%q,"server_type":"api"}`, strings.Repeat("s", 129))},
		{"oversized host", fmt.Sprintf(`{"report_type":"heartbeat","server_id":"node-1","server_type":"api","host":%q}`, strings.Repeat("h", 256))},
		{"oversized version", fmt.Sprintf(`{"report_type":"heartbeat","server_id":"node-1","server_type":"api","version":%q}`, strings.Repeat("v", 129))},
		{"out-of-range port", `{"report_type":"heartbeat","server_id":"node-1","server_type":"api","port":70000}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := serveAdminJSON(handler, http.MethodPost, reportsPath, tc.body, false)
			if resp.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body = %s", resp.Code, resp.Body.String())
			}
		})
	}
	if got := len(GlobalServerStore.ListInfos()); got != 0 {
		t.Fatalf("GlobalServerStore len = %d, want 0", got)
	}
}

func TestReportsHardeningSingleJSONValue(t *testing.T) {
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
			handler := newReportsHandler(t)
			resp := serveAdminJSON(handler, http.MethodPost, reportsPath, heartbeat+tc.suffix, false)
			if resp.Code != tc.status {
				t.Errorf("status = %d, want %d; body = %s", resp.Code, tc.status, resp.Body.String())
			}
			if _, stored := GlobalServerStore.GetServerInfo("node-1"); stored != (tc.status == http.StatusOK) {
				t.Errorf("heartbeat stored = %t, want %t", stored, tc.status == http.StatusOK)
			}
		})
	}
}

func TestReportsHardeningBodyLimit(t *testing.T) {
	t.Setenv("MAX_JSON_CONTENT_LENGTH", "256")
	payload := fmt.Sprintf(`{"report_type":"heartbeat","server_id":"oversized-node","server_type":"api","ext":%q}`, strings.Repeat("x", 300))
	padded := `{"report_type":"heartbeat","server_id":"trailing-ws-node","server_type":"api"}` + strings.Repeat(" ", 300)

	for _, tc := range []struct {
		name    string
		body    string
		chunked bool
	}{
		{"fixed length", payload, false},
		{"chunked", payload, true},
		{"fixed length with trailing whitespace", padded, false},
		{"chunked with trailing whitespace", padded, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := newReportsHandler(t)
			resp := serveAdminJSON(handler, http.MethodPost, reportsPath, tc.body, tc.chunked)
			if resp.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("status = %d, want 413; body = %s", resp.Code, resp.Body.String())
			}
			if got := len(GlobalServerStore.ListInfos()); got != 0 {
				t.Errorf("stored %d oversized reports, want 0", got)
			}
		})
	}
}

func TestReportsHardeningStoreCapacity(t *testing.T) {
	handler := newReportsHandler(t)
	const totalNodes = 1030
	for i := 0; i < totalNodes; i++ {
		body := fmt.Sprintf(`{"report_type":"heartbeat","server_id":"node-%04d","server_type":"api"}`, i)
		resp := serveAdminJSON(handler, http.MethodPost, reportsPath, body, false)
		if resp.Code != http.StatusOK {
			t.Fatalf("node %d: status = %d, want 200", i, resp.Code)
		}
	}

	if got := len(GlobalServerStore.ListInfos()); got != 1024 {
		t.Fatalf("GlobalServerStore len = %d, want 1024", got)
	}
	if _, ok := GlobalServerStore.GetServerInfo("node-0000"); ok {
		t.Fatal("expected oldest entry node-0000 to be evicted at capacity")
	}
	if _, ok := GlobalServerStore.GetServerInfo("node-1029"); !ok {
		t.Fatal("expected newest entry node-1029 to remain in GlobalServerStore")
	}
}

func TestServerStoreEvictsSmallestIDOnTimestampTie(t *testing.T) {
	store := &ServerStore{maxEntries: 3}
	sameTS := time.Date(2026, 12, 30, 0, 0, 0, 0, time.UTC)
	for _, id := range []string{"node-c", "node-a", "node-b", "node-d"} {
		if err := store.UpdateServerInfo(id, &common.BaseMessage{
			ServerName: id,
			ServerType: common.ServerTypeAPI,
			Timestamp:  sameTS,
		}); err != nil {
			t.Fatalf("UpdateServerInfo(%s): %v", id, err)
		}
	}
	if _, ok := store.GetServerInfo("node-a"); ok {
		t.Fatal("expected smallest server_id node-a to be evicted on equal-timestamp tie")
	}
	for _, keep := range []string{"node-b", "node-c", "node-d"} {
		if _, ok := store.GetServerInfo(keep); !ok {
			t.Fatalf("expected %s to remain after equal-timestamp tie-break", keep)
		}
	}
}
