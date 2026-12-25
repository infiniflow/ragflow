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
	"path/filepath"
	"regexp"
	"strings"
)

const RedactedPlaceholder = "[REDACTED]"

var (
	rePrivateKey = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)
	reDSNPass    = regexp.MustCompile(`(?i)\b((?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|redis|rediss|amqp|amqps|mssql|sqlserver)://[^:/@\s]*:)([^@\s]+)(@)`)
	reMySQLDSN   = regexp.MustCompile(`\b([A-Za-z0-9._-]+:)([^@\s:/]+)(@(?:tcp|unix)\([^)]*\)/)`)
	reAuthHeader = regexp.MustCompile(`(?i)((?:authorization|proxy-authorization)\s*[:=]\s*(?:bearer|basic|token|apikey)\s+)([^\s"',;}{]+)`)
	reBearer     = regexp.MustCompile(`(?i)\b(bearer\s+)([A-Za-z0-9._~+/=-]{12,})`)
	reKnownKey   = regexp.MustCompile(`\b(?:ragflow-[A-Za-z0-9_-]{12,}|sk-(?:proj-|ant-|live-|test-)?[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AIza[0-9A-Za-z_-]{20,}|(?:AKIA|ASIA)[0-9A-Z]{16}|xox[baprs]-[0-9A-Za-z-]{10,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,})\b`)
	reJSONSecret = regexp.MustCompile(`(?i)("(?:password|passwd|pwd|api[_-]?key|secret[_-]?key|client[_-]?secret|access[_-]?token|auth[_-]?token|private[_-]?key|db[_-]?pass(?:word)?|token)"\s*:\s*")([^"\n]{3,})(")`)
	reQuoted     = regexp.MustCompile(`(?i)((?:password|passwd|pwd|api[_-]?key|secret[_-]?key|client[_-]?secret|access[_-]?token|auth[_-]?token|private[_-]?key|db[_-]?pass(?:word)?)\s*[:=]\s*')([^'\n]{3,})(')`)
	reQuotedDbl  = regexp.MustCompile(`(?i)((?:^|[\s,;{])(?:--)?(?:[A-Z0-9_]*_)?(?:password|passwd|pwd|api[_-]?key|secret[_-]?key|client[_-]?secret|access[_-]?token|auth[_-]?token|private[_-]?key|db[_-]?pass(?:word)?)\s*(?:=|:)\s*")([^"\n]{3,})(")`)
	reBareAssign = regexp.MustCompile(`(?i)((?:^|[\s,;{])(?:--)?(?:[A-Z0-9_]*_)?(?:password|passwd|pwd|api[_-]?key|secret[_-]?key|client[_-]?secret|access[_-]?token|auth[_-]?token|private[_-]?key|db[_-]?pass(?:word)?)\s*(?:=|:)\s*)([^\s"',;}{()\[\]]{4,})`)
	reCLISpace   = regexp.MustCompile(`(?i)(--(?:password|passwd|api-key|apikey|token|secret)\s+)([^\s"'-][^\s"']{3,})`)
	reSignedURL  = regexp.MustCompile(`(?i)https?://[^\s"'<>]*(?:x-amz-signature=|x-amz-credential=|x-amz-security-token=|x-goog-signature=|x-goog-credential=|signature=|sig=|se=|sp=|sv=|sas=|temp_url_sig=|expires=|presigned)[^\s"'<>]*`)
	reDataURI    = regexp.MustCompile(`(?i)data:[^\s"'<>]*;base64,[A-Za-z0-9+/=_-]*`)
	reSecretKey  = regexp.MustCompile(`(?i)^(?:.*_)?(?:password|passwd|pwd|api[_-]?key|apikey|secret|secret[_-]?key|client[_-]?secret|access[_-]?token|auth[_-]?token|private[_-]?key|authorization|token|db[_-]?pass(?:word)?)$`)
)

