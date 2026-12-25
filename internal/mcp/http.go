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

package mcp

import (
	"context"
	"crypto/rand"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"ragflow/internal/permission"
)

// Options selects the MCP HTTP transport (SSE and/or StreamableHTTP) and
// JSONResponse modes.
type Options struct{ SSE, StreamableHTTP, JSONResponse bool }

type sseSession struct {
	owner     string
	transport *sdk.SSEServerTransport
}

// Handler owns the transport sessions. Close cancels active requests and streams.
type Handler struct {
	handler http.Handler
	cancel  context.CancelFunc
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) { h.handler.ServeHTTP(w, r) }
func (h *Handler) Close() error                                     { h.cancel(); return nil }

// Credential extracts supported Bearer or API-key header credentials without
// accepting arbitrary Authorization schemes. Self-host mode supplies its key
// in the resolver.
func Credential(headers http.Header) string {
	auth := strings.TrimSpace(headers.Get("Authorization"))
	if len(auth) >= 7 && strings.EqualFold(auth[:7], "Bearer ") {
		if token := strings.TrimSpace(auth[7:]); token != "" {
			return token
		}
	}
	for _, name := range []string{"api_key", "X-API-Key", "Api-Key"} {
		if token := strings.TrimSpace(headers.Get(name)); token != "" {
			return token
		}
	}
	return ""
}

// NewHandler authenticates every request and binds legacy SSE sessions to their
// owner. Wire framing, initialization and dispatch remain SDK responsibilities.
func NewHandler(resolve func(context.Context, string) (string, error), connector func() Connector, opts Options) *Handler {
	return newHandler(resolve, func(ctx context.Context) *sdk.Server { return newServer(ctx, connector()) }, opts)
}

// NewMemoryHandler serves the read-only Memory MCP tool group. The target
// memory is a trusted entrypoint binding and never a tool argument.
func NewMemoryHandler(resolve func(context.Context, string) (string, error), connector MemoryConnector, memoryID string, opts Options) *Handler {
	return NewMemoryHandlerWithTools(resolve, connector, memoryID, opts, nil)
}

// NewMemoryHandlerWithTools serves the same read-only Memory group with an
// optional enabled-tool filter. A nil map enables every tool; an empty map
// disables tools/list and tools/call while keeping the MCP transport usable.
func NewMemoryHandlerWithTools(resolve func(context.Context, string) (string, error), connector MemoryConnector, memoryID string, opts Options, enabledTools map[string]bool) *Handler {
	return newHandler(resolve, func(ctx context.Context) *sdk.Server { return newMemoryServer(ctx, connector, memoryID, enabledTools) }, opts)
}

func newHandler(resolve func(context.Context, string) (string, error), serverFor func(context.Context) *sdk.Server, opts Options) *Handler {
	lifetime, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	sessions := make(map[string]sseSession)
	streamable := sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server {
		return serverFor(r.Context())
	}, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: opts.JSONResponse, MaxRequestBodyBytes: 1 << 20, PropagateRequestCancellation: true})
	mux := http.NewServeMux()
	if opts.StreamableHTTP {
		mux.Handle("/mcp", streamable)
		mux.Handle("/mcp/", streamable)
	}
	if opts.SSE {
		mux.HandleFunc("GET /sse", func(w http.ResponseWriter, r *http.Request) {
			id := rand.Text()
			transport := &sdk.SSEServerTransport{Endpoint: "/messages/?session_id=" + url.QueryEscape(id), Response: w, MaxRequestBodyBytes: 1 << 20}
			owner := permission.UserIDFromContext(r.Context())
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-cache")
			// Hold the registry lock through Connect: it publishes the endpoint before
			// returning, so a fast client's first POST must wait until it is ready.
			mu.Lock()
			session, err := serverFor(r.Context()).Connect(r.Context(), transport, nil)
			if err == nil {
				sessions[id] = sseSession{owner, transport}
			}
			mu.Unlock()
			if err != nil {
				return
			}
			defer func() { mu.Lock(); delete(sessions, id); mu.Unlock(); session.Close() }()
			stop := context.AfterFunc(r.Context(), func() { session.Close() })
			defer stop()
			session.Wait()
		})
		mux.HandleFunc("POST /messages/", func(w http.ResponseWriter, r *http.Request) {
			media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || media != "application/json" {
				http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
				return
			}
			id := r.URL.Query().Get("session_id")
			if id == "" {
				id = r.URL.Query().Get("sessionid")
			}
			mu.Lock()
			session, ok := sessions[id]
			mu.Unlock()
			if !ok || session.owner != permission.UserIDFromContext(r.Context()) {
				http.Error(w, "session not found", http.StatusNotFound)
				return
			}
			session.transport.ServeHTTP(w, r)
		})
	}
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Apply the SDK's localhost protection before authentication on BOTH
		// transports; the custom SSE transport does not pass through its handler.
		if local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr); ok && local.IP.IsLoopback() {
			host := (&url.URL{Host: r.Host}).Hostname()
			if host != "localhost" && !net.ParseIP(host).IsLoopback() {
				http.Error(w, "invalid host", http.StatusForbidden)
				return
			}
		}
		// Reject cross-origin browser access, including GET streams.
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Host != r.Host || (u.Scheme != "http" && u.Scheme != "https") {
				http.Error(w, "invalid origin", http.StatusForbidden)
				return
			}
		}
		ctx, stop := context.WithCancel(r.Context())
		defer stop()
		detach := context.AfterFunc(lifetime, stop)
		defer detach()
		userID, err := resolve(ctx, Credential(r.Header))
		if err != nil || userID == "" {
			http.Error(w, "invalid authorization", http.StatusUnauthorized)
			return
		}
		ctx = permission.WithIdentity(ctx, userID, permission.TenantIDFromContext(ctx))
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
	return &Handler{handler: protected, cancel: cancel}
}
