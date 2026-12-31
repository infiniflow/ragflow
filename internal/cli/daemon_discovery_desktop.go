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
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// applyDesktopDaemonEndpoint points the CLI at the running desktop daemon when
// neither -h nor rf.yml supplied an explicit host/port. A stale daemon.json left
// by a killed backend is ignored because its TCP port no longer accepts dials.
func applyDesktopDaemonEndpoint(cfg *APIServerConfig) {
	if cfg == nil || cfg.IP != "" || cfg.Port != 0 {
		return
	}
	path := strings.TrimSpace(os.Getenv("RAGFLOW_DESKTOP_DAEMON_FILE"))
	if path == "" {
		dir, err := os.UserConfigDir()
		if err != nil {
			return
		}
		path = filepath.Join(dir, "ragflow-desktop", "daemon.json")
	}
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		return
	}
	var published struct {
		APIURL string `json:"api_url"`
	}
	if err := json.Unmarshal(raw, &published); err != nil || published.APIURL == "" {
		return
	}
	u, err := url.Parse(published.APIURL)
	if err != nil || u.Scheme != "http" {
		return
	}
	host := u.Hostname()
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return
		}
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port <= 0 || port > 65535 {
		return
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 200*time.Millisecond)
	if err != nil {
		return
	}
	_ = conn.Close()
	cfg.IP = host
	cfg.Port = port
}
