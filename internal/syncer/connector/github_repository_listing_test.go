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

package connector

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestGitHubRepositoryListingFallback(t *testing.T) {
	const (
		orgPath                = "/orgs/test-owner/repos"
		userPath               = "/users/test-owner/repos"
		publicIssuesPath       = "/repos/test-owner/public/issues"
		privateIssuesPath      = "/repos/test-owner/private/issues"
		secondPublicIssuesPath = "/repos/test-owner/another-public-repo/issues"
		publicID               = "https://github.com/test-owner/public/issues/1"
		privateID              = "https://github.com/test-owner/private/issues/1"
		secondPublicID         = "https://github.com/test-owner/another-public-repo/issues/1"
	)
	for _, tc := range []struct {
		name         string
		firstError   int
		secondError  int
		wantRequests []string
		wantIDs      []string
	}{
		{
			name:         "first page 503",
			firstError:   http.StatusServiceUnavailable,
			wantRequests: []string{orgPath + ":1"},
		},
		{
			name:         "second page 503",
			secondError:  http.StatusServiceUnavailable,
			wantRequests: []string{orgPath + ":1", orgPath + ":2"},
		},
		{
			name:         "second page 404",
			secondError:  http.StatusNotFound,
			wantRequests: []string{orgPath + ":1", orgPath + ":2"},
		},
		{
			name:         "personal account",
			firstError:   http.StatusNotFound,
			wantRequests: []string{orgPath + ":1", userPath + ":1", userPath + ":2", publicIssuesPath + ":1", secondPublicIssuesPath + ":1"},
			wantIDs:      []string{publicID, secondPublicID},
		},
		{
			name:         "complete organization listing",
			wantRequests: []string{orgPath + ":1", orgPath + ":2", publicIssuesPath + ":1", privateIssuesPath + ":1"},
			wantIDs:      []string{publicID, privateID},
		},
	} {
		for _, prune := range []bool{false, true} {
			mode := "sync"
			if prune {
				mode = "prune"
			}
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				previous := connectorAllowLoopbackForTest
				connectorAllowLoopbackForTest = true
				t.Cleanup(func() { connectorAllowLoopbackForTest = previous })
				var requests []string
				var mu sync.Mutex
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					page := r.URL.Query().Get("page")
					mu.Lock()
					requests = append(requests, r.URL.Path+":"+page)
					mu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					var body string
					switch {
					case r.URL.Path == orgPath && page == "1":
						if tc.firstError != 0 {
							http.Error(w, http.StatusText(tc.firstError), tc.firstError)
							return
						}
						w.Header().Set("Link", "<"+orgPath+"?page=2>; rel=\"next\"")
						body = `[{"full_name":"test-owner/public"}]`
					case r.URL.Path == orgPath && page == "2":
						if tc.secondError != 0 {
							http.Error(w, http.StatusText(tc.secondError), tc.secondError)
							return
						}
						body = `[{"full_name":"test-owner/private"}]`
					case r.URL.Path == userPath && page == "1":
						w.Header().Set("Link", "<"+userPath+"?page=2>; rel=\"next\"")
						body = `[{"full_name":"test-owner/public"}]`
					case r.URL.Path == userPath && page == "2":
						body = `[{"full_name":"test-owner/another-public-repo"}]`
					case page == "1" && (r.URL.Path == publicIssuesPath || r.URL.Path == privateIssuesPath || r.URL.Path == secondPublicIssuesPath):
						repository := strings.TrimPrefix(strings.TrimSuffix(r.URL.Path, "/issues"), "/repos/")
						body = `[{"number":1,"title":"Issue","html_url":"https://github.com/` + repository + `/issues/1"}]`
					default:
						t.Errorf("unexpected GitHub API request: %s", r.URL)
						http.NotFound(w, r)
						return
					}
					_, _ = io.WriteString(w, body)
				}))
				t.Cleanup(server.Close)
				c, err := NewGitHubConnector(map[string]any{
					"repository_owner":      "test-owner",
					"include_pull_requests": false,
					"credentials":           map[string]any{"github_access_token": "fixture-token"},
				})
				if err != nil {
					t.Fatal(err)
				}
				c.baseURL = server.URL

				var ids []string
				wantError := tc.firstError
				if tc.secondError != 0 {
					wantError = tc.secondError
				}
				if tc.wantIDs != nil {
					wantError = 0
				}
				var openErr error
				if prune {
					s, err := c.OpenPrune(t.Context(), PruneRequest{})
					openErr = err
					if s != nil {
						defer s.Close()
						batch, err := s.NextBatch(t.Context())
						if err != nil {
							t.Fatalf("read prune batch: %v", err)
						}
						for _, doc := range batch.Documents {
							ids = append(ids, doc.SourceID)
						}
					}
				} else {
					s, err := c.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
					openErr = err
					if s != nil {
						defer s.Close()
						batch, err := s.NextBatch(t.Context())
						if err != nil {
							t.Fatalf("read sync batch: %v", err)
						}
						for _, doc := range batch.Documents {
							ids = append(ids, doc.SourceID)
						}
					}
				}
				if wantError == 0 {
					if openErr != nil || !slices.Equal(ids, tc.wantIDs) {
						t.Errorf("open error=%v; IDs=%v, want %v", openErr, ids, tc.wantIDs)
					}
				} else {
					var apiErr *githubAPIError
					if !errors.As(openErr, &apiErr) || apiErr.Status != wantError || len(ids) != 0 {
						t.Errorf("open error=%v; IDs=%v, want HTTP %d and no IDs", openErr, ids, wantError)
					}
				}
				mu.Lock()
				defer mu.Unlock()
				if !slices.Equal(requests, tc.wantRequests) {
					t.Errorf("requests=%v, want %v", requests, tc.wantRequests)
				}
			})
		}
	}
}
