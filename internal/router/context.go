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
	"strings"

	"github.com/gin-gonic/gin"
)

const contextAPIPathPrefix = "/api/v1"

// registerContextRoutes mounts the read-only Context API catalog and every
// registered operation on the authenticated v1 group.
func registerContextRoutes(v1 *gin.RouterGroup, r *Router) {
	if r.contextHandler == nil {
		return
	}
	v1.GET("/context/capabilities", r.contextHandler.Capabilities)
	for _, op := range r.contextHandler.Operations() {
		path := strings.TrimPrefix(op.Path, contextAPIPathPrefix)
		v1.Handle(op.Method, path, r.contextHandler.Invoke(op))
	}
}
