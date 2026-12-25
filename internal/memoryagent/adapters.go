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
	"strings"
	"time"
)

// Canonical event names consumed by the local queue.
const (
	EventSessionStart  = "SessionStart"
	EventUserPrompt    = "UserPromptSubmit"
	EventPreTool       = "PreToolUse"
	EventPostTool      = "PostToolUse"
	EventStop          = "Stop"
	EventInterrupt     = "Interrupt"
	EventSessionEnd    = "SessionEnd"
	EventPreCompact    = "PreCompact"
	EventPostCompact   = "PostCompact"
	EventSubagentStart = "SubagentStart"
	EventSubagentStop  = "SubagentStop"
)

// Event is the host-independent hook event. Every field is derived from the
// host's native event stream; transcript_path is deliberately absent and never
// read.
type Event struct {
	Host                 string         `json:"host"`
	HookEventName        string         `json:"hook_event_name"`
	SessionID            string         `json:"session_id"`
	TurnID               string         `json:"turn_id,omitempty"`
	CWD                  string         `json:"cwd,omitempty"`
	Timestamp            string         `json:"timestamp,omitempty"`
	Source               string         `json:"source,omitempty"`
	Trigger              string         `json:"trigger,omitempty"`
	Reason               string         `json:"reason,omitempty"`
	Prompt               string         `json:"prompt,omitempty"`
	ToolName             string         `json:"tool_name,omitempty"`
	ToolUseID            string         `json:"tool_use_id,omitempty"`
	ToolInput            map[string]any `json:"tool_input,omitempty"`
	ToolResponse         any            `json:"tool_response,omitempty"`
	LastAssistantMessage string         `json:"last_assistant_message,omitempty"`
	Progress             []string       `json:"progress,omitempty"`
	IsError              bool           `json:"is_error,omitempty"`
	AgentID              string         `json:"agent_id,omitempty"`
	AgentType            string         `json:"agent_type,omitempty"`
	Attachments          []Attachment   `json:"attachments,omitempty"`
	EventSeq             int            `json:"event_seq,omitempty"`
	Interrupted          bool           `json:"interrupted,omitempty"`
}

// HostCapabilities documents each adapter's native integration source and
// known differences. It is surfaced by `memory status`.
type HostCapabilities struct {
	Host               string   `json:"host"`
	Integration        string   `json:"integration"`
	InstallTarget      string   `json:"install_target"`
	NativeEvents       []string `json:"native_events"`
	TurnIdentity       string   `json:"turn_identity"`
	VerifiedInThisTree string   `json:"verified_in_this_tree"`
	KnownLimitations   []string `json:"known_limitations,omitempty"`
	ProtocolSource     string   `json:"protocol_source,omitempty"`
}

