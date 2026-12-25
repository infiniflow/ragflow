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
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"ragflow/internal/memoryagent"
)

type agentBatchSummary struct {
	BatchID      string `json:"batch_id"`
	State        string `json:"state"`
	Reason       string `json:"reason,omitempty"`
	Host         string `json:"host,omitempty"`
	MemoryID     string `json:"memory_id"`
	SessionID    string `json:"session_id"`
	AgentID      string `json:"agent_id"`
	TurnCount    int    `json:"turn_count"`
	PayloadBytes int    `json:"payload_bytes"`
	Attempts     int    `json:"attempts,omitempty"`
	LastError    string `json:"last_error,omitempty"`
	SealedAt     string `json:"sealed_at"`
	NextRetryAt  string `json:"next_retry_at,omitempty"`
	RawID        string `json:"raw_id,omitempty"`
}

type agentQueueStatus struct {
	Version                int                 `json:"version"`
	HostObservations       map[string]any      `json:"host_observations,omitempty"`
	ActiveSessions         int                 `json:"active_sessions"`
	ActiveTurns            int                 `json:"active_turns"`
	ReadyTurns             int                 `json:"ready_turns"`
	CapacityPaused         bool                `json:"capacity_paused"`
	DroppedIncompleteCount int                 `json:"dropped_incomplete_count,omitempty"`
	SkippedEmptyCount      int                 `json:"skipped_empty_count,omitempty"`
	LastUploadAt           string              `json:"last_upload_at,omitempty"`
	LastError              string              `json:"last_error,omitempty"`
	Metrics                agentQueueMetrics   `json:"metrics,omitempty"`
	Batches                map[string]int      `json:"batches"`
	BatchList              []agentBatchSummary `json:"batch_list,omitempty"`
	UsageBytes             int64               `json:"usage_bytes"`
	QueueMaxBytes          int64               `json:"queue_max_bytes"`
}

type agentStatusResult struct {
	ConfigPath    string                            `json:"config_path"`
	ConfigPresent bool                              `json:"config_present"`
	Hosts         map[string]memoryagent.HostTarget `json:"hosts,omitempty"`
	Capabilities  []memoryagent.HostCapabilities    `json:"capabilities,omitempty"`
	Hooks         map[string]agentHooksInspect      `json:"hooks,omitempty"`
	Queue         *agentQueueStatus                 `json:"queue,omitempty"`
	Scheduler     memorySchedulerStatus             `json:"scheduler"`
}

func summarizeBatches(batches []*agentSealedBatch) (map[string]int, []agentBatchSummary) {
	counts := map[string]int{}
	list := make([]agentBatchSummary, 0, len(batches))
	for _, b := range batches {
		counts[b.State]++
		list = append(list, agentBatchSummary{
			BatchID: b.BatchID, State: b.State, Reason: b.Reason,
			Host: b.Host, MemoryID: b.MemoryID, SessionID: b.SessionID, AgentID: b.AgentID,
			TurnCount: b.TurnCount, PayloadBytes: b.PayloadBytes, Attempts: b.Attempts,
			LastError: b.LastError, SealedAt: b.SealedAt, NextRetryAt: b.NextRetryAt, RawID: b.RawID,
		})
	}
	return counts, list
}

