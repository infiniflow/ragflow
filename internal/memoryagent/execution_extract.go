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
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type normalizedToolResult struct {
	shell     bool
	mcp       bool
	hasStderr bool
	text      string
	status    string
	exitCode  *int
	errorText string
	branch    string
	commit    string
}

var structuredResultKeys = map[string]bool{
	"stdout": true, "stderr": true, "output": true, "aggregated_output": true,
	"content": true, "text": true, "message": true, "result": true, "data": true,
	"structuredContent": true, "isError": true, "is_error": true, "error": true,
	"status": true, "exit_code": true, "exitCode": true, "code": true,
}

func isShellTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "bash", "shell", "exec", "exec_command", "run_command", "terminal", "command", "powershell", "cmd":
		return true
	}
	return false
}

func normalizeToolResult(ev ToolEvent) normalizedToolResult {
	res := normalizedToolResult{status: "completed", shell: isShellTool(ev.ToolName), mcp: strings.Contains(ev.ToolName, "__")}
	parseToolResultValue(ev.ToolResult, &res, 0)
	switch {
	case ev.ResultMissing:
		res.status = "unknown"
		if res.errorText == "" {
			res.errorText = "tool result missing"
		}
	case ev.IsError || res.errorText != "" || toolResponseIsError(ev.ToolResult):
		res.status = "failed"
	case res.exitCode != nil && *res.exitCode != 0:
		// grep and ripgrep use 1 for an ordinary empty match set.
		name := strings.ToLower(strings.TrimSpace(ev.ToolName))
		if res.shell {
			name = readOnlyShellCommand(stringField(ev.ToolInput, "command", "cmd"))
		}
		if *res.exitCode == 1 && (name == "rg" || name == "grep") && !res.hasStderr && executionSucceeded(res.status) {
			res.status = "no_match"
		} else {
			res.status = "failed"
		}
	}
	return res
}

func parseToolResultValue(v any, out *normalizedToolResult, depth int) {
	if v == nil || depth > 4 {
		return
	}
	switch typed := v.(type) {
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed != "" && (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) {
			var decoded any
			if json.Unmarshal([]byte(trimmed), &decoded) == nil && structuredResultValue(decoded) {
				parseToolResultValue(decoded, out, depth+1)
				return
			}
		}
		appendResultText(out, typed)
	case []any:
		for _, block := range typed {
			parseResultBlock(block, out, depth+1)
		}
	case map[string]any:
		if status := strings.TrimSpace(stringField(typed, "status")); status != "" && executionSucceeded(out.status) {
			out.status = strings.ToLower(status)
		}
		// A generic code in an API response is not a process exit status.
		ec := intField(typed, "exit_code", "exitCode")
		if ec == nil && out.shell && depth == 0 {
			ec = intField(typed, "code")
		}
		if ec != nil && (out.exitCode == nil || *out.exitCode == 0) {
			out.exitCode = ec
		}
		if strings.TrimSpace(extractResultText(typed["stderr"])) != "" {
			out.hasStderr = true
		}
		if b := strings.TrimSpace(stringField(typed, "branch")); b != "" && out.branch == "" {
			out.branch = b
		}
		if c := strings.TrimSpace(stringField(typed, "commit")); c != "" && out.commit == "" {
			out.commit = c
		}
		for _, key := range []string{"isError", "is_error"} {
			if b, ok := typed[key].(bool); ok && b {
				out.status = "failed"
			}
		}
		if errVal, exists := typed["error"]; exists && errVal != nil {
			if errText := resultErrorText(errVal); errText != "" {
				if out.errorText == "" {
					out.errorText = errText
				}
				if out.status == "completed" {
					out.status = "failed"
				}
			}
		}
		if _, hasStdout := typed["stdout"]; hasStdout {
			before := out.text
			appendResultText(out, extractResultText(typed["stdout"]))
			appendResultText(out, extractResultText(typed["stderr"]))
			if out.text != before {
				return
			}
		}
		if _, hasStderr := typed["stderr"]; hasStderr {
			before := out.text
			appendResultText(out, extractResultText(typed["stderr"]))
			if out.text != before {
				return
			}
		}
		if out.mcp && typed["content"] != nil {
			if code := extractResultText(typed["code"]); code != "" {
				appendResultText(out, "code="+code)
			}
			if message := stringField(typed, "message"); message != "" && extractResultText(typed["content"]) != "" {
				appendResultText(out, "message="+message)
			}
		}
		for _, key := range []string{"aggregated_output", "output", "content", "text", "structuredContent"} {
			if val, ok := typed[key]; ok && val != nil {
				if text := extractResultText(val); text != "" {
					appendResultText(out, text)
					return
				}
				if key == "structuredContent" {
					if encoded, err := json.Marshal(val); err == nil {
						appendResultText(out, string(encoded))
						return
					}
				}
			}
		}
		for _, key := range []string{"message", "result", "data"} {
			if val, ok := typed[key]; ok && val != nil {
				before := out.text
				parseToolResultValue(val, out, depth+1)
				if out.text != before {
					return
				}
			}
		}
	}
}

