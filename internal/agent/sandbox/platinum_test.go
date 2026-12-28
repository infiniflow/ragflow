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

package sandbox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

const platinumTestHandle = "p_0123456789abcdef"

// platinumRunAnswer is what one managed process does in the fake: the
// output it leaves in its stdout and stderr files, the records its waits
// answer (the last one repeats), and an optional hook run at its start
// with the fake locked.
type platinumRunAnswer struct {
	stdout, stderr string
	waits          []map[string]any
	hook           func(f *fakePlatinum)
	// runFor, when set, makes the process run this long from the start
	// answer; waits then answer by the clock instead of from waits.
	runFor time.Duration
}

// fakePlatinum is an in-memory stand-in for the Platinum REST API.
type fakePlatinum struct {
	mu        sync.Mutex
	requests  []string
	auth      string
	userAgent string
	created   int
	creates   []map[string]any
	// createAnswers, when set, answer the creates in order before the
	// default 201.
	createAnswers []func(http.ResponseWriter)
	createState   string
	pollStates    []string
	deleteStatus  []int
	deleted       []string
	mkdirs        []string
	files         map[string][]byte
	listings      map[string][]map[string]any
	procs         []map[string]any
	procStatus    int
	runs          []platinumRunAnswer
	waits         []map[string]any
	waitQueries   []string
	killed        int
	// waitDelay and listDelay hold process waits and directory listings
	// before they are answered, without holding the fake's lock.
	waitDelay time.Duration
	listDelay time.Duration
	// gone makes the file routes answer as for a deleted sandbox.
	gone bool
	// redirect sends health checks to this URL; followed records that a
	// request reached /redirected.
	redirect string
	followed bool
	// dropCreates and dropStarts are how many creates and process starts
	// take effect but lose their answer (the connection closes).
	dropCreates int
	dropStarts  int
	createKeys  map[string]string
	startKeys   []string
	killStatus  int
	// shortRead sends a file's bytes short of the size it reports.
	shortRead bool
	// endlessList streams the health check's answer without end.
	endlessList bool
	createTimes []time.Time
	// truncateCreates is how many creates take effect but send a 2xx
	// answer whose body ends early.
	truncateCreates int
	// createInProgress is how many keyed creates answer 409
	// idempotency_in_progress before they take effect.
	createInProgress int
	// startDelay holds a process start before it is answered.
	startDelay time.Duration
	// startInProgress is how many keyed starts take effect but answer 409
	// idempotency_in_progress; startStuck answers 409 to every keyed start.
	startInProgress int
	startStuck      bool
	procStartedAt   time.Time
	runFor          time.Duration
	// deleteRedirect answers a sandbox DELETE with a 302 to this path.
	deleteRedirect string
}

// dropConnection closes the connection without an answer.
func dropConnection(w http.ResponseWriter) {
	if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = conn.Close()
	}
}

