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

package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/handler"
)

func TestRouterSetupRegistersDatasetSearchRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	engine := gin.New()
	r := &Router{
		authHandler:     handler.NewAuthHandler(),
		datasetsHandler: handler.NewDatasetsHandler(nil, nil),
	}
	r.Setup(engine)

	for _, path := range []string{"/api/v1/datasets/dataset-1/search", "/api/v1/datasets/search", "/api/v1/retrieval"} {
		resp := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, nil)
		engine.ServeHTTP(resp, req)
		if resp.Code == http.StatusNotFound {
			t.Fatalf("POST %s returned 404", path)
		}
		if resp.Code != http.StatusUnauthorized {
			t.Fatalf("POST %s status=%d body=%s; want auth middleware to handle registered route", path, resp.Code, resp.Body.String())
		}
	}
}