// RedactText replaces high-confidence credentials while leaving ordinary code
// and build logs intact.
func RedactText(s string) string {
	if s == "" {
		return ""
	}
	out := rePrivateKey.ReplaceAllString(s, RedactedPlaceholder)
	out = reDSNPass.ReplaceAllString(out, "${1}"+RedactedPlaceholder+"${3}")
	out = reMySQLDSN.ReplaceAllString(out, "${1}"+RedactedPlaceholder+"${3}")
	out = reAuthHeader.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = reBearer.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = reKnownKey.ReplaceAllString(out, RedactedPlaceholder)
	out = reJSONSecret.ReplaceAllString(out, "${1}"+RedactedPlaceholder+"${3}")
	out = reQuoted.ReplaceAllString(out, "${1}"+RedactedPlaceholder+"${3}")
	out = reQuotedDbl.ReplaceAllString(out, "${1}"+RedactedPlaceholder+"${3}")
	out = reBareAssign.ReplaceAllStringFunc(out, func(match string) string {
		sub := reBareAssign.FindStringSubmatch(match)
		if len(sub) != 3 || looksLikeCode(sub[2]) {
			return match
		}
		return sub[1] + RedactedPlaceholder
	})
	out = reCLISpace.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = reDataURI.ReplaceAllString(out, RedactedPlaceholder)
	out = reSignedURL.ReplaceAllString(out, RedactedPlaceholder)
	return out
}

func looksLikeCode(val string) bool {
	lower := strings.ToLower(strings.TrimSpace(val))
	switch lower {
	case "[redacted]", "true", "false", "nil", "null", "none":
		return true
	}
	if strings.HasPrefix(val, "$") {
		return true
	}
	parts := strings.Split(val, ".")
	if len(parts) < 2 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for i, r := range part {
			letter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_'
			digit := r >= '0' && r <= '9'
			if (i == 0 && !letter) || (!letter && !digit) {
				return false
			}
		}
	}
	return true
}

// RedactAttachmentText also strips inline base64 data URIs and signed URLs.
func RedactAttachmentText(s string) string {
	out := RedactText(s)
	out = reDataURI.ReplaceAllString(out, RedactedPlaceholder)
	out = reSignedURL.ReplaceAllString(out, RedactedPlaceholder)
	return out
}

// RedactAndTruncate redacts before truncating on a rune boundary.
func RedactAndTruncate(s string, maxRunes int) string {
	return TruncateRunes(strings.TrimSpace(RedactText(s)), maxRunes)
}

func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

// TruncateHeadTail keeps both ends of a long value: logs and test failures put
// the final verdict at the tail, while command context is usually at the head.
func TruncateHeadTail(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	const marker = "..."
	if maxRunes <= len(marker)+2 {
		return string(runes[:maxRunes])
	}
	head := (maxRunes - len(marker)) / 2
	tail := maxRunes - len(marker) - head
	return string(runes[:head]) + marker + string(runes[len(runes)-tail:])
}

func redactAnyMap(m map[string]any) map[string]any {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		if reSecretKey.MatchString(strings.TrimSpace(k)) {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" && !looksLikeCode(s) {
				out[k] = RedactedPlaceholder
				continue
			}
		}
		out[k] = RedactValue(v)
	}
	return out
}

// RedactValue recursively redacts strings, maps and slices.
func RedactValue(v any) any {
	switch tv := v.(type) {
	case string:
		return RedactAttachmentText(tv)
	case map[string]any:
		return redactAnyMap(tv)
	case []any:
		out := make([]any, len(tv))
		for i, elem := range tv {
			out[i] = RedactValue(elem)
		}
		return out
	default:
		return v
	}
}

// RedactDiagnostic turns an error/diagnostic into a one-line, bounded, redacted
// string safe for status output, logs and batch metadata.
func RedactDiagnostic(s string) string {
	out := RedactAttachmentText(s)
	out = strings.ReplaceAll(out, "\r\n", " ")
	out = strings.ReplaceAll(out, "\n", " ")
	return TruncateRunes(strings.TrimSpace(out), 300)
}

