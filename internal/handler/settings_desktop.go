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

package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	memorypkg "ragflow/internal/memory"
	"ragflow/internal/server/bootstrap"
	desktopruntime "ragflow/internal/server/desktop"
)

// DesktopSettingsHandler exposes the desktop build's working directory,
// trusted Agent Memory bindings and local MCP settings. The routes exist only
// in the desktop build.
type DesktopSettingsHandler struct{}

func NewDesktopSettingsHandler() *DesktopSettingsHandler {
	return &DesktopSettingsHandler{}
}

// Get reports where this process keeps its data and where the choice is
// persisted.
func (h *DesktopSettingsHandler) Get(c *gin.Context) {
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	endpoints := bootstrap.GetDesktopEndpoints()
	savedDir := ""
	if loaded, err := desktopruntime.LoadDesktopSettings(endpoints.SettingsFile); err == nil {
		savedDir = loaded.DataDir
	} else {
		common.Warn("desktop settings: " + err.Error())
	}
	view := gin.H{
		"data_dir":                 endpoints.DataDir,
		"saved_data_dir":           savedDir,
		"settings_file":            endpoints.SettingsFile,
		"agent_memory_config_path": desktopMemoryConfigPath(),
		"mcp_memory_header":        memorypkg.MemoryIDHeader,
	}
	if runtime := desktopruntime.ActiveLocalMemory(); runtime != nil {
		view["mcp_endpoint"] = runtime.Endpoint
	}
	common.RespondSuccess(c, view, "")
}

