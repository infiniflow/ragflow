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
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ragflow/internal/memoryagent"
	"ragflow/internal/permission"
)

type memorySetupResult struct {
	Action              string                `json:"action"`
	ConfigPath          string                `json:"config_path"`
	Host                string                `json:"host"`
	ServerURL           string                `json:"server_url,omitempty"`
	UserID              string                `json:"user_id,omitempty"`
	MemoryID            string                `json:"memory_id,omitempty"`
	Mode                string                `json:"mode,omitempty"`
	CaptureEnabled      bool                  `json:"capture_enabled"`
	RemindEnabled       bool                  `json:"remind_enabled"`
	HostConfigPath      string                `json:"host_config_path,omitempty"`
	HostConfigured      bool                  `json:"host_configured"`
	DSHPluginDir        string                `json:"dsh_plugin_dir,omitempty"`
	DSHPatchFile        string                `json:"dsh_patch_file,omitempty"`
	Scheduler           memorySchedulerStatus `json:"scheduler"`
	FrozenBatches       int                   `json:"frozen_batches,omitempty"`
	PreservedBatches    int                   `json:"preserved_batches,omitempty"`
	BackgroundPreflight string                `json:"background_preflight,omitempty"`
}

func hasOtherCaptureHost(cfg *memoryagent.FileConfig, host string) bool {
	if cfg == nil {
		return false
	}
	for name, target := range cfg.Hosts {
		if name == host {
			continue
		}
		if target.Mode == memoryagent.ModeReadCapture {
			return true
		}
	}
	return false
}

