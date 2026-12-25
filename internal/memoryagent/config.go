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

package memoryagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	ModeReadCapture = "read_capture"
	ModeReadOnly    = "read_only"
	ModeDisabled    = "disabled"

	DefaultFlushTurns          = 5
	DefaultFlushChars          = 32000
	DefaultFlushIdleMinutes    = 5
	DefaultQueueMaxBytes       = 256 << 20
	DefaultIncompleteExpireHrs = 24
	DefaultMaxRequestBytes     = 1 << 20

	MemoryIDHeader = "X-RAGFlow-Memory"
)

// HostTarget is the desktop-selected target for one host. The model never
// chooses it: the CLI and MCP client pass this binding to the server, and the
// server validates permissions on every request.
type HostTarget struct {
	MemoryID      string `json:"memory_id,omitempty"`
	Mode          string `json:"mode,omitempty"`
	RemindEnabled *bool  `json:"remind_enabled,omitempty"`
	AgentID       string `json:"agent_id,omitempty"`
	UserID        string `json:"user_id,omitempty"`
}

func (t HostTarget) CaptureEnabled() bool {
	return t.Mode == ModeReadCapture && strings.TrimSpace(t.MemoryID) != ""
}
func (t HostTarget) ReadEnabled() bool {
	return (t.Mode == ModeReadCapture || t.Mode == ModeReadOnly) && strings.TrimSpace(t.MemoryID) != ""
}
func (t HostTarget) RemindersEnabled() bool {
	if !t.ReadEnabled() {
		return false
	}
	return t.RemindEnabled == nil || *t.RemindEnabled
}

// FileConfig is the trusted local agent-memory configuration shared by the
// desktop target selection, the Hook queue and read-only CLI commands.
type FileConfig struct {
	Version               int                   `json:"version"`
	ServerURL             string                `json:"server_url,omitempty"`
	APIKey                string                `json:"api_key,omitempty"`
	Hosts                 map[string]HostTarget `json:"hosts,omitempty"`
	DefaultHost           string                `json:"default_host,omitempty"`
	RemindEnabled         *bool                 `json:"remind_enabled,omitempty"`
	FlushTurns            int                   `json:"flush_turns,omitempty"`
	FlushChars            int                   `json:"flush_chars,omitempty"`
	FlushIdleMinutes      int                   `json:"flush_idle_minutes,omitempty"`
	FlushOnSessionEnd     *bool                 `json:"flush_on_session_end,omitempty"`
	QueueMaxBytes         int64                 `json:"queue_max_bytes,omitempty"`
	IncompleteExpiryHours int                   `json:"incomplete_expiry_hours,omitempty"`
	MaxRequestBytes       int                   `json:"max_request_bytes,omitempty"`
	MCPEndpoint           string                `json:"mcp_endpoint,omitempty"`
	// LocalInstanceID is the stable desktop data-directory identity written
	// when setup binds a host to a local desktop instance. Dynamic ports and
	// credentials are re-discovered per invocation and never stored here.
	LocalInstanceID string `json:"local_instance_id,omitempty"`
	// MCPEnabledTools is the explicit subset of the three local read-only MCP
	// tools. Nil means all three; an empty list disables every MCP tool.
	MCPEnabledTools *[]string `json:"mcp_enabled_tools,omitempty"`
	// Identity is the authenticated user id expected for this configuration.
	// Changing credentials to another identity never silently reuses batches.
	Identity string `json:"identity,omitempty"`
}

func DefaultFileConfig() FileConfig {
	return FileConfig{
		Version:               1,
		Hosts:                 map[string]HostTarget{},
		FlushTurns:            DefaultFlushTurns,
		FlushChars:            DefaultFlushChars,
		FlushIdleMinutes:      DefaultFlushIdleMinutes,
		QueueMaxBytes:         DefaultQueueMaxBytes,
		IncompleteExpiryHours: DefaultIncompleteExpireHrs,
		MaxRequestBytes:       DefaultMaxRequestBytes,
	}
}