func HostCapabilitiesFor(host string) HostCapabilities {
	switch host {
	case HostCodex:
		return HostCapabilities{
			Host:               HostCodex,
			Integration:        "native command hooks in $CODEX_HOME/hooks.json (~/.codex/hooks.json)",
			InstallTarget:      "~/.codex/hooks.json",
			NativeEvents:       []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop", "Interrupt", "SessionEnd", "PreCompact", "PostCompact", "SubagentStart", "SubagentStop"},
			TurnIdentity:       "turn_id when supplied; otherwise stable per-session sequence with active-turn dedup",
			VerifiedInThisTree: "offline adapter samples and queue tests only; not run against a real Codex host",
			KnownLimitations:   []string{"Missing turn_id cannot be deduplicated across arbitrary reordering; such turns are marked incomplete when ambiguous."},
		}
	case HostDSH:
		return HostCapabilities{
			Host:               HostDSH,
			Integration:        "native Cordis/DSH plugin listening to session/event and agent/pre-step",
			InstallTarget:      "plugins/dsh-ragflow-memory (wire into the DSH profile; setup stages a cordis patch)",
			NativeEvents:       []string{"session/created", "turn/start", "user/message", "assistant/message", "tool/call", "tool/result", "turn/end", "compaction/start", "compaction/end", "session/disposed", "agent/pre-step"},
			TurnIdentity:       "DSH turn number carried as turn_id; step-level events attach to the active turn",
			VerifiedInThisTree: "offline native event samples and JS digest tests only; not run against a live DSH host",
			KnownLimitations:   []string{"A turn with multiple steps shares one captured turn; only final assistant text blocks are retained (hidden reasoning is excluded)."},
		}
	case HostWorkBuddy:
		return HostCapabilities{
			Host:               HostWorkBuddy,
			Integration:        "WorkBuddy desktop command hooks in ~/.workbuddy/settings.json (Claude-style hooks map)",
			InstallTarget:      "~/.workbuddy/settings.json",
			NativeEvents:       []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "Stop", "SessionEnd", "PreCompact", "PostCompact"},
			TurnIdentity:       "generation_id when supplied; messageId and traceId are never substituted",
			VerifiedInThisTree: "offline adapter samples only; WorkBuddy desktop runtime protocol is not verified on a real host",
			KnownLimitations: []string{
				"WorkBuddy desktop protocol differs from CodeBuddy CLI: settings live in ~/.workbuddy/settings.json and generation_id is optional; missing generation_id falls back to stable prompt dedup.",
				"Unverified on a real desktop host: which CLI hook events are emitted (especially PreCompact/PostCompact/SessionEnd), agent_id/agent_type/interrupt fields, and hookSpecificOutput reminder support.",
				"SubagentStart/SubagentStop are not registered in WorkBuddy settings because desktop subagent hook events are not verified; if a host emits them through the CLI hook path the queue already handles task/evidence/result attachment.",
				"Verified fields come from the public WorkBuddy/CodeBuddy hook reference: session_id, optional generation_id (never replaced by messageId/traceId), cwd, hook_event_name, tool_name/tool_input/tool_response, prompt and last_assistant_message. transcript_path is ignored and never read.",
			},
			ProtocolSource: "https://www.workbuddy.ai/docs/zh/cli/hooks and https://www.workbuddy.ai/docs/cli/hooks",
		}
	}
	return HostCapabilities{Host: host}
}

// NormalizeHostEvent decodes and normalizes one raw host event.
func NormalizeHostEvent(host string, raw []byte) (*Event, *Error) {
	canonical, err := NormalizeHost(host)
	if err != nil {
		return nil, err
	}
	switch canonical {
	case HostCodex:
		return normalizeCodex(raw)
	case HostDSH:
		return normalizeDSH(raw)
	case HostWorkBuddy:
		return normalizeWorkBuddy(raw)
	default:
		return nil, InvalidArgument("unsupported host")
	}
}

func decodeObject(raw []byte) (map[string]any, *Error) {
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, InvalidArgument("invalid hook JSON event: " + err.Error())
	}
	if m == nil {
		return nil, InvalidArgument("hook JSON event must be an object")
	}
	return m, nil
}

func normalizeCodex(raw []byte) (*Event, *Error) {
	m, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	eventName, _ := m["hook_event_name"].(string)
	return normalizeClaudeStyle(m, HostCodex, eventName, false)
}

func normalizeWorkBuddy(raw []byte) (*Event, *Error) {
	m, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	eventName, _ := m["hook_event_name"].(string)
	return normalizeClaudeStyle(m, HostWorkBuddy, eventName, true)
}

