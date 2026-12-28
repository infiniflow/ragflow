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
	"fmt"
	"io"
	"strings"

	memorypkg "ragflow/internal/memory"
)

func runMemoryHookCLI(args []string, explicitConfigPath string, hasExplicitConfig bool, stdout, stderr io.Writer, env MemoryCLIEnv) int {
	host := memorypkg.HostCodex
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
		case "--host":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --host requires a value.")
				return 2
			}
			canonical, hostErr := memorypkg.NormalizeHost(v)
			if hostErr != nil {
				fmt.Fprintln(stderr, "Error: "+hostErr.Message)
				return 2
			}
			host = canonical
		case "--config":
			v, ok := nextVal()
			if !ok {
				fmt.Fprintln(stderr, "Error: --config requires a file path.")
				return 2
			}
			explicitConfigPath = v
			hasExplicitConfig = true
		default:
			fmt.Fprintf(stderr, "Error: unknown hook flag %q.\n", name)
			return 2
		}
	}

	raw, err := io.ReadAll(io.LimitReader(env.Stdin, 4<<20))
	if err != nil {
		fmt.Fprintf(stderr, "Warning: failed to read hook event: %s\n", memorypkg.RedactDiagnostic(err.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	ev, normErr := memorypkg.NormalizeHostEvent(host, raw)
	if normErr != nil {
		fmt.Fprintf(stderr, "Warning: ignoring hook event: %s\n", memorypkg.RedactDiagnostic(normErr.Message))
		fmt.Fprintln(stdout, "{}")
		return 0
	}

	configPath, pathErr := resolveMemoryConfigPath(explicitConfigPath, hasExplicitConfig, env)
	if pathErr != nil {
		fmt.Fprintf(stderr, "Warning: failed to resolve memory hook config: %s\n", memorypkg.RedactDiagnostic(pathErr.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	cfg, cfgErr := loadMemoryConfig(configPath)
	if cfgErr != nil {
		fmt.Fprintf(stderr, "Warning: failed to load memory hook config: %s\n", memorypkg.RedactDiagnostic(cfgErr.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	target, _ := memoryTarget(cfg, host, env)
	agentID := strings.TrimSpace(target.AgentID)
	if agentID == "" {
		agentID = host
	}
	userID := strings.TrimSpace(target.UserID)
	if userID == "" {
		userID = strings.TrimSpace(cfg.Identity)
	}
	settings := agentHookSettings{
		Config: cfg, Target: target,
		BaseURL: memoryBaseURL(cfg, env),
		AgentID: agentID, UserID: userID,
		RemindEnabled: memoryRemindersEnabled(cfg, target),
	}
	store, storeErr := openMemoryQueueStore(env)
	if storeErr != nil {
		fmt.Fprintf(stderr, "Warning: failed to open local memory queue: %s\n", memorypkg.RedactDiagnostic(storeErr.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	res, ingestErr := store.ingestEvent(env.now(), ev, settings)
	if ingestErr != nil {
		fmt.Fprintf(stderr, "Warning: local hook capture failed: %s\n", memorypkg.RedactDiagnostic(ingestErr.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	if res.ShouldWakeFlush {
		// Wake-up is non-blocking and never performs network I/O inside Hook.
		_ = memoryCLIWake(env)
	}
	if !target.CaptureEnabled() {
		reason := "capture_disabled"
		if target.Mode == memorypkg.ModeReadOnly {
			reason = "read_only_mode"
		}
		_, _ = freezeAgentBatchesForHost(store, host, reason, "capture mode is "+target.Mode, env.now())
	}
	if res.ReminderText != "" && ev.HookEventName == memorypkg.EventUserPrompt {
		out := map[string]any{
			"additionalContext": ingestResultReminder(res.ReminderText),
			"hookSpecificOutput": map[string]any{
				"hookEventName":     memorypkg.EventUserPrompt,
				"additionalContext": ingestResultReminder(res.ReminderText),
			},
		}
		encoded, _ := json.Marshal(out)
		fmt.Fprintln(stdout, string(encoded))
		return 0
	}
	fmt.Fprintln(stdout, "{}")
	return 0
}

func ingestResultReminder(text string) string { return text }