func runMemoryAgentStatusCLI(args []string, explicitConfigPath string, hasExplicitConfig bool, stdout, stderr io.Writer, env MemoryCLIEnv) int {
	format := "text"
	hostFilter := ""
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
		case "--host":
			v, ok := nextVal()
			if !ok {
				fmt.Fprintln(stderr, "Error: --host requires a value.")
				return 2
			}
			canonical, hostErr := memoryagent.NormalizeHost(v)
			if hostErr != nil {
				fmt.Fprintln(stderr, "Error: "+hostErr.Message)
				return 2
			}
			hostFilter = canonical
		case "--dir":
			// Accept and ignore --dir; directory binding is not supported.
			if _, ok := nextVal(); !ok {
				fmt.Fprintln(stderr, "Error: --dir requires a value.")
				return 2
			}
		default:
			fmt.Fprintf(stderr, "Error: unknown status flag %q.\n", name)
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
	result := &agentStatusResult{ConfigPath: configPath, ConfigPresent: len(cfg.Hosts) > 0, Hosts: cfg.Hosts}
	for _, host := range []string{memoryagent.HostCodex, memoryagent.HostDSH, memoryagent.HostWorkBuddy} {
		if hostFilter != "" && host != hostFilter {
			continue
		}
		result.Capabilities = append(result.Capabilities, memoryagent.HostCapabilitiesFor(host))
	}
	result.Hooks = map[string]agentHooksInspect{}
	if hostFilter == "" || hostFilter == memoryagent.HostCodex {
		path, _ := resolveCodexHooksPath(env, "")
		result.Hooks[memoryagent.HostCodex] = inspectAgentHooks(path, memoryagent.HostCodex, codexManagedEvents)
	}
	if hostFilter == "" || hostFilter == memoryagent.HostWorkBuddy {
		path, _ := resolveWorkBuddySettingsPath(env, "")
		result.Hooks[memoryagent.HostWorkBuddy] = inspectAgentHooks(path, memoryagent.HostWorkBuddy, workBuddyManagedEvents)
	}
	if hostFilter == "" || hostFilter == memoryagent.HostDSH {
		pluginDir := resolveDSHPluginTargetDir(configPath, "", env)
		patch := pluginDir + "/ragflow-memory.patch.yml"
		result.Hooks[memoryagent.HostDSH] = agentHooksInspect{Path: patch, Configured: fileExists(patch)}
	}
	store, storeErr := openAgentQueueStore(env)
	if storeErr != nil {
		fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(storeErr.Error()))
		return 1
	}
	if err := store.withLockNoSave(func() error {
		state, err := store.loadStateLocked()
		if err != nil {
			return err
		}
		batches, err := store.listBatchesLocked()
		if err != nil {
			return err
		}
		counts, list := summarizeBatches(batches)
		queue := &agentQueueStatus{
			Version: state.Version, HostObservations: map[string]any{},
			CapacityPaused:         state.CapacityPaused,
			DroppedIncompleteCount: state.DroppedIncompleteCount, SkippedEmptyCount: state.SkippedEmptyCount,
			LastUploadAt: state.LastUploadAt, LastError: state.LastError, Metrics: state.Metrics,
			Batches: counts, BatchList: list, UsageBytes: store.totalUsageBytesLocked(), QueueMaxBytes: cfg.QueueMaxBytes,
		}
		for name, obs := range state.HostObservations {
			queue.HostObservations[name] = obs
		}
		for _, sess := range state.Sessions {
			if sess == nil {
				continue
			}
			if hostFilter != "" && sess.Host != hostFilter {
				continue
			}
			queue.ActiveSessions++
			queue.ActiveTurns += len(sess.ActiveTurns)
			queue.ReadyTurns += len(sess.ReadyTurns)
		}
		result.Queue = queue
		return nil
	}); err != nil {
		fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
		return 1
	}
	result.Scheduler = memoryCLISchedulerStatus(env)
	if format == "json" {
		encoded, _ := json.Marshal(result)
		fmt.Fprintln(stdout, string(encoded))
		return 0
	}
	fmt.Fprintf(stdout, "RAGFlow Agent Memory status\n")
	fmt.Fprintf(stdout, "  config: %s\n", result.ConfigPath)
	hosts := make([]string, 0, len(result.Hosts))
	for h := range result.Hosts {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	for _, h := range hosts {
		t := result.Hosts[h]
		fmt.Fprintf(stdout, "  target[%s]: memory=%s mode=%s reminders=%t\n", h, t.MemoryID, t.Mode, memoryAgentRemindersEnabled(cfg, t))
	}
	for _, h := range []string{memoryagent.HostCodex, memoryagent.HostDSH, memoryagent.HostWorkBuddy} {
		if hook, ok := result.Hooks[h]; ok {
			fmt.Fprintf(stdout, "  hooks[%s]: %s configured=%t\n", h, hook.Path, hook.Configured)
		}
	}
	fmt.Fprintf(stdout, "  scheduler: installed=%t enabled=%t supported=%t kind=%s\n", result.Scheduler.Installed, result.Scheduler.Enabled, result.Scheduler.Supported, result.Scheduler.Kind)
	if result.Queue != nil {
		q := result.Queue
		fmt.Fprintf(stdout, "  queue: sessions=%d active_turns=%d ready_turns=%d usage=%d/%d paused=%t\n", q.ActiveSessions, q.ActiveTurns, q.ReadyTurns, q.UsageBytes, q.QueueMaxBytes, q.CapacityPaused)
		states := make([]string, 0, len(q.Batches))
		for s := range q.Batches {
			states = append(states, s)
		}
		sort.Strings(states)
		for _, s := range states {
			fmt.Fprintf(stdout, "    %s: %d\n", s, q.Batches[s])
		}
		if q.DroppedIncompleteCount > 0 {
			fmt.Fprintf(stdout, "  dropped incomplete turns: %d\n", q.DroppedIncompleteCount)
		}
		if q.LastError != "" {
			fmt.Fprintf(stdout, "  last error: %s\n", q.LastError)
		}
	}
	return 0
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func parseStrictInt(value string) (int, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || strings.ContainsAny(trimmed, ".eE") {
		return 0, fmt.Errorf("not an integer")
	}
	return strconv.Atoi(trimmed)
}

func runMemoryAgentQueueCLI(args []string, explicitConfigPath string, hasExplicitConfig bool, stdout, stderr io.Writer, env MemoryCLIEnv) int {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		printMemoryAgentCLIUsage(stdout)
		return 0
	}
	sub := args[0]
	rest := args[1:]
	format := "plain"
	yes := false
	stateFilter := ""
	var positional []string
	for i := 0; i < len(rest); i++ {
		name, val, hasInline := strings.Cut(rest[i], "=")
		nextVal := func() (string, bool) {
			if hasInline {
				return val, true
			}
			if i+1 >= len(rest) {
				return "", false
			}
			i++
			return rest[i], true
		}
		switch name {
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
			if !ok || (v != "json" && v != "plain" && v != "text") {
				fmt.Fprintln(stderr, "Error: --output must be json or plain.")
				return 2
			}
			format = v
		case "--yes":
			yes = true
		case "--state":
			v, ok := nextVal()
			if !ok {
				fmt.Fprintln(stderr, "Error: --state requires a value.")
				return 2
			}
			stateFilter = v
		default:
			if strings.HasPrefix(name, "-") {
				fmt.Fprintf(stderr, "Error: unknown queue flag %q.\n", name)
				return 2
			}
			positional = append(positional, rest[i])
		}
	}
	store, err := openAgentQueueStore(env)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
		return 2
	}
	switch sub {
	case "list":
		var batches []*agentSealedBatch
		if err := store.withLockNoSave(func() error {
			var err error
			batches, err = store.listBatchesLocked()
			return err
		}); err != nil {
			fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
			return 1
		}
		counts, list := summarizeBatches(batches)
		if stateFilter != "" {
			var filtered []agentBatchSummary
			for _, item := range list {
				if item.State == stateFilter {
					filtered = append(filtered, item)
				}
			}
			list = filtered
		}
		if format == "json" {
			encoded, _ := json.Marshal(map[string]any{"batches": list, "counts": counts})
			fmt.Fprintln(stdout, string(encoded))
			return 0
		}
		if len(list) == 0 {
			fmt.Fprintln(stdout, "No queued batches.")
			return 0
		}
		for _, b := range list {
			fmt.Fprintf(stdout, "%s\t%s\thost=%s\tmemory=%s\tturns=%d\tbytes=%d\tattempts=%d\tsealed=%s\n",
				b.BatchID, b.State, b.Host, b.MemoryID, b.TurnCount, b.PayloadBytes, b.Attempts, b.SealedAt)
			if b.Reason != "" || b.LastError != "" {
				fmt.Fprintf(stdout, "  reason=%s error=%s\n", b.Reason, b.LastError)
			}
		}
		return 0
	case "retry":
		if len(positional) != 1 {
			fmt.Fprintln(stderr, "Error: queue retry requires a batch_id.")
			return 2
		}
		id := positional[0]
		if err := store.withLockNoSave(func() error {
			return store.markBatchLocked(id, func(b *agentSealedBatch) {
				b.State = agentBatchPending
				b.NextRetryAt = ""
				b.Attempts = 0
				b.LastError = ""
				b.ClaimOwner = ""
				b.ClaimedAt = ""
				deleteReason(b)
			})
		}); err != nil {
			fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
			return 1
		}
		if format == "json" {
			fmt.Fprintf(stdout, "{\"batch_id\":%q,\"state\":%q}\n", id, agentBatchPending)
		} else {
			fmt.Fprintf(stdout, "Batch %s marked pending for retry.\n", id)
		}
		return 0
	case "discard":
		if len(positional) != 1 {
			fmt.Fprintln(stderr, "Error: queue discard requires a batch_id.")
			return 2
		}
		id := positional[0]
		if !yes {
			fmt.Fprintln(stderr, "Error: queue discard requires --yes to confirm removing local captured data.")
			return 2
		}
		if err := store.withLockNoSave(func() error { return store.deleteBatchLocked(id) }); err != nil {
			fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
			return 1
		}
		if format == "json" {
			fmt.Fprintf(stdout, "{\"batch_id\":%q,\"discarded\":true}\n", id)
		} else {
			fmt.Fprintf(stdout, "Batch %s discarded.\n", id)
		}
		return 0
	default:
		fmt.Fprintf(stderr, "Error: unknown queue subcommand %q (expected list, retry, discard).\n", sub)
		return 2
	}
}