func newFakePlatinum(t *testing.T) (*fakePlatinum, *httptest.Server) {
	f := &fakePlatinum{files: map[string][]byte{}, listings: map[string][]map[string]any{}, createState: "running", createKeys: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func exited(code int) map[string]any {
	return map[string]any{"handle": platinumTestHandle, "running": false, "exit_code": code, "timed_out": false, "wait_timed_out": false}
}

func (f *fakePlatinum) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	delay := time.Duration(0)
	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/processes/"+platinumTestHandle) {
		delay = f.waitDelay
	} else if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/processes") {
		delay = f.startDelay
	} else if strings.HasSuffix(r.URL.Path, "/files/list") {
		delay = f.listDelay
	}
	f.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auth = r.Header.Get("Authorization")
	f.userAgent = r.Header.Get("User-Agent")
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	p := r.URL.Path
	q := r.URL.Query()
	if f.gone && strings.Contains(p, "/files") && r.Method == http.MethodGet {
		writeJSON(w, 404, map[string]any{"error": "sandbox not found", "code": "sandbox_not_found"})
		return
	}
	switch {
	case p == "/redirected":
		f.followed = true
		writeJSON(w, 200, []map[string]any{})
	case r.Method == http.MethodGet && p == "/v1/sandboxes" && f.endlessList:
		w.WriteHeader(200)
		chunk := []byte(strings.Repeat(" ", 64<<10))
		for {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	case r.Method == http.MethodGet && p == "/v1/sandboxes" && f.redirect != "":
		http.Redirect(w, r, f.redirect, http.StatusFound)
	case r.Method == http.MethodGet && p == "/v1/sandboxes":
		f.requests[len(f.requests)-1] += "?" + r.URL.RawQuery
		writeJSON(w, 200, []map[string]any{{"id": "sbx_0", "state": "running"}})
	case r.Method == http.MethodPost && p == "/v1/sandboxes":
		key := r.Header.Get("Idempotency-Key")
		f.creates = append(f.creates, map[string]any{"body": body, "query": r.URL.RawQuery, "key": key})
		f.createTimes = append(f.createTimes, time.Now())
		if f.createInProgress > 0 && key != "" {
			f.createInProgress--
			writeJSON(w, 409, map[string]any{"error": "a create with this Idempotency-Key is still running", "code": "idempotency_in_progress"})
			return
		}
		if len(f.createAnswers) > 0 {
			answer := f.createAnswers[0]
			f.createAnswers = f.createAnswers[1:]
			answer(w)
			return
		}
		if id, ok := f.createKeys[key]; ok && key != "" {
			writeJSON(w, 200, map[string]any{"id": id, "state": f.createState, "replayed": true})
			return
		}
		f.created++
		id := fmt.Sprintf("sbx_%d", f.created)
		f.createKeys[key] = id
		if f.dropCreates > 0 {
			f.dropCreates--
			dropConnection(w)
			return
		}
		if f.truncateCreates > 0 {
			f.truncateCreates--
			if conn, buf, err := w.(http.Hijacker).Hijack(); err == nil {
				_, _ = buf.WriteString("HTTP/1.1 201 Created\r\nContent-Type: application/json\r\nContent-Length: 200\r\n\r\n{\"id\": \"" + id)
				_ = buf.Flush()
				_ = conn.Close()
			}
			return
		}
		writeJSON(w, 201, map[string]any{"id": id, "state": f.createState})
	case r.Method == http.MethodGet && strings.Count(p, "/") == 3:
		state := "running"
		if len(f.pollStates) > 0 {
			state, f.pollStates = f.pollStates[0], f.pollStates[1:]
		}
		writeJSON(w, 200, map[string]any{"id": strings.TrimPrefix(p, "/v1/sandboxes/"), "state": state})
	case r.Method == http.MethodDelete && strings.Count(p, "/") == 3 && f.deleteRedirect != "":
		http.Redirect(w, r, f.deleteRedirect, http.StatusFound)
	case r.Method == http.MethodDelete && strings.Count(p, "/") == 3:
		if len(f.deleteStatus) > 0 {
			status := f.deleteStatus[0]
			f.deleteStatus = f.deleteStatus[1:]
			if status != 200 {
				writeJSON(w, status, map[string]any{"error": "refused", "code": http.StatusText(status)})
				return
			}
		}
		f.deleted = append(f.deleted, strings.TrimPrefix(p, "/v1/sandboxes/"))
		writeJSON(w, 200, map[string]any{"state": "stopping"})
	case strings.HasSuffix(p, "/files/mkdir"):
		f.mkdirs = append(f.mkdirs, q.Get("path"))
		writeJSON(w, 200, map[string]any{"ok": true})
	case strings.HasSuffix(p, "/files/list"):
		entries, ok := f.listings[q.Get("path")]
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "no such file or directory", "code": "not_found"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "entries": entries})
	case strings.HasSuffix(p, "/files") && r.Method == http.MethodPut:
		f.files[q.Get("path")] = raw
		writeJSON(w, 200, map[string]any{"ok": true, "size": len(raw)})
	case strings.HasSuffix(p, "/files"):
		content, ok := f.files[q.Get("path")]
		if !ok {
			writeJSON(w, 404, map[string]any{"error": "no such file", "code": "path_not_found"})
			return
		}
		w.Header().Set("X-Total-Bytes", strconv.Itoa(len(content)))
		if limit, err := strconv.Atoi(q.Get("limit")); err == nil && limit < len(content) {
			content = content[:limit]
		}
		if f.shortRead && len(content) > 0 {
			content = content[:len(content)/2]
		}
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(content)
	case strings.HasSuffix(p, "/processes") && r.Method == http.MethodPost:
		key := r.Header.Get("Idempotency-Key")
		inProgress := map[string]any{"error": "a start with this Idempotency-Key has no recorded answer yet", "code": "idempotency_in_progress"}
		if key != "" && len(f.startKeys) > 0 && f.startKeys[len(f.startKeys)-1] == key {
			if f.startStuck {
				writeJSON(w, 409, inProgress)
				return
			}
			writeJSON(w, 200, map[string]any{"handle": platinumTestHandle, "pid": 7, "pty": false, "replayed": true})
			return
		}
		f.startKeys = append(f.startKeys, key)
		f.procs = append(f.procs, body)
		if f.procStatus != 0 {
			writeJSON(w, f.procStatus, map[string]any{"error": "sandbox not running", "code": "sandbox_not_running"})
			return
		}
		run := platinumRunAnswer{}
		if len(f.runs) > 0 {
			run, f.runs = f.runs[0], f.runs[1:]
		}
		// cmd is sh -c <redirect> interpreter script stdout-file stderr-file.
		cmd, _ := body["cmd"].([]any)
		f.files[cmd[5].(string)] = []byte(run.stdout)
		f.files[cmd[6].(string)] = []byte(run.stderr)
		f.waits = run.waits
		if len(f.waits) == 0 {
			f.waits = []map[string]any{exited(0)}
		}
		if run.hook != nil {
			run.hook(f)
		}
		f.procStartedAt, f.runFor = time.Now(), run.runFor
		if key != "" && (f.startStuck || f.startInProgress > 0) {
			if f.startInProgress > 0 {
				f.startInProgress--
			}
			writeJSON(w, 409, inProgress)
			return
		}
		if f.dropStarts > 0 {
			f.dropStarts--
			dropConnection(w)
			return
		}
		writeJSON(w, 201, map[string]any{"handle": platinumTestHandle, "pid": 7, "pty": false})
	case strings.HasSuffix(p, "/processes") && r.Method == http.MethodGet:
		procs := []map[string]any{}
		for _, proc := range f.procs {
			procs = append(procs, map[string]any{"handle": platinumTestHandle, "pid": 7, "cmd": proc["cmd"], "running": false})
		}
		writeJSON(w, 200, map[string]any{"procs": procs})
	case strings.HasSuffix(p, "/processes/"+platinumTestHandle) && r.Method == http.MethodGet && f.runFor > 0:
		f.waitQueries = append(f.waitQueries, r.URL.RawQuery)
		waitMs, _ := strconv.Atoi(q.Get("wait_ms"))
		if left := time.Until(f.procStartedAt.Add(f.runFor)); left > 0 {
			time.Sleep(min(time.Duration(waitMs)*time.Millisecond, left))
		}
		if time.Now().Before(f.procStartedAt.Add(f.runFor)) {
			writeJSON(w, 200, map[string]any{"running": true, "wait_timed_out": true})
			return
		}
		writeJSON(w, 200, exited(0))
	case strings.HasSuffix(p, "/processes/"+platinumTestHandle) && r.Method == http.MethodGet:
		f.waitQueries = append(f.waitQueries, r.URL.RawQuery)
		answer := f.waits[0]
		if len(f.waits) > 1 {
			f.waits = f.waits[1:]
		}
		if waitMs, _ := strconv.Atoi(q.Get("wait_ms")); answer["running"] == true && waitMs > 0 {
			// A server-side wait that runs out, shortened for the tests.
			time.Sleep(min(time.Duration(waitMs)*time.Millisecond, 20*time.Millisecond))
		}
		writeJSON(w, 200, answer)
	case strings.HasSuffix(p, "/processes/"+platinumTestHandle) && r.Method == http.MethodDelete:
		f.killed++
		if f.killStatus != 0 {
			writeJSON(w, f.killStatus, map[string]any{"error": "agent unreachable", "code": "guest_unreachable"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "handle": platinumTestHandle})
	default:
		writeJSON(w, 404, map[string]any{"error": "no route " + r.Method + " " + p})
	}
}

func (f *fakePlatinum) createBody(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.creates[i]["body"].(map[string]any)
}

func newTestPlatinumProvider(t *testing.T, srv *httptest.Server, extra map[string]any) *PlatinumProvider {
	t.Helper()
	cfg := map[string]any{"api_key": "pt_test_key", "base_url": srv.URL}
	for k, v := range extra {
		cfg[k] = v
	}
	p := newPlatinumProviderFromConfig(cfg)
	p.startPoll = time.Millisecond
	p.retryBackoff = time.Millisecond
	p.waitGrace = 0
	// httptest serves plain HTTP on 127.0.0.1, which Initialize allows.
	if err := p.Initialize(context.Background()); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	return p
}

