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
	"ragflow/internal/service"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
)

type Handler struct {
	service     *Service
	userService *service.UserService
}

// NewHandler creates the ingestor handler
func NewHandler(svc *Service) *Handler {
	return &Handler{
		service:     svc,
		userService: service.NewUserService(),
	}
}

func (h *Handler) HandleNoRoute(c *gin.Context) {
	common.Respond(c, http.StatusNotFound, 404, nil, "The requested resource was not found")
}