func parseResultBlock(block any, out *normalizedToolResult, depth int) {
	switch typed := block.(type) {
	case string:
		appendResultText(out, typed)
	case map[string]any:
		blockType := strings.ToLower(strings.TrimSpace(stringField(typed, "type")))
		if blockType != "" && blockType != "text" && blockType != "input_text" && blockType != "output_text" && blockType != "message" {
			parseToolResultValue(typed, out, depth+1)
			return
		}
		if text := extractResultText(typed["text"]); text != "" {
			appendResultText(out, text)
			return
		}
		parseToolResultValue(typed, out, depth+1)
	default:
		parseToolResultValue(typed, out, depth+1)
	}
}

func structuredResultValue(v any) bool {
	switch typed := v.(type) {
	case map[string]any:
		for key := range typed {
			if structuredResultKeys[key] {
				return true
			}
		}
	case []any:
		for _, elem := range typed {
			if m, ok := elem.(map[string]any); ok {
				if _, hasText := m["text"]; hasText {
					return true
				}
			}
		}
	}
	return false
}

func extractResultText(v any) string {
	switch typed := v.(type) {
	case nil:
		return ""
	case string:
		return typed
	case json.Number:
		return typed.String()
	case bool:
		if typed {
			return "true"
		}
		return "false"
	case []any:
		var parts []string
		for _, elem := range typed {
			text := extractResultText(elem)
			if strings.TrimSpace(text) != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		blockType := strings.ToLower(strings.TrimSpace(stringField(typed, "type")))
		if blockType != "" && blockType != "text" && blockType != "input_text" && blockType != "output_text" && blockType != "message" {
			return ""
		}
		if text := extractResultText(typed["text"]); text != "" {
			return text
		}
		if text := extractResultText(typed["content"]); text != "" {
			return text
		}
		if text := extractResultText(typed["output"]); text != "" {
			return text
		}
		return ""
	default:
		encoded, _ := json.Marshal(typed)
		return string(encoded)
	}
}

func appendResultText(out *normalizedToolResult, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if out.text != "" {
		out.text += "\n"
	}
	out.text += text
}

func resultErrorText(v any) string {
	switch typed := v.(type) {
	case string:
		return strings.TrimSpace(typed)
	case map[string]any:
		if text := strings.TrimSpace(stringField(typed, "message", "reason", "description", "text")); text != "" {
			return text
		}
		if name := strings.TrimSpace(stringField(typed, "name", "code")); name != "" {
			return name
		}
		encoded, _ := json.Marshal(typed)
		return string(encoded)
	case []any:
		var parts []string
		for _, elem := range typed {
			if text := resultErrorText(elem); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "; ")
	default:
		return ""
	}
}

func inputSummary(input map[string]any) string {
	if len(input) == 0 {
		return ""
	}
	encoded, err := json.Marshal(RedactValue(input))
	if err != nil {
		return ""
	}
	return TruncateHeadTail(string(encoded), ExecutionFieldMaxRunes)
}

func extractExecutionItems(ev ToolEvent, allowWrap bool) []ExecutionItem {
	input := ev.ToolInput
	if input == nil {
		input = map[string]any{}
	}
	name := strings.ToLower(strings.TrimSpace(ev.ToolName))
	cwd := ev.CWD
	res := normalizeToolResult(ev)
	if isOwnMemoryToolName(ev.ToolName) {
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{
			Type: "tool", Tool: TruncateRunes(ev.ToolName, 120), Status: res.status,
			Input: inputSummary(input),
		})}
	}
	if allowWrap {
		wrapped := wrappedToolEvents(ev, input)
		items := make([]ExecutionItem, 0, 1)
		for _, wrappedEvent := range wrapped {
			items = append(items, extractExecutionItems(wrappedEvent, false)...)
		}
		if len(items) > 0 {
			return items
		}
	}
	path := NormalizeRelativePath(cwd, stringField(input, "file_path", "filePath", "path", "target_file", "absolute_path"))
	paths := stringSliceField(input, "paths", "files", "file_paths")
	for i := range paths {
		paths[i] = NormalizeRelativePath(cwd, paths[i])
	}
	joinPath := strings.ToLower(strings.TrimSpace(path))

	switch {
	case name == "read" || name == "read_file" || name == "view_file" || name == "readfile" || name == "cat" || name == "read_text_file":
		if joinPath == "" && len(paths) == 0 {
			return nil
		}
		return []ExecutionItem{readExecutionItem(path, paths, res)}
	case name == "grep" || name == "glob" || name == "search" || name == "find" || name == "web_search" || name == "websearch" || name == "tavily_search":
		return []ExecutionItem{searchExecutionItem(name, input, paths, res)}
	case name == "edit" || name == "multiedit" || name == "edit_file" || name == "replace_in_file":
		return editExecutionItems(cwd, path, input, res)
	case name == "write" || name == "write_file" || name == "create_file" || name == "create":
		return createExecutionItems(cwd, path, input, res)
	case name == "delete" || name == "delete_file" || name == "remove_file":
		if path == "" {
			return nil
		}
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{Type: "delete", Path: path, Status: res.status, Error: resultError(res)})}
	case name == "move" || name == "move_file" || name == "rename":
		from := NormalizeRelativePath(cwd, stringField(input, "from_path", "from", "source"))
		to := NormalizeRelativePath(cwd, stringField(input, "to_path", "to", "destination"))
		if from == "" || to == "" {
			return nil
		}
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{
			Type: "move", FromPath: from, ToPath: to, Status: res.status,
			Added: intField(input, "added", "lines_added"), Removed: intField(input, "removed", "lines_removed"),
			Symbols: stringSliceField(input, "symbols"), Diff: stringField(input, "diff", "patch"),
			Error: resultError(res),
		})}
	case isShellTool(name):
		return shellExecutionItems(ev, input, res)
	case name == "web_fetch" || name == "webfetch" || name == "fetch":
		u := stringField(input, "url")
		if u == "" {
			return nil
		}
		if !isSafeHTTPURL(u) {
			return nil
		}
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{Type: "web_search", URLs: []string{u}, Status: res.status, Error: resultError(res), Output: res.text})}
	case name == "apply_patch" || name == "applypatch" || name == "patch":
		return applyPatchExecutionItems(cwd, input, res)
	case name == "task" || name == "subagent" || name == "agent" || name == "dispatch_agent" || name == "spawn_agent":
		return subagentExecutionItems(input, res)
	default:
		return fallbackExecutionItems(ev, input, res)
	}
}

