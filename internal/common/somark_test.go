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

package common

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

type soMarkReply struct {
	status int
	body   string
}

const soMarkAccepted = `{"code":0,"data":{"task_id":"task-1"}}`

// soMarkServer answers one reply per request, repeating the last, and records
// what each request sent.
func soMarkServer(t *testing.T, replies ...soMarkReply) (url string, keys, bodies *[]string) {
	t.Helper()
	t.Setenv(EnvAllowAnyHost, "true")
	previous := SoMarkRetryDelay
	SoMarkRetryDelay = time.Millisecond
	t.Cleanup(func() { SoMarkRetryDelay = previous })

	keys, bodies = new([]string), new([]string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		reply := replies[min(len(*keys), len(replies)-1)]
		*keys = append(*keys, r.Header.Get("Idempotency-Key"))
		*bodies = append(*bodies, string(body))
		if reply.status == 0 {
			panic(http.ErrAbortHandler) // drop the connection
		}
		w.WriteHeader(reply.status)
		_, _ = w.Write([]byte(reply.body))
	}))
	t.Cleanup(server.Close)
	return server.URL, keys, bodies
}

func submitSoMark(ctx context.Context, url string, budget time.Duration) (string, error) {
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	return SoMarkSubmitTask(ctx, client, url, "text/plain", []byte("payload"), budget, "")
}

func TestSoMarkSubmitTaskRetriesWithOneIdempotencyKey(t *testing.T) {
	url, keys, bodies := soMarkServer(t,
		soMarkReply{200, `{"code":1124,"message":"busy"}`},
		soMarkReply{429, `{}`},
		soMarkReply{502, `<html>bad gateway</html>`},
		soMarkReply{507, `{}`},
		soMarkReply{0, ""},
		soMarkReply{200, soMarkAccepted},
	)
	taskID, err := submitSoMark(t.Context(), url, time.Minute)
	if err != nil || taskID != "task-1" {
		t.Fatalf("taskID, err = %q, %v", taskID, err)
	}
	if len(*keys) != 6 {
		t.Fatalf("requests = %d, want 6", len(*keys))
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString((*keys)[0]) {
		t.Fatalf("Idempotency-Key = %q", (*keys)[0])
	}
	for i := range *keys {
		if (*keys)[i] != (*keys)[0] || (*bodies)[i] != "payload" {
			t.Fatalf("request %d: key %q body %q, want the first key and the whole body", i, (*keys)[i], (*bodies)[i])
		}
	}
}

func TestSoMarkSubmitTaskUsesANewKeyPerSubmission(t *testing.T) {
	url, keys, _ := soMarkServer(t, soMarkReply{200, soMarkAccepted})
	for range 2 {
		if _, err := submitSoMark(t.Context(), url, 0); err != nil {
			t.Fatal(err)
		}
	}
	if (*keys)[0] == (*keys)[1] {
		t.Fatalf("two submissions shared the key %q", (*keys)[0])
	}
}

func TestSoMarkSubmitTaskRetryLimits(t *testing.T) {
	busy := soMarkReply{200, `{"code":1101}`}
	broken := soMarkReply{503, `{}`}
	for _, tc := range []struct {
		name     string
		replies  []soMarkReply
		budget   time.Duration
		requests int
		ok       bool
	}{
		{"zero budget sends once", []soMarkReply{broken}, 0, 1, false},
		{"failures are capped", []soMarkReply{broken}, time.Minute, maxSoMarkSubmitFailures, false},
		{"rate limits are not capped", []soMarkReply{busy, busy, busy, busy, busy, busy, {200, soMarkAccepted}}, time.Minute, 7, true},
		{"a permanent HTTP error is not retried", []soMarkReply{{404, `{}`}}, time.Minute, 1, false},
		{"an answer without task_id is not retried", []soMarkReply{{200, `{"code":0,"data":{}}`}}, time.Minute, 1, false},
		{"a task_id given as data is accepted", []soMarkReply{{200, `{"code":0,"data":"task-1"}`}}, 0, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			url, keys, _ := soMarkServer(t, tc.replies...)
			_, err := submitSoMark(t.Context(), url, tc.budget)
			if (err == nil) != tc.ok || len(*keys) != tc.requests {
				t.Fatalf("err = %v, requests = %d, want ok=%v requests=%d", err, len(*keys), tc.ok, tc.requests)
			}
		})
	}
}

