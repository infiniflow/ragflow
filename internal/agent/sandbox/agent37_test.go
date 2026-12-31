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
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"ragflow/internal/common"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

const agent37TestKey = "sk_live_test"

type agent37Answer func(w http.ResponseWriter, r *http.Request)

func agent37JSON(status int, body any) agent37Answer {
	return func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, status, body) }
}

// agent37Fault answers one request in place of the fake. With after set,
// the fake does the work first, and only its answer is lost.
type agent37Fault struct {
	after  bool
	answer agent37Answer
}

// agent37Stall gives no answer until the client goes away.
func agent37Stall(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

func agent37Drop(w http.ResponseWriter, _ *http.Request) {
	if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
		_ = conn.Close()
	}
}

func agent37Fail(status int, body any) agent37Fault {
	return agent37Fault{answer: agent37JSON(status, body)}
}

func agent37Code(code string) map[string]any {
	return map[string]any{"error": map[string]any{"code": code, "message": "message for " + code}}
}

type agent37Entry struct {
	kind, name string
	size       int
}

// fakeAgent37 is an in-memory stand-in for the two Agent37 hosts. It runs
// no code: a run gives the result a test set. It rejects a request with
// the wrong host, key header, instance id or body.
type fakeAgent37 struct {
	t       *testing.T
	control *httptest.Server
	execs   *httptest.Server
	trips   atomic.Int32                     // requests the client tried to send
	gate    func(op string, r *http.Request) // runs before each command, set before the first request

	mu        sync.Mutex
	calls     []string
	faults    map[string][]agent37Fault
	created   map[string]string // Idempotency-Key -> instance id
	bodies    []map[string]any
	live      map[string]bool
	states    []string // statuses before "running"
	names     map[string]string
	answers   map[string]map[string]any
	files     map[string][]byte
	runs      [][]string
	exitCode  int
	elapsedMS int
	stdout    string
	stderr    string
	report    string // replaces the first line of a run's answer
	entries   []agent37Entry
	listing   []byte // replaces the listing built from entries
}

func newFakeAgent37(t *testing.T) *fakeAgent37 {
	f := &fakeAgent37{
		t: t, faults: map[string][]agent37Fault{}, created: map[string]string{}, live: map[string]bool{},
		names: map[string]string{}, answers: map[string]map[string]any{}, files: map[string][]byte{}, elapsedMS: 40,
	}
	f.control = httptest.NewServer(http.HandlerFunc(f.serveControl))
	f.execs = httptest.NewServer(http.HandlerFunc(f.serveExec))
	t.Cleanup(f.control.Close)
	t.Cleanup(f.execs.Close)
	return f
}

func (f *fakeAgent37) provider(cfg map[string]any) *Agent37Provider {
	f.t.Helper()
	config := map[string]any{"api_key": agent37TestKey}
	for k, v := range cfg {
		config[k] = v
	}
	p := newAgent37ProviderFromConfig(config)
	p.controlURL, p.execURL = f.control.URL, f.execs.URL
	p.startPoll, p.retryBackoff = time.Millisecond, time.Millisecond
	if err := p.Initialize(f.t.Context()); err != nil {
		f.t.Fatalf("Initialize: %v", err)
	}
	p.client.Transport = f
	return p
}

// RoundTrip counts requests on the client side, and checks that a run gets
// its own time and the grace to report it.
func (f *fakeAgent37) RoundTrip(req *http.Request) (*http.Response, error) {
	f.trips.Add(1)
	if strings.HasSuffix(req.URL.Path, "/exec") {
		body, _ := req.GetBody()
		op, args, _, _ := agent37ReadExec(f.t, body)
		if op == "run" {
			seconds, _ := strconv.Atoi(args[3])
			want := time.Duration(seconds+agent37KillGrace)*time.Second + agent37ExecGrace
			deadline, _ := req.Context().Deadline()
			if left := time.Until(deadline); left > want || left < want-20*time.Second {
				f.t.Errorf("a run of %d s may take %s, want %s", seconds, left, want)
			}
		}
	}
	return http.DefaultTransport.RoundTrip(req)
}

// agent37ReadExec reads an exec body, and refuses fields the API does not
// know.
func agent37ReadExec(t *testing.T, body io.Reader) (op string, args []string, name, command string) {
	var request struct {
		Command string `json:"command"`
		Name    string `json:"name"`
	}
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		t.Errorf("exec body: %v", err)
	}
	header, script, _ := strings.Cut(request.Command, "\n")
	op = map[string]string{agent37WriteScript: "write", agent37RunScript: "run", agent37ReadScript: "read"}[script]
	return op, agent37Unquote(t, strings.TrimPrefix(header, "set -- ")), request.Name, request.Command
}

// answer gives the result of work, or the next fault queued for op. The
// caller sends it after it released the mutex, so that a slow answer does
// not hold up the other requests.
func (f *fakeAgent37) answer(op string, work func() (int, any)) agent37Answer {
	f.calls = append(f.calls, op)
	if queue := f.faults[op]; len(queue) > 0 {
		f.faults[op] = queue[1:]
		if queue[0].after {
			work()
		}
		return queue[0].answer
	}
	return agent37JSON(work())
}

func (f *fakeAgent37) count(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call == op {
			n++
		}
	}
	return n
}

func (f *fakeAgent37) liveCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.live)
}

func (f *fakeAgent37) serveControl(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.answerControl(r, raw)(w, r)
}

func (f *fakeAgent37) answerControl(r *http.Request, raw []byte) agent37Answer {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+agent37TestKey || r.Header.Get("X-Agent37-Key") != "" {
		f.t.Errorf("%s %s: wrong key headers", r.Method, r.URL.Path)
		return agent37JSON(401, agent37Code("invalid_api_key"))
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/instances/")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/v1/templates":
		return f.answer("health", func() (int, any) { return 200, map[string]any{"data": []any{}} })
	case r.Method == http.MethodPost && r.URL.Path == "/v1/instances":
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		for field := range body {
			if !slices.Contains([]string{"template", "type", "network", "metadata", "auto_sleep", "idle_timeout_seconds", "auto_delete_seconds"}, field) {
				f.t.Errorf("create with unknown field %q", field)
			}
		}
		key := r.Header.Get("Idempotency-Key")
		if key == "" {
			f.t.Error("create without an Idempotency-Key")
		}
		f.bodies = append(f.bodies, body)
		return f.answer("create", func() (int, any) {
			status := 200
			if f.created[key] == "" {
				status = 201
				f.created[key] = fmt.Sprintf("inst%06d", len(f.created)+1)
				f.live[f.created[key]] = true
			}
			return status, map[string]any{"id": f.created[key], "status": f.state()}
		})
	case r.Method == http.MethodGet && f.live[id]:
		return f.answer("get", func() (int, any) { return 200, map[string]any{"id": id, "status": f.state()} })
	case r.Method == http.MethodDelete:
		return f.answer("delete", func() (int, any) {
			if !f.live[id] {
				return 404, agent37Code("not_found")
			}
			delete(f.live, id)
			return 200, map[string]any{"id": id, "deleted": true}
		})
	default:
		f.t.Errorf("unexpected control request %s %s", r.Method, r.URL.Path)
		return agent37JSON(404, agent37Code("not_found"))
	}
}