func newRunningPlatinumInstance(t *testing.T, extra map[string]any) (*fakePlatinum, *PlatinumProvider, *SandboxInstance) {
	t.Helper()
	f, srv := newFakePlatinum(t)
	p := newTestPlatinumProvider(t, srv, extra)
	inst, err := p.CreateInstance(context.Background(), "python")
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	return f, p, inst
}

func TestPlatinumProvider_ProviderTypeAndLanguages(t *testing.T) {
	t.Parallel()
	p := newPlatinumProviderFromConfig(nil)
	if p.ProviderType() != ProviderPlatinum {
		t.Errorf("ProviderType = %q, want %q", p.ProviderType(), ProviderPlatinum)
	}
	if got := strings.Join(p.SupportedLanguages(), ","); got != "python,javascript" {
		t.Errorf("SupportedLanguages = %s", got)
	}
}

func TestPlatinumProvider_Defaults(t *testing.T) {
	for _, k := range []string{"PLATINUM_API_KEY", "PLATINUM_API_URL", "PLATINUM_PYTHON_TEMPLATE", "PLATINUM_NODE_TEMPLATE", "PLATINUM_TIMEOUT", "PLATINUM_ALLOW_INTERNET"} {
		t.Setenv(k, "")
	}
	p := newPlatinumProviderFromEnv()
	if p.pythonTemplate != "pt-base" || p.nodeTemplate != "" {
		t.Errorf("templates = %q/%q, want pt-base and none", p.pythonTemplate, p.nodeTemplate)
	}
	if p.allowInternet {
		t.Error("allowInternet = true, want false by default")
	}
	if p.timeoutSec != 30 || p.maxLifetimeSec != 3600 || p.maxOutputBytes != 1<<20 || p.maxArtifacts != 20 || p.maxArtifactBytes != 10<<20 {
		t.Errorf("unexpected defaults: %+v", p)
	}
}

func TestPlatinumProvider_EnvOverride(t *testing.T) {
	t.Setenv("PLATINUM_API_KEY", "pt_env_key")
	t.Setenv("PLATINUM_API_URL", "https://platinum.example.com/")
	t.Setenv("PLATINUM_PYTHON_TEMPLATE", "py-data")
	t.Setenv("PLATINUM_NODE_TEMPLATE", "node-web")
	t.Setenv("PLATINUM_TIMEOUT", "120")
	t.Setenv("PLATINUM_ALLOW_INTERNET", "true")
	p := newPlatinumProviderFromEnv()
	if p.apiKey != "pt_env_key" || p.baseURL != "https://platinum.example.com" || p.pythonTemplate != "py-data" ||
		p.nodeTemplate != "node-web" || p.timeoutSec != 120 || !p.allowInternet {
		t.Errorf("env not applied: %+v", p)
	}
}

func TestPlatinumProvider_InitializeRejectsBadConfig(t *testing.T) {
	t.Setenv("PLATINUM_API_KEY", "")
	t.Setenv("PLATINUM_API_URL", "")
	if err := newPlatinumProviderFromConfig(map[string]any{}).Initialize(context.Background()); err == nil || !strings.Contains(err.Error(), "API key is required") {
		t.Errorf("missing key: err = %v", err)
	}
	for _, endpoint := range []string{"http://platinum.example.com", "https://", "not a url", "https://user:secret@platinum.example.com", "https://platinum.example.com/?x=1", "https://platinum.example.com/#frag"} {
		err := newPlatinumProviderFromConfig(map[string]any{"api_key": "k", "base_url": endpoint}).Initialize(context.Background())
		if err == nil {
			t.Errorf("endpoint %q accepted", endpoint)
		}
	}
	if err := newPlatinumProviderFromConfig(map[string]any{"api_key": "k", "max_lifetime": 30}).Initialize(context.Background()); err == nil {
		t.Error("max_lifetime below 60 accepted")
	}
	p := newPlatinumProviderFromConfig(map[string]any{"api_key": "k"})
	if err := p.Initialize(context.Background()); err != nil || p.baseURL != platinumDefaultBaseURL {
		t.Errorf("default URL: err = %v, baseURL = %q", err, p.baseURL)
	}
}

// PLATINUM_API_URL goes with PLATINUM_API_KEY: a key entered in Admin
// with a blank API Endpoint goes to the default endpoint the form shows.
func TestPlatinumProvider_EnvEndpointGoesOnlyWithTheEnvKey(t *testing.T) {
	t.Setenv("PLATINUM_API_KEY", "pt_env_key")
	t.Setenv("PLATINUM_API_URL", "https://platinum.example.com/")
	for _, tc := range []struct {
		name    string
		cfg     map[string]any
		key     string
		baseURL string
	}{
		{"admin key, blank endpoint", map[string]any{"api_key": "pt_admin_key", "base_url": " "}, "pt_admin_key", platinumDefaultBaseURL},
		{"admin key, no endpoint", map[string]any{"api_key": "pt_admin_key"}, "pt_admin_key", platinumDefaultBaseURL},
		{"admin key and endpoint", map[string]any{"api_key": "pt_admin_key", "base_url": "https://admin.example.com"}, "pt_admin_key", "https://admin.example.com"},
		{"env key", map[string]any{}, "pt_env_key", "https://platinum.example.com"},
		{"env key, admin endpoint", map[string]any{"base_url": "https://admin.example.com"}, "pt_env_key", "https://admin.example.com"},
	} {
		p := newPlatinumProviderFromConfig(tc.cfg)
		if err := p.Initialize(context.Background()); err != nil {
			t.Fatalf("%s: Initialize: %v", tc.name, err)
		}
		if p.apiKey != tc.key || p.baseURL != tc.baseURL {
			t.Errorf("%s: key %q to %q, want %q to %q", tc.name, p.apiKey, p.baseURL, tc.key, tc.baseURL)
		}
	}
}

