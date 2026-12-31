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

//go:build desktop

package router

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/webui"
)

// DesktopLoopbackVerifiedKey is set on gin's context after the desktop Host and
// Origin checks pass.
const DesktopLoopbackVerifiedKey = "desktop_loopback_verified"

// ApplyDesktopSecurityMiddleware guards the desktop API against LAN access
// (enforced by binding 127.0.0.1 as well), DNS rebinding (Host allowlist) and
// cross-site browser requests (Origin allowlist). Non-browser local clients
// (curl, Python SDK) send neither Host outside loopback nor an Origin header, so
// they keep working.
func ApplyDesktopSecurityMiddleware(engine *gin.Engine) {
	engine.Use(func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")

		if !webui.IsLoopbackHost(c.Request.Host) {
			// Real HTTP 403 (not the 200 envelope) so browsers, proxies and
			// reverse proxies treat it as an HTTP-layer rejection.
			common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, "desktop API only accepts loopback Host headers")
			c.Abort()
			return
		}
		if origin := strings.TrimSpace(c.GetHeader("Origin")); origin != "" {
			if !isLoopbackOrigin(origin) {
				common.Respond(c, http.StatusForbidden, common.CodeForbidden, nil, "cross-origin requests are not allowed on the desktop API")
				c.Abort()
				return
			}
		}
		c.Set(DesktopLoopbackVerifiedKey, true)
		c.Next()
	})
}

func isLoopbackOrigin(origin string) bool {
	if origin == "null" {
		return false
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return webui.IsLoopbackHost(u.Host)
}
