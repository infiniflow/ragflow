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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestZoteroRejectsIncompleteListing(t *testing.T) {
	for _, mode := range []string{"sync", "prune"} {
		for _, emptyAt := range []int{0, 1} {
			t.Run(fmt.Sprintf("%s/empty_at_%d", mode, emptyAt), func(t *testing.T) {
				c, starts := zoteroPaginationConnector(t, func(start int) ([]zoteroAPIItem, string) {
					if start == emptyAt {
						return nil, "2"
					}
					return []zoteroAPIItem{zoteroPaginationItem("ONE")}, "2"
				})
				if mode == "prune" {
					s, err := c.OpenPrune(t.Context(), PruneRequest{})
					if s != nil {
						_ = s.Close()
					}
					if err == nil || s != nil {
						t.Fatalf("incomplete prune returned session=%v err=%v; starts=%v", s, err, starts())
					}
					if !strings.Contains(err.Error(), "incomplete") {
						t.Fatalf("unexpected error: %v", err)
					}
				} else {
					s, err := c.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
					if s != nil {
						_ = s.Close()
					}
					if err == nil || s != nil {
						t.Fatalf("incomplete sync returned session=%v err=%v; starts=%v", s, err, starts())
					}
					if !strings.Contains(err.Error(), "incomplete") {
						t.Fatalf("unexpected error: %v", err)
					}
				}
				want := []int{0}
				if emptyAt == 1 {
					want = []int{0, 1}
				}
				if !reflect.DeepEqual(starts(), want) {
					t.Fatalf("starts=%v want=%v", starts(), want)
				}
			})
		}
	}
}

func TestZoteroCompleteListingControls(t *testing.T) {
	for _, tc := range []struct {
		name       string
		page       func(int) ([]zoteroAPIItem, string)
		wantIDs    []string
		wantStarts []int
	}{
		{"empty_library", func(int) ([]zoteroAPIItem, string) { return nil, "0" }, nil, []int{0}},
		{"empty_library_invalid_header", func(int) ([]zoteroAPIItem, string) { return nil, "unknown" }, nil, []int{0}},
		{"empty_library_no_header", func(int) ([]zoteroAPIItem, string) { return nil, "" }, nil, []int{0}},
		{"two_pages", func(start int) ([]zoteroAPIItem, string) {
			if start == 0 {
				return []zoteroAPIItem{zoteroPaginationItem("ONE")}, "2"
			}
			return []zoteroAPIItem{zoteroPaginationItem("TWO")}, "2"
		}, []string{"zotero:123:ONE", "zotero:123:TWO"}, []int{0, 1}},
		{"total_shrinks_to_current_offset", func(start int) ([]zoteroAPIItem, string) {
			if start == 0 {
				return []zoteroAPIItem{zoteroPaginationItem("ONE")}, "2"
			}
			return nil, "1"
		}, []string{"zotero:123:ONE"}, []int{0, 1}},
		{"filtered_page_advances", func(start int) ([]zoteroAPIItem, string) {
			if start == 0 {
				item := zoteroPaginationItem("HTML")
				item.Data.Filename, item.Data.ContentType = "snapshot.html", "text/html"
				return []zoteroAPIItem{item}, "2"
			}
			return []zoteroAPIItem{zoteroPaginationItem("TWO")}, "2"
		}, []string{"zotero:123:TWO"}, []int{0, 1}},
		{"one_page_no_header", func(int) ([]zoteroAPIItem, string) {
			return []zoteroAPIItem{zoteroPaginationItem("ONE")}, ""
		}, []string{"zotero:123:ONE"}, []int{0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, starts := zoteroPaginationConnector(t, tc.page)
			s, err := c.OpenPrune(t.Context(), PruneRequest{})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var got []string
			for {
				b, err := s.NextBatch(t.Context())
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, d := range b.Documents {
					got = append(got, d.SourceID)
				}
			}
			if !reflect.DeepEqual(got, tc.wantIDs) {
				t.Fatalf("IDs=%v want=%v", got, tc.wantIDs)
			}
			if !reflect.DeepEqual(starts(), tc.wantStarts) {
				t.Fatalf("starts=%v want=%v", starts(), tc.wantStarts)
			}
		})
	}
}

func zoteroPaginationItem(key string) zoteroAPIItem {
	return zoteroAPIItem{Key: key, Data: zoteroItemData{ItemType: "attachment", Filename: key + ".pdf", ContentType: "application/pdf", DateModified: "2026-01-01T00:00:00Z"}}
}

// Redirect only the HTTP transport boundary to httptest. The production
// defaultListAttachmentItems, header parsing and record collector remain real.
func zoteroPaginationConnector(t *testing.T, page func(int) ([]zoteroAPIItem, string)) (*ZoteroConnector, func() []int) {
	t.Helper()
	var starts []int
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/users/123/items" || r.URL.Query().Get("itemType") != "attachment" || r.URL.Query().Get("limit") != "100" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		if r.Header.Get("Zotero-API-Key") != "test-key" || r.Header.Get("Zotero-API-Version") != "3" {
			t.Error("missing Zotero headers")
		}
		start, err := strconv.Atoi(r.URL.Query().Get("start"))
		if err != nil {
			t.Errorf("invalid start: %v", err)
			http.Error(w, "invalid start", http.StatusBadRequest)
			return
		}
		mu.Lock()
		starts = append(starts, start)
		mu.Unlock()
		items, total := page(start)
		if total != "" {
			w.Header().Set("Total-Results", total)
		}
		w.Header().Set("Content-Type", "application/json")
		if items == nil {
			items = []zoteroAPIItem{}
		}
		_ = json.NewEncoder(w).Encode(items)
	}))
	t.Cleanup(server.Close)
	target, _ := url.Parse(server.URL)
	c, err := NewZoteroConnector(map[string]any{"zotero_user_id": "123", "credentials": map[string]any{"zotero_api_key": "test-key"}})
	if err != nil {
		t.Fatal(err)
	}
	c.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "api.zotero.org" {
			return nil, fmt.Errorf("unexpected host %s", req.URL.Host)
		}
		local := req.Clone(req.Context())
		local.URL.Scheme, local.URL.Host = target.Scheme, target.Host
		return server.Client().Transport.RoundTrip(local)
	})}
	return c, func() []int {
		mu.Lock()
		defer mu.Unlock()
		return append([]int(nil), starts...)
	}
}