func TestPlatinumProvider_AllOpsBeforeInit(t *testing.T) {
	t.Parallel()
	p := newPlatinumProviderFromConfig(map[string]any{"api_key": "k"})
	ctx := context.Background()
	inst := &SandboxInstance{InstanceID: "sbx_1"}
	if _, err := p.CreateInstance(ctx, "python"); err == nil {
		t.Error("CreateInstance before Initialize succeeded")
	}
	if _, err := p.ExecuteCode(ctx, inst, "x", "python", 5, nil); err == nil {
		t.Error("ExecuteCode before Initialize succeeded")
	}
	if err := p.DestroyInstance(ctx, inst); err == nil {
		t.Error("DestroyInstance before Initialize succeeded")
	}
	if err := p.HealthCheck(ctx); err == nil {
		t.Error("HealthCheck before Initialize succeeded")
	}
}

func TestPlatinumProvider_HealthCheckSendsTheKey(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	p := newTestPlatinumProvider(t, srv, nil)
	if err := p.HealthCheck(context.Background()); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	if f.auth != "Bearer pt_test_key" || f.userAgent != "ragflow-platinum" || f.requests[0] != "GET /v1/sandboxes?limit=1" {
		t.Errorf("auth = %q, user agent = %q, requests = %v", f.auth, f.userAgent, f.requests)
	}
}

func TestPlatinumProvider_PythonLifecycle(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	p := newTestPlatinumProvider(t, srv, map[string]any{"max_lifetime": 600, "timeout": 5})
	ctx := context.Background()

	inst, err := p.CreateInstance(ctx, "python3")
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if inst.InstanceID != "sbx_1" || inst.Provider != ProviderPlatinum || inst.Metadata["template"] != "pt-base" {
		t.Fatalf("instance = %+v", inst)
	}
	body := f.createBody(0)
	if body["template"] != "pt-base" || body["ttl_seconds"] != float64(600) || body["allow_internet_access"] != false || body["image"] != nil {
		t.Errorf("create body = %v", body)
	}
	if meta, _ := body["metadata"].(map[string]any); meta["created_by"] != "ragflow" {
		t.Errorf("create metadata = %v", body["metadata"])
	}
	if q := f.creates[0]["query"].(string); !strings.Contains(q, "wait_for_state=running") {
		t.Errorf("create query = %q", q)
	}

	marker := "__RAGFLOW_RESULT__:" + base64.StdEncoding.EncodeToString([]byte(`{"present":true,"value":42,"type":"json"}`))
	png := []byte("\x89PNG fake")
	f.mu.Lock()
	// The working directory is named by the provider, so the artifacts are
	// put under the directory its mkdir made, while the process "runs".
	f.runs = []platinumRunAnswer{{stdout: "hello\n" + marker + "\n", stderr: "warn\n", hook: func(f *fakePlatinum) {
		dir := f.mkdirs[0]
		f.listings[dir] = []map[string]any{
			{"name": "plots", "size": 4096, "mode": 493, "is_dir": true},
			{"name": "out.csv", "size": 8, "mode": 420, "is_dir": false},
		}
		f.listings[dir+"/plots"] = []map[string]any{{"name": "chart.png", "size": len(png), "mode": 420, "is_dir": false}}
		f.files[dir+"/out.csv"] = []byte("a,b\n1,2\n")
		f.files[dir+"/plots/chart.png"] = png
	}}}
	f.mu.Unlock()

	res, err := p.ExecuteCode(ctx, inst, "def main(x):\n    return x\n", "python", 600, map[string]any{"x": 1})
	if err != nil {
		t.Fatalf("ExecuteCode: %v", err)
	}
	if res.Stdout != "hello\n" || res.Stderr != "warn\n" || res.ExitCode != 0 {
		t.Errorf("result = %+v", res)
	}
	if structured, _ := res.Metadata["structured_result"].(map[string]any); structured["value"] != float64(42) {
		t.Errorf("structured_result = %v", res.Metadata["structured_result"])
	}
	workDir := res.Metadata["remote_work_dir"].(string)
	runDir := strings.TrimSuffix(workDir, "/work")
	if !strings.HasPrefix(runDir, "/workspace/ragflow-codeexec-") || f.mkdirs[0] != workDir+"/artifacts" {
		t.Errorf("work dir = %q, mkdirs = %v", workDir, f.mkdirs)
	}
	script := string(f.files[workDir+"/main.py"])
	if !strings.HasPrefix(script, "def main(x):") || !strings.Contains(script, "__RAGFLOW_RESULT__") {
		t.Errorf("script = %q", script)
	}
	proc := f.procs[0]
	cmd, _ := json.Marshal(proc["cmd"])
	want, _ := json.Marshal([]string{"sh", "-c", `exec "$0" "$1" >"$2" 2>"$3"`, "python3", "main.py", runDir + "/stdout", runDir + "/stderr"})
	if string(cmd) != string(want) || proc["cwd"] != workDir || proc["timeout_ms"] != float64(5000) {
		t.Errorf("process body = %v (the 600 s request is clamped to the configured 5 s)", proc)
	}
	if len(f.waitQueries) != 1 || !strings.HasPrefix(f.waitQueries[0], "wait_ms=") {
		t.Errorf("wait queries = %v", f.waitQueries)
	}
	artifacts := res.Metadata["artifacts"].([]map[string]any)
	if len(artifacts) != 2 || artifacts[0]["name"] != "out.csv" || artifacts[1]["name"] != "plots/chart.png" ||
		artifacts[0]["mime_type"] != "text/csv; charset=utf-8" || artifacts[1]["content_b64"] != base64.StdEncoding.EncodeToString(png) {
		t.Errorf("artifacts = %v", artifacts)
	}

	if err := p.DestroyInstance(ctx, inst); err != nil {
		t.Fatalf("DestroyInstance: %v", err)
	}
	if err := p.DestroyInstance(ctx, inst); err != nil {
		t.Fatalf("second DestroyInstance: %v", err)
	}
	if len(f.deleted) != 1 || f.deleted[0] != "sbx_1" {
		t.Errorf("deleted = %v, want one DELETE", f.deleted)
	}
	if _, err := p.ExecuteCode(ctx, inst, "x", "python", 5, nil); err == nil || !strings.Contains(err.Error(), "unknown instance") {
		t.Errorf("ExecuteCode after destroy: %v", err)
	}
}