func runMemoryAgentSetupCLI(args []string, explicitConfigPath string, hasExplicitConfig bool, stdout, stderr io.Writer, env MemoryCLIEnv) int {
	var (
		host            = memoryagent.HostCodex
		memoryID        string
		serverURL       string
		mode            string
		hostConfigPath  string
		dshPluginSource string
		dshPluginDir    string
		outputFormat    = "text"
		disable         bool
		uninstall       bool
		noHooks         bool
		noScheduler     bool
		enableRemind    = true
		remindSet       bool
	)
	for i := 0; i < len(args); i++ {
		name, val, hasInline := strings.Cut(args[i], "=")
		nextVal := func() (string, bool) {
			if hasInline {
				return val, true
			}
			if i+1 >= len(args) {
				return "", false
			}
			i++
			return args[i], true
		}
		switch name {
		case "--help", "-h":
			printMemoryAgentCLIUsage(stdout)
			return 0
		case "--config":
			v, ok := nextVal()
			if !ok {
				fmt.Fprintln(stderr, "Error: --config requires a file path.")
				return 2
			}
			explicitConfigPath = v
			hasExplicitConfig = true
		case "--memory-id":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --memory-id requires a value.")
				return 2
			}
			memoryID = strings.TrimSpace(v)
		case "--agent-host":
			v, ok := nextVal()
			if !ok {
				fmt.Fprintln(stderr, "Error: --agent-host requires a value.")
				return 2
			}
			canonical, hostErr := memoryagent.NormalizeHost(v)
			if hostErr != nil {
				fmt.Fprintln(stderr, "Error: "+hostErr.Message)
				return 2
			}
			host = canonical
		case "--host":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --host requires a value.")
				return 2
			}
			// Accept either a host name or a server URL.
			if canonical, hostErr := memoryagent.NormalizeHost(v); hostErr == nil {
				host = canonical
			} else {
				serverURL = strings.TrimSpace(v)
			}
		case "--server":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --server requires a URL.")
				return 2
			}
			serverURL = strings.TrimSpace(v)
		case "--mode":
			v, ok := nextVal()
			if !ok || (v != memoryagent.ModeReadCapture && v != memoryagent.ModeReadOnly && v != memoryagent.ModeDisabled) {
				fmt.Fprintln(stderr, "Error: --mode must be read_capture, read_only, or disabled.")
				return 2
			}
			mode = v
		case "--host-config":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --host-config requires a path.")
				return 2
			}
			hostConfigPath = v
		case "--dsh-plugin-source":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --dsh-plugin-source requires a path.")
				return 2
			}
			dshPluginSource = v
		case "--dsh-plugin-dir":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --dsh-plugin-dir requires a path.")
				return 2
			}
			dshPluginDir = v
		case "--disable":
			disable = true
		case "--uninstall":
			uninstall = true
		case "--no-hooks":
			noHooks = true
		case "--no-scheduler":
			noScheduler = true
		case "--no-remind":
			enableRemind = false
			remindSet = true
		case "--enable-remind":
			enableRemind = true
			remindSet = true
		case "--non-interactive":
			// This CLI never prompts; kept as an explicit no-op for scripts.
		case "--output":
			v, ok := nextVal()
			if !ok || (v != "json" && v != "text" && v != "plain") {
				fmt.Fprintln(stderr, "Error: --output must be json or text.")
				return 2
			}
			outputFormat = v
		default:
			fmt.Fprintf(stderr, "Error: unknown setup flag %q.\n", name)
			return 2
		}
	}
	if disable && uninstall {
		fmt.Fprintln(stderr, "Error: --disable and --uninstall cannot be combined.")
		return 2
	}
	configPath, err := resolveMemoryAgentConfigPath(explicitConfigPath, hasExplicitConfig, env)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
		return 2
	}
	cfg, err := loadMemoryAgentConfig(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
		return 2
	}
	store, storeErr := openAgentQueueStore(env)
	if storeErr != nil {
		fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(storeErr.Error()))
		return 2
	}
	result := &memorySetupResult{ConfigPath: configPath, Host: host}
	scheduler := defaultMemoryScheduler(env)
	hostConfig := hostConfigPath
	if host == memoryagent.HostCodex && hostConfig == "" {
		hostConfig, _ = resolveCodexHooksPath(env, "")
	}
	if host == memoryagent.HostWorkBuddy && hostConfig == "" {
		hostConfig, _ = resolveWorkBuddySettingsPath(env, "")
	}
	if host == memoryagent.HostDSH && dshPluginDir == "" {
		dshPluginDir = resolveDSHPluginTargetDir(configPath, "", env)
	}

	if uninstall {
		if !noHooks {
			switch host {
			case memoryagent.HostCodex:
				_, _ = uninstallAgentHooks(hostConfig, memoryagent.HostCodex)
			case memoryagent.HostWorkBuddy:
				_, _ = uninstallAgentHooks(hostConfig, memoryagent.HostWorkBuddy)
			case memoryagent.HostDSH:
				_, _ = uninstallDSHPlugin(dshPluginDir)
			}
		}
		if !hasOtherCaptureHost(cfg, host) {
			_ = scheduler.Uninstall(env)
		}
		batches, _ := store.listBatchesLocked()
		result.PreservedBatches = len(batches)
		result.Action = "uninstalled"
		result.HostConfigPath = hostConfig
		if target, ok := memoryAgentTarget(cfg, host, env); ok {
			result.MemoryID = target.MemoryID
			result.Mode = target.Mode
		}
		result.Scheduler = memoryCLISchedulerStatus(env)
		writeMemorySetupResult(stdout, outputFormat, result)
		return 0
	}

	existingTarget, _ := memoryAgentTarget(cfg, host, env)
	if mode == memoryagent.ModeDisabled {
		disable = true
	}
	if disable {
		if strings.TrimSpace(memoryID) != "" {
			existingTarget.MemoryID = strings.TrimSpace(memoryID)
		}
		if existingTarget.Mode == "" {
			existingTarget.Mode = memoryagent.ModeDisabled
		}
		existingTarget.Mode = memoryagent.ModeDisabled
		cfg.Hosts[host] = existingTarget
		cfg.DefaultHost = host
		if err := memoryagent.SaveFileConfig(configPath, cfg); err != nil {
			fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
			return 1
		}
		frozen, _ := freezeAgentBatchesForHost(store, host, "capture_disabled", "capture disabled by setup", env.now())
		if !hasOtherCaptureHost(cfg, host) {
			_ = scheduler.Uninstall(env)
		}
		result.Action = "disabled"
		result.MemoryID = existingTarget.MemoryID
		result.Mode = existingTarget.Mode
		result.ServerURL = memoryAgentBaseURL(cfg, env)
		result.UserID = firstNonEmpty(existingTarget.UserID, cfg.Identity)
		result.FrozenBatches = frozen
		result.Scheduler = memoryCLISchedulerStatus(env)
		writeMemorySetupResult(stdout, outputFormat, result)
		return 0
	}

	if memoryID == "" {
		memoryID = existingTarget.MemoryID
	}
	if memoryID == "" {
		fmt.Fprintln(stderr, "Error: --memory-id is required (choose an existing authorized memory; setup never creates memories).")
		return 2
	}
	if mode == "" {
		mode = existingTarget.Mode
	}
	if mode == "" {
		mode = memoryagent.ModeReadCapture
	}
	if serverURL != "" {
		normalized, normErr := normalizeMemoryBaseURL(serverURL)
		if normErr != nil {
			fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(normErr.Error()))
			return 2
		}
		cfg.ServerURL = normalized
	}
	discovery, discoveryErr := loadMemoryAgentInstance(env)
	localMode := discoveryErr == nil && strings.TrimSpace(serverURL) == ""
	var (
		baseURL string
		apiKey  string
		meID    string
		name    string
		perm    *int32
	)
	if localMode {
		baseURL = discovery.Endpoint
		var discoverVerifyErr error
		meID, discoverVerifyErr = verifyLocalMemoryAgentIdentity(env, discovery)
		if discoverVerifyErr != nil {
			fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(discoverVerifyErr.Error()))
			return 1
		}
		var accessErr error
		name, perm, accessErr = verifyLocalMemoryAgentTarget(env, discovery, memoryID)
		if accessErr != nil {
			fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(accessErr.Error()))
			return 1
		}
		result.UserID = meID
	} else {
		baseURL = memoryAgentBaseURL(cfg, env)
		if baseURL == "" {
			fmt.Fprintln(stderr, "Error: DESKTOP_UNAVAILABLE: local RAGFlow desktop instance is not running and no server URL is configured.")
			return 1
		}
		apiKey = memoryAgentAPIKey(cfg, env)
		if apiKey == "" {
			fmt.Fprintln(stderr, "Error: API key is required to verify server connection and permissions (set RAGFLOW_API_KEY or api_key in trusted config).")
			return 2
		}
		var verifyErr error
		meID, verifyErr = verifyMemoryAgentIdentity(env, baseURL, apiKey)
		if verifyErr != nil {
			fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(verifyErr.Error()))
			return 1
		}
		var accessErr error
		name, perm, accessErr = verifyMemoryAgentTarget(env, baseURL, apiKey, memoryID)
		if accessErr != nil {
			fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(accessErr.Error()))
			return 1
		}
	}
	if mode == memoryagent.ModeReadCapture && perm != nil && *perm&(permission.ResourcePermissionWrite|permission.ResourcePermissionManage|permission.ResourcePermissionOwner) == 0 {
		fmt.Fprintf(stderr, "Error: target memory %q (%s) is read-only for the authenticated user; write access is required for read_capture.\n", name, memoryID)
		return 1
	}
	remind := enableRemind
	if !remindSet && existingTarget.RemindEnabled != nil {
		remind = *existingTarget.RemindEnabled
	}
	agentID := existingTarget.AgentID
	if agentID == "" {
		agentID = host
	}
	target := memoryagent.HostTarget{
		MemoryID: memoryID, Mode: mode, RemindEnabled: &remind,
		AgentID: agentID, UserID: meID,
	}
	cfg.Hosts[host] = target
	cfg.DefaultHost = host
	cfg.Identity = meID
	if localMode {
		cfg.LocalInstanceID = discovery.InstanceID
		if discovery.MCPEndpoint != "" {
			cfg.MCPEndpoint = discovery.MCPEndpoint
		}
	} else {
		cfg.LocalInstanceID = ""
		if cfg.MCPEndpoint == "" {
			cfg.MCPEndpoint = baseURL + "/api/v1/mcp/memory"
		}
	}
	if err := memoryagent.SaveFileConfig(configPath, cfg); err != nil {
		fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
		return 1
	}

	frozen := 0
	if mode != memoryagent.ModeReadCapture {
		frozen, _ = freezeAgentBatchesForHost(store, host, "capture_disabled", "mode changed to "+mode, env.now())
		result.BackgroundPreflight = "skipped (capture disabled)"
	} else if localMode {
		result.BackgroundPreflight = "ok (local desktop discovery)"
	} else {
		if cfg.APIKey == "" {
			result.BackgroundPreflight = "API key comes from the environment; configure api_key in trusted config or scheduler environment for background flush"
		} else {
			result.BackgroundPreflight = "ok"
		}
	}

	cliPath, exeErr := env.executable()
	if exeErr != nil || strings.TrimSpace(cliPath) == "" {
		cliPath = "ragflow-cli"
	}
	result.HostConfigPath = hostConfig
	if !noHooks {
		switch host {
		case memoryagent.HostCodex:
			if _, installErr := installAgentHooks(hostConfig, host, cliPath, configPath, codexManagedEvents); installErr != nil {
				fmt.Fprintf(stderr, "Error: install Codex hooks: %s\n", memoryagent.RedactDiagnostic(installErr.Error()))
				return 1
			}
			insp := inspectAgentHooks(hostConfig, host, codexManagedEvents)
			result.HostConfigured = insp.Configured
		case memoryagent.HostWorkBuddy:
			if _, installErr := installAgentHooks(hostConfig, host, cliPath, configPath, workBuddyManagedEvents); installErr != nil {
				fmt.Fprintf(stderr, "Error: install WorkBuddy hooks: %s\n", memoryagent.RedactDiagnostic(installErr.Error()))
				return 1
			}
			insp := inspectAgentHooks(hostConfig, host, workBuddyManagedEvents)
			result.HostConfigured = insp.Configured
		case memoryagent.HostDSH:
			source, sourceErr := resolveDSHPluginSource(env, dshPluginSource)
			if sourceErr != nil {
				fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(sourceErr.Error()))
				return 1
			}
			installed, installErr := installDSHPlugin(source, dshPluginDir, cliPath, configPath)
			if installErr != nil {
				fmt.Fprintf(stderr, "Error: install DSH plugin: %s\n", memoryagent.RedactDiagnostic(installErr.Error()))
				return 1
			}
			result.DSHPluginDir = installed.PluginDir
			result.DSHPatchFile = installed.PatchFile
			// The patch is staged for the user to mount with --patch or merge into
			// a profile patch layer; setup never edits the DSH profile itself.
			result.HostConfigured = false
			result.HostConfigPath = ""
		}
	}
	if mode == memoryagent.ModeReadCapture && !noScheduler {
		if schedErr := scheduler.Install(cliPath, configPath, env); schedErr != nil {
			fmt.Fprintf(stderr, "Warning: scheduler install incomplete: %s\n", memoryagent.RedactDiagnostic(schedErr.Error()))
		}
	} else if noScheduler && mode == memoryagent.ModeReadCapture {
		// Keep an existing scheduler intact when another host still needs it.
		if !hasOtherCaptureHost(cfg, host) {
			_ = scheduler.Uninstall(env)
		}
	}
	result.Action = "configured"
	result.ServerURL = baseURL
	result.UserID = meID
	result.MemoryID = memoryID
	result.Mode = mode
	result.CaptureEnabled = mode == memoryagent.ModeReadCapture
	result.RemindEnabled = remind
	result.FrozenBatches = frozen
	result.Scheduler = memoryCLISchedulerStatus(env)
	writeMemorySetupResult(stdout, outputFormat, result)
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func writeMemorySetupResult(stdout io.Writer, format string, result *memorySetupResult) {
	if format == "json" {
		encoded, _ := json.Marshal(result)
		fmt.Fprintln(stdout, string(encoded))
		return
	}
	fmt.Fprintf(stdout, "RAGFlow Agent Memory: %s\n", result.Action)
	fmt.Fprintf(stdout, "  host: %s\n", result.Host)
	if result.ServerURL != "" {
		fmt.Fprintf(stdout, "  server: %s\n", result.ServerURL)
	}
	if result.MemoryID != "" {
		fmt.Fprintf(stdout, "  memory: %s (%s)\n", result.MemoryID, result.Mode)
	}
	if result.UserID != "" {
		fmt.Fprintf(stdout, "  identity: %s\n", result.UserID)
	}
	if result.HostConfigPath != "" {
		fmt.Fprintf(stdout, "  host config: %s (configured=%t)\n", result.HostConfigPath, result.HostConfigured)
	}
	if result.DSHPatchFile != "" {
		fmt.Fprintf(stdout, "  dsh plugin: %s\n  dsh patch: %s\n", result.DSHPluginDir, result.DSHPatchFile)
	}
	fmt.Fprintf(stdout, "  scheduler: installed=%t enabled=%t supported=%t\n", result.Scheduler.Installed, result.Scheduler.Enabled, result.Scheduler.Supported)
	if result.FrozenBatches > 0 {
		fmt.Fprintf(stdout, "  frozen batches: %d\n", result.FrozenBatches)
	}
	if result.PreservedBatches > 0 {
		fmt.Fprintf(stdout, "  preserved batches: %d\n", result.PreservedBatches)
	}
	if result.BackgroundPreflight != "" {
		fmt.Fprintf(stdout, "  background preflight: %s\n", result.BackgroundPreflight)
	}
}

