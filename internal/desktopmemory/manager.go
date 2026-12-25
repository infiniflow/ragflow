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

// Package desktopmemory serves the desktop build's loopback Memory MCP
// endpoint directly from the in-process MemoryService. It never forwards to a
// remote URL, never requires a server URL or deployed API key, and keeps one
// trusted session/ReAct-round snapshot per agent session.
package desktopmemory

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"ragflow/internal/mcp"
	"ragflow/internal/memoryagent"
)

const (
	DefaultSessionTTL = 24 * time.Hour
	maxSessions       = 256
	maxRounds         = 256
)

// Error is a trusted lifecycle error.
type Error struct {
	Code      string
	Message   string
	Retryable bool
	Status    int
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

func newError(code, message string, status int, retryable bool) *Error {
	return &Error{Code: code, Message: message, Retryable: retryable, Status: status}
}

var (
	errSessionNotFound  = newError("NOT_FOUND", "local memory session was not found", http.StatusNotFound, false)
	errRoundNotFound    = newError("NOT_FOUND", "local memory round was not found", http.StatusNotFound, false)
	errRoundActive      = newError("ROUND_ACTIVE", "a ReAct round is already active for this session", http.StatusConflict, false)
	errRoundConflict    = newError("ROUND_CONFLICT", "round id was already used", http.StatusConflict, false)
	errScopeUnavailable = newError("SCOPE_UNAVAILABLE", "no readable memory target is configured for the trusted host", http.StatusForbidden, false)
	errBindingBlocked   = newError("SCOPE_UNAVAILABLE", "memory binding is no longer available", http.StatusForbidden, false)
)

type session struct {
	ID        string
	TokenHash [32]byte
	Host      string
	SessionID string
	AgentID   string
	CreatedAt time.Time
	ExpiresAt time.Time
	Rounds    map[string]*round
	ActiveID  string
}

type round struct {
	ID            string
	SessionID     string
	Host          string
	HostSessionID string
	AgentID       string
	MemoryID      string
	Mode          string
	StartedAt     time.Time
	EndedAt       *time.Time
}

type CreatedSession struct {
	ID        string `json:"id"`
	Token     string `json:"token"`
	Endpoint  string `json:"endpoint"`
	Host      string `json:"host"`
	SessionID string `json:"session_id"`
	AgentID   string `json:"agent_id,omitempty"`
	ExpiresAt string `json:"expires_at"`
}

type SessionView struct {
	ID            string `json:"id"`
	Host          string `json:"host"`
	SessionID     string `json:"session_id"`
	AgentID       string `json:"agent_id,omitempty"`
	ActiveRoundID string `json:"active_round_id,omitempty"`
	ActiveMemory  string `json:"active_memory_id,omitempty"`
	CreatedAt     string `json:"created_at"`
	ExpiresAt     string `json:"expires_at"`
}

type RoundView struct {
	ID            string  `json:"id"`
	SessionID     string  `json:"session_id"`
	Host          string  `json:"host"`
	HostSessionID string  `json:"host_session_id"`
	AgentID       string  `json:"agent_id,omitempty"`
	MemoryID      string  `json:"memory_id"`
	Mode          string  `json:"mode"`
	StartedAt     string  `json:"started_at"`
	EndedAt       *string `json:"ended_at,omitempty"`
}

type StatusView struct {
	Endpoint string        `json:"endpoint"`
	Sessions []SessionView `json:"sessions"`
}

// Manager owns trusted local MCP sessions and their per-round target snapshots.
type Manager struct {
	mu         sync.Mutex
	connector  mcp.MemoryConnector
	configPath func() string
	owner      func(context.Context) (userID, tenantID string, err error)
	sessions   map[string]*session
	tokens     map[[32]byte]string
	listener   string
	now        func() time.Time
}

func NewManager(connector mcp.MemoryConnector, configPath func() string, owner func(context.Context) (userID, tenantID string, err error)) *Manager {
	if configPath == nil {
		configPath = memoryagent.DefaultConfigPath
	}
	if owner == nil {
		owner = func(context.Context) (string, string, error) {
			return "", "", errors.New("local identity is not configured")
		}
	}
	return &Manager{
		connector: connector, configPath: configPath, owner: owner,
		sessions: map[string]*session{}, tokens: map[[32]byte]string{}, now: time.Now,
	}
}

func (m *Manager) SetListenerAddr(addr string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.listener = strings.TrimSpace(addr)
}

func (m *Manager) endpointLocked() string {
	if m.listener == "" {
		return ""
	}
	host, port, err := net.SplitHostPort(m.listener)
	if err != nil {
		return ""
	}
	if host == "" || host == "::" || host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + "/mcp/memory"
}

func (m *Manager) Endpoint() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.endpointLocked()
}

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func randomID(prefix string) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(buf), nil
}