func readExecutionItem(path string, paths []string, res normalizedToolResult) ExecutionItem {
	item := ExecutionItem{Type: "read", Path: path, Status: res.status, Output: res.text}
	if len(paths) > 0 {
		item.Paths = paths
	}
	if executionFailed(ExecutionItem{Status: res.status, Error: res.errorText}) {
		item.Error = firstNonEmpty(res.errorText, TruncateHeadTail(res.text, FailureOutputMaxRunes))
	}
	return RedactExecutionItem(item)
}

func searchExecutionItem(name string, input map[string]any, paths []string, res normalizedToolResult) ExecutionItem {
	query := stringField(input, "query", "pattern", "q")
	queries := stringSliceField(input, "queries")
	if name == "web_search" || name == "websearch" || name == "tavily_search" {
		urls := stringSliceField(input, "urls")
		return RedactExecutionItem(ExecutionItem{
			Type: "web_search", Query: query, Queries: queries, URLs: urls,
			Status: res.status, Error: resultError(res), Output: res.text,
		})
	}
	item := ExecutionItem{
		Type: "search", Query: query, Queries: queries, Scope: name, Paths: paths,
		Status: res.status, Output: res.text,
	}
	if executionFailed(ExecutionItem{Status: res.status, Error: res.errorText}) {
		item.Error = firstNonEmpty(res.errorText, TruncateHeadTail(res.text, FailureOutputMaxRunes))
	}
	return RedactExecutionItem(item)
}

type editInput struct {
	path    string
	oldText string
	newText string
	added   *int
	removed *int
	symbols []string
	diff    string
}

