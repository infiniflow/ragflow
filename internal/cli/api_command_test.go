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

package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestAPIShowVersionCommandReadsVersionObject(t *testing.T) {
	client := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/system/version" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"code":0,"message":"success","data":{"version":"v1.2.3"}}`)
	}))
	c := &CLI{
		Config: &CommandLineConfig{
			CLIMode:         APIMode,
			APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"},
		},
		APIServerClientMap: map[string]*HTTPClient{"test": client},
	}
	result, err := c.APIShowVersionCommand(1, &Command{})
	if err != nil {
		t.Fatal(err)
	}
	response, ok := result.(*KeyValueResponse)
	if !ok || response.Code != 0 || response.Key != "version" || response.Value != "v1.2.3" {
		t.Fatalf("unexpected version response: %#v", result)
	}
}

func TestDevUpdateChunkCommandUsesChunkResource(t *testing.T) {
	updated := make(chan struct{}, 1)
	client := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/datasets":
			if r.Method != http.MethodGet {
				t.Errorf("dataset lookup method = %s, want GET", r.Method)
			}
			_, _ = fmt.Fprint(w, `{"code":0,"data":[{"id":"dataset-1","name":"test"}]}`)
		case "/api/v1/datasets/dataset-1/documents/doc-1/chunks/chunk-1":
			if r.Method != http.MethodPatch {
				t.Errorf("update method = %s, want PATCH", r.Method)
			}
			var payload map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Errorf("decode update: %v", err)
			}
			if payload["content"] != "updated" || payload["available"] != false {
				t.Errorf("unexpected update payload: %#v", payload)
			}
			updated <- struct{}{}
			_, _ = fmt.Fprint(w, `{"code":0,"message":"success"}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	client.useAPIKey = true
	c := &CLI{
		Config: &CommandLineConfig{
			CLIMode:         APIMode,
			APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"},
		},
		APIServerClientMap: map[string]*HTTPClient{"test": client},
	}
	result, err := c.DevUpdateChunkCommand(1, &Command{Params: map[string]interface{}{
		"dataset_name": "test",
		"doc_id":       "doc-1",
		"chunk_id":     "chunk-1",
		"json_body":    `{"content":"updated","available":false}`,
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-updated:
	default:
		t.Fatal("chunk update was not sent")
	}
	if response, ok := result.(*SimpleResponse); !ok || response.Code != 0 {
		t.Fatalf("unexpected response: %#v", result)
	}
}

func TestDevRemoveChunksCommandReadsDeletedCount(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		count   string
		wantErr bool
	}{
		{name: "deleted chunks", body: `{"code":0,"data":{"deleted_count":2}}`, count: "2"},
		{name: "nothing deleted", body: `{"code":0,"data":{"deleted_count":0}}`, count: "0"},
		{name: "large count", body: `{"code":0,"data":{"deleted_count":9007199254740993}}`, count: "9007199254740993"},
		{name: "missing data", body: `{"code":0}`, wantErr: true},
		{name: "missing count", body: `{"code":0,"data":{}}`, wantErr: true},
		{name: "null count", body: `{"code":0,"data":{"deleted_count":null}}`, wantErr: true},
		{name: "scalar data", body: `{"code":0,"data":2}`, wantErr: true},
		{name: "fractional count", body: `{"code":0,"data":{"deleted_count":1.5}}`, wantErr: true},
		{name: "negative count", body: `{"code":0,"data":{"deleted_count":-1}}`, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/api/v1/datasets":
					_, _ = fmt.Fprint(w, `{"code":0,"data":[{"id":"dataset-1","name":"test"}]}`)
				case "/api/v1/datasets/dataset-1/documents/doc-1/chunks":
					if r.Method != http.MethodDelete {
						t.Errorf("method = %s, want DELETE", r.Method)
					}
					_, _ = fmt.Fprint(w, tc.body)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			client.useAPIKey = true
			c := &CLI{
				Config: &CommandLineConfig{
					CLIMode:         APIMode,
					APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"},
				},
				APIServerClientMap: map[string]*HTTPClient{"test": client},
			}
			result, err := c.DevRemoveChunksCommand(1, &Command{Params: map[string]interface{}{
				"dataset_name": "test",
				"doc_id":       "doc-1",
				"chunk_ids":    []string{"chunk-1", "chunk-2"},
			}})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected invalid deletion response to fail, got %#v", result)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			response, ok := result.(*SimpleResponse)
			wantMessage := "Success to remove chunks from document doc-1: " + tc.count + " chunks deleted"
			if !ok || response.Code != 0 || response.Message != wantMessage {
				t.Fatalf("unexpected deletion response: %#v, want %q", result, wantMessage)
			}
		})
	}
}

// TestAPIListIngestionTasksSendsDatasetIDFilter pins the fix for the wrong
// type assertion: the parser stores dataset_id as a plain string, but the old
// code asserted .(*string), which always failed and sent dataset_id: null —
// so the server returned tasks across ALL datasets instead of the requested
// one. The id must now reach the request body.
func TestAPIListIngestionTasksSendsDatasetIDFilter(t *testing.T) {
	got := make(chan map[string]interface{}, 1)
	client := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/datasets/ingestion/tasks" || r.Method != http.MethodGet {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var payload map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode body: %v", err)
			http.NotFound(w, r)
			return
		}
		got <- payload
		_, _ = fmt.Fprint(w, `{"code":0,"message":"success","data":[]}`)
	}))
	client.useAPIKey = true
	c := &CLI{
		Config: &CommandLineConfig{
			CLIMode:         APIMode,
			APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"},
		},
		APIServerClientMap: map[string]*HTTPClient{"test": client},
	}
	if _, err := c.APIListIngestionTasks(1, &Command{Params: map[string]interface{}{"dataset_id": "ds-1"}}); err != nil {
		t.Fatalf("APIListIngestionTasks: %v", err)
	}
	select {
	case payload := <-got:
		if payload["dataset_id"] != "ds-1" {
			t.Fatalf("dataset_id = %#v, want \"ds-1\" (filter must reach the body)", payload["dataset_id"])
		}
	default:
		t.Fatal("no request was sent")
	}
}

// TestAPIListIngestionTasksOmitsDatasetIDWhenAbsent confirms the fix keeps
// the "no filter" semantics when the caller does not supply a dataset_id:
// the field must be omitted/null (the server filters only when it is
// non-nil), not an empty string that would trigger a permission check.
func TestAPIListIngestionTasksOmitsDatasetIDWhenAbsent(t *testing.T) {
	got := make(chan map[string]interface{}, 1)
	client := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		got <- payload
		_, _ = fmt.Fprint(w, `{"code":0,"message":"success","data":[]}`)
	}))
	client.useAPIKey = true
	c := &CLI{
		Config: &CommandLineConfig{
			CLIMode:         APIMode,
			APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"},
		},
		APIServerClientMap: map[string]*HTTPClient{"test": client},
	}
	if _, err := c.APIListIngestionTasks(1, &Command{Params: map[string]interface{}{}}); err != nil {
		t.Fatalf("APIListIngestionTasks: %v", err)
	}
	select {
	case payload := <-got:
		if v, present := payload["dataset_id"]; present && v != nil {
			t.Fatalf("dataset_id = %#v, want omitted or null when no filter given", v)
		}
	default:
		t.Fatal("no request was sent")
	}
}

// TestGetDatasetIDByNameSendsTheNameFilter keeps the lookup from depending on
// the first page of an unfiltered list: past 30 datasets a match outside that
// page was reported as missing, and the command then sent nothing at all.
func TestGetDatasetIDByNameSendsTheNameFilter(t *testing.T) {
	client := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/datasets" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.URL.Query().Get("name"); got != "target" {
			t.Errorf("name filter = %q, want %q", got, "target")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"code":0,"data":[{"id":"dataset-1","name":"target"}]}`)
	}))
	client.useAPIKey = true
	c := &CLI{
		Config: &CommandLineConfig{
			CLIMode:         APIMode,
			APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"},
		},
		APIServerClientMap: map[string]*HTTPClient{"test": client},
	}

	id, err := c.getDatasetIDByName("target")
	if err != nil {
		t.Fatalf("getDatasetIDByName: %v", err)
	}
	if id != "dataset-1" {
		t.Fatalf("id = %q, want dataset-1", id)
	}
}

