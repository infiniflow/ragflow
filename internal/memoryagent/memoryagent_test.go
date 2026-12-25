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
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureRequestValidation(t *testing.T) {
	valid := &CaptureRequest{
		IdempotencyKey: "batch:abc",
		Host:           HostCodex,
		AgentID:        "codex",
		SessionID:      "session-1",
		Messages: []Turn{
			{
				UserInput: "fix the build", ConversationAt: "2026-12-24T10:00:00+08:00",
				AgentResponse: "fixed",
				Execution: []ExecutionItem{
					{Type: "test", Command: "go test ./...", Status: "completed"},
					{Type: "read", Path: "README.md"},
				},
				Attachments: []Attachment{{Count: 1, Filename: "diagram.png", MimeType: "image/png"}},
			},
		},
	}
	if err := ValidateCaptureRequest(valid); err != nil {
		t.Fatalf("valid capture rejected: %+v", err)
	}
	bad := []CaptureRequest{
		{AgentID: "a", SessionID: "s", Messages: []Turn{{UserInput: "x", ConversationAt: "2026-12-24T10:00:00Z"}}},
		{AgentID: "a", SessionID: "s", Messages: []Turn{{UserInput: "x", AgentResponse: "y", ConversationAt: "bad"}}},
		{AgentID: "a", SessionID: "s", Messages: []Turn{{UserInput: "x", AgentResponse: "y", ConversationAt: "2026-12-24T10:00:00Z", Attachments: []Attachment{{Filename: "data:image/png;base64,AAAA"}}}}},
		{AgentID: "a", SessionID: "s", Messages: []Turn{{UserInput: "x", AgentResponse: "", ConversationAt: "2026-12-24T10:00:00Z", TurnStatus: TurnStatusInterrupted}}},
		{AgentID: "a", SessionID: "s", Messages: []Turn{{UserInput: "x", AgentResponse: "y", ConversationAt: "2026-12-24T10:00:00Z", Execution: []ExecutionItem{{Type: "read"}}}}},
	}
	for i, req := range bad {
		if err := ValidateCaptureRequest(&req); err == nil {
			t.Fatalf("bad request %d accepted", i)
		}
	}
}

func TestSearchRequestStrictDecoding(t *testing.T) {
	req, err := DecodeSearchRequest([]byte(`{"query":"q","scope":"raw","limit":3}`), false)
	if err != nil || req.Scope != ScopeRaw || req.Limit != 3 || req.PreviewChars != DefaultPreviewChars {
		t.Fatalf("decode = %+v, err %v", req, err)
	}
	def, err := DecodeSearchRequest([]byte(`{"query":"q"}`), false)
	if err != nil || def.Scope != "" {
		t.Fatalf("default scope = %+v, err %v", def, err)
	}
	for _, body := range []string{
		`{"unknown":1}`,
		`{"limit":1.5}`,
		`{"limit":0}`,
		`{"scope":"wiki"}`,
		`{"fact_options":{}}`,
		`{"query":"q"} trailing`,
	} {
		if _, err := DecodeSearchRequest([]byte(body), false); err == nil {
			t.Fatalf("body %s accepted", body)
		}
	}
	if _, err := DecodeSearchRequest([]byte(`{"fact_options":{"similarity_threshold":0.5}}`), true); err == nil {
		t.Fatal("fact_options on empty query accepted")
	}
}

func TestRedactionBeforeTruncationAndAttachments(t *testing.T) {
	secret := "Authorization: Bearer abcdefghijklmnopqrstuvwxyz"
	out := RedactText(secret)
	if strings.Contains(out, "abcdefghijklmnopqrstuvwxyz") {
		t.Fatalf("secret leaked: %q", out)
	}
	if got := RedactText("password=secret123"); strings.Contains(got, "secret123") {
		t.Fatalf("password leaked: %q", got)
	}
	if got := RedactText("req.Password = cfg.Password"); got != "req.Password = cfg.Password" {
		t.Fatalf("ordinary code redacted: %q", got)
	}
	if err := ValidateTurn(Turn{
		UserInput: "x", AgentResponse: "y", ConversationAt: "2026-12-24T10:00:00Z",
		Attachments: []Attachment{{Note: "https://example.com/a?X-Amz-Signature=abc"}},
	}, 0); err == nil {
		t.Fatal("signed URL accepted")
	}
}

