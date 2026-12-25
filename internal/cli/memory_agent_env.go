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

package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ragflow/internal/memoryagent"
)

const memoryCLIRequestTimeout = 30 * time.Second

// MemoryCLIEnv injects process dependencies for the agent memory commands so
// tests never touch the real user home, clock or network.
type MemoryCLIEnv struct {
	LookupEnv     func(string) (string, bool)
	UserConfigDir func() (string, error)
	HomeDir       func() (string, error)
	Getwd         func() (string, error)
	HTTPClient    *http.Client
	Now           func() time.Time
	Stdin         io.Reader
	Executable    func() (string, error)
	RunCommand    func(name string, args ...string) error
	WakeScheduler func() error
	Scheduler     memoryScheduler
}

func defaultMemoryCLIEnv() MemoryCLIEnv {
	return MemoryCLIEnv{
		LookupEnv:     os.LookupEnv,
		UserConfigDir: os.UserConfigDir,
		HomeDir:       os.UserHomeDir,
		Getwd:         os.Getwd,
		HTTPClient:    &http.Client{Timeout: memoryCLIRequestTimeout},
		Now:           time.Now,
		Stdin:         os.Stdin,
		Executable:    os.Executable,
	}
}

func (env MemoryCLIEnv) lookupEnv(key string) (string, bool) {
	if env.LookupEnv == nil {
		return os.LookupEnv(key)
	}
	return env.LookupEnv(key)
}

func (env MemoryCLIEnv) now() time.Time {
	if env.Now == nil {
		return time.Now()
	}
	return env.Now()
}

func (env MemoryCLIEnv) userConfigDir() (string, error) {
	if env.UserConfigDir == nil {
		return os.UserConfigDir()
	}
	return env.UserConfigDir()
}

func (env MemoryCLIEnv) homeDir() (string, error) {
	if env.HomeDir == nil {
		return os.UserHomeDir()
	}
	return env.HomeDir()
}

func (env MemoryCLIEnv) getwd() string {
	if env.Getwd == nil {
		if wd, err := os.Getwd(); err == nil {
			return wd
		}
		return ""
	}
	wd, _ := env.Getwd()
	return wd
}

func (env MemoryCLIEnv) executable() (string, error) {
	if env.Executable == nil {
		return os.Executable()
	}
	return env.Executable()
}

func (env MemoryCLIEnv) httpClient() *http.Client {
	if env.HTTPClient != nil {
		return env.HTTPClient
	}
	return &http.Client{Timeout: memoryCLIRequestTimeout}
}

// resolveMemoryAgentConfigPath returns the trusted local config path.
func resolveMemoryAgentConfigPath(explicit string, hasExplicit bool, env MemoryCLIEnv) (string, error) {
	if hasExplicit {
		if strings.TrimSpace(explicit) == "" {
			return "", errors.New("--config requires a file path")
		}
		return filepath.Clean(explicit), nil
	}
	if v, ok := env.lookupEnv("RAGFLOW_AGENT_MEMORY_CONFIG"); ok && strings.TrimSpace(v) != "" {
		return filepath.Clean(v), nil
	}
	dir, err := env.userConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	return filepath.Join(dir, "ragflow", "agent-memory", "config.json"), nil
}

// resolveMemoryAgentStateDir returns the private local queue directory.
func resolveMemoryAgentStateDir(env MemoryCLIEnv) (string, error) {
	if v, ok := env.lookupEnv("RAGFLOW_AGENT_MEMORY_STATE_DIR"); ok && strings.TrimSpace(v) != "" {
		root := filepath.Clean(v)
		if err := ensurePrivateDir(root); err != nil {
			return "", err
		}
		return root, nil
	}
	dir, err := env.userConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("resolve user config directory: %w", err)
	}
	root := filepath.Join(dir, "ragflow", "agent-memory")
	if err := ensurePrivateDir(root); err != nil {
		return "", err
	}
	return root, nil
}

func loadMemoryAgentConfig(path string) (*memoryagent.FileConfig, error) {
	cfg, err := memoryagent.LoadFileConfig(path, true)
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func memoryAgentAPIKey(cfg *memoryagent.FileConfig, env MemoryCLIEnv) string {
	if v, ok := env.lookupEnv("RAGFLOW_API_KEY"); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	if cfg != nil {
		return strings.TrimSpace(cfg.APIKey)
	}
	return ""
}

// resolveMemoryAgentInstancePath returns the dynamic local desktop discovery
// record path. The record is re-read on every command; its port/token are never
// persisted as queue identity.
func resolveMemoryAgentInstancePath(env MemoryCLIEnv) (string, error) {
	dir, err := env.userConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("resolve user config directory for desktop discovery: %w", err)
	}
	return memoryagent.InstancePathInDir(dir), nil
}

func loadMemoryAgentInstance(env MemoryCLIEnv) (*memoryagent.DesktopInstance, error) {
	path, err := resolveMemoryAgentInstancePath(env)
	if err != nil {
		return nil, err
	}
	return memoryagent.LoadDesktopInstance(path)
}

func memoryAgentBaseURL(cfg *memoryagent.FileConfig, env MemoryCLIEnv) string {
	if v, ok := env.lookupEnv("RAGFLOW_HOST"); ok && strings.TrimSpace(v) != "" {
		if normalized, err := normalizeMemoryBaseURL(v); err == nil {
			return normalized
		}
	}
	if cfg != nil {
		if normalized, err := normalizeMemoryBaseURL(cfg.ServerURL); err == nil {
			return normalized
		}
	}
	return ""
}

func normalizeMemoryBaseURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("server URL is empty")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "http://" + trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("invalid server URL %q", raw)
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/"), nil
}

// memoryAgentTarget resolves the host target with explicit config only; there
// is no directory binding and no fallback to another memory.
func memoryAgentTarget(cfg *memoryagent.FileConfig, host string, env MemoryCLIEnv) (memoryagent.HostTarget, bool) {
	if cfg == nil {
		return memoryagent.HostTarget{}, false
	}
	canonical, err := memoryagent.NormalizeHost(host)
	if err != nil {
		return memoryagent.HostTarget{}, false
	}
	target, ok := cfg.Hosts[canonical]
	if !ok {
		return memoryagent.HostTarget{}, false
	}
	if target.Mode == "" && strings.TrimSpace(target.MemoryID) != "" {
		target.Mode = memoryagent.ModeReadCapture
	}
	return target, true
}

func memoryAgentRemindersEnabled(cfg *memoryagent.FileConfig, target memoryagent.HostTarget) bool {
	if !target.RemindersEnabled() {
		if target.RemindEnabled == nil && cfg != nil && cfg.RemindEnabled != nil && !*cfg.RemindEnabled {
			return false
		}
		return false
	}
	if cfg != nil && target.RemindEnabled == nil && cfg.RemindEnabled != nil {
		return *cfg.RemindEnabled
	}
	return true
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("invalid private directory: %s", dir)
	}
	return os.Chmod(dir, 0o700)
}

func atomicWritePrivateFile(dir, path string, data []byte) error {
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agent-memory-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(name)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func removeIfExists(path string) error {
	err := os.Remove(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func memoryCLISchedulerStatus(env MemoryCLIEnv) memorySchedulerStatus {
	return defaultMemoryScheduler(env).Status(env)
}

func memoryCLIWake(env MemoryCLIEnv) error {
	if env.WakeScheduler != nil {
		return env.WakeScheduler()
	}
	return defaultMemoryScheduler(env).Wake(env)
}
