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
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/handler"
)

func TestRouteGuard_BaselineBudget(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	r := &Router{authHandler: handler.NewAuthHandler()}
	r.Setup(engine)

	if err := ValidateRouteBudget(engine, r.ContractedRoutes(), LegacyRoutesBaseline); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRouteBudget_Rules(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("rejects new undocumented route", func(t *testing.T) {
		engine := gin.New()
		engine.GET("/api/v1/legacy", func(c *gin.Context) {})
		engine.POST("/api/v1/undocumented", func(c *gin.Context) {})

		err := ValidateRouteBudget(engine, map[string]bool{}, map[string]bool{
			"GET /api/v1/legacy": true,
		})
		if err == nil || !strings.Contains(err.Error(), "POST /api/v1/undocumented") {
			t.Fatalf("expected error mentioning POST /api/v1/undocumented, got %v", err)
		}
	})

	t.Run("rejects migrated route left in baseline", func(t *testing.T) {
		engine := gin.New()
		engine.GET("/api/v1/migrated", func(c *gin.Context) {})

		err := ValidateRouteBudget(engine, map[string]bool{
			"GET /api/v1/migrated": true,
		}, map[string]bool{
			"GET /api/v1/migrated": true,
		})
		if err == nil || !strings.Contains(err.Error(), "migrated routes still listed") {
			t.Fatalf("expected stale migrated baseline error, got %v", err)
		}
	})

	t.Run("rejects removed route left in baseline", func(t *testing.T) {
		engine := gin.New()
		err := ValidateRouteBudget(engine, map[string]bool{}, map[string]bool{
			"DELETE /api/v1/removed": true,
		})
		if err == nil || !strings.Contains(err.Error(), "DELETE /api/v1/removed") {
			t.Fatalf("expected removed baseline error, got %v", err)
		}
	})

	t.Run("exempts only exact GET /openapi.json and GET /docs", func(t *testing.T) {
		engine := gin.New()
		engine.GET("/openapi.json", func(c *gin.Context) {})
		engine.GET("/docs", func(c *gin.Context) {})
		if err := ValidateRouteBudget(engine, map[string]bool{}, map[string]bool{}); err != nil {
			t.Fatalf("expected exact GET docs routes to pass, got %v", err)
		}

		engine2 := gin.New()
		engine2.POST("/docs", func(c *gin.Context) {})
		engine2.GET("/docs/extra", func(c *gin.Context) {})
		err := ValidateRouteBudget(engine2, map[string]bool{}, map[string]bool{})
		if err == nil || !strings.Contains(err.Error(), "POST /docs") || !strings.Contains(err.Error(), "GET /docs/extra") {
			t.Fatalf("expected non-exact docs routes to be rejected, got %v", err)
		}
	})
}

func TestIsDocsRoute(t *testing.T) {
	if !isDocsRoute(http.MethodGet, "/openapi.json") || !isDocsRoute(http.MethodGet, "/docs") {
		t.Fatal("expected exact GET /openapi.json and GET /docs to be recognized")
	}
	if isDocsRoute(http.MethodPost, "/docs") || isDocsRoute(http.MethodGet, "/docs/swagger") {
		t.Fatal("non-exact docs routes must not be exempted")
	}
}