func TestFactsTranscriptFiltersTemporaryEvidenceAndInterruptedResponse(t *testing.T) {
	turns := []Turn{{
		UserInput: "investigate", AgentResponse: "", ConversationAt: "2026-12-24T10:00:00Z",
		TurnStatus: TurnStatusInterrupted,
		Execution: []ExecutionItem{
			{Type: "read", Path: "a.go"},
			{Type: "search", Query: "foo"},
			{Type: "test", Command: "go test ./...", Status: "failed"},
			{Type: "git", Action: "status"},
			{Type: "git", Action: "commit", Commit: "abc"},
		},
	}}
	raw := RenderTranscript(turns)
	if !strings.Contains(raw, "[read]") || !strings.Contains(raw, "[search]") || !strings.Contains(raw, "Turn Status: interrupted") {
		t.Fatalf("raw transcript lost structured fields:\n%s", raw)
	}
	facts := RenderFactsTranscript(turns)
	if strings.Contains(facts, "a.go") || strings.Contains(facts, "foo") {
		t.Fatalf("temporary evidence entered facts:\n%s", facts)
	}
	if !strings.Contains(facts, "[test]") || !strings.Contains(facts, "[git] commit") {
		t.Fatalf("persistent evidence missing:\n%s", facts)
	}
	if strings.Contains(facts, "Agent Response:") {
		t.Fatalf("interrupted turn fabricated a response:\n%s", facts)
	}
}

func TestPublicProgressStaysInRawOnly(t *testing.T) {
	turns := []Turn{{
		UserInput: "build it", AgentResponse: "done", ConversationAt: "2026-12-24T10:00:00Z",
		Progress: []string{"step 1: written", "step 2: tested"},
	}}
	raw := RenderTranscript(turns)
	if !strings.Contains(raw, "Assistant Progress:") || !strings.Contains(raw, "step 1: written") {
		t.Fatalf("raw lost public progress:\n%s", raw)
	}
	facts := RenderFactsTranscript(turns)
	if strings.Contains(facts, "step 1: written") {
		t.Fatalf("facts transcript kept intermediate progress:\n%s", facts)
	}
}

func TestAdaptersNormalizeOfflineSamples(t *testing.T) {
	// Codex sample ignores transcript_path and reads only structured fields.
	codex := []byte(`{"hook_event_name":"UserPromptSubmit","session_id":"s1","turn_id":"t1","cwd":"/repo","prompt":"hello","transcript_path":"/must/never/be/read.jsonl"}`)
	ev, err := NormalizeHostEvent(HostCodex, codex)
	if err != nil || ev.HookEventName != EventUserPrompt || ev.Prompt != "hello" || ev.SessionID != "s1" {
		t.Fatalf("codex normalize = %+v, err %v", ev, err)
	}

	// WorkBuddy uses generation_id; messageId/traceId must never replace it.
	wb := []byte(`{"hook_event_name":"UserPromptSubmit","session_id":"s1","generation_id":"gen-9","messageId":"msg-1","traceId":"trace-1","prompt":"hi"}`)
	ev, err = NormalizeHostEvent(HostWorkBuddy, wb)
	if err != nil || ev.TurnID != "gen-9" {
		t.Fatalf("workbuddy normalize = %+v, err %v", ev, err)
	}
	wbNoGen := []byte(`{"hook_event_name":"UserPromptSubmit","session_id":"s1","messageId":"msg-1","traceId":"trace-1","prompt":"hi"}`)
	ev, err = NormalizeHostEvent(HostWorkBuddy, wbNoGen)
	if err != nil || ev.TurnID != "" {
		t.Fatalf("workbuddy used forbidden fallback turn id: %+v", ev)
	}

	// DSH plugin-shaped event.
	dsh := []byte(`{"host":"dsh","session_id":"s2","turn_id":"4","hook_event_name":"PostToolUse","tool_name":"bash","tool_use_id":"c1","tool_input":{"command":"go test ./..."},"tool_response":{"exit_code":0}}`)
	ev, err = NormalizeHostEvent(HostDSH, dsh)
	if err != nil || ev.HookEventName != EventPostTool || ev.TurnID != "4" {
		t.Fatalf("dsh normalize = %+v, err %v", ev, err)
	}
	// Raw DSH session event envelope.
	native := []byte(`{"host":"dsh","session_id":"s2","event":{"type":"user/message","seq":3,"time":1766550000000,"data":{"turn":4,"source":{"kind":"user"},"content":[{"type":"text","text":"hello"}]}}}`)
	ev, err = NormalizeHostEvent(HostDSH, native)
	if err != nil || ev.Prompt != "hello" || ev.HookEventName != EventUserPrompt {
		t.Fatalf("dsh native normalize = %+v, err %v", ev, err)
	}
}

