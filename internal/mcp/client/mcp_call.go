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

package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ragflow/internal/utility"
)

// CallOptions controls a single tools/call invocation. The same
// URL safety / DNS pinning guarantees that FetchTools applies
// (AssertURLSafe + PinnedHTTPClient) are reused so this path
// cannot be coerced into SSRF via a malicious MCP server.
type CallOptions struct {
	URL        string
	ServerType string
	Headers    map[string]string
	Variables  map[string]string
	ToolName   string
	Arguments  json.RawMessage // JSON-encoded argument object
	Timeout    time.Duration
	HTTPClient *http.Client
	// AllowPrivateHosts relaxes the public-routability requirement so
	// self-hosted MCP servers on private/docker networks work. Callers source
	// it from the deployment flag (ALLOW_ANY_HOST); scheme
	// validation, DNS resolution, and IP pinning still apply.
	AllowPrivateHosts bool
}

// CallResult preserves both MCP channels. Text is the single model-facing representation.
type CallResult struct {
	Text              string           `json:"text"`
	StructuredContent json.RawMessage  `json:"structuredContent,omitempty"`
	Content           []map[string]any `json:"content"`
	IsError           bool             `json:"is_error"`
}

// CallTool invokes an MCP tool by name. URL safety is enforced
// the same way FetchTools does it; the same protocol constants
// (protocolVersion, clientName, etc.) apply. The session is
// per-call (initialize + notifications/initialized +
// tools/call) — a future optimization can pool sessions.
func CallTool(ctx context.Context, opts CallOptions) (*CallResult, error) {
	if opts.URL == "" {
		return nil, errors.New("invalid url")
	}
	if opts.ToolName == "" {
		return nil, errors.New("MCP tool name is required")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	hostname, resolvedIP, err := AssertMCPURLSafe(opts.URL, opts.AllowPrivateHosts)
	if err != nil {
		return nil, err
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = utility.PinnedHTTPClient(hostname, resolvedIP, opts.Timeout)
	} else {
		opts.HTTPClient = restrictClientRedirects(opts.HTTPClient, opts.AllowPrivateHosts)
	}
	headers, headerErr := renderHeaders(opts.Headers, opts.Variables)
	if headerErr != nil {
		return nil, headerErr
	}
	// The private-host allowlist also permits http:// endpoints; never send
	// configured credential headers in cleartext.
	if len(headers) > 0 {
		if u, perr := url.Parse(opts.URL); perr == nil && u.Scheme == "http" {
			return nil, errors.New("MCP refuses to send credential headers over cleartext http")
		}
	}
	connectCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()

	switch opts.ServerType {
	case TransportStreamableHTTP, "":
		// Empty ServerType is treated as streamable-http because
		// that is the default per the spec. Servers explicitly
		// declaring the legacy SSE transport get the legacy path.
		return callToolStreamableHTTP(connectCtx, opts.URL, headers, opts.HTTPClient, opts.ToolName, opts.Arguments, opts.Timeout)
	case TransportSSE:
		return withSSESession(connectCtx, opts.URL, headers, opts.HTTPClient, opts.AllowPrivateHosts, func(send sessionRequest) (*CallResult, error) {
			resp, err := send(jsonRPCRequest{JSONRPC: jsonRPCVersion, ID: 1, Method: "tools/call", Params: map[string]any{
				"name": opts.ToolName, "arguments": opts.Arguments,
			}})
			if err != nil {
				return nil, err
			}
			if resp.Error != nil {
				return nil, formatMCPError("tools/call", resp.Error)
			}
			return parseCallResult(resp.Result)
		})
	default:
		return nil, fmt.Errorf("unsupported MCP server type: %s", opts.ServerType)
	}
}

// callToolStreamableHTTP drives the streamable-HTTP session:
// initialize → notifications/initialized → tools/call. The
// session is explicitly terminated at the end; future calls
// re-initialize.
func callToolStreamableHTTP(ctx context.Context, endpoint string, headers map[string]string, client *http.Client, toolName string, args json.RawMessage, cleanupTimeout time.Duration) (*CallResult, error) {
	sessionID, initRes, err := streamableSend(ctx, client, endpoint, "", headers, jsonRPCRequest{
		JSONRPC: jsonRPCVersion,
		ID:      0,
		Method:  "initialize",
		Params:  initializeParams(),
	}, true)
	if sessionID != "" {
		defer terminateStreamableSessionBestEffort(ctx, client, endpoint, sessionID, headers, cleanupTimeout)
	}
	if err != nil {
		return nil, err
	}
	if initRes.Error != nil {
		return nil, formatMCPError("initialize", initRes.Error)
	}

	if _, _, err = streamableSend(ctx, client, endpoint, sessionID, headers, jsonRPCRequest{
		JSONRPC: jsonRPCVersion,
		Method:  "notifications/initialized",
	}, false); err != nil {
		return nil, err
	}

	var argsAny any
	if len(args) > 0 {
		if err = json.Unmarshal(args, &argsAny); err != nil {
			return nil, fmt.Errorf("mcp tools/call: arguments are not valid JSON: %w", err)
		}
	}
	_, callRes, err := streamableSend(ctx, client, endpoint, sessionID, headers, jsonRPCRequest{
		JSONRPC: jsonRPCVersion,
		ID:      2,
		Method:  "tools/call",
		Params: map[string]any{
			"name":      toolName,
			"arguments": argsAny,
		},
	}, true)
	if err != nil {
		return nil, err
	}
	if callRes.Error != nil {
		return nil, formatMCPError("tools/call", callRes.Error)
	}
	return parseCallResult(callRes.Result)
}

// parseCallResult decodes the tools/call response envelope.
// The result is { "content": [ {type, ...}, ...], "isError":
// bool }. Text content blocks and the text of embedded text
// resources are concatenated into Result.Text (most agents consume
// a single string); the full Content slice is preserved for callers
// that need to distinguish text / image / resource blocks.
func parseCallResult(raw json.RawMessage) (*CallResult, error) {
	if len(raw) == 0 {
		return &CallResult{}, nil
	}
	var envelope struct {
		StructuredContent json.RawMessage  `json:"structuredContent,omitempty"`
		Content           []map[string]any `json:"content"`
		IsError           bool             `json:"isError"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, fmt.Errorf("parse tools/call result: %w", err)
	}
	out := &CallResult{
		Content:           envelope.Content,
		StructuredContent: envelope.StructuredContent,
		IsError:           envelope.IsError,
	}
	for _, block := range envelope.Content {
		s, ok := blockText(block)
		if !ok {
			continue
		}
		if out.Text != "" {
			out.Text += "\n"
		}
		out.Text += s
	}
	if strings.TrimSpace(out.Text) == "" && len(out.StructuredContent) > 0 && string(out.StructuredContent) != "null" {
		var buf bytes.Buffer
		if err := json.Compact(&buf, out.StructuredContent); err != nil {
			return nil, err
		}
		out.Text = buf.String()
	}
	return out, nil
}

// blockText returns the model-facing text of one content block: a text
// block's text, or the text of an embedded text resource (servers such as
// github-mcp-server return file contents this way, next to a short status
// line). Image, audio, blob and resource_link blocks have no text here.
func blockText(block map[string]any) (string, bool) {
	switch block["type"] {
	case "text":
		s, ok := block["text"].(string)
		return s, ok
	case "resource":
		resource, _ := block["resource"].(map[string]any)
		s, ok := resource["text"].(string)
		return s, ok
	}
	return "", false
}