func deleteReason(b *agentSealedBatch) { b.Reason = "" }

type agentCLIConnection struct {
	BaseURL      string
	APIKey       string
	ControlToken string
	InstanceID   string
	Local        bool
}

func runMemoryAgentSearchCLI(args []string, _ string, _ bool, stdout, stderr io.Writer, env MemoryCLIEnv, fixedScope string) int {
	var (
		limit        int
		previewChars int
		filterHost   string
		agentID      string
		sessionID    string
		userID       string
		format       = "plain"
		queryParts   []string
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
		case "--limit":
			v, ok := nextVal()
			if !ok {
				fmt.Fprintln(stderr, "Error: --limit requires an integer.")
				return 2
			}
			n, convErr := parseStrictInt(v)
			if convErr != nil || n < 1 || n > memoryagent.MaxLimit {
				fmt.Fprintln(stderr, "Error: --limit must be between 1 and 100.")
				return 2
			}
			limit = n
		case "--preview-chars":
			v, ok := nextVal()
			if !ok {
				fmt.Fprintln(stderr, "Error: --preview-chars requires an integer.")
				return 2
			}
			n, convErr := parseStrictInt(v)
			if convErr != nil || n < 1 {
				fmt.Fprintln(stderr, "Error: --preview-chars must be a positive integer.")
				return 2
			}
			previewChars = n
		case "--output":
			v, ok := nextVal()
			if !ok || (v != "json" && v != "plain" && v != "text") {
				fmt.Fprintln(stderr, "Error: --output must be json or plain.")
				return 2
			}
			format = v
		case "--filter-host":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --filter-host requires a host.")
				return 2
			}
			canonical, hostErr := memoryagent.NormalizeHost(v)
			if hostErr != nil {
				fmt.Fprintln(stderr, "Error: "+hostErr.Message)
				return 2
			}
			filterHost = canonical
		case "--agent-id":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --agent-id requires a value.")
				return 2
			}
			agentID = strings.TrimSpace(v)
		case "--session-id":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --session-id requires a value.")
				return 2
			}
			sessionID = strings.TrimSpace(v)
		case "--user-id":
			v, ok := nextVal()
			if !ok || strings.TrimSpace(v) == "" {
				fmt.Fprintln(stderr, "Error: --user-id requires a value.")
				return 2
			}
			userID = strings.TrimSpace(v)
		default:
			if strings.HasPrefix(name, "-") {
				fmt.Fprintf(stderr, "Error: unknown search flag %q.\n", name)
				return 2
			}
			queryParts = append(queryParts, args[i])
		}
	}
	target, conn, code := resolveAgentCLIConnection(env, stderr)
	if code != 0 {
		return code
	}
	body := map[string]any{"scope": fixedScope, "query": strings.Join(queryParts, " ")}
	if limit > 0 {
		body["limit"] = limit
	}
	if previewChars > 0 {
		body["preview_chars"] = previewChars
	}
	if filterHost != "" {
		body["host"] = filterHost
	}
	if agentID != "" {
		body["agent_id"] = agentID
	}
	if sessionID != "" {
		body["session_id"] = sessionID
	}
	if userID != "" {
		body["user_id"] = userID
	}
	encoded, _ := json.Marshal(body)
	endpoint := strings.TrimRight(conn.BaseURL, "/") + "/api/v1/memories/" + url.PathEscape(target.MemoryID) + "/retrieve?view=agent"
	data, cliErr := doAgentCLIRequest(env, http.MethodPost, endpoint, conn, encoded)
	if cliErr != nil {
		writeAgentCLIError(stdout, stderr, cliErr)
		return 1
	}
	if format == "json" {
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	var resp memoryagent.SearchResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		fmt.Fprintf(stderr, "Error: malformed search response: %s\n", memoryagent.RedactDiagnostic(err.Error()))
		return 1
	}
	if len(resp.Results) == 0 {
		fmt.Fprintln(stdout, "No matching records.")
		return 0
	}
	for _, item := range resp.Results {
		fmt.Fprintf(stdout, "[%s] %s valid_at=%s\n%s\n", item.Type, item.ID, item.ValidAt, item.Content)
	}
	return 0
}

