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
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	memorypkg "ragflow/internal/memory"
)

type agentTestEnv struct {
	env       MemoryCLIEnv
	configDir string
	stateDir  string
	config    string
	home      string
	now       time.Time
	nowMu     sync.Mutex
	calls     int32
}

func newAgentTestEnv(t *testing.T) *agentTestEnv {
	t.Helper()
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	te := &agentTestEnv{
		configDir: filepath.Join(dir, "config"),
		stateDir:  filepath.Join(dir, "config", "ragflow", "agent-memory"),
		home:      home,
		now:       time.Date(2026, 12, 24, 10, 0, 0, 0, time.Local),
	}
	te.config = filepath.Join(te.configDir, "ragflow", "agent-memory", "config.json")
	client := &http.Client{Timeout: 2 * time.Second, Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		atomic.AddInt32(&te.calls, 1)
		return http.DefaultTransport.RoundTrip(r)
	})}
	vars := map[string]string{
		"RAGFLOW_AGENT_MEMORY_STATE_DIR": te.stateDir,
	}
	te.env = MemoryCLIEnv{
		LookupEnv: func(key string) (string, bool) {
			v, ok := vars[key]
			return v, ok
		},
		UserConfigDir: func() (string, error) { return te.configDir, nil },
		HomeDir:       func() (string, error) { return te.home, nil },
		Getwd:         func() (string, error) { return home, nil },
		HTTPClient:    client,
		Now: func() time.Time {
			te.nowMu.Lock()
			defer te.nowMu.Unlock()
			return te.now
		},
		Executable: func() (string, error) { return "/usr/local/bin/ragflow-cli", nil },
	}
	return te
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (te *agentTestEnv) advance(d time.Duration) {
	te.nowMu.Lock()
	te.now = te.now.Add(d)
	te.nowMu.Unlock()
}

func (te *agentTestEnv) writeConfig(t *testing.T, cfg *memorypkg.FileConfig) {
	t.Helper()
	if err := memorypkg.SaveFileConfig(te.config, cfg); err != nil {
		t.Fatal(err)
	}
}

func (te *agentTestEnv) baseConfig(serverURL string) *memorypkg.FileConfig {
	cfg := memorypkg.DefaultFileConfig()
	cfg.ServerURL = serverURL
	cfg.Identity = "user-1"
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, UserID: "user-1", AgentID: "codex"}
	cfg.Hosts[memorypkg.HostDSH] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, UserID: "user-1", AgentID: "dsh"}
	return &cfg
}

func (te *agentTestEnv) hook(t *testing.T, host string, event map[string]any) string {
	t.Helper()
	raw, _ := json.Marshal(event)
	env := te.env
	env.Stdin = bytes.NewReader(raw)
	var stdout, stderr bytes.Buffer
	code := RunMemoryCLIWithEnv([]string{"memory", "hook", "--host", host, "--config", te.config}, &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("hook exit=%d stderr=%s", code, stderr.String())
	}
	if strings.TrimSpace(stderr.String()) != "" && !strings.Contains(stderr.String(), "Warning:") {
		t.Fatalf("unexpected hook stderr: %s", stderr.String())
	}
	var out map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &out); err != nil {
		t.Fatalf("hook output %q: %v", stdout.String(), err)
	}
	if hso, ok := out["hookSpecificOutput"].(map[string]any); ok {
		if s, _ := hso["additionalContext"].(string); s != "" {
			return s
		}
	}
	s, _ := out["additionalContext"].(string)
	return s
}

func (te *agentTestEnv) flush(t *testing.T) *agentFlushSummary {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := RunMemoryCLIWithEnv([]string{"memory", "flush", "--config", te.config, "--output", "json"}, &stdout, &stderr, te.env)
	if code != 0 {
		t.Fatalf("flush exit=%d stderr=%s", code, stderr.String())
	}
	var summary agentFlushSummary
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &summary); err != nil {
		t.Fatalf("flush output %q: %v", stdout.String(), err)
	}
	return &summary
}

func (te *agentTestEnv) batches(t *testing.T) []*agentSealedBatch {
	t.Helper()
	store, err := openMemoryQueueStore(te.env)
	if err != nil {
		t.Fatal(err)
	}
	var out []*agentSealedBatch
	if err := store.withLockNoSave(func() error {
		list, err := store.listBatchesLocked()
		out = list
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func (te *agentTestEnv) state(t *testing.T) *agentQueueState {
	t.Helper()
	store, err := openMemoryQueueStore(te.env)
	if err != nil {
		t.Fatal(err)
	}
	var out *agentQueueState
	if err := store.withLockNoSave(func() error {
		st, err := store.loadStateLocked()
		out = st
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func promptEvent(host, session, turn, prompt string) map[string]any {
	ev := map[string]any{
		"hook_event_name": "UserPromptSubmit",
		"session_id":      session,
		"turn_id":         turn,
		"prompt":          prompt,
		"timestamp":       "2026-12-24T10:00:00+08:00",
	}
	if host == memorypkg.HostWorkBuddy {
		delete(ev, "turn_id")
		ev["generation_id"] = turn
	}
	return ev
}

func stopEvent(host, session, turn, reply string) map[string]any {
	ev := map[string]any{
		"hook_event_name":        "Stop",
		"session_id":             session,
		"turn_id":                turn,
		"last_assistant_message": reply,
		"timestamp":              "2026-12-24T10:00:05+08:00",
	}
	if host == memorypkg.HostWorkBuddy {
		delete(ev, "turn_id")
		ev["generation_id"] = turn
	}
	return ev
}

func TestMemoryHookLocalCaptureReminderSealingAndRedaction(t *testing.T) {
	te := newAgentTestEnv(t)
	te.writeConfig(t, te.baseConfig("http://127.0.0.1:1"))
	beforeCalls := atomic.LoadInt32(&te.calls)

	// First prompt reminds once; duplicate prompt replay does not re-remind or double count.
	first := te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-1", "t1", "run tests with Bearer abcdefghijklmnopqrstuvwxyz"))
	if !strings.Contains(first, "memory_search_facts") || !strings.Contains(first, "memory_search_messages") || !strings.Contains(first, "memory_read_record") {
		t.Fatalf("first reminder = %q", first)
	}
	if again := te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-1", "t1", "run tests with Bearer abcdefghijklmnopqrstuvwxyz")); again != "" {
		t.Fatalf("duplicate prompt reminded again: %q", again)
	}
	if second := te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-1", "t2", "second turn")); second != "" {
		t.Fatalf("second prompt should not remind: %q", second)
	}
	// Compaction arms a one-shot reminder on the next prompt.
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "PostCompact", "session_id": "s-1", "trigger": "auto"})
	if afterCompact := te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-1", "t3", "third turn")); !strings.Contains(afterCompact, "memory_search_facts") {
		t.Fatalf("post-compaction reminder missing: %q", afterCompact)
	}
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "PostCompact", "session_id": "s-1", "trigger": "auto"})
	if once := te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-1", "t4", "fourth turn")); !strings.Contains(once, "memory_search_facts") {
		t.Fatalf("second post-compaction reminder missing: %q", once)
	}
	// Tool event becomes execution evidence; interrupt with evidence is a valid turn.
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "PostToolUse", "session_id": "s-1", "turn_id": "t4",
		"tool_name": "Bash", "tool_use_id": "c1",
		"tool_input":    map[string]any{"command": "go test ./..."},
		"tool_response": map[string]any{"exit_code": 0, "stdout": "PASS"},
	})
	for _, turn := range []string{"t1", "t2", "t3", "t4"} {
		te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-1", turn, "reply "+turn))
	}
	if len(te.batches(t)) != 0 {
		t.Fatal("batch sealed before five turns")
	}
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-1", "t5", "fifth turn"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-1", "t5", "fifth reply"))
	batches := te.batches(t)
	if len(batches) != 1 {
		t.Fatalf("batches after threshold = %d", len(batches))
	}
	batch := batches[0]
	if batch.TurnCount != 5 || batch.MemoryID != "mem-1" || batch.Host != "codex" || batch.State != agentBatchPending {
		t.Fatalf("batch = %+v", batch)
	}
	if batch.IdempotencyKey == "" || batch.BaseURL == "" || !strings.HasPrefix(batch.IdempotencyKey, "batch:") {
		t.Fatalf("frozen batch fields missing: %+v", batch)
	}
	if strings.Contains(string(batch.Request), "abcdefghijklmnopqrstuvwxyz") {
		t.Fatalf("secret leaked into local queue: %s", batch.Request)
	}
	if !strings.Contains(string(batch.Request), "[REDACTED]") || !strings.Contains(string(batch.Request), "go test ./...") {
		t.Fatalf("redacted request missing evidence: %s", batch.Request)
	}
	if atomic.LoadInt32(&te.calls) != beforeCalls {
		t.Fatal("hook performed network I/O")
	}
}

