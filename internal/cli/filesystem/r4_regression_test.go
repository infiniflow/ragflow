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

package filesystem

import (
	stdctx "context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

type fakeHTTPClient struct {
	requests []string
	total    int
}

func (f *fakeHTTPClient) Request(method, path, authKind string, headers map[string]string, jsonBody map[string]interface{}) (*HTTPResponse, error) {
	f.requests = append(f.requests, path)
	u, _ := url.Parse(path)
	page, _ := strconv.Atoi(u.Query().Get("page"))
	pageSize, _ := strconv.Atoi(u.Query().Get("page_size"))
	start := (page - 1) * pageSize
	files := []map[string]interface{}{}
	for i := start; i < start+pageSize && i < f.total; i++ {
		files = append(files, map[string]interface{}{
			"id": fmt.Sprintf("id-%d", i), "name": fmt.Sprintf("file-%d.txt", i),
			"type": "file", "size": float64(1),
		})
	}
	body, _ := json.Marshal(map[string]interface{}{
		"code": 0,
		"data": map[string]interface{}{"total": f.total, "files": files},
	})
	return &HTTPResponse{StatusCode: 200, Body: body}, nil
}

func (f *fakeHTTPClient) UploadMultipart(path, contentType string, body io.Reader) error {
	return nil
}

func TestListFilesTraversesAllPages(t *testing.T) {
	client := &fakeHTTPClient{total: 250}
	p := NewFileProvider(client)
	res, err := p.listFilesByParentID(stdctx.Background(), "x", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Nodes) != 250 {
		t.Fatalf("internal traversal got %d nodes, want all 250", len(res.Nodes))
	}
}

func TestListFilesHonorsOffsetWindow(t *testing.T) {
	client := &fakeHTTPClient{total: 250}
	p := NewFileProvider(client)
	res, err := p.listFilesByParentID(stdctx.Background(), "x", "", &ListOptions{Limit: 50, Offset: 125})
	if err != nil {
		t.Fatal(err)
	}
	// The window is computed over the visible rows, and the server counts hidden
	// ones, so every page has to be read before the offset can be applied.
	if len(client.requests) != 3 {
		t.Fatalf("offset window should read all three pages, requests: %v", client.requests)
	}
	if len(res.Nodes) != 50 {
		t.Fatalf("offset window returned %d nodes, want 50", len(res.Nodes))
	}
	if res.Total != 250 {
		t.Fatalf("offset window reported total %d, want 250", res.Total)
	}
	if res.Nodes[0].Name != "file-125.txt" || res.Nodes[49].Name != "file-174.txt" {
		t.Fatalf("offset window returned %s through %s, want file-125.txt through file-174.txt", res.Nodes[0].Name, res.Nodes[49].Name)
	}
}

func TestListFilesOffsetWindowCrossesPageBoundary(t *testing.T) {
	client := &fakeHTTPClient{total: 250}
	p := NewFileProvider(client)
	res, err := p.listFilesByParentID(stdctx.Background(), "x", "", &ListOptions{Limit: 30, Offset: 90})
	if err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 3 {
		t.Fatalf("expected the whole listing to be read, got %v", client.requests)
	}
	if len(res.Nodes) != 30 {
		t.Fatalf("got %d nodes, want 30", len(res.Nodes))
	}
	for i, node := range res.Nodes {
		if want := fmt.Sprintf("file-%d.txt", 90+i); node.Name != want {
			t.Fatalf("node %d = %s, want %s", i, node.Name, want)
		}
	}
}

type laterPageErrorClient struct{ fakeHTTPClient }

func (f *laterPageErrorClient) Request(method, path, authKind string, headers map[string]string, body map[string]interface{}) (*HTTPResponse, error) {
	u, _ := url.Parse(path)
	if u.Query().Get("page") == "2" {
		return &HTTPResponse{Body: []byte(`{"code":100,"message":"unavailable"}`)}, nil
	}
	return f.fakeHTTPClient.Request(method, path, authKind, headers, body)
}
func TestListFilesPropagatesLaterPageError(t *testing.T) {
	client := &laterPageErrorClient{fakeHTTPClient{total: 250}}
	p := NewFileProvider(client)
	if _, err := p.listFilesByParentID(stdctx.Background(), "x", "", nil); err == nil {
		t.Fatal("later page error must not become a partial successful listing")
	}
}

type rootFolderClient struct{ fakeHTTPClient }

func (f *rootFolderClient) Request(method, path, authKind string, headers map[string]string, body map[string]interface{}) (*HTTPResponse, error) {
	if path == "/files" {
		return &HTTPResponse{Body: []byte(`{"code":0,"data":{"total":250,"files":[],"parent_folder":{"id":"root-1","name":"/"}}}`)}, nil
	}
	resp, err := f.fakeHTTPClient.Request(method, path, authKind, headers, body)
	if err != nil {
		return nil, err
	}
	var v map[string]interface{}
	json.Unmarshal(resp.Body, &v)
	for _, item := range v["data"].(map[string]interface{})["files"].([]interface{}) {
		m := item.(map[string]interface{})
		if m["id"] == "id-200" {
			m["type"] = "folder"
			m["name"] = "tail-folder"
		}
	}
	resp.Body, _ = json.Marshal(v)
	return resp, nil
}
func TestGetFolderIDByNameFindsFolderPastFirstPage(t *testing.T) {
	p := NewFileProvider(&rootFolderClient{fakeHTTPClient{total: 250}})
	id, err := p.getFolderIDByName(stdctx.Background(), "tail-folder")
	if err != nil || id != "id-200" {
		t.Fatalf("late folder lookup: %q, %v", id, err)
	}
}

func TestFilePageRequestsCarryStableSort(t *testing.T) {
	client := &fakeHTTPClient{total: 250}
	p := NewFileProvider(client)
	if _, err := p.listFilesByParentID(stdctx.Background(), "x", "", nil); err != nil {
		t.Fatal(err)
	}
	if len(client.requests) < 3 {
		t.Fatalf("expected every page to be requested, got %v", client.requests)
	}
	for _, req := range client.requests {
		u, err := url.Parse(req)
		if err != nil {
			t.Fatalf("parse %q: %v", req, err)
		}
		if got := u.Query().Get("sort"); got != "create_time:desc,id:asc" {
			t.Fatalf("page sort = %q, want create_time:desc,id:asc (%s)", got, req)
		}
	}
}

type rootEnvelopeClient struct {
	fakeHTTPClient
	envelope string
}

func (f *rootEnvelopeClient) Request(method, path, authKind string, headers map[string]string, body map[string]interface{}) (*HTTPResponse, error) {
	if path == "/files" {
		return &HTTPResponse{StatusCode: 200, Body: []byte(f.envelope)}, nil
	}
	return f.fakeHTTPClient.Request(method, path, authKind, headers, body)
}

func TestRootListingUsesParentFolderID(t *testing.T) {
	client := &rootEnvelopeClient{
		fakeHTTPClient: fakeHTTPClient{total: 3},
		envelope:       `{"code":0,"data":{"total":3,"files":[],"parent_folder":{"id":"root-42","name":"/"}}}`,
	}
	p := NewFileProvider(client)
	if _, err := p.listRootFolder(stdctx.Background(), nil); err != nil {
		t.Fatalf("root listing failed: %v", err)
	}
	pages := 0
	for _, req := range client.requests {
		if !strings.HasPrefix(req, "/files?") {
			continue
		}
		pages++
		u, err := url.Parse(req)
		if err != nil {
			t.Fatalf("parse %q: %v", req, err)
		}
		if got := u.Query().Get("parent_id"); got != "root-42" {
			t.Fatalf("page parent_id = %q, want the parent_folder id root-42 (%s)", got, req)
		}
	}
	if pages == 0 {
		t.Fatalf("no page request recorded: %v", client.requests)
	}
}

type failingFilesProvider struct{}

func (failingFilesProvider) Name() string              { return "files" }
func (failingFilesProvider) Description() string       { return "file manager" }
func (failingFilesProvider) Supports(path string) bool { return strings.HasPrefix(path, "files") }
func (failingFilesProvider) List(stdctx.Context, string, *ListOptions) (*Result, error) {
	return nil, fmt.Errorf("page 2 unavailable")
}
func (failingFilesProvider) Search(stdctx.Context, string, *SearchOptions) (*Result, error) {
	return nil, nil
}
func (failingFilesProvider) Cat(stdctx.Context, string) ([]byte, error) { return nil, nil }

func TestEngineRootListingPropagatesFilesError(t *testing.T) {
	engine := NewEngine()
	engine.RegisterProvider(failingFilesProvider{})
	if _, err := engine.Execute(stdctx.Background(), &Command{Type: CommandList, Path: ""}); err == nil {
		t.Fatal("root listing must not report success when the files provider fails")
	}
}

type fixedRowsClient struct {
	rows  []map[string]interface{}
	fail  func(page int) bool
	calls []string
}

func (f *fixedRowsClient) Request(method, path, authKind string, headers map[string]string, body map[string]interface{}) (*HTTPResponse, error) {
	f.calls = append(f.calls, path)
	if path == "/files" {
		return &HTTPResponse{StatusCode: 200, Body: []byte(`{"code":0,"data":{"total":0,"files":[],"parent_folder":{"id":"root-1"}}}`)}, nil
	}
	u, _ := url.Parse(path)
	page, _ := strconv.Atoi(u.Query().Get("page"))
	pageSize, _ := strconv.Atoi(u.Query().Get("page_size"))
	if f.fail != nil && f.fail(page) {
		return &HTTPResponse{StatusCode: 503, Body: []byte(`{"message":"unavailable"}`)}, nil
	}
	start := (page - 1) * pageSize
	end := start + pageSize
	if start > len(f.rows) {
		start = len(f.rows)
	}
	if end > len(f.rows) {
		end = len(f.rows)
	}
	out, _ := json.Marshal(map[string]interface{}{
		"code": 0,
		"data": map[string]interface{}{"total": len(f.rows), "files": f.rows[start:end]},
	})
	return &HTTPResponse{StatusCode: 200, Body: out}, nil
}

func (f *fixedRowsClient) UploadMultipart(path, contentType string, body io.Reader) error { return nil }

func nodeNames(nodes []*Node) []string {
	names := make([]string, 0, len(nodes))
	for _, node := range nodes {
		names = append(names, node.Name)
	}
	return names
}

func TestListFilesAppliesWindowToVisibleEntries(t *testing.T) {
	client := &fixedRowsClient{rows: []map[string]interface{}{
		{"id": "hidden", "name": ".knowledgebase", "type": "folder"},
		{"id": "a", "name": "A", "type": "file"},
		{"id": "b", "name": "B", "type": "file"},
	}}
	p := NewFileProvider(client)

	windowed, err := p.listFilesByParentID(stdctx.Background(), "root-1", "", &ListOptions{Limit: 1, Offset: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := nodeNames(windowed.Nodes); len(got) != 1 || got[0] != "B" {
		t.Fatalf("offset 1 limit 1 over the visible listing = %v, want B", got)
	}

	all, err := p.listFilesByParentID(stdctx.Background(), "root-1", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := nodeNames(all.Nodes); len(got) != 2 {
		t.Fatalf("visible listing = %v, want A and B", got)
	}
	if all.Total != 2 {
		t.Fatalf("visible total = %d, want 2", all.Total)
	}
}

func TestListFilesWindowCountsHiddenRowsBeforeTheWindow(t *testing.T) {
	// The hidden dataset folder sorts first, so the server counts it before every
	// visible row: offset 100 on the raw rows would start at F99 and report 201.
	rows := []map[string]interface{}{{"id": "hidden", "name": ".knowledgebase", "type": "folder"}}
	for i := 0; i < 200; i++ {
		rows = append(rows, map[string]interface{}{
			"id": fmt.Sprintf("id-%d", i), "name": fmt.Sprintf("F%d", i), "type": "file",
		})
	}
	client := &fixedRowsClient{rows: rows}
	p := NewFileProvider(client)

	res, err := p.listFilesByParentID(stdctx.Background(), "root-1", "", &ListOptions{Limit: 1, Offset: 100})
	if err != nil {
		t.Fatal(err)
	}

	if got := nodeNames(res.Nodes); len(got) != 1 || got[0] != "F100" {
		t.Fatalf("offset 100 limit 1 = %v, want F100", got)
	}
	if res.Total != 200 {
		t.Fatalf("visible total = %d, want 200", res.Total)
	}
}

func TestListFilesReportsVisibleTotalWhenHiddenRowTrailsTheWindow(t *testing.T) {
	// The opposite order: 100 visible rows followed by the hidden folder. A
	// window of 100 must report exactly 100, so the CLI does not print "1 more".
	rows := make([]map[string]interface{}, 0, 101)
	for i := 0; i < 100; i++ {
		rows = append(rows, map[string]interface{}{
			"id": fmt.Sprintf("id-%d", i), "name": fmt.Sprintf("V%d", i), "type": "file",
		})
	}
	rows = append(rows, map[string]interface{}{"id": "hidden", "name": ".knowledgebase", "type": "folder"})
	client := &fixedRowsClient{rows: rows}
	p := NewFileProvider(client)

	res, err := p.listFilesByParentID(stdctx.Background(), "root-1", "", &ListOptions{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}

	if len(res.Nodes) != 100 {
		t.Fatalf("window returned %d nodes, want 100", len(res.Nodes))
	}
	if res.Total != 100 {
		t.Fatalf("visible total = %d, want 100", res.Total)
	}
}

func TestListFilesTreatsNon2xxPageAsFailure(t *testing.T) {
	rows := make([]map[string]interface{}, 250)
	for i := range rows {
		rows[i] = map[string]interface{}{"id": fmt.Sprintf("id-%d", i), "name": fmt.Sprintf("file-%d.txt", i), "type": "file"}
	}
	client := &fixedRowsClient{rows: rows, fail: func(page int) bool { return page == 2 }}
	p := NewFileProvider(client)
	if _, err := p.listFilesByParentID(stdctx.Background(), "root-1", "", nil); err == nil {
		t.Fatal("a 503 page must not become a partial successful listing")
	}
}

func TestGetFolderIDByNameStopsAtTheFirstMatch(t *testing.T) {
	rows := make([]map[string]interface{}, 250)
	for i := range rows {
		rows[i] = map[string]interface{}{"id": fmt.Sprintf("id-%d", i), "name": fmt.Sprintf("file-%d.txt", i), "type": "file"}
	}
	rows[5] = map[string]interface{}{"id": "early-folder", "name": "early", "type": "folder"}
	client := &fixedRowsClient{rows: rows, fail: func(page int) bool { return page == 2 }}
	p := NewFileProvider(client)
	id, err := p.getFolderIDByName(stdctx.Background(), "early")
	if err != nil || id != "early-folder" {
		t.Fatalf("lookup that page one can answer: %q, %v", id, err)
	}
	for _, call := range client.calls {
		if strings.Contains(call, "page=2") {
			t.Fatalf("lookup requested a page it did not need: %v", client.calls)
		}
	}
}

func TestListFilesScansLargeFolderBoundedByServerTotal(t *testing.T) {
	// A folder far past the old page cap: the scan is bounded by the total the
	// first response reports, so the listing stays finite without refusing to
	// serve a one-row window.
	client := &fakeHTTPClient{total: 100001}
	engine := NewEngine()
	engine.RegisterProvider(NewFileProvider(client))

	res, err := engine.Execute(stdctx.Background(), &Command{
		Type:   CommandList,
		Path:   "files",
		Params: map[string]interface{}{"limit": 1},
	})
	if err != nil {
		t.Fatalf("ls files -n 1 over 100,001 children: %v", err)
	}
	if len(res.Nodes) != 1 {
		t.Fatalf("window returned %d nodes, want 1", len(res.Nodes))
	}
	if res.Nodes[0].Name != "file-0.txt" {
		t.Fatalf("first row = %s, want file-0.txt", res.Nodes[0].Name)
	}
	if res.Total != 100001 {
		t.Fatalf("visible total = %d, want 100001", res.Total)
	}
	pageRequests := 0
	for _, request := range client.requests {
		if strings.Contains(request, "page=") {
			pageRequests++
		}
	}
	if wantPages := 1001; pageRequests != wantPages {
		t.Fatalf("scan read %d pages, want %d (bounded by the first response's total)", pageRequests, wantPages)
	}
}

func TestListFilesWindowRetainsOnlyTheRequestedRows(t *testing.T) {
	client := &fakeHTTPClient{total: 100001}
	p := NewFileProvider(client)

	res, err := p.listFilesByParentID(stdctx.Background(), "x", "", &ListOptions{Limit: 2, Offset: 50000})
	if err != nil {
		t.Fatal(err)
	}

	if got := nodeNames(res.Nodes); len(got) != 2 || got[0] != "file-50000.txt" || got[1] != "file-50001.txt" {
		t.Fatalf("offset 50000 limit 2 = %v, want file-50000.txt and file-50001.txt", got)
	}
	if res.Total != 100001 {
		t.Fatalf("visible total = %d, want 100001", res.Total)
	}
}
