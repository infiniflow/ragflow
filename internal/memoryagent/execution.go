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
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const FailureOutputMaxRunes = 512

var allowedExecutionFields = map[string]map[string]bool{
	"read":          {"path": true, "paths": true},
	"search":        {"query": true, "queries": true, "scope": true, "paths": true},
	"edit":          {"path": true, "added": true, "removed": true, "symbols": true},
	"create":        {"path": true, "added": true, "removed": true, "symbols": true},
	"delete":        {"path": true},
	"move":          {"from_path": true, "to_path": true},
	"build":         {"command": true, "status": true, "exit_code": true, "error": true, "failed_tests": true, "summary": true, "output": true, "repeat_count": true},
	"test":          {"command": true, "status": true, "exit_code": true, "error": true, "failed_tests": true, "summary": true, "output": true, "repeat_count": true},
	"git":           {"action": true, "command": true, "branch": true, "commit": true, "status": true, "exit_code": true, "error": true, "summary": true, "output": true, "repeat_count": true},
	"dependency":    {"command": true, "status": true, "exit_code": true, "error": true, "summary": true, "output": true, "repeat_count": true},
	"env_issue":     {"command": true, "status": true, "exit_code": true, "error": true, "summary": true, "output": true, "repeat_count": true},
	"web_search":    {"query": true, "queries": true, "urls": true},
	"mcp":           {"tool": true, "status": true, "summary": true, "error": true, "output": true, "repeat_count": true},
	"subagent":      {"task": true, "agent_type": true, "status": true, "summary": true, "output": true},
	"user_decision": {"question": true, "decision": true},
	"tool":          {"tool": true, "status": true, "repeat_count": true},
}

var factsGitActions = map[string]bool{
	"commit": true, "branch": true, "checkout": true, "switch": true,
	"merge": true, "rebase": true, "cherry-pick": true, "tag": true,
	"reset": true, "revert": true, "push": true, "pull": true,
}

