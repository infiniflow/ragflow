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
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestNotionSyncPreservesSimpleTableRows(t *testing.T) {
	connector := newTestNotionConnector(t)
	connector.rootPageID = "root"
	var tableCursors []string
	connector.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Path {
		case "/v1/pages/root":
			body = `{"id":"root","object":"page","last_edited_time":"2026-01-03T00:00:00Z","properties":{"title":{"type":"title","title":[{"type":"text","plain_text":"Guide"}]}}}`
		case "/v1/blocks/root/children":
			body = `{"results":[
				{"id":"before","type":"paragraph","paragraph":{"rich_text":[{"type":"text","plain_text":"Release matrix"}]}},
				{"id":"table","type":"table","has_children":true,"table":{"table_width":3,"has_column_header":true,"has_row_header":false}},
				{"id":"after","type":"paragraph","paragraph":{"rich_text":[{"type":"text","plain_text":"End of matrix"}]}}
			]}`
		case "/v1/blocks/table/children":
			cursor := req.URL.Query().Get("start_cursor")
			tableCursors = append(tableCursors, cursor)
			switch cursor {
			case "":
				body = `{"has_more":true,"next_cursor":"page-2","results":[
					{"id":"header","type":"table_row","table_row":{"cells":[[{"type":"text","plain_text":"Region"}],[{"type":"text","plain_text":"Owner"}],[{"type":"text","plain_text":"Status"}]]}}
				]}`
			case "page-2":
				body = `{"results":[
					{"id":"blank","type":"table_row","table_row":{"cells":[[],[],[]]}},
					{"id":"data","type":"table_row","table_row":{"cells":[[{"type":"text","plain_text":"New "},{"type":"text","plain_text":"York","annotations":{"bold":true}}],[],[{"type":"text","plain_text":"Ready"}]]}}
				]}`
			default:
				return nil, fmt.Errorf("unexpected table cursor: %q", cursor)
			}
		default:
			return nil, fmt.Errorf("unexpected Notion request: %s", req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}

	session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
	if err != nil {
		t.Fatalf("OpenSync: %v", err)
	}
	defer session.Close()
	batch, err := session.NextBatch(t.Context())
	if err != nil {
		t.Fatalf("NextBatch: %v", err)
	}
	if len(tableCursors) != 2 || tableCursors[0] != "" || tableCursors[1] != "page-2" {
		t.Fatalf("table cursors = %q, want first and second page", tableCursors)
	}
	if len(batch.Documents) != 1 || batch.Documents[0].SourceID != "root" {
		t.Fatalf("documents = %+v, want only the source page", batch.Documents)
	}
	want := []string{"Release matrix", "| Region | Owner | Status |", "|  |  |  |", "| New York |  | Ready |", "End of matrix"}
	got := strings.Split(strings.TrimSpace(string(batch.Documents[0].Blob)), "\n\n")
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("indexed rows = %q, want %q", got, want)
	}
}

func TestNotionSyncTableOnlyPageKeepsProperties(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cells string
		want  string
	}{
		{"populated", `[[{"type":"text","plain_text":"East"}],[]]`, "\n\n| East |  |"},
		{"empty", `[[],[]]`, "\n\n|  |  |"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			connector := newTestNotionConnector(t)
			connector.rootPageID = "root"
			connector.httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				var body string
				switch req.URL.Path {
				case "/v1/pages/root":
					body = `{"id":"root","object":"page","last_edited_time":"2026-01-03T00:00:00Z","properties":{
						"Name":{"type":"title","title":[{"type":"text","plain_text":"Rollout"}]},
						"Status":{"type":"select","select":{"name":"Approved"}}
					}}`
				case "/v1/blocks/root/children":
					body = `{"results":[{"id":"table","type":"table","has_children":true,"table":{"table_width":2}}]}`
				case "/v1/blocks/table/children":
					body = `{"results":[{"id":"row","type":"table_row","table_row":{"cells":` + tc.cells + `}}]}`
				default:
					return nil, fmt.Errorf("unexpected Notion request: %s", req.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}

			session, err := connector.OpenSync(t.Context(), SyncRequest{FromBeginning: true})
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			batch, err := session.NextBatch(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if len(batch.Documents) != 1 || batch.Documents[0].SourceID != "root" {
				t.Fatalf("expected one root document, got %+v", batch.Documents)
			}
			want := "Rollout\n\nName: Rollout\nStatus: Approved" + tc.want
			if got := string(batch.Documents[0].Blob); got != want {
				t.Fatalf("page body = %q, want %q", got, want)
			}
		})
	}
}
