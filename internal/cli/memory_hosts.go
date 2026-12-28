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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	memorypkg "ragflow/internal/memory"
)

var codexManagedEvents = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse",
	"Stop", "Interrupt", "SessionEnd", "PreCompact", "PostCompact",
	"SubagentStart", "SubagentStop",
}

var workBuddyManagedEvents = []string{
	"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse",
	"Stop", "SessionEnd", "PreCompact", "PostCompact",
}

func agentHookEventUsesMatcher(event string) bool {
	return event == "PreToolUse" || event == "PostToolUse"
}

func quoteAgentShellArg(arg string) string {
	if arg == "" {
		return `""`
	}
	safe := true
	for _, r := range arg {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '/' || r == '.' || r == '_' || r == '-' || r == ':') {
			safe = false
			break
		}
	}
	if safe {
		return arg
	}
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(arg, `"`, `\"`) + `"`
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

func buildAgentHookCommand(cliPath, host, configPath string) string {
	cmd := quoteAgentShellArg(cliPath) + " memory hook --host " + host
	if strings.TrimSpace(configPath) != "" {
		cmd += " --config " + quoteAgentShellArg(configPath)
	}
	return cmd
}

func isManagedAgentHookCommand(cmd, host string) bool {
	if !strings.Contains(cmd, "memory hook") {
		return false
	}
	if host != "" && !strings.Contains(cmd, "--host "+host) && !strings.Contains(cmd, "--host="+host) {
		return false
	}
	return strings.Contains(cmd, "ragflow-cli") || strings.Contains(cmd, "ragflow-desktop-cli") || strings.Contains(cmd, "ragflow")
}

func resolveCodexHooksPath(env MemoryCLIEnv, override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override), nil
	}
	if codexHome, ok := env.lookupEnv("CODEX_HOME"); ok && strings.TrimSpace(codexHome) != "" {
		return filepath.Join(filepath.Clean(codexHome), "hooks.json"), nil
	}
	home, err := env.homeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("cannot resolve home directory for Codex hooks.json: %w", err)
	}
	return filepath.Join(home, ".codex", "hooks.json"), nil
}

func resolveWorkBuddySettingsPath(env MemoryCLIEnv, override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override), nil
	}
	if wbHome, ok := env.lookupEnv("WORKBUDDY_HOME"); ok && strings.TrimSpace(wbHome) != "" {
		return filepath.Join(filepath.Clean(wbHome), "settings.json"), nil
	}
	home, err := env.homeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("cannot resolve home directory for WorkBuddy settings.json: %w", err)
	}
	return filepath.Join(home, ".workbuddy", "settings.json"), nil
}

type agentHooksInspect struct {
	Path             string   `json:"path"`
	Configured       bool     `json:"configured"`
	ConfiguredEvents []string `json:"configured_events,omitempty"`
	Error            string   `json:"error,omitempty"`
}

func agentAsSlice(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	return nil
}

func agentJSONEqual(a, b any) bool {
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return string(aj) == string(bj)
}

func agentFirstStringField(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return v
	}
	return ""
}

func removeManagedAgentHookGroups(groups []any, host string) []any {
	out := make([]any, 0, len(groups))
	for _, group := range groups {
		obj, ok := group.(map[string]any)
		if !ok {
			out = append(out, group)
			continue
		}
		if innerRaw, hasInner := obj["hooks"]; hasInner {
			inner := agentAsSlice(innerRaw)
			var kept []any
			for _, h := range inner {
				if hm, ok := h.(map[string]any); ok && isManagedAgentHookCommand(agentFirstStringField(hm, "command"), host) {
					continue
				}
				kept = append(kept, h)
			}
			if len(kept) == 0 {
				continue
			}
			copied := make(map[string]any, len(obj))
			for k, v := range obj {
				copied[k] = v
			}
			copied["hooks"] = kept
			out = append(out, copied)
			continue
		}
		if isManagedAgentHookCommand(agentFirstStringField(obj, "command"), host) {
			continue
		}
		out = append(out, obj)
	}
	return out
}