func editExecutionItems(cwd, path string, input map[string]any, res normalizedToolResult) []ExecutionItem {
	var edits []editInput
	if rawEdits, ok := input["edits"].([]any); ok && len(rawEdits) > 0 {
		for _, raw := range rawEdits {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			p := NormalizeRelativePath(cwd, stringField(m, "file_path", "filePath", "path", "target_file", "absolute_path"))
			if p == "" {
				continue
			}
			edits = append(edits, editInput{
				path: p, oldText: stringField(m, "old_string", "oldText", "old_str", "search"),
				newText: stringField(m, "new_string", "newText", "new_str", "replace"),
				added:   intField(m, "added", "lines_added"), removed: intField(m, "removed", "lines_removed"),
				symbols: stringSliceField(m, "symbols"),
			})
		}
	}
	if len(edits) == 0 {
		if path == "" {
			return nil
		}
		edits = append(edits, editInput{
			path: path, oldText: stringField(input, "old_string", "oldText", "old_str", "oldText"),
			newText: stringField(input, "new_string", "newText", "new_str", "newText"),
			added:   intField(input, "added", "lines_added"), removed: intField(input, "removed", "lines_removed"),
			symbols: stringSliceField(input, "symbols"), diff: stringField(input, "diff", "patch"),
		})
	}
	byPath := map[string]*editInput{}
	var order []string
	for _, edit := range edits {
		existing := byPath[edit.path]
		if existing == nil {
			copied := edit
			byPath[edit.path] = &copied
			order = append(order, edit.path)
			continue
		}
		if existing.newText != "" || edit.newText != "" {
			if existing.newText != "" {
				existing.newText += "\n" + edit.newText
			} else {
				existing.newText = edit.newText
			}
		}
		if existing.oldText != "" && edit.oldText != "" {
			existing.oldText += "\n" + edit.oldText
		} else if edit.oldText != "" {
			existing.oldText = edit.oldText
		}
		existing.symbols = appendUniqueStrings(existing.symbols, edit.symbols...)
		if existing.diff == "" {
			existing.diff = edit.diff
		}
		if existing.added == nil {
			existing.added = edit.added
		}
		if existing.removed == nil {
			existing.removed = edit.removed
		}
	}
	items := make([]ExecutionItem, 0, len(order))
	for _, p := range order {
		edit := byPath[p]
		added := edit.added
		removed := edit.removed
		if added == nil && edit.newText != "" {
			count := lineCount(edit.newText)
			added = &count
		}
		if removed == nil && edit.oldText != "" {
			count := lineCount(edit.oldText)
			removed = &count
		}
		symbols := appendUniqueStrings(edit.symbols, extractSymbols(edit.newText)...)
		diff := edit.diff
		if diff == "" && (edit.oldText != "" || edit.newText != "") {
			diff = editDiff(edit.oldText, edit.newText)
		}
		item := ExecutionItem{
			Type: "edit", Path: p, Added: added, Removed: removed, Symbols: symbols, Diff: diff,
			Status: res.status, Error: resultError(res),
		}
		items = append(items, RedactExecutionItem(item))
	}
	return items
}

func createExecutionItems(cwd, path string, input map[string]any, res normalizedToolResult) []ExecutionItem {
	if path == "" {
		return nil
	}
	content := stringField(input, "content", "contents", "text", "new_string", "newText")
	added := intField(input, "added", "lines_added")
	if added == nil && content != "" {
		count := lineCount(content)
		added = &count
	}
	removed := intField(input, "removed", "lines_removed")
	symbols := appendUniqueStrings(stringSliceField(input, "symbols"), extractSymbols(content)...)
	diff := stringField(input, "diff", "patch")
	if diff == "" && content != "" {
		diff = createDiff(content)
	}
	return []ExecutionItem{RedactExecutionItem(ExecutionItem{
		Type: "create", Path: path, Added: added, Removed: removed, Symbols: symbols, Diff: diff,
		Status: res.status, Error: resultError(res),
	})}
}

// Recognize simple, read-only commands only. Preserve compound operations
// and redirects as evidence when their side effects are not known.
func readOnlyShellCommand(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if strings.HasPrefix(cmd, "cd ") {
		if dir, rest, ok := strings.Cut(cmd, "&&"); ok && !strings.ContainsAny(dir, ";&|<>$\n`") {
			cmd = strings.TrimSpace(rest)
		}
	}
	if strings.ContainsAny(cmd, ";&|<>$\n`") {
		return ""
	}
	args := strings.Fields(cmd)
	if len(args) == 0 {
		return ""
	}
	name := filepath.Base(args[0])
	switch name {
	case "cat", "head", "tail", "ls", "pwd", "wc", "grep", "rg":
		return name
	}
	return ""
}