// normalizeClaudeStyle handles Codex and WorkBuddy hook payloads. They share
// the hook_event_name envelope but are kept as distinct adapters because
// WorkBuddy carries generation_id and its desktop settings surface differs from
// CodeBuddy CLI.
func normalizeClaudeStyle(m map[string]any, host, eventName string, workBuddy bool) (*Event, *Error) {
	mapped, ok := mapHookEventName(eventName)
	if !ok {
		return nil, InvalidArgument(fmt.Sprintf("unsupported %s hook_event_name %q", host, eventName))
	}
	ev := &Event{Host: host, HookEventName: mapped}
	ev.SessionID = firstString(m, "session_id", "sessionId")
	ev.CWD = firstString(m, "cwd", "workspace_cwd", "workspaceCwd")
	ev.Timestamp = firstString(m, "timestamp", "created_at", "createdAt")
	ev.Source = firstString(m, "source")
	ev.Trigger = firstString(m, "trigger")
	ev.Reason = firstString(m, "reason")
	ev.Prompt = firstString(m, "prompt")
	ev.ToolName = firstString(m, "tool_name", "toolName")
	ev.ToolUseID = firstString(m, "tool_use_id", "toolUseId", "call_id", "callId")
	ev.LastAssistantMessage = firstString(m, "last_assistant_message", "lastAssistantMessage")
	ev.Progress = stringSlice(m["progress"])
	ev.AgentID = firstString(m, "agent_id", "agentId")
	ev.AgentType = firstString(m, "agent_type", "agentType")
	ev.Interrupted = boolField(m, "interrupted")
	ev.EventSeq = intFromAny(m["event_seq"])
	if ev.TurnID == "" {
		if workBuddy {
			ev.TurnID = strings.TrimSpace(firstString(m, "generation_id", "generationId"))
			if ev.TurnID == "" {
				// WorkBuddy docs explicitly forbid substituting messageId or traceId.
				ev.TurnID = ""
			}
		} else {
			ev.TurnID = firstString(m, "turn_id", "turnId")
		}
	}
	// transcript_path is intentionally ignored; no path is ever opened.
	ev.ToolInput = decodeToolInput(m["tool_input"])
	if v, ok := m["tool_response"]; ok {
		ev.ToolResponse = v
	}
	if errText := firstString(m, "error", "error_message"); errText != "" {
		if resp, ok := ev.ToolResponse.(map[string]any); ok {
			if _, exists := resp["error"]; !exists {
				resp["error"] = errText
			}
		} else if ev.ToolResponse == nil {
			ev.ToolResponse = map[string]any{"error": errText}
		}
	}
	if isErr := boolFromAny(m["is_error"]); isErr != nil {
		ev.IsError = *isErr
	}
	if toolResponseIsError(ev.ToolResponse) {
		ev.IsError = true
	}
	ev.Attachments = extractAttachments(m)
	return ev, nil
}