// ValidateExecutionItem checks the deterministic evidence schema.
func ValidateExecutionItem(item ExecutionItem, turnIdx, itemIdx int) *Error {
	prefix := fmt.Sprintf("messages[%d].execution[%d]", turnIdx, itemIdx)
	allowed, ok := allowedExecutionFields[item.Type]
	if !ok {
		return InvalidArgument(fmt.Sprintf("%s: unsupported execution type %q", prefix, item.Type))
	}
	present := map[string]bool{
		"path": item.Path != "", "paths": len(item.Paths) > 0,
		"from_path": item.FromPath != "", "to_path": item.ToPath != "",
		"added": item.Added != nil, "removed": item.Removed != nil,
		"symbols": len(item.Symbols) > 0, "query": item.Query != "",
		"queries": len(item.Queries) > 0, "scope": item.Scope != "",
		"urls": len(item.URLs) > 0, "command": item.Command != "",
		"action": item.Action != "", "branch": item.Branch != "",
		"commit": item.Commit != "", "status": item.Status != "",
		"exit_code": item.ExitCode != nil, "error": item.Error != "",
		"failed_tests": len(item.FailedTests) > 0, "summary": item.Summary != "",
		"output": item.Output != "", "tool": item.Tool != "",
		"task": item.Task != "", "agent_type": item.AgentType != "",
		"question": item.Question != "", "decision": item.Decision != "",
		"repeat_count": item.RepeatCount != 0,
	}
	for field, set := range present {
		if set && !allowed[field] {
			return InvalidArgument(fmt.Sprintf("%s: field %q is not allowed for type %q", prefix, field, item.Type))
		}
	}
	for _, s := range []string{
		item.Path, item.FromPath, item.ToPath, item.Query, item.Scope, item.Command,
		item.Action, item.Branch, item.Commit, item.Status, item.Error, item.Summary,
		item.Output, item.Tool, item.Task, item.AgentType, item.Question, item.Decision,
	} {
		if !utf8.ValidString(s) {
			return InvalidArgument(prefix + ": string fields must be valid UTF-8")
		}
	}
	for _, list := range [][]string{item.Paths, item.Symbols, item.Queries, item.URLs, item.FailedTests} {
		for _, s := range list {
			if !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
				return InvalidArgument(prefix + ": list entries must be non-empty valid UTF-8 strings")
			}
		}
	}
	if item.Added != nil && *item.Added < 0 {
		return InvalidArgument(prefix + ": added must be non-negative")
	}
	if item.Removed != nil && *item.Removed < 0 {
		return InvalidArgument(prefix + ": removed must be non-negative")
	}
	if item.RepeatCount != 0 && item.RepeatCount < 2 {
		return InvalidArgument(prefix + ": repeat_count must be at least 2 when set")
	}
	if utf8.RuneCountInString(item.Output) > FailureOutputMaxRunes {
		return InvalidArgument(fmt.Sprintf("%s: output exceeds %d Unicode code points", prefix, FailureOutputMaxRunes))
	}
	switch item.Type {
	case "read":
		if strings.TrimSpace(item.Path) == "" && len(item.Paths) == 0 {
			return InvalidArgument(prefix + ": read requires path or paths")
		}
	case "search":
		if strings.TrimSpace(item.Query) == "" && len(item.Queries) == 0 {
			return InvalidArgument(prefix + ": search requires query or queries")
		}
	case "edit", "create", "delete":
		if strings.TrimSpace(item.Path) == "" {
			return InvalidArgument(fmt.Sprintf("%s: %s requires path", prefix, item.Type))
		}
	case "move":
		if strings.TrimSpace(item.FromPath) == "" || strings.TrimSpace(item.ToPath) == "" {
			return InvalidArgument(prefix + ": move requires from_path and to_path")
		}
	case "build", "test", "dependency":
		if strings.TrimSpace(item.Command) == "" || strings.TrimSpace(item.Status) == "" {
			return InvalidArgument(fmt.Sprintf("%s: %s requires command and status", prefix, item.Type))
		}
	case "git":
		if strings.TrimSpace(item.Action) == "" {
			return InvalidArgument(prefix + ": git requires action")
		}
	case "env_issue":
		if strings.TrimSpace(item.Error) == "" && strings.TrimSpace(item.Summary) == "" {
			return InvalidArgument(prefix + ": env_issue requires error or summary")
		}
	case "web_search":
		if strings.TrimSpace(item.Query) == "" && len(item.Queries) == 0 && len(item.URLs) == 0 {
			return InvalidArgument(prefix + ": web_search requires query, queries, or urls")
		}
		for _, u := range item.URLs {
			parsed, err := url.Parse(u)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || IsSignedOrTemporaryURL(u) {
				return InvalidArgument(prefix + ": web_search urls must be non-signed http(s) URLs")
			}
		}
	case "mcp", "tool":
		if strings.TrimSpace(item.Tool) == "" || strings.TrimSpace(item.Status) == "" {
			return InvalidArgument(fmt.Sprintf("%s: %s requires tool and status", prefix, item.Type))
		}
	case "subagent":
		if strings.TrimSpace(item.Status) == "" || (strings.TrimSpace(item.Task) == "" && strings.TrimSpace(item.AgentType) == "" && strings.TrimSpace(item.Summary) == "") {
			return InvalidArgument(prefix + ": subagent requires status and task, agent_type, or summary")
		}
	case "user_decision":
		if strings.TrimSpace(item.Decision) == "" {
			return InvalidArgument(prefix + ": user_decision requires decision")
		}
	}
	return nil
}

// IncludeExecutionInFacts keeps durable choices, edits, builds, tests, commits
// and blocking environment failures; temporary reads, searches, web lookups and
// progress chatter stay Raw-only.
func IncludeExecutionInFacts(item ExecutionItem) bool {
	switch item.Type {
	case "edit", "create", "delete", "move", "build", "test", "dependency", "user_decision":
		return true
	case "git":
		return factsGitActions[strings.ToLower(strings.TrimSpace(item.Action))]
	case "env_issue":
		status := strings.ToLower(strings.TrimSpace(item.Status))
		return strings.TrimSpace(item.Error) != "" || status == "failed" || status == "error"
	default:
		return false
	}
}

func singleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", `\n`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\n`)
	return s
}

// RenderExecutionLine renders one evidence item deterministically.
func RenderExecutionLine(item ExecutionItem) string {
	var parts []string
	switch item.Type {
	case "read":
		paths := item.Paths
		if len(paths) == 0 && item.Path != "" {
			paths = []string{item.Path}
		}
		parts = append(parts, singleLine(strings.Join(paths, ", ")))
	case "search":
		qs := item.Queries
		if len(qs) == 0 && item.Query != "" {
			qs = []string{item.Query}
		}
		if len(qs) > 0 {
			parts = append(parts, singleLine(strings.Join(qs, ", ")))
		}
		if item.Scope != "" {
			parts = append(parts, "scope: "+singleLine(item.Scope))
		}
		if len(item.Paths) > 0 {
			parts = append(parts, "paths: "+singleLine(strings.Join(item.Paths, ", ")))
		}
	case "edit", "create":
		s := singleLine(item.Path)
		if item.Added != nil || item.Removed != nil {
			added, removed := 0, 0
			if item.Added != nil {
				added = *item.Added
			}
			if item.Removed != nil {
				removed = *item.Removed
			}
			s += fmt.Sprintf(" (+%d/-%d)", added, removed)
		}
		parts = append(parts, s)
		if len(item.Symbols) > 0 {
			parts = append(parts, "symbols: "+singleLine(strings.Join(item.Symbols, ", ")))
		}
	case "delete":
		parts = append(parts, singleLine(item.Path))
	case "move":
		parts = append(parts, singleLine(item.FromPath)+" -> "+singleLine(item.ToPath))
	case "build", "test", "dependency":
		head := singleLine(item.Status)
		if item.ExitCode != nil {
			head = fmt.Sprintf("%s (exit %d)", head, *item.ExitCode)
		}
		parts = append(parts, head+": "+singleLine(item.Command))
		if len(item.FailedTests) > 0 {
			parts = append(parts, "failed_tests: "+singleLine(strings.Join(item.FailedTests, ", ")))
		}
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
		if item.Summary != "" {
			parts = append(parts, "summary: "+singleLine(item.Summary))
		}
		if item.Output != "" {
			parts = append(parts, "output: "+singleLine(item.Output))
		}
	case "git":
		head := singleLine(item.Action)
		if item.Status != "" {
			head += " (" + singleLine(item.Status) + ")"
		}
		if item.ExitCode != nil {
			head += fmt.Sprintf(" [exit %d]", *item.ExitCode)
		}
		parts = append(parts, head)
		if item.Branch != "" {
			parts = append(parts, "branch: "+singleLine(item.Branch))
		}
		if item.Commit != "" {
			parts = append(parts, "commit: "+singleLine(item.Commit))
		}
		if item.Command != "" {
			parts = append(parts, "cmd: "+singleLine(item.Command))
		}
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
		if item.Summary != "" {
			parts = append(parts, "summary: "+singleLine(item.Summary))
		}
		if item.Output != "" {
			parts = append(parts, "output: "+singleLine(item.Output))
		}
	case "env_issue":
		if item.Status != "" {
			s := singleLine(item.Status)
			if item.ExitCode != nil {
				s += fmt.Sprintf(" (exit %d)", *item.ExitCode)
			}
			parts = append(parts, s)
		}
		if item.Command != "" {
			parts = append(parts, "cmd: "+singleLine(item.Command))
		}
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
		if item.Summary != "" {
			parts = append(parts, "summary: "+singleLine(item.Summary))
		}
		if item.Output != "" {
			parts = append(parts, "output: "+singleLine(item.Output))
		}
	case "web_search":
		qs := item.Queries
		if len(qs) == 0 && item.Query != "" {
			qs = []string{item.Query}
		}
		if len(qs) > 0 {
			parts = append(parts, "queries: "+singleLine(strings.Join(qs, ", ")))
		}
		if len(item.URLs) > 0 {
			parts = append(parts, "urls: "+singleLine(strings.Join(item.URLs, ", ")))
		}
	case "mcp":
		parts = append(parts, singleLine(item.Tool)+" ("+singleLine(item.Status)+")")
		if item.Summary != "" {
			parts = append(parts, "summary: "+singleLine(item.Summary))
		}
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
		if item.Output != "" {
			parts = append(parts, "output: "+singleLine(item.Output))
		}
	case "subagent":
		label := singleLine(item.AgentType)
		if label == "" {
			label = "subagent"
		}
		parts = append(parts, label+" ("+singleLine(item.Status)+")")
		if item.Task != "" {
			parts = append(parts, "task: "+singleLine(item.Task))
		}
		if item.Summary != "" {
			parts = append(parts, "result: "+singleLine(item.Summary))
		}
		if item.Output != "" {
			parts = append(parts, "evidence: "+singleLine(item.Output))
		}
	case "user_decision":
		if item.Question != "" {
			parts = append(parts, "question: "+singleLine(item.Question))
		}
		parts = append(parts, "decision: "+singleLine(item.Decision))
	case "tool":
		parts = append(parts, singleLine(item.Tool)+" ("+singleLine(item.Status)+")")
	}
	if item.RepeatCount >= 2 {
		parts = append(parts, fmt.Sprintf("repeated x%d", item.RepeatCount))
	}
	return fmt.Sprintf("[%s] %s", item.Type, strings.Join(parts, " | "))
}