func shellExecutionItems(ev ToolEvent, input map[string]any, res normalizedToolResult) []ExecutionItem {
	cmd := stringField(input, "command", "cmd")
	if cmd == "" {
		if raw := stringField(input, "raw", "input", "code"); raw != "" && isOwnMemoryCommand(raw) {
			return []ExecutionItem{RedactExecutionItem(ExecutionItem{
				Type: "tool", Tool: "ragflow-cli memory", Command: raw, Status: res.status,
			})}
		}
		if name := strings.TrimSpace(ev.ToolName); name != "" {
			return []ExecutionItem{RedactExecutionItem(ExecutionItem{
				Type: "tool", Tool: TruncateRunes(name, 120), Status: res.status,
				Input: inputSummary(input), Output: res.text, Error: resultError(res),
			})}
		}
		return nil
	}
	if isOwnMemoryCommand(cmd) {
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{
			Type: "tool", Tool: "ragflow-cli memory", Command: cmd, Status: res.status,
		})}
	}
	cmd = RedactText(cmd)
	errorText := resultError(res)
	output := res.text
	summary := TruncateHeadTail(RedactText(output), 200)
	item := ExecutionItem{
		Command: cmd, Status: res.status, ExitCode: res.exitCode,
		Error:   TruncateHeadTail(errorText, FailureOutputMaxRunes),
		Summary: summary, Output: output,
	}
	if readOnlyShellCommand(cmd) != "" {
		item.Type = "tool"
		item.Tool = ev.ToolName
		return []ExecutionItem{RedactExecutionItem(item)}
	}
	if action := extractGitAction(cmd); action != "" {
		item.Type = "git"
		item.Action = action
		item.Branch = res.branch
		item.Commit = res.commit
		return []ExecutionItem{finalizeShellItem(item, res)}
	}
	switch {
	case isTestCommand(cmd):
		item.Type = "test"
	case isBuildCommand(cmd):
		item.Type = "build"
	case isDependencyCommand(cmd):
		item.Type = "dependency"
	case res.status == "failed" && isEnvironmentIssue(cmd, res):
		item.Type = "env_issue"
	default:
		item.Type = "tool"
		item.Tool = firstNonEmpty(strings.TrimSpace(ev.ToolName), "shell")
		item.Input = inputSummary(input)
	}
	return []ExecutionItem{finalizeShellItem(item, res)}
}

func finalizeShellItem(item ExecutionItem, res normalizedToolResult) ExecutionItem {
	if item.Type == "test" || item.Type == "build" {
		item.FailedTests = extractFailedTests(res.text)
	}
	if item.Type == "test" || item.Type == "build" || item.Type == "dependency" || item.Type == "env_issue" || item.Type == "git" {
		if executionFailed(ExecutionItem{Status: item.Status, ExitCode: item.ExitCode, Error: item.Error}) && strings.TrimSpace(item.Error) == "" && strings.TrimSpace(item.Output) != "" {
			item.Error = TruncateHeadTail(RedactText(item.Output), 200)
		}
	}
	return RedactExecutionItem(item)
}

func resultError(res normalizedToolResult) string {
	if strings.TrimSpace(res.errorText) == "" {
		return ""
	}
	return TruncateHeadTail(RedactText(res.errorText), FailureOutputMaxRunes)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func subagentExecutionItems(input map[string]any, res normalizedToolResult) []ExecutionItem {
	item := ExecutionItem{
		Type:      "subagent",
		AgentType: stringField(input, "agent_type", "subagent_type", "type", "task_name"),
		Task:      TruncateHeadTail(RedactText(stringField(input, "task", "prompt", "description", "message")), 200),
		Status:    res.status,
		Summary:   TruncateHeadTail(RedactText(res.text), 300),
		Output:    res.text,
		Error:     resultError(res),
	}
	if item.AgentType == "" && item.Task == "" && item.Summary == "" {
		item.AgentType = "subagent"
	}
	return []ExecutionItem{RedactExecutionItem(item)}
}

func fallbackExecutionItems(ev ToolEvent, input map[string]any, res normalizedToolResult) []ExecutionItem {
	name := strings.TrimSpace(ev.ToolName)
	if name == "" {
		return nil
	}
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "mcp__") || strings.Contains(lower, "__") {
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{
			Type: "mcp", Tool: TruncateRunes(name, 120), Status: res.status,
			Input: inputSummary(input), Summary: TruncateHeadTail(RedactText(res.text), 300),
			Error: resultError(res), Output: res.text,
		})}
	}
	return []ExecutionItem{RedactExecutionItem(ExecutionItem{
		Type: "tool", Tool: TruncateRunes(name, 120), Status: res.status,
		Input: inputSummary(input), Output: res.text, Error: resultError(res),
	})}
}