func (f *fakeAgent37) state() string {
	if len(f.states) == 0 {
		return "running"
	}
	state := f.states[0]
	f.states = f.states[1:]
	return state
}

func (f *fakeAgent37) serveExec(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.answerExec(r, raw)(w, r)
}

func (f *fakeAgent37) answerExec(r *http.Request, raw []byte) agent37Answer {
	op, args, name, command := agent37ReadExec(f.t, bytes.NewReader(raw))
	if f.gate != nil {
		f.gate(op, r)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("X-Agent37-Key") != agent37TestKey || r.Header.Get("Authorization") != "" {
		f.t.Errorf("%s %s: wrong key headers", r.Method, r.URL.Path)
		return agent37JSON(401, map[string]any{"error": "invalid_api_key"})
	}
	id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/instances/"), "/exec")
	if r.Method != http.MethodPost || r.URL.Path != "/v1/instances/"+id+"/exec" || !f.live[id] {
		f.t.Errorf("unexpected exec request %s %s", r.Method, r.URL.Path)
		return agent37JSON(404, map[string]any{"error": "not_found"})
	}
	if name == "" || len(command) >= 128<<10 || strings.Contains(string(raw), agent37TestKey) {
		f.t.Errorf("bad exec body: name %q, %d byte command", name, len(command))
	}
	if first, seen := f.names[name]; seen && first != command {
		f.t.Errorf("name %q sent with two different commands", name)
	}
	f.names[name] = command
	return f.answer(op, func() (int, any) {
		if done, seen := f.answers[name]; seen {
			return 200, done
		}
		stdout := ""
		switch op {
		case "write":
			content, err := base64.StdEncoding.DecodeString(args[2])
			if err != nil {
				f.t.Errorf("write: %v", err)
			}
			f.files[args[0]+"/"+args[1]] = append(f.files[args[0]+"/"+args[1]], content...)
		case "run":
			f.runs = append(f.runs, args)
			stdout = f.run(args[0])
		case "read":
			offset, _ := strconv.Atoi(args[1])
			count, _ := strconv.Atoi(args[2])
			content := f.files[args[0]]
			offset = min(offset, len(content))
			stdout = base64.StdEncoding.EncodeToString(content[offset:min(offset+count, len(content))])
		default:
			f.t.Errorf("unknown command: %q", command)
		}
		f.answers[name] = map[string]any{"exit_code": 0, "stdout": stdout, "stderr": "", "truncated": false}
		return 200, f.answers[name]
	})
}

func (f *fakeAgent37) run(workDir string) string {
	f.files[workDir+".out"] = []byte(f.stdout)
	f.files[workDir+".err"] = []byte(f.stderr)
	listing := f.listing
	if listing == nil {
		listing = []byte("d 4096 \x00")
		for _, e := range f.entries {
			listing = fmt.Appendf(listing, "%s %d %s\x00", e.kind, e.size, e.name)
			if _, set := f.files[e.name]; set {
				f.files[workDir+"/artifacts/"+e.name] = f.files[e.name]
			} else {
				f.files[workDir+"/artifacts/"+e.name] = []byte(strings.Repeat("x", e.size))
			}
		}
	}
	report := f.report
	if report == "" {
		report = fmt.Sprintf("%d %d %d %d", f.exitCode, f.elapsedMS, len(f.stdout), len(f.stderr))
	}
	return report + "\n" + base64.StdEncoding.EncodeToString(listing)
}

// agent37Unquote reads the words shq wrote.
func agent37Unquote(t *testing.T, line string) []string {
	var words []string
	var word strings.Builder
	quoted := false
	for i := 0; i < len(line); i++ {
		switch c := line[i]; {
		case c == '\'':
			quoted = !quoted
		case quoted:
			word.WriteByte(c)
		case c == '\\' && i+1 < len(line):
			i++
			word.WriteByte(line[i])
		case c == ' ':
			words = append(words, word.String())
			word.Reset()
		default:
			t.Errorf("unquoted %q in %q", c, line)
		}
	}
	return append(words, word.String())
}

func agent37Create(t *testing.T, p *Agent37Provider, language string) *SandboxInstance {
	t.Helper()
	inst, err := p.CreateInstance(t.Context(), language)
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	return inst
}

func wantErrorContaining(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want one with %q", err, want)
	}
	if strings.Contains(err.Error(), agent37TestKey) {
		t.Fatalf("error shows the API key: %v", err)
	}
}

