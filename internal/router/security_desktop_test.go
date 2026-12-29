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
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDesktopSecurityMiddlewareHostAndOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name   string
		host   string
		origin string
		want   int
	}{
		{"loopback host no origin", "127.0.0.1:9380", "", http.StatusOK},
		{"localhost host", "localhost:9380", "", http.StatusOK},
		{"ipv6 loopback host", "[::1]:9380", "", http.StatusOK},
		{"dns rebinding host rejected", "evil.example.com", "", http.StatusForbidden},
		{"lan ip host rejected", "192.168.1.20:9380", "", http.StatusForbidden},
		{"cross site origin rejected", "127.0.0.1:9380", "https://evil.example", http.StatusForbidden},
		{"null origin rejected", "127.0.0.1:9380", "null", http.StatusForbidden},
		{"same loopback origin allowed", "127.0.0.1:40000", "http://127.0.0.1:40000", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			ApplyDesktopSecurityMiddleware(r)
			r.GET("/ping", func(c *gin.Context) {
				c.JSON(http.StatusOK, gin.H{"verified": c.GetBool(DesktopLoopbackVerifiedKey)})
			})
			req := httptest.NewRequest(http.MethodGet, "/ping", nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, w.Body.String())
			}
			if tc.want == http.StatusOK && w.Header().Get("Content-Security-Policy") == "" {
				t.Fatal("expected security headers on desktop API responses")
			}
		})
	}
}
