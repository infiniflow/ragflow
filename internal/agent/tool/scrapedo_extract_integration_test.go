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

//go:build integration

package tool

import (
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
)

// scrapeDoLiveTransport records the status and the credit cost of each real
// request. It never stores the request URL, which carries the API key.
type scrapeDoLiveTransport struct {
	statuses []int
	cost     int
}

func (tr *scrapeDoLiveTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		tr.statuses = append(tr.statuses, 0)
		return nil, err
	}
	tr.statuses = append(tr.statuses, resp.StatusCode)
	if cost, err := strconv.Atoi(resp.Header.Get("Scrape.do-Request-Cost")); err == nil {
		tr.cost += cost
	}
	return resp, nil
}

// TestScrapeDoExtractLive checks the real API contract through the tool. It
// uses Scrape.do credits, so it runs only when SCRAPEDO_TEST_API_KEY is set.
func TestScrapeDoExtractLive(t *testing.T) {
	key := strings.TrimSpace(os.Getenv("SCRAPEDO_TEST_API_KEY"))
	if key == "" {
		t.Skip("set SCRAPEDO_TEST_API_KEY to call the real Scrape.do API")
	}
	total := 0
	for _, tc := range []struct {
		name, url   string
		config      scrapeDoExtractConfig
		noRequest   bool
		wantContent string
		wantError   string
	}{
		{name: "plain page", url: "https://example.com/", config: scrapeDoExtractConfig{APIKey: key}, wantContent: "domain"},
		// The quotes on this page exist only after its JavaScript has run. The site
		// also redirects it, and Scrape.do then relays the site's 308.
		{name: "render", url: "https://quotes.toscrape.com/js/", config: scrapeDoExtractConfig{APIKey: key, Render: true}, wantContent: "Albert Einstein"},
		{name: "super", url: "https://example.com/", config: scrapeDoExtractConfig{APIKey: key, Super: true}, wantContent: "domain"},
		{name: "wrong key", url: "https://example.com/", config: scrapeDoExtractConfig{APIKey: "ragflow-invalid-key"}, wantError: "check the API key and the credits of the Scrape.do account (HTTP 401)"},
		{name: "missing page", url: "https://quotes.toscrape.com/ragflow-missing-page", config: scrapeDoExtractConfig{APIKey: key}, wantError: "the page was not found, check the URL (HTTP 404)"},
		{name: "local address", url: "http://127.0.0.1/", config: scrapeDoExtractConfig{APIKey: key}, noRequest: true, wantError: "not a public web address"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := &scrapeDoLiveTransport{}
			helper := NewHTTPHelper().WithClient(&http.Client{Transport: transport, Timeout: scrapeDoClientTimeout})
			env := runScrapeDo(t, t.Context(), newScrapeDoExtractTool(helper, tc.config), scrapeDoCall(tc.url))
			total += transport.cost
			if strings.Contains(env.Error+env.Content+env.URL+env.Title+env.RequestID, key) {
				t.Fatal("the API key leaked into the result")
			}
			t.Logf("HTTP=%v cost=%d request_id_set=%v title=%q content_chars=%d error=%q", transport.statuses, transport.cost, env.RequestID != "", env.Title, env.ContentChars, env.Error)

			wantRequests := 1
			if tc.noRequest {
				wantRequests = 0
			}
			if len(transport.statuses) != wantRequests {
				t.Errorf("requests = %d, want %d", len(transport.statuses), wantRequests)
			}
			if tc.wantError != "" {
				if !strings.Contains(env.Error, tc.wantError) || env.Content != "" {
					t.Errorf("error = %q, want it to contain %q", env.Error, tc.wantError)
				}
				return
			}
			if env.Error != "" || !strings.Contains(env.Content, tc.wantContent) {
				t.Errorf("error = %q, content contains %q = %v", env.Error, tc.wantContent, strings.Contains(env.Content, tc.wantContent))
			}
		})
	}
	t.Logf("total cost: %d Scrape.do credits", total)
}