func groupsContainManagedAgentHook(groups []any, host string) bool {
	for _, group := range groups {
		obj, ok := group.(map[string]any)
		if !ok {
			continue
		}
		if innerRaw, hasInner := obj["hooks"]; hasInner {
			for _, h := range agentAsSlice(innerRaw) {
				if hm, ok := h.(map[string]any); ok && isManagedAgentHookCommand(agentFirstStringField(hm, "command"), host) {
					return true
				}
			}
		} else if isManagedAgentHookCommand(agentFirstStringField(obj, "command"), host) {
			return true
		}
	}
	return false
}

// installAgentHooks merges managed hooks into a Codex hooks.json or WorkBuddy
// settings.json while preserving every unrelated field and hook entry.
func installAgentHooks(path, host, cliPath, configPath string, events []string) (bool, error) {
	if strings.TrimSpace(path) == "" {
		return false, errors.New("host hook configuration path is empty")
	}
	if strings.TrimSpace(cliPath) == "" {
		return false, errors.New("RAGFlow CLI binary path is required")
	}
	root := map[string]any{}
	var original []byte
	if data, err := os.ReadFile(path); err == nil {
		original = data
		if len(strings.TrimSpace(string(data))) > 0 {
			if err := json.Unmarshal(data, &root); err != nil {
				return false, fmt.Errorf("parse existing %s: %w", path, err)
			}
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}
	hooksMap, _ := root["hooks"].(map[string]any)
	if hooksMap == nil {
		hooksMap = map[string]any{}
	}
	desired := buildAgentHookCommand(cliPath, host, configPath)
	for _, event := range events {
		existing := agentAsSlice(hooksMap[event])
		cleaned := removeManagedAgentHookGroups(existing, host)
		group := map[string]any{
			"hooks": []any{
				map[string]any{"type": "command", "command": desired, "timeout": 5},
			},
		}
		if agentHookEventUsesMatcher(event) {
			group["matcher"] = ".*"
		}
		cleaned = append(cleaned, group)
		hooksMap[event] = cleaned
	}
	root["hooks"] = hooksMap
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return false, err
	}
	encoded = append(encoded, '\n')
	if string(original) == string(encoded) {
		return false, nil
	}
	dir := filepath.Dir(path)
	if err := ensurePrivateDir(dir); err != nil {
		return false, err
	}
	if err := atomicWritePrivateFile(dir, path, encoded); err != nil {
		return false, err
	}
	return true, nil
}

func uninstallAgentHooks(path, host string) (bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return false, nil
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return false, fmt.Errorf("parse %s: %w", path, err)
	}
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		return false, nil
	}
	changed := false
	for event, raw := range hooksMap {
		groups := agentAsSlice(raw)
		cleaned := removeManagedAgentHookGroups(groups, host)
		if len(cleaned) != len(groups) || !agentJSONEqual(groups, cleaned) {
			changed = true
		}
		if len(cleaned) == 0 {
			delete(hooksMap, event)
		} else {
			hooksMap[event] = cleaned
		}
	}
	if !changed {
		return false, nil
	}
	root["hooks"] = hooksMap
	encoded, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return false, err
	}
	encoded = append(encoded, '\n')
	dir := filepath.Dir(path)
	if err := ensurePrivateDir(dir); err != nil {
		return false, err
	}
	return true, atomicWritePrivateFile(dir, path, encoded)
}

func inspectAgentHooks(path, host string, events []string) agentHooksInspect {
	res := agentHooksInspect{Path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			res.Error = memorypkg.RedactDiagnostic(err.Error())
		}
		return res
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		res.Error = memorypkg.RedactDiagnostic(err.Error())
		return res
	}
	hooksMap, _ := root["hooks"].(map[string]any)
	for _, event := range events {
		if groupsContainManagedAgentHook(agentAsSlice(hooksMap[event]), host) {
			res.ConfiguredEvents = append(res.ConfiguredEvents, event)
		}
	}
	res.Configured = len(res.ConfiguredEvents) > 0
	return res
}

