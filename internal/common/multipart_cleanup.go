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

package common

import "github.com/gin-gonic/gin"

// MultipartFormCleanup removes the temporary files of a parsed multipart form
// once the request is done.
//
// net/http only cleans up the form of the *http.Request it passed to the
// handler. Middleware that replaces c.Request with r.WithContext(...) (the auth
// middleware does, on every authenticated request) makes handlers parse the
// form on a copy, so the server never sees it and every upload part that
// spilled to disk stays in the temp directory. This runs after the handler
// chain, including after a panic, and cleans up whichever request
// c.Request ended up being.
func MultipartFormCleanup() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Deferred so a handler that panics after parsing (and is recovered
		// further up) still has its spilled parts removed. c.Request is read
		// when the chain unwinds, so it is the copy the handlers used.
		defer func() {
			if form := c.Request.MultipartForm; form != nil {
				_ = form.RemoveAll()
			}
		}()
		c.Next()
	}
}