// Update saves the working directory the next start must use.
func (h *DesktopSettingsHandler) Update(c *gin.Context) {
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return
	}
	var req struct {
		DataDir string `json:"data_dir"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		if errors.Is(err, io.EOF) {
			common.RespondError(c, common.CodeArgumentError, "data_dir is required")
			return
		}
		common.RespondError(c, common.CodeArgumentError, "invalid request body: "+err.Error())
		return
	}
	clean, err := desktopruntime.ValidateDataDir(req.DataDir)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return
	}
	endpoints := bootstrap.GetDesktopEndpoints()
	if endpoints.SettingsFile == "" {
		common.RespondError(c, common.CodeServerError, "the desktop settings file is not configured")
		return
	}
	if err := desktopruntime.SaveDesktopSettings(endpoints.SettingsFile, desktopruntime.DesktopSettings{DataDir: clean}); err != nil {
		common.RespondError(c, common.CodeServerError, "save the desktop settings: "+err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{
		"data_dir":         clean,
		"saved_data_dir":   clean,
		"settings_file":    endpoints.SettingsFile,
		"restart_required": true,
	}, "")
}

func desktopMemoryConfigPath() string {
	return memorypkg.DefaultConfigPath()
}

type desktopMemoryView struct {
	ConfigPath       string                          `json:"config_path"`
	ServerURL        string                          `json:"server_url,omitempty"`
	Identity         string                          `json:"identity,omitempty"`
	DefaultHost      string                          `json:"default_host,omitempty"`
	RemindEnabled    *bool                           `json:"remind_enabled,omitempty"`
	Hosts            map[string]memorypkg.HostTarget `json:"hosts"`
	APIKeyConfigured bool                            `json:"api_key_configured"`
	MCPEndpoint      string                          `json:"mcp_endpoint,omitempty"`
	MCPHeader        string                          `json:"mcp_header"`
	MCPEnabledTools  []string                        `json:"mcp_enabled_tools,omitempty"`
	LocalInstanceID  string                          `json:"local_instance_id,omitempty"`
	ControlHeader    string                          `json:"control_header"`
}

func enabledToolsList(cfg *memorypkg.FileConfig) []string {
	enabled := cfg.EnabledDesktopMemoryTools()
	if enabled == nil {
		return append([]string(nil), memorypkg.DesktopMemoryToolNames...)
	}
	out := make([]string, 0, len(enabled))
	for _, name := range memorypkg.DesktopMemoryToolNames {
		if enabled[name] {
			out = append(out, name)
		}
	}
	return out
}

func desktopMemoryViewFromConfig(path string, cfg *memorypkg.FileConfig) desktopMemoryView {
	hosts := cfg.Hosts
	if hosts == nil {
		hosts = map[string]memorypkg.HostTarget{}
	}
	endpoint := cfg.MCPEndpoint
	if runtime := desktopruntime.ActiveLocalMemory(); runtime != nil {
		endpoint = runtime.Endpoint
	}
	return desktopMemoryView{
		ConfigPath: path, ServerURL: cfg.ServerURL, Identity: cfg.Identity,
		DefaultHost: cfg.DefaultHost, RemindEnabled: cfg.RemindEnabled, Hosts: hosts,
		APIKeyConfigured: strings.TrimSpace(cfg.APIKey) != "" || strings.TrimSpace(os.Getenv("RAGFLOW_API_KEY")) != "",
		MCPEndpoint:      endpoint, MCPHeader: memorypkg.MemoryIDHeader,
		MCPEnabledTools: enabledToolsList(cfg), LocalInstanceID: cfg.LocalInstanceID,
		ControlHeader: memorypkg.DesktopControlHeader,
	}
}

// requireLoopbackDesktop enforces loopback management access. Desktop auth
// middleware grants the local owner on missing Authorization, so loopback and
// GetUser are deliberately not sufficient for configuration routes; callers
// must also present the per-process desktop control credential.
func requireLoopbackDesktop(c *gin.Context) bool {
	remote := strings.TrimSpace(c.Request.RemoteAddr)
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		return true
	}
	common.RespondError(c, common.CodeForbidden, "loopback access only")
	return false
}

func desktopMemoryControl(c *gin.Context) (*desktopruntime.LocalMemoryMCP, bool) {
	if _, errorCode, errorMessage := GetUser(c); errorCode != common.CodeSuccess {
		common.RespondError(c, errorCode, errorMessage)
		return nil, false
	}
	if !requireLoopbackDesktop(c) {
		return nil, false
	}
	runtime := desktopruntime.ActiveLocalMemory()
	if runtime == nil {
		common.RespondError(c, common.CodeServerError, "local Agent Memory MCP is not running in this desktop process")
		return nil, false
	}
	token := strings.TrimSpace(c.GetHeader(memorypkg.DesktopControlHeader))
	if !runtime.ValidateControlToken(token) {
		common.RespondError(c, common.CodeForbidden, "desktop control credential is required")
		return nil, false
	}
	return runtime, true
}

func decodeDesktopMemoryBody(c *gin.Context, dst any, allowEmpty bool) error {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		if allowEmpty {
			return nil
		}
		return io.EOF
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return errors.New("unexpected trailing JSON data")
	}
	return nil
}

func (h *DesktopSettingsHandler) GetMemorySettings(c *gin.Context) {
	if _, ok := desktopMemoryControl(c); !ok {
		return
	}
	path := desktopMemoryConfigPath()
	if path == "" {
		common.RespondError(c, common.CodeServerError, "cannot resolve the Agent Memory config path")
		return
	}
	cfg, err := memorypkg.LoadFileConfig(path, true)
	if err != nil {
		common.RespondError(c, common.CodeServerError, "load Agent Memory config: "+err.Error())
		return
	}
	common.RespondSuccess(c, desktopMemoryViewFromConfig(path, cfg), "")
}

func (h *DesktopSettingsHandler) UpdateMemorySettings(c *gin.Context) {
	runtime, ok := desktopMemoryControl(c)
	if !ok {
		return
	}
	path := desktopMemoryConfigPath()
	if path == "" {
		common.RespondError(c, common.CodeServerError, "cannot resolve the Agent Memory config path")
		return
	}
	cfg, err := memorypkg.LoadFileConfig(path, true)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, "load Agent Memory config: "+err.Error())
		return
	}
	var req struct {
		ServerURL     *string                         `json:"server_url"`
		Identity      *string                         `json:"identity"`
		DefaultHost   *string                         `json:"default_host"`
		RemindEnabled *bool                           `json:"remind_enabled"`
		Hosts         map[string]memorypkg.HostTarget `json:"hosts"`
		MCPEndpoint   *string                         `json:"mcp_endpoint"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.RespondError(c, common.CodeArgumentError, "invalid request body: "+err.Error())
		return
	}
	if req.ServerURL != nil {
		cfg.ServerURL = strings.TrimRight(strings.TrimSpace(*req.ServerURL), "/")
	}
	if req.Identity != nil {
		cfg.Identity = strings.TrimSpace(*req.Identity)
	}
	if req.DefaultHost != nil {
		host := strings.TrimSpace(*req.DefaultHost)
		if host != "" {
			canonical, hostErr := memorypkg.NormalizeHost(host)
			if hostErr != nil {
				common.RespondError(c, common.CodeArgumentError, hostErr.Message)
				return
			}
			host = canonical
		}
		cfg.DefaultHost = host
	}
	if req.RemindEnabled != nil {
		cfg.RemindEnabled = req.RemindEnabled
	}
	if req.MCPEndpoint != nil {
		cfg.MCPEndpoint = strings.TrimSpace(*req.MCPEndpoint)
	}
	if cfg.Hosts == nil {
		cfg.Hosts = map[string]memorypkg.HostTarget{}
	}
	for name, target := range req.Hosts {
		canonical, hostErr := memorypkg.NormalizeHost(name)
		if hostErr != nil {
			common.RespondError(c, common.CodeArgumentError, hostErr.Message)
			return
		}
		if canonical != name {
			common.RespondError(c, common.CodeArgumentError, "host key must be canonical: "+canonical)
			return
		}
		cfg.Hosts[canonical] = target
	}
	for _, target := range cfg.Hosts {
		if mode := target.Mode; mode != memorypkg.ModeReadCapture && mode != memorypkg.ModeReadOnly && mode != memorypkg.ModeDisabled {
			common.RespondError(c, common.CodeArgumentError, "host mode must be read_capture, read_only or disabled")
			return
		}
	}
	if cfg.DefaultHost != "" {
		if _, ok := cfg.Hosts[cfg.DefaultHost]; !ok {
			common.RespondError(c, common.CodeArgumentError, "default_host has no configured host target")
			return
		}
	}
	cfg.LocalInstanceID = runtime.InstanceID
	if err := memorypkg.SaveFileConfig(path, cfg); err != nil {
		common.RespondError(c, common.CodeArgumentError, "save Agent Memory config: "+err.Error())
		return
	}
	common.RespondSuccess(c, desktopMemoryViewFromConfig(path, cfg), "")
}