func renderAttachmentsLine(atts []Attachment) string {
	parts := make([]string, 0, len(atts))
	for _, att := range atts {
		var details []string
		if att.Count > 0 {
			details = append(details, fmt.Sprintf("count=%d", att.Count))
		}
		if att.Filename != "" {
			details = append(details, singleLine(att.Filename))
		}
		if att.MimeType != "" {
			details = append(details, singleLine(att.MimeType))
		}
		if att.Note != "" {
			details = append(details, "note: "+singleLine(att.Note))
		}
		if len(details) > 0 {
			parts = append(parts, strings.Join(details, ", "))
		}
	}
	return strings.Join(parts, "; ")
}

// RenderTranscript renders a full Raw transcript including attachments,
// execution evidence and interruption status. Plain turns stay in the baseline
// User Input / Agent Response shape.
func RenderTranscript(turns []Turn) string {
	lines := make([]string, 0, len(turns)*4)
	for _, turn := range turns {
		if when := strings.TrimSpace(turn.ConversationAt); when != "" {
			lines = append(lines, "Conversation time: "+when)
		}
		plain := len(turn.Execution) == 0 && turn.ExecutionOmitted == 0 && len(turn.Attachments) == 0 && len(turn.Progress) == 0 && turn.TurnStatus == ""
		if plain {
			lines = append(lines, "User Input: "+turn.UserInput, "Agent Response: "+turn.AgentResponse)
			continue
		}
		if strings.TrimSpace(turn.UserInput) != "" || len(turn.Attachments) == 0 {
			lines = append(lines, "User Input: "+turn.UserInput)
		}
		if len(turn.Attachments) > 0 {
			if rendered := renderAttachmentsLine(turn.Attachments); rendered != "" {
				lines = append(lines, "User Attachments: "+rendered)
			}
		}
		if len(turn.Execution) > 0 || turn.ExecutionOmitted > 0 {
			lines = append(lines, "Execution:")
			for _, item := range turn.Execution {
				lines = append(lines, "- "+RenderExecutionLine(item))
			}
			if turn.ExecutionOmitted > 0 {
				lines = append(lines, fmt.Sprintf("- [omitted] %d execution item(s) omitted", turn.ExecutionOmitted))
			}
		}
		if len(turn.Progress) > 0 {
			lines = append(lines, "Assistant Progress:")
			for _, p := range turn.Progress {
				lines = append(lines, "- "+singleLine(p))
			}
		}
		if turn.TurnStatus == TurnStatusInterrupted {
			lines = append(lines, "Turn Status: interrupted")
		}
		if turn.TurnStatus != TurnStatusInterrupted || strings.TrimSpace(turn.AgentResponse) != "" {
			lines = append(lines, "Agent Response: "+turn.AgentResponse)
		}
	}
	return strings.Join(lines, "\n")
}