func (m *Manager) cleanupLocked(now time.Time) {
	for id, s := range m.sessions {
		if now.After(s.ExpiresAt) {
			delete(m.tokens, s.TokenHash)
			delete(m.sessions, id)
		}
	}
}

func (m *Manager) loadConfig() (*memoryagent.FileConfig, *Error) {
	path := ""
	if m.configPath != nil {
		path = strings.TrimSpace(m.configPath())
	}
	if path == "" {
		return nil, newError("SCOPE_UNAVAILABLE", "trusted local Agent Memory config is unavailable", http.StatusForbidden, false)
	}
	cfg, err := memoryagent.LoadFileConfig(path, true)
	if err != nil {
		return nil, newError("SCOPE_UNAVAILABLE", "trusted local Agent Memory config is invalid", http.StatusForbidden, false)
	}
	return cfg, nil
}

func validateSessionFields(host, sessionID, agentID string) (string, string, string, *Error) {
	canonical, err := memoryagent.NormalizeHost(host)
	if err != nil {
		return "", "", "", newError("INVALID_ARGUMENT", "host must be one of codex, dsh, workbuddy", http.StatusBadRequest, false)
	}
	sessionID = strings.TrimSpace(sessionID)
	agentID = strings.TrimSpace(agentID)
	if sessionID == "" || len(sessionID) > 128 || len(agentID) > 128 {
		return "", "", "", newError("INVALID_ARGUMENT", "session_id is required and identifiers must not exceed 128 bytes", http.StatusBadRequest, false)
	}
	if agentID == "" {
		agentID = canonical
	}
	return canonical, sessionID, agentID, nil
}

func validateRoundID(roundID string) (string, *Error) {
	roundID = strings.TrimSpace(roundID)
	if len(roundID) > 128 {
		return "", newError("INVALID_ARGUMENT", "round_id must not exceed 128 bytes", http.StatusBadRequest, false)
	}
	for _, r := range roundID {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.') {
			return "", newError("INVALID_ARGUMENT", "round_id contains unsupported characters", http.StatusBadRequest, false)
		}
	}
	return roundID, nil
}

func (m *Manager) CreateSession(host, sessionID, agentID string, ttl time.Duration) (CreatedSession, *Error) {
	canonical, sid, aid, fieldErr := validateSessionFields(host, sessionID, agentID)
	if fieldErr != nil {
		return CreatedSession{}, fieldErr
	}
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	if ttl > 7*24*time.Hour {
		return CreatedSession{}, newError("INVALID_ARGUMENT", "ttl_seconds is too large", http.StatusBadRequest, false)
	}
	token, err := randomToken(32)
	if err != nil {
		return CreatedSession{}, newError("UNAVAILABLE", "failed to create session credential", http.StatusInternalServerError, true)
	}
	id, err := randomID("msession")
	if err != nil {
		return CreatedSession{}, newError("UNAVAILABLE", "failed to create session id", http.StatusInternalServerError, true)
	}
	now := m.now()
	hash := sha256.Sum256([]byte(token))
	s := &session{
		ID: id, TokenHash: hash, Host: canonical, SessionID: sid, AgentID: aid,
		CreatedAt: now, ExpiresAt: now.Add(ttl), Rounds: map[string]*round{},
	}
	m.mu.Lock()
	m.cleanupLocked(now)
	if len(m.sessions) >= maxSessions {
		m.mu.Unlock()
		return CreatedSession{}, newError("UNAVAILABLE", "too many active local memory sessions", http.StatusServiceUnavailable, true)
	}
	m.sessions[id] = s
	m.tokens[hash] = id
	endpoint := m.endpointLocked()
	m.mu.Unlock()
	return CreatedSession{
		ID: id, Token: token, Endpoint: endpoint, Host: canonical,
		SessionID: sid, AgentID: aid, ExpiresAt: s.ExpiresAt.Format(time.RFC3339),
	}, nil
}

func (m *Manager) DeleteSession(sessionID string) *Error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(m.now())
	s, ok := m.sessions[sessionID]
	if !ok {
		return errSessionNotFound
	}
	delete(m.tokens, s.TokenHash)
	delete(m.sessions, sessionID)
	return nil
}

