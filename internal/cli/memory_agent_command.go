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

// IsMemoryCommand reports whether args invoke the `memory` subcommand.
func IsMemoryCommand(args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return false
		}
		if arg == "--config" {
			i++
			continue
		}
		if strings.HasPrefix(arg, "--config=") {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			return false
		}
		return arg == "memory"
	}
	return false
}

// RunMemoryCLI executes `ragflow-cli memory ...` and returns the process exit
// code: 0 success, 1 server/network error, 2 argument or local config error.
func RunMemoryCLI(args []string, stdout, stderr io.Writer) int {
	return RunMemoryCLIWithEnv(args, stdout, stderr, defaultMemoryCLIEnv())
}

// RunMemoryCLIWithEnv executes with injectable environment hooks for tests.
func RunMemoryCLIWithEnv(args []string, stdout, stderr io.Writer, env MemoryCLIEnv) int {
	if env.LookupEnv == nil {
		env.LookupEnv = defaultMemoryCLIEnv().LookupEnv
	}
	if env.UserConfigDir == nil {
		env.UserConfigDir = defaultMemoryCLIEnv().UserConfigDir
	}
	if env.HomeDir == nil {
		env.HomeDir = defaultMemoryCLIEnv().HomeDir
	}
	if env.Getwd == nil {
		env.Getwd = defaultMemoryCLIEnv().Getwd
	}
	if env.HTTPClient == nil {
		env.HTTPClient = defaultMemoryCLIEnv().HTTPClient
	}
	if env.Now == nil {
		env.Now = defaultMemoryCLIEnv().Now
	}
	if env.Stdin == nil {
		env.Stdin = defaultMemoryCLIEnv().Stdin
	}
	if env.Executable == nil {
		env.Executable = defaultMemoryCLIEnv().Executable
	}

	var explicitConfigPath string
	hasExplicitConfig := false
	subArgs := make([]string, 0, len(args))
	foundMemory := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !foundMemory {
			if arg == "--config" {
				if i+1 >= len(args) {
					fmt.Fprintln(stderr, "Error: --config requires a file path.")
					return 2
				}
				explicitConfigPath = args[i+1]
				hasExplicitConfig = true
				i++
				continue
			}
			if strings.HasPrefix(arg, "--config=") {
				explicitConfigPath = strings.TrimPrefix(arg, "--config=")
				hasExplicitConfig = true
				continue
			}
			if arg == "memory" {
				foundMemory = true
				continue
			}
			fmt.Fprintf(stderr, "Error: unexpected argument before memory command: %s\n", arg)
			return 2
		}
		subArgs = append(subArgs, arg)
	}
	if !foundMemory || len(subArgs) == 0 {
		fmt.Fprintln(stderr, "Error: missing memory subcommand (expected: setup, hook, flush, status, queue, search-facts, search-messages, read-record).")
		return 2
	}
	switch subArgs[0] {
	case "--help", "-h":
		printMemoryAgentCLIUsage(stdout)
		return 0
	case "setup":
		return runMemoryAgentSetupCLI(subArgs[1:], explicitConfigPath, hasExplicitConfig, stdout, stderr, env)
	case "hook":
		return runMemoryAgentHookCLI(subArgs[1:], explicitConfigPath, hasExplicitConfig, stdout, stderr, env)
	case "flush":
		return runMemoryAgentFlushCLI(subArgs[1:], explicitConfigPath, hasExplicitConfig, stdout, stderr, env)
	case "status":
		return runMemoryAgentStatusCLI(subArgs[1:], explicitConfigPath, hasExplicitConfig, stdout, stderr, env)
	case "queue":
		return runMemoryAgentQueueCLI(subArgs[1:], explicitConfigPath, hasExplicitConfig, stdout, stderr, env)
	case "search-facts":
		return runMemoryAgentSearchCLI(subArgs[1:], explicitConfigPath, hasExplicitConfig, stdout, stderr, env, memoryagent.ScopeFacts)
	case "search-messages":
		return runMemoryAgentSearchCLI(subArgs[1:], explicitConfigPath, hasExplicitConfig, stdout, stderr, env, memoryagent.ScopeRaw)
	case "read-record":
		return runMemoryAgentReadRecordCLI(subArgs[1:], explicitConfigPath, hasExplicitConfig, stdout, stderr, env)
	default:
		fmt.Fprintf(stderr, "Error: unknown memory subcommand %q (expected: setup, hook, flush, status, queue, search-facts, search-messages, read-record).\n", subArgs[0])
		return 2
	}
}