func freezeAgentBatchesForHost(store *agentQueueStore, host, reason, message string, now time.Time) (int, error) {
	count := 0
	err := store.withLockNoSave(func() error {
		batches, err := store.listBatchesLocked()
		if err != nil {
			return err
		}
		for _, batch := range batches {
			if batch.Host != host || (batch.State != agentBatchPending && batch.State != agentBatchRetry) {
				continue
			}
			if err := store.markBatchLocked(batch.BatchID, func(b *agentSealedBatch) {
				b.State = agentBatchFrozen
				b.Reason = reason
				b.LastError = memoryagent.RedactDiagnostic(message)
				b.NextRetryAt = ""
			}); err != nil {
				return err
			}
			count++
		}
		return nil
	})
	return count, err
}

func doMemoryAgentLocalHTTP(env MemoryCLIEnv, method, endpoint, controlToken string, body []byte) (json.RawMessage, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if controlToken != "" {
		req.Header.Set(memoryagent.DesktopControlHeader, controlToken)
	}
	resp, err := env.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("local desktop returned HTTP %d: %s", resp.StatusCode, memoryagent.RedactDiagnostic(string(raw)))
	}
	var envelope struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("invalid local desktop response: %s", memoryagent.RedactDiagnostic(err.Error()))
	}
	if envelope.Code != 0 {
		message := envelope.Message
		var detail struct {
			Error memoryagent.Error `json:"error"`
		}
		if json.Unmarshal(envelope.Data, &detail) == nil && detail.Error.Message != "" {
			message = detail.Error.Message
		}
		return nil, fmt.Errorf("%s", memoryagent.RedactDiagnostic(message))
	}
	return envelope.Data, nil
}