func TestSoMarkSubmitTaskRefusalCarriesReasonAndHint(t *testing.T) {
	url, keys, _ := soMarkServer(t, soMarkReply{401,
		`{"code":1107,"message":"无效的API密钥","data":{"reason":"key_without_project"}}`})
	_, err := submitSoMark(t.Context(), url, time.Minute)
	var refusal *SoMarkError
	if !errors.As(err, &refusal) || refusal.Reason != "key_without_project" || refusal.Message != "无效的API密钥" {
		t.Fatalf("err = %#v", err)
	}
	want := "API request rejected (HTTP 401, provider error code=1107, reason=key_without_project): " +
		"the API key is not bound to a project; choose one for it in the SoMark workbench"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
	if len(*keys) != 1 {
		t.Fatalf("requests = %d, want 1", len(*keys))
	}
}

func TestSoMarkSubmitTaskStopsWaitingOnCancel(t *testing.T) {
	url, keys, _ := soMarkServer(t, soMarkReply{429, `{}`})
	SoMarkRetryDelay = time.Minute
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	_, err := submitSoMark(ctx, url, time.Hour)
	if !errors.Is(err, context.Canceled) || len(*keys) != 1 {
		t.Fatalf("err = %v, requests = %d, want cancellation after 1", err, len(*keys))
	}
}

// The budget ends an upload that is still running. A single attempt has none:
// its caller sets the limit.
func TestSoMarkSubmitTaskBudgetEndsARunningUpload(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "true")
	delay := 400 * time.Millisecond
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(delay):
		}
		_, _ = w.Write([]byte(soMarkAccepted))
	}))
	t.Cleanup(server.Close)

	start := time.Now()
	_, err := submitSoMark(t.Context(), server.URL, 50*time.Millisecond)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "did not take the file within 50ms") || time.Since(start) >= delay {
		t.Fatalf("err = %v after %v, want the budget to end it", err, time.Since(start))
	}
	if taskID, err := submitSoMark(t.Context(), server.URL, 0); err != nil || taskID != "task-1" {
		t.Fatalf("a single attempt: task = %q, err = %v", taskID, err)
	}
}

func TestSoMarkSubmitTaskRejectsBlockedAddressAtOnce(t *testing.T) {
	t.Setenv(EnvAllowAnyHost, "false")
	start := time.Now()
	_, err := submitSoMark(t.Context(), "http://127.0.0.1:1/parse/async", time.Hour)
	if err == nil || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("err = %v after %v, want an immediate refusal", err, time.Since(start))
	}
}

func TestSoMarkHintLeavesUnknownCodesAlone(t *testing.T) {
	if hint := SoMarkHint(200, 4242, ""); hint != "" {
		t.Fatalf("hint = %q, want none", hint)
	}
	if hint := SoMarkHint(403, 0, "something_new"); !strings.Contains(hint, "API key") {
		t.Fatalf("hint = %q, want the credential hint for an unknown 403 reason", hint)
	}
}

func TestSoMarkEndpoint(t *testing.T) {
	const china, global = "https://free-oxr.somark.cn/api/v1", "https://free-oxr.somark.ai/api/v1"
	for _, tc := range []struct{ address, credential, wantAddress, wantCredential string }{
		{"https://somark.cn/api/v1", "sk-1", "https://somark.cn/api/v1", "sk-1"},
		{"http://10.0.0.5:8000/api/v1", "", "http://10.0.0.5:8000/api/v1", ""},
		{china, "sk-1", china, ""},
		{global, "sk-1", global, ""},
		{" http://FREE-OXR.somark.cn:80/ ", SoMarkSessionPrefix + "s1", china, ""},
		{"https://free-oxr.somark.cn.example.com/api/v1", "sk-1", "https://free-oxr.somark.cn.example.com/api/v1", "sk-1"},
	} {
		address, credential := SoMarkEndpoint(tc.address, tc.credential)
		if address != tc.wantAddress || credential != tc.wantCredential {
			t.Errorf("SoMarkEndpoint(%q, %q) = %q, %q", tc.address, tc.credential, address, credential)
		}
	}
	if SoMarkIsOXR("") {
		t.Error("an empty address is not the OXR Free API")
	}
}