func runMemoryAgentReadRecordCLI(args []string, _ string, _ bool, stdout, stderr io.Writer, env MemoryCLIEnv) int {
	var format = "plain"
	var positional []string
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
		case "--output":
			v, ok := nextVal()
			if !ok || (v != "json" && v != "plain" && v != "text") {
				fmt.Fprintln(stderr, "Error: --output must be json or plain.")
				return 2
			}
			format = v
		default:
			if strings.HasPrefix(name, "-") {
				fmt.Fprintf(stderr, "Error: unknown read-record flag %q.\n", name)
				return 2
			}
			positional = append(positional, args[i])
		}
	}
	if len(positional) != 1 || strings.TrimSpace(positional[0]) == "" {
		fmt.Fprintln(stderr, "Error: read-record requires a record id.")
		return 2
	}
	target, conn, code := resolveAgentCLIConnection(env, stderr)
	if code != 0 {
		return code
	}
	endpoint := strings.TrimRight(conn.BaseURL, "/") + "/api/v1/messages/" + target.MemoryID + ":" + url.PathEscape(strings.TrimSpace(positional[0])) + "/content?view=agent"
	data, cliErr := doAgentCLIRequest(env, http.MethodGet, endpoint, conn, nil)
	if cliErr != nil {
		writeAgentCLIError(stdout, stderr, cliErr)
		return 1
	}
	if format == "json" {
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	var rec memoryagent.Record
	if err := json.Unmarshal(data, &rec); err != nil {
		fmt.Fprintf(stderr, "Error: malformed record response: %s\n", memoryagent.RedactDiagnostic(err.Error()))
		return 1
	}
	fmt.Fprintf(stdout, "[%s] %s valid_at=%s\n%s\n", rec.Type, rec.ID, rec.ValidAt, rec.Content)
	return 0
}