func verifyLocalMemoryAgentIdentity(env MemoryCLIEnv, instance *memoryagent.DesktopInstance) (string, error) {
	data, err := doMemoryAgentLocalHTTP(env, http.MethodGet, strings.TrimRight(instance.Endpoint, "/")+"/api/v1/users/me", instance.ControlToken, nil)
	if err != nil {
		return "", err
	}
	var user struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &user); err != nil || strings.TrimSpace(user.ID) == "" {
		return "", fmt.Errorf("failed to resolve local desktop user identity")
	}
	return strings.TrimSpace(user.ID), nil
}

func verifyLocalMemoryAgentTarget(env MemoryCLIEnv, instance *memoryagent.DesktopInstance, memoryID string) (string, *int32, error) {
	endpoint := strings.TrimRight(instance.Endpoint, "/") + "/api/v1/memories/" + url.PathEscape(memoryID) + "/config"
	data, err := doMemoryAgentLocalHTTP(env, http.MethodGet, endpoint, instance.ControlToken, nil)
	if err != nil {
		return "", nil, err
	}
	var mem struct {
		ID                 string `json:"id"`
		Name               string `json:"name"`
		OperatorPermission *int32 `json:"operator_permission"`
	}
	if err := json.Unmarshal(data, &mem); err != nil || strings.TrimSpace(mem.ID) == "" {
		return "", nil, fmt.Errorf("malformed memory config response")
	}
	return mem.Name, mem.OperatorPermission, nil
}

