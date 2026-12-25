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

	"ragflow/internal/memoryagent"
)

func runMemoryAgentHookCLI(args []string, explicitConfigPath string, hasExplicitConfig bool, stdout, stderr io.Writer, env MemoryCLIEnv) int {
	host := memoryagent.HostCodex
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
			canonical, hostErr := memoryagent.NormalizeHost(v)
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
		fmt.Fprintf(stderr, "Warning: failed to read hook event: %s\n", memoryagent.RedactDiagnostic(err.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	ev, normErr := memoryagent.NormalizeHostEvent(host, raw)
	if normErr != nil {
		fmt.Fprintf(stderr, "Warning: ignoring hook event: %s\n", memoryagent.RedactDiagnostic(normErr.Message))
		fmt.Fprintln(stdout, "{}")
		return 0
	}

	configPath, pathErr := resolveMemoryAgentConfigPath(explicitConfigPath, hasExplicitConfig, env)
	if pathErr != nil {
		fmt.Fprintf(stderr, "Warning: failed to resolve memory hook config: %s\n", memoryagent.RedactDiagnostic(pathErr.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	cfg, cfgErr := loadMemoryAgentConfig(configPath)
	if cfgErr != nil {
		fmt.Fprintf(stderr, "Warning: failed to load memory hook config: %s\n", memoryagent.RedactDiagnostic(cfgErr.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	target, _ := memoryAgentTarget(cfg, host, env)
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
		BaseURL: memoryAgentBaseURL(cfg, env),
		AgentID: agentID, UserID: userID,
		RemindEnabled: memoryAgentRemindersEnabled(cfg, target),
	}
	store, storeErr := openAgentQueueStore(env)
	if storeErr != nil {
		fmt.Fprintf(stderr, "Warning: failed to open local memory queue: %s\n", memoryagent.RedactDiagnostic(storeErr.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	res, ingestErr := store.ingestEvent(env.now(), ev, settings)
	if ingestErr != nil {
		fmt.Fprintf(stderr, "Warning: local hook capture failed: %s\n", memoryagent.RedactDiagnostic(ingestErr.Error()))
		fmt.Fprintln(stdout, "{}")
		return 0
	}
	if res.ShouldWakeFlush {
		// Wake-up is non-blocking and never performs network I/O inside Hook.
		_ = memoryCLIWake(env)
	}
	if !target.CaptureEnabled() {
		reason := "capture_disabled"
		if target.Mode == memoryagent.ModeReadOnly {
			reason = "read_only_mode"
		}
		_, _ = freezeAgentBatchesForHost(store, host, reason, "capture mode is "+target.Mode, env.now())
	}
	if res.ReminderText != "" && ev.HookEventName == memoryagent.EventUserPrompt {
		out := map[string]any{
			"additionalContext": ingestResultReminder(res.ReminderText),
			"hookSpecificOutput": map[string]any{
				"hookEventName":     memoryagent.EventUserPrompt,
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