// RenderFactsTranscript renders the Facts input. It keeps only persistent
// execution evidence, drops attachment metadata, and never invents a final
// answer for an interrupted turn.
func RenderFactsTranscript(turns []Turn) string {
	lines := make([]string, 0, len(turns)*4)
	for _, turn := range turns {
		if when := strings.TrimSpace(turn.ConversationAt); when != "" {
			lines = append(lines, "Conversation time: "+when)
		}
		plain := len(turn.Execution) == 0 && turn.ExecutionOmitted == 0 && len(turn.Attachments) == 0 && len(turn.Progress) == 0 && turn.TurnStatus == ""
		if plain {
			lines = append(lines, "User Input: "+turn.UserInput, "Agent Response: "+turn.AgentResponse)
			continue
		}
		if strings.TrimSpace(turn.UserInput) != "" {
			lines = append(lines, "User Input: "+turn.UserInput)
		}
		var evidence []string
		for _, item := range turn.Execution {
			if IncludeExecutionInFacts(item) {
				evidence = append(evidence, "- "+RenderExecutionLine(item))
			}
		}
		if len(evidence) > 0 {
			lines = append(lines, "Tool Evidence:")
			lines = append(lines, evidence...)
		}
		if turn.TurnStatus == TurnStatusInterrupted {
			lines = append(lines, "Turn Status: interrupted")
		}
		if turn.TurnStatus != TurnStatusInterrupted || strings.TrimSpace(turn.AgentResponse) != "" {
			lines = append(lines, "Agent Response: "+turn.AgentResponse)
		}
	}
	return strings.Join(lines, "\n")
}

// FilterRenderedTranscriptForFacts is the fallback for prior raw rows without
// structured raw_input_json.
func FilterRenderedTranscriptForFacts(rendered string) string {
	lines := strings.Split(rendered, "\n")
	out := make([]string, 0, len(lines))
	inExec := false
	var kept []string
	flush := func() {
		if len(kept) > 0 {
			out = append(out, "Tool Evidence:")
			out = append(out, kept...)
		}
		kept = nil
		inExec = false
	}
	for _, line := range lines {
		if inExec {
			if strings.HasPrefix(line, "- [") {
				if isFactsBullet(line) {
					kept = append(kept, line)
				}
				continue
			}
			flush()
		}
		if line == "Execution:" {
			inExec = true
			continue
		}
		if strings.HasPrefix(line, "User Attachments: ") {
			continue
		}
		out = append(out, line)
	}
	if inExec {
		flush()
	}
	return strings.Join(out, "\n")
}

func isFactsBullet(line string) bool {
	if !strings.HasPrefix(line, "- [") {
		return false
	}
	end := strings.Index(line[3:], "]")
	if end < 0 {
		return false
	}
	kind := line[3 : 3+end]
	if _, ok := allowedExecutionFields[kind]; !ok {
		return false
	}
	rest := strings.TrimSpace(line[3+end+1:])
	if kind == "git" {
		fields := strings.Fields(rest)
		return len(fields) > 0 && factsGitActions[strings.ToLower(fields[0])]
	}
	switch kind {
	case "edit", "create", "delete", "move", "build", "test", "dependency", "user_decision":
		return true
	case "env_issue":
		lower := strings.ToLower(rest)
		return strings.Contains(lower, "error:") || strings.HasPrefix(lower, "failed") || strings.HasPrefix(lower, "error")
	default:
		return false
	}
}

// ToolEvent is the host-independent tool call/result pair passed to the
// execution extractor.
type ToolEvent struct {
	Host       string
	CWD        string
	ToolName   string
	ToolInput  map[string]any
	ToolResult any
	IsError    bool
}