func doMemoryAgentHTTP(env MemoryCLIEnv, method, endpoint, apiKey string, body []byte) (json.RawMessage, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, endpoint, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)
	resp, err := env.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("server returned HTTP %d: %s", resp.StatusCode, memoryagent.RedactDiagnostic(string(raw)))
	}
	var envelope struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("invalid server response: %s", memoryagent.RedactDiagnostic(err.Error()))
	}
	if envelope.Code != 0 {
		message := envelope.Message
		var detail struct {
			Error memoryagent.Error `json:"error"`
		}
		if json.Unmarshal(envelope.Data, &detail) == nil && detail.Error.Message != "" {
			message = detail.Error.Message
		}
		return nil, fmt.Errorf("%s", memoryagent.RedactDiagnostic(message))
	}
	return envelope.Data, nil
}

func verifyMemoryAgentIdentity(env MemoryCLIEnv, baseURL, apiKey string) (string, error) {
	data, err := doMemoryAgentHTTP(env, http.MethodGet, strings.TrimRight(baseURL, "/")+"/api/v1/users/me", apiKey, nil)
	if err != nil {
		return "", err
	}
	var user struct {
		ID    string `json:"id"`
		Email string `json:"email"`
	}
	if err := json.Unmarshal(data, &user); err != nil {
		return "", fmt.Errorf("malformed /users/me response")
	}
	if strings.TrimSpace(user.ID) == "" {
		return "", fmt.Errorf("failed to resolve authenticated user identity")
	}
	return strings.TrimSpace(user.ID), nil
}

func verifyMemoryAgentTarget(env MemoryCLIEnv, baseURL, apiKey, memoryID string) (string, *int32, error) {
	endpoint := strings.TrimRight(baseURL, "/") + "/api/v1/memories/" + url.PathEscape(memoryID) + "/config"
	data, err := doMemoryAgentHTTP(env, http.MethodGet, endpoint, apiKey, nil)
	if err != nil {
		return "", nil, err
	}
	var mem struct {
		ID                 string `json:"id"`
		Name               string `json:"name"`
		OperatorPermission *int32 `json:"operator_permission"`
	}
	if err := json.Unmarshal(data, &mem); err != nil || strings.TrimSpace(mem.ID) == "" {
		return "", nil, fmt.Errorf("malformed memory config response")
	}
	return mem.Name, mem.OperatorPermission, nil
}