// RedactExecutionItem redacts every textual field and bounds tool output.
func RedactExecutionItem(item ExecutionItem) ExecutionItem {
	for _, field := range []*string{&item.Path, &item.FromPath, &item.ToPath, &item.Query, &item.Scope, &item.Command, &item.Branch, &item.Commit, &item.Error, &item.Summary, &item.Tool, &item.Task, &item.AgentType, &item.Question, &item.Decision} {
		*field = RedactText(*field)
	}
	item.Output = TruncateHeadTail(RedactText(item.Output), FailureOutputMaxRunes)
	item.Input = TruncateHeadTail(RedactText(item.Input), ExecutionFieldMaxRunes)
	item.Diff = TruncateHeadTail(RedactText(item.Diff), ExecutionFieldMaxRunes)
	if IsSelfMemoryRecall(item) {
		item.Output = ""
		item.Summary = ""
		item.Error = ""
		item.Diff = ""
		item.FailedTests = nil
	}
	for i := range item.Paths {
		item.Paths[i] = RedactText(item.Paths[i])
	}
	for i := range item.Symbols {
		item.Symbols[i] = RedactText(item.Symbols[i])
	}
	for i := range item.Queries {
		item.Queries[i] = RedactText(item.Queries[i])
	}
	for i := range item.FailedTests {
		item.FailedTests[i] = RedactText(item.FailedTests[i])
	}
	safe := item.URLs[:0]
	for _, u := range item.URLs {
		if !reSignedURL.MatchString(u) && !reDataURI.MatchString(u) {
			safe = append(safe, RedactText(u))
		}
	}
	item.URLs = safe
	return item
}

// RedactTurn redacts and bounds a captured turn before it reaches local queue
// storage or the raw write request.
func RedactTurn(t Turn) Turn {
	out := Turn{
		UserInput:        RedactText(t.UserInput),
		AgentResponse:    RedactText(t.AgentResponse),
		ConversationAt:   t.ConversationAt,
		ExecutionOmitted: t.ExecutionOmitted,
		TurnStatus:       t.TurnStatus,
	}
	for _, p := range t.Progress {
		out.Progress = append(out.Progress, RedactText(p))
	}
	for _, item := range t.Execution {
		out.Execution = append(out.Execution, RedactExecutionItem(item))
	}
	for _, att := range t.Attachments {
		out.Attachments = append(out.Attachments, RedactAttachment(att))
	}
	return out
}

// RedactAttachment keeps only safe filename/MIME/note metadata.
func RedactAttachment(att Attachment) Attachment {
	return Attachment{
		Count:    att.Count,
		Filename: SafeAttachmentFilename(att.Filename),
		MimeType: strings.TrimSpace(RedactAttachmentText(att.MimeType)),
		Note:     strings.TrimSpace(RedactAttachmentText(att.Note)),
	}
}

func SafeAttachmentFilename(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "://") || reDataURI.MatchString(s) || reSignedURL.MatchString(s) {
		return ""
	}
	s = filepath.Base(filepath.Clean(s))
	if s == "." || s == "/" || s == string(filepath.Separator) {
		return ""
	}
	return RedactText(s)
}

// ContainsDisallowedAttachmentPayload reports binary/base64 payloads and
// signed or temporary download URLs.
func ContainsDisallowedAttachmentPayload(s string) bool {
	lower := strings.ToLower(s)
	if strings.Contains(lower, "data:") && strings.Contains(lower, ";base64,") {
		return true
	}
	return IsSignedOrTemporaryURL(s)
}

func IsSignedOrTemporaryURL(raw string) bool {
	lower := strings.ToLower(raw)
	if !strings.Contains(lower, "http://") && !strings.Contains(lower, "https://") {
		return false
	}
	for _, token := range []string{
		"x-amz-signature=", "x-amz-credential=", "x-amz-security-token=",
		"x-goog-signature=", "x-goog-credential=", "signature=", "sig=", "se=",
		"sp=", "sv=", "sas=", "presigned", "temp_url_sig=", "expires=",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// NormalizeRelativePath keeps paths relative to cwd when possible.
func NormalizeRelativePath(cwd, raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	p = strings.Trim(p, `"'`)
	if cwd != "" && filepath.IsAbs(p) {
		if rel, err := filepath.Rel(cwd, p); err == nil && rel != "" && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(filepath.Clean(rel))
		}
	}
	return filepath.ToSlash(filepath.Clean(p))
}