// TestGetDatasetIDByNameRejectsAmbiguousNames pins the refusal: the name is
// unique only within a tenant, and the caller may go on to rebuild or delete
// whatever this resolves to, so picking one of several matches is not safe.
func TestGetDatasetIDByNameRejectsAmbiguousNames(t *testing.T) {
	client := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"code":0,"data":[{"id":"dataset-1","name":"shared"},{"id":"dataset-2","name":"shared"}]}`)
	}))
	client.useAPIKey = true
	c := &CLI{
		Config: &CommandLineConfig{
			CLIMode:         APIMode,
			APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"},
		},
		APIServerClientMap: map[string]*HTTPClient{"test": client},
	}

	if _, err := c.getDatasetIDByName("shared"); err == nil {
		t.Fatal("a name matching two datasets must be rejected")
	} else if !strings.Contains(err.Error(), "matches 2 datasets") {
		t.Fatalf("err = %v, want it to report both matches", err)
	}
}

// TestDevChunkExplainKeepsExplanation pins the fix for the overwritten
// EXPLAIN CHUNK output: the success message must be assigned only in the
// non-explain branch, otherwise the explanation produced by
// explainChunkOptions is replaced one statement later and the command
// appears to ignore its EXPLAIN mode.
func TestDevChunkExplainKeepsExplanation(t *testing.T) {
	dslFile := t.TempDir() + "/dsl.json"
	if err := os.WriteFile(dslFile, []byte(`{"SplitStrategy":"sentence"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	inputFile := t.TempDir() + "/input.txt"
	if err := os.WriteFile(inputFile, []byte("One sentence. Another sentence."), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &CLI{Config: &CommandLineConfig{CLIMode: APIMode}}

	result, err := c.DevChunkCommand(1, &Command{Params: map[string]interface{}{
		"filename": inputFile,
		"dsl":      dslFile,
		"explain":  true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	response, ok := result.(*ExplainResponse)
	if !ok || response.Code != 0 {
		t.Fatalf("unexpected explain response: %#v", result)
	}
	if !strings.Contains(response.Message, "SplitStrategy") {
		t.Fatalf("explain message lost the chunk options: %q", response.Message)
	}
	if strings.Contains(response.Message, "Success to chunk") {
		t.Fatalf("explain message overwritten by the success text: %q", response.Message)
	}

	result, err = c.DevChunkCommand(1, &Command{Params: map[string]interface{}{
		"filename": inputFile,
		"dsl":      dslFile,
	}})
	if err != nil {
		t.Fatal(err)
	}
	response, ok = result.(*ExplainResponse)
	if !ok || response.Code != 0 || response.Message != "Success to chunk "+inputFile {
		t.Fatalf("non-explain response changed: %#v", result)
	}
}
