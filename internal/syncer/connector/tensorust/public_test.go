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

package tensorust

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTensorustFixedFreeJobs(t *testing.T) {
	source := Source{Product: jobs, Query: "data & AI", Location: "New York", BrowserLink: true}
	var calls int
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Method != "POST" || req.URL.String() != "https://tools.tensorust.com/api/linkedin-jobs?channel=ragflow" || req.Header.Get("Authorization") != "" {
			t.Fatal("unexpected request")
		}
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		expected := map[string]any{"source": "public", "paid": false, "queries": []any{map[string]any{"keywords": "data & AI", "location": "New York"}}}
		if !reflect.DeepEqual(body, expected) {
			t.Fatalf("payload = %v", body)
		}
		sample := "{\"jobs\":[{\"jobId\":\"1234567\",\"title\":\"Engineer\",\"salary\":\"$80/hr\"}],\"warnings\":[]}"
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(sample))}, nil
	})}
	var first Record
	for i := 0; i < 2; i++ {
		records, err := source.read(context.Background(), client)
		if err != nil || len(records) != 1 {
			t.Fatalf("read: %v, %v", records, err)
		}
		row := records[0]
		if row.ID != "job:1234567" || !strings.Contains(row.Text, "$80/hr") || !strings.HasSuffix(row.Comparison, "#keywords=data+%26+AI&location=New+York") {
			t.Fatal(row)
		}
		if i == 1 && row != first {
			t.Fatal("same listing changed between polls")
		}
		first = row
	}
	if calls != 2 {
		t.Fatalf("got %d requests", calls)
	}
}

func TestTensorustPostCountsAndDenials(t *testing.T) {
	source := Source{Product: posts, Query: "@nasa", Location: "must not be sent"}
	body := "{\"groups\":[{\"profile\":\"@nasa\",\"status\":\"ok\",\"posts\":[{\"url\":\"https://www.instagram.com/p/AA_123/\",\"likes\":null,\"comments\":0}]}]}"
	client := &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		payload, err := io.ReadAll(req.Body)
		if err != nil || string(payload) != "{\"premium\":false,\"targets\":[\"@nasa\"]}" {
			t.Fatalf("payload: %s, %v", payload, err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
	rows, err := source.read(context.Background(), client)
	if err != nil || len(rows) != 1 {
		t.Fatalf("read: %v, %v", rows, err)
	}
	if rows[0].Comparison != "" || strings.Contains(rows[0].Text, "Likes:") || !strings.Contains(rows[0].Text, "Comments: 0") {
		t.Fatal(rows)
	}
	body = "{\"groups\":[{\"status\":\"denied\",\"posts\":[]}]}"
	if _, err = source.read(context.Background(), client); err == nil {
		t.Fatal("denial treated as empty sample")
	}
	source.Query = "https://example.com"
	if source.Validate() == nil {
		t.Fatal("accepted URL")
	}
}