var (
	reFailedTest = regexp.MustCompile(`(?m)^(?:--- FAIL: |FAIL\s+|✗\s+)([^\s(]+)`)
	reGitCommand = regexp.MustCompile(`(?i)\bgit\s+(commit|push|pull|merge|rebase|checkout|switch|branch|tag|reset|revert|cherry-pick|add|status|diff|log)\b`)
)

func stringField(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
	}
	return ""
}

func intField(m map[string]any, keys ...string) *int {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			switch n := v.(type) {
			case float64:
				i := int(n)
				return &i
			case int:
				i := n
				return &i
			case json.Number:
				if i, err := n.Int64(); err == nil {
					val := int(i)
					return &val
				}
			case string:
				if i, err := strconv.Atoi(n); err == nil {
					return &i
				}
			}
		}
	}
	return nil
}

func stringSliceField(m map[string]any, keys ...string) []string {
	for _, key := range keys {
		switch v := m[key].(type) {
		case []any:
			var out []string
			for _, elem := range v {
				if s, ok := elem.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, s)
				}
			}
			if len(out) > 0 {
				return out
			}
		case []string:
			if len(v) > 0 {
				return v
			}
		case string:
			if strings.TrimSpace(v) != "" {
				return []string{v}
			}
		}
	}
	return nil
}

