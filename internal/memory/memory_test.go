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

package memory

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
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

func TestSearchRequestValidation(t *testing.T) {
	threshold := 0.25
	weight := 0.6
	req := &SearchRequest{
		Types: []string{MessageTypeRaw}, Query: "q", Limit: 3,
		SimilarityThreshold: &threshold, KeywordsSimilarityWeight: &weight, Host: "codex-desktop",
	}
	if err := ValidateSearchRequest(req); err != nil {
		t.Fatalf("valid request rejected: %+v", err)
	}
	if req.Limit != 3 || req.PreviewChars != DefaultPreviewChars || req.Host != HostCodex {
		t.Fatalf("validated request = %+v", req)
	}
	empty := &SearchRequest{Query: "q"}
	if err := ValidateSearchRequest(empty); err != nil || empty.Limit != DefaultLimit || empty.PreviewChars != DefaultPreviewChars {
		t.Fatalf("defaults = %+v, err %v", empty, err)
	}
	badThreshold := 1.2
	badWeight := -0.1
	for _, bad := range []*SearchRequest{
		{Limit: -1},
		{Limit: 101},
		{PreviewChars: -1},
		{Host: "unknown-host"},
		{SimilarityThreshold: &badThreshold},
		{KeywordsSimilarityWeight: &badWeight},
	} {
		if err := ValidateSearchRequest(bad); err == nil {
			t.Fatalf("bad request accepted: %+v", bad)
		}
	}
}