func TestMemoryHookReadOnlyAndDisabledModes(t *testing.T) {
	te := newAgentTestEnv(t)
	cfg := te.baseConfig("http://127.0.0.1:1")
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadOnly, UserID: "user-1"}
	te.writeConfig(t, cfg)
	if rem := te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-ro", "t1", "read only turn")); rem == "" {
		t.Fatal("read_only mode lost the recall reminder")
	}
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-ro", "t1", "answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-ro"})
	if len(te.batches(t)) != 0 {
		t.Fatal("read_only mode captured a batch")
	}
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeDisabled}
	te.writeConfig(t, cfg)
	if rem := te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-dis", "t1", "disabled turn")); rem != "" {
		t.Fatalf("disabled mode reminded: %q", rem)
	}
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-dis", "t1", "answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-dis"})
	if len(te.batches(t)) != 0 {
		t.Fatal("disabled mode captured a batch")
	}
}

func TestMemoryHookTargetSwitchKeepsInFlightTurnAndMultiHostIsolation(t *testing.T) {
	te := newAgentTestEnv(t)
	cfg := te.baseConfig("http://127.0.0.1:1")
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, UserID: "user-1"}
	te.writeConfig(t, cfg)
	// Turn 1 completes under mem-1 but below batch threshold.
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "shared", "t1", "mem1 turn"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "shared", "t1", "mem1 answer"))
	// Turn 2 starts under mem-1 and remains open.
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "shared", "t2", "old in-flight"))
	// Switch target to mem-2: new prompt seals old ready turns (t1) to mem-1.
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-2", Mode: memorypkg.ModeReadCapture, UserID: "user-1"}
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "shared", "t3", "new library turn"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "shared", "t3", "mem2 answer"))
	// Late Stop for the old in-flight turn must stay bound to mem-1 and seal there.
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "shared", "t2", "late old answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "shared"})

	batches := te.batches(t)
	byMemory := map[string][]*agentSealedBatch{}
	for _, b := range batches {
		byMemory[b.MemoryID] = append(byMemory[b.MemoryID], b)
	}
	if len(byMemory["mem-1"]) == 0 || len(byMemory["mem-2"]) == 0 {
		t.Fatalf("target switch batches = %+v", byMemory)
	}
	for _, b := range byMemory["mem-1"] {
		if !strings.Contains(string(b.Request), "mem1") && !strings.Contains(string(b.Request), "old in-flight") {
			t.Fatalf("mem-1 batch contains wrong turns: %s", b.Request)
		}
		if strings.Contains(string(b.Request), "new library turn") || strings.Contains(string(b.Request), "mem2 answer") {
			t.Fatalf("mem-2 turn crossed into mem-1: %s", b.Request)
		}
	}
	for _, b := range byMemory["mem-2"] {
		if !strings.Contains(string(b.Request), "new library turn") {
			t.Fatalf("mem-2 batch missing new turn: %s", b.Request)
		}
		if strings.Contains(string(b.Request), "late old answer") {
			t.Fatalf("late old turn crossed into mem-2: %s", b.Request)
		}
	}
	// Same session ID on DSH is a separate host buffer and seals independently.
	cfg.Hosts[memorypkg.HostDSH] = memorypkg.HostTarget{MemoryID: "mem-2", Mode: memorypkg.ModeReadCapture, UserID: "user-1"}
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostDSH, promptEvent(memorypkg.HostDSH, "shared", "t1", "dsh prompt"))
	te.hook(t, memorypkg.HostDSH, stopEvent(memorypkg.HostDSH, "shared", "t1", "dsh reply"))
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "SessionEnd", "session_id": "shared"})
	foundDSH := false
	for _, b := range te.batches(t) {
		if b.Host == memorypkg.HostDSH && b.MemoryID == "mem-2" && strings.Contains(string(b.Request), "dsh prompt") {
			foundDSH = true
		}
	}
	if !foundDSH {
		t.Fatal("dsh batch missing or collided with codex session")
	}
}

func TestMemoryHookLateEventMissingTurnIdDroppedAndCapacityExpiry(t *testing.T) {
	te := newAgentTestEnv(t)
	cfg := te.baseConfig("http://127.0.0.1:1")
	te.writeConfig(t, cfg)
	// Two active turns -> a tool event without turn_id cannot be attributed.
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-amb", "t1", "one"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "PostToolUse", "session_id": "s-amb", "tool_name": "Bash", "tool_input": map[string]any{"command": "git commit -m x"}, "tool_response": map[string]any{"exit_code": 0}})
	te.state(t)
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-amb"})
	if len(te.batches(t)) != 0 {
		t.Fatal("ambiguous event created a batch")
	}
	// Unknown explicit turn_id is never guessed into the current target.
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-amb", "unknown", "nope"))
	if len(te.batches(t)) != 0 {
		t.Fatal("unknown turn id wrote a batch")
	}

	// 24h expiry drops only temporary incomplete turns.
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-exp", "t1", "incomplete"))
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-exp2", "t1", "valid"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-exp2", "t1", "valid answer"))
	te.advance(25 * time.Hour)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-new", "t1", "after expiry"))
	st := te.state(t)
	if st.DroppedIncompleteCount < 1 {
		t.Fatalf("dropped incomplete = %d", st.DroppedIncompleteCount)
	}
	validSess := st.Sessions[agentSessionKey("codex", "mem-1", "s-exp2")]
	if validSess == nil || len(validSess.ReadyTurns) != 1 || validSess.ReadyTurns[0].Turn.UserInput != "valid" {
		t.Fatalf("valid completed turn was expired: %+v", validSess)
	}

	// Capacity pause blocks new non-drain capture but preserves ready/sealed data.
	cfg.QueueMaxBytes = 512
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-new"})
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-cap", "t1", strings.Repeat("x", 600)))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-cap", "t1", "answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-cap"})
	st = te.state(t)
	if !st.CapacityPaused {
		t.Fatal("capacity pause was not set")
	}
	// Paused hook still records a named drain transition so existing turns seal.
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-blocked", "t1", "blocked by cap"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-blocked"})
	st = te.state(t)
	if _, exists := st.Sessions[agentSessionKey("codex", "mem-1", "s-blocked")]; exists && len(st.Sessions[agentSessionKey("codex", "mem-1", "s-blocked")].ActiveTurns) > 0 && len(st.Sessions[agentSessionKey("codex", "mem-1", "s-blocked")].ReadyTurns) == 0 {
		t.Fatal("capacity-paused capture buffered a new turn")
	}
}

func TestMemoryHookTargetSwitchSealsCompletedUnpromotedOldTurnWithoutSealingInFlight(t *testing.T) {
	te := newAgentTestEnv(t)
	cfg := te.baseConfig("http://127.0.0.1:1")
	cfg.Identity = "user-1"
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, UserID: "user-1", AgentID: "codex"}
	te.writeConfig(t, cfg)
	// Start t1 and t2, then complete t1 (below the 5-turn threshold) while t2
	// remains in flight. Without a later prompt on the old library, t1 stays
	// CandidateValid in ActiveTurns and is not in ReadyTurns.
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "switch-session", "t1", "old completed below threshold"))
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "switch-session", "t2", "old still in flight"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "switch-session", "t1", "old completed answer"))
	if len(te.batches(t)) != 0 {
		t.Fatalf("below-threshold turn should not be sealed yet: %+v", te.batches(t))
	}
	// Switch target and identity while t2 is still running; the first prompt on
	// the new library must seal old completed t1 immediately, but not t2, and
	// must freeze t1's original identity.
	cfg.Identity = "user-2"
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-2", Mode: memorypkg.ModeReadCapture, UserID: "user-2", AgentID: "codex"}
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "switch-session", "t3", "new library turn"))
	batches := te.batches(t)
	if len(batches) != 1 {
		t.Fatalf("target switch batches after new prompt = %+v, want one old-memory batch", batches)
	}
	oldBatch := batches[0]
	if oldBatch.MemoryID != "mem-1" || oldBatch.Host != memorypkg.HostCodex {
		t.Fatalf("old batch target = %+v", oldBatch)
	}
	oldPayload := string(oldBatch.Request)
	if !strings.Contains(oldPayload, "old completed below threshold") ||
		strings.Contains(oldPayload, "old still in flight") ||
		strings.Contains(oldPayload, "new library turn") {
		t.Fatalf("target switch sealed wrong turns: %s", oldPayload)
	}
	if oldBatch.PrincipalID != "user-1" || !strings.Contains(oldPayload, `"user_id":"user-1"`) {
		t.Fatalf("old batch identity was not frozen: principal=%q payload=%s", oldBatch.PrincipalID, oldPayload)
	}
	// A delayed tool event with explicit old turn_id and the late Stop for t2
	// stay bound to mem-1 and do not seal t2 before it completes.
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "PostToolUse", "session_id": "switch-session", "turn_id": "t2",
		"tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./internal/cli/..."},
		"tool_response": map[string]any{"exit_code": 0, "stdout": "PASS"},
	})
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "switch-session", "t2", "late old answer"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "switch-session", "t3", "new library answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "switch-session"})

	batches = te.batches(t)
	byMemory := map[string][]*agentSealedBatch{}
	for _, batch := range batches {
		byMemory[batch.MemoryID] = append(byMemory[batch.MemoryID], batch)
	}
	if len(byMemory["mem-1"]) < 2 || len(byMemory["mem-2"]) == 0 {
		t.Fatalf("batches after delayed old events = %+v", byMemory)
	}
	foundLate := false
	for _, batch := range byMemory["mem-1"] {
		if batch.PrincipalID != "user-1" {
			t.Fatalf("mem-1 batch identity = %q", batch.PrincipalID)
		}
		payload := string(batch.Request)
		if strings.Contains(payload, "new library") {
			t.Fatalf("new library turn crossed into mem-1: %s", payload)
		}
		if strings.Contains(payload, "late old answer") {
			foundLate = true
			if !strings.Contains(payload, "go test ./internal/cli/...") || !strings.Contains(payload, `"user_id":"user-1"`) {
				t.Fatalf("late old turn missing evidence or frozen identity: %s", payload)
			}
		}
	}
	if !foundLate {
		t.Fatalf("delayed old in-flight turn did not seal to mem-1: %+v", byMemory["mem-1"])
	}
	for _, batch := range byMemory["mem-2"] {
		if strings.Contains(string(batch.Request), "old completed") || strings.Contains(string(batch.Request), "late old answer") {
			t.Fatalf("old turn crossed into mem-2: %s", batch.Request)
		}
	}
}