func TestPlatinumProvider_NodeTemplateOrDefaultImage(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	p := newTestPlatinumProvider(t, srv, nil)
	ctx := context.Background()
	inst, err := p.CreateInstance(ctx, "javascript")
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	body := f.createBody(0)
	image, _ := body["image"].(map[string]any)
	if body["template"] != nil || image["base_image"] != "node:22-bookworm-slim" {
		t.Errorf("create body = %v", body)
	}
	if _, err := p.ExecuteCode(ctx, inst, "function main() { return 1 }", "nodejs", 0, nil); err != nil {
		t.Fatalf("ExecuteCode: %v", err)
	}
	if cmd, _ := f.procs[0]["cmd"].([]any); cmd[3] != "node" || cmd[4] != "main.js" || f.procs[0]["timeout_ms"] != float64(30000) {
		t.Errorf("process body = %v", f.procs[0])
	}

	withTemplate := newTestPlatinumProvider(t, srv, map[string]any{"node_template": "node-web"})
	if _, err := withTemplate.CreateInstance(ctx, "node"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if body := f.createBody(1); body["template"] != "node-web" || body["image"] != nil {
		t.Errorf("create body = %v", body)
	}
	if _, err := p.CreateInstance(ctx, "ruby"); err == nil {
		t.Error("unsupported language accepted")
	}
}

func TestPlatinumProvider_NonZeroExitIsAResult(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{stderr: "boom\n", waits: []map[string]any{exited(3)}}}
	f.mu.Unlock()
	res, err := p.ExecuteCode(context.Background(), inst, "import sys\nsys.exit(3)\n", "python", 5, nil)
	if err != nil {
		t.Fatalf("ExecuteCode: %v", err)
	}
	if res.ExitCode != 3 || res.Stderr != "boom\n" || f.killed != 0 {
		t.Errorf("result = %+v, kills = %d", res, f.killed)
	}
}

func TestPlatinumProvider_TimeoutIsAnError(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, map[string]any{"timeout": 2})
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{stdout: "start\n", waits: []map[string]any{{"running": false, "exit_code": 137, "signal": 9, "timed_out": true}}}}
	f.mu.Unlock()
	_, err := p.ExecuteCode(context.Background(), inst, "import time\ntime.sleep(60)\n", "python", 0, nil)
	if err == nil || !strings.Contains(err.Error(), "timed out after 2 seconds") {
		t.Fatalf("err = %v", err)
	}
	if f.procs[0]["timeout_ms"] != float64(2000) {
		t.Errorf("timeout_ms = %v", f.procs[0]["timeout_ms"])
	}
}

func TestPlatinumProvider_WaitsUntilTheProcessEnds(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	running := map[string]any{"running": true, "wait_timed_out": true}
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{stdout: "done\n", waits: []map[string]any{running, running, exited(0)}}}
	f.mu.Unlock()
	res, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil)
	if err != nil {
		t.Fatalf("ExecuteCode: %v", err)
	}
	if res.Stdout != "done\n" || len(f.waitQueries) != 3 || f.killed != 0 {
		t.Errorf("stdout = %q, waits = %v, kills = %d", res.Stdout, f.waitQueries, f.killed)
	}
}

func TestPlatinumProvider_ProcessPastItsDeadlineIsKilled(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{waits: []map[string]any{{"running": true, "wait_timed_out": true}}}}
	f.mu.Unlock()
	if _, err := p.ExecuteCode(context.Background(), inst, "x", "python", 1, nil); err == nil || !strings.Contains(err.Error(), "timed out after 1 seconds") {
		t.Fatalf("err = %v", err)
	}
	if f.killed != 1 {
		t.Errorf("kills = %d, want the process killed", f.killed)
	}
}

