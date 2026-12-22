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

package mcpclient

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ragflow/internal/mcp/forwardheaders"
)

// TestFetchToolsRefusesHeaderBearingCleartextHTTP pins the discovery guard for
// both transports. Discovery runs on the inbound request context, so a
// forwarded value would otherwise reach an http:// endpoint in cleartext; a
// configured header must follow the same rule.
func TestFetchToolsRefusesHeaderBearingCleartextHTTP(t *testing.T) {
	defer allowLoopbackForTests(t)()

	for _, transport := range []string{TransportStreamableHTTP, TransportSSE} {
		t.Run(transport, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				opts FetchOptions
				// forwarded is empty for the configured case so the refusal can
				// only come from the server configuration.
				forwarded map[string]string
			}{
				{name: "forwarded", forwarded: map[string]string{"X-Request-Id": "req-42"}},
				{name: "configured", opts: FetchOptions{Headers: map[string]string{"Authorization": "Bearer mcp-token"}}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						t.Errorf("unexpected %s %s request: discovery must fail before it is sent", r.Method, r.URL.Path)
					}))
					defer srv.Close()

					opts := tc.opts
					opts.URL = srv.URL
					opts.ServerType = transport
					opts.HTTPClient = srv.Client()
					opts.Timeout = 2 * time.Second

					ctx := t.Context()
					if len(tc.forwarded) > 0 {
						ctx = forwardheaders.With(ctx, tc.forwarded)
					}
					_, err := FetchTools(ctx, opts)
					if err == nil || !strings.Contains(err.Error(), "cleartext http") {
						t.Fatalf("FetchTools error=%v, want the cleartext http refusal", err)
					}
				})
			}
		})
	}
}