func TestAgent37Provider_Lifecycle(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.stdout = "hello\n" + resultMarkerPrefix + base64.StdEncoding.EncodeToString([]byte(`{"present":true,"value":{"n":3},"type":"json"}`)) + "\n"
	f.stderr = "a warning"
	p := f.provider(nil)
	if p.ProviderType() != ProviderAgent37 || !slices.Equal(p.SupportedLanguages(), []string{"python", "javascript"}) {
		t.Errorf("type %q, languages %v", p.ProviderType(), p.SupportedLanguages())
	}
	if err := p.HealthCheck(t.Context()); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	inst := agent37Create(t, p, "python")
	want := map[string]any{
		"template": "agent37-base", "type": "default", "network": "deny-all", "metadata": map[string]any{"created-by": "ragflow"},
		"auto_sleep": true, "idle_timeout_seconds": 900.0, "auto_delete_seconds": 3600.0,
	}
	if got := fmt.Sprint(f.bodies[0]); got != fmt.Sprint(want) {
		t.Errorf("create body = %v, want %v", got, want)
	}

	res, err := p.ExecuteCode(t.Context(), inst, "def main(n):\n    return {'n': n}\n", "python", 20, map[string]any{"n": 3})
	if err != nil {
		t.Fatalf("ExecuteCode: %v", err)
	}
	if res.Stdout != "hello\n" || res.Stderr != "a warning" || res.ExitCode != 0 || res.ExecutionTime != 0.04 {
		t.Errorf("result = %+v", res)
	}
	if got := fmt.Sprint(res.Metadata["structured_result"]); got != "map[present:true type:json value:map[n:3]]" {
		t.Errorf("structured_result = %v", got)
	}
	workDir := res.Metadata["remote_work_dir"].(string)
	if got := f.runs[0]; !slices.Equal(got, []string{workDir, "main.py", "python3", "20", "5", "200000"}) {
		t.Errorf("run arguments = %q", got)
	}
	argsJSON, _ := argsToJSON(map[string]any{"n": 3})
	if got := string(f.files[workDir+"/main.py"]); got != BuildPythonWrapper("def main(n):\n    return {'n': n}\n", argsJSON) {
		t.Errorf("script = %q", got)
	}

	if err := p.DestroyInstance(t.Context(), inst); err != nil {
		t.Fatalf("DestroyInstance: %v", err)
	}
	if err := p.DestroyInstance(t.Context(), inst); err != nil {
		t.Fatalf("DestroyInstance on a deleted instance: %v", err)
	}
	if f.liveCount() != 0 {
		t.Error("the instance still exists")
	}
}

func TestAgent37Provider_JavaScriptAndSettings(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	p := f.provider(map[string]any{"template": "my-template", "instance_type": "vm", "allow_internet": true, "timeout": 10})
	inst := agent37Create(t, p, "javascript")
	if b := f.bodies[0]; b["template"] != "my-template" || b["type"] != "vm" || b["network"] != "allow-all" {
		t.Errorf("create body = %v", b)
	}
	// Two chunks and a bit: the script arrives whole and in order.
	code := "function main() { return 1 }\n//" + strings.Repeat("0123456789", 14000)
	res, err := p.ExecuteCode(t.Context(), inst, code, "javascript", 300, nil)
	if err != nil {
		t.Fatalf("ExecuteCode: %v", err)
	}
	workDir := res.Metadata["remote_work_dir"].(string)
	if got := f.runs[0]; !slices.Equal(got, []string{workDir, "main.js", "node", "10", "5", "200000"}) {
		t.Errorf("run arguments = %q, want node with the timeout clamped to 10", got)
	}
	if string(f.files[workDir+"/main.js"]) != BuildJavaScriptWrapper(code, "{}") || f.count("write") != 3 {
		t.Errorf("script did not arrive whole in 3 writes (%d writes)", f.count("write"))
	}
}

func TestAgent37Provider_LostCreateAnswerIsRecovered(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.faults["create"] = []agent37Fault{{after: true, answer: agent37Drop}, agent37Fail(503, agent37Code("no_capacity"))}
	inst := agent37Create(t, f.provider(nil), "python")
	if inst.InstanceID != "inst000001" || len(f.created) != 1 || f.count("create") != 3 {
		t.Errorf("instance %s after %d creates, %d instances made", inst.InstanceID, f.count("create"), len(f.created))
	}
}

func TestAgent37Provider_CancelledCreateLeavesNoInstance(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	ctx, cancel := context.WithCancel(t.Context())
	f.faults["create"] = []agent37Fault{{after: true, answer: func(w http.ResponseWriter, r *http.Request) {
		cancel()
		agent37Stall(w, r)
	}}}
	_, err := f.provider(nil).CreateInstance(ctx, "python")
	if err == nil {
		t.Fatal("CreateInstance succeeded after its context ended")
	}
	if len(f.created) != 1 || f.liveCount() != 0 {
		t.Errorf("%d instances made, %d left", len(f.created), f.liveCount())
	}
}

func TestAgent37Provider_FailedCreateOutcomes(t *testing.T) {
	t.Parallel()
	repeat := func(fault agent37Fault) []agent37Fault { return slices.Repeat([]agent37Fault{fault}, agent37Attempts) }
	page := func(status int) agent37Answer {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "<html>")
		}
	}
	lostThenLimited := repeat(agent37Fail(429, agent37Code("rate_limited")))
	lostThenLimited[0] = agent37Fault{after: true, answer: agent37Drop}
	for _, tc := range []struct {
		name           string
		faults         []agent37Fault
		creates, makes int
		want           string
	}{
		// The API said no each time, so there is nothing to look for.
		{"no capacity", repeat(agent37Fail(503, agent37Code("no_capacity"))), 5, 0, "HTTP 503 no_capacity"},
		{"rate limited", repeat(agent37Fail(429, agent37Code("rate_limited"))), 5, 0, "HTTP 429 rate_limited"},
		{"redirected", []agent37Fault{{answer: page(307)}}, 1, 0, "HTTP 307"},
		// The instance exists: one more create finds it, and it is deleted.
		{"lost, then rate limited", lostThenLimited, 6, 1, "HTTP 429 rate_limited"},
		{"proxy error", repeat(agent37Fault{after: true, answer: page(502)}), 6, 1, "HTTP 502"},
		{"unreadable answer", []agent37Fault{{after: true, answer: page(200)}}, 2, 1, "unexpected answer"},
		{"answer without an id", []agent37Fault{{after: true, answer: agent37JSON(201, map[string]any{})}}, 2, 1, "no instance id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeAgent37(t)
			f.faults["create"] = tc.faults
			_, err := f.provider(nil).CreateInstance(t.Context(), "python")
			wantErrorContaining(t, err, tc.want)
			if f.count("create") != tc.creates || len(f.created) != tc.makes || f.liveCount() != 0 {
				t.Errorf("%d creates made %d instances and left %d, want %d, %d and 0", f.count("create"), len(f.created), f.liveCount(), tc.creates, tc.makes)
			}
		})
	}
}

func TestAgent37Provider_UnsentCreateIsNotReplayed(t *testing.T) {
	t.Parallel()
	t.Run("context ended before", func(t *testing.T) {
		f := newFakeAgent37(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := f.provider(nil).CreateInstance(ctx, "python"); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v", err)
		}
		if f.trips.Load() != 0 {
			t.Errorf("%d requests, want none", f.trips.Load())
		}
	})
	dial := func(t *testing.T, delay, window time.Duration) int32 {
		var dials atomic.Int32
		p := newFakeAgent37(t).provider(nil)
		p.retryWindow = window
		p.client.Transport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			dials.Add(1)
			time.Sleep(delay)
			return nil, errors.New("no route")
		}}
		_, err := p.CreateInstance(t.Context(), "python")
		wantErrorContaining(t, err, "no route")
		return dials.Load()
	}
	t.Run("no connection", func(t *testing.T) {
		if got := dial(t, 0, time.Hour); got != agent37Attempts {
			t.Errorf("%d dials, want %d", got, agent37Attempts)
		}
	})
	t.Run("slow connection error", func(t *testing.T) {
		if got := dial(t, 60*time.Millisecond, 50*time.Millisecond); got != 1 {
			t.Errorf("%d dials after the time for retries, want 1", got)
		}
	})
}