func TestMemoryHookLateNoTurnIDAfterTargetSwitchDoesNotCrossIntoNewMemory(t *testing.T) {
	te := newAgentTestEnv(t)
	cfg := te.baseConfig("http://127.0.0.1:1")
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, UserID: "user-1", AgentID: "codex"}
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-switch", "old-1", "old library prompt"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-switch", "old-1", "old library answer"))

	// Switch to mem-2; the new prompt seals the completed old turn to mem-1 and
	// starts an active turn under mem-2.
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-2", Mode: memorypkg.ModeReadCapture, UserID: "user-1", AgentID: "codex"}
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-switch", "new-1", "new library prompt"))
	batches := te.batches(t)
	if len(batches) != 1 || batches[0].MemoryID != "mem-1" {
		t.Fatalf("old completed turn was not sealed before new prompt: %+v", batches)
	}

	// Late/replayed old tool and Stop events with no turn_id must not attach to
	// the sole active turn in the new library.
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "PostToolUse", "session_id": "s-switch",
		"tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./late-old"},
		"tool_response": map[string]any{"exit_code": 0},
	})
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "Stop", "session_id": "s-switch",
		"last_assistant_message": "late old answer",
		"timestamp":              "2026-12-24T10:00:05+08:00",
	})
	st := te.state(t)
	newSess := st.Sessions[agentSessionKey(memorypkg.HostCodex, "mem-2", "s-switch")]
	if newSess == nil || newSess.ActiveTurns["new-1"] == nil {
		t.Fatalf("new library active turn missing: %+v", newSess)
	}
	newTurn := newSess.ActiveTurns["new-1"]
	if len(newTurn.RawExecution) != 0 || newTurn.CandidateValid || strings.Contains(newTurn.CandidateResponse, "late old answer") {
		t.Fatalf("late no-ID event attached to new library turn: %+v", newTurn)
	}

	// The explicit stop for the new turn still completes and seals only mem-2.
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-switch", "new-1", "new library answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-switch"})
	byMemory := map[string][]*agentSealedBatch{}
	for _, batch := range te.batches(t) {
		byMemory[batch.MemoryID] = append(byMemory[batch.MemoryID], batch)
	}
	if len(byMemory["mem-1"]) != 1 || len(byMemory["mem-2"]) != 1 {
		t.Fatalf("batches after switch = %+v", byMemory)
	}
	oldPayload := string(byMemory["mem-1"][0].Request)
	if !strings.Contains(oldPayload, "old library prompt") || !strings.Contains(oldPayload, "old library answer") ||
		strings.Contains(oldPayload, "new library") || strings.Contains(oldPayload, "late old answer") || strings.Contains(oldPayload, "late-old") {
		t.Fatalf("old library batch was polluted: %s", oldPayload)
	}
	newPayload := string(byMemory["mem-2"][0].Request)
	if !strings.Contains(newPayload, "new library prompt") || !strings.Contains(newPayload, "new library answer") ||
		strings.Contains(newPayload, "old library") || strings.Contains(newPayload, "late old answer") || strings.Contains(newPayload, "late-old") {
		t.Fatalf("new library batch was polluted: %s", newPayload)
	}

	// Normal no-turn-id host capture in a fresh session still works.
	normalPrompt := promptEvent(memorypkg.HostCodex, "s-normal", "ignored", "normal no id prompt")
	delete(normalPrompt, "turn_id")
	te.hook(t, memorypkg.HostCodex, normalPrompt)
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "PostToolUse", "session_id": "s-normal",
		"tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./normal"},
		"tool_response": map[string]any{"exit_code": 0},
	})
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "Stop", "session_id": "s-normal",
		"last_assistant_message": "normal no id answer",
		"timestamp":              "2026-12-24T10:00:05+08:00",
	})
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-normal"})
	foundNormal := false
	for _, batch := range te.batches(t) {
		if batch.MemoryID != "mem-2" {
			continue
		}
		payload := string(batch.Request)
		if strings.Contains(payload, "normal no id prompt") && strings.Contains(payload, "normal no id answer") &&
			strings.Contains(payload, "go test ./normal") {
			foundNormal = true
		}
	}
	if !foundNormal {
		t.Fatalf("normal no-turn-id capture missing: %+v", te.batches(t))
	}
}

func TestMemoryFlushRetryDedupeFreezeIdentityAndQuarantine(t *testing.T) {
	te := newAgentTestEnv(t)
	var mu sync.Mutex
	var requests []map[string]any
	var failFirst atomic.Bool
	failFirst.Store(true)
	var serverURL string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		mu.Lock()
		requests = append(requests, req)
		first := failFirst.Swap(false)
		mu.Unlock()
		if first {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0, "message": "success",
			"data": map[string]any{"id": "42", "type": "raw", "origin": "hook", "status": "saved", "deduplicated": len(requests) > 1},
		})
	}))
	defer server.Close()
	serverURL = server.URL
	cfg := te.baseConfig(serverURL)
	cfg.APIKey = "test-key"
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-flush", "t1", "flush me"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-flush", "t1", "flushed"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-flush"})
	if len(te.batches(t)) != 1 {
		t.Fatal("expected one sealed batch")
	}
	summary := te.flush(t)
	if summary.RetryCount != 1 || summary.UploadedCount != 0 {
		t.Fatalf("first flush summary = %+v", summary)
	}
	if len(te.batches(t)) != 1 || te.batches(t)[0].State != agentBatchRetry {
		t.Fatalf("batch after 500 = %+v", te.batches(t))
	}
	te.advance(2 * time.Minute)
	summary = te.flush(t)
	if summary.Deduplicated != 1 && summary.UploadedCount != 1 {
		t.Fatalf("second flush summary = %+v", summary)
	}
	if len(te.batches(t)) != 0 {
		t.Fatalf("confirmed batch not removed: %+v", te.batches(t))
	}
	mu.Lock()
	if len(requests) != 2 || requests[0]["idempotency_key"] != requests[1]["idempotency_key"] {
		t.Fatalf("retry changed frozen request: %+v", requests)
	}
	mu.Unlock()

	// ReadOnly mode freezes an existing pending batch without uploading.
	cfg2 := te.baseConfig("http://127.0.0.1:1")
	cfg2.APIKey = "test-key"
	te.writeConfig(t, cfg2)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-freeze", "t1", "freeze me"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-freeze", "t1", "freeze answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-freeze"})
	cfg2.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadOnly, UserID: "user-1"}
	te.writeConfig(t, cfg2)
	summary = te.flush(t)
	if summary.FrozenCount < 1 || len(te.batches(t)) != 1 || te.batches(t)[0].State != agentBatchFrozen || te.batches(t)[0].Reason != "read_only_mode" {
		t.Fatalf("freeze summary=%+v batches=%+v", summary, te.batches(t))
	}
	// Discard requires --yes; then removes the frozen file.
	var stdout, stderr bytes.Buffer
	if code := RunMemoryCLIWithEnv([]string{"memory", "queue", "discard", te.batches(t)[0].BatchID, "--config", te.config}, &stdout, &stderr, te.env); code != 2 {
		t.Fatalf("discard without --yes exit=%d", code)
	}
	// Identity change freezes a pending batch on retry too.
	cfg3 := te.baseConfig(serverURL)
	cfg3.APIKey = "test-key"
	te.writeConfig(t, cfg3)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-id", "t1", "identity turn"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-id", "t1", "identity answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-id"})
	cfg3.Identity = "user-2"
	te.writeConfig(t, cfg3)
	summary = te.flush(t)
	foundIdentity := false
	for _, b := range te.batches(t) {
		if b.Reason == "identity_changed" && b.State == agentBatchFrozen {
			foundIdentity = true
		}
	}
	if !foundIdentity {
		t.Fatalf("identity change did not freeze batches: %+v / %+v", summary, te.batches(t))
	}

	// Unreachable server keeps the batch in retry state with the frozen file.
	cfg4 := te.baseConfig("http://127.0.0.1:1")
	cfg4.APIKey = "test-key"
	cfg4.Hosts[memorypkg.HostDSH] = memorypkg.HostTarget{MemoryID: "mem-dsh", Mode: memorypkg.ModeReadCapture, UserID: "user-1"}
	te.writeConfig(t, cfg4)
	te.hook(t, memorypkg.HostDSH, promptEvent(memorypkg.HostDSH, "s-down", "t1", "offline batch"))
	te.hook(t, memorypkg.HostDSH, stopEvent(memorypkg.HostDSH, "s-down", "t1", "offline answer"))
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-down"})
	before := len(te.batches(t))
	summary = te.flush(t)
	if len(te.batches(t)) != before || summary.RetryCount < 1 {
		t.Fatalf("unreachable flush dropped data: %+v / %+v", summary, te.batches(t))
	}
	downRetry := false
	for _, b := range te.batches(t) {
		if b.State == agentBatchRetry && b.NextRetryAt != "" {
			downRetry = true
		}
	}
	if !downRetry {
		t.Fatal("unreachable batch not scheduled for retry")
	}
}