// resolveAgentCLIConnection reads only the trusted local config selected by the
// desktop/host binding and discovers the running local desktop instance. The
// model cannot choose a target, URL or credential through CLI arguments.
func resolveAgentCLIConnection(env MemoryCLIEnv, stderr io.Writer) (memoryagent.HostTarget, agentCLIConnection, int) {
	dir, dirErr := env.userConfigDir()
	if dirErr != nil || strings.TrimSpace(dir) == "" {
		fmt.Fprintln(stderr, "Error: cannot resolve the trusted local Agent Memory config directory.")
		return memoryagent.HostTarget{}, agentCLIConnection{}, 1
	}
	configPath := filepath.Join(filepath.Clean(dir), "ragflow", "agent-memory", "config.json")
	cfg, err := loadMemoryAgentConfig(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %s\n", memoryagent.RedactDiagnostic(err.Error()))
		return memoryagent.HostTarget{}, agentCLIConnection{}, 2
	}
	// Read commands never accept a model-supplied config path or host override:
	// they use the current shared selection directly. With a trusted
	// default_host that host wins; without one, multiple readable hosts are
	// accepted only while they point at the same memory, otherwise recall fails
	// closed instead of guessing.
	target, targetCode := resolveSharedReadTarget(cfg, env, stderr)
	if targetCode != 0 {
		return memoryagent.HostTarget{}, agentCLIConnection{}, targetCode
	}
	if strings.TrimSpace(target.MemoryID) == "" {
		fmt.Fprintln(stderr, "Error: no memory target configured (run memory setup or select a target in desktop settings).")
		return memoryagent.HostTarget{}, agentCLIConnection{}, 2
	}
	if !target.ReadEnabled() {
		fmt.Fprintln(stderr, "Error: memory recall is disabled or has no readable target for this host.")
		return memoryagent.HostTarget{}, agentCLIConnection{}, 2
	}
	discovery, discoveryErr := loadMemoryAgentInstance(env)
	// Legacy explicit remote reads use only the trusted config values, never
	// shell-injected RAGFLOW_HOST/RAGFLOW_API_KEY overrides.
	legacyBase := strings.TrimSpace(cfg.ServerURL)
	legacyKey := strings.TrimSpace(cfg.APIKey)
	if cfg.LocalInstanceID != "" {
		if discoveryErr != nil || discovery == nil || discovery.InstanceID != cfg.LocalInstanceID {
			fmt.Fprintln(stderr, "Error: DESKTOP_UNAVAILABLE: the configured local desktop instance is not running.")
			return memoryagent.HostTarget{}, agentCLIConnection{}, 1
		}
		return target, agentCLIConnection{
			BaseURL: discovery.Endpoint, ControlToken: discovery.ControlToken,
			InstanceID: discovery.InstanceID, Local: true,
		}, 0
	}
	if legacyBase != "" && legacyKey != "" {
		return target, agentCLIConnection{BaseURL: legacyBase, APIKey: legacyKey}, 0
	}
	fmt.Fprintln(stderr, "Error: DESKTOP_UNAVAILABLE: local RAGFlow desktop instance is not running.")
	return memoryagent.HostTarget{}, agentCLIConnection{}, 1
}