func TestPlatinumProvider_OutputLimit(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]platinumRunAnswer{
		"stdout":            {stdout: strings.Repeat("x", 1025)},
		"stdout and stderr": {stdout: strings.Repeat("x", 600), stderr: strings.Repeat("e", 600)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, p, inst := newRunningPlatinumInstance(t, map[string]any{"max_output_bytes": 1024})
			f.mu.Lock()
			f.runs = []platinumRunAnswer{run}
			f.mu.Unlock()
			if _, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil); err == nil || !strings.Contains(err.Error(), "output exceeded 1024 bytes") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestPlatinumProvider_CreateWaitsForRunning(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.createState = "provisioning"
	f.pollStates = []string{"provisioning", "running"}
	p := newTestPlatinumProvider(t, srv, nil)
	if _, err := p.CreateInstance(context.Background(), "python"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if len(f.deleted) != 0 {
		t.Errorf("deleted = %v", f.deleted)
	}
}

func TestPlatinumProvider_FailedStartIsDeleted(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.createState = "provisioning"
	f.pollStates = []string{"failed-start"}
	p := newTestPlatinumProvider(t, srv, nil)
	if _, err := p.CreateInstance(context.Background(), "python"); err == nil || !strings.Contains(err.Error(), "did not start") {
		t.Fatalf("err = %v", err)
	}
	if len(f.deleted) != 1 || f.deleted[0] != "sbx_1" {
		t.Errorf("deleted = %v, want the failed sandbox deleted", f.deleted)
	}
}

func TestPlatinumProvider_CreateRetriesAPendingImageBuild(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.createAnswers = []func(http.ResponseWriter){func(w http.ResponseWriter) {
		w.Header().Set("Retry-After", "1")
		writeJSON(w, 503, map[string]any{"error": "the image is still building; retry the create", "code": "image_build_pending", "retryable": true})
	}}
	p := newTestPlatinumProvider(t, srv, nil)
	inst, err := p.CreateInstance(context.Background(), "javascript")
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if len(f.creates) != 2 || inst.InstanceID != "sbx_1" {
		t.Errorf("creates = %d, instance = %+v", len(f.creates), inst)
	}
}

func TestPlatinumProvider_CreateErrorCarriesTheAPICode(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.createAnswers = []func(http.ResponseWriter){func(w http.ResponseWriter) {
		writeJSON(w, 402, map[string]any{"error": "insufficient credits", "code": "insufficient_credits"})
	}}
	p := newTestPlatinumProvider(t, srv, nil)
	_, err := p.CreateInstance(context.Background(), "python")
	if err == nil || !strings.Contains(err.Error(), "HTTP 402 insufficient_credits: insufficient credits") {
		t.Fatalf("err = %v", err)
	}
	if len(f.creates) != 1 {
		t.Errorf("creates = %d, a refused create is not sent again", len(f.creates))
	}
}

// An error body is quoted into the error, capped at 500 bytes. The cut
// lands on a character boundary, and bytes that are not UTF-8 are dropped.
func TestPlatinumErrorFrom_KeepsTheMessageValidUTF8(t *testing.T) {
	t.Parallel()
	errorFrom := func(body string) string {
		resp := &http.Response{StatusCode: http.StatusBadGateway, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
		var apiErr *platinumAPIError
		if !errors.As(platinumErrorFrom(resp), &apiErr) {
			t.Fatalf("platinumErrorFrom did not return a *platinumAPIError")
		}
		return apiErr.Message
	}
	jsonError := func(msg string) string {
		raw, _ := json.Marshal(map[string]any{"error": msg, "code": "upstream"})
		return string(raw)
	}
	for _, tc := range []struct{ name, body, want string }{
		// "x" and 3-byte characters put byte 500 inside the 167th character.
		{"3-byte characters", "x" + strings.Repeat("错", 400), "x" + strings.Repeat("错", 166)},
		// "xy" and 4-byte characters put byte 500 inside the 125th character.
		{"4-byte characters", "xy" + strings.Repeat("😀", 200), "xy" + strings.Repeat("😀", 124)},
		{"JSON message", jsonError("x" + strings.Repeat("错", 400)), "x" + strings.Repeat("错", 166)},
		{"ASCII", strings.Repeat("a", 800), strings.Repeat("a", 500)},
		{"short", " 上游网关错误 ", "上游网关错误"},
		{"not UTF-8", "caf\xe9 au lait", "caf au lait"},
		{"not UTF-8 at the cut", strings.Repeat("a", 499) + "\x80\x80\x80\x80\x80", strings.Repeat("a", 499)},
	} {
		got := errorFrom(tc.body)
		if !utf8.ValidString(got) {
			t.Errorf("%s: message is not valid UTF-8: ends in %q", tc.name, got[max(len(got)-4, 0):])
		}
		if got != tc.want {
			t.Errorf("%s: message has %d bytes, want %d", tc.name, len(got), len(tc.want))
		}
	}
}

// Retry-After is seconds or an HTTP-date (RFC 9110, section 10.2.3).
func TestPlatinumRetryAfter_SecondsOrHTTPDate(t *testing.T) {
	t.Parallel()
	retryAfter := func(value string) time.Duration {
		return platinumRetryAfter(&http.Response{Header: http.Header{"Retry-After": []string{value}}})
	}
	if got := retryAfter("3"); got != 3*time.Second {
		t.Errorf("seconds: %s, want 3s", got)
	}
	if got := retryAfter(time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)); got < 25*time.Second || got > 30*time.Second {
		t.Errorf("HTTP-date 30 s ahead: %s", got)
	}
	for _, value := range []string{time.Now().Add(-time.Minute).UTC().Format(http.TimeFormat), "-5", "soon", ""} {
		if got := retryAfter(value); got != 0 {
			t.Errorf("%q: %s, want no wait", value, got)
		}
	}
	if got := retryAfter("99999999999999999"); got != 24*time.Hour {
		t.Errorf("huge: %s, want the 24 h cap", got)
	}
}

func TestPlatinumProvider_DestroyKeepsTheRecordUntilDeleted(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	ctx := context.Background()
	f.mu.Lock()
	f.deleteStatus = []int{403}
	f.mu.Unlock()
	if err := p.DestroyInstance(ctx, inst); err == nil {
		t.Fatal("refused DELETE reported success")
	}
	if len(p.instances) != 1 {
		t.Fatal("instance forgotten after a failed DELETE")
	}
	// 5xx answers are sent again within one call.
	f.mu.Lock()
	f.deleteStatus = []int{502, 503}
	f.mu.Unlock()
	if err := p.DestroyInstance(ctx, inst); err != nil {
		t.Fatalf("DestroyInstance: %v", err)
	}
	if len(p.instances) != 0 || len(f.deleted) != 1 {
		t.Errorf("instances = %v, deleted = %v", p.instances, f.deleted)
	}

	// A sandbox that is already gone counts as deleted.
	inst, err := p.CreateInstance(ctx, "python")
	if err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.deleteStatus = []int{404}
	f.mu.Unlock()
	if err := p.DestroyInstance(ctx, inst); err != nil || len(p.instances) != 0 {
		t.Errorf("404: err = %v, instances = %v", err, p.instances)
	}
}

func TestPlatinumProvider_ArtifactRules(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		entries []map[string]any
		files   map[string]string
		want    string
	}{
		{"unsupported type", []map[string]any{{"name": "run.sh", "size": 2}}, map[string]string{"run.sh": "ls"}, "unsupported artifact type"},
		{"symlink", []map[string]any{{"name": "data.csv", "size": 11}}, map[string]string{"data.csv": "root:x:0:0:root:/root:/bin/sh\n"}, "symlinks"},
		{"too large", []map[string]any{{"name": "big.json", "size": 2048}}, nil, "exceeds 1024 bytes"},
		{"too many", []map[string]any{{"name": "a.csv", "size": 1}, {"name": "b.csv", "size": 1}, {"name": "c.csv", "size": 1}}, map[string]string{"a.csv": "1", "b.csv": "1", "c.csv": "1"}, "more than 2 artifacts"},
		{"bad name", []map[string]any{{"name": "../x.csv", "size": 1}}, nil, "invalid artifact entry name"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, p, inst := newRunningPlatinumInstance(t, map[string]any{"max_artifacts": 2, "max_artifact_bytes": 1024})
			f.mu.Lock()
			f.runs = []platinumRunAnswer{{hook: func(f *fakePlatinum) {
				dir := f.mkdirs[0]
				f.listings[dir] = tc.entries
				for name, content := range tc.files {
					f.files[dir+"/"+name] = []byte(content)
				}
			}}}
			f.mu.Unlock()
			if _, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestPlatinumProvider_ProcessStartErrorCarriesTheAPICode(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.procStatus = http.StatusConflict
	f.mu.Unlock()
	_, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil)
	if err == nil || !strings.Contains(err.Error(), "start process") || !strings.Contains(err.Error(), "sandbox_not_running") {
		t.Fatalf("err = %v", err)
	}
	if len(f.procs) != 1 {
		t.Errorf("process starts = %d, a process start is sent once", len(f.procs))
	}
}

func TestPlatinumProvider_RedirectToPlainHTTPIsRefused(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	// 0.0.0.0 reaches the same test server, but plain HTTP to it fails the
	// endpoint rule, like a redirect to http:// on a public host.
	f.redirect = "http://0.0.0.0:" + srv.URL[strings.LastIndex(srv.URL, ":")+1:] + "/redirected"
	p := newTestPlatinumProvider(t, srv, nil)
	err := p.HealthCheck(context.Background())
	if err == nil || !strings.Contains(err.Error(), "redirect") || !strings.Contains(err.Error(), "must use https") {
		t.Errorf("err = %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.followed {
		t.Error("the request followed a redirect to plain HTTP")
	}
}

func TestPlatinumProvider_FailedStartReportsAFailedCleanup(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.createState = "provisioning"
	f.pollStates = []string{"failed-start"}
	f.deleteStatus = []int{403}
	p := newTestPlatinumProvider(t, srv, nil)
	_, err := p.CreateInstance(context.Background(), "python")
	if err == nil || !strings.Contains(err.Error(), "did not start") || !strings.Contains(err.Error(), "delete sandbox sbx_1") || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("err = %v", err)
	}
}

func TestPlatinumProvider_SlowStatusCallIsBoundedByTheDeadline(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.waitDelay = 5 * time.Second
	f.runs = []platinumRunAnswer{{waits: []map[string]any{{"running": true, "wait_timed_out": true}}}}
	f.mu.Unlock()
	start := time.Now()
	_, err := p.ExecuteCode(context.Background(), inst, "x", "python", 1, nil)
	if err == nil || !strings.Contains(err.Error(), "timed out after 1 seconds") {
		t.Fatalf("err = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("ExecuteCode returned %s after the start, past the 1 s deadline", elapsed)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.killed != 1 {
		t.Errorf("kills = %d, want the process killed", f.killed)
	}
}

func TestPlatinumProvider_ArtifactTraversalIsBounded(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, map[string]any{"max_artifacts": 2})
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{hook: func(f *fakePlatinum) {
		// A wide tree of empty directories holds no file for the artifact
		// count to stop at.
		dir := f.mkdirs[0]
		entries := make([]map[string]any, 0, platinumMaxArtifactEntries+50)
		for i := range platinumMaxArtifactEntries + 50 {
			name := fmt.Sprintf("d%04d", i)
			entries = append(entries, map[string]any{"name": name, "is_dir": true})
			f.listings[dir+"/"+name] = []map[string]any{}
		}
		f.listings[dir] = entries
	}}}
	f.mu.Unlock()
	_, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil)
	if err == nil || !strings.Contains(err.Error(), "more than") || !strings.Contains(err.Error(), "entries") {
		t.Fatalf("err = %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	lists := 0
	for _, r := range f.requests {
		if strings.HasSuffix(r, "/files/list") {
			lists++
		}
	}
	if lists > platinumMaxArtifactEntries+1 {
		t.Errorf("directory listings = %d, want at most %d", lists, platinumMaxArtifactEntries+1)
	}
}

func TestPlatinumProvider_ArtifactCollectionHasADeadline(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	p.collectTimeout = 200 * time.Millisecond
	f.mu.Lock()
	f.listDelay = 5 * time.Second
	f.mu.Unlock()
	start := time.Now()
	_, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil)
	if err == nil || !strings.Contains(err.Error(), "artifacts") {
		t.Fatalf("err = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("artifact collection ran %s, past its deadline", elapsed)
	}
}

func TestPlatinumProvider_SandboxLostAfterExitIsAnError(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{stdout: "lost\n", hook: func(f *fakePlatinum) { f.gone = true }}}
	f.mu.Unlock()
	res, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil)
	if err == nil || !strings.Contains(err.Error(), "sandbox_not_found") {
		t.Fatalf("result = %+v, err = %v; a sandbox lost after the exit must not read as empty output", res, err)
	}
}

func TestPlatinumProvider_MissingOutputFileIsAnError(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{hook: func(f *fakePlatinum) {
		for path := range f.files {
			if strings.HasSuffix(path, "/stdout") {
				delete(f.files, path)
			}
		}
	}}}
	f.mu.Unlock()
	if _, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil); err == nil || !strings.Contains(err.Error(), "read stdout") {
		t.Fatalf("err = %v", err)
	}
}