// normalizeDSH accepts the normalized payload emitted by the native DSH
// plugin. The plugin digests turn/multi-step session events into these records
// and never reads a transcript file.
func normalizeDSH(raw []byte) (*Event, *Error) {
	m, err := decodeObject(raw)
	if err != nil {
		return nil, err
	}
	if h := firstString(m, "host"); h != "" && h != HostDSH {
		return nil, InvalidArgument("dsh adapter only accepts host=dsh records")
	}
	ev := &Event{Host: HostDSH}
	// Direct plugin record.
	if name := firstString(m, "hook_event_name"); name != "" {
		mapped, ok := mapHookEventName(name)
		if !ok {
			return nil, InvalidArgument(fmt.Sprintf("unsupported dsh hook_event_name %q", name))
		}
		ev.HookEventName = mapped
		ev.SessionID = firstString(m, "session_id", "sessionId")
		ev.TurnID = firstString(m, "turn_id", "turnId")
		ev.CWD = firstString(m, "cwd")
		ev.Timestamp = firstString(m, "timestamp")
		ev.Source = firstString(m, "source")
		ev.Trigger = firstString(m, "trigger")
		ev.Reason = firstString(m, "reason")
		ev.Prompt = firstString(m, "prompt")
		ev.ToolName = firstString(m, "tool_name")
		ev.ToolUseID = firstString(m, "tool_use_id")
		ev.ToolInput = decodeToolInput(m["tool_input"])
		ev.ToolResponse = m["tool_response"]
		ev.LastAssistantMessage = firstString(m, "last_assistant_message")
		ev.Progress = stringSlice(m["progress"])
		ev.AgentID = firstString(m, "agent_id")
		ev.AgentType = firstString(m, "agent_type")
		ev.Interrupted = boolField(m, "interrupted")
		ev.EventSeq = intFromAny(m["event_seq"])
		if isErr := boolFromAny(m["is_error"]); isErr != nil {
			ev.IsError = *isErr
		}
		if toolResponseIsError(ev.ToolResponse) {
			ev.IsError = true
		}
		ev.Attachments = extractAttachments(m)
		return ev, nil
	}

	// Raw DSH session event envelope: {session_id, cwd, event:{type,seq,time,data}}.
	native, ok := m["event"].(map[string]any)
	if !ok {
		return nil, InvalidArgument("dsh event requires hook_event_name or an event envelope")
	}
	ev.SessionID = firstString(m, "session_id", "sessionId")
	ev.CWD = firstString(m, "cwd")
	ev.EventSeq = intFromAny(native["seq"])
	if ts := intFromAny(native["time"]); ts > 0 {
		ev.Timestamp = time.UnixMilli(int64(ts)).Format(time.RFC3339Nano)
	}
	data, _ := native["data"].(map[string]any)
	eventType, _ := native["type"].(string)
	switch eventType {
	case "session/created":
		ev.HookEventName = EventSessionStart
		ev.Source = firstString(data, "source")
	case "session/disposed":
		ev.HookEventName = EventSessionEnd
	case "turn/start":
		if data != nil {
			ev.TurnID = fmt.Sprint(data["turn"])
		}
		ev.HookEventName = "" // boundary only; queue derives turn identity from events
		return nil, InvalidArgument("dsh turn/start is a boundary marker without a capturable payload")
	case "user/message":
		ev.HookEventName = EventUserPrompt
		source, _ := data["source"].(map[string]any)
		if source != nil {
			if kind, _ := source["kind"].(string); kind != "" && kind != "user" {
				return nil, InvalidArgument("dsh non-user injected message is not a human prompt")
			}
		}
		ev.Prompt = contentText(data["content"])
		ev.Attachments = contentAttachments(data["content"])
		ev.TurnID = fmt.Sprint(data["turn"])
	case "assistant/message":
		ev.HookEventName = EventStop
		ev.TurnID = fmt.Sprint(data["turn"])
		message, _ := data["message"].(map[string]any)
		if message != nil {
			ev.LastAssistantMessage = contentText(message["content"])
			ev.Progress = stringSlice(m["progress"])
		}
		// Plugin suppresses intermediate steps; only a final assistant message
		// should become Stop. If this arrives early the queue keeps it as a
		// candidate and turn/end confirms completion.
	case "tool/call":
		ev.HookEventName = EventPreTool
		ev.TurnID = fmt.Sprint(data["turn"])
		ev.ToolName = firstString(data, "name")
		ev.ToolUseID = firstString(data, "callId")
		ev.ToolInput = decodeToolInput(data["arguments"])
	case "tool/result":
		ev.HookEventName = EventPostTool
		ev.TurnID = fmt.Sprint(data["turn"])
		ev.ToolName = firstString(data, "name", "tool_name", "toolName")
		ev.ToolUseID = firstString(data, "callId", "call_id", "tool_use_id", "toolUseId")
		message, _ := data["message"].(map[string]any)
		if message != nil {
			if ev.ToolName == "" {
				ev.ToolName = firstString(message, "name", "tool_name", "toolName")
				if source, _ := message["source"].(map[string]any); source != nil {
					ev.ToolName = firstString(source, "name", "toolName")
					if ev.ToolUseID == "" {
						ev.ToolUseID = firstString(source, "callId", "call_id", "toolUseId")
					}
				}
			}
			if ev.ToolUseID == "" {
				ev.ToolUseID = firstString(message, "toolCallId", "tool_call_id")
			}
			ev.ToolResponse = contentText(message["content"])
			if isErr, ok := message["isError"].(bool); ok && isErr {
				ev.IsError = true
			}
		}
		if errVal, ok := data["error"]; ok && errVal != nil {
			ev.IsError = true
			switch errObj := errVal.(type) {
			case map[string]any:
				ev.ToolResponse = map[string]any{"error": firstString(errObj, "name", "code", "reason", "message")}
			default:
				ev.ToolResponse = map[string]any{"error": fmt.Sprint(errVal)}
			}
		}
		if toolResponseIsError(ev.ToolResponse) {
			ev.IsError = true
		}
	case "turn/end":
		ev.HookEventName = EventStop
		ev.TurnID = fmt.Sprint(data["turn"])
		reason := ""
		switch typed := data["reason"].(type) {
		case string:
			reason = typed
		case map[string]any:
			reason = firstString(typed, "kind")
		}
		ev.Reason = reason
		if reason != "" && reason != "completed" && reason != "success" && reason != "stop" {
			ev.HookEventName = EventInterrupt
			ev.Interrupted = true
		}
		ev.LastAssistantMessage = firstString(m, "last_assistant_message")
		ev.Progress = stringSlice(m["progress"])
	case "compaction/start":
		ev.HookEventName = EventPreCompact
		ev.TurnID = fmt.Sprint(data["turn"])
		ev.Trigger = "auto"
	case "compaction/end":
		ev.HookEventName = EventPostCompact
		ev.TurnID = fmt.Sprint(data["turn"])
		ev.Trigger = "auto"
	case "step/start", "step/end", "assistant/attempt", "request/header", "request/context", "system/message", "developer/message", "session/title", "session/end-seed":
		return nil, InvalidArgument("dsh log-only event is not capturable")
	default:
		return nil, InvalidArgument(fmt.Sprintf("unsupported dsh session event %q", eventType))
	}
	return ev, nil
}

