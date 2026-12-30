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

// Package octen implements the Octen web search request/response contract. It
// is a leaf package, like internal/service/youcom, so that the chat pipeline
// (internal/service) and the Agent tool (internal/agent/tool) share one
// implementation without an import cycle.
package octen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"ragflow/internal/common"
)

// SearchEndpoint is the Octen web search API: https://docs.octen.ai/api-reference/search
const SearchEndpoint = "https://api.octen.ai/search"

// maxQueryRunes is the API's limit on query length, counted in characters. A
// longer query is rejected with HTTP 400.
const maxQueryRunes = 1000

// Result is one search result. The Agent tool returns the same JSON to the model.
type Result struct {
	Title         string `json:"title"`
	URL           string `json:"url"`
	Highlight     string `json:"highlight"`
	TimePublished string `json:"time_published,omitempty"`
}

// Fetcher performs the HTTP POST for one request and returns the raw response
// body. Callers own the transport concerns (status check, response-body cap,
// error wording), and Search returns their errors unchanged.
type Fetcher func(ctx context.Context, endpoint string, headers map[string]string, body []byte) ([]byte, error)

// Request carries one search query and its settings.
type Request struct {
	Endpoint string
	APIKey   string
	Query    string
	Count    int
	// TimeRange is "day", "week", "month" or "year"; blank means no limit.
	TimeRange string
}

type requestBody struct {
	Query     string          `json:"query"`
	Count     int             `json:"count"`
	Highlight highlightOption `json:"highlight"`
	TimeRange string          `json:"time_range,omitempty"`
}

type highlightOption struct {
	Enable bool `json:"enable"`
}

// Search issues one Octen search and returns its results.
func Search(ctx context.Context, fetch Fetcher, req Request) ([]Result, error) {
	body, err := json.Marshal(requestBody{
		Query: common.TruncateRunes(req.Query, maxQueryRunes),
		Count: req.Count,
		// Highlights are the text both callers quote, so the request does not
		// rely on the server-side default.
		Highlight: highlightOption{Enable: true},
		TimeRange: req.TimeRange,
	})
	if err != nil {
		return nil, fmt.Errorf("octen: encode request: %w", err)
	}
	responseBody, err := fetch(ctx, req.Endpoint, map[string]string{
		"Accept":        "application/json",
		"Authorization": "Bearer " + req.APIKey,
		"Content-Type":  "application/json",
		"User-Agent":    "ragflow-web-search",
	}, body)
	if err != nil {
		return nil, err
	}
	return decodeResults(responseBody)
}

// decodeResults reads data.results. A missing results list is an empty answer;
// a missing data object is an error. Octen reports a failure as a non-zero code,
// and only that code reaches the error, never upstream text.
func decodeResults(body []byte) ([]Result, error) {
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, errors.New("octen: response is not valid JSON")
	}
	if envelope == nil {
		return nil, errors.New("octen: response must be an object")
	}
	if codeValue, ok := envelope["code"]; ok {
		var code *int
		if err := json.Unmarshal(codeValue, &code); err != nil || code == nil {
			return nil, errors.New("octen: response field code must be an integer")
		}
		if *code != 0 {
			return nil, fmt.Errorf("octen: search failed (code %d)", *code)
		}
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(envelope["data"], &data); err != nil || data == nil {
		return nil, errors.New("octen: response field data must be an object")
	}
	resultsValue, ok := data["results"]
	if !ok {
		return []Result{}, nil
	}
	var items []*Result
	if err := json.Unmarshal(resultsValue, &items); err != nil || items == nil || slices.Contains(items, nil) {
		return nil, errors.New("octen: response field data.results must be an array of results")
	}
	results := make([]Result, len(items))
	for i, item := range items {
		results[i] = *item
	}
	return results, nil
}