// DSH native plugin installation stages the bundled plugin into the private
// agent-memory config dir and writes a cordis patch entry. The user's real DSH
// profile is never edited automatically.
func resolveDSHPluginSource(env MemoryCLIEnv, override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override), nil
	}
	if v, ok := env.lookupEnv("RAGFLOW_DSH_PLUGIN_SOURCE"); ok && strings.TrimSpace(v) != "" {
		return filepath.Clean(v), nil
	}
	if exe, err := env.executable(); err == nil && exe != "" {
		candidate := filepath.Join(filepath.Dir(exe), "..", "plugins", "dsh-ragflow-memory")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return filepath.Clean(candidate), nil
		}
	}
	if wd := env.getwd(); wd != "" {
		candidate := filepath.Join(wd, "plugins", "dsh-ragflow-memory")
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return filepath.Clean(candidate), nil
		}
	}
	return "", errors.New("DSH plugin source not found; pass --dsh-plugin-source or set RAGFLOW_DSH_PLUGIN_SOURCE")
}

func resolveDSHPluginTargetDir(configPath, override string, env MemoryCLIEnv) string {
	if strings.TrimSpace(override) != "" {
		return filepath.Clean(override)
	}
	if v, ok := env.lookupEnv("RAGFLOW_DSH_PLUGIN_DIR"); ok && strings.TrimSpace(v) != "" {
		return filepath.Clean(v)
	}
	return filepath.Join(filepath.Dir(configPath), "dsh-plugin")
}

type dshPluginInstallResult struct {
	PluginDir string `json:"plugin_dir"`
	PatchFile string `json:"patch_file"`
	Source    string `json:"source"`
}

func installDSHPlugin(sourceDir, targetDir, cliPath, configPath string) (*dshPluginInstallResult, error) {
	if info, err := os.Stat(sourceDir); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("DSH plugin source directory %s is unavailable", sourceDir)
	}
	if err := ensurePrivateDir(targetDir); err != nil {
		return nil, err
	}
	pluginDir := filepath.Join(targetDir, "ragflow-memory")
	if err := ensurePrivateDir(pluginDir); err != nil {
		return nil, err
	}
	for _, name := range []string{"package.json", "index.js", "adapter.js"} {
		data, err := os.ReadFile(filepath.Join(sourceDir, name))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && name == "adapter.js" {
				continue
			}
			return nil, fmt.Errorf("read DSH plugin %s: %w", name, err)
		}
		if err := atomicWritePrivateFile(pluginDir, filepath.Join(pluginDir, name), data); err != nil {
			return nil, err
		}
	}
	patchPath := filepath.Join(targetDir, "ragflow-memory.patch.yml")
	entryPath := filepath.ToSlash(filepath.Join(pluginDir, "index.js"))
	patch := fmt.Sprintf(`# RAGFlow Agent Memory native DSH plugin.
# Pass this file with dsh --patch, or merge its single insert entry into
# $DSH_HOME/profiles/<profile>/cordis.patch.yml. The real DSH profile is not edited.
- insert:
    - id: ragflow-memory
      name: %s
      config:
        cliPath: %s
        configPath: %s
`, yamlSingleQuote(entryPath), yamlSingleQuote(cliPath), yamlSingleQuote(configPath))
	if err := atomicWritePrivateFile(targetDir, patchPath, []byte(patch)); err != nil {
		return nil, err
	}
	return &dshPluginInstallResult{PluginDir: pluginDir, PatchFile: patchPath, Source: sourceDir}, nil
}

func yamlSingleQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func uninstallDSHPlugin(targetDir string) (bool, error) {
	if strings.TrimSpace(targetDir) == "" {
		return false, nil
	}
	changed := false
	patch := filepath.Join(targetDir, "ragflow-memory.patch.yml")
	if _, err := os.Lstat(patch); err == nil {
		if err := os.Remove(patch); err != nil {
			return false, err
		}
		changed = true
	}
	pluginDir := filepath.Join(targetDir, "ragflow-memory")
	if err := os.RemoveAll(pluginDir); err != nil {
		return changed, err
	}
	return changed, nil
}
