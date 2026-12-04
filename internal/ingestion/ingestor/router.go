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

package ingestor

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// Router admin router
type Router struct {
	handler *Handler
}

// NewRouter create admin router
func NewRouter(handler *Handler) *Router {
	return &Router{
		handler: handler,
	}
}

// Setup registers routes and returns the handler for the ingestor listener.
func (r *Router) Setup(engine *gin.Engine) http.Handler {
	// A registered path with the wrong method must return 405 + Allow rather
	// than falling through to the catch-all 404.
	engine.HandleMethodNotAllowed = true

	handler := SetupEERouter(engine, r.handler.service)

	// Handle undefined routes
	engine.NoRoute(r.handler.HandleNoRoute)
	return handler
}