func TestMemoryHookOversizedBatchQuarantinedWithDiagnostic(t *testing.T) {
	te := newAgentTestEnv(t)
	cfg := te.baseConfig("http://127.0.0.1:1")
	cfg.MaxRequestBytes = 300
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-big", "t1", strings.Repeat("x", 1000)))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-big", "t1", "answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-big"})
	batches := te.batches(t)
	if len(batches) != 1 || batches[0].State != agentBatchQuarantined || batches[0].Reason != "request_exceeds_max_bytes" || batches[0].LastError == "" {
		t.Fatalf("oversized batch = %+v", batches)
	}
}

func TestMemoryFlushUnconfirmedReceiptQuarantinesAfterRetries(t *testing.T) {
	te := newAgentTestEnv(t)
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		// HTTP 200 with a truncated/invalid receipt: the outcome is unknown and
		// the frozen key must be retried before quarantining.
		_, _ = w.Write([]byte(`{"code":0,"data":`))
	}))
	defer server.Close()
	cfg := te.baseConfig(server.URL)
	cfg.APIKey = "test-key"
	cfg.DefaultHost = memorypkg.HostCodex
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-unknown", "t1", "unknown receipt"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-unknown", "t1", "answered"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-unknown"})
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			te.advance(2 * time.Minute)
		}
		_ = te.flush(t)
	}
	if atomic.LoadInt32(&requests) != 3 {
		t.Fatalf("requests = %d, want 3 attempts with the same key", requests)
	}
	batches := te.batches(t)
	if len(batches) != 1 || batches[0].State != agentBatchQuarantined || batches[0].Reason != "outcome_unknown" {
		t.Fatalf("unconfirmed batch = %+v", batches)
	}
	if batches[0].PayloadBytes == 0 || len(batches[0].Request) == 0 {
		t.Fatalf("quarantined batch lost payload: %+v", batches[0])
	}
}

func TestMemoryFlushAuthRevocationFreezesAndRetryReauthenticates(t *testing.T) {
	te := newAgentTestEnv(t)
	var allow atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allow.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("Authorization") != "Bearer new-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": 0, "message": "success",
			"data": map[string]any{"id": "9", "type": "raw", "origin": "hook", "status": "saved", "deduplicated": false},
		})
	}))
	defer server.Close()
	cfg := te.baseConfig(server.URL)
	cfg.APIKey = "old-key"
	cfg.DefaultHost = memorypkg.HostCodex
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-revoke", "t1", "revoked batch"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-revoke", "t1", "answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-revoke"})
	summary := te.flush(t)
	batches := te.batches(t)
	if summary.FrozenCount != 1 || len(batches) != 1 || batches[0].State != agentBatchFrozen || batches[0].Reason != "auth_revoked" {
		t.Fatalf("revoked flush summary=%+v batches=%+v", summary, batches)
	}
	// Queue retry returns it to pending; the next flush uses the newly
	// authenticated credential and the same frozen key.
	id := batches[0].BatchID
	var stdout, stderr bytes.Buffer
	if code := RunMemoryCLIWithEnv([]string{"memory", "queue", "retry", id, "--config", te.config}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("queue retry exit=%d err=%s", code, stderr.String())
	}
	cfg.APIKey = "new-key"
	te.writeConfig(t, cfg)
	allow.Store(true)
	summary = te.flush(t)
	if summary.UploadedCount != 1 || len(te.batches(t)) != 0 {
		t.Fatalf("reauthenticated flush summary=%+v batches=%+v", summary, te.batches(t))
	}
}

func TestMemorySubagentEvidenceAttachesToParentTurn(t *testing.T) {
	te := newAgentTestEnv(t)
	cfg := te.baseConfig("http://127.0.0.1:1")
	cfg.DefaultHost = memorypkg.HostCodex
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-main", "t1", "parent request"))
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "SubagentStart", "session_id": "s-main", "turn_id": "t1",
		"agent_id": "child-1", "agent_type": "explorer",
	})
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "UserPromptSubmit", "session_id": "s-main", "turn_id": "t1",
		"agent_id": "child-1", "prompt": "inspect queue constraints",
	})
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "PreToolUse", "session_id": "s-main", "turn_id": "t1",
		"agent_id": "child-1", "tool_use_id": "c1", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "go test ./internal/cli/..."},
	})
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "PostToolUse", "session_id": "s-main", "turn_id": "t1",
		"agent_id": "child-1", "tool_use_id": "c1", "tool_name": "Bash",
		"tool_response": map[string]any{"exit_code": 0, "stdout": "PASS"},
	})
	te.hook(t, memorypkg.HostCodex, map[string]any{
		"hook_event_name": "SubagentStop", "session_id": "s-main", "turn_id": "t1",
		"agent_id": "child-1", "agent_type": "explorer", "last_assistant_message": "child found 5 turns",
	})
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-main", "t1", "parent done"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-main"})
	batches := te.batches(t)
	if len(batches) != 1 {
		t.Fatalf("subagent turn was dropped or duplicated: batches=%+v", batches)
	}
	var req memorypkg.CaptureRequest
	if err := json.Unmarshal(batches[0].Request, &req); err != nil {
		t.Fatal(err)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Execution) != 1 {
		t.Fatalf("subagent request = %+v", req)
	}
	item := req.Messages[0].Execution[0]
	if item.Type != "subagent" || item.Task != "inspect queue constraints" ||
		!strings.Contains(item.Summary, "child found") || !strings.Contains(item.Output, "Bash") {
		t.Fatalf("subagent evidence item = %+v", item)
	}
}