func TestPlatinumProvider_LastSecondIsNotABurstOfPolls(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{runFor: time.Minute}}
	f.mu.Unlock()
	// With no grace, the whole 1 s run is inside the last second before
	// the deadline.
	start := time.Now()
	if _, err := p.ExecuteCode(context.Background(), inst, "x", "python", 1, nil); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("err = %v", err)
	}
	if elapsed := time.Since(start); elapsed < 950*time.Millisecond {
		t.Errorf("timed out after %s, before the 1 s deadline", elapsed)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.waitQueries) > 10 {
		t.Errorf("%d status calls in the last second, want a few waits, not a burst of polls", len(f.waitQueries))
	}
	for _, q := range f.waitQueries {
		if q == "wait_ms=0" {
			t.Error("a zero-length wait was sent")
			break
		}
	}
}

func TestPlatinumProvider_ProcessEndingInTheLastStretchSucceeds(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{stdout: "late\n", runFor: 900 * time.Millisecond}}
	f.mu.Unlock()
	res, err := p.ExecuteCode(context.Background(), inst, "x", "python", 1, nil)
	if err != nil || res.Stdout != "late\n" {
		t.Fatalf("a process that ends 0.1 s before its deadline: result = %+v, err = %v", res, err)
	}
}

func TestPlatinumProvider_DeadlineCountsFromTheProcessStart(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	// The start answer takes 0.6 s; the process then runs 0.9 s of its 1 s.
	f.startDelay = 600 * time.Millisecond
	f.runs = []platinumRunAnswer{{stdout: "done\n", runFor: 900 * time.Millisecond}}
	f.mu.Unlock()
	res, err := p.ExecuteCode(context.Background(), inst, "x", "python", 1, nil)
	if err != nil || res.Stdout != "done\n" {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
}

func TestPlatinumProvider_RedirectedDeleteIsNotADeletion(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	// Followed as a GET, this would answer 200 with the running sandbox.
	f.deleteRedirect = "/v1/sandboxes/sbx_1"
	f.mu.Unlock()
	if err := p.DestroyInstance(context.Background(), inst); err == nil {
		t.Fatal("a DELETE answered with a redirect was reported as a deletion")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(p.instances) != 1 || len(f.deleted) != 0 {
		t.Errorf("instances = %v, deleted = %v, want the instance kept for a retry", p.instances, f.deleted)
	}
}

func TestPlatinumProvider_SameHostRedirectWithAQueryIsFollowed(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.redirect = srv.URL + "/v1/sandboxes/?limit=1"
	p := newTestPlatinumProvider(t, srv, nil)
	if err := p.HealthCheck(context.Background()); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
}

func TestPlatinumProvider_KeyedCreateHonoursRetryAfter(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	pending := func(w http.ResponseWriter) {
		w.Header().Set("Retry-After", "1")
		writeJSON(w, 503, map[string]any{"error": "the image is still building; retry the create", "code": "image_build_pending", "retryable": true})
	}
	f.createAnswers = []func(http.ResponseWriter){pending, pending}
	p := newTestPlatinumProvider(t, srv, nil)
	if _, err := p.CreateInstance(context.Background(), "javascript"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.createTimes) != 3 {
		t.Fatalf("creates = %d, want 3", len(f.createTimes))
	}
	for i := 1; i < len(f.createTimes); i++ {
		if gap := f.createTimes[i].Sub(f.createTimes[i-1]); gap < 900*time.Millisecond {
			t.Errorf("create %d came %s after the one before, inside its Retry-After of 1 s", i+1, gap)
		}
	}
}

func TestPlatinumProvider_TruncatedCreateAnswerIsSentAgain(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.truncateCreates = 1
	p := newTestPlatinumProvider(t, srv, nil)
	inst, err := p.CreateInstance(context.Background(), "python")
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if inst.InstanceID != "sbx_1" || f.created != 1 || len(f.creates) != 2 {
		t.Errorf("instance = %s, sandboxes made = %d, creates sent = %d", inst.InstanceID, f.created, len(f.creates))
	}
}

func TestPlatinumProvider_MalformedAnswerIsNotSentAgain(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.createAnswers = []func(http.ResponseWriter){func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(201)
		_, _ = io.WriteString(w, "not json")
	}}
	p := newTestPlatinumProvider(t, srv, nil)
	if _, err := p.CreateInstance(context.Background(), "python"); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("err = %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.creates) != 1 {
		t.Errorf("creates = %d, a complete but malformed answer is not sent again", len(f.creates))
	}
}

func TestPlatinumProvider_CreateInProgressIsSentAgain(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.createInProgress = 1
	p := newTestPlatinumProvider(t, srv, nil)
	if _, err := p.CreateInstance(context.Background(), "python"); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.created != 1 || len(f.creates) != 2 || f.creates[0]["key"] != f.creates[1]["key"] {
		t.Errorf("sandboxes made = %d, creates = %v", f.created, f.creates)
	}
}

func TestPlatinumProvider_StartInProgressIsSentAgain(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.startInProgress = 1
	f.runs = []platinumRunAnswer{{stdout: "once\n"}}
	f.mu.Unlock()
	res, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil)
	if err != nil || res.Stdout != "once\n" {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.procs) != 1 {
		t.Errorf("processes started = %d, want 1", len(f.procs))
	}
}

