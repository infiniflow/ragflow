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

package desktopmemory

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"

	"ragflow/internal/mcp"
	"ragflow/internal/memoryagent"
	"ragflow/internal/permission"
)

type requestSnapshot struct {
	session session
	round   *round
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err != nil {
		host = strings.TrimSpace(remoteAddr)
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func bearerSessionToken(r *http.Request) string {
	raw := strings.TrimSpace(r.Header.Get("Authorization"))
	if raw == "" {
		return ""
	}
	parts := strings.Fields(raw)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return parts[1]
}

func (m *Manager) authenticateLocal(r *http.Request) (requestSnapshot, bool) {
	token := bearerSessionToken(r)
	if token == "" || len(token) > 512 {
		return requestSnapshot{}, false
	}
	hash := sha256.Sum256([]byte(token))
	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(now)
	id, ok := m.tokens[hash]
	if !ok {
		return requestSnapshot{}, false
	}
	s, ok := m.sessions[id]
	if !ok {
		delete(m.tokens, hash)
		return requestSnapshot{}, false
	}
	snap := requestSnapshot{
		session: session{ID: s.ID, Host: s.Host, SessionID: s.SessionID, AgentID: s.AgentID},
	}
	if s.ActiveID != "" {
		if r := s.Rounds[s.ActiveID]; r != nil && r.EndedAt == nil {
			copied := *r
			snap.round = &copied
		}
	}
	return snap, true
}

func rpcID(body []byte) json.RawMessage {
	var probe struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(body, &probe); err == nil && len(probe.ID) > 0 {
		return probe.ID
	}
	return json.RawMessage("null")
}

func writeRPCError(w http.ResponseWriter, status, code int, message string, id json.RawMessage) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	encoded, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": id,
		"error": map[string]any{"code": code, "message": message},
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(encoded)
}

// ServeHTTP serves the local trusted MCP endpoint at /mcp/memory. It validates
// the per-session bearer credential and the frozen ReAct round target, then
// invokes the in-process MemoryConnector directly; no network forwarding,
// upstream URL or deployed API key is involved.
func (m *Manager) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRemote(r.RemoteAddr) {
		writeRPCError(w, http.StatusForbidden, -32001, "loopback access only", nil)
		return
	}
	path := strings.TrimRight(r.URL.Path, "/")
	if path != "/mcp/memory" {
		http.NotFound(w, r)
		return
	}
	snap, ok := m.authenticateLocal(r)
	if !ok {
		writeRPCError(w, http.StatusUnauthorized, -32001, "Authentication required", nil)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, memoryagent.MaxCaptureRequest+1))
	if err != nil || len(body) > memoryagent.MaxCaptureRequest {
		writeRPCError(w, http.StatusRequestEntityTooLarge, -32600, "request too large", nil)
		return
	}
	r.Body.Close()
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	rpcid := rpcID(body)

	cfg, cfgErr := m.loadConfig()
	if cfgErr != nil {
		writeRPCError(w, http.StatusForbidden, -32002, "Memory binding is unavailable", rpcid)
		return
	}
	enabledTools := cfg.EnabledDesktopMemoryTools()
	target := ""
	if snap.round != nil {
		hostTarget, ok := cfg.Target(snap.session.Host)
		if !ok || hostTarget.Mode == memoryagent.ModeDisabled || !hostTarget.ReadEnabled() || strings.TrimSpace(hostTarget.MemoryID) == "" {
			writeRPCError(w, http.StatusForbidden, -32002, "Memory binding is unavailable", rpcid)
			return
		}
		// The round keeps its frozen target even if the desktop target was
		// switched to a new memory; disabled/missing host targets still stop it.
		target = snap.round.MemoryID
	}
	ownerID, tenantID, ownerErr := m.owner(r.Context())
	if ownerErr != nil || strings.TrimSpace(ownerID) == "" {
		writeRPCError(w, http.StatusServiceUnavailable, -32003, "Local identity is unavailable", rpcid)
		return
	}
	ctx := permission.WithIdentity(r.Context(), ownerID, tenantID)
	handler := mcp.NewMemoryHandlerWithTools(
		func(context.Context, string) (string, error) { return ownerID, nil },
		m.connector, target,
		mcp.Options{StreamableHTTP: true, JSONResponse: true},
		enabledTools,
	)
	defer handler.Close()
	outReq := r.Clone(ctx)
	outReq.URL.Path = "/mcp"
	handler.ServeHTTP(w, outReq)
}
