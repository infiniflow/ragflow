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
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// DesktopControlHeader carries the per-process trusted desktop control
	// credential on management/configuration routes. Agent MCP session
	// credentials are separate and never authorize these routes.
	DesktopControlHeader = "X-RAGFlow-Desktop-Token"

	DesktopInstanceVersion = 1
)

// DesktopInstance is the dynamically discovered local desktop API/MCP
// endpoint. InstanceID is stable for one desktop data directory; Endpoint and
// ControlToken are refreshed on every start and are never a persistent
// identity.
type DesktopInstance struct {
	Version      int    `json:"version"`
	InstanceID   string `json:"instance_id"`
	PID          int    `json:"pid"`
	Endpoint     string `json:"endpoint"`
	MCPEndpoint  string `json:"mcp_endpoint,omitempty"`
	ControlToken string `json:"control_token"`
	StartedAt    string `json:"started_at"`
}

// DefaultInstancePath returns the per-user discovery file written by a running
// desktop process.
func DefaultInstancePath() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "ragflow", "agent-memory", "desktop-instance.json")
}

// InstancePathInDir returns the discovery file location for a user config dir.
func InstancePathInDir(userConfigDir string) string {
	dir := strings.TrimSpace(userConfigDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(dir), "ragflow", "agent-memory", "desktop-instance.json")
}

// Validate checks that the discovery record can identify a local endpoint.
func (d *DesktopInstance) Validate() error {
	if d == nil {
		return errors.New("desktop instance is nil")
	}
	if d.Version != DesktopInstanceVersion {
		return fmt.Errorf("unsupported desktop instance version %d", d.Version)
	}
	if strings.TrimSpace(d.InstanceID) == "" {
		return errors.New("desktop instance id is required")
	}
	if d.PID <= 0 {
		return errors.New("desktop instance pid is invalid")
	}
	if strings.TrimSpace(d.ControlToken) == "" {
		return errors.New("desktop control credential is missing")
	}
	parsed, err := url.Parse(strings.TrimSpace(d.Endpoint))
	if err != nil || parsed == nil || parsed.Scheme != "http" || parsed.Host == "" || parsed.User != nil {
		return errors.New("desktop endpoint must be a local http URL")
	}
	host := parsed.Hostname()
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return errors.New("desktop endpoint must be loopback")
	}
	if _, err := time.Parse(time.RFC3339, strings.TrimSpace(d.StartedAt)); err != nil {
		return errors.New("desktop instance started_at is invalid")
	}
	return nil
}

// LoadDesktopInstance reads and validates a discovery record. A missing file
// returns fs.ErrNotExist through the wrapped error.
func LoadDesktopInstance(path string) (*DesktopInstance, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("desktop instance path is empty")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	var instance DesktopInstance
	if err := dec.Decode(&instance); err != nil {
		return nil, fmt.Errorf("parse desktop instance: %w", err)
	}
	if err := instance.Validate(); err != nil {
		return nil, err
	}
	return &instance, nil
}

// SaveDesktopInstance atomically writes the discovery record with 0600
// permissions.
func SaveDesktopInstance(path string, instance *DesktopInstance) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("desktop instance path is required")
	}
	if err := instance.Validate(); err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	encoded, err := json.MarshalIndent(instance, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	tmp, err := os.CreateTemp(dir, ".desktop-instance-*.json")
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

// RemoveDesktopInstance removes the discovery record only when it still names
// this instance, so a shutting-down old process cannot delete a newer one.
func RemoveDesktopInstance(path, instanceID, controlToken string) error {
	if strings.TrimSpace(path) == "" || strings.TrimSpace(instanceID) == "" {
		return nil
	}
	instance, err := LoadDesktopInstance(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return nil
	}
	if instance.InstanceID != instanceID || instance.ControlToken != controlToken {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
