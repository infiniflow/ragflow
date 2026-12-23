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
	"github.com/gin-gonic/gin"

	"ragflow/internal/mcp/forwardheaders"
)

// forwardHeadersMiddleware copies the headers named in MCP_FORWARD_HEADERS from
// the inbound request onto its context. Agent runs read them back when they call
// MCP servers, so a per-request identity such as a session id reaches every
// tools/list and tools/call the run makes, including the ones a sub-agent makes
// because the context is passed down unchanged.
//
// The middleware is inert unless the deployment configures at least one header.
// The public agent webhook is excluded: it authenticates a trigger capability
// and takes its inputs from the payload, so a header sent there is not part of
// that contract and must not reach the run's MCP traffic.
func forwardHeadersMiddleware(names []string) gin.HandlerFunc {
	allowlist := forwardheaders.NewAllowlist(names)
	return func(c *gin.Context) {
		if allowlist.Empty() || c.FullPath() == agentWebhookRoute {
			c.Next()
			return
		}
		if headers := allowlist.Collect(c.Request.Header); len(headers) > 0 {
			c.Request = c.Request.WithContext(forwardheaders.With(c.Request.Context(), headers))
		}
		c.Next()
	}
}