// GetMemoryMCP reports the local dynamic MCP endpoint, available tools and
// a token-free client template. No HTTP route issues session credentials; the
// internal trusted lifecycle is not wired here, so the endpoint rejects calls
// without a session token.
func (h *DesktopSettingsHandler) GetMemoryMCP(c *gin.Context) {
	runtime, ok := desktopMemoryControl(c)
	if !ok {
		return
	}
	path := desktopMemoryConfigPath()
	cfg, err := memorypkg.LoadFileConfig(path, true)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, "load Agent Memory config: "+err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{
		"running":       true,
		"endpoint":      runtime.Endpoint,
		"tools":         enabledToolsList(cfg),
		"client_config": gin.H{"url": "${LOCAL_MCP_ENDPOINT}"},
	}, "")
}

func (h *DesktopSettingsHandler) UpdateMemoryMCP(c *gin.Context) {
	if _, ok := desktopMemoryControl(c); !ok {
		return
	}
	var req struct {
		EnabledTools *[]string `json:"enabled_tools"`
	}
	if err := decodeDesktopMemoryBody(c, &req, false); err != nil {
		common.RespondError(c, common.CodeArgumentError, "invalid request body: "+err.Error())
		return
	}
	if req.EnabledTools == nil {
		common.RespondError(c, common.CodeArgumentError, "enabled_tools is required")
		return
	}
	tools := make([]string, 0, len(*req.EnabledTools))
	seen := map[string]bool{}
	for _, name := range *req.EnabledTools {
		if !memorypkg.IsDesktopMemoryTool(name) {
			common.RespondError(c, common.CodeArgumentError, "enabled_tools contains unsupported tool: "+name)
			return
		}
		if !seen[name] {
			seen[name] = true
			tools = append(tools, name)
		}
	}
	path := desktopMemoryConfigPath()
	cfg, err := memorypkg.LoadFileConfig(path, true)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, "load Agent Memory config: "+err.Error())
		return
	}
	cfg.MCPEnabledTools = &tools
	if err := memorypkg.SaveFileConfig(path, cfg); err != nil {
		common.RespondError(c, common.CodeArgumentError, "save Agent Memory config: "+err.Error())
		return
	}
	common.RespondSuccess(c, gin.H{"enabled_tools": tools}, "")
}
