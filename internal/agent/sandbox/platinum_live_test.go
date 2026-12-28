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

// Live test against the Platinum API. It creates real sandboxes and
// deletes them, and skips without PLATINUM_API_KEY:
//
//	PLATINUM_API_KEY=... bash build.sh --test-integration -run TestPlatinumLive -v ./internal/agent/sandbox/
//
// PLATINUM_API_URL selects another API endpoint.
package sandbox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	agenttool "ragflow/internal/agent/tool"
)

// platinumRecorder remembers every sandbox the CodeExec path creates, so
// the test can check through the API that each one was deleted.
type platinumRecorder struct {
	SandboxProvider
	mu  sync.Mutex
	ids []string
}

func (r *platinumRecorder) CreateInstance(ctx context.Context, template string) (*SandboxInstance, error) {
	inst, err := r.SandboxProvider.CreateInstance(ctx, template)
	if inst != nil {
		r.mu.Lock()
		r.ids = append(r.ids, inst.InstanceID)
		r.mu.Unlock()
	}
	return inst, err
}

func TestPlatinumLive(t *testing.T) {
	if os.Getenv("PLATINUM_API_KEY") == "" {
		t.Skip("PLATINUM_API_KEY is not set")
	}
	ctx := context.Background()
	p := newPlatinumProviderFromConfig(map[string]any{"timeout": "60", "max_lifetime": "900"})
	if err := p.Initialize(ctx); err != nil {
		t.Fatalf("Initialize: %v", err)
	}
	step := func(name string, start time.Time) { t.Logf("PASS %s (%.2fs)", name, time.Since(start).Seconds()) }
	// deleted checks through the API that the sandbox no longer exists.
	deleted := func(t *testing.T, sandboxID string) {
		t.Helper()
		var gone *platinumAPIError
		err := p.call(ctx, http.MethodGet, p.sandboxPath(sandboxID), nil, nil)
		if !errors.As(err, &gone) || gone.Status != http.StatusNotFound {
			t.Errorf("sandbox still answers after DestroyInstance: %v", err)
		}
	}

	start := time.Now()
	if err := p.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck: %v", err)
	}
	step("HealthCheck", start)

	cases := []struct {
		language, code, want, failCode, failStderr string
		failExit                                   int
		artifact, artifactContent                  string
	}{
		{
			language:        "python",
			code:            "import os\ndef main(name):\n    os.makedirs('artifacts', exist_ok=True)\n    open('artifacts/out.csv', 'w').write('a,b\\n1,2\\n')\n    print('hello from python')\n    return {'greeting': 'hi ' + name}\n",
			want:            "hello from python",
			failCode:        "import sys\ndef main():\n    print('boom', file=sys.stderr)\n    sys.exit(3)\n",
			failExit:        3,
			failStderr:      "boom",
			artifact:        "out.csv",
			artifactContent: "a,b\n1,2\n",
		},
		{
			language:        "javascript",
			code:            "const fs = require('fs');\nfunction main(args) {\n  fs.writeFileSync('artifacts/out.json', JSON.stringify({ n: 1 }));\n  console.log('hello from node');\n  return { greeting: 'hi ' + args.name };\n}\n",
			want:            "hello from node",
			failCode:        "function main() {\n  console.error('boom');\n  process.exit(2);\n}\n",
			failExit:        2,
			failStderr:      "boom",
			artifact:        "out.json",
			artifactContent: `{"n":1}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.language, func(t *testing.T) {
			start := time.Now()
			inst, err := p.CreateInstance(ctx, tc.language)
			if err != nil {
				t.Fatalf("CreateInstance: %v", err)
			}
			step("CreateInstance "+tc.language, start)
			defer func() {
				start := time.Now()
				if err := p.DestroyInstance(ctx, inst); err != nil {
					t.Errorf("DestroyInstance: %v", err)
				}
				deleted(t, inst.InstanceID)
				step("DestroyInstance "+tc.language+"; the sandbox then answers 404", start)
			}()

			start = time.Now()
			res, err := p.ExecuteCode(ctx, inst, tc.code, tc.language, 30, map[string]any{"name": "ragflow"})
			if err != nil {
				t.Fatalf("ExecuteCode: %v", err)
			}
			if res.ExitCode != 0 || !strings.Contains(res.Stdout, tc.want) {
				t.Fatalf("ExecuteCode: exit %d stdout %q stderr %q", res.ExitCode, res.Stdout, res.Stderr)
			}
			structured, _ := json.Marshal(res.Metadata["structured_result"])
			if !strings.Contains(string(structured), "hi ragflow") {
				t.Fatalf("structured result: %#v", res.Metadata["structured_result"])
			}
			artifacts, _ := res.Metadata["artifacts"].([]map[string]any)
			if len(artifacts) != 1 || artifacts[0]["name"] != tc.artifact {
				t.Fatalf("artifacts: %#v", res.Metadata["artifacts"])
			}
			content, _ := base64.StdEncoding.DecodeString(artifacts[0]["content_b64"].(string))
			if string(content) != tc.artifactContent {
				t.Fatalf("artifact content %q", content)
			}
			step("ExecuteCode "+tc.language+", structured result and "+tc.artifact+" artifact byte-exact", start)

			start = time.Now()
			res, err = p.ExecuteCode(ctx, inst, tc.failCode, tc.language, 30, nil)
			if err != nil {
				t.Fatalf("ExecuteCode (nonzero exit): %v", err)
			}
			if res.ExitCode != tc.failExit || !strings.Contains(res.Stderr, tc.failStderr) {
				t.Fatalf("nonzero exit: exit %d stderr %q", res.ExitCode, res.Stderr)
			}
			step("ExecuteCode "+tc.language+" nonzero exit is reported, not an error", start)

			if tc.language != "python" {
				return
			}
			start = time.Now()
			res, err = p.ExecuteCode(ctx, inst, "import time\ndef main():\n    for i in range(3):\n        print('line', i, flush=True)\n        time.sleep(1)\n    print('y' * 600000)\n    return 'done'\n", "python", 30, nil)
			if err != nil {
				t.Fatalf("ExecuteCode (long output): %v", err)
			}
			if !strings.Contains(res.Stdout, "line 0\nline 1\nline 2\n") || strings.Count(res.Stdout, "y") != 600000 {
				t.Fatalf("long output: %d bytes", len(res.Stdout))
			}
			step("ExecuteCode output written over 3 s, then 600 KB at once, all collected", start)

			start = time.Now()
			_, err = p.ExecuteCode(ctx, inst, "import time\ndef main():\n    print('sleeping', flush=True)\n    time.sleep(300)\n", "python", 3, nil)
			if err == nil || !strings.Contains(err.Error(), "timed out after 3 seconds") {
				t.Fatalf("timeout: %v", err)
			}
			var procs struct {
				Procs []struct {
					Running  bool `json:"running"`
					TimedOut bool `json:"timed_out"`
					Signal   int  `json:"signal"`
				} `json:"procs"`
			}
			if err := p.call(ctx, http.MethodGet, p.sandboxPath(inst.InstanceID)+"/processes", nil, &procs); err != nil {
				t.Fatalf("list processes: %v", err)
			}
			killed := 0
			for _, proc := range procs.Procs {
				if proc.Running {
					t.Fatalf("a process is still running: %+v", procs.Procs)
				}
				if proc.TimedOut && proc.Signal == 9 {
					killed++
				}
			}
			if killed != 1 {
				t.Fatalf("processes: %+v", procs.Procs)
			}
			step("ExecuteCode timeout 3 s returns a timeout error; the API shows the process killed (SIGKILL, timed_out)", start)
		})
	}

	t.Run("test-connection", func(t *testing.T) {
		// The Admin > Sandbox "Test connection" path, as TestConnection
		// runs it, with a recorder to check the probe sandbox is deleted.
		cfg := map[string]any{"api_key": os.Getenv("PLATINUM_API_KEY"), "base_url": os.Getenv("PLATINUM_API_URL")}
		if err := ValidateConfig("platinum", cfg); err != nil {
			t.Fatalf("ValidateConfig: %v", err)
		}
		built, err := buildProviderFromConfig(ProviderPlatinum, cfg)
		if err != nil {
			t.Fatalf("buildProviderFromConfig: %v", err)
		}
		recorder := &platinumRecorder{SandboxProvider: built}
		start := time.Now()
		res, err := testConnectionWithProvider(ctx, recorder)
		if err != nil || res["success"] != true {
			t.Fatalf("Test connection: %v %v", err, res["message"])
		}
		step("Test connection: "+strings.SplitN(res["message"].(string), " | ", 2)[0], start)
		if len(recorder.ids) != 1 {
			t.Fatalf("Test connection created %d sandboxes, want 1", len(recorder.ids))
		}
		deleted(t, recorder.ids[0])
	})

	t.Run("codeexec", func(t *testing.T) {
		recorder := &platinumRecorder{SandboxProvider: p}
		manager := &ProviderManager{}
		manager.SetProvider(recorder)
		client := &ManagerClient{manager: manager}
		agenttool.SetSandboxClient(client)
		t.Cleanup(func() { agenttool.SetSandboxClient(nil) })

		start := time.Now()
		out, err := agenttool.NewCodeExecTool().InvokableRun(ctx, `{"lang":"python","script":"def main(a, b):\n    print('adding')\n    return a + b\n","arguments":{"a":2,"b":3}}`)
		if err != nil {
			t.Fatalf("CodeExec: %v", err)
		}
		var envelope map[string]any
		if err := json.Unmarshal([]byte(out), &envelope); err != nil || envelope["content"] != "5" || envelope["stdout"] != "adding\n" {
			t.Fatalf("CodeExec envelope: %s", out)
		}
		step("CodeExec tool python -> ManagerClient -> provider; content 5", start)

		start = time.Now()
		out, err = agenttool.NewCodeExecTool().InvokableRun(ctx, `{"lang":"javascript","script":"function main(args) {\n  return args.items.map((x) => x * 2);\n}\n","arguments":{"items":[1,2,3]}}`)
		if err != nil {
			t.Fatalf("CodeExec: %v", err)
		}
		if err := json.Unmarshal([]byte(out), &envelope); err != nil || !strings.Contains(out, `"raw_result":[2,4,6]`) {
			t.Fatalf("CodeExec envelope: %s", out)
		}
		step("CodeExec tool javascript; raw_result [2,4,6]", start)

		start = time.Now()
		if len(recorder.ids) != 2 {
			t.Fatalf("CodeExec created %d sandboxes, want 2", len(recorder.ids))
		}
		for _, id := range recorder.ids {
			deleted(t, id)
		}
		step("CodeExec deleted both sandboxes; they answer 404", start)
	})
}
