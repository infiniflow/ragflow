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
	"io"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

const searchPromptMaxTokens = 200000

// Reject search API responses larger than 4 MiB to bound memory use.
const searchMaxResponseBytes = 4 << 20

var googleSearchTimePeriodValues = []string{
	"any", "last_hour", "last_day", "last_week", "last_month", "last_year",
}

// initSearchToolBase normalizes an HTTPHelper, API key, default filter value,
// and default Top N shared across search tool constructors.
func initSearchToolBase(h *HTTPHelper, noRedirect bool, apiKey, filter, fallbackFilter string, topN, defaultTopN int) (*HTTPHelper, string, string, int) {
	if h == nil {
		if noRedirect {
			h = newNoRedirectHTTPHelper()
		} else {
			h = NewHTTPHelper()
		}
	}
	if filter == "" {
		filter = fallbackFilter
	}
	if topN <= 0 {
		topN = defaultTopN
	}
	return h, strings.TrimSpace(apiKey), filter, topN
}

// newNoRedirectHTTPHelper returns an HTTPHelper that refuses redirects so an
// upstream 3xx response cannot forward API keys or queries to another host.
func newNoRedirectHTTPHelper() *HTTPHelper {
	helper := NewHTTPHelper()
	helper.client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return helper
}

// readBoundedBody reads at most maxBytes from r, failing if the upstream body
// exceeds the limit.
func readBoundedBody(r io.Reader, maxBytes int64, provider, readErrMsg string) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		if readErrMsg != "" {
			return nil, fmt.Errorf("%s: %s", provider, readErrMsg)
		}
		return nil, fmt.Errorf("%s: read response: %w", provider, err)
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%s: response body exceeds %d bytes", provider, maxBytes)
	}
	return raw, nil
}

// formatSearchStatusError maps a non-2xx HTTP status to a fixed provider error
// message using overrides, never echoing the upstream response body.
func formatSearchStatusError(provider string, status int, overrides map[int]string, fallbackFmt string) error {
	if msg, ok := overrides[status]; ok {
		return fmt.Errorf("%s: %s", provider, msg)
	}
	return fmt.Errorf(fallbackFmt, provider, status)
}

// formatSearchTransportError maps a failed HTTP round trip to a fixed message
// so endpoint URLs and credentials never leak into tool output.
func formatSearchTransportError(provider string, err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("%s: search canceled", provider)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%s: search timed out; retry", provider)
	default:
		return fmt.Errorf("%s: search request failed; verify network access, then retry", provider)
	}
}

// validateSearchEnumArg normalizes case and whitespace, returning fallback when
// blank and an error when outside allowed. When quotedContract is true, the
// error preserves the "<provider>: <name> <val> is not supported, it should be
// one of <allowed>" format used by Search1API/Sofya/You.com.
func validateSearchEnumArg(provider, name, value string, allowed []string, fallback string, quotedContract bool) (string, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" {
		return fallback, nil
	}
	if slices.Contains(allowed, v) {
		return v, nil
	}
	if quotedContract {
		return "", fmt.Errorf("%s: %s %q is not supported, it should be one of %v", provider, name, value, allowed)
	}
	return "", fmt.Errorf("%s: %s must be one of %v", provider, name, allowed)
}

func parseSearchEnumArg(provider, name, value string, allowed []string, fallback string) (string, error) {
	return validateSearchEnumArg(provider, name, value, allowed, fallback, false)
}

// parseClampedIntArg parses an optional numeric argument loosely and clamps it
// to [minVal, maxVal], falling back to defaultVal when missing or invalid.
// When allowFloatString is false, string inputs must parse as base-10 integers.
func parseClampedIntArg(value any, defaultVal, minVal, maxVal int, allowFloatString bool) int {
	n := float64(defaultVal)
	switch v := value.(type) {
	case float64:
		if !math.IsNaN(v) {
			n = v
		}
	case string:
		trimmed := strings.TrimSpace(v)
		if allowFloatString {
			if parsed, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(parsed) {
				n = parsed
			}
		} else if parsed, err := strconv.Atoi(trimmed); err == nil {
			n = float64(parsed)
		}
	}
	return int(min(max(n, float64(minVal)), float64(maxVal)))
}

// getSearchJSON calls an open JSON API and decodes its answer into out. An
// answer other than 2xx carries the API's own error message when it sends one
// as {"error": "..."}, because that message tells the model what to change. Use
// formatSearchStatusError for an API whose errors may hold a key or a query.
func getSearchJSON(ctx context.Context, h *HTTPHelper, provider, requestURL, userAgent string, out any) error {
	resp, err := h.Do(ctx, http.MethodGet, requestURL, "", "", map[string]string{
		"Accept":     "application/json",
		"User-Agent": userAgent,
	})
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(resp.Body).Decode(&apiErr) == nil && strings.TrimSpace(apiErr.Error) != "" {
			return fmt.Errorf("%s: upstream returned %d: %s", provider, resp.StatusCode, apiErr.Error)
		}
		return fmt.Errorf("%s: upstream returned %d", provider, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("%s: decode response: %w", provider, err)
	}
	return nil
}

// pickSearchFields copies the named fields of a record that have a value.
func pickSearchFields(record map[string]any, fields []string) map[string]any {
	out := make(map[string]any, len(fields))
	for _, key := range fields {
		if value, ok := record[key]; ok && value != nil {
			out[key] = value
		}
	}
	return out
}

// marshalSearchEnvelope encodes the result of a tool whose envelope has keys of
// its own instead of "results".
func marshalSearchEnvelope(provider string, envelope map[string]any) string {
	b, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Sprintf(`{"_ERROR":"%s: marshal result: %s"}`, provider, err)
	}
	return string(b)
}

type searchJSONEnvelope struct {
	Results []map[string]any `json:"results"`
	Error   string           `json:"_ERROR,omitempty"`
}

func marshalSearchResults(results []map[string]any) string {
	b, _ := json.Marshal(searchJSONEnvelope{Results: results})
	return string(b)
}

func marshalSearchError(err error) string {
	b, _ := json.Marshal(searchJSONEnvelope{Error: err.Error()})
	return string(b)
}

type searchSpecConfig struct {
	Provider      string
	QueryFormKey  string
	FilterKey     string
	FilterLabel   string
	FilterDesc    string
	FilterOptions []string
	JSONDesc      string
}

func buildSearchToolComponentSpec(cfg searchSpecConfig) ComponentSpec {
	queryKey := cfg.QueryFormKey
	if queryKey == "" {
		queryKey = "query"
	}
	spec := ComponentSpec{
		Inputs: map[string]string{
			"query": fmt.Sprintf("The search keywords to execute with %s.", cfg.Provider),
		},
		Outputs: map[string]string{
			"formalized_content": fmt.Sprintf("Rendered %s references for downstream prompts.", cfg.Provider),
			"json":               cfg.JSONDesc,
		},
		InputForm: map[string]any{
			queryKey: map[string]any{"name": "Query", "type": "line"},
		},
	}
	// A provider without a filter leaves FilterKey empty.
	if cfg.FilterKey != "" {
		spec.Inputs[cfg.FilterKey] = cfg.FilterDesc
		spec.InputForm[cfg.FilterKey] = map[string]any{
			"name":    cfg.FilterLabel,
			"type":    "options",
			"value":   "any",
			"options": cfg.FilterOptions,
		}
	}
	return spec
}