func printMemoryAgentCLIUsage(w io.Writer) {
	fmt.Fprintln(w, `Usage:
  ragflow-cli memory setup --agent-host codex|dsh|workbuddy --memory-id ID [--mode read_capture|read_only|disabled]
        [--server URL] [--enable-remind|--no-remind] [--no-hooks] [--no-scheduler]
        [--host-config PATH] [--dsh-plugin-source PATH] [--dsh-plugin-dir PATH]
        [--disable|--uninstall] [--output text|json] [--config PATH]
  ragflow-cli memory hook --host codex|dsh|workbuddy [--config PATH] < event.json
  ragflow-cli memory flush [--batch BATCH_ID] [--output json|text] [--config PATH]
  ragflow-cli memory status [--host HOST] [--output text|json] [--config PATH]
  ragflow-cli memory queue list [--state STATE] [--output json|plain] [--config PATH]
  ragflow-cli memory queue retry <batch_id> [--output json|plain] [--config PATH]
  ragflow-cli memory queue discard <batch_id> --yes [--output json|plain] [--config PATH]
  ragflow-cli memory search-facts [query]
        [--limit N] [--preview-chars N] [--filter-host HOST] [--agent-id ID]
        [--session-id ID] [--user-id ID] [--output json|plain]
  ragflow-cli memory search-messages [query]
        [--limit N] [--preview-chars N] [--filter-host HOST] [--agent-id ID]
        [--session-id ID] [--user-id ID] [--output json|plain]
  ragflow-cli memory read-record <id> [--output json|plain]

Trusted configuration (setup/hook/flush/status/queue):
  1. --config <path>
  2. RAGFLOW_AGENT_MEMORY_CONFIG
  3. <UserConfigDir>/ragflow/agent-memory/config.json
Read commands (search-facts/search-messages/read-record) accept no --config
override and always use the default trusted config plus local discovery.

Environment overrides (setup/hook/flush/status/queue only):
  RAGFLOW_HOST                 Legacy explicit remote Base URL
  RAGFLOW_API_KEY              Legacy API key for explicit remote configs
  RAGFLOW_AGENT_MEMORY_STATE_DIR  Local queue directory override
  RAGFLOW_DSH_PLUGIN_SOURCE    Native DSH plugin source directory

The Hook command is strictly local and never performs network I/O. There is no
memory_add/CLI add command: agent memory records come only from host capture.
Read commands discover the running local desktop instance dynamically and use
the current shared trusted target selection (default_host when set; otherwise
multiple readable hosts must point at the same memory). Model arguments and env
overrides cannot choose a memory, URL or credential; --filter-host only filters
source records in the search result.`)
}

func runMemoryAgentFlushCLI(args []string, explicitConfigPath string, hasExplicitConfig bool, stdout, stderr io.Writer, env MemoryCLIEnv) int {
	format := "json"
	onlyBatch := ""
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
		case "--output":
			v, ok := nextVal()
			if !ok || (v != "json" && v != "text" && v != "plain") {
				fmt.Fprintln(stderr, "Error: --output must be json or text.")
				return 2
			}
			format = v
		case "--batch":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --batch requires a batch id.")
				return 2
			}
			onlyBatch = strings.TrimSpace(v)
		default:
			fmt.Fprintf(stderr, "Error: unknown flush flag %q.\n", name)
			return 2
		}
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
	settings := agentHookSettings{
		Config:  cfg,
		BaseURL: memoryAgentBaseURL(cfg, env),
		UserID:  cfg.Identity,
	}
	summary, flushErr := runAgentFlush(settings, env, onlyBatch)
	if flushErr != nil {
		fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(flushErr.Error()))
		return 1
	}
	if format == "json" {
		encoded, _ := json.Marshal(summary)
		fmt.Fprintln(stdout, string(encoded))
		return 0
	}
	fmt.Fprintf(stdout, "Flush completed: sealed=%d uploaded=%d deduplicated=%d retry=%d frozen=%d quarantined=%d skipped=%d\n",
		summary.SealedCount, summary.UploadedCount, summary.Deduplicated, summary.RetryCount, summary.FrozenCount, summary.QuarantinedCount, summary.SkippedCount)
	for _, e := range summary.Errors {
		fmt.Fprintln(stderr, "Warning: "+memoryagent.RedactDiagnostic(e))
	}
	return 0
}
