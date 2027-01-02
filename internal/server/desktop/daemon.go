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
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/server/bootstrap"
)

// DaemonRuntimeFileName is the runtime discovery file shared by the desktop
// daemon, the window shell and CLI clients. It lives next to settings.json in
// the platform config directory so it is findable without knowing DataDir.
const DaemonRuntimeFileName = "daemon.json"

// DaemonRuntime describes a live desktop backend process. APIURL and UIURL are
// always loopback HTTP URLs; DataDir identifies the instance this backend owns.
type DaemonRuntime struct {
	PID       int    `json:"pid"`
	DataDir   string `json:"data_dir"`
	APIURL    string `json:"api_url"`
	UIURL     string `json:"ui_url,omitempty"`
	Version   string `json:"version,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
}

var publishedDaemonRuntime struct {
	mu   sync.Mutex
	path string
}

// ResolveDaemonRuntimePath returns the daemon.json path matching the settings
// file resolution rules (--settings-file, RAGFLOW_DESKTOP_SETTINGS, then the
// platform config directory). RAGFLOW_DESKTOP_DAEMON_FILE overrides it directly,
// which is useful for tests and side-by-side instances.
func ResolveDaemonRuntimePath(arguments *bootstrap.ServerArgs) string {
	if env := strings.TrimSpace(os.Getenv("RAGFLOW_DESKTOP_DAEMON_FILE")); env != "" {
		return filepath.Clean(env)
	}
	settingsFile := ""
	if arguments != nil {
		if s, err := ResolveSettingsFile(arguments.DesktopSettingsFile); err == nil {
			settingsFile = s
		}
	} else if s, err := ResolveSettingsFile(nil); err == nil {
		settingsFile = s
	}
	if settingsFile != "" {
		return filepath.Join(filepath.Dir(settingsFile), DaemonRuntimeFileName)
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, settingsDirectory, DaemonRuntimeFileName)
	}
	return ""
}

// PublishDaemonRuntime writes daemon.json once the loopback API and (optional)
// UI listeners are serving. Later shells and CLI processes use this file to
// attach to the running daemon instead of spawning a replacement.
func PublishDaemonRuntime(arguments *bootstrap.ServerArgs, uiURL string) error {
	path := ResolveDaemonRuntimePath(arguments)
	if path == "" {
		return errors.New("cannot resolve the daemon runtime file path")
	}
	apiAddr := bootstrap.GetDesktopBoundAPIAddr()
	if apiAddr == "" {
		return errors.New("the desktop API address is not bound yet")
	}
	host, port, err := net.SplitHostPort(apiAddr)
	if err != nil {
		return err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	dataDir := bootstrap.GetDesktopEndpoints().DataDir
	if dataDir != "" {
		if abs, absErr := filepath.Abs(dataDir); absErr == nil {
			dataDir = abs
		}
	}
	runtimeInfo := DaemonRuntime{
		PID:       os.Getpid(),
		DataDir:   dataDir,
		APIURL:    "http://" + net.JoinHostPort(host, port),
		UIURL:     uiURL,
		Version:   common.GetRAGFlowVersion(),
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	payload, err := json.Marshal(runtimeInfo)
	if err != nil {
		return err
	}
	if err := writeJSONAtomic(path, payload); err != nil {
		return err
	}
	publishedDaemonRuntime.mu.Lock()
	publishedDaemonRuntime.path = path
	publishedDaemonRuntime.mu.Unlock()
	return nil
}

// RemoveOwnDaemonRuntime removes daemon.json only when this process published
// it (matching PID). A second process that failed to start or a previous owner
// exiting late can never delete a newer daemon's discovery file.
func RemoveOwnDaemonRuntime() {
	publishedDaemonRuntime.mu.Lock()
	path := publishedDaemonRuntime.path
	publishedDaemonRuntime.mu.Unlock()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var current DaemonRuntime
	if err := json.Unmarshal(raw, &current); err != nil || current.PID != os.Getpid() {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		common.Warn("remove daemon runtime file: " + err.Error())
	}
}