func mapHookEventName(name string) (string, bool) {
	switch name {
	case EventSessionStart, "session_start":
		return EventSessionStart, true
	case EventUserPrompt, "user_prompt", "user/message":
		return EventUserPrompt, true
	case EventPreTool, "pre_tool":
		return EventPreTool, true
	case EventPostTool, "post_tool":
		return EventPostTool, true
	case EventStop, "stop", "turn/end":
		return EventStop, true
	case EventInterrupt, "interrupt":
		return EventInterrupt, true
	case EventSessionEnd, "session_end":
		return EventSessionEnd, true
	case EventPreCompact, "pre_compact":
		return EventPreCompact, true
	case EventPostCompact, "post_compact":
		return EventPostCompact, true
	case EventSubagentStart, "subagent_start":
		return EventSubagentStart, true
	case EventSubagentStop, "subagent_stop":
		return EventSubagentStop, true
	default:
		return "", false
	}
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if v, ok := m[key]; ok {
			if s, ok := v.(string); ok {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func boolField(m map[string]any, key string) bool {
	b := boolFromAny(m[key])
	return b != nil && *b
}

func boolFromAny(v any) *bool {
	if b, ok := v.(bool); ok {
		return &b
	}
	return nil
}

func stringSlice(v any) []string {
	switch typed := v.(type) {
	case []any:
		var out []string
		for _, item := range typed {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return typed
	case string:
		if strings.TrimSpace(typed) != "" {
			return []string{typed}
		}
	}
	return nil
}

func intFromAny(v any) int {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i)
		}
	case float64:
		return int(n)
	case int:
		return n
	case string:
		var i int
		if _, err := fmt.Sscan(n, &i); err == nil {
			return i
		}
	}
	return 0
}

func decodeToolInput(v any) map[string]any {
	switch typed := v.(type) {
	case map[string]any:
		return typed
	case string:
		if strings.TrimSpace(typed) == "" {
			return nil
		}
		var m map[string]any
		if json.Unmarshal([]byte(typed), &m) == nil {
			return m
		}
		return map[string]any{"raw": typed}
	default:
		return nil
	}
}

// extractAttachments only keeps safe attachment metadata. Binary content,
// base64 data, URLs and signed links are never retained.
func extractAttachments(m map[string]any) []Attachment {
	var out []Attachment
	var add func(any)
	add = func(raw any) {
		switch typed := raw.(type) {
		case []any:
			for _, elem := range typed {
				add(elem)
			}
		case map[string]any:
			att := Attachment{
				Count:    intFromAny(typed["count"]),
				Filename: firstString(typed, "filename", "file_name", "name"),
				MimeType: firstString(typed, "mime_type", "mimeType", "type"),
				Note:     firstString(typed, "note", "description"),
			}
			if att.Count == 0 && att.Filename == "" && att.MimeType == "" {
				att.Count = 1
			}
			// Drop unsafe fields conservatively rather than rejecting the turn.
			if ContainsDisallowedAttachmentPayload(att.Filename) || strings.Contains(att.Filename, "://") {
				att.Filename = ""
			}
			if ContainsDisallowedAttachmentPayload(att.Note) {
				att.Note = ""
			}
			att = RedactAttachment(att)
			if att.Count > 0 || att.Filename != "" || att.MimeType != "" {
				out = append(out, att)
			}
		}
	}
	for _, key := range []string{"attachments", "prompt_attachments", "files"} {
		if v, ok := m[key]; ok {
			add(v)
		}
	}
	return out
}

func contentText(content any) string {
	switch typed := content.(type) {
	case string:
		return typed
	case []any:
		var parts []string
		for _, block := range typed {
			m, ok := block.(map[string]any)
			if !ok {
				continue
			}
			blockType, _ := m["type"].(string)
			// Text blocks only: reasoning/thinking blocks are hidden internal
			// reasoning and are excluded from capture.
			if blockType == "text" || blockType == "input_text" || blockType == "output_text" || blockType == "" {
				if text, ok := m["text"].(string); ok && text != "" {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, "\n")
	default:
		return ""
	}
}

func contentAttachments(content any) []Attachment {
	blocks, ok := content.([]any)
	if !ok {
		return nil
	}
	var out []Attachment
	for _, block := range blocks {
		m, ok := block.(map[string]any)
		if !ok {
			continue
		}
		blockType, _ := m["type"].(string)
		if blockType != "image" && blockType != "file" && blockType != "attachment" && blockType != "document" {
			continue
		}
		att := Attachment{
			Count:    1,
			Filename: firstString(m, "filename", "file_name", "name"),
			MimeType: firstString(m, "mime_type", "mimeType", "mediaType"),
			Note:     firstString(m, "note"),
		}
		if ContainsDisallowedAttachmentPayload(att.Filename) || strings.Contains(att.Filename, "://") {
			att.Filename = ""
		}
		out = append(out, RedactAttachment(att))
	}
	return out
}

func toolResponseIsError(v any) bool {
	switch typed := v.(type) {
	case map[string]any:
		for _, key := range []string{"isError", "is_error"} {
			if b, ok := typed[key].(bool); ok && b {
				return true
			}
		}
		if errVal, ok := typed["error"]; ok && errVal != nil {
			if s, ok := errVal.(string); ok {
				if strings.TrimSpace(s) != "" {
					return true
				}
			} else {
				return true
			}
		}
		if status := strings.ToLower(strings.TrimSpace(stringField(typed, "status"))); status == "failed" || status == "error" || status == "errored" {
			return true
		}
		for _, key := range []string{"message", "result", "data", "content", "tool_response"} {
			if nested, ok := typed[key]; ok && toolResponseIsError(nested) {
				return true
			}
		}
	case []any:
		for _, elem := range typed {
			if toolResponseIsError(elem) {
				return true
			}
		}
	case string:
		trimmed := strings.TrimSpace(typed)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var decoded any
			if json.Unmarshal([]byte(trimmed), &decoded) == nil {
				return toolResponseIsError(decoded)
			}
		}
	}
	return false
}
