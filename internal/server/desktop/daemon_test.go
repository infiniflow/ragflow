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
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"ragflow/internal/server/bootstrap"
)

func TestPublishAndRemoveOwnDaemonRuntime(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "daemon.json")
	t.Setenv("RAGFLOW_DESKTOP_DAEMON_FILE", path)
	dataDir := filepath.Join(dir, "data")
	bootstrap.SetDesktopBoundAPIAddr("127.0.0.1:34567")
	defer bootstrap.SetDesktopBoundAPIAddr("")
	bootstrap.SetDesktopEndpoints(bootstrap.DesktopEndpoints{DataDir: dataDir})
	defer bootstrap.SetDesktopEndpoints(bootstrap.DesktopEndpoints{})
	defer func() {
		publishedDaemonRuntime.mu.Lock()
		publishedDaemonRuntime.path = ""
		publishedDaemonRuntime.mu.Unlock()
	}()

	if got := ResolveDaemonRuntimePath(nil); got != path {
		t.Fatalf("ResolveDaemonRuntimePath = %q, want %q", got, path)
	}
	if err := PublishDaemonRuntime(nil, "http://127.0.0.1:45678"); err != nil {
		t.Fatalf("PublishDaemonRuntime: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read daemon.json: %v", err)
	}
	var parsed DaemonRuntime
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("parse daemon.json: %v", err)
	}
	if parsed.PID != os.Getpid() || parsed.APIURL != "http://127.0.0.1:34567" ||
		parsed.UIURL != "http://127.0.0.1:45678" || parsed.DataDir != dataDir {
		t.Fatalf("unexpected daemon runtime: %+v", parsed)
	}
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("daemon.json mode = %o, want 600", info.Mode().Perm())
	}

	// Another PID's daemon.json must not be removed by this process.
	other := parsed
	other.PID = os.Getpid() + 1
	otherRaw, err := json.Marshal(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, otherRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	RemoveOwnDaemonRuntime()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("another process's daemon.json was removed: %v", err)
	}

	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	RemoveOwnDaemonRuntime()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("own daemon.json was not removed, err=%v", err)
	}
}

func TestResolveDaemonRuntimePathFollowsSettingsFile(t *testing.T) {
	settingsFile := filepath.Join(t.TempDir(), "custom", "settings.json")
	settingsArg := settingsFile
	args := &bootstrap.ServerArgs{DesktopSettingsFile: &settingsArg}
	t.Setenv("RAGFLOW_DESKTOP_DAEMON_FILE", "")
	want := filepath.Join(filepath.Dir(settingsFile), DaemonRuntimeFileName)
	if got := ResolveDaemonRuntimePath(args); got != want {
		t.Fatalf("ResolveDaemonRuntimePath = %q, want %q", got, want)
	}
}
