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
	"encoding/json"
	"errors"
	"fmt"
	neturl "net/url"
	"strings"

	"github.com/cloudwego/eino/schema"
	"github.com/eino-contrib/jsonschema"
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