func TestPreviewContent(t *testing.T) {
	content := "prefix " + strings.Repeat("x", 40) + " needle " + strings.Repeat("y", 40)
	preview, truncated := PreviewContent(content, "needle", 30)
	if !truncated || !strings.Contains(preview, "needle") || len([]rune(preview)) > 32 {
		t.Fatalf("preview = %q, truncated=%t", preview, truncated)
	}
	if got, cut := PreviewContent("short", "x", 30); cut || got != "short" {
		t.Fatalf("short preview = %q, cut=%t", got, cut)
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

func TestExtractExecutionNestedResultsAndFactsRules(t *testing.T) {
	failed := ExtractExecution(ToolEvent{
		Host: HostCodex, CWD: "/repo", ToolName: "Bash",
		ToolInput: map[string]any{"command": "go test ./..."},
		ToolResult: map[string]any{"result": map[string]any{
			"stdout": "running", "stderr": "--- FAIL: TestTail (0.1s)\nfinal line", "exit_code": float64(2),
		}},
		IsError: true,
	})
	if len(failed) != 1 || failed[0].Type != "test" || failed[0].Status != "failed" || len(failed[0].FailedTests) != 1 || failed[0].FailedTests[0] != "TestTail" {
		t.Fatalf("nested shell failure = %+v", failed)
	}
	if !strings.Contains(failed[0].Output, "final line") || failed[0].Error == "" {
		t.Fatalf("nested result did not preserve tail/error: %+v", failed[0])
	}

	unknown := ExtractExecution(ToolEvent{
		Host: HostWorkBuddy, ToolName: "custom_tool",
		ToolInput:  map[string]any{"target": "x", "token": "Bearer abcdefghijklmnopqrstuvwxyz"},
		ToolResult: map[string]any{"content": []any{map[string]any{"type": "text", "text": "done"}}},
	})
	if len(unknown) != 1 || unknown[0].Type != "tool" || unknown[0].Tool != "custom_tool" || !IncludeExecutionInFacts(unknown[0]) {
		t.Fatalf("unknown tool = %+v", unknown)
	}
	if unknown[0].Input == "" || unknown[0].Output != "done" || strings.Contains(unknown[0].Input, "abcdefghijklmnopqrstuvwxyz") {
		t.Fatalf("unknown tool input/output = %+v", unknown[0])
	}

	readOK := ExtractExecution(ToolEvent{ToolName: "Read", ToolInput: map[string]any{"file_path": "a.go"}, ToolResult: map[string]any{"stdout": "package a"}})
	if len(readOK) != 1 || IncludeExecutionInFacts(readOK[0]) || readOK[0].Output != "package a" {
		t.Fatalf("normal read = %+v", readOK)
	}
	readFail := ExtractExecution(ToolEvent{
		ToolName: "Read", ToolInput: map[string]any{"file_path": "a.go"},
		ToolResult: map[string]any{"content": []any{map[string]any{"type": "text", "text": "permission denied"}}, "isError": true},
		IsError:    true,
	})
	if len(readFail) != 1 || readFail[0].Status != "failed" || !IncludeExecutionInFacts(readFail[0]) || readFail[0].Error == "" {
		t.Fatalf("failed read = %+v", readFail)
	}
	searchOK := ExtractExecution(ToolEvent{ToolName: "Grep", ToolInput: map[string]any{"pattern": "x"}, ToolResult: map[string]any{"stdout": "No matches found"}})
	if len(searchOK) != 1 || IncludeExecutionInFacts(searchOK[0]) {
		t.Fatalf("normal no-match search = %+v", searchOK)
	}

	own := ExtractExecution(ToolEvent{
		ToolName: "mcp__ragflow__memory_search_facts", ToolInput: map[string]any{"query": "x"},
		ToolResult: map[string]any{"content": []any{map[string]any{"type": "text", "text": "SECRET RECALL BODY"}}},
	})
	if len(own) != 1 || own[0].Type != "tool" || IncludeExecutionInFacts(own[0]) {
		t.Fatalf("own recall = %+v", own)
	}
	if own[0].Output != "" || own[0].Summary != "" || own[0].Error != "" || own[0].Input == "" {
		t.Fatalf("own recall retained response body: %+v", own[0])
	}
	raw := RenderTranscript([]Turn{{UserInput: "q", AgentResponse: "a", ConversationAt: "2026-12-24T10:00:00Z", Execution: own}})
	if !strings.Contains(raw, "memory_search_facts") || strings.Contains(raw, "SECRET RECALL BODY") {
		t.Fatalf("raw own recall = %s", raw)
	}
	facts := RenderFactsTranscript([]Turn{{UserInput: "q", AgentResponse: "a", ConversationAt: "2026-12-24T10:00:00Z", Execution: own}})
	if strings.Contains(facts, "memory_search_facts") || strings.Contains(facts, "SECRET RECALL BODY") {
		t.Fatalf("facts own recall = %s", facts)
	}
	cliOwn := ExtractExecution(ToolEvent{
		ToolName: "bash", ToolInput: map[string]any{"command": "ragflow-cli memory read-record --id 1"},
		ToolResult: map[string]any{"stdout": "SECRET CLI BODY"},
	})
	if len(cliOwn) != 1 || cliOwn[0].Output != "" || IncludeExecutionInFacts(cliOwn[0]) {
		t.Fatalf("own cli recall = %+v", cliOwn)
	}
}

func TestExtractExecutionMultiFilePatchAttribution(t *testing.T) {
	patch := `*** Begin Patch
*** Update File: a.go
@@
-func oldThing() {}
+func NewThing() {}
*** Add File: dir/b.go
+package b
+func Added() {}
*** Delete File: old.go
*** Update File: x.txt
*** Move to: y.txt
@@
+hello
*** End Patch`
	items := ExtractExecution(ToolEvent{
		CWD: "/repo", ToolName: "apply_patch", ToolInput: map[string]any{"input": patch},
		ToolResult: map[string]any{"stdout": "Success"},
	})
	if len(items) != 4 {
		t.Fatalf("patch items = %+v", items)
	}
	byPath := map[string]ExecutionItem{}
	for _, item := range items {
		key := item.Path
		if item.Type == "move" {
			key = item.FromPath
		}
		byPath[key] = item
	}
	edit := byPath["a.go"]
	if edit.Type != "edit" || edit.Status != "completed" || edit.Added == nil || *edit.Added != 1 || edit.Removed == nil || *edit.Removed != 1 || !strings.Contains(strings.Join(edit.Symbols, ","), "NewThing") || edit.Diff == "" || !IncludeExecutionInFacts(edit) {
		t.Fatalf("edit item = %+v", edit)
	}
	created := byPath["dir/b.go"]
	if created.Type != "create" || created.Added == nil || *created.Added != 2 || !strings.Contains(strings.Join(created.Symbols, ","), "Added") || !IncludeExecutionInFacts(created) {
		t.Fatalf("create item = %+v", created)
	}
	if byPath["old.go"].Type != "delete" || !IncludeExecutionInFacts(byPath["old.go"]) {
		t.Fatalf("delete item = %+v", byPath["old.go"])
	}
	moved := byPath["x.txt"]
	if moved.Type != "move" || moved.ToPath != "y.txt" || !IncludeExecutionInFacts(moved) {
		t.Fatalf("move item = %+v", moved)
	}

	failed := ExtractExecution(ToolEvent{
		CWD: "/repo", ToolName: "apply_patch", ToolInput: map[string]any{"input": patch},
		ToolResult: map[string]any{"error": "patch rejected"}, IsError: true,
	})
	for _, item := range failed {
		if item.Status != "failed" || IncludeExecutionInFacts(item) {
			t.Fatalf("failed patch item entered facts as modification: %+v", item)
		}
	}
	facts := RenderFactsTranscript([]Turn{{UserInput: "patch", AgentResponse: "failed", ConversationAt: "2026-12-24T10:00:00Z", Execution: failed}})
	if strings.Contains(facts, "a.go") || strings.Contains(facts, "dir/b.go") {
		t.Fatalf("failed patch rendered as modified: %s", facts)
	}
}

func TestCompactExecutionKeepsFinalVerificationAndUnmergedRetries(t *testing.T) {
	var items []ExecutionItem
	for i := 0; i < 205; i++ {
		items = append(items, ExecutionItem{Type: "tool", Tool: "custom", Status: "completed", Input: "attempt-" + strconv.Itoa(i)})
	}
	compacted, omitted := CompactExecution(items, 200)
	if omitted != 5 || len(compacted) != 200 {
		t.Fatalf("compact len=%d omitted=%d", len(compacted), omitted)
	}
	if compacted[len(compacted)-1].Input != "attempt-204" || compacted[0].Input != "attempt-5" {
		t.Fatalf("compact did not keep tail verification: first=%q last=%q", compacted[0].Input, compacted[len(compacted)-1].Input)
	}
	for _, item := range compacted {
		if item.RepeatCount != 0 {
			t.Fatalf("Raw merged a real retry: %+v", item)
		}
	}
	if got := TruncateHeadTail("head-"+strings.Repeat("x", 600)+"-tail", 80); !strings.HasPrefix(got, "head-") || !strings.HasSuffix(got, "-tail") || len([]rune(got)) > 80 {
		t.Fatalf("head/tail truncation = %q", got)
	}
}

func TestDSHNativeRejectsInjectedPromptsAndHiddenReasoning(t *testing.T) {
	for _, kind := range []string{"skill-catalog", "runtime-context", "system-prompt", "agent-instructions", "compact-checkpoint"} {
		raw := []byte(`{"host":"dsh","session_id":"s2","event":{"type":"user/message","seq":3,"time":1766550000000,"data":{"turn":4,"source":{"kind":"` + kind + `"},"content":[{"type":"text","text":"injected"}]}}}`)
		if _, err := NormalizeHostEvent(HostDSH, raw); err == nil {
			t.Fatalf("injected DSH prompt %s was accepted as human input", kind)
		}
	}
	assistant := []byte(`{"host":"dsh","session_id":"s2","event":{"type":"assistant/message","seq":4,"time":1766550000000,"data":{"turn":4,"message":{"role":"assistant","content":[{"type":"reasoning","text":"SECRET_REASONING"},{"type":"text","text":"public reply"}]}}}}`)
	ev, err := NormalizeHostEvent(HostDSH, assistant)
	if err != nil || ev.LastAssistantMessage != "public reply" || strings.Contains(ev.LastAssistantMessage, "SECRET_REASONING") {
		t.Fatalf("DSH assistant hidden reasoning = %+v err=%v", ev, err)
	}
}

func TestRawReadbackKeepsSearchRetriesAndModificationEvidence(t *testing.T) {
	turns := []Turn{{
		UserInput: "read and retry", AgentResponse: "done", ConversationAt: "2026-12-24T10:00:00Z",
		Progress: []string{"public progress"},
		Execution: []ExecutionItem{
			{Type: "read", Path: "a.go", Status: "completed", Output: "read body"},
			{Type: "search", Query: "needle", Status: "completed", Output: "search body"},
			{Type: "test", Command: "go test ./...", Status: "failed", Error: "first failure"},
			{Type: "test", Command: "go test ./...", Status: "completed", Output: "PASS"},
			{Type: "edit", Path: "a.go", Status: "completed", Added: intPointerForTest(1), Diff: "+func New() {}"},
			{Type: "tool", Tool: "mcp__ragflow__memory_read_record", Status: "completed", Input: "id=1", Output: "SECRET RECORD BODY"},
		},
	}}
	raw := RenderTranscript(turns)
	for _, want := range []string{"read body", "search body", "first failure", "PASS", "+func New() {}", "public progress", "memory_read_record"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("Raw readback missing %q:\n%s", want, raw)
		}
	}
	if strings.Contains(raw, "SECRET RECORD BODY") || strings.Contains(raw, "repeated x2") {
		t.Fatalf("Raw lost process or leaked own recall body:\n%s", raw)
	}
	facts := RenderFactsTranscript(turns)
	for _, drop := range []string{"read body", "search body", "SECRET RECORD BODY", "memory_read_record"} {
		if strings.Contains(facts, drop) {
			t.Fatalf("Facts kept %q:\n%s", drop, facts)
		}
	}
	if !strings.Contains(facts, "first failure") || !strings.Contains(facts, "PASS") || !strings.Contains(facts, "+func New() {}") {
		t.Fatalf("Facts lost durable retry/modification evidence:\n%s", facts)
	}
}

func intPointerForTest(v int) *int { return &v }

func TestExecWrapperAndStructuredResultFallbacks(t *testing.T) {
	multi := ExtractExecution(ToolEvent{
		Host: HostCodex, ToolName: "exec",
		ToolInput:  map[string]any{"input": `const a = await tools.exec_command({ cmd: "git status" }); const b = await tools.apply_patch({ input: "*** Begin Patch\n*** Update File: a.go\n@@\n+hi\n*** End Patch" });`},
		ToolResult: map[string]any{"stdout": "ok"},
	})
	if len(multi) != 1 || multi[0].Type != "tool" || multi[0].Tool != "exec" || multi[0].Status != "completed" || multi[0].Output != "ok" || multi[0].Input == "" || !IncludeExecutionInFacts(multi[0]) {
		t.Fatalf("multi-call exec wrapper fallback = %+v", multi)
	}
	unparsed := ExtractExecution(ToolEvent{
		Host: HostCodex, ToolName: "exec",
		ToolInput:  map[string]any{"input": `await tools.exec_command({ cmd: ["bash", "-lc", "echo hi"] });`},
		ToolResult: map[string]any{"output": "hi"},
	})
	if len(unparsed) != 1 || unparsed[0].Type != "tool" || unparsed[0].Tool != "exec" || unparsed[0].Output != "hi" {
		t.Fatalf("unparsed exec wrapper fallback = %+v", unparsed)
	}
	emptyStdout := ExtractExecution(ToolEvent{
		ToolName: "bash", ToolInput: map[string]any{"command": "echo fallback"},
		ToolResult: map[string]any{"stdout": "", "output": "fallback output"},
	})
	if len(emptyStdout) != 1 || emptyStdout[0].Output != "fallback output" {
		t.Fatalf("empty stdout blocked output fallback = %+v", emptyStdout)
	}
	structured := ExtractExecution(ToolEvent{
		ToolName: "mcp__docs__lookup", ToolInput: map[string]any{"query": "x"},
		ToolResult: map[string]any{"structuredContent": map[string]any{"answer": "retry limit 3"}},
	})
	if len(structured) != 1 || structured[0].Type != "mcp" || !strings.Contains(structured[0].Output, "retry limit 3") {
		t.Fatalf("structuredContent result = %+v", structured)
	}
}

func TestShellEvidenceThroughHook(t *testing.T) {
	for _, tc := range []struct {
		cmd            string
		exit           int
		stderr, status string
		include        bool
	}{
		{"cat SKILL.md", 0, "", "completed", false},
		{"cd docs && /bin/cat report.md", 0, "", "completed", false},
		{"rg 'go test' docs", 1, "", "no_match", false},
		{"grep needle report.md", 1, "", "no_match", false},
		{"rg needle missing", 2, "permission denied", "failed", true},
		{"grep needle missing", 1, "read error", "failed", true},
		{"cat missing", 1, "permission denied", "failed", true},
		{"cat report.md > result.md", 0, "", "completed", true},
		{"cat report.md && go test ./...", 1, "test failure", "failed", true},
		{"go test ./...", 1, "", "failed", true},
		{"custom-tool", 0, "", "completed", true},
	} {
		t.Run(tc.cmd, func(t *testing.T) {
			payload, _ := json.Marshal(map[string]any{"hook_event_name": "PostToolUse", "session_id": "s", "turn_id": "t", "tool_name": "exec_command", "tool_input": map[string]any{"cmd": tc.cmd}, "tool_response": map[string]any{"exit_code": tc.exit, "stderr": tc.stderr, "stdout": "sample"}})
			ev, err := NormalizeHostEvent(HostCodex, payload)
			if err != nil {
				t.Fatal(err)
			}
			items := ExtractExecution(ToolEvent{ToolName: ev.ToolName, ToolInput: ev.ToolInput, ToolResult: ev.ToolResponse, IsError: ev.IsError})
			if len(items) != 1 || items[0].Status != tc.status || IncludeExecutionInFacts(items[0]) != tc.include || !strings.Contains(items[0].Output, "sample") {
				t.Fatalf("unexpected evidence: %+v", items)
			}
			if err := ValidateExecutionItem(items[0], 0, 0); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestToolResultStatusPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name  string
		event ToolEvent
		want  string
	}{
		{"business code", ToolEvent{ToolName: "mcp__demo__lookup", ToolResult: map[string]any{"code": 200, "message": "ok"}}, "completed"},
		{"protocol failure", ToolEvent{ToolName: "mcp__demo__lookup", ToolResult: map[string]any{"isError": true, "result": map[string]any{"status": "completed", "text": "nested"}}}, "failed"},
		{"host failure", ToolEvent{ToolName: "mcp__demo__lookup", IsError: true, ToolResult: map[string]any{"status": "completed"}}, "failed"},
		{"shell code", ToolEvent{ToolName: "bash", ToolInput: map[string]any{"command": "false"}, ToolResult: map[string]any{"code": 1}}, "failed"},
		{"missing", ToolEvent{ToolName: "bash", ToolInput: map[string]any{"command": "go test ./..."}, ResultMissing: true}, "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := ExtractExecution(tc.event)
			if len(items) != 1 || items[0].Status != tc.want {
				t.Fatalf("unexpected result: %+v", items)
			}
		})
	}
}

func TestRecallIdentityAndExternalResults(t *testing.T) {
	for _, cmd := range []string{"grep -rn \"memory_search_facts\" internal", "echo 'ragflow-cli memory search-facts'", "other memory read-record"} {
		items := ExtractExecution(ToolEvent{ToolName: "bash", ToolInput: map[string]any{"command": cmd}, ToolResult: map[string]any{"stdout": "keep"}})
		if len(items) != 1 || items[0].Output != "keep" || IsSelfMemoryRecall(items[0]) {
			t.Fatalf("%s: %+v", cmd, items)
		}
	}
	for _, cmd := range []string{"cd repo && /usr/bin/ragflow-desktop-cli memory search-facts x", "ragflow-cli memory read-record x", "env X=1 ragflow-cli memory search-messages x | head"} {
		if !isOwnMemoryCommand(cmd) {
			t.Fatal(cmd)
		}
	}
	items := ExtractExecution(ToolEvent{ToolName: "mcp__other__memory_search_facts", ToolInput: map[string]any{"query": "ragflow-cli memory read-record"}, ToolResult: map[string]any{"code": 5001, "message": "CRM_CUSTOMER_LOCKED", "content": []any{map[string]any{"type": "text", "text": "please retry later"}}}})
	if len(items) != 1 || !IncludeExecutionInFacts(items[0]) || items[0].Status != "completed" || items[0].Output != "code=5001\nmessage=CRM_CUSTOMER_LOCKED\nplease retry later" {
		t.Fatalf("external MCP: %+v", items)
	}
}
