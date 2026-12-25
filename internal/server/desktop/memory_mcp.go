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

package desktop

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/desktopmemory"
	"ragflow/internal/mcp"
	"ragflow/internal/memoryagent"
)

// LocalMemoryMCP is the desktop process's in-process Memory MCP endpoint. It
// calls the running MemoryService directly on loopback; no remote URL, HTTP
// forwarding or deployed API key is required.
type LocalMemoryMCP struct {
	Manager      *desktopmemory.Manager
	ControlToken string
	InstanceID   string
	Endpoint     string
	APIEndpoint  string
	StartedAt    string

	server   *http.Server
	listener net.Listener
	once     sync.Once
}

var activeLocalMemory struct {
	mu      sync.RWMutex
	runtime *LocalMemoryMCP
}

// ActiveLocalMemory returns the running local Memory MCP runtime, or nil when
// it has not started.
func ActiveLocalMemory() *LocalMemoryMCP {
	activeLocalMemory.mu.RLock()
	defer activeLocalMemory.mu.RUnlock()
	return activeLocalMemory.runtime
}

// ValidateControlToken compares a management request credential in constant
// time. Agent MCP session tokens are unrelated and never satisfy this check.
func (p *LocalMemoryMCP) ValidateControlToken(token string) bool {
	if p == nil || p.ControlToken == "" || token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimSpace(token)), []byte(p.ControlToken)) == 1
}

func randomDesktopSecret(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func readOrCreateInstanceID(dataDir string) (string, error) {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return "", errors.New("desktop data directory is unavailable")
	}
	path := filepath.Join(dir, "agent-memory-instance-id")
	if raw, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(raw)); id != "" && len(id) <= 128 {
			return id, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	id := "instance-" + hex.EncodeToString(buf)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(id+"\n"), 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	_ = os.Chmod(path, 0o600)
	return id, nil
}

func localAPIBaseURL(listener net.Listener) string {
	if listener == nil {
		return ""
	}
	addr, ok := listener.Addr().(*net.TCPAddr)
	if !ok || addr == nil {
		return ""
	}
	return "http://" + net.JoinHostPort("127.0.0.1", fmt.Sprintf("%d", addr.Port))
}

// StartLocalMemoryMCP starts the loopback-only direct MCP listener and writes
// the dynamic discovery file. The instance id is stable for the data directory;
// the port and control credential are regenerated per process.
func StartLocalMemoryMCP(ctx context.Context, apiEndpoint string, dataDir string, connector mcp.MemoryConnector, owner func(context.Context) (string, string, error)) (*LocalMemoryMCP, error) {
	instanceID, err := readOrCreateInstanceID(dataDir)
	if err != nil {
		return nil, fmt.Errorf("prepare local memory instance id: %w", err)
	}
	controlToken, err := randomDesktopSecret(32)
	if err != nil {
		return nil, fmt.Errorf("create desktop control credential: %w", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen local Memory MCP on 127.0.0.1: %w", err)
	}
	manager := desktopmemory.NewManager(connector, memoryagent.DefaultConfigPath, owner)
	manager.SetListenerAddr(listener.Addr().String())
	now := time.Now()
	rt := &LocalMemoryMCP{
		Manager: manager, ControlToken: controlToken, InstanceID: instanceID,
		Endpoint: manager.Endpoint(), APIEndpoint: apiEndpoint, StartedAt: now.Format(time.RFC3339),
		listener: listener,
		server: &http.Server{
			Handler:           manager,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       60 * time.Second,
			WriteTimeout:      180 * time.Second,
			IdleTimeout:       120 * time.Second,
		},
	}
	discoveryPath := memoryagent.DefaultInstancePath()
	if discoveryPath == "" {
		_ = listener.Close()
		return nil, errors.New("cannot resolve the desktop discovery path")
	}
	instance := &memoryagent.DesktopInstance{
		Version: memoryagent.DesktopInstanceVersion, InstanceID: instanceID, PID: os.Getpid(),
		Endpoint: strings.TrimRight(apiEndpoint, "/"), MCPEndpoint: rt.Endpoint,
		ControlToken: controlToken, StartedAt: rt.StartedAt,
	}
	if err := memoryagent.SaveDesktopInstance(discoveryPath, instance); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("write desktop instance discovery: %w", err)
	}
	activeLocalMemory.mu.Lock()
	activeLocalMemory.runtime = rt
	activeLocalMemory.mu.Unlock()
	go func() {
		if serveErr := rt.server.Serve(listener); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			common.Warn("Local Memory MCP stopped: " + serveErr.Error())
		}
	}()
	go func() {
		<-ctx.Done()
		if closeErr := rt.Close(); closeErr != nil {
			common.Warn("Local Memory MCP shutdown: " + closeErr.Error())
		}
	}()
	common.Info("Local Memory MCP listening on " + listener.Addr().String())
	return rt, nil
}

func (p *LocalMemoryMCP) Close() error {
	if p == nil {
		return nil
	}
	var closeErr error
	p.once.Do(func() {
		activeLocalMemory.mu.Lock()
		if activeLocalMemory.runtime == p {
			activeLocalMemory.runtime = nil
		}
		activeLocalMemory.mu.Unlock()
		if discoveryPath := memoryagent.DefaultInstancePath(); discoveryPath != "" {
			_ = memoryagent.RemoveDesktopInstance(discoveryPath, p.InstanceID, p.ControlToken)
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		closeErr = p.server.Shutdown(shutdownCtx)
		if closeErr != nil {
			_ = p.server.Close()
		}
		_ = p.listener.Close()
	})
	return closeErr
}