func extractGitAction(cmd string) string {
	match := reGitCommand.FindStringSubmatch(cmd)
	if len(match) != 2 {
		return ""
	}
	return strings.ToLower(match[1])
}

func isTestCommand(lower string) bool {
	for _, marker := range []string{"go test", "pytest", "npm test", "cargo test", "test ./", "build.sh --test", "vitest", "jest "} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isBuildCommand(lower string) bool {
	for _, marker := range []string{"go build", "npm run build", "cargo build", "make ", "build.sh", "tsc ", "go vet"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isDependencyCommand(lower string) bool {
	for _, marker := range []string{"go get", "npm install", "go mod", "pip install", "uv ", "pnpm install", "yarn add", "go mod tidy"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func isEnvironmentIssue(cmd string, res normalizedToolResult) bool {
	text := strings.ToLower(cmd + "\n" + res.errorText + "\n" + res.text)
	for _, marker := range []string{"ld.lld", "command not found", "no such file", "permission denied", "not found", "cannot find", "executable file not found"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func lineCount(text string) int {
	text = strings.TrimSpace(text)
	if text == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

func editDiff(oldText, newText string) string {
	var parts []string
	for _, line := range strings.Split(strings.TrimRight(oldText, "\n"), "\n") {
		if line == "" && strings.TrimSpace(oldText) == "" {
			continue
		}
		parts = append(parts, "-"+line)
	}
	for _, line := range strings.Split(strings.TrimRight(newText, "\n"), "\n") {
		if line == "" && strings.TrimSpace(newText) == "" {
			continue
		}
		parts = append(parts, "+"+line)
	}
	return strings.Join(parts, "\n")
}

func createDiff(content string) string {
	var parts []string
	for _, line := range strings.Split(strings.TrimRight(content, "\n"), "\n") {
		parts = append(parts, "+"+line)
	}
	return strings.Join(parts, "\n")
}

func appendUniqueStrings(base []string, extra ...string) []string {
	seen := make(map[string]bool, len(base)+len(extra))
	out := make([]string, 0, len(base)+len(extra))
	for _, value := range append(append([]string(nil), base...), extra...) {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

var symbolPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^\s*func\s+(?:\([^)]*\)\s*)?([A-Za-z_][A-Za-z0-9_]*)`),
	regexp.MustCompile(`(?m)^\s*type\s+([A-Za-z_][A-Za-z0-9_]*)\s+(?:struct|interface|func|map|\[|[^{;]+$)`),
	regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:class|interface|enum)\s+([A-Za-z_][A-Za-z0-9_]*)`),
	regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:async\s+)?function\s+([A-Za-z_][A-Za-z0-9_]*)`),
	regexp.MustCompile(`(?m)^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_][A-Za-z0-9_]*)\s*=`),
	regexp.MustCompile(`(?m)^\s*(?:async\s+)?def\s+([A-Za-z_][A-Za-z0-9_]*)`),
}

func extractSymbols(text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, pattern := range symbolPatterns {
		for _, match := range pattern.FindAllStringSubmatch(text, -1) {
			if len(match) < 2 {
				continue
			}
			name := strings.TrimSpace(match[1])
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, name)
			if len(out) >= 12 {
				sort.Strings(out)
				return out
			}
		}
	}
	sort.Strings(out)
	return out
}

type patchFileChange struct {
	kind     string
	path     string
	moveTo   string
	added    int
	removed  int
	diffText []string
}

func applyPatchExecutionItems(cwd string, input map[string]any, res normalizedToolResult) []ExecutionItem {
	patch := extractPatchText(input)
	if strings.TrimSpace(patch) == "" {
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{
			Type: "tool", Tool: "apply_patch", Status: res.status, Input: inputSummary(input),
			Output: res.text, Error: resultError(res),
		})}
	}
	files := parsePatchFiles(patch)
	if len(files) == 0 {
		return []ExecutionItem{RedactExecutionItem(ExecutionItem{
			Type: "tool", Tool: "apply_patch", Status: res.status, Input: TruncateHeadTail(RedactText(patch), ExecutionFieldMaxRunes),
			Output: res.text, Error: resultError(res),
		})}
	}
	items := make([]ExecutionItem, 0, len(files))
	for _, change := range files {
		path := NormalizeRelativePath(cwd, change.path)
		moveTo := NormalizeRelativePath(cwd, change.moveTo)
		if path == "" && moveTo == "" {
			continue
		}
		added := change.added
		removed := change.removed
		item := ExecutionItem{
			Status: res.status, Error: resultError(res),
			Diff: strings.Join(change.diffText, "\n"),
		}
		switch change.kind {
		case "add":
			item.Type = "create"
			item.Path = path
			item.Added = &added
			item.Removed = &removed
		case "delete":
			item.Type = "delete"
			item.Path = path
		case "move":
			item.Type = "move"
			item.FromPath = path
			item.ToPath = moveTo
			item.Added = &added
			item.Removed = &removed
		default:
			item.Type = "edit"
			item.Path = path
			if moveTo != "" {
				item.Type = "move"
				item.FromPath = path
				item.ToPath = moveTo
			}
			item.Added = &added
			item.Removed = &removed
		}
		var addedLines []string
		for _, line := range change.diffText {
			if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
				addedLines = append(addedLines, strings.TrimPrefix(line, "+"))
			}
		}
		item.Symbols = extractSymbols(strings.Join(addedLines, "\n"))
		items = append(items, RedactExecutionItem(item))
	}
	if len(items) == 0 {
		return nil
	}
	return items
}

func extractPatchText(input map[string]any) string {
	for _, key := range []string{"input", "patch", "content", "diff", "raw"} {
		val, ok := input[key]
		if !ok {
			continue
		}
		switch typed := val.(type) {
		case string:
			if strings.TrimSpace(typed) != "" {
				return typed
			}
		case map[string]any:
			if text := extractPatchText(typed); text != "" {
				return text
			}
		}
	}
	return ""
}

func parsePatchFiles(patch string) []patchFileChange {
	trimmed := strings.TrimSpace(patch)
	if trimmed == "" {
		return nil
	}
	if strings.Contains(trimmed, "*** Begin Patch") || strings.Contains(trimmed, "*** Add File:") ||
		strings.Contains(trimmed, "*** Update File:") || strings.Contains(trimmed, "*** Delete File:") {
		return parseCodexPatch(trimmed)
	}
	return parseUnifiedPatch(trimmed)
}

func parseCodexPatch(patch string) []patchFileChange {
	var files []patchFileChange
	var current *patchFileChange
	flush := func() {
		if current != nil && (current.path != "" || current.moveTo != "") {
			files = append(files, *current)
		}
		current = nil
	}
	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "*** Add File: "):
			flush()
			current = &patchFileChange{kind: "add", path: strings.TrimSpace(strings.TrimPrefix(line, "*** Add File: "))}
		case strings.HasPrefix(line, "*** Update File: "):
			flush()
			current = &patchFileChange{kind: "update", path: strings.TrimSpace(strings.TrimPrefix(line, "*** Update File: "))}
		case strings.HasPrefix(line, "*** Delete File: "):
			flush()
			current = &patchFileChange{kind: "delete", path: strings.TrimSpace(strings.TrimPrefix(line, "*** Delete File: "))}
		case strings.HasPrefix(line, "*** Move to: "):
			if current != nil {
				current.moveTo = strings.TrimSpace(strings.TrimPrefix(line, "*** Move to: "))
				current.kind = "move"
			}
		case strings.HasPrefix(line, "*** End Patch"):
			flush()
		default:
			if current == nil {
				continue
			}
			if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
				current.added++
				current.diffText = append(current.diffText, line)
			} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
				current.removed++
				current.diffText = append(current.diffText, line)
			} else if strings.HasPrefix(line, "@@") || strings.HasPrefix(line, " ") {
				current.diffText = append(current.diffText, line)
			}
		}
	}
	flush()
	return files
}

func parseUnifiedPatch(patch string) []patchFileChange {
	var files []patchFileChange
	var current *patchFileChange
	var oldPath string
	flush := func() {
		if current != nil && current.path != "" {
			files = append(files, *current)
		}
		current = nil
		oldPath = ""
	}
	cleanDiffPath := func(raw string) string {
		raw = strings.TrimSpace(raw)
		if idx := strings.IndexByte(raw, '\t'); idx >= 0 {
			raw = raw[:idx]
		}
		raw = strings.TrimPrefix(raw, "a/")
		raw = strings.TrimPrefix(raw, "b/")
		return raw
	}
	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "--- "):
			oldPath = cleanDiffPath(strings.TrimPrefix(line, "--- "))
			if oldPath == "/dev/null" {
				oldPath = ""
			}
		case strings.HasPrefix(line, "+++ "):
			flush()
			newPath := cleanDiffPath(strings.TrimPrefix(line, "+++ "))
			kind := "update"
			path := oldPath
			if newPath == "/dev/null" {
				kind = "delete"
				newPath = ""
			} else if oldPath == "" {
				kind = "add"
				path = newPath
			} else {
				path = newPath
			}
			current = &patchFileChange{kind: kind, path: path}
		default:
			if current == nil {
				continue
			}
			if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
				current.added++
				current.diffText = append(current.diffText, line)
			} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
				current.removed++
				current.diffText = append(current.diffText, line)
			} else if strings.HasPrefix(line, "@@") || strings.HasPrefix(line, " ") {
				current.diffText = append(current.diffText, line)
			}
		}
	}
	flush()
	return files
}

var reWrappedToolCall = regexp.MustCompile(`tools\.([A-Za-z0-9_]+)\s*\(`)

func wrappedToolEvents(ev ToolEvent, input map[string]any) []ToolEvent {
	raw := stringField(input, "input", "code", "script", "raw")
	if strings.TrimSpace(raw) == "" || !strings.Contains(raw, "tools.") {
		return nil
	}
	matches := reWrappedToolCall.FindAllStringSubmatchIndex(raw, -1)
	var out []ToolEvent
	for _, match := range matches {
		if len(match) < 4 {
			continue
		}
		name := strings.ToLower(raw[match[2]:match[3]])
		if name != "exec_command" && name != "apply_patch" {
			continue
		}
		args := wrappedCallArguments(raw[match[1]:])
		if args == "" {
			continue
		}
		callInput := map[string]any{}
		if name == "apply_patch" {
			if text := extractWrappedPatch(args); text != "" {
				callInput["input"] = text
			}
		} else {
			if cmd := extractWrappedStringValue(args, "cmd", "command"); cmd != "" {
				callInput["command"] = cmd
			}
		}
		if len(callInput) == 0 {
			continue
		}
		out = append(out, ToolEvent{
			Host: ev.Host, CWD: ev.CWD, ToolName: name, ToolInput: callInput,
			ToolResult: ev.ToolResult, IsError: ev.IsError, ResultMissing: ev.ResultMissing,
		})
	}
	if len(out) != 1 {
		return nil
	}
	return out
}

func wrappedCallArguments(afterOpenParen string) string {
	if afterOpenParen == "" {
		return ""
	}
	depth := 1
	var quote byte
	escaped := false
	start := 0
	for i := 0; i < len(afterOpenParen); i++ {
		ch := afterOpenParen[i]
		if quote != 0 {
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'', '`':
			quote = ch
		case '(', '{', '[':
			depth++
		case ')', '}', ']':
			depth--
			if depth == 0 {
				return afterOpenParen[start:i]
			}
		}
	}
	if depth == 1 {
		return afterOpenParen[start:]
	}
	return ""
}

func extractWrappedStringValue(args string, keys ...string) string {
	for _, key := range keys {
		pattern := regexp.MustCompile(`(?s)(?:^|[{,\s])` + regexp.QuoteMeta(key) + `\s*:\s*`)
		loc := pattern.FindStringIndex(args)
		if loc == nil {
			continue
		}
		if value := decodeWrappedLiteral(args[loc[1]:]); value != "" {
			return value
		}
	}
	return ""
}

func extractWrappedPatch(args string) string {
	if value := extractWrappedStringValue(args, "input", "patch", "content", "diff"); value != "" {
		return value
	}
	trimmed := strings.TrimSpace(args)
	if strings.HasPrefix(trimmed, "{") {
		return ""
	}
	return decodeWrappedLiteral(args)
}

func decodeWrappedLiteral(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	quote := text[0]
	if quote != '"' && quote != '\'' && quote != '`' {
		return ""
	}
	var buf strings.Builder
	escaped := false
	for i := 1; i < len(text); i++ {
		ch := text[i]
		if escaped {
			switch ch {
			case 'n':
				buf.WriteByte('\n')
			case 't':
				buf.WriteByte('\t')
			case 'r':
				buf.WriteByte('\r')
			default:
				buf.WriteByte(ch)
			}
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		if ch == quote {
			value := buf.String()
			if quote == '"' {
				var decoded string
				if json.Unmarshal([]byte(text[:i+1]), &decoded) == nil {
					return decoded
				}
			}
			return value
		}
		buf.WriteByte(ch)
	}
	value := buf.String()
	if quote == '"' {
		var decoded string
		if json.Unmarshal([]byte(text), &decoded) == nil {
			return decoded
		}
	}
	return value
}
