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
	"net/http"
	"slices"
	"strings"
	"testing"
)

type famulorRoundTripFunc func(*http.Request) (*http.Response, error)

func (f famulorRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type famulorFailingBody struct{ err error }

func (b famulorFailingBody) Read([]byte) (int, error) { return 0, b.err }
func (b famulorFailingBody) Close() error             { return nil }

func famulorTestJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

type famulorPostDispatchCase struct {
	name      string
	status    int
	body      func() io.ReadCloser
	transport error
}

func famulorPostDispatchClient(tc famulorPostDispatchCase, status int, hits *int) *http.Client {
	return &http.Client{Transport: famulorRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		(*hits)++
		if tc.transport != nil {
			return nil, tc.transport
		}
		var body io.ReadCloser = io.NopCloser(strings.NewReader("{}"))
		if tc.body != nil {
			body = tc.body()
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: body, Request: r}, nil
	})}
}

func famulorPostDispatchPayload(write bool) map[string]any {
	if write {
		return map[string]any{"operation": "create_call", "assistant_id": "a-1", "to_number": "+4930123456"}
	}
	return map[string]any{"operation": "get_balance"}
}

func assertFamulorPostDispatchError(t *testing.T, errText string, gotStatus, wantStatus, hits int, write bool) {
	t.Helper()
	if errText == "" {
		t.Fatal("expected an error")
	}
	if gotStatus != wantStatus {
		t.Errorf("status = %d, want %d; error=%s", gotStatus, wantStatus, errText)
	}
	assertFamulorStatusText(t, errText, wantStatus)
	warned := strings.Contains(errText, "may already have been applied") && strings.Contains(errText, "do not repeat it")
	if warned != write {
		t.Errorf("error = %q, write warning want %t", errText, write)
	}
	if write && hits != 1 {
		t.Errorf("write requests = %d, want 1", hits)
	}
}

func assertFamulorStatusText(t *testing.T, errText string, status int) {
	t.Helper()
	if status != 0 && !strings.Contains(errText, fmt.Sprintf("HTTP %d", status)) {
		t.Errorf("error %q does not include HTTP %d", errText, status)
	}
}

func runFamulorPostDispatchCase(t *testing.T, tc famulorPostDispatchCase, write bool) {
	t.Helper()
	status := tc.status
	if !write && status == 201 {
		status = 200
	}
	hits := 0
	client := famulorPostDispatchClient(tc, status, &hits)
	helper := NewHTTPHelperWithRetry(RetryConfig{MaxAttempts: 1}).WithClient(client)
	f := newFamulorTool(helper, "fam_test-key", famulorDefaults{AllowWriteActions: true})
	env := runFamulor(t, f, famulorTestJSON(famulorPostDispatchPayload(write)))
	assertFamulorPostDispatchError(t, env.Error, env.Status, status, hits, write)
}

func TestFamulor_PostDispatchErrorsWarnAboutWrites(t *testing.T) {
	cases := []famulorPostDispatchCase{{name: "body deadline", status: 201, body: func() io.ReadCloser { return famulorFailingBody{context.DeadlineExceeded} }},
		{name: "body disconnect", status: 201, body: func() io.ReadCloser { return famulorFailingBody{io.ErrUnexpectedEOF} }},
		{name: "oversized", status: 201, body: func() io.ReadCloser {
			return io.NopCloser(strings.NewReader(strings.Repeat("x", famulorMaxResponseBytes+1)))
		}},
		{name: "server error", status: 500},
		{name: "gateway timeout", status: 504},
		{name: "transport", transport: errors.New("connection reset")},
		{name: "canceled", transport: context.Canceled},
	}
	for _, tc := range cases {
		for _, write := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/write=%t", tc.name, write), func(t *testing.T) {
				runFamulorPostDispatchCase(t, tc, write)
			})
		}
	}
}

func TestFamulor_DefiniteWriteRejectionHasNoUncertaintyWarning(t *testing.T) {
	srv, _ := newFamulorTestServer(t, http.StatusUnprocessableEntity, "{}", nil)
	f := newFamulorForTest(srv, "fam_test-key", famulorDefaults{AllowWriteActions: true})
	input := famulorTestJSON(map[string]any{"operation": "create_lead", "email": "anna@example.test"})
	env := runFamulor(t, f, input)
	if env.Status != 422 || !strings.Contains(env.Error, "HTTP 422") || strings.Contains(env.Error, "may already have been applied") {
		t.Fatalf("env = %+v", env)
	}
}

func TestFamulor_TagsPreservePlainText(t *testing.T) {
	cases := []struct {
		input any
		want  []string
		bad   bool
	}{
		{input: "2026", want: []string{"2026"}},
		{input: "true", want: []string{"true"}},
		{input: "null", want: []string{"null"}},
		{input: "vip, 2026", want: []string{"vip", "2026"}},
		{input: "[]", want: []string{}},
		{input: []string{"2026", "vip"}, want: []string{"2026", "vip"}},
		{input: famulorTestJSON([]string{"2026", "vip"}), want: []string{"2026", "vip"}},
		{input: nil},
		{input: ""},
		{input: []int{1}, bad: true},
		{input: "[1]", bad: true},
		{input: "[broken", bad: true},
		{input: 2026, bad: true},
		{input: map[string]any{}, bad: true},
	}
	for _, tc := range cases {
		got, _, err := famulorTags(json.RawMessage(famulorTestJSON(tc.input)))
		if tc.bad {
			if err == nil {
				t.Errorf("tags %v: got %v, want error", tc.input, got)
			}
			continue
		}
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("tags %v = %v, %v; want %v", tc.input, got, err, tc.want)
		}
	}
}
