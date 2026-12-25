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
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	FailureOutputMaxRunes  = 512
	ExecutionFieldMaxRunes = 512
)

var allowedExecutionFields = map[string]map[string]bool{
	"read":          {"path": true, "paths": true, "status": true, "error": true, "summary": true, "output": true},
	"search":        {"query": true, "queries": true, "scope": true, "paths": true, "status": true, "error": true, "summary": true, "output": true},
	"edit":          {"path": true, "added": true, "removed": true, "symbols": true, "status": true, "diff": true, "error": true, "repeat_count": true},
	"create":        {"path": true, "added": true, "removed": true, "symbols": true, "status": true, "diff": true, "error": true, "repeat_count": true},
	"delete":        {"path": true, "status": true, "error": true, "repeat_count": true},
	"move":          {"from_path": true, "to_path": true, "added": true, "removed": true, "symbols": true, "status": true, "diff": true, "error": true, "repeat_count": true},
	"build":         {"command": true, "status": true, "exit_code": true, "error": true, "failed_tests": true, "summary": true, "output": true, "repeat_count": true},
	"test":          {"command": true, "status": true, "exit_code": true, "error": true, "failed_tests": true, "summary": true, "output": true, "repeat_count": true},
	"git":           {"action": true, "command": true, "branch": true, "commit": true, "status": true, "exit_code": true, "error": true, "summary": true, "output": true, "repeat_count": true},
	"dependency":    {"command": true, "status": true, "exit_code": true, "error": true, "summary": true, "output": true, "repeat_count": true},
	"env_issue":     {"command": true, "status": true, "exit_code": true, "error": true, "summary": true, "output": true, "repeat_count": true},
	"web_search":    {"query": true, "queries": true, "urls": true, "status": true, "error": true, "output": true, "repeat_count": true},
	"mcp":           {"tool": true, "status": true, "summary": true, "error": true, "output": true, "input": true, "repeat_count": true},
	"subagent":      {"task": true, "agent_type": true, "status": true, "summary": true, "output": true, "error": true, "repeat_count": true},
	"user_decision": {"question": true, "decision": true},
	"tool":          {"tool": true, "command": true, "exit_code": true, "status": true, "summary": true, "error": true, "output": true, "input": true, "repeat_count": true},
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
		"input": item.Input != "", "diff": item.Diff != "",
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
		item.Output, item.Input, item.Diff, item.Tool, item.Task, item.AgentType, item.Question, item.Decision,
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
	if utf8.RuneCountInString(item.Input) > ExecutionFieldMaxRunes {
		return InvalidArgument(fmt.Sprintf("%s: input exceeds %d Unicode code points", prefix, ExecutionFieldMaxRunes))
	}
	if utf8.RuneCountInString(item.Diff) > ExecutionFieldMaxRunes {
		return InvalidArgument(fmt.Sprintf("%s: diff exceeds %d Unicode code points", prefix, ExecutionFieldMaxRunes))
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

// IncludeExecutionInFacts keeps durable choices, successful edits, builds,
// tests, commits, blocking environment failures and bounded reports. Normal
// successful reads/searches and explicit anomalies follow the same boundary:
// normal reads and no-match searches stay Raw-only, while failures and explicit
// errors stay in Facts. Unknown tools are low-priority Facts evidence (they are
// never classified as builds), and RAGFlow's own recall/read-record calls are
// Raw-only in both current and historical contexts.
func IncludeExecutionInFacts(item ExecutionItem) bool {
	if IsSelfMemoryRecall(item) {
		return false
	}
	failed := executionFailed(item)
	switch item.Type {
	case "edit", "create", "delete", "move":
		return !failed && executionSucceeded(item.Status)
	case "build", "test", "dependency", "user_decision":
		return true
	case "git":
		return failed || factsGitActions[strings.ToLower(strings.TrimSpace(item.Action))]
	case "env_issue":
		status := strings.ToLower(strings.TrimSpace(item.Status))
		return strings.TrimSpace(item.Error) != "" || status == "failed" || status == "error"
	case "read", "search", "web_search":
		return failed
	case "tool":
		if isShellTool(item.Tool) && readOnlyShellCommand(item.Command) != "" {
			return item.Status != "no_match" && failed
		}
		return true
	case "mcp", "subagent":
		return true
	default:
		return false
	}
}

func executionFailed(item ExecutionItem) bool {
	status := strings.ToLower(strings.TrimSpace(item.Status))
	switch status {
	case "failed", "failure", "error", "errored", "denied", "blocked", "timeout", "timed_out":
		return true
	}
	if item.ExitCode != nil && *item.ExitCode != 0 {
		return true
	}
	return strings.TrimSpace(item.Error) != ""
}

func executionSucceeded(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "", "completed", "complete", "success", "succeeded", "applied", "ok", "done":
		return true
	default:
		return false
	}
}

// IsSelfMemoryRecall reports whether an execution item is RAGFlow's own
// recall/read-record CLI or MCP call. Raw keeps its invocation and status; Facts
// never includes its response or the call itself.
func IsSelfMemoryRecall(item ExecutionItem) bool {
	return isOwnMemoryToolName(item.Tool) || isOwnMemoryCommand(item.Command)
}

func isOwnMemoryToolName(name string) bool {
	name = strings.ToLower(strings.TrimSpace(name))
	return IsDesktopMemoryTool(strings.TrimPrefix(name, "mcp__ragflow__"))
}

// Keep quoted arguments together so searches for CLI examples are not calls.
var commandWords = regexp.MustCompile(`"[^"]*"|'[^']*'|[;&|\n]+|[^\s;&|"']+`)

func isOwnMemoryCommand(text string) bool {
	if !strings.Contains(text, "ragflow") {
		return false
	}
	position := 0
	for _, token := range commandWords.FindAllString(text, -1) {
		if strings.ContainsAny(token[:1], ";&|\n") {
			position = 0
			continue
		}
		word := strings.Trim(token, "'\"")
		switch position {
		case 0:
			if word == "env" || word == "command" || strings.Contains(word, "=") {
				continue
			}
			base := strings.TrimSuffix(word[strings.LastIndexAny(word, "/\\")+1:], ".exe")
			if base != "ragflow-cli" && base != "ragflow-desktop-cli" {
				position = -1
				continue
			}
			position++
		case 1:
			if word != "memory" {
				position = -1
				continue
			}
			position++
		case 2:
			switch word {
			case "search-facts", "search-messages", "read-record":
				return true
			}
			position = -1
		}
	}
	return false
}

func singleLine(s string) string {
	s = strings.ReplaceAll(s, "\r\n", `\n`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	s = strings.ReplaceAll(s, "\r", `\n`)
	return s
}

// RenderExecutionLine renders one evidence item deterministically.
func RenderExecutionLine(item ExecutionItem) string {
	if IsSelfMemoryRecall(item) {
		item.Output = ""
		item.Summary = ""
		item.Error = ""
		item.Diff = ""
		item.FailedTests = nil
	}
	var parts []string
	switch item.Type {
	case "read":
		paths := item.Paths
		if len(paths) == 0 && item.Path != "" {
			paths = []string{item.Path}
		}
		parts = append(parts, singleLine(strings.Join(paths, ", ")))
		if item.Status != "" {
			parts = append(parts, "status: "+singleLine(item.Status))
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
		if item.Status != "" {
			parts = append(parts, "status: "+singleLine(item.Status))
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
	case "edit", "create":
		s := singleLine(item.Path)
		if item.Status != "" {
			s += " (" + singleLine(item.Status) + ")"
		}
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
		if item.Diff != "" {
			parts = append(parts, "diff: "+singleLine(item.Diff))
		}
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
	case "delete":
		s := singleLine(item.Path)
		if item.Status != "" {
			s += " (" + singleLine(item.Status) + ")"
		}
		parts = append(parts, s)
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
	case "move":
		s := singleLine(item.FromPath) + " -> " + singleLine(item.ToPath)
		if item.Status != "" {
			s += " (" + singleLine(item.Status) + ")"
		}
		parts = append(parts, s)
		if item.Added != nil || item.Removed != nil {
			added, removed := 0, 0
			if item.Added != nil {
				added = *item.Added
			}
			if item.Removed != nil {
				removed = *item.Removed
			}
			parts = append(parts, fmt.Sprintf("+%d/-%d", added, removed))
		}
		if len(item.Symbols) > 0 {
			parts = append(parts, "symbols: "+singleLine(strings.Join(item.Symbols, ", ")))
		}
		if item.Diff != "" {
			parts = append(parts, "diff: "+singleLine(item.Diff))
		}
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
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
		if item.Status != "" {
			parts = append(parts, "status: "+singleLine(item.Status))
		}
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
		if item.Output != "" {
			parts = append(parts, "output: "+singleLine(item.Output))
		}
	case "mcp":
		parts = append(parts, "MCP "+singleLine(item.Tool)+" ("+singleLine(item.Status)+")")
		if item.Input != "" {
			parts = append(parts, "input: "+singleLine(item.Input))
		}
		if item.Summary != "" {
			parts = append(parts, "reported result: "+singleLine(item.Summary))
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
		parts = append(parts, label+" report ("+singleLine(item.Status)+")")
		if item.Task != "" {
			parts = append(parts, "task: "+singleLine(item.Task))
		}
		if item.Summary != "" {
			parts = append(parts, "reported result: "+singleLine(item.Summary))
		}
		if item.Output != "" {
			parts = append(parts, "reported evidence: "+singleLine(item.Output))
		}
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
	case "user_decision":
		if item.Question != "" {
			parts = append(parts, "question: "+singleLine(item.Question))
		}
		parts = append(parts, "decision: "+singleLine(item.Decision))
	case "tool":
		parts = append(parts, singleLine(item.Tool)+" ("+singleLine(item.Status)+")")
		if item.Command != "" {
			parts = append(parts, "cmd: "+singleLine(item.Command))
		}
		if item.Input != "" {
			parts = append(parts, "input: "+singleLine(item.Input))
		}
		if item.Summary != "" {
			parts = append(parts, "summary: "+singleLine(item.Summary))
		}
		if item.Error != "" {
			parts = append(parts, "error: "+singleLine(item.Error))
		}
		if item.Output != "" {
			parts = append(parts, "output: "+singleLine(item.Output))
		}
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
	Host          string
	CWD           string
	ToolName      string
	ToolInput     map[string]any
	ToolResult    any
	IsError       bool
	ResultMissing bool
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

// ExtractExecution builds deterministic execution items from one host tool
// event. It never reads transcripts and never retains raw binary payloads.
func ExtractExecution(ev ToolEvent) []ExecutionItem {
	return extractExecutionItems(ev, true)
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

// CompactExecution redacts and bounds a turn's Raw execution items. It keeps
// repeated real attempts intact (retry compression belongs to the Facts input),
// and drops from the oldest end so a long turn still ends with its final
// verification.
func CompactExecution(items []ExecutionItem, maxItems int) ([]ExecutionItem, int) {
	if maxItems <= 0 {
		maxItems = 200
	}
	var out []ExecutionItem
	for _, item := range items {
		out = append(out, RedactExecutionItem(item))
	}
	omitted := 0
	if len(out) > maxItems {
		omitted = len(out) - maxItems
		out = out[omitted:]
	}
	return out, omitted
}

// EstimateTurnRunes measures the redacted rendered turn size used by the batch
// soft character threshold.
func EstimateTurnRunes(t Turn) int {
	return utf8.RuneCountInString(RenderTranscript([]Turn{t}))
}
