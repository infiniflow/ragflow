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
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/server"
	"ragflow/internal/storage"

	"github.com/gin-gonic/gin"
)

func TestGetServicesByType(t *testing.T) {
	if server.GetConfig() == nil {
		if err := server.Init(""); err != nil {
			t.Fatal(err)
		}
	}
	previousStore := GlobalServerStore
	now := time.Now()
	GlobalServerStore = &ServerStore{servers: map[string]*common.BaseMessage{
		"api-1":    {ServerName: "api-1", ServerType: common.ServerTypeAPI, Timestamp: now},
		"api-2":    {ServerName: "api-2", ServerType: common.ServerTypeAPI, Timestamp: now.Add(-10 * server.GetConfig().GetHeartbeatInterval())},
		"syncer-1": {ServerName: "syncer-1", ServerType: common.ServerTypeFileSyncer, Timestamp: now},
	}}
	t.Cleanup(func() { GlobalServerStore = previousStore })

	// The other infrastructure backends are deliberately not initialized.
	factory := storage.GetStorageFactory()
	original := factory.GetStorage()
	factory.SetStorage(storage.NewMemoryStorage())
	t.Cleanup(func() { factory.SetStorage(original) })

	router := gin.New()
	handler := &Handler{service: &Service{}}
	router.GET("/api/v1/admin/service-types/:service_type", handler.GetServicesByType)
	for _, tc := range []struct {
		serviceType string
		want        map[string]string
	}{
		{"api", map[string]string{"api-1": "alive", "api-2": "timeout"}},
		{"storage_engine", map[string]string{"memory_storage": "alive"}},
		{"api-1", map[string]string{}},
	} {
		t.Run(tc.serviceType, func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/admin/service-types/"+tc.serviceType, nil))
			var response struct {
				Code common.ErrorCode `json:"code"`
				Data []ServiceStatus  `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusOK || response.Code != common.CodeSuccess || response.Data == nil {
				t.Fatalf("expected a successful list, got HTTP %d %s", rec.Code, rec.Body.String())
			}
			got := make(map[string]string)
			for _, status := range response.Data {
				if status.Type != tc.serviceType {
					t.Fatalf("got type %q, want %q", status.Type, tc.serviceType)
				}
				got[status.Name] = status.Status
			}
			if len(response.Data) != len(tc.want) || !maps.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", response.Data, tc.want)
			}
		})
	}
}