func TestMemorySearchGetCLIAndNoAddCommand(t *testing.T) {
	te := newAgentTestEnv(t)
	var searchBody map[string]any
	var getPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/retrieve") && r.URL.Query().Get("view") == "":
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &searchBody)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": []map[string]any{{
				"message_id": 7, "message_type": "raw", "origin": "hook", "content": "hello world",
				"valid_at": "2026-12-24 10:00:00", "status": true,
			}}})
		case strings.Contains(r.URL.Path, "/content"):
			getPath = r.URL.String()
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": map[string]any{
				"message_id": 7, "message_type": "raw", "origin": "hook", "content": "complete raw body",
				"valid_at": "2026-12-24 10:00:00", "status": true,
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := te.baseConfig(server.URL)
	cfg.APIKey = "test-key"
	cfg.DefaultHost = memorypkg.HostCodex
	te.writeConfig(t, cfg)

	var stdout, stderr bytes.Buffer
	code := RunMemoryCLIWithEnv([]string{"memory", "search-facts", "hello", "--output", "json"}, &stdout, &stderr, te.env)
	if code != 0 || !strings.Contains(stdout.String(), `"results"`) || !strings.Contains(stdout.String(), `"origin":"hook"`) {
		t.Fatalf("search exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	factTypes, _ := searchBody["types"].([]any)
	if len(factTypes) != 2 || factTypes[0] != "memory_facts" || factTypes[1] != "observation" {
		t.Fatalf("search-facts body = %+v", searchBody)
	}
	if _, hasScope := searchBody["scope"]; hasScope {
		t.Fatalf("search-facts body retained scope: %+v", searchBody)
	}
	if searchBody["query"] != "hello" {
		t.Fatalf("search body = %+v", searchBody)
	}
	stdout.Reset()
	stderr.Reset()
	code = RunMemoryCLIWithEnv([]string{"memory", "search-messages", "--output", "plain"}, &stdout, &stderr, te.env)
	rawTypes, _ := searchBody["types"].([]any)
	if code != 0 || len(rawTypes) != 1 || rawTypes[0] != "raw" || !strings.Contains(stdout.String(), "hello world") {
		t.Fatalf("raw search exit=%d body=%+v out=%s err=%s", code, searchBody, stdout.String(), stderr.String())
	}
	if _, hasScope := searchBody["scope"]; hasScope {
		t.Fatalf("raw search body retained scope: %+v", searchBody)
	}
	// Model arguments cannot choose or switch the target memory.
	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-facts", "--memory-id", "mem-2", "hello"}, &stdout, &stderr, te.env); code != 2 || !strings.Contains(stderr.String(), "unknown search flag") {
		t.Fatalf("--memory-id was accepted: exit=%d err=%s", code, stderr.String())
	}
	if code := RunMemoryCLIWithEnv([]string{"memory", "read-record", "7", "--host", "dsh"}, &stdout, &stderr, te.env); code != 2 || !strings.Contains(stderr.String(), "unknown read-record flag") {
		t.Fatalf("--host was accepted: exit=%d err=%s", code, stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	code = RunMemoryCLIWithEnv([]string{"memory", "read-record", "7", "--output", "plain"}, &stdout, &stderr, te.env)
	if code != 0 || !strings.Contains(stdout.String(), "complete raw body") || strings.Contains(getPath, "view=") || !strings.HasSuffix(getPath, "/content") {
		t.Fatalf("get exit=%d path=%s out=%s err=%s", code, getPath, stdout.String(), stderr.String())
	}
	// memory add is not a command.
	stdout.Reset()
	stderr.Reset()
	code = RunMemoryCLIWithEnv([]string{"memory", "add", "--content", "x"}, &stdout, &stderr, te.env)
	if code != 2 || !strings.Contains(stderr.String(), "unknown memory subcommand") {
		t.Fatalf("memory add exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	// Disabled target blocks recall locally.
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeDisabled}
	te.writeConfig(t, cfg)
	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-facts", "x"}, &stdout, &stderr, te.env); code != 2 || !strings.Contains(stderr.String(), "disabled") {
		t.Fatalf("disabled recall exit=%d err=%s", code, stderr.String())
	}
}

func TestMemoryCLIReadUsesSharedSelectionAndReadOnlyAllowsRead(t *testing.T) {
	te := newAgentTestEnv(t)
	var mu sync.Mutex
	var paths []string
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body := map[string]any{}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &body)
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, body)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": []map[string]any{}})
	}))
	defer server.Close()
	cfgValue := memorypkg.DefaultFileConfig()
	cfg := &cfgValue
	cfg.ServerURL = server.URL
	cfg.APIKey = "test-key"
	cfg.Identity = "user-1"
	cfg.DefaultHost = ""
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, UserID: "user-1"}
	cfg.Hosts[memorypkg.HostDSH] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadOnly, UserID: "user-1"}
	te.writeConfig(t, cfg)

	var stdout, stderr bytes.Buffer
	// Multiple readable hosts pointing at the same memory work without default_host.
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-messages", "q", "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("same-memory recall exit=%d err=%s", code, stderr.String())
	}
	// Different memories without an explicit selection fail closed instead of guessing.
	cfg.Hosts[memorypkg.HostDSH] = memorypkg.HostTarget{MemoryID: "mem-2", Mode: memorypkg.ModeReadOnly, UserID: "user-1"}
	te.writeConfig(t, cfg)
	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-messages", "q", "--output", "json"}, &stdout, &stderr, te.env); code != 2 || !strings.Contains(stderr.String(), "multiple host targets are configured") {
		t.Fatalf("conflicting recall exit=%d err=%s", code, stderr.String())
	}
	// An explicit default_host selects that host's shared target even when
	// another readable host points at a different memory.
	cfg.DefaultHost = memorypkg.HostCodex
	te.writeConfig(t, cfg)
	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-messages", "q", "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("default-host recall exit=%d err=%s", code, stderr.String())
	}
	mu.Lock()
	if len(paths) != 2 || !strings.Contains(paths[0], "/memories/mem-1/retrieve") || !strings.Contains(paths[1], "/memories/mem-1/retrieve") {
		t.Fatalf("shared selection paths = %v", paths)
	}
	mu.Unlock()

	// --filter-host filters source records only; it never changes the target.
	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-facts", "q", "--filter-host", "dsh", "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("filter-host recall exit=%d err=%s", code, stderr.String())
	}
	mu.Lock()
	lastBody := bodies[len(bodies)-1]
	lastPath := paths[len(paths)-1]
	mu.Unlock()
	lastTypes, _ := lastBody["types"].([]any)
	if !strings.Contains(lastPath, "/memories/mem-1/retrieve") || lastBody["host"] != "dsh" ||
		len(lastTypes) != 2 || lastTypes[0] != "memory_facts" || lastTypes[1] != "observation" {
		t.Fatalf("filter-host path=%s body=%+v", lastPath, lastBody)
	}

	// Hook queue state no longer pins reads: target switch takes effect
	// immediately on the next command.
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, UserID: "user-1"}
	te.writeConfig(t, cfg)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-react", "t1", "current react"))
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-2", Mode: memorypkg.ModeReadCapture, UserID: "user-1"}
	te.writeConfig(t, cfg)
	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-messages", "q", "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("switch recall exit=%d err=%s", code, stderr.String())
	}
	mu.Lock()
	if !strings.Contains(paths[len(paths)-1], "/memories/mem-2/retrieve") {
		t.Fatalf("target switch did not apply immediately: paths=%v", paths)
	}
	mu.Unlock()

	// Read Only keeps recall working but disables capture.
	beforeReadOnly := len(te.batches(t))
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-2", Mode: memorypkg.ModeReadOnly, UserID: "user-1"}
	te.writeConfig(t, cfg)
	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-messages", "q", "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("read_only recall exit=%d err=%s", code, stderr.String())
	}
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-ro2", "t1", "read only"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-ro2", "t1", "answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-ro2"})
	if len(te.batches(t)) != beforeReadOnly {
		t.Fatal("read_only mode captured a batch")
	}
	// Disabled blocks both recall and capture.
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-2", Mode: memorypkg.ModeDisabled, UserID: "user-1"}
	te.writeConfig(t, cfg)
	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-messages", "q"}, &stdout, &stderr, te.env); code != 2 || !strings.Contains(stderr.String(), "disabled") {
		t.Fatalf("disabled recall exit=%d err=%s", code, stderr.String())
	}
}

func TestMemorySetupInstallsAndUninstallsCodexAndWorkBuddyHooks(t *testing.T) {
	for _, host := range []string{memorypkg.HostCodex, memorypkg.HostWorkBuddy} {
		t.Run(host, func(t *testing.T) {
			te := newAgentTestEnv(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer test-key" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				switch r.URL.Path {
				case "/api/v1/users/me":
					_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": "user-1", "email": "u@example.com"}})
				case "/api/v1/memories/mem-1/config":
					_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": "mem-1", "name": "Memory", "operator_permission": 15}})
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			env := te.env
			env.LookupEnv = func(key string) (string, bool) {
				switch key {
				case "RAGFLOW_AGENT_MEMORY_STATE_DIR":
					return te.stateDir, true
				case "RAGFLOW_API_KEY":
					return "test-key", true
				case "CODEX_HOME":
					return filepath.Join(te.home, ".codex"), true
				case "WORKBUDDY_HOME":
					return filepath.Join(te.home, ".workbuddy"), true
				}
				return "", false
			}
			var hostConfig string
			if host == memorypkg.HostCodex {
				hostConfig = filepath.Join(te.home, ".codex", "hooks.json")
			} else {
				hostConfig = filepath.Join(te.home, ".workbuddy", "settings.json")
			}
			if err := os.MkdirAll(filepath.Dir(hostConfig), 0o700); err != nil {
				t.Fatal(err)
			}
			// Pre-existing unrelated hook and setting must be preserved.
			initial := map[string]any{
				"theme": "dark",
				"hooks": map[string]any{"Stop": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "echo unrelated"}}}}},
			}
			initialBytes, _ := json.MarshalIndent(initial, "", "  ")
			if err := os.WriteFile(hostConfig, initialBytes, 0o600); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			args := []string{"memory", "setup", "--agent-host", host, "--memory-id", "mem-1", "--server", server.URL,
				"--mode", "read_capture", "--no-scheduler", "--config", te.config, "--output", "json"}
			if code := RunMemoryCLIWithEnv(args, &stdout, &stderr, env); code != 0 {
				t.Fatalf("setup exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			cfg, err := memorypkg.LoadFileConfig(te.config, false)
			if err != nil {
				t.Fatal(err)
			}
			target := cfg.Hosts[host]
			if target.MemoryID != "mem-1" || target.Mode != memorypkg.ModeReadCapture || cfg.Identity != "user-1" {
				t.Fatalf("config target = %+v identity=%q", target, cfg.Identity)
			}
			data, _ := os.ReadFile(hostConfig)
			var merged map[string]any
			if err := json.Unmarshal(data, &merged); err != nil {
				t.Fatal(err)
			}
			if merged["theme"] != "dark" {
				t.Fatalf("unrelated setting lost: %+v", merged)
			}
			if !strings.Contains(string(data), "memory hook --host "+host) || !strings.Contains(string(data), "echo unrelated") {
				t.Fatalf("hooks file = %s", data)
			}
			if strings.Contains(string(data), "test-key") {
				t.Fatal("API key leaked into host hooks config")
			}
			// Repeat setup is idempotent (managed hook not duplicated).
			stdout.Reset()
			stderr.Reset()
			if code := RunMemoryCLIWithEnv(args, &stdout, &stderr, env); code != 0 {
				t.Fatalf("second setup exit=%d stderr=%s", code, stderr.String())
			}
			data2, _ := os.ReadFile(hostConfig)
			if strings.Count(string(data2), "memory hook --host "+host) != strings.Count(string(data), "memory hook --host "+host) {
				t.Fatalf("repeat setup duplicated hooks:\n%s", data2)
			}
			// Explicit --mode disabled must configure disabled, not silently
			// re-enable capture with the read_capture default.
			stdout.Reset()
			stderr.Reset()
			disableArgs := []string{"memory", "setup", "--agent-host", host, "--memory-id", "mem-1", "--mode", "disabled",
				"--no-scheduler", "--config", te.config, "--output", "json"}
			if code := RunMemoryCLIWithEnv(disableArgs, &stdout, &stderr, env); code != 0 {
				t.Fatalf("disable setup exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
			}
			disabledCfg, err := memorypkg.LoadFileConfig(te.config, false)
			if err != nil {
				t.Fatal(err)
			}
			if got := disabledCfg.Hosts[host]; got.Mode != memorypkg.ModeDisabled || got.MemoryID != "mem-1" {
				t.Fatalf("disabled setup target = %+v", got)
			}
			// Uninstall removes only managed entries and preserves queue/config.
			stdout.Reset()
			stderr.Reset()
			if code := RunMemoryCLIWithEnv([]string{"memory", "setup", "--agent-host", host, "--uninstall", "--config", te.config}, &stdout, &stderr, env); code != 0 {
				t.Fatalf("uninstall exit=%d stderr=%s", code, stderr.String())
			}
			data3, _ := os.ReadFile(hostConfig)
			if strings.Contains(string(data3), "memory hook --host "+host) || !strings.Contains(string(data3), "echo unrelated") {
				t.Fatalf("uninstall hooks file = %s", data3)
			}
		})
	}
}