func resolveSharedReadTarget(cfg *memoryagent.FileConfig, env MemoryCLIEnv, stderr io.Writer) (memoryagent.HostTarget, int) {
	host := strings.TrimSpace(cfg.DefaultHost)
	if host != "" {
		target, ok := memoryAgentTarget(cfg, host, env)
		if !ok {
			fmt.Fprintf(stderr, "Error: host %s has no configured memory target.\n", host)
			return memoryagent.HostTarget{}, 2
		}
		return target, 0
	}
	keys := make([]string, 0, len(cfg.Hosts))
	for key := range cfg.Hosts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var (
		first    memoryagent.HostTarget
		found    bool
		memoryID string
		conflict bool
	)
	for _, key := range keys {
		target, ok := memoryAgentTarget(cfg, key, env)
		if !ok || !target.ReadEnabled() {
			continue
		}
		mid := strings.TrimSpace(target.MemoryID)
		if !found {
			first = target
			memoryID = mid
			found = true
			continue
		}
		if mid != memoryID {
			conflict = true
		}
	}
	if !found {
		fmt.Fprintln(stderr, "Error: no readable memory target is configured.")
		return memoryagent.HostTarget{}, 2
	}
	if conflict {
		fmt.Fprintln(stderr, "Error: multiple host targets are configured; set the desktop default host.")
		return memoryagent.HostTarget{}, 2
	}
	return first, 0
}