// agent37Warnings collects what the code logs. Its test must not be
// parallel, because the logger is global.
func agent37Warnings(t *testing.T) *observer.ObservedLogs {
	core, logs := observer.New(zap.WarnLevel)
	previous := common.Logger
	common.Logger = zap.New(core)
	t.Cleanup(func() { common.Logger = previous })
	return logs
}

func TestAgent37Provider_FailedCleanupIsLogged(t *testing.T) {
	logs := agent37Warnings(t)
	check := func(t *testing.T, want ...string) {
		t.Helper()
		entries := logs.TakeAll()
		if len(entries) != 1 {
			t.Fatalf("%d warnings, want 1: %v", len(entries), entries)
		}
		got := fmt.Sprint(entries[0].Message, entries[0].ContextMap())
		for _, text := range want {
			if !strings.Contains(got, text) {
				t.Errorf("warning %q does not contain %q", got, text)
			}
		}
		if strings.Contains(got, agent37TestKey) || strings.Contains(got, "agent37-base") {
			t.Errorf("warning shows the configuration: %q", got)
		}
		if strings.Contains(got, "message for") {
			t.Errorf("warning shows the message of the API: %q", got)
		}
	}
	refused := []agent37Fault{agent37Fail(403, agent37Code("ip_not_allowed"))}

	f := newFakeAgent37(t)
	p := f.provider(nil)
	inst := agent37Create(t, p, "python")
	f.faults["delete"] = refused
	if err := p.DestroyInstance(t.Context(), inst); err == nil {
		t.Error("a refused delete is not an error")
	}
	check(t, "inst000001", "ip_not_allowed")

	f = newFakeAgent37(t)
	f.states = []string{"failed"}
	f.faults["delete"] = refused
	_, err := f.provider(nil).CreateInstance(t.Context(), "python")
	wantErrorContaining(t, err, "start instance")
	check(t, "inst000001", "ip_not_allowed")

	f = newFakeAgent37(t)
	f.faults["create"] = slices.Repeat([]agent37Fault{{answer: agent37Drop}}, 2*agent37Attempts)
	_, err = f.provider(nil).CreateInstance(t.Context(), "python")
	wantErrorContaining(t, err, "create instance")
	check(t, "may be left", "deleted automatically")
}

func TestAgent37Provider_RefusedCreateIsNotRepeated(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.faults["create"] = []agent37Fault{agent37Fail(402, agent37Code("insufficient_balance"))}
	_, err := f.provider(nil).CreateInstance(t.Context(), "python")
	wantErrorContaining(t, err, "HTTP 402 insufficient_balance: message for insufficient_balance")
	if f.count("create") != 1 {
		t.Errorf("%d creates, want 1", f.count("create"))
	}
}

func TestAgent37Provider_WaitsUntilRunning(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.states = []string{"provisioning", "starting"}
	agent37Create(t, f.provider(nil), "python")
	if !slices.Equal(f.calls, []string{"create", "get", "get"}) {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestAgent37Provider_StalledPollIsResent(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.states = []string{"provisioning"}
	f.faults["get"] = []agent37Fault{{answer: agent37Stall}}
	f.faults["health"] = []agent37Fault{{answer: agent37Stall}}
	p := f.provider(nil)
	p.commandTimeout = time.Second
	if err := p.HealthCheck(t.Context()); err != nil {
		t.Errorf("HealthCheck: %v", err)
	}
	agent37Create(t, p, "python")
	if f.count("get") < 2 || f.count("health") < 2 {
		t.Errorf("%d polls and %d health checks, want resends", f.count("get"), f.count("health"))
	}
}

func TestAgent37Provider_FailedStartIsDeleted(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.states = []string{"provisioning", "failed"}
	_, err := f.provider(nil).CreateInstance(t.Context(), "python")
	wantErrorContaining(t, err, `start instance inst000001: its status is "failed"`)
	if f.liveCount() != 0 {
		t.Error("the instance that did not start still exists")
	}
}

func TestAgent37Provider_ExecIsResentWithTheSameName(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.stdout = "once"
	p := f.provider(nil)
	inst := agent37Create(t, p, "python")
	f.faults["write"] = []agent37Fault{{after: true, answer: agent37Drop}}
	f.faults["run"] = []agent37Fault{
		agent37Fail(409, agent37Code("try_again")),
		agent37Fail(503, map[string]any{"error": "wake_failed"}),
		{after: true, answer: agent37Drop},
	}
	res, err := p.ExecuteCode(t.Context(), inst, "def main(): pass", "python", 30, nil)
	if err != nil || res.Stdout != "once" {
		t.Fatalf("ExecuteCode: %+v, %v", res, err)
	}
	if f.count("run") != 4 || len(f.runs) != 1 {
		t.Errorf("%d run requests started %d runs, want 4 and 1", f.count("run"), len(f.runs))
	}
	if got := string(f.files[res.Metadata["script_path"].(string)]); got != BuildPythonWrapper("def main(): pass", "{}") {
		t.Errorf("a resent write changed the script: %q", got)
	}
}

func TestAgent37Provider_StalledWriteIsResent(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.stdout = "ok"
	p := f.provider(nil)
	p.commandTimeout = time.Second
	inst := agent37Create(t, p, "python")
	f.faults["write"] = []agent37Fault{{answer: agent37Stall}}
	f.faults["read"] = []agent37Fault{{answer: agent37Stall}}
	res, err := p.ExecuteCode(t.Context(), inst, "x", "python", 3, nil)
	if err != nil || res.Stdout != "ok" {
		t.Fatalf("ExecuteCode: %+v, %v", res, err)
	}
	if len(f.names) != 3 || f.count("write") < 2 || f.count("read") < 2 {
		t.Errorf("%d writes, %d reads under %d names, want resends under 3 names", f.count("write"), f.count("read"), len(f.names))
	}
}

func TestAgent37Provider_LongRunIsResent(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.stdout = "once"
	p := f.provider(nil)
	p.retryWindow = time.Millisecond
	inst := agent37Create(t, p, "python")
	f.faults["run"] = []agent37Fault{{after: true, answer: func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond)
		agent37Drop(w, r)
	}}}
	res, err := p.ExecuteCode(t.Context(), inst, "x", "python", 3, nil)
	if err != nil || res.Stdout != "once" || len(f.runs) != 1 {
		t.Fatalf("a connection lost late in the run: %+v, %v, %d runs", res, err, len(f.runs))
	}
}