func TestMemorySetupDSHPluginAndSchedulerUnits(t *testing.T) {
	te := newAgentTestEnv(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/users/me" {
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": "user-1"}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"id": "mem-dsh", "name": "DSH Memory", "operator_permission": 15}})
	}))
	defer server.Close()
	pluginSource, err := filepath.Abs(filepath.Join("..", "..", "plugins", "dsh-ragflow-memory"))
	if err != nil {
		t.Fatal(err)
	}
	pluginDir := filepath.Join(te.configDir, "staged-dsh")
	var commands []string
	env := te.env
	env.LookupEnv = func(key string) (string, bool) {
		switch key {
		case "RAGFLOW_AGENT_MEMORY_STATE_DIR":
			return te.stateDir, true
		case "RAGFLOW_API_KEY":
			return "test-key", true
		}
		return "", false
	}
	env.RunCommand = func(name string, args ...string) error {
		commands = append(commands, strings.Join(append([]string{name}, args...), " "))
		return nil
	}
	var stdout, stderr bytes.Buffer
	code := RunMemoryCLIWithEnv([]string{"memory", "setup", "--agent-host", "dsh", "--memory-id", "mem-dsh", "--server", server.URL,
		"--mode", "read_capture", "--dsh-plugin-source", pluginSource, "--dsh-plugin-dir", pluginDir,
		"--config", te.config, "--output", "json"}, &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("dsh setup exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	var setupResult memorySetupResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &setupResult); err != nil {
		t.Fatalf("decode dsh setup result %q: %v", stdout.String(), err)
	}
	if setupResult.HostConfigured || setupResult.HostConfigPath != "" || setupResult.DSHPatchFile == "" || setupResult.DSHPluginDir == "" {
		t.Fatalf("dsh setup over-reported host configuration: %+v", setupResult)
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "ragflow-memory", "index.js")); err != nil {
		t.Fatalf("staged plugin missing: %v", err)
	}
	patch, err := os.ReadFile(filepath.Join(pluginDir, "ragflow-memory.patch.yml"))
	if err != nil || !strings.Contains(string(patch), "- insert:") || !strings.Contains(string(patch), "id: ragflow-memory") ||
		strings.Contains(string(patch), "\n- id: ragflow-memory") {
		t.Fatalf("dsh patch = %s, err %v", patch, err)
	}
	// Repeated setup is idempotent: the staged patch keeps one insert entry.
	stdout.Reset()
	stderr.Reset()
	code = RunMemoryCLIWithEnv([]string{"memory", "setup", "--agent-host", "dsh", "--memory-id", "mem-dsh", "--server", server.URL,
		"--mode", "read_capture", "--dsh-plugin-source", pluginSource, "--dsh-plugin-dir", pluginDir,
		"--config", te.config, "--output", "json"}, &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("repeat dsh setup exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	patchAgain, err := os.ReadFile(filepath.Join(pluginDir, "ragflow-memory.patch.yml"))
	if err != nil || string(patchAgain) != string(patch) || strings.Count(string(patchAgain), "id: ragflow-memory") != 1 {
		t.Fatalf("repeat dsh patch = %s, err %v", patchAgain, err)
	}
	if len(commands) == 0 {
		t.Fatal("scheduler install commands were not invoked")
	}
	schedStatus := memoryCLISchedulerStatus(env)
	if !schedStatus.Installed || !schedStatus.Enabled {
		t.Fatalf("scheduler status = %+v", schedStatus)
	}
	unitDirPath := filepath.Join(te.configDir, "systemd", "user")
	service, err := os.ReadFile(filepath.Join(unitDirPath, memoryServiceUnit))
	if err != nil || !strings.Contains(string(service), "memory flush --config") {
		t.Fatalf("service unit = %s, err %v", service, err)
	}
	timer, err := os.ReadFile(filepath.Join(unitDirPath, memoryTimerUnit))
	if err != nil || !strings.Contains(string(timer), "OnCalendar=*:0/1") {
		t.Fatalf("timer unit = %s, err %v", timer, err)
	}
	// DSH uninstall removes staged plugin and patch but preserves config/queue.
	stdout.Reset()
	stderr.Reset()
	code = RunMemoryCLIWithEnv([]string{"memory", "setup", "--agent-host", "dsh", "--uninstall", "--dsh-plugin-dir", pluginDir, "--config", te.config}, &stdout, &stderr, env)
	if code != 0 {
		t.Fatalf("dsh uninstall exit=%d stderr=%s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(pluginDir, "ragflow-memory", "index.js")); !os.IsNotExist(err) {
		t.Fatalf("staged plugin remained after uninstall: %v", err)
	}
	if _, err := os.Stat(te.config); err != nil {
		t.Fatalf("config removed by uninstall: %v", err)
	}
}

func TestMemoryCLILocalDiscoverySetupReadFlushRestartAndOffline(t *testing.T) {
	te := newAgentTestEnv(t)
	var mu sync.Mutex
	var seen []string
	controlHeader := memorypkg.DesktopControlHeader
	makeServer := func(expectedInstance string, uploads *int) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen = append(seen, r.Method+" "+r.URL.Path+" auth="+r.Header.Get("Authorization")+" control="+r.Header.Get(controlHeader))
			mu.Unlock()
			if r.Header.Get("Authorization") != "" || r.Header.Get(controlHeader) != "local-control-"+expectedInstance {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			switch {
			case strings.HasSuffix(r.URL.Path, "/retrieve"):
				raw, _ := io.ReadAll(r.Body)
				var body map[string]any
				_ = json.Unmarshal(raw, &body)
				kind := "facts"
				if types, ok := body["types"].([]any); ok && len(types) == 1 && types[0] == "raw" {
					kind = "raw"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": []map[string]any{{
					"message_id": 7, "message_type": "raw", "content": "local " + expectedInstance + " " + kind, "valid_at": "2026-12-25 09:00:00", "status": true,
				}}})
			case strings.Contains(r.URL.Path, "/content"):
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": map[string]any{
					"message_id": 7, "message_type": "raw", "content": "local record " + expectedInstance, "valid_at": "2026-12-25 09:00:00", "status": true,
				}})
			case strings.HasSuffix(r.URL.Path, "/raw"):
				mu.Lock()
				*uploads++
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": map[string]any{
					"id": "10031", "type": "raw", "origin": "hook", "status": "saved", "deduplicated": false,
				}})
			case r.URL.Path == "/api/v1/users/me":
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": map[string]any{"id": "local-owner"}})
			case strings.HasSuffix(r.URL.Path, "/config"):
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": map[string]any{"id": "mem-1", "name": "Local Memory", "operator_permission": 15}})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
	}
	uploads1 := 0
	srv1 := makeServer("inst-1", &uploads1)
	defer srv1.Close()
	instancePath := memorypkg.InstancePathInDir(te.configDir)
	writeInstance := func(instanceID, endpoint string) {
		t.Helper()
		if err := memorypkg.SaveDesktopInstance(instancePath, &memorypkg.DesktopInstance{
			Version: memorypkg.DesktopInstanceVersion, InstanceID: instanceID, PID: os.Getpid(),
			Endpoint: endpoint, ControlToken: "local-control-" + instanceID, StartedAt: "2026-12-25T09:00:00Z",
		}); err != nil {
			t.Fatal(err)
		}
	}
	writeInstance("inst-1", srv1.URL)
	cfg := memorypkg.DefaultFileConfig()
	cfg.Hosts[memorypkg.HostCodex] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, AgentID: "codex", UserID: "local-owner"}
	te.writeConfig(t, &cfg)

	var stdout, stderr bytes.Buffer
	// Setup discovers the local desktop instance without --server or API key,
	// verifies identity/target with the desktop control credential and persists
	// the stable instance id for Hook batches.
	code := RunMemoryCLIWithEnv([]string{"memory", "setup", "--agent-host", "codex", "--memory-id", "mem-1", "--mode", "read_capture",
		"--no-hooks", "--no-scheduler", "--config", te.config, "--output", "json"}, &stdout, &stderr, te.env)
	if code != 0 {
		t.Fatalf("local setup exit=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	loaded, err := memorypkg.LoadFileConfig(te.config, false)
	if err != nil || loaded.LocalInstanceID != "inst-1" || loaded.Identity != "local-owner" || loaded.Hosts["codex"].MemoryID != "mem-1" {
		t.Fatalf("local setup config = %+v err=%v", loaded, err)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"memory", "search-facts", "hello", "--output", "json"}, "local inst-1 facts"},
		{[]string{"memory", "search-messages", "--output", "json"}, "local inst-1 raw"},
		{[]string{"memory", "read-record", "7", "--output", "json"}, "local record inst-1"},
	} {
		stdout.Reset()
		stderr.Reset()
		if code := RunMemoryCLIWithEnv(tc.args, &stdout, &stderr, te.env); code != 0 || !strings.Contains(stdout.String(), tc.want) {
			t.Fatalf("%v exit=%d out=%s err=%s", tc.args, code, stdout.String(), stderr.String())
		}
	}
	// Old commands and selector arguments are gone/refused.
	for _, args := range [][]string{
		{"memory", "search", "x", "--config", te.config},
		{"memory", "get", "7", "--config", te.config},
		{"memory", "search-facts", "--memory-id", "other", "x"},
		{"memory", "read-record", "7", "--host", "dsh"},
	} {
		if code := RunMemoryCLIWithEnv(args, &stdout, &stderr, te.env); code != 2 {
			t.Fatalf("%v accepted: %d", args, code)
		}
	}
	// Hook is local-only; flush discovers the local endpoint without API key.
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-local", "t1", "offline hook turn"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-local", "t1", "local answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-local"})
	if code := RunMemoryCLIWithEnv([]string{"memory", "flush", "--config", te.config, "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("local flush exit=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	if uploads1 != 1 || len(te.batches(t)) != 0 {
		t.Fatalf("local flush uploads=%d batches=%+v", uploads1, te.batches(t))
	}
	// Restart: same stable instance id, new temporary port; next batch
	// rediscovers the new address instead of reusing the old port.
	uploads2 := 0
	srv2 := makeServer("inst-1", &uploads2)
	defer srv2.Close()
	writeInstance("inst-1", srv2.URL)
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-restart", "t1", "after restart"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-restart", "t1", "restart answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-restart"})
	if code := RunMemoryCLIWithEnv([]string{"memory", "flush", "--config", te.config, "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("restart flush exit=%d stderr=%s", code, stderr.String())
	}
	if uploads2 != 1 || len(te.batches(t)) != 0 {
		t.Fatalf("restart flush uploads=%d batches=%+v", uploads2, te.batches(t))
	}
	// Different desktop instance id must not receive this queue's batch.
	batch := memorypkg.DefaultFileConfig()
	_ = batch
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "s-other-instance", "t1", "keep for original instance"))
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "s-other-instance", "t1", "answer"))
	te.hook(t, memorypkg.HostCodex, map[string]any{"hook_event_name": "SessionEnd", "session_id": "s-other-instance"})
	uploadsOther := 0
	srvOther := makeServer("inst-2", &uploadsOther)
	defer srvOther.Close()
	writeInstance("inst-2", srvOther.URL)
	if code := RunMemoryCLIWithEnv([]string{"memory", "flush", "--config", te.config, "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("mismatch flush exit=%d err=%s", code, stderr.String())
	}
	if uploadsOther != 0 || len(te.batches(t)) != 1 {
		t.Fatalf("mismatch flush uploads=%d batches=%+v", uploadsOther, te.batches(t))
	}
	// Desktop closed: pending remains retryable, not frozen or discarded.
	te.advance(2 * time.Minute)
	if err := os.Remove(instancePath); err != nil {
		t.Fatal(err)
	}
	if code := RunMemoryCLIWithEnv([]string{"memory", "flush", "--config", te.config, "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("offline flush exit=%d err=%s", code, stderr.String())
	}
	batches := te.batches(t)
	if len(batches) != 1 || batches[0].State != agentBatchRetry || batches[0].Reason != "desktop_unavailable" {
		t.Fatalf("offline batch = %+v", batches)
	}
	// CLI reads report DESKTOP_UNAVAILABLE when nothing is discoverable.
	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-facts", "x"}, &stdout, &stderr, te.env); code != 1 || !strings.Contains(stderr.String(), "DESKTOP_UNAVAILABLE") {
		t.Fatalf("offline read exit=%d err=%s", code, stderr.String())
	}
}

