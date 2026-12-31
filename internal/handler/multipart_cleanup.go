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

import "github.com/gin-gonic/gin"

// cleanupMultipartForm removes temporary files that ParseMultipartForm spooled
// to disk for the request being handled. net/http's finishRequest normally
// calls RemoveAll on the original request, but AuthMiddleware replaces
// c.Request with a WithContext copy, so the server never sees the parsed
// MultipartForm. Handler-scoped cleanup owns the files it creates.
func cleanupMultipartForm(c *gin.Context) {
	if c == nil || c.Request == nil || c.Request.MultipartForm == nil {
		return
	}
	_ = c.Request.MultipartForm.RemoveAll()
}