type agentCLIErrorEnvelope struct {
	Error memoryagent.Error `json:"error"`
}

type agentCLIError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func doAgentCLIRequest(env MemoryCLIEnv, method, endpoint string, conn agentCLIConnection, body []byte) (json.RawMessage, *agentCLIError) {
	var reader io.Reader
	if body != nil {
		reader = strings.NewReader(string(body))
	}
	req, err := http.NewRequest(method, endpoint, reader)
	if err != nil {
		return nil, &agentCLIError{Code: memoryagent.ErrInvalidArgument, Message: memoryagent.RedactDiagnostic(err.Error())}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if conn.Local {
		if conn.ControlToken != "" {
			req.Header.Set(memoryagent.DesktopControlHeader, conn.ControlToken)
		}
	} else if conn.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+conn.APIKey)
	}
	resp, err := env.httpClient().Do(req)
	if err != nil {
		return nil, &agentCLIError{Code: memoryagent.ErrUnavailable, Message: memoryagent.RedactDiagnostic(err.Error()), Retryable: true}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, memoryagent.DefaultMaxResponse+1))
	if err != nil {
		return nil, &agentCLIError{Code: memoryagent.ErrUnavailable, Message: memoryagent.RedactDiagnostic(err.Error()), Retryable: true}
	}
	if len(raw) > memoryagent.DefaultMaxResponse {
		return nil, &agentCLIError{Code: memoryagent.ErrPayloadTooLarge, Message: "response exceeds the maximum allowed size"}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, &agentCLIError{Code: memoryagent.ErrAccessDenied, Message: "Authorization is not valid."}
	}
	var envelope agentCaptureEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, &agentCLIError{Code: memoryagent.ErrUnavailable, Message: "invalid server response", Retryable: true}
	}
	if envelope.Code != 0 {
		message := envelope.Message
		cliErr := &agentCLIError{Code: memoryagent.ErrUnavailable, Message: strings.TrimSpace(message)}
		var detail agentCLIErrorEnvelope
		if json.Unmarshal(envelope.Data, &detail) == nil && detail.Error.Code != "" {
			cliErr.Code = detail.Error.Code
			cliErr.Message = detail.Error.Message
			cliErr.Retryable = detail.Error.Retryable
		}
		if cliErr.Message == "" {
			cliErr.Message = "memory request failed"
		}
		return nil, cliErr
	}
	return envelope.Data, nil
}

func writeAgentCLIError(stdout, stderr io.Writer, cliErr *agentCLIError) {
	if cliErr == nil {
		return
	}
	encoded, _ := json.Marshal(agentCLIErrorEnvelope{Error: memoryagent.Error{Code: cliErr.Code, Message: cliErr.Message, Retryable: cliErr.Retryable}})
	fmt.Fprintln(stdout, string(encoded))
	fmt.Fprintln(stderr, "Error: "+memoryagent.RedactDiagnostic(cliErr.Message))
}