func readAgentSampleMap(t *testing.T, name string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "plugins", "samples", name))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func agentTurnRaw(t *testing.T, te *agentTestEnv, host, session, turnID string) []memorypkg.ExecutionItem {
	t.Helper()
	st := te.state(t)
	key := agentSessionKey(host, "mem-1", session)
	sess := st.Sessions[key]
	if sess == nil {
		t.Fatalf("session %s missing", key)
	}
	if turn := sess.ActiveTurns[turnID]; turn != nil {
		return turn.RawExecution
	}
	for _, ready := range sess.ReadyTurns {
		if ready.TurnID == turnID {
			return ready.Turn.Execution
		}
	}
	t.Fatalf("turn %s missing in %+v", turnID, sess)
	return nil
}

func TestMemoryHookToolPairingAcrossHostsAndOrdering(t *testing.T) {
	te := newAgentTestEnv(t)
	cfg := te.baseConfig("http://127.0.0.1:1")
	cfg.Hosts[memorypkg.HostWorkBuddy] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, UserID: "user-1", AgentID: "workbuddy"}
	te.writeConfig(t, cfg)

	// Codex offline patch sample: pre/post pair yields two path-attributed edits.
	prePatch := readAgentSampleMap(t, "codex/pre_tool_patch.json")
	postPatch := readAgentSampleMap(t, "codex/post_tool_patch.json")
	te.hook(t, memorypkg.HostCodex, promptEvent(memorypkg.HostCodex, "codex-session-patch", "turn-patch", "apply the patch"))
	te.hook(t, memorypkg.HostCodex, prePatch)
	te.hook(t, memorypkg.HostCodex, postPatch)
	te.hook(t, memorypkg.HostCodex, stopEvent(memorypkg.HostCodex, "codex-session-patch", "turn-patch", "patched"))
	patchRaw := agentTurnRaw(t, te, memorypkg.HostCodex, "codex-session-patch", "turn-patch")
	if len(patchRaw) != 2 {
		t.Fatalf("codex patch raw = %+v", patchRaw)
	}
	first, second := patchRaw[0], patchRaw[1]
	if first.Path != "src/a.go" || first.Type != "edit" || first.Diff == "" || len(first.Symbols) == 0 {
		t.Fatalf("codex patch edit item = %+v", first)
	}
	if second.Path != "src/b.go" || second.Type != "create" || second.Added == nil || *second.Added != 2 {
		t.Fatalf("codex patch create item = %+v", second)
	}

	// WorkBuddy nested return + credential redaction + unknown tool low priority.
	te.hook(t, memorypkg.HostWorkBuddy, promptEvent(memorypkg.HostWorkBuddy, "workbuddy-session-1", "generation-7", "run nested"))
	te.hook(t, memorypkg.HostWorkBuddy, readAgentSampleMap(t, "workbuddy/post_tool_nested.json"))
	te.hook(t, memorypkg.HostWorkBuddy, stopEvent(memorypkg.HostWorkBuddy, "workbuddy-session-1", "generation-7", "nested done"))
	wbRaw := agentTurnRaw(t, te, memorypkg.HostWorkBuddy, "workbuddy-session-1", "generation-7")
	if len(wbRaw) != 1 || wbRaw[0].Type != "tool" || wbRaw[0].Tool != "custom_tool" || wbRaw[0].Output != "nested done" {
		t.Fatalf("workbuddy nested raw = %+v", wbRaw)
	}
	if strings.Contains(wbRaw[0].Input, "abcdefghijklmnopqrstuvwxyz") {
		t.Fatalf("workbuddy secret leaked: %+v", wbRaw[0])
	}

	// DSH: out-of-order result/pre, duplicate transport delivery, parallel
	// distinct ids, duplicate id queues, missing result, and own recall body.
	session := "dsh-pairing"
	turn := "1"
	te.hook(t, memorypkg.HostDSH, promptEvent(memorypkg.HostDSH, session, turn, "verify pairing"))
	latePost := map[string]any{"hook_event_name": "PostToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "late", "tool_response": map[string]any{"result": map[string]any{"stderr": "--- FAIL: TestLate", "exit_code": 1}}}
	te.hook(t, memorypkg.HostDSH, latePost)
	te.hook(t, memorypkg.HostDSH, latePost) // transport duplicate
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "late", "tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./..."}})
	// Parallel, out of order.
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "p1", "tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./one/..."}})
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "p2", "tool_name": "Read", "tool_input": map[string]any{"file_path": "two.go"}})
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PostToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "p2", "tool_response": map[string]any{"stdout": "two content"}})
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PostToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "p1", "tool_response": map[string]any{"exit_code": 1, "stderr": "--- FAIL: TestOne"}})
	// Same id retried twice with different commands and results (FIFO).
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "dup", "tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./first/..."}})
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "dup", "tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./second/..."}})
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PostToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "dup", "tool_response": map[string]any{"stdout": "first result"}})
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PostToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "dup", "tool_response": map[string]any{"stdout": "second result"}})
	// Missing result (pre only).
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "missing", "tool_name": "Bash", "tool_input": map[string]any{"command": "go test ./missing/..."}})
	// Own RAGFlow recall call: Raw keeps behavior/status, no response body.
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PreToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "own", "tool_name": "mcp__ragflow__memory_search_facts", "tool_input": map[string]any{"query": "decision"}})
	te.hook(t, memorypkg.HostDSH, map[string]any{"hook_event_name": "PostToolUse", "session_id": session, "turn_id": turn, "tool_use_id": "own", "tool_response": map[string]any{"content": []any{map[string]any{"type": "text", "text": "SECRET RECALL BODY"}}}})
	te.hook(t, memorypkg.HostDSH, stopEvent(memorypkg.HostDSH, session, turn, "verified pairing"))
	dshRaw := agentTurnRaw(t, te, memorypkg.HostDSH, session, turn)
	if len(dshRaw) != 7 {
		t.Fatalf("dsh raw count=%d: %+v", len(dshRaw), dshRaw)
	}
	var late, one, two, dupFirst, dupSecond, missing, own memorypkg.ExecutionItem
	for _, item := range dshRaw {
		switch {
		case item.Command == "go test ./..." && item.Status == "failed":
			late = item
		case item.Command == "go test ./one/...":
			one = item
		case item.Path == "two.go":
			two = item
		case item.Command == "go test ./first/...":
			dupFirst = item
		case item.Command == "go test ./second/...":
			dupSecond = item
		case item.Command == "go test ./missing/...":
			missing = item
		case item.Tool == "mcp__ragflow__memory_search_facts":
			own = item
		}
	}
	if late.Type != "test" || late.Status != "failed" || len(late.FailedTests) != 1 {
		t.Fatalf("late paired failure = %+v", late)
	}
	if one.Status != "failed" || len(one.FailedTests) != 1 || !strings.Contains(two.Output, "two content") {
		t.Fatalf("parallel pairing = one:%+v two:%+v", one, two)
	}
	if dupFirst.Status != "completed" || dupSecond.Status != "completed" || !strings.Contains(dupFirst.Output, "first result") || !strings.Contains(dupSecond.Output, "second result") {
		t.Fatalf("duplicate id pairing = first:%+v second:%+v", dupFirst, dupSecond)
	}
	if missing.Status != "unknown" || !strings.Contains(missing.Error, "tool result missing") {
		t.Fatalf("missing result assumed success: %+v", missing)
	}
	if own.Output != "" || own.Summary != "" || own.Error != "" || memorypkg.IncludeExecutionInFacts(own) {
		t.Fatalf("own recall item = %+v", own)
	}
}

