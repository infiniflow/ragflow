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

package cli

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestApplyDesktopDaemonEndpointDiscoversLiveLoopbackPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	_, portStr, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	daemonFile := filepath.Join(dir, "daemon.json")
	payload, err := json.Marshal(map[string]any{"api_url": "http://127.0.0.1:" + portStr, "pid": os.Getpid()})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(daemonFile, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RAGFLOW_DESKTOP_DAEMON_FILE", daemonFile)

	cfg := &APIServerConfig{}
	applyDesktopDaemonEndpoint(cfg)
	wantPort, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.IP != "127.0.0.1" || cfg.Port != wantPort {
		t.Fatalf("discovered %s:%d, want 127.0.0.1:%s", cfg.IP, cfg.Port, portStr)
	}

	// Explicit host/port and non-loopback URLs must never be overridden.
	explicit := &APIServerConfig{IP: "10.0.0.5", Port: 9380}
	applyDesktopDaemonEndpoint(explicit)
	if explicit.IP != "10.0.0.5" || explicit.Port != 9380 {
		t.Fatalf("explicit endpoint was overridden: %+v", explicit)
	}

	if err := os.WriteFile(daemonFile, []byte(`{"api_url":"http://192.168.1.9:9380"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	nonLoopback := &APIServerConfig{}
	applyDesktopDaemonEndpoint(nonLoopback)
	if nonLoopback.IP != "" {
		t.Fatalf("non-loopback api_url must be ignored: %+v", nonLoopback)
	}

	// Stale daemon.json pointing at a closed port must be ignored.
	_ = ln.Close()
	stale := &APIServerConfig{}
	applyDesktopDaemonEndpoint(stale)
	if stale.IP != "" || stale.Port != 0 {
		t.Fatalf("stale daemon endpoint must be ignored: %+v", stale)
	}
}
