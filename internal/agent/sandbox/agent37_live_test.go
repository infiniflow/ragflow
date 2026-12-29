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

//go:build integration

// This test creates real Agent37 instances and deletes them:
//
//	AGENT37_API_KEY=... bash build.sh --test-integration-go -run TestAgent37Live -v ./internal/agent/sandbox/
//
// AGENT37_TEST_LOG names a file that receives one line for each instance
// it creates and deletes.

package sandbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	agenttool "ragflow/internal/agent/tool"
)

// agent37Recorder notes every instance that a request creates or deletes,
// including those inside TestConnection and ManagerClient.
type agent37Recorder struct {
	next http.RoundTripper
	mu   sync.Mutex
	gone map[string]bool // instance id -> deleted
}

func (r *agent37Recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.next.RoundTrip(req)
	if err != nil || req.URL.Host != "api.agent37.com" || resp.StatusCode/100 != 2 || (req.Method != http.MethodPost && req.Method != http.MethodDelete) {
		return resp, err
	}
	raw, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	var inst struct{ ID string }
	if json.Unmarshal(raw, &inst) == nil && inst.ID != "" {
		r.note(inst.ID, req.Method == http.MethodDelete)
	}
	return resp, nil
}

func (r *agent37Recorder) note(id string, deleted bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.gone[id] = deleted
	file, err := os.OpenFile(os.Getenv("AGENT37_TEST_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	event := map[bool]string{false: "created", true: "deleted"}[deleted]
	fmt.Fprintln(file, time.Now().UTC().Format(time.RFC3339), event, id, "ragflow TestAgent37Live")
}

func TestAgent37Live(t *testing.T) {
	apiKey := os.Getenv("AGENT37_API_KEY")
	if apiKey == "" {
		t.Skip("AGENT37_API_KEY is not set")
	}
	provider := func(t *testing.T, key string, value any) *Agent37Provider {
		p := newAgent37ProviderFromConfig(map[string]any{"api_key": apiKey, "timeout": 200, key: value})
		if err := p.Initialize(t.Context()); err != nil {
			t.Fatalf("Initialize: %v", err)
		}
		return p
	}
	p := provider(t, "allow_internet", false)

	// The check is in place before the first create. Every instance must be
	// gone at the end. One that is not fails the test, and is deleted here.
	recorder := &agent37Recorder{next: http.DefaultTransport, gone: map[string]bool{}}
	http.DefaultTransport = recorder
	t.Cleanup(func() {
		defer func() { http.DefaultTransport = recorder.next }()
		for id := range recorder.gone {
			var apiErr *agent37APIError
			err := p.control(context.Background(), agent37CommandTimeout, http.MethodGet, agent37InstancePath(id), "", nil, nil)
			if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
				continue
			}
			t.Errorf("instance %s was left behind (%v)", id, err)
			if err := p.deleteInstance(context.Background(), id); err != nil {
				t.Errorf("instance %s: %v", id, err)
			}
		}
		t.Logf("%d instances created and checked", len(recorder.gone))
	})

	timed := func(t *testing.T, step string, start time.Time) {
		t.Helper()
		t.Logf("%s: %.2f s", step, time.Since(start).Seconds())
	}
	create := func(t *testing.T, p *Agent37Provider) *SandboxInstance {
		t.Helper()
		start := time.Now()
		inst, err := p.CreateInstance(t.Context(), "python")
		if err != nil {
			t.Fatalf("CreateInstance: %v", err)
		}
		t.Cleanup(func() {
			start := time.Now()
			if err := p.DestroyInstance(context.Background(), inst); err != nil {
				t.Errorf("DestroyInstance: %v", err)
			}
			timed(t, "delete "+inst.InstanceID, start)
		})
		timed(t, "create "+inst.InstanceID, start)
		return inst
	}
	// run executes code that must work, and returns main's value as text.
	run := func(t *testing.T, p *Agent37Provider, inst *SandboxInstance, language, code string, args map[string]any) (string, *ExecutionResult) {
		t.Helper()
		start := time.Now()
		res, err := p.ExecuteCode(t.Context(), inst, code, language, 180, args)
		if err != nil {
			t.Fatalf("ExecuteCode: %v", err)
		}
		timed(t, fmt.Sprintf("execute, with %.2f s in the sandbox", res.ExecutionTime), start)
		structured, _ := res.Metadata["structured_result"].(map[string]any)
		if res.ExitCode != 0 || structured["present"] != true {
			t.Fatalf("exit %d, no result, stderr: %s", res.ExitCode, res.Stderr)
		}
		return fmt.Sprint(structured["value"]), res
	}

	start := time.Now()
	if err := p.HealthCheck(t.Context()); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	timed(t, "health check", start)

	// Any HTTP answer counts as reached, whatever its status.
	const reach = `import socket, urllib.error, urllib.request
def main():
    seen = []
    for connect in (
        lambda: urllib.request.urlopen("https://example.com", timeout=10),
        lambda: socket.create_connection(("1.1.1.1", 443), timeout=10),
    ):
        try:
            connect()
            seen.append("reached")
        except urllib.error.HTTPError:
            seen.append("reached")
        except OSError:
            seen.append("blocked")
    return " ".join(seen)
`
	t.Run("cases", func(t *testing.T) {
		// Runs in one instance do not share a directory, so these cases can
		// overlap.
		shared := create(t, p)
		for name, check := range map[string]func(t *testing.T){
			"python": func(t *testing.T) {
				got, res := run(t, p, shared, "python", "def main(name):\n    print('hello')\n    return {'greeting': 'hi ' + name}\n", map[string]any{"name": "it's \"ok\" é"})
				if got != `map[greeting:hi it's "ok" é]` || res.Stdout != "hello\n" {
					t.Errorf("value %q, stdout %q", got, res.Stdout)
				}
			},
			"javascript": func(t *testing.T) {
				got, res := run(t, p, shared, "javascript", "function main(args) {\n  console.log('hello');\n  return {greeting: 'hi ' + args.name};\n}\nmodule.exports = { main };\n", map[string]any{"name": "node"})
				if got != "map[greeting:hi node]" || res.Stdout != "hello\n" {
					t.Errorf("value %q, stdout %q", got, res.Stdout)
				}
			},
			"artifacts": func(t *testing.T) {
				digest, res := run(t, p, shared, "python", `import hashlib, os
def main():
    data = os.urandom(10 << 20)
    os.makedirs("artifacts/sub dir", exist_ok=True)
    open("artifacts/sub dir/it's.PNG", "wb").write(data)
    open("artifacts/empty.csv", "w").close()
    return hashlib.sha256(data).hexdigest()
`, nil)
				artifacts, _ := res.Metadata["artifacts"].([]map[string]any)
				if len(artifacts) != 2 || artifacts[0]["name"] != "empty.csv" || artifacts[1]["name"] != "sub dir/it's.PNG" {
					t.Fatalf("%d artifacts, want empty.csv and sub dir/it's.PNG", len(artifacts))
				}
				content, err := base64.StdEncoding.DecodeString(artifacts[1]["content_b64"].(string))
				if got := fmt.Sprintf("%x", sha256.Sum256(content)); err != nil || len(content) != 10<<20 || got != digest {
					t.Errorf("%d bytes with digest %s, want 10 MiB with %s (%v)", len(content), got, digest, err)
				}
			},
			"large output and script": func(t *testing.T) {
				got, res := run(t, p, shared, "python", "import sys\nPAD = '"+strings.Repeat("p", 200000)+"'\ndef main():\n    print('0123456789' * 70000)\n    sys.stderr.write('e' * 1000)\n    return len(PAD)\n", nil)
				if got != "200000" || res.Stdout != strings.Repeat("0123456789", 70000)+"\n" || res.Stderr != strings.Repeat("e", 1000) {
					t.Errorf("script with %s bytes of padding, %d bytes stdout, %d bytes stderr, want 200000, 700001 and 1000", got, len(res.Stdout), len(res.Stderr))
				}
			},
			"timeout": func(t *testing.T) {
				start := time.Now()
				_, err := p.ExecuteCode(t.Context(), shared, "import time\ndef main():\n    time.sleep(60)\n", "python", 3, nil)
				if err == nil || !strings.Contains(err.Error(), "timed out after 3 seconds") || time.Since(start) > 30*time.Second {
					t.Errorf("error after %s = %v", time.Since(start), err)
				}
				timed(t, "timeout of 3 s", start)
			},
			"silent for 130 seconds": func(t *testing.T) {
				if got, res := run(t, p, shared, "python", "import time\ndef main():\n    time.sleep(130)\n    return 'awake'\n", nil); got != "awake" || res.ExecutionTime < 130 {
					t.Errorf("value %q after %.1f s", got, res.ExecutionTime)
				}
			},
			"network blocked by default": func(t *testing.T) {
				if got, _ := run(t, p, shared, "python", reach, nil); got != "blocked blocked" {
					t.Errorf("network: %s", got)
				}
			},
			"network allowed": func(t *testing.T) {
				open := provider(t, "allow_internet", true)
				if got, _ := run(t, open, create(t, open), "python", reach, nil); got != "reached reached" {
					t.Errorf("network: %s", got)
				}
			},
			"instance type vm": func(t *testing.T) {
				vm := provider(t, "instance_type", "vm")
				if got, _ := run(t, vm, create(t, vm), "python", "def main():\n    return 'vm'\n", nil); got != "vm" {
					t.Errorf("value %q", got)
				}
			},
			"test connection": func(t *testing.T) {
				start := time.Now()
				res, err := TestConnection(t.Context(), "agent37", map[string]any{"api_key": apiKey})
				if err != nil || res["success"] != true {
					t.Errorf("TestConnection: %v, %v", res, err)
				}
				timed(t, "create, run, delete", start)
			},
			"code tool": func(t *testing.T) {
				manager := &ProviderManager{}
				manager.SetProvider(p)
				agenttool.SetSandboxClient(&ManagerClient{manager: manager})
				defer agenttool.SetSandboxClient(nil)
				start := time.Now()
				out, err := agenttool.NewCodeExecTool().InvokableRun(t.Context(), `{"lang":"python","script":"def main():\n    return {'sum': 40 + 2}\n"}`)
				if err != nil || !strings.Contains(out, `"raw_result":{"sum":42}`) {
					t.Errorf("CodeExecTool: %s, %v", out, err)
				}
				timed(t, "create, run, delete", start)
			},
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				check(t)
			})
		}
	})
}