func sessionView(s *session) SessionView {
	v := SessionView{
		ID: s.ID, Host: s.Host, SessionID: s.SessionID, AgentID: s.AgentID,
		ActiveRoundID: s.ActiveID, CreatedAt: s.CreatedAt.Format(time.RFC3339),
		ExpiresAt: s.ExpiresAt.Format(time.RFC3339),
	}
	if s.ActiveID != "" {
		if r := s.Rounds[s.ActiveID]; r != nil {
			v.ActiveMemory = r.MemoryID
		}
	}
	return v
}

func roundView(r *round) RoundView {
	v := RoundView{
		ID: r.ID, SessionID: r.SessionID, Host: r.Host, HostSessionID: r.HostSessionID,
		AgentID: r.AgentID, MemoryID: r.MemoryID, Mode: r.Mode,
		StartedAt: r.StartedAt.Format(time.RFC3339),
	}
	if r.EndedAt != nil {
		ended := r.EndedAt.Format(time.RFC3339)
		v.EndedAt = &ended
	}
	return v
}

func (m *Manager) Status() StatusView {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(m.now())
	out := StatusView{Endpoint: m.endpointLocked(), Sessions: make([]SessionView, 0, len(m.sessions))}
	for _, s := range m.sessions {
		out.Sessions = append(out.Sessions, sessionView(s))
	}
	return out
}

func (m *Manager) Session(sessionID string) (SessionView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(m.now())
	s, ok := m.sessions[sessionID]
	if !ok {
		return SessionView{}, false
	}
	return sessionView(s), true
}

func (m *Manager) StartRound(sessionID, roundID string) (RoundView, *Error) {
	roundID, idErr := validateRoundID(roundID)
	if idErr != nil {
		return RoundView{}, idErr
	}
	if roundID == "" {
		generated, err := randomID("round")
		if err != nil {
			return RoundView{}, newError("UNAVAILABLE", "failed to create round id", http.StatusInternalServerError, true)
		}
		roundID = generated
	}
	m.mu.Lock()
	m.cleanupLocked(m.now())
	s, ok := m.sessions[sessionID]
	var host, hostSessionID, agentID string
	if ok {
		host, hostSessionID, agentID = s.Host, s.SessionID, s.AgentID
	}
	m.mu.Unlock()
	if !ok {
		return RoundView{}, errSessionNotFound
	}
	cfg, cfgErr := m.loadConfig()
	if cfgErr != nil {
		return RoundView{}, cfgErr
	}
	target, targetOK := cfg.Target(host)
	if !targetOK || !target.ReadEnabled() || strings.TrimSpace(target.MemoryID) == "" {
		return RoundView{}, errScopeUnavailable
	}
	now := m.now()
	r := &round{
		ID: roundID, SessionID: sessionID, Host: host, HostSessionID: hostSessionID, AgentID: agentID,
		MemoryID: strings.TrimSpace(target.MemoryID), Mode: target.Mode, StartedAt: now,
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(now)
	s, ok = m.sessions[sessionID]
	if !ok {
		return RoundView{}, errSessionNotFound
	}
	if s.ActiveID != "" {
		if s.ActiveID == roundID {
			if active := s.Rounds[roundID]; active != nil {
				return roundView(active), nil
			}
		}
		return RoundView{}, errRoundActive
	}
	if _, exists := s.Rounds[roundID]; exists {
		return RoundView{}, errRoundConflict
	}
	if len(s.Rounds) >= maxRounds {
		for id, existing := range s.Rounds {
			if existing.EndedAt != nil {
				delete(s.Rounds, id)
			}
		}
	}
	if len(s.Rounds) >= maxRounds {
		return RoundView{}, newError("UNAVAILABLE", "too many rounds for this local memory session", http.StatusServiceUnavailable, true)
	}
	s.Rounds[roundID] = r
	s.ActiveID = roundID
	return roundView(r), nil
}

func (m *Manager) EndRound(sessionID, roundID string) (RoundView, *Error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cleanupLocked(m.now())
	s, ok := m.sessions[sessionID]
	if !ok {
		return RoundView{}, errSessionNotFound
	}
	r, ok := s.Rounds[roundID]
	if !ok {
		return RoundView{}, errRoundNotFound
	}
	if r.EndedAt == nil {
		ended := m.now()
		r.EndedAt = &ended
	}
	if s.ActiveID == roundID {
		s.ActiveID = ""
	}
	return roundView(r), nil
}
