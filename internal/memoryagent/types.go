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

// Package memoryagent holds the host-independent agent memory protocol shared
// by the HTTP service, the CLI, the local capture queue and the host adapters.
// It intentionally has no dependency on the service or database packages so
// the desktop CLI can build without the server implementation.
package memoryagent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	HostCodex     = "codex"
	HostDSH       = "dsh"
	HostWorkBuddy = "workbuddy"

	OriginHook    = "hook"
	OriginUnknown = "unknown"

	ScopeFacts = "facts"
	ScopeRaw   = "raw"

	RecordTypeRaw         = "raw"
	RecordTypeFact        = "fact"
	RecordTypeObservation = "observation"

	DefaultLimit        = 10
	MaxLimit            = 100
	DefaultPreviewChars = 500
	MaxCaptureRequest   = 1 << 20
	DefaultMaxResponse  = 16 << 20

	ErrInvalidArgument  = "INVALID_ARGUMENT"
	ErrNotFound         = "NOT_FOUND"
	ErrAccessDenied     = "ACCESS_DENIED"
	ErrPipelineDisabled = "PIPELINE_DISABLED"
	ErrScopeUnavailable = "SCOPE_UNAVAILABLE"
	ErrPayloadTooLarge  = "PAYLOAD_TOO_LARGE"
	ErrUnavailable      = "UNAVAILABLE"
	ErrIdempotency      = "IDEMPOTENCY_CONFLICT"
	ErrOutcomeUnknown   = "OUTCOME_UNKNOWN"

	TurnStatusCompleted   = "completed"
	TurnStatusInterrupted = "interrupted"
)

// Error is the structured business error shared by HTTP, MCP and CLI.
type Error struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// Envelope wraps an error for the HTTP `data` field and MCP structured content.
type Envelope struct {
	Error Error `json:"error"`
}

func NewError(code, message string, retryable bool) *Error {
	return &Error{Code: code, Message: message, Retryable: retryable}
}

func InvalidArgument(message string) *Error {
	return NewError(ErrInvalidArgument, message, false)
}

func NotFound() *Error { return NewError(ErrNotFound, "Record not found.", false) }

func AccessDenied(message string) *Error {
	if message == "" {
		message = "Access denied."
	}
	return NewError(ErrAccessDenied, message, false)
}

func PipelineDisabled() *Error {
	return NewError(ErrPipelineDisabled, "Facts pipeline is disabled; query scope=raw explicitly to read raw records.", false)
}

func ScopeUnavailable() *Error {
	return NewError(ErrScopeUnavailable, "No target memory is configured for this endpoint.", false)
}

func PayloadTooLarge() *Error {
	return NewError(ErrPayloadTooLarge, "Response or request payload exceeds the maximum allowed size.", false)
}

func CheckResponseSize(encoded []byte, maxBytes int) *Error {
	limit := maxBytes
	if limit <= 0 {
		limit = DefaultMaxResponse
	}
	if len(encoded) > limit {
		return PayloadTooLarge()
	}
	return nil
}

// NormalizeHost validates and canonicalizes an agent host name. Empty input is
// rejected; callers pick the host explicitly from hook configuration.
func NormalizeHost(host string) (string, *Error) {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case HostCodex, "codex-cli", "codex-desktop":
		return HostCodex, nil
	case HostDSH, "deepseek-harness":
		return HostDSH, nil
	case HostWorkBuddy, "workbuddy-desktop":
		return HostWorkBuddy, nil
	default:
		return "", InvalidArgument("host must be one of codex, dsh, workbuddy")
	}
}