func TestMemoryCLISearchPreviewSourcesAndErrors(t *testing.T) {
	te := newAgentTestEnv(t)
	var retrieveBody map[string]any
	var contentPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/retrieve"):
			raw, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(raw, &retrieveBody)
			if retrieveBody["query"] == "disabled" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 409, "message": "Facts pipeline is disabled; query raw records explicitly.",
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": []map[string]any{
				{
					"message_id": 1, "message_type": "memory_facts", "content": strings.Repeat("fact ", 8),
					"valid_at": "2026-12-24 10:00:00", "status": true,
					"sources": []map[string]any{{"raw_message_id": "9"}},
				},
				{
					"message_id": 2, "message_type": "observation", "content": "obs body",
					"valid_at": "2026-12-24 10:01:00", "status": true,
					"sources": []map[string]any{{"fact_id": "1", "raw_id": "9"}},
				},
			}})
		case strings.HasSuffix(r.URL.Path, "/content"):
			contentPath = r.URL.String()
			if strings.Contains(r.URL.Path, ":99/") {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": map[string]any{
					"message_id": 99, "message_type": "raw", "content": "hidden", "status": false,
				}})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "success", "data": map[string]any{
				"message_id": 7, "message_type": "raw", "origin": "hook", "content": "complete raw body",
				"valid_at": "2026-12-24 10:00:00", "status": true,
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	cfg := te.baseConfig(server.URL)
	cfg.APIKey = "test-key"
	cfg.DefaultHost = memorypkg.HostCodex
	te.writeConfig(t, cfg)

	var stdout, stderr bytes.Buffer
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-facts", "fact", "--preview-chars", "12", "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("search-facts exit=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	var searchResp memorypkg.SearchResponse
	if err := json.Unmarshal(stdout.Bytes(), &searchResp); err != nil {
		t.Fatalf("decode search output %q: %v", stdout.String(), err)
	}
	if len(searchResp.Results) != 2 {
		t.Fatalf("results = %+v", searchResp.Results)
	}
	fact := searchResp.Results[0]
	if fact.Type != memorypkg.RecordTypeFact || !fact.Truncated || len([]rune(fact.Content)) > 13 ||
		len(fact.SourceIDs) != 1 || fact.SourceIDs[0] != "9" {
		t.Fatalf("fact preview/source = %+v", fact)
	}
	obs := searchResp.Results[1]
	if obs.Type != memorypkg.RecordTypeObservation || len(obs.Sources) != 1 ||
		obs.Sources[0].FactID != "1" || obs.Sources[0].RawID != "9" {
		t.Fatalf("observation sources = %+v", obs)
	}
	types, _ := retrieveBody["types"].([]any)
	if len(types) != 2 || types[0] != "memory_facts" || types[1] != "observation" || retrieveBody["preview_chars"] != nil || retrieveBody["scope"] != nil {
		t.Fatalf("search request body = %+v", retrieveBody)
	}

	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "search-facts", "disabled", "--output", "json"}, &stdout, &stderr, te.env); code != 1 {
		t.Fatalf("disabled search exit=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"code":"PIPELINE_DISABLED"`) {
		t.Fatalf("disabled search error contract = %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "read-record", "7", "--output", "json"}, &stdout, &stderr, te.env); code != 0 {
		t.Fatalf("read-record exit=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	var record memorypkg.Record
	if err := json.Unmarshal(stdout.Bytes(), &record); err != nil {
		t.Fatalf("decode record output %q: %v", stdout.String(), err)
	}
	if record.ID != "7" || record.Type != memorypkg.RecordTypeRaw || record.Origin != memorypkg.OriginHook || record.Content != "complete raw body" {
		t.Fatalf("record = %+v", record)
	}
	if contentPath == "" || strings.Contains(contentPath, "view=") || !strings.HasSuffix(contentPath, "/content") {
		t.Fatalf("content path = %q", contentPath)
	}

	stdout.Reset()
	stderr.Reset()
	if code := RunMemoryCLIWithEnv([]string{"memory", "read-record", "99", "--output", "json"}, &stdout, &stderr, te.env); code != 1 {
		t.Fatalf("hidden read exit=%d out=%s err=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"code":"NOT_FOUND"`) {
		t.Fatalf("hidden read error contract = %s", stdout.String())
	}
}

func TestAgentPromptAttachmentEnrichment(t *testing.T) {
	te := newAgentTestEnv(t)
	cfg := te.baseConfig("http://127.0.0.1:1")
	host := memorypkg.HostWorkBuddy
	cfg.Hosts[host] = memorypkg.HostTarget{MemoryID: "mem-1", Mode: memorypkg.ModeReadCapture, UserID: "user-1", AgentID: "workbuddy"}
	te.writeConfig(t, cfg)
	for _, id := range []string{"g1", ""} {
		session := "enrich-" + id
		ev := promptEvent(host, session, id, "analyze")
		ev["attachments"] = []memorypkg.Attachment{{Filename: "a.txt"}}
		te.hook(t, host, ev)
		ev["attachments"] = []memorypkg.Attachment{{Filename: "a.txt"}, {Filename: "b.png"}}
		te.hook(t, host, ev)
		te.hook(t, host, ev)
		key := agentSessionKey(host, "mem-1", session)
		sess := te.state(t).Sessions[key]
		if len(sess.ActiveTurnOrder) != 1 {
			t.Fatalf("turns %+v", sess.ActiveTurnOrder)
		}
		turn := sess.ActiveTurns[sess.ActiveTurnOrder[0]]
		if len(turn.UserInputs) != 1 || len(turn.Attachments) != 2 || turn.Attachments[1].Filename != "b.png" {
			t.Fatalf("inputs %v attachments %v", turn.UserInputs, turn.Attachments)
		}
		if id != "" {
			ev["event_seq"] = 2
			te.hook(t, host, ev)
			turn = te.state(t).Sessions[key].ActiveTurns[id]
			if len(turn.UserInputs) != 2 || len(turn.Attachments) != 2 {
				t.Fatalf("distinct event lost: %+v", turn)
			}
		}
	}
}
