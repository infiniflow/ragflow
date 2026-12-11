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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// pagedToolsResult serves tools/list in pages of two: tool_1..tool_5.
func pagedToolsResult(req map[string]interface{}) string {
	cursor := ""
	if params, ok := req["params"].(map[string]interface{}); ok {
		cursor, _ = params["cursor"].(string)
	}
	pages := map[string]string{
		"":      `{"tools":[{"name":"tool_1"},{"name":"tool_2"}],"nextCursor":"page2"}`,
		"page2": `{"tools":[{"name":"tool_3"},{"name":"tool_4"}],"nextCursor":"page3"}`,
		"page3": `{"tools":[{"name":"tool_5"}]}`,
	}
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%v,"result":%s}`, req["id"], pages[cursor])
}

func toolNames(tools []Tool) string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return strings.Join(names, ",")
}

func TestFetchToolsStreamableHTTPFollowsNextCursor(t *testing.T) {
	defer allowLoopbackForTests(t)()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("invalid request body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		w.Header().Set(sessionHeader, "test-session")
		switch req["method"] {
		case "initialize":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%v,"result":{"capabilities":{}}}`, req["id"])
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, pagedToolsResult(req))
		default:
			http.Error(w, "unexpected method", http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	tools, err := FetchTools(t.Context(), FetchOptions{
		URL:        srv.URL,
		ServerType: TransportStreamableHTTP,
		HTTPClient: srv.Client(),
		Timeout:    2 * time.Second,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, want := toolNames(tools), "tool_1,tool_2,tool_3,tool_4,tool_5"; got != want {
		t.Fatalf("tools = %s, want %s", got, want)
	}
}

func TestFetchToolsSSEFollowsNextCursor(t *testing.T) {
	defer allowLoopbackForTests(t)()

	pushes := make(chan string, 8)
	mux := http.NewServeMux()
	mux.HandleFunc("/sse", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Errorf("response writer is not a flusher")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: endpoint\ndata: /messages\n\n")
		flusher.Flush()
		for {
			select {
			case data := <-pushes:
				fmt.Fprintf(w, "event: message\ndata: %s\n\n", data)
				flusher.Flush()
			case <-r.Context().Done():
				return
			}
		}
	})
	mux.HandleFunc("/messages", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req map[string]interface{}
		if err := json.Unmarshal(body, &req); err != nil {
			t.Errorf("invalid request body: %v", err)
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		switch req["method"] {
		case "initialize":
			pushes <- fmt.Sprintf(`{"jsonrpc":"2.0","id":%v,"result":{"capabilities":{}}}`, req["id"])
		case "tools/list":
			pushes <- pagedToolsResult(req)
		}
		w.WriteHeader(http.StatusAccepted)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	tools, err := FetchTools(t.Context(), FetchOptions{
		URL:        srv.URL + "/sse",
		ServerType: TransportSSE,
		HTTPClient: srv.Client(),
		Timeout:    3 * time.Second,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got, want := toolNames(tools), "tool_1,tool_2,tool_3,tool_4,tool_5"; got != want {
		t.Fatalf("tools = %s, want %s", got, want)
	}
}

func TestListAllToolsRejectsRepeatedCursor(t *testing.T) {
	_, err := listAllTools(func(any) (json.RawMessage, error) {
		return json.RawMessage(`{"tools":[{"name":"loop"}],"nextCursor":"same"}`), nil
	})
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Fatalf("err = %v, want repeated-cursor error", err)
	}
}

func TestListAllToolsStopsAfterMaxPages(t *testing.T) {
	page := 0
	_, err := listAllTools(func(any) (json.RawMessage, error) {
		page++
		return json.RawMessage(fmt.Sprintf(`{"tools":[],"nextCursor":"c%d"}`, page)), nil
	})
	if err == nil || page != maxToolPages {
		t.Fatalf("err = %v after %d pages, want an error after %d", err, page, maxToolPages)
	}
}