// Attachment carries safe metadata only. Binary payloads, data URIs and signed
// URLs are rejected at every ingress boundary.
type Attachment struct {
	Count    int    `json:"count,omitempty"`
	Filename string `json:"filename,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
	Note     string `json:"note,omitempty"`
}

// ExecutionItem is one deterministic, structured tool evidence record.
type ExecutionItem struct {
	Type        string   `json:"type"`
	Path        string   `json:"path,omitempty"`
	Paths       []string `json:"paths,omitempty"`
	FromPath    string   `json:"from_path,omitempty"`
	ToPath      string   `json:"to_path,omitempty"`
	Added       *int     `json:"added,omitempty"`
	Removed     *int     `json:"removed,omitempty"`
	Symbols     []string `json:"symbols,omitempty"`
	Query       string   `json:"query,omitempty"`
	Queries     []string `json:"queries,omitempty"`
	Scope       string   `json:"scope,omitempty"`
	URLs        []string `json:"urls,omitempty"`
	Command     string   `json:"command,omitempty"`
	Action      string   `json:"action,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	Commit      string   `json:"commit,omitempty"`
	Status      string   `json:"status,omitempty"`
	ExitCode    *int     `json:"exit_code,omitempty"`
	Error       string   `json:"error,omitempty"`
	FailedTests []string `json:"failed_tests,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	Output      string   `json:"output,omitempty"`
	Input       string   `json:"input,omitempty"`
	Diff        string   `json:"diff,omitempty"`
	Tool        string   `json:"tool,omitempty"`
	Task        string   `json:"task,omitempty"`
	AgentType   string   `json:"agent_type,omitempty"`
	Question    string   `json:"question,omitempty"`
	Decision    string   `json:"decision,omitempty"`
	RepeatCount int      `json:"repeat_count,omitempty"`
}

// Turn is one captured exchange. ConversationAt is an RFC3339 timestamp or a
// server-local timestamp accepted by NormalizeConversationAt.
type Turn struct {
	UserInput        string          `json:"user_input"`
	AgentResponse    string          `json:"agent_response"`
	Progress         []string        `json:"progress,omitempty"`
	ConversationAt   string          `json:"conversation_at"`
	Execution        []ExecutionItem `json:"execution,omitempty"`
	ExecutionOmitted int             `json:"execution_omitted,omitempty"`
	Attachments      []Attachment    `json:"attachments,omitempty"`
	TurnStatus       string          `json:"turn_status,omitempty"`
}

// CaptureRequest is the dedicated hook-capture batch envelope. There is no
// free-form agent write field and no way for a model argument to choose the
// target memory; the memory ID is part of the authenticated route.
type CaptureRequest struct {
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	Host           string `json:"host,omitempty"`
	UserID         string `json:"user_id,omitempty"`
	AgentID        string `json:"agent_id"`
	SessionID      string `json:"session_id"`
	Messages       []Turn `json:"messages"`
}

type CaptureReceipt struct {
	ID           string `json:"id"`
	Type         string `json:"type"`
	Origin       string `json:"origin"`
	Status       string `json:"status"`
	Deduplicated bool   `json:"deduplicated"`
}

type FactOptions struct {
	SimilarityThreshold      *float64 `json:"similarity_threshold,omitempty"`
	KeywordsSimilarityWeight *float64 `json:"keywords_similarity_weight,omitempty"`
}

type SearchRequest struct {
	Scope        string       `json:"scope"`
	Query        string       `json:"query"`
	Limit        int          `json:"limit"`
	PreviewChars int          `json:"preview_chars"`
	FactOptions  *FactOptions `json:"fact_options,omitempty"`
	Host         string       `json:"host,omitempty"`
	AgentID      string       `json:"agent_id,omitempty"`
	SessionID    string       `json:"session_id,omitempty"`
	UserID       string       `json:"user_id,omitempty"`
}

type ObservationSource struct {
	FactID    string  `json:"fact_id"`
	RawID     string  `json:"raw_id"`
	InvalidAt *string `json:"invalid_at"`
}

type SearchItem struct {
	ID        string              `json:"id"`
	Type      string              `json:"type"`
	Origin    string              `json:"origin,omitempty"`
	Content   string              `json:"content"`
	ValidAt   string              `json:"valid_at"`
	InvalidAt *string             `json:"invalid_at"`
	Truncated bool                `json:"truncated"`
	SourceIDs []string            `json:"source_ids,omitempty"`
	Sources   []ObservationSource `json:"sources,omitempty"`
}

type SearchResponse struct {
	Results []SearchItem `json:"results"`
}

type Record struct {
	ID        string              `json:"id"`
	Type      string              `json:"type"`
	Origin    string              `json:"origin,omitempty"`
	Content   string              `json:"content"`
	ValidAt   string              `json:"valid_at"`
	InvalidAt *string             `json:"invalid_at"`
	SourceIDs []string            `json:"source_ids,omitempty"`
	Sources   []ObservationSource `json:"sources,omitempty"`
}

// DecodeCaptureRequest parses a strict capture batch, rejecting unknown fields
// and trailing data.
func DecodeCaptureRequest(body []byte) (*CaptureRequest, *Error) {
	if len(body) > MaxCaptureRequest {
		return nil, PayloadTooLarge()
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	var req CaptureRequest
	if err := dec.Decode(&req); err != nil {
		return nil, InvalidArgument("invalid capture request: " + err.Error())
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, InvalidArgument("unexpected trailing JSON data")
	}
	return &req, nil
}

// ValidateCaptureRequest validates a capture batch. Validation is shared by the
// CLI before sealing and by the server before any durable write.
func ValidateCaptureRequest(req *CaptureRequest) *Error {
	if req == nil {
		return InvalidArgument("request is required")
	}
	if req.Host != "" {
		if _, err := NormalizeHost(req.Host); err != nil {
			return err
		}
	}
	if strings.TrimSpace(req.AgentID) == "" || strings.TrimSpace(req.SessionID) == "" {
		return InvalidArgument("agent_id and session_id are required")
	}
	for _, v := range []string{req.UserID, req.AgentID, req.SessionID} {
		if len(v) > 128 {
			return InvalidArgument("attribution identifiers must not exceed 128 bytes")
		}
	}
	if len(req.Messages) == 0 {
		return InvalidArgument("messages must contain at least one captured turn")
	}
	if len(req.Messages) > 100 {
		return InvalidArgument("messages must contain at most 100 turns")
	}
	for i, turn := range req.Messages {
		if err := ValidateTurn(turn, i); err != nil {
			return err
		}
	}
	if req.IdempotencyKey != "" {
		if err := ValidateOperationKey(req.IdempotencyKey); err != nil {
			return err
		}
	}
	return nil
}

// ValidateTurn checks one captured exchange.
func ValidateTurn(t Turn, index int) *Error {
	prefix := fmt.Sprintf("messages[%d]", index)
	if strings.TrimSpace(t.ConversationAt) == "" {
		return InvalidArgument(prefix + ": conversation_at is required")
	}
	if _, err := ParseTimestamp(t.ConversationAt); err != nil {
		return InvalidArgument(prefix + ": " + err.Error())
	}
	if !utf8.ValidString(t.UserInput) || !utf8.ValidString(t.AgentResponse) {
		return InvalidArgument(prefix + ": text must be valid UTF-8")
	}
	for i, p := range t.Progress {
		if !utf8.ValidString(p) {
			return InvalidArgument(fmt.Sprintf("%s: progress[%d] must be valid UTF-8", prefix, i))
		}
	}
	if t.ExecutionOmitted < 0 {
		return InvalidArgument(prefix + ": execution_omitted must be non-negative")
	}
	for i, att := range t.Attachments {
		if err := validateAttachment(att, index, i); err != nil {
			return err
		}
	}
	for i, item := range t.Execution {
		if err := ValidateExecutionItem(item, index, i); err != nil {
			return err
		}
	}
	hasUser := strings.TrimSpace(t.UserInput) != ""
	hasAttachments := len(t.Attachments) > 0
	if !hasUser && !hasAttachments {
		return InvalidArgument(prefix + ": user_input or reliable attachment metadata is required")
	}
	switch t.TurnStatus {
	case "", TurnStatusCompleted:
		if strings.TrimSpace(t.AgentResponse) == "" {
			return InvalidArgument(prefix + ": agent_response is required unless turn_status is interrupted")
		}
	case TurnStatusInterrupted:
		if len(t.Execution) == 0 {
			return InvalidArgument(prefix + ": interrupted turn requires at least one execution record")
		}
	default:
		return InvalidArgument(fmt.Sprintf("%s: unsupported turn_status %q", prefix, t.TurnStatus))
	}
	return nil
}

func validateAttachment(att Attachment, turnIdx, attIdx int) *Error {
	prefix := fmt.Sprintf("messages[%d].attachments[%d]", turnIdx, attIdx)
	if att.Count < 0 {
		return InvalidArgument(prefix + ": count must be non-negative")
	}
	for _, s := range []string{att.Filename, att.MimeType, att.Note} {
		if !utf8.ValidString(s) {
			return InvalidArgument(prefix + ": must be valid UTF-8")
		}
		if ContainsDisallowedAttachmentPayload(s) {
			return InvalidArgument(prefix + ": binary, base64, or signed/temporary URLs are not allowed")
		}
	}
	if att.Count == 0 && strings.TrimSpace(att.Filename) == "" && strings.TrimSpace(att.MimeType) == "" {
		return InvalidArgument(prefix + ": requires count, filename, or mime_type")
	}
	if strings.Contains(att.Filename, "://") {
		return InvalidArgument(prefix + ": filename must not be a URL")
	}
	return nil
}

// ValidateOperationKey validates an idempotency key and local batch key.
func ValidateOperationKey(key string) *Error {
	if len(key) < 1 || len(key) > 128 {
		return InvalidArgument("idempotency_key must contain 1-128 ASCII letters, digits, '.', '_', ':', '/', or '-'")
	}
	for i, r := range key {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '.' || r == '_' || r == ':' || r == '/' || r == '-'
		if !ok || (i == 0 && (r == '.' || r == '_' || r == ':' || r == '/' || r == '-')) {
			return InvalidArgument("idempotency_key must contain 1-128 ASCII letters, digits, '.', '_', ':', '/', or '-'")
		}
	}
	return nil
}

// NormalizeConversationAt parses a timestamp and returns the server-local
// memoryTimeLayout form plus the original RFC3339 value when one was supplied.
func NormalizeConversationAt(value string) (local string, original string, err error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", "", nil
	}
	for _, layout := range []string{
		time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02",
	} {
		if parsed, parseErr := time.ParseInLocation(layout, trimmed, time.Local); parseErr == nil && validTime(parsed) {
			if _, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
				return parsed.In(time.Local).Format("2006-01-02 15:04:05"), trimmed, nil
			}
			return parsed.Format("2006-01-02 15:04:05"), "", nil
		}
	}
	return "", "", fmt.Errorf("invalid conversation_at %q", value)
}

func ParseTimestamp(value string) (time.Time, error) {
	trimmed := strings.TrimSpace(value)
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, trimmed, time.Local); err == nil && validTime(parsed) {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid conversation_at %q", value)
}

func validTime(t time.Time) bool { return t.Year() >= 1 && t.Year() <= 9999 }

// DecodeSearchRequest decodes the strict search request body. fact_options is
// rejected for endpoints that do not expose retrieval tuning.
func DecodeSearchRequest(body []byte, allowFactOptions bool) (*SearchRequest, *Error) {
	fields, err := decodeStrictObject(body)
	if err != nil {
		return nil, err
	}
	// Scope stays empty so the service can choose the default from the memory:
	// Facts for Facts-enabled memories, Raw for Raw-only memories.
	req := &SearchRequest{Scope: "", Limit: DefaultLimit, PreviewChars: DefaultPreviewChars}
	var factRaw json.RawMessage
	hasFact := false
	for key, raw := range fields {
		switch key {
		case "scope":
			val, e := decodeStrictString(raw, "scope")
			if e != nil {
				return nil, e
			}
			if val != ScopeFacts && val != ScopeRaw {
				return nil, InvalidArgument("scope must be one of facts, raw")
			}
			req.Scope = val
		case "query":
			val, e := decodeStrictString(raw, "query")
			if e != nil {
				return nil, e
			}
			req.Query = val
		case "limit":
			val, e := decodeStrictInt(raw, "limit")
			if e != nil {
				return nil, e
			}
			if val < 1 || val > MaxLimit {
				return nil, InvalidArgument("limit must be between 1 and 100")
			}
			req.Limit = val
		case "preview_chars":
			val, e := decodeStrictInt(raw, "preview_chars")
			if e != nil {
				return nil, e
			}
			if val < 1 {
				return nil, InvalidArgument("preview_chars must be a positive integer")
			}
			req.PreviewChars = val
		case "host":
			val, e := decodeStrictString(raw, "host")
			if e != nil {
				return nil, e
			}
			if val != "" {
				canonical, hostErr := NormalizeHost(val)
				if hostErr != nil {
					return nil, hostErr
				}
				val = canonical
			}
			req.Host = val
		case "agent_id":
			val, e := decodeStrictString(raw, "agent_id")
			if e != nil {
				return nil, e
			}
			req.AgentID = strings.TrimSpace(val)
		case "session_id":
			val, e := decodeStrictString(raw, "session_id")
			if e != nil {
				return nil, e
			}
			req.SessionID = strings.TrimSpace(val)
		case "user_id":
			val, e := decodeStrictString(raw, "user_id")
			if e != nil {
				return nil, e
			}
			req.UserID = strings.TrimSpace(val)
		case "fact_options":
			if !allowFactOptions {
				return nil, InvalidArgument("unknown field: fact_options")
			}
			hasFact = true
			factRaw = raw
		default:
			return nil, InvalidArgument("unknown field: " + key)
		}
	}
	if hasFact {
		if req.Scope == ScopeRaw {
			return nil, InvalidArgument("fact_options is only allowed when scope is facts")
		}
		if strings.TrimSpace(req.Query) == "" {
			return nil, InvalidArgument("fact_options is only allowed when query is non-empty")
		}
		opts, e := decodeFactOptions(factRaw)
		if e != nil {
			return nil, e
		}
		req.FactOptions = opts
	}
	return req, nil
}

func decodeFactOptions(raw json.RawMessage) (*FactOptions, *Error) {
	fields, err := decodeStrictObject(raw)
	if err != nil {
		return nil, InvalidArgument("fact_options must be a JSON object")
	}
	out := &FactOptions{}
	for key, value := range fields {
		switch key {
		case "similarity_threshold":
			v, e := decodeUnitFloat(value, "fact_options.similarity_threshold")
			if e != nil {
				return nil, e
			}
			out.SimilarityThreshold = &v
		case "keywords_similarity_weight":
			v, e := decodeUnitFloat(value, "fact_options.keywords_similarity_weight")
			if e != nil {
				return nil, e
			}
			out.KeywordsSimilarityWeight = &v
		default:
			return nil, InvalidArgument("unknown field: fact_options." + key)
		}
	}
	return out, nil
}

// ValidateSearchRequest validates a Go-constructed request and fills defaults.
func ValidateSearchRequest(req *SearchRequest) *Error {
	if req == nil {
		return InvalidArgument("request is required")
	}
	if req.Scope == "" {
		req.Scope = ScopeFacts
	}
	if req.Scope != ScopeFacts && req.Scope != ScopeRaw {
		return InvalidArgument("scope must be one of facts, raw")
	}
	if req.Limit == 0 {
		req.Limit = DefaultLimit
	}
	if req.Limit < 1 || req.Limit > MaxLimit {
		return InvalidArgument("limit must be between 1 and 100")
	}
	if req.PreviewChars == 0 {
		req.PreviewChars = DefaultPreviewChars
	}
	if req.PreviewChars < 1 {
		return InvalidArgument("preview_chars must be a positive integer")
	}
	if req.FactOptions != nil {
		if req.Scope == ScopeRaw {
			return InvalidArgument("fact_options is only allowed when scope is facts")
		}
		if strings.TrimSpace(req.Query) == "" {
			return InvalidArgument("fact_options is only allowed when query is non-empty")
		}
		for _, f := range []*float64{req.FactOptions.SimilarityThreshold, req.FactOptions.KeywordsSimilarityWeight} {
			if f != nil && (math.IsNaN(*f) || math.IsInf(*f, 0) || *f < 0 || *f > 1) {
				return InvalidArgument("fact_options values must be finite numbers between 0 and 1")
			}
		}
	}
	for _, v := range []string{req.Host, req.AgentID, req.SessionID, req.UserID} {
		if len(v) > 128 {
			return InvalidArgument("filter values must not exceed 128 bytes")
		}
	}
	return nil
}

func decodeStrictObject(body []byte) (map[string]json.RawMessage, *Error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, InvalidArgument("request body must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return nil, InvalidArgument("invalid JSON request body")
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, InvalidArgument("request body must be a JSON object")
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, InvalidArgument("invalid JSON object key")
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, InvalidArgument("invalid JSON object key")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, InvalidArgument("invalid JSON value for field " + key)
		}
		fields[key] = val
	}
	if _, err := dec.Token(); err != nil {
		return nil, InvalidArgument("invalid JSON request body")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, InvalidArgument("unexpected trailing JSON data")
	}
	return fields, nil
}

func decodeStrictString(raw json.RawMessage, field string) (string, *Error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '"' {
		return "", InvalidArgument(field + " must be a string")
	}
	var out string
	if err := json.Unmarshal(t, &out); err != nil {
		return "", InvalidArgument(field + " must be a string")
	}
	return out, nil
}

func decodeStrictInt(raw json.RawMessage, field string) (int, *Error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.ContainsAny(t, ".eE") || t[0] == '"' {
		return 0, InvalidArgument(field + " must be an integer")
	}
	v, err := strconv.Atoi(string(t))
	if err != nil {
		return 0, InvalidArgument(field + " must be an integer")
	}
	return v, nil
}

func decodeUnitFloat(raw json.RawMessage, field string) (float64, *Error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] == '"' {
		return 0, InvalidArgument(field + " must be a number between 0 and 1")
	}
	var v float64
	if err := json.Unmarshal(t, &v); err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
		return 0, InvalidArgument(field + " must be a finite number between 0 and 1")
	}
	return v, nil
}