func TestAgent37Provider_TimeoutAndOwnExitCode(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		exitCode, elapsedMS int
		timedOut            bool
	}{{124, 3004, true}, {137, 8010, true}, {124, 2000, false}, {137, 100, false}, {3, 100, false}} {
		f := newFakeAgent37(t)
		f.exitCode, f.elapsedMS = tc.exitCode, tc.elapsedMS
		p := f.provider(nil)
		res, err := p.ExecuteCode(t.Context(), agent37Create(t, p, "python"), "x", "python", 3, nil)
		if tc.timedOut {
			wantErrorContaining(t, err, "timed out after 3 seconds")
		} else if err != nil || res.ExitCode != tc.exitCode {
			t.Errorf("exit %d after %d ms: %+v, %v", tc.exitCode, tc.elapsedMS, res, err)
		}
	}
}

func TestAgent37Provider_OutputLimits(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.stdout = strings.Repeat("0123456789", 70000) // more than one exec answer holds
	f.stderr = strings.Repeat("e", 1000)
	p := f.provider(map[string]any{"max_output_bytes": len(f.stdout) + len(f.stderr)})
	inst := agent37Create(t, p, "python")
	res, err := p.ExecuteCode(t.Context(), inst, "x", "python", 3, nil)
	if err != nil || res.Stdout != f.stdout || res.Stderr != f.stderr {
		t.Fatalf("output at the limit is not complete: %v", err)
	}
	reads := f.count("read")
	p.maxOutputBytes--
	_, err = p.ExecuteCode(t.Context(), inst, "x", "python", 3, nil)
	wantErrorContaining(t, err, "execution output exceeded 700999 bytes")
	if f.count("read") != reads {
		t.Error("output over the limit was downloaded")
	}
}

func TestAgent37Provider_UnreadableReportIsAnError(t *testing.T) {
	t.Parallel()
	for _, report := range []string{"0 5", "0 5 -1 0", "0 5 9223372036854775807 9223372036854775807", "junk"} {
		f := newFakeAgent37(t)
		f.report = report
		p := f.provider(nil)
		if _, err := p.ExecuteCode(t.Context(), agent37Create(t, p, "python"), "x", "python", 3, nil); err == nil {
			t.Errorf("report %q accepted", report)
		}
		if f.count("read") != 0 {
			t.Errorf("report %q led to a read", report)
		}
	}
}

func TestAgent37Provider_FailedCommandsAreErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		answer any
		want   string
	}{
		{map[string]any{"exit_code": 1, "stdout": "", "stderr": "the template has no timeout command\n"}, "exit 1: the template has no timeout command"},
		{map[string]any{"exit_code": 0, "stdout": "0 1 0 0\n", "truncated": true}, "incomplete command result"},
		{map[string]any{"stdout": ""}, "incomplete command result"},
		{map[string]any{"exit_code": 0, "stdout": strings.Repeat("x", agent37MaxAnswer)}, "unexpected answer: more than 8388608 bytes"},
	} {
		f := newFakeAgent37(t)
		p := f.provider(nil)
		inst := agent37Create(t, p, "python")
		f.faults["run"] = []agent37Fault{agent37Fail(200, tc.answer)}
		_, err := p.ExecuteCode(t.Context(), inst, "SECRET_SCRIPT", "python", 3, nil)
		wantErrorContaining(t, err, tc.want)
		if strings.Contains(err.Error(), "SECRET_SCRIPT") || f.count("run") != 1 {
			t.Errorf("%d runs, error %v", f.count("run"), err)
		}
	}
}

func TestAgent37Provider_Artifacts(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.files["b.csv"] = []byte("a,b\n1,2\n")
	f.entries = []agent37Entry{
		{"d", "sub", 4096}, {"f", "sub/it's.PNG", 700000}, {"f", "b.csv", 8}, {"f", "empty.json", 0},
	}
	p := f.provider(nil)
	inst := agent37Create(t, p, "python")
	res, err := p.ExecuteCode(t.Context(), inst, "x", "python", 3, nil)
	if err != nil {
		t.Fatalf("ExecuteCode: %v", err)
	}
	var got []string
	for _, a := range res.Metadata["artifacts"].([]map[string]any) {
		content, _ := base64.StdEncoding.DecodeString(a["content_b64"].(string))
		if int64(len(content)) != a["size"].(int64) {
			t.Errorf("%s: %d bytes, size %d", a["name"], len(content), a["size"])
		}
		got = append(got, fmt.Sprintf("%s %s %d", a["name"], strings.SplitN(a["mime_type"].(string), ";", 2)[0], a["size"]))
	}
	want := []string{"b.csv text/csv 8", "empty.json application/json 0", "sub/it's.PNG image/png 700000"}
	if len(got) != 3 || got[1] != want[1] || got[2] != want[2] || !strings.HasPrefix(got[0], "b.csv ") {
		t.Errorf("artifacts = %q, want %q", got, want)
	}
}

func TestAgent37Provider_ReadsInParallel(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	content := make([]byte, 20*agent37ReadChunk+1)
	for i := range content {
		content[i] = byte(i / 1000)
	}
	f.files["a.csv"] = content
	f.entries = []agent37Entry{{"f", "a.csv", len(content)}, {"f", "b.csv", 5}}
	f.stdout, f.stderr = "out", "err"
	// The first reads wait until agent37ParallelReads of them are open.
	var open, most atomic.Int32
	full := make(chan struct{})
	release := sync.OnceFunc(func() { close(full) })
	f.gate = func(op string, r *http.Request) {
		if op != "read" {
			return
		}
		now := open.Add(1)
		defer open.Add(-1)
		for seen := most.Load(); now > seen && !most.CompareAndSwap(seen, now); seen = most.Load() {
		}
		if now == agent37ParallelReads {
			release()
		}
		select {
		case <-full:
		case <-time.After(5 * time.Second):
			t.Error("the reads do not overlap")
		case <-r.Context().Done():
		}
	}
	p := f.provider(nil)
	res, err := p.ExecuteCode(t.Context(), agent37Create(t, p, "python"), "x", "python", 3, nil)
	if err != nil {
		t.Fatalf("ExecuteCode: %v", err)
	}
	if most.Load() != agent37ParallelReads {
		t.Errorf("%d reads at once, want %d", most.Load(), agent37ParallelReads)
	}
	artifacts := res.Metadata["artifacts"].([]map[string]any)
	if len(artifacts) != 2 || artifacts[0]["content_b64"] != base64.StdEncoding.EncodeToString(content) || artifacts[1]["name"] != "b.csv" {
		t.Error("the chunks are not in order")
	}
	if res.Stdout != "out" || res.Stderr != "err" {
		t.Errorf("stdout %q, stderr %q", res.Stdout, res.Stderr)
	}
}