func TestPlatinumProvider_StuckStartIsFoundByItsCommand(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	// Every keyed start answers 409 idempotency_in_progress, but the first
	// one started the process, which the process list shows.
	f.startStuck = true
	f.runs = []platinumRunAnswer{{stdout: "found\n"}}
	f.mu.Unlock()
	res, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil)
	if err != nil || res.Stdout != "found\n" {
		t.Fatalf("result = %+v, err = %v", res, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.procs) != 1 {
		t.Errorf("processes started = %d, want 1", len(f.procs))
	}
}

func TestPlatinumProvider_LostCreateAnswerIsRecovered(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.dropCreates = 1
	p := newTestPlatinumProvider(t, srv, nil)
	inst, err := p.CreateInstance(context.Background(), "python")
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if inst.InstanceID != "sbx_1" || f.created != 1 || len(f.creates) != 2 {
		t.Fatalf("instance = %s, sandboxes made = %d, creates sent = %d", inst.InstanceID, f.created, len(f.creates))
	}
	if k0, k1 := f.creates[0]["key"].(string), f.creates[1]["key"].(string); len(k0) < 8 || k0 != k1 {
		t.Errorf("Idempotency-Key = %q then %q, want one key on both", k0, k1)
	}
}

func TestPlatinumProvider_LostProcessStartAnswerIsRecovered(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.dropStarts = 1
	f.runs = []platinumRunAnswer{{stdout: "once\n"}}
	f.mu.Unlock()
	res, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil)
	if err != nil {
		t.Fatalf("ExecuteCode: %v", err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if res.Stdout != "once\n" || len(f.procs) != 1 || len(f.startKeys) != 1 || len(f.startKeys[0]) < 8 {
		t.Errorf("stdout = %q, processes started = %d, keys = %v", res.Stdout, len(f.procs), f.startKeys)
	}
}

func TestPlatinumProvider_RedirectToAnotherHostIsRefused(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	other, otherSrv := newFakePlatinum(t)
	f.redirect = otherSrv.URL + "/redirected"
	p := newTestPlatinumProvider(t, srv, nil)
	err := p.HealthCheck(context.Background())
	if err == nil || !strings.Contains(err.Error(), "another host") {
		t.Errorf("err = %v", err)
	}
	other.mu.Lock()
	defer other.mu.Unlock()
	if other.followed {
		t.Error("the request followed a redirect to another host")
	}
}

func TestPlatinumProvider_FailedKillIsReported(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.killStatus = http.StatusBadGateway
	f.runs = []platinumRunAnswer{{waits: []map[string]any{{"running": true, "wait_timed_out": true}}}}
	f.mu.Unlock()
	_, err := p.ExecuteCode(context.Background(), inst, "x", "python", 1, nil)
	if err == nil || !strings.Contains(err.Error(), "timed out") || !strings.Contains(err.Error(), "kill process "+platinumTestHandle) {
		t.Fatalf("err = %v", err)
	}
}

func TestPlatinumProvider_UnusedAnswerBodiesAreBounded(t *testing.T) {
	t.Parallel()
	f, srv := newFakePlatinum(t)
	f.endlessList = true
	p := newTestPlatinumProvider(t, srv, nil)
	start := time.Now()
	if err := p.HealthCheck(context.Background()); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Errorf("HealthCheck read an endless answer for %s", elapsed)
	}
}

func TestPlatinumProvider_ShortOutputReadIsAnError(t *testing.T) {
	t.Parallel()
	f, p, inst := newRunningPlatinumInstance(t, nil)
	f.mu.Lock()
	f.runs = []platinumRunAnswer{{stdout: "0123456789\n", hook: func(f *fakePlatinum) { f.shortRead = true }}}
	f.mu.Unlock()
	res, err := p.ExecuteCode(context.Background(), inst, "x", "python", 5, nil)
	if err == nil || !strings.Contains(err.Error(), "read stdout") {
		t.Fatalf("result = %+v, err = %v; a short read must not pass as the whole output", res, err)
	}
}
