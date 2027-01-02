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

package tool

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	neturl "net/url"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"

	"ragflow/internal/agent/runtime"
)

// webExtractMaxURLBytes bounds the url the model or the node may send.
const webExtractMaxURLBytes = 2048

const webExtractSchema = `{
  "type": "object",
  "properties": {
    "url": {"type": "string", "description": "The absolute http or https URL of the page to read."}
  },
  "required": ["url"]
}`

type webExtractArgs struct {
	URL string `json:"url"`
}

// webExtractEnvelope is what the model and the Canvas component see of a tool
// that reads one page. On a failure only _ERROR and, when the vendor sent one,
// request_id are set.
type webExtractEnvelope struct {
	URL          string `json:"url"`
	Title        string `json:"title"`
	Content      string `json:"content"`
	ContentChars int    `json:"content_chars"`
	Truncated    bool   `json:"truncated"`
	RequestID    string `json:"request_id"`
	Error        string `json:"_ERROR,omitempty"`
}

func webExtractErrJSON(message, requestID string) string {
	return anySearchJSON(webExtractEnvelope{RequestID: requestID, Error: message})
}

// webExtractToolInfo describes a tool whose only model-visible input is a url.
func webExtractToolInfo(vendor, name, description string) (*schema.ToolInfo, error) {
	params := &jsonschema.Schema{}
	if err := json.Unmarshal([]byte(webExtractSchema), params); err != nil {
		return nil, fmt.Errorf("%s: parse schema: %w", vendor, err)
	}
	return &schema.ToolInfo{
		Name:        name,
		Desc:        description,
		ParamsOneOf: schema.NewParamsOneOfByJSONSchema(params),
	}, nil
}

// webExtractPageURL returns the validated url of a call. A call without one
// uses the url set on the node.
func webExtractPageURL(vendor, argsJSON, defaultURL string) (string, error) {
	var args webExtractArgs
	if strings.TrimSpace(argsJSON) == "" {
		argsJSON = "{}"
	}
	if err := json.Unmarshal([]byte(argsJSON), &args); err != nil {
		return "", fmt.Errorf("%s: parse arguments: %w", vendor, err)
	}
	pageURL := strings.TrimSpace(args.URL)
	if pageURL == "" {
		pageURL = strings.TrimSpace(defaultURL)
	}
	if pageURL == "" {
		return "", fmt.Errorf("%s: url is required", vendor)
	}
	if err := webExtractURLError(pageURL); err != nil {
		return "", fmt.Errorf("%s: %w", vendor, err)
	}
	return pageURL, nil
}

// webExtractURLError rejects a url a tool should not send to a third party. The
// vendor fetches the page itself, so an internal address would only leak an
// internal name, and a credentialed url would hand over the credentials. The
// errors never repeat the url, which may carry either.
func webExtractURLError(raw string) error {
	if len(raw) > webExtractMaxURLBytes {
		return fmt.Errorf("url is longer than %d bytes", webExtractMaxURLBytes)
	}
	u, err := neturl.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return errors.New("url must be an absolute http or https URL")
	}
	if u.User != nil {
		return errors.New("url must not contain credentials")
	}
	if !anySearchPublicHost(u.Hostname()) {
		return errors.New("url host is not a public web address")
	}
	return nil
}

// Tracing and redirects can expose the key. Retrying a failed connection
// can bill the same page twice, so use a fresh connection for each request.
func newWebExtractClient(h *HTTPHelper, timeout time.Duration) *http.Client {
	var client http.Client
	if h != nil && h.client != nil {
		client = *h.client
	} else {
		transport := NewHTTPHelper().baseTransport
		transport.DisableKeepAlives = true
		client = http.Client{Transport: transport, Timeout: timeout}
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func webExtractContainsKey(key string, fields ...string) bool {
	encoded := neturl.QueryEscape(key)
	for _, field := range fields {
		if strings.Contains(field, key) || strings.Contains(field, encoded) {
			return true
		}
	}
	return false
}

// webMarkdownEscape matches a Markdown backslash escape, as in "A \| B".
var webMarkdownEscape = regexp.MustCompile("\\\\([!-/:-@\\[-`{-~])")

func unescapeWebMarkdown(text string) string {
	return webMarkdownEscape.ReplaceAllString(text, "$1")
}

func markdownContainsKey(key, text string) bool {
	return webExtractContainsKey(key, text) ||
		(strings.Contains(text, `\`) && webExtractContainsKey(key, unescapeWebMarkdown(text)))
}

// A node's configured URL takes precedence over an upstream url, except
// during debugging where the form supplies it. Never silently drop a missing
// variable: the remainder may point at a different page.
func resolveWebExtractInputs(ctx context.Context, inputs map[string]any, defaultURL string) (map[string]any, error) {
	if strings.TrimSpace(defaultURL) == "" || runtime.IsComponentDebug(ctx) && inputs["url"] != nil {
		return inputs, nil
	}
	state, err := runtime.GetStateFromContext(ctx)
	if err != nil || state == nil {
		return inputs, nil
	}
	pageURL, err := runtime.ResolveTemplate(defaultURL, state)
	if err != nil {
		return nil, err
	}
	resolved := maps.Clone(inputs)
	if resolved == nil {
		resolved = make(map[string]any, 1)
	}
	resolved["url"] = pageURL
	return resolved, nil
}

// Preserve line breaks in the citation chunk because joining lines changes Markdown.
func markdownPageReferences(envelope map[string]any) ([]map[string]any, []map[string]any) {
	pageURL, content := searchReferenceText(envelope["url"]), searchReferenceText(envelope["content"])
	if content == "" || !isAnySearchHTTPURL(pageURL) {
		return nil, nil
	}
	title := searchReferenceText(envelope["title"])
	documentID, displayID := referenceIDs(pageURL, content)
	return []map[string]any{{
		"id":            displayID,
		"chunk_id":      documentID,
		"content":       content,
		"doc_id":        documentID,
		"document_id":   documentID,
		"docnm_kwd":     title,
		"document_name": title,
		"similarity":    1,
		"score":         1,
		"url":           pageURL,
	}}, []map[string]any{{
		"doc_name": title,
		"doc_id":   documentID,
		"count":    1,
		"url":      pageURL,
	}}
}

// webExtractComponentSpec returns the Canvas surface of a tool that reads one
// page with the named vendor.
func webExtractComponentSpec(vendorName string) ComponentSpec {
	return ComponentSpec{
		Inputs: map[string]string{
			"url": "The absolute http or https URL of the page to read with " + vendorName + ".",
		},
		Outputs: map[string]string{
			"formalized_content": "The page title, URL and text for downstream prompts.",
			"json":               "The extracted page: url, title, content, content_chars, truncated and request_id.",
		},
		InputForm: map[string]any{
			"url": map[string]any{"name": "URL", "type": "line"},
		},
	}
}

// webExtractComponentOutputs passes the page through as json and renders it for
// downstream prompts. A failure renders nothing; the component adds _ERROR.
func webExtractComponentOutputs(envelope map[string]any) map[string]any {
	page := make(map[string]any, len(envelope))
	for key, value := range envelope {
		if key != "_ERROR" {
			page[key] = value
		}
	}
	return map[string]any{
		"formalized_content": renderAnySearchExtract(page, anySearchPromptMaxTokens),
		"json":               page,
	}
}