func TestAgent37Provider_FailedReadStopsTheOthers(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.entries = []agent37Entry{{"f", "a.csv", 30 * agent37ReadChunk}}
	p := f.provider(nil)
	inst := agent37Create(t, p, "python")
	f.faults["read"] = slices.Repeat([]agent37Fault{{answer: agent37Stall}}, 100)
	f.faults["read"][3] = agent37Fail(404, map[string]any{"error": "not_found"})
	_, err := p.ExecuteCode(t.Context(), inst, "x", "python", 3, nil)
	wantErrorContaining(t, err, "read a.csv: HTTP 404 not_found")
	if f.count("read") > agent37ParallelReads+1 {
		t.Errorf("%d reads, want none after the error", f.count("read"))
	}
}

func TestAgent37Provider_StoppedReadsAllocateNothingMore(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	p := f.provider(nil)
	inst := agent37Create(t, p, "python")
	f.faults["read"] = slices.Repeat([]agent37Fault{agent37Fail(404, map[string]any{"error": "not_found"})}, 100)
	// A buffer for the second file would panic.
	files := []agent37File{{"a.csv", 2 * agent37ParallelReads * agent37ReadChunk}, {"b.csv", 1 << 60}}
	_, err := p.readFiles(t.Context(), inst.InstanceID, files)
	wantErrorContaining(t, err, "read a.csv: HTTP 404 not_found")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if contents, err := p.readFiles(ctx, inst.InstanceID, files); !errors.Is(err, context.Canceled) || contents != nil {
		t.Errorf("reads with a cancelled context: %d files, %v", len(contents), err)
	}
}

func TestAgent37Provider_ArtifactsAtTheLimits(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.entries = []agent37Entry{{"f", "a.csv", 2048}, {"f", strings.Repeat("d/", 20) + "b.csv", 1}}
	p := f.provider(map[string]any{"max_artifacts": 2, "max_artifact_bytes": 2048})
	res, err := p.ExecuteCode(t.Context(), agent37Create(t, p, "python"), "x", "python", 3, nil)
	if err != nil || len(res.Metadata["artifacts"].([]map[string]any)) != 2 {
		t.Errorf("artifacts at the limits: %+v, %v", res, err)
	}
}

func TestAgent37Provider_ArtifactRules(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		entries []agent37Entry
		listing string
		want    string
	}{
		{name: "symlink", entries: []agent37Entry{{"l", "a.csv", 1}}, want: "symlinks and special files are not allowed: a.csv"},
		{name: "type", entries: []agent37Entry{{"f", "a.exe", 1}}, want: "unsupported artifact type: a.exe"},
		{name: "size", entries: []agent37Entry{{"f", "a.csv", 2049}}, want: "artifact exceeds 2048 bytes: a.csv"},
		{name: "count", entries: []agent37Entry{{"f", "a.csv", 1}, {"f", "b.csv", 1}, {"f", "c.csv", 1}}, want: "more than 2 artifacts"},
		{name: "path", entries: []agent37Entry{{"f", "../../etc/a.csv", 1}}, want: "invalid artifact entry"},
		{name: "negative size", listing: "d 1 \x00f -1 a.csv\x00", want: "invalid artifact entry"},
		{name: "directory is a symlink", listing: "l 1 \x00", want: "symlinks and special files"},
		{name: "cut listing", listing: "d 1 \x00f 1 a.c", want: "too many entries"},
		{name: "long listing", listing: strings.Repeat("d 1 d\x00", agent37MaxListing/6+1), want: "too many entries"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeAgent37(t)
			f.entries = tc.entries
			if tc.listing != "" {
				f.listing = []byte(tc.listing)
			}
			p := f.provider(map[string]any{"max_artifacts": 2, "max_artifact_bytes": 2048})
			_, err := p.ExecuteCode(t.Context(), agent37Create(t, p, "python"), "x", "python", 3, nil)
			wantErrorContaining(t, err, tc.want)
			if f.count("read") != 0 {
				t.Error("a file was read before the listing was checked")
			}
		})
	}
}

func TestAgent37Provider_ShortReadIsAnError(t *testing.T) {
	t.Parallel()
	f := newFakeAgent37(t)
	f.files["a.csv"] = []byte("cut")
	f.entries = []agent37Entry{{"f", "a.csv", 10}}
	p := f.provider(nil)
	_, err := p.ExecuteCode(t.Context(), agent37Create(t, p, "python"), "x", "python", 3, nil)
	wantErrorContaining(t, err, "read a.csv: got 3 of 10 bytes at offset 0")
}

func TestAgent37Provider_DeleteRetries(t *testing.T) {
	t.Parallel()
	drop := agent37Fault{after: true, answer: agent37Drop}
	for name, faults := range map[string][]agent37Fault{
		"answer lost":  {drop},
		"server error": {agent37Fail(500, agent37Code("provisioning_failed")), agent37Fail(429, agent37Code("rate_limited"))},
		"busy":         {agent37Fail(409, agent37Code("try_again"))},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeAgent37(t)
			p := f.provider(nil)
			inst := agent37Create(t, p, "python")
			f.faults["delete"] = faults
			if err := p.DestroyInstance(t.Context(), inst); err != nil {
				t.Fatalf("DestroyInstance: %v", err)
			}
			if f.liveCount() != 0 || f.count("delete") != len(faults)+1 {
				t.Errorf("%d instances left after %d deletes", f.liveCount(), f.count("delete"))
			}
		})
	}
	t.Run("first stalls", func(t *testing.T) {
		f := newFakeAgent37(t)
		p := f.provider(nil)
		p.deleteTimeout = time.Second
		inst := agent37Create(t, p, "python")
		f.faults["delete"] = []agent37Fault{{answer: agent37Stall}}
		if err := p.DestroyInstance(t.Context(), inst); err != nil || f.liveCount() != 0 || f.count("delete") < 2 {
			t.Errorf("DestroyInstance: %v, %d instances left after %d deletes", err, f.liveCount(), f.count("delete"))
		}
	})
	t.Run("refused, then called again", func(t *testing.T) {
		f := newFakeAgent37(t)
		p := f.provider(nil)
		inst := agent37Create(t, p, "python")
		f.faults["delete"] = []agent37Fault{agent37Fail(403, agent37Code("ip_not_allowed"))}
		wantErrorContaining(t, p.DestroyInstance(t.Context(), inst), "delete instance inst000001: HTTP 403 ip_not_allowed")
		if f.count("delete") != 1 {
			t.Errorf("a refused delete was sent %d times", f.count("delete"))
		}
		if err := p.DestroyInstance(t.Context(), inst); err != nil || f.liveCount() != 0 {
			t.Errorf("second DestroyInstance: %v, %d instances left", err, f.liveCount())
		}
	})
}