// ApplyDefaults fills omitted settings while preserving explicit values.
func (c *FileConfig) ApplyDefaults() {
	d := DefaultFileConfig()
	if c.Version <= 0 {
		c.Version = d.Version
	}
	if c.Hosts == nil {
		c.Hosts = map[string]HostTarget{}
	}
	if c.FlushTurns <= 0 {
		c.FlushTurns = d.FlushTurns
	}
	if c.FlushChars <= 0 {
		c.FlushChars = d.FlushChars
	}
	if c.FlushIdleMinutes <= 0 {
		c.FlushIdleMinutes = d.FlushIdleMinutes
	}
	if c.FlushOnSessionEnd == nil {
		v := true
		c.FlushOnSessionEnd = &v
	}
	if c.QueueMaxBytes <= 0 {
		c.QueueMaxBytes = d.QueueMaxBytes
	}
	if c.IncompleteExpiryHours <= 0 {
		c.IncompleteExpiryHours = d.IncompleteExpiryHours
	}
	if c.MaxRequestBytes <= 0 {
		c.MaxRequestBytes = d.MaxRequestBytes
	}
	if c.MaxRequestBytes > MaxCaptureRequest {
		c.MaxRequestBytes = MaxCaptureRequest
	}
	c.ServerURL = strings.TrimRight(strings.TrimSpace(c.ServerURL), "/")
}

func (c FileConfig) SessionEndFlushEnabled() bool {
	return c.FlushOnSessionEnd == nil || *c.FlushOnSessionEnd
}

// Validate validates target modes and bounds.
func (c *FileConfig) Validate() error {
	if c == nil {
		return errors.New("config is nil")
	}
	for name, target := range c.Hosts {
		host, err := NormalizeHost(name)
		if err != nil {
			return fmt.Errorf("hosts.%s: %s", name, err.Message)
		}
		if host != name {
			return fmt.Errorf("hosts key %q must be canonical (%s)", name, host)
		}
		switch target.Mode {
		case ModeReadCapture, ModeReadOnly, ModeDisabled:
		default:
			return fmt.Errorf("hosts.%s.mode must be one of read_capture, read_only, disabled", name)
		}
		if target.Mode != ModeDisabled && strings.TrimSpace(target.MemoryID) == "" {
			return fmt.Errorf("hosts.%s.memory_id is required unless mode is disabled", name)
		}
	}
	if c.MaxRequestBytes > MaxCaptureRequest {
		return fmt.Errorf("max_request_bytes must not exceed %d", MaxCaptureRequest)
	}
	if c.MCPEnabledTools != nil {
		for _, name := range *c.MCPEnabledTools {
			if !IsDesktopMemoryTool(name) {
				return fmt.Errorf("mcp_enabled_tools contains unsupported tool %q", name)
			}
		}
	}
	return nil
}

// DesktopMemoryToolNames lists the three local read-only tools backed by the
// existing MemoryService. Knowledge page tools are intentionally absent.
var DesktopMemoryToolNames = []string{
	"memory_search_facts",
	"memory_search_messages",
	"memory_read_record",
}

func IsDesktopMemoryTool(name string) bool {
	for _, tool := range DesktopMemoryToolNames {
		if tool == name {
			return true
		}
	}
	return false
}

// EnabledDesktopMemoryTools returns nil when all tools are enabled, or the
// explicit enabled set when configured. An empty map disables all tools.
func (c *FileConfig) EnabledDesktopMemoryTools() map[string]bool {
	if c == nil || c.MCPEnabledTools == nil {
		return nil
	}
	enabled := make(map[string]bool, len(*c.MCPEnabledTools))
	for _, name := range *c.MCPEnabledTools {
		if IsDesktopMemoryTool(name) {
			enabled[name] = true
		}
	}
	return enabled
}

// Target returns the normalized target for a host, if configured.
func (c FileConfig) Target(host string) (HostTarget, bool) {
	canonical, err := NormalizeHost(host)
	if err != nil {
		return HostTarget{}, false
	}
	target, ok := c.Hosts[canonical]
	return target, ok
}

// LoadFileConfig reads a config file. A missing file yields defaults when
// allowMissing is true.
func LoadFileConfig(path string, allowMissing bool) (*FileConfig, error) {
	cfg := DefaultFileConfig()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) && allowMissing {
			return &cfg, nil
		}
		return nil, err
	}
	if strings.TrimSpace(string(raw)) != "" {
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cfg); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("validate %s: %w", path, err)
	}
	return &cfg, nil
}

// SaveFileConfig writes the config atomically with 0600 permissions.
func SaveFileConfig(path string, cfg *FileConfig) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("config path is required")
	}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp, err := os.CreateTemp(dir, ".agent-memory-*.json")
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
	if _, err := tmp.Write(encoded); err != nil {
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

// DefaultConfigPath resolves the trusted local Agent Memory config path shared
// by the desktop process, the Hook queue and CLI reads.
func DefaultConfigPath() string {
	if v := strings.TrimSpace(os.Getenv("RAGFLOW_AGENT_MEMORY_CONFIG")); v != "" {
		return filepath.Clean(v)
	}
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "ragflow", "agent-memory", "config.json")
}