func flattenStrings(v any) []string {
	switch tv := v.(type) {
	case string:
		return []string{tv}
	case []any:
		var out []string
		for _, elem := range tv {
			out = append(out, flattenStrings(elem)...)
		}
		return out
	case map[string]any:
		var keys []string
		for k := range tv {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var out []string
		for _, k := range keys {
			out = append(out, flattenStrings(tv[k])...)
		}
		return out
	default:
		return nil
	}
}

// ExtractExecution builds deterministic execution items from one host tool
// event. It never reads transcripts and never retains raw binary payloads.
func ExtractExecution(ev ToolEvent) []ExecutionItem {
	input := ev.ToolInput
	if input == nil {
		input = map[string]any{}
	}
	name := strings.ToLower(strings.TrimSpace(ev.ToolName))
	cwd := ev.CWD
	resultStr := ""
	resultMap := map[string]any{}
	switch r := ev.ToolResult.(type) {
	case map[string]any:
		resultMap = r
	case string:
		resultStr = r
	case nil:
	default:
		encoded, _ := json.Marshal(r)
		resultStr = string(encoded)
	}
	stdout := stringField(resultMap, "stdout", "output", "content", "text")
	stderr := stringField(resultMap, "stderr")
	switch {
	case stdout != "" && stderr != "":
		resultStr = stdout + "\n" + stderr
	case stdout != "":
		resultStr = stdout
	case stderr != "":
		resultStr = stderr
	}
	status := "completed"
	if ev.IsError {
		status = "failed"
	}
	if s := strings.ToLower(stringField(resultMap, "status")); s != "" {
		status = s
	}
	if ec := intField(resultMap, "exit_code", "exitCode", "code"); ec != nil && *ec != 0 {
		status = "failed"
	}
	errorText := stringField(resultMap, "error", "stderr")
	output := RedactAndTruncate(resultStr, FailureOutputMaxRunes)
	if len([]rune(output)) >= FailureOutputMaxRunes {
		output = TruncateRunes(output, FailureOutputMaxRunes)
	}
	path := NormalizeRelativePath(cwd, stringField(input, "file_path", "filePath", "path", "target_file", "absolute_path"))
	paths := stringSliceField(input, "paths", "files", "file_paths")
	for i := range paths {
		paths[i] = NormalizeRelativePath(cwd, paths[i])
	}

	switch {
	case name == "read" || name == "read_file" || name == "view_file" || name == "readfile" || name == "cat":
		if path == "" && len(paths) == 0 {
			return nil
		}
		item := ExecutionItem{Type: "read", Path: path}
		if len(paths) > 0 {
			item.Paths = paths
		}
		return []ExecutionItem{RedactExecutionItem(item)}

	case name == "grep" || name == "glob" || name == "search" || name == "find" || name == "web_search" || name == "websearch" || name == "tavily_search":
		query := stringField(input, "query", "pattern", "q")
		queries := stringSliceField(input, "queries")
		if name == "web_search" || name == "websearch" || name == "tavily_search" {
			urls := stringSliceField(input, "urls")
			if query == "" && len(queries) == 0 && len(urls) == 0 {
				return nil
			}
			return []ExecutionItem{RedactExecutionItem(ExecutionItem{Type: "web_search", Query: query, Queries: queries, URLs: urls})}
		}
		if query == "" && len(queries) == 0 {
			return nil
		}
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{Type: "search", Query: query, Queries: queries, Scope: name, Paths: paths})}

	case name == "edit" || name == "multiedit" || name == "edit_file" || name == "replace_in_file":
		if path == "" {
			return nil
		}
		item := ExecutionItem{Type: "edit", Path: path, Added: intField(input, "added", "lines_added"), Removed: intField(input, "removed", "lines_removed"), Symbols: stringSliceField(input, "symbols")}
		return []ExecutionItem{RedactExecutionItem(item)}

	case name == "write" || name == "write_file" || name == "create_file" || name == "create":
		if path == "" {
			return nil
		}
		item := ExecutionItem{Type: "create", Path: path, Added: intField(input, "added", "lines_added"), Removed: intField(input, "removed", "lines_removed"), Symbols: stringSliceField(input, "symbols")}
		return []ExecutionItem{RedactExecutionItem(item)}

	case name == "delete" || name == "delete_file" || name == "remove_file":
		if path == "" {
			return nil
		}
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{Type: "delete", Path: path})}

	case name == "move" || name == "move_file" || name == "rename":
		from := NormalizeRelativePath(cwd, stringField(input, "from_path", "from", "source"))
		to := NormalizeRelativePath(cwd, stringField(input, "to_path", "to", "destination"))
		if from == "" || to == "" {
			return nil
		}
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{Type: "move", FromPath: from, ToPath: to})}

	case name == "bash" || name == "shell" || name == "exec" || name == "exec_command" || name == "run_command" || name == "terminal" || name == "command":
		cmd := stringField(input, "command", "cmd")
		if cmd == "" {
			return nil
		}
		cmd = RedactText(cmd)
		lower := strings.ToLower(cmd)
		exitCode := intField(resultMap, "exit_code", "exitCode", "code")
		item := ExecutionItem{
			Command: cmd, Status: status, ExitCode: exitCode,
			Error:   RedactAndTruncate(errorText, FailureOutputMaxRunes),
			Summary: RedactAndTruncate(RedactText(resultStr), 200),
			Output:  output,
		}
		if strings.Contains(lower, "git ") {
			if match := reGitCommand.FindStringSubmatch(cmd); len(match) == 2 {
				item.Type = "git"
				item.Action = strings.ToLower(match[1])
				item.Branch = stringField(resultMap, "branch")
				item.Commit = stringField(resultMap, "commit")
				return []ExecutionItem{RedactExecutionItem(item)}
			}
		}
		switch {
		case strings.Contains(lower, "go test") || strings.Contains(lower, "pytest") || strings.Contains(lower, "npm test") || strings.Contains(lower, "cargo test") || strings.Contains(lower, "test ./") || strings.Contains(lower, "build.sh --test"):
			item.Type = "test"
		case strings.Contains(lower, "go build") || strings.Contains(lower, "npm run build") || strings.Contains(lower, "cargo build") || strings.Contains(lower, "make ") || strings.Contains(lower, "build.sh"):
			item.Type = "build"
		case strings.Contains(lower, "go get") || strings.Contains(lower, "npm install") || strings.Contains(lower, "go mod") || strings.Contains(lower, "pip install") || strings.Contains(lower, "uv "):
			item.Type = "dependency"
		case status == "failed" && (strings.Contains(lower, "ld.lld") || strings.Contains(lower, "command not found") || strings.Contains(lower, "no such file") || strings.Contains(lower, "permission denied") || strings.Contains(lower, "not found")):
			item.Type = "env_issue"
		default:
			item.Type = "build"
		}
		if failed := extractFailedTests(item.Output); len(failed) > 0 {
			item.FailedTests = failed
		}
		if item.Status == "failed" && item.Error == "" && item.Output != "" {
			item.Error = TruncateRunes(item.Output, 200)
		}
		return []ExecutionItem{RedactExecutionItem(item)}

	case name == "web_fetch" || name == "webfetch" || name == "fetch":
		u := stringField(input, "url")
		if u == "" {
			return nil
		}
		if isSafeHTTPURL(u) {
			return []ExecutionItem{RedactExecutionItem(ExecutionItem{Type: "web_search", URLs: []string{u}})}
		}
		return nil

	case name == "task" || name == "subagent" || name == "agent" || name == "dispatch_agent":
		item := ExecutionItem{Type: "subagent", AgentType: stringField(input, "agent_type", "subagent_type", "type"), Task: RedactAndTruncate(stringField(input, "task", "prompt", "description"), 200), Status: status, Summary: RedactAndTruncate(RedactText(resultStr), 300)}
		if item.AgentType == "" && item.Task == "" && item.Summary == "" {
			item.AgentType = "subagent"
		}
		return []ExecutionItem{RedactExecutionItem(item)}

	default:
		if strings.HasPrefix(name, "mcp__") || strings.Contains(name, "__") {
			summary := RedactAndTruncate(RedactText(resultStr), 200)
			item := ExecutionItem{Type: "mcp", Tool: RedactAndTruncate(ev.ToolName, 120), Status: status, Summary: summary, Error: RedactAndTruncate(errorText, 200), Output: output}
			return []ExecutionItem{RedactExecutionItem(item)}
		}
		// Unknown tool calls remain a compact tool summary; temporary reads and
		// searches can never become durable facts evidence.
		if strings.TrimSpace(ev.ToolName) == "" {
			return nil
		}
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{Type: "tool", Tool: RedactAndTruncate(ev.ToolName, 120), Status: status})}
	}
}

func isSafeHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	return !IsSignedOrTemporaryURL(raw) && !reDataURI.MatchString(raw)
}

func extractFailedTests(output string) []string {
	matches := reFailedTest.FindAllStringSubmatch(output, -1)
	seen := map[string]bool{}
	var out []string
	for _, m := range matches {
		name := strings.TrimSpace(m[1])
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
		if len(out) >= 20 {
			break
		}
	}
	return out
}

// CompactExecution renumbers repeated identical items into repeat_count and
// enforces a bound so a noisy turn cannot grow without limit.
func CompactExecution(items []ExecutionItem, maxItems int) ([]ExecutionItem, int) {
	if maxItems <= 0 {
		maxItems = 200
	}
	var out []ExecutionItem
	for _, item := range items {
		item = RedactExecutionItem(item)
		merged := false
		for i := range out {
			if sameExecution(out[i], item) {
				if out[i].RepeatCount == 0 {
					out[i].RepeatCount = 2
				} else {
					out[i].RepeatCount++
				}
				merged = true
				break
			}
		}
		if !merged {
			out = append(out, item)
		}
	}
	omitted := 0
	if len(out) > maxItems {
		omitted = len(out) - maxItems
		out = out[:maxItems]
	}
	return out, omitted
}

func sameExecution(a, b ExecutionItem) bool {
	ac, bc := a, b
	ac.RepeatCount, bc.RepeatCount = 0, 0
	aj, _ := json.Marshal(ac)
	bj, _ := json.Marshal(bc)
	return string(aj) == string(bj)
}

// EstimateTurnRunes measures the redacted rendered turn size used by the batch
// soft character threshold.
func EstimateTurnRunes(t Turn) int {
	return utf8.RuneCountInString(RenderTranscript([]Turn{t}))
}