func TestAgent37Provider_RedirectsAreRefused(t *testing.T) {
	t.Parallel()
	reached := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		writeJSON(w, 200, map[string]any{"id": "inst000009", "status": "running", "deleted": true})
	}))
	t.Cleanup(other.Close)
	redirect := agent37Fault{answer: func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", other.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
	}}
	f := newFakeAgent37(t)
	p := f.provider(nil)
	inst := agent37Create(t, p, "python")
	for _, op := range []string{"health", "create", "delete", "write"} {
		f.faults[op] = []agent37Fault{redirect}
	}
	wantErrorContaining(t, p.HealthCheck(t.Context()), "HTTP 307")
	_, err := p.ExecuteCode(t.Context(), inst, "x", "python", 3, nil)
	wantErrorContaining(t, err, "HTTP 307")
	wantErrorContaining(t, p.DestroyInstance(t.Context(), inst), "HTTP 307")
	_, err = p.CreateInstance(t.Context(), "python")
	wantErrorContaining(t, err, "HTTP 307")
	if reached {
		t.Error("a redirect was followed")
	}
}

func TestAgent37Provider_ErrorShapes(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		`{"error":{"code":"not_found","message":"Instance not found."}}`: "HTTP 404 not_found: Instance not found.",
		`{"error":"not_found"}`:    "HTTP 404 not_found: Not Found",
		`{"error":{"message":1}}`:  "HTTP 404 : Not Found",
		`<html>secret page</html>`: "HTTP 404 : Not Found",
		``:                         "HTTP 404 : Not Found",
	} {
		if got := agent37ErrorFrom(404, []byte(body)).Error(); got != want {
			t.Errorf("%s: %q, want %q", body, got, want)
		}
	}
}