func TestExecutionExtractionAndFactsFilter(t *testing.T) {
	items := ExtractExecution(ToolEvent{
		Host: HostCodex, CWD: "/repo", ToolName: "Bash",
		ToolInput:  map[string]any{"command": "go test ./internal/service/..."},
		ToolResult: map[string]any{"exit_code": float64(1), "stderr": "--- FAIL: TestFoo (0.01s)", "error": "token: Bearer abcdefghijklmnopqrstuvwxyz"},
		IsError:    true,
	})
	if len(items) != 1 || items[0].Type != "test" || items[0].Status != "failed" || len(items[0].FailedTests) == 0 {
		t.Fatalf("execution items = %+v", items)
	}
	if strings.Contains(items[0].Error, "abcdefghijklmnopqrstuvwxyz") {
		t.Fatalf("execution error leaked secret: %+v", items[0])
	}
	read := ExtractExecution(ToolEvent{CWD: "/repo", ToolName: "Read", ToolInput: map[string]any{"file_path": "/repo/a.txt"}})
	if len(read) != 1 || read[0].Type != "read" || read[0].Path != "a.txt" {
		t.Fatalf("read = %+v", read)
	}
	if IncludeExecutionInFacts(read[0]) {
		t.Fatal("read must not enter facts")
	}
	commit := ExtractExecution(ToolEvent{ToolName: "Bash", ToolInput: map[string]any{"command": "git commit -m x"}, ToolResult: map[string]any{"exit_code": float64(0)}})
	if len(commit) != 1 || commit[0].Type != "git" || !IncludeExecutionInFacts(commit[0]) {
		t.Fatalf("commit = %+v", commit)
	}
}

func TestFileConfigRoundTripAndModeSemantics(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	cfg := DefaultFileConfig()
	cfg.ServerURL = "http://127.0.0.1:9380/"
	cfg.Identity = "user-1"
	cfg.Hosts[HostDSH] = HostTarget{MemoryID: "mem-1", Mode: ModeReadOnly}
	if err := SaveFileConfig(path, &cfg); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("config permissions = %v, err %v", info, err)
	}
	loaded, err := LoadFileConfig(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ServerURL != "http://127.0.0.1:9380" {
		t.Fatalf("server url = %q", loaded.ServerURL)
	}
	target, ok := loaded.Target(HostDSH)
	if !ok || target.CaptureEnabled() || !target.ReadEnabled() {
		t.Fatalf("read_only target = %+v", target)
	}
	disabled := HostTarget{MemoryID: "mem-1", Mode: ModeDisabled}
	if disabled.ReadEnabled() || disabled.CaptureEnabled() || disabled.RemindersEnabled() {
		t.Fatalf("disabled target allowed access: %+v", disabled)
	}
	raw, _ := json.Marshal(loaded)
	if strings.Contains(string(raw), "RAGFLOW") {
		t.Fatal("unexpected env leakage")
	}
}