func TestAgent37Provider_RejectsBadUse(t *testing.T) {
	t.Parallel()
	for name, cfg := range map[string]map[string]any{
		"no key":        {"api_key": " "},
		"instance type": {"instance_type": "large"},
		"timeout":       {"timeout": -1},
		"long timeout":  {"timeout": 601},
		"output":        {"max_output_bytes": -1},
		"artifact size": {"max_artifact_bytes": -1},
		"artifacts":     {"max_artifacts": -1},
	} {
		config := map[string]any{"api_key": agent37TestKey}
		for k, v := range cfg {
			config[k] = v
		}
		if err := newAgent37ProviderFromConfig(config).Initialize(t.Context()); err == nil {
			t.Errorf("%s: accepted", name)
		}
		if err := ValidateConfig("agent37", config); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
	p := newAgent37ProviderFromConfig(map[string]any{"api_key": agent37TestKey})
	inst := &SandboxInstance{InstanceID: "inst000001"}
	_, createErr := p.CreateInstance(t.Context(), "python")
	_, execErr := p.ExecuteCode(t.Context(), inst, "x", "python", 3, nil)
	for _, err := range []error{createErr, execErr, p.DestroyInstance(t.Context(), inst), p.HealthCheck(t.Context())} {
		wantErrorContaining(t, err, "not initialized")
	}
	p = newFakeAgent37(t).provider(nil)
	_, err := p.CreateInstance(t.Context(), "ruby")
	wantErrorContaining(t, err, `unsupported language "ruby"`)
	_, err = p.ExecuteCode(t.Context(), inst, "x", "ruby", 3, nil)
	wantErrorContaining(t, err, `unsupported language "ruby"`)
	_, err = p.ExecuteCode(t.Context(), inst, "x", "python", 601, nil)
	wantErrorContaining(t, err, "timeout 601")
	wantErrorContaining(t, p.DestroyInstance(t.Context(), &SandboxInstance{}), "instance id required")
}

func TestAgent37Provider_Environment(t *testing.T) {
	for k, v := range map[string]string{
		"AGENT37_API_KEY": "sk_live_env", "AGENT37_TEMPLATE": "env-template", "AGENT37_INSTANCE_TYPE": "vm",
		"AGENT37_TIMEOUT": "77", "AGENT37_ALLOW_INTERNET": "TRUE",
	} {
		t.Setenv(k, v)
	}
	p := newAgent37ProviderFromEnv()
	if p.apiKey != "sk_live_env" || p.template != "env-template" || p.instanceType != "vm" || p.timeoutSec != 77 || !p.allowInternet {
		t.Errorf("provider from environment = %+v", p)
	}
	// Saved settings do not pick up the environment.
	saved := newAgent37ProviderFromConfig(map[string]any{"api_key": "sk_live_saved"})
	if saved.template != agent37DefaultTemplate || saved.instanceType != "default" || saved.timeoutSec != 30 || saved.allowInternet {
		t.Errorf("provider from settings = %+v", saved)
	}
	if err := newAgent37ProviderFromConfig(nil).Initialize(t.Context()); err == nil {
		t.Error("Initialize took the API key from the environment")
	}
}

// TestAgent37Scripts runs the three real scripts with sh.
func TestAgent37Scripts(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the scripts need a Linux template")
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	for _, tool := range []string{"timeout", "stat", "find", "head", "dd", "base64"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	t.Parallel()
	// run answers stdout, stderr and the exit code of one script.
	run := func(t *testing.T, path, script string, args ...string) (string, string, int) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(sh, "-c", agent37Command(script, args...))
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		cmd.Env = append(os.Environ(), "PATH="+path)
		if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
			t.Fatalf("sh: %v", err)
		}
		return stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()
	}
	path := os.Getenv("PATH")
	// start writes code in two chunks and runs it with sh for one second.
	start := func(t *testing.T, code string) (dir, stdout, stderr string, exitCode int) {
		t.Helper()
		dir = filepath.Join(t.TempDir(), "it's a run")
		for _, chunk := range []string{code[:len(code)/2], code[len(code)/2:]} {
			if _, stderr, code := run(t, path, agent37WriteScript, dir, "main.sh", base64.StdEncoding.EncodeToString([]byte(chunk))); code != 0 {
				t.Fatalf("write: exit %d, %s", code, stderr)
			}
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "main.sh")); string(got) != code {
			t.Fatalf("script = %q, want %q", got, code)
		}
		stdout, stderr, exitCode = run(t, path, agent37RunScript, dir, "main.sh", "sh", "1", "1", "200000")
		return dir, stdout, stderr, exitCode
	}
	// report splits the answer of a run that worked.
	report := func(t *testing.T, stdout, stderr string, exitCode int) (code, ms, out, errs int, entries []string) {
		t.Helper()
		line, listing, _ := strings.Cut(stdout, "\n")
		raw, err := base64.StdEncoding.DecodeString(listing)
		if _, scanErr := fmt.Sscanf(line, "%d %d %d %d", &code, &ms, &out, &errs); exitCode != 0 || scanErr != nil || err != nil {
			t.Fatalf("exit %d, stdout %q, stderr %q", exitCode, stdout, stderr)
		}
		entries = strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
		slices.Sort(entries)
		return code, ms, out, errs, entries
	}

	t.Run("run once", func(t *testing.T) {
		dir, stdout, stderr, exitCode := start(t, "echo output; echo e >&2\necho x >>runs\nmkdir artifacts/sub\nprintf abc >'artifacts/sub/a b.csv'\nln -s /etc/passwd artifacts/users.csv\nexit 7\n")
		code, ms, out, errs, entries := report(t, stdout, stderr, exitCode)
		if code != 7 || ms < 0 || out != 7 || errs != 2 {
			t.Errorf("report: exit %d, %d ms, %d and %d bytes, want exit 7, 7 and 2 bytes", code, ms, out, errs)
		}
		if len(entries) != 4 || !strings.HasPrefix(entries[0], "d ") || !strings.HasPrefix(entries[1], "d ") || entries[2] != "f 3 sub/a b.csv" || entries[3] != "l 11 users.csv" {
			t.Errorf("listing = %q", entries)
		}
		if _, _, code := run(t, path, agent37RunScript, dir, "main.sh", "sh", "1", "1", "200000"); code == 0 {
			t.Error("the second run was not refused")
		}
		for name, want := range map[string]string{dir + ".out": "output\n", dir + ".err": "e\n", dir + "/runs": "x\n"} {
			if got, _ := os.ReadFile(name); string(got) != want {
				t.Errorf("%s = %q, want %q", filepath.Base(name), got, want)
			}
		}
	})
	t.Run("timeout", func(t *testing.T) {
		_, stdout, stderr, exitCode := start(t, "sleep 60\n")
		if code, ms, _, _, _ := report(t, stdout, stderr, exitCode); code != 124 || ms < 1000 || ms > 30000 {
			t.Errorf("exit %d after %d ms, want 124 after 1 s", code, ms)
		}
	})
	t.Run("timeout with SIGTERM ignored", func(t *testing.T) {
		_, stdout, stderr, exitCode := start(t, "trap '' TERM\nwhile :; do sleep 0.1; done\n")
		if code, ms, _, _, _ := report(t, stdout, stderr, exitCode); code != 137 || ms < 2000 || ms > 30000 {
			t.Errorf("exit %d after %d ms, want 137 after 2 s", code, ms)
		}
	})
	t.Run("child keeps stdout open", func(t *testing.T) {
		begin := time.Now()
		_, stdout, stderr, exitCode := start(t, "sleep 40 &\necho done\n")
		if code, _, out, _, _ := report(t, stdout, stderr, exitCode); code != 0 || out != 5 || time.Since(begin) > 30*time.Second {
			t.Errorf("exit %d, %d bytes after %s", code, out, time.Since(begin))
		}
	})
	t.Run("read", func(t *testing.T) {
		dir := t.TempDir()
		file, link := filepath.Join(dir, "file"), filepath.Join(dir, "link")
		content := []byte(strings.Repeat("0123456789", 20000))
		if err := os.WriteFile(file, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(file, link); err != nil {
			t.Fatal(err)
		}
		stdout, _, _ := run(t, path, agent37ReadScript, file, "70003", "100000")
		if got, err := base64.StdEncoding.DecodeString(stdout); err != nil || !bytes.Equal(got, content[70003:170003]) {
			t.Errorf("got %d bytes, %v", len(got), err)
		}
		if stdout, _, _ := run(t, path, agent37ReadScript, link, "0", "10"); stdout != "" {
			t.Errorf("a symlink was read: %q", stdout)
		}
	})
	t.Run("unsuitable template", func(t *testing.T) {
		dir := t.TempDir()
		if _, stderr, code := run(t, "/nonexistent", agent37RunScript, dir, "main.sh", sh, "1", "1", "200000"); code == 0 || !strings.Contains(stderr, "the template has no timeout command") {
			t.Errorf("without timeout: exit %d, %q", code, stderr)
		}
		if err := os.Symlink("/bin/false", filepath.Join(dir, "find")); err != nil {
			t.Fatal(err)
		}
		if _, stderr, code := run(t, dir+":"+path, agent37RunScript, dir, "main.sh", "sh", "1", "1", "200000"); code == 0 || !strings.Contains(stderr, "the template needs GNU coreutils and findutils") {
			t.Errorf("without GNU find: exit %d, %q", code, stderr)
		}
		if _, err := os.Stat(dir + ".started"); err == nil {
			t.Error("the run started")
		}
	})
	t.Run("unreadable artifacts", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root can read every directory")
		}
		dir, stdout, stderr, exitCode := start(t, "mkdir artifacts/sub\necho 1 >artifacts/sub/a.csv\nchmod 0 artifacts/sub\n")
		_ = os.Chmod(filepath.Join(dir, "artifacts/sub"), 0o700)
		if exitCode == 0 || !strings.Contains(stderr, "cannot list the artifacts directory") {
			t.Errorf("exit %d, stdout %q, stderr %q", exitCode, stdout, stderr)
		}
	})
}
