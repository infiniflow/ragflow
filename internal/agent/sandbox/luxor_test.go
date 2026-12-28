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
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	luxorsdk "go.luxor.ai/sandbox"
)

func TestLuxorProvider_ProviderTypeAndLanguages(t *testing.T) {
	t.Parallel()
	p := newLuxorProviderFromEnv()
	if p.ProviderType() != ProviderLuxor {
		t.Errorf("ProviderType = %q, want %q", p.ProviderType(), ProviderLuxor)
	}
	langs := p.SupportedLanguages()
	want := map[string]bool{"python": true, "javascript": true}
	got := map[string]bool{}
	for _, l := range langs {
		if !want[l] {
			t.Errorf("unexpected language: %q", l)
		}
		got[l] = true
	}
	for l := range want {
		if !got[l] {
			t.Errorf("missing required language: %q", l)
		}
	}
}

// TestLuxorProvider_Defaults exercises the env-var defaults. We clear
// LUXOR_* so the test is independent of the host environment. Cannot
// use t.Parallel with t.Setenv.
func TestLuxorProvider_Defaults(t *testing.T) {
	for _, k := range []string{"LUXOR_IMAGE", "LUXOR_TIMEOUT", "LUXOR_ALLOW_OUTBOUND"} {
		t.Setenv(k, "")
	}
	p := newLuxorProviderFromEnv()
	if p.image != "" {
		t.Errorf("image = %q, want empty (SDK default image)", p.image)
	}
	if p.timeout != luxorDefaultTimeout || p.maxLifetime != luxorDefaultMaxLifetime {
		t.Errorf("timeouts = execution:%v lifetime:%v, want execution:%v lifetime:%v", p.timeout, p.maxLifetime, luxorDefaultTimeout, luxorDefaultMaxLifetime)
	}
	if p.allowOutbound {
		t.Errorf("allowOutbound = true, want false by default (network is opt-in)")
	}
}

func TestLuxorProvider_EnvOverride(t *testing.T) {
	t.Setenv("LUXOR_IMAGE", "custom-image")
	t.Setenv("LUXOR_TIMEOUT", "120")
	t.Setenv("LUXOR_ALLOW_OUTBOUND", "true")
	p := newLuxorProviderFromEnv()
	if p.image != "custom-image" {
		t.Errorf("image = %q, want %q", p.image, "custom-image")
	}
	if p.timeout != 120*time.Second {
		t.Errorf("timeout = %v, want 120s", p.timeout)
	}
	if !p.allowOutbound {
		t.Errorf("allowOutbound = false, want true when LUXOR_ALLOW_OUTBOUND=true")
	}
}

func TestLuxorProvider_ConfigUsesCanonicalKeysAndLimits(t *testing.T) {
	p := newLuxorProviderFromConfig(map[string]any{
		"api_key":            "tk_test",
		"base_url":           "https://example.test",
		"timeout":            "45",
		"max_lifetime":       "600",
		"cpu_cores":          4,
		"memory_mb":          4096,
		"disk_size_gb":       10,
		"max_output_bytes":   2048,
		"max_artifacts":      3,
		"max_artifact_bytes": 4096,
	})
	if p.apiKey != "tk_test" || p.baseURL != "https://example.test" {
		t.Fatalf("canonical config was not loaded: api_key=%q base_url=%q", p.apiKey, p.baseURL)
	}
	if p.timeout != 45*time.Second || p.maxLifetime != 10*time.Minute {
		t.Fatalf("timeouts = execution:%v lifetime:%v", p.timeout, p.maxLifetime)
	}
	if p.cpuCores != 4 || p.memoryMB != 4096 || p.diskSizeGB != 10 ||
		p.maxOutputBytes != 2048 || p.maxArtifacts != 3 || p.maxArtifactBytes != 4096 {
		t.Fatalf("resource limits were not loaded: %+v", p)
	}
	if legacy := newLuxorProviderFromConfig(map[string]any{"API_KEY": "legacy", "TIMEOUT": 7}); legacy.apiKey != "" || legacy.timeout != luxorDefaultTimeout {
		t.Fatalf("uppercase compatibility keys must not be accepted: %+v", legacy)
	}
}

func TestLuxorProvider_OutputCapCountsRawBytes(t *testing.T) {
	if err := validateLuxorOutputSize(&luxorsdk.Result{Stdout: []byte("é"), Stderr: []byte("x")}, 2); err == nil {
		t.Fatal("expected UTF-8 output to be rejected by byte cap")
	}
	if err := validateLuxorOutputSize(&luxorsdk.Result{Stdout: []byte("ok"), Stderr: []byte("x")}, 3); err != nil {
		t.Fatalf("unexpected output-cap error: %v", err)
	}
	if err := validateLuxorOutputSize(&luxorsdk.Result{Stdout: []byte("ok"), StderrTruncated: true}, 3); err == nil {
		t.Fatal("expected output truncated by the SDK cap to be rejected")
	}
	if err := validateLuxorOutputSize(&luxorsdk.Result{Stdout: []byte("unbounded"), StdoutTruncated: true}, 0); err != nil {
		t.Fatalf("unexpected error with the cap disabled: %v", err)
	}
}

// TestLuxorProvider_Initialize_MissingCreds verifies the provider
// refuses to initialize when LUXOR_API_KEY is unset.
func TestLuxorProvider_Initialize_MissingCreds(t *testing.T) {
	t.Setenv("LUXOR_API_KEY", "")
	p := newLuxorProviderFromEnv()
	err := p.Initialize(context.Background())
	if err == nil {
		t.Fatalf("Initialize with no creds: got nil error, want one")
	}
	if !strings.Contains(err.Error(), "LUXOR_API_KEY") {
		t.Errorf("err = %v, want to mention LUXOR_API_KEY", err)
	}
}

// TestLuxorProvider_AllOps_BeforeInit verifies the "not initialized"
// guard is in place for every operational method.
func TestLuxorProvider_AllOps_BeforeInit(t *testing.T) {
	t.Parallel()
	p := newLuxorProviderFromEnv()
	// Do NOT call Initialize.

	inst := &SandboxInstance{InstanceID: "x", Provider: ProviderLuxor}
	if _, err := p.CreateInstance(t.Context(), "python"); err == nil {
		t.Errorf("CreateInstance before init: got nil error, want one")
	}
	if _, err := p.ExecuteCode(t.Context(), inst, "x", "python", 5, nil); err == nil {
		t.Errorf("ExecuteCode before init: got nil error, want one")
	}
	if err := p.DestroyInstance(t.Context(), inst); err == nil {
		t.Errorf("DestroyInstance before init: got nil error, want one")
	}
	if err := p.HealthCheck(context.Background()); err == nil {
		t.Errorf("HealthCheck before init: got nil error, want one")
	}
}

func TestLuxorProvider_ExecuteCode_RejectsBadInputs(t *testing.T) {
	t.Parallel()
	p := newLuxorProviderFromEnv()
	// Force "initialized" without building the SDK client so we can
	// test the input-validation paths without a network call.
	p.initialized = true

	cases := []struct {
		name string
		fn   func() error
		want string
	}{
		{
			name: "empty instance id",
			fn: func() error {
				_, err := p.ExecuteCode(t.Context(),
					&SandboxInstance{InstanceID: ""}, "x", "python", 5, nil)
				return err
			},
			want: "instance id",
		},
		{
			name: "nil instance",
			fn: func() error {
				_, err := p.ExecuteCode(t.Context(),
					nil, "x", "python", 5, nil)
				return err
			},
			want: "instance id",
		},
		{
			name: "unsupported language",
			fn: func() error {
				_, err := p.ExecuteCode(t.Context(),
					&SandboxInstance{InstanceID: "x"}, "x", "ruby", 5, nil)
				return err
			},
			want: "unsupported language",
		},
		{
			name: "timeout too small",
			fn: func() error {
				_, err := p.ExecuteCode(t.Context(),
					&SandboxInstance{InstanceID: "x"}, "x", "python", -1, nil)
				return err
			},
			want: "timeout",
		},
		{
			name: "timeout too large",
			fn: func() error {
				_, err := p.ExecuteCode(t.Context(),
					&SandboxInstance{InstanceID: "x"}, "x", "python", 1000, nil)
				return err
			},
			want: "timeout",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.fn()
			if err == nil {
				t.Fatalf("got nil error, want one containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want to contain %q", err, tc.want)
			}
		})
	}
}

func TestLuxorProvider_CreateDisablesWorkspaceDefaults(t *testing.T) {
	stop := errors.New("captured creation request")
	inspect := connect.UnaryInterceptorFunc(func(connect.UnaryFunc) connect.UnaryFunc {
		return func(_ context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			create, ok := req.Any().(interface {
				GetDisableStorageDefaults() bool
				GetDisableTailnet() bool
				GetAllowOutbound() bool
			})
			if !ok {
				t.Fatalf("unexpected request: %s", req.Spec().Procedure)
			}
			if !create.GetDisableStorageDefaults() || !create.GetDisableTailnet() || create.GetAllowOutbound() {
				t.Error("expected no workspace storage, tailnet or outbound access")
			}
			return nil, stop
		}
	})
	client, err := luxorsdk.New(luxorsdk.WithAuthToken("lx_test"), luxorsdk.WithHTTPClient(&http.Client{}),
		luxorsdk.WithBaseURL("http://127.0.0.1:1"), luxorsdk.WithConnectClientOptions(connect.WithInterceptors(inspect)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	p := newLuxorProviderFromConfig(nil)
	p.client, p.initialized = client, true
	if _, err := p.CreateInstance(t.Context(), "python"); !errors.Is(err, stop) {
		t.Fatalf("expected creation request: %v", err)
	}
}

func TestLuxorProvider_ResourceValidation(t *testing.T) {
	cfg := map[string]any{"api_key": "lx_test", "timeout": 30, "max_lifetime": 3600, "max_output_bytes": 1024, "max_artifact_bytes": 1024}
	for _, tc := range []struct {
		memory, disk int
		valid        bool
	}{
		{0, 0, true}, {256, 5, true}, {65536, 100, true},
		{254, 0, false}, {257, 0, false}, {0, 4, false},
	} {
		cfg["memory_mb"], cfg["disk_size_gb"] = tc.memory, tc.disk
		if err := ValidateConfig(string(ProviderLuxor), cfg); (err == nil) != tc.valid {
			t.Errorf("memory_mb=%d disk_size_gb=%d: %v, want valid=%t", tc.memory, tc.disk, err, tc.valid)
		}
	}
}

func TestLuxorProvider_WorkspacePathIsRelative(t *testing.T) {
	t.Parallel()
	if got, want := luxorWorkspacePath("s1"), "ragflow-codeexec-s1"; got != want {
		t.Errorf("luxorWorkspacePath() = %q, want %q so that every image resolves it under its own home", got, want)
	}
}

func TestLuxorProvider_CreateInstance_UnsupportedLanguage(t *testing.T) {
	t.Parallel()
	p := newLuxorProviderFromEnv()
	p.initialized = true
	if _, err := p.CreateInstance(t.Context(), "ruby"); err == nil {
		t.Errorf("CreateInstance(ruby): got nil error, want one")
	}
}

func TestLuxorProvider_DestroyInstance_EmptyID(t *testing.T) {
	t.Parallel()
	p := newLuxorProviderFromEnv()
	p.initialized = true
	if err := p.DestroyInstance(t.Context(), &SandboxInstance{InstanceID: ""}); err == nil {
		t.Errorf("DestroyInstance(empty id): got nil error, want one")
	}
	if err := p.DestroyInstance(t.Context(), nil); err == nil {
		t.Errorf("DestroyInstance(nil): got nil error, want one")
	}
}

func newLuxorCloseTestInstance(t *testing.T, endpoint string, httpClient *http.Client) (*LuxorProvider, *SandboxInstance) {
	t.Helper()
	client, err := luxorsdk.New(luxorsdk.WithBaseURL(endpoint), luxorsdk.WithHTTPClient(httpClient), luxorsdk.WithAuthToken("lx_test"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	session, err := client.Session("test-session")
	if err != nil {
		t.Fatal(err)
	}
	p := newLuxorProviderFromConfig(nil)
	p.initialized = true
	p.instances[session.ID] = luxorInstance{session: session}
	return p, &SandboxInstance{InstanceID: session.ID}
}

func TestLuxorProvider_DestroyInstanceRetriesClose(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		name := "success"
		if terminal {
			name = "already gone"
		}
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/TerminateSession") {
					t.Errorf("unexpected call: %s", r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/grpc")
				if calls.Add(1) == 1 {
					w.Header().Set("Grpc-Status", "14") // Unavailable
					return
				}
				if terminal {
					w.Header().Set("Grpc-Status", "5") // NotFound
					return
				}
				w.Header().Set("Trailer", "Grpc-Status")
				_, _ = w.Write(make([]byte, 5)) // Empty gRPC response.
				w.Header().Set("Grpc-Status", "0")
			}))
			defer server.Close()
			p, inst := newLuxorCloseTestInstance(t, server.URL, server.Client())
			if err := p.DestroyInstance(t.Context(), inst); err == nil {
				t.Fatal("expected first close to fail")
			}
			if _, err := p.ExecuteCode(t.Context(), inst, "pass", "python", 1, nil); err == nil || !strings.Contains(err.Error(), "unknown instance") {
				t.Fatalf("execution after failed close: %v", err)
			}
			for range 2 {
				if err := p.DestroyInstance(t.Context(), inst); err != nil {
					t.Fatal(err)
				}
			}
			p.instancesMu.Lock()
			defer p.instancesMu.Unlock()
			if calls.Load() != 2 || len(p.instances) != 0 {
				t.Fatalf("close calls = %d, tracked instances = %d", calls.Load(), len(p.instances))
			}
		})
	}
}

func TestLuxorProvider_DestroyInstanceReclaimsFailedClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, inst := newLuxorCloseTestInstance(t, "http://127.0.0.1:1", &http.Client{})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := p.DestroyInstance(ctx, inst); err == nil {
			t.Fatal("expected canceled close to fail")
		}
		tracked := func() bool {
			p.instancesMu.Lock()
			defer p.instancesMu.Unlock()
			_, ok := p.instances[inst.InstanceID]
			return ok
		}
		if !tracked() {
			t.Fatal("failed close lost its session")
		}
		time.Sleep(p.maxLifetime)
		synctest.Wait()
		if tracked() {
			t.Fatal("expired session still tracked")
		}
	})
}

// TestLuxorProvider_BuildLuxorExecutionResult unit-tests the
// result-mapping helper, including the marker-extraction path, using
// a hand-built SDK Result (no network).
func TestLuxorProvider_BuildLuxorExecutionResult(t *testing.T) {
	t.Parallel()
	r := &luxorsdk.Result{
		Stdout:   []byte("hello\n"),
		Stderr:   []byte(""),
		ExitCode: 0,
		Status:   luxorsdk.CommandStatusSucceeded,
	}
	res := buildLuxorExecutionResult(r, "python", time.Now())
	if res == nil {
		t.Fatalf("buildLuxorExecutionResult returned nil")
	}
	if res.ExitCode != 0 {
		t.Errorf("ExitCode = %d, want 0", res.ExitCode)
	}
	if res.Stdout != "hello\n" {
		t.Errorf("Stdout = %q, want %q", res.Stdout, "hello\n")
	}
	if v, _ := res.Metadata["language"].(string); v != "python" {
		t.Errorf("Metadata[language] = %v, want python", res.Metadata["language"])
	}
}

func TestLuxorProvider_BuildLuxorExecutionResult_Status(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		status   luxorsdk.CommandStatus
		exitCode int32
		wantCode int
	}{
		{"success", luxorsdk.CommandStatusSucceeded, 0, 0},
		{"failure", luxorsdk.CommandStatusFailed, 7, 7},
		{"timeout with zero exit", luxorsdk.CommandStatusTimedOut, 0, 124},
		{"timeout with nonzero exit", luxorsdk.CommandStatusTimedOut, 137, 124},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &luxorsdk.Result{
				Stdout: []byte("partial output\n"), Stderr: []byte("partial error\n"),
				ExitCode: tc.exitCode, Status: tc.status,
			}
			result := buildLuxorExecutionResult(r, "python", time.Now())
			if result.ExitCode != tc.wantCode {
				t.Errorf("ExitCode = %d, want %d", result.ExitCode, tc.wantCode)
			}
			if result.Stdout != string(r.Stdout) || result.Stderr != string(r.Stderr) {
				t.Errorf("partial output changed: stdout=%q stderr=%q", result.Stdout, result.Stderr)
			}
			for _, key := range []string{"luxor_status", "tenki_status"} {
				if result.Metadata[key] != string(tc.status) {
					t.Errorf("%s = %v, want %s", key, result.Metadata[key], tc.status)
				}
			}
		})
	}
}

type luxorTestArtifactReader struct {
	ctx context.Context
}

func (s *luxorTestArtifactReader) ReadFileStream(ctx context.Context, _ string, _ ...luxorsdk.FileOption) (io.ReadCloser, error) {
	s.ctx = ctx
	return io.NopCloser(strings.NewReader("abcdef")), nil
}

func TestLuxorProvider_BoundedReadCancelsStream(t *testing.T) {
	t.Parallel()
	session := &luxorTestArtifactReader{}
	data, err := readLuxorArtifact(t.Context(), session, "output.txt", 3)
	if err != nil || string(data) != "abcd" {
		t.Fatalf("bounded read = %q, %v, want limit plus one byte", data, err)
	}
	if session.ctx.Err() != context.Canceled || t.Context().Err() != nil {
		t.Fatalf("stream error = %v, parent error = %v", session.ctx.Err(), t.Context().Err())
	}
}

func TestLuxorProvider_AttachLuxorArtifacts(t *testing.T) {
	t.Parallel()
	collectErr := errors.New("unsupported artifact type: run.bin")
	timedOut := &ExecutionResult{ExitCode: 124, Stdout: "partial", Metadata: map[string]any{}}
	if err := attachLuxorArtifacts(timedOut, luxorsdk.CommandStatusTimedOut, nil, collectErr); err != nil {
		t.Fatalf("timed-out run lost its result: %v", err)
	}
	artifacts, ok := timedOut.Metadata["artifacts"].([]map[string]any)
	reason, _ := timedOut.Metadata["artifacts_error"].(string)
	if !ok || len(artifacts) != 0 || !strings.Contains(reason, "run.bin") || timedOut.ExitCode != 124 || timedOut.Stdout != "partial" {
		t.Fatalf("timed-out result = %+v", timedOut)
	}
	if err := attachLuxorArtifacts(&ExecutionResult{Metadata: map[string]any{}}, luxorsdk.CommandStatusFailed, nil, collectErr); !errors.Is(err, collectErr) {
		t.Fatalf("non-timeout collection error = %v, want %v", err, collectErr)
	}
	collected := &ExecutionResult{Metadata: map[string]any{}}
	if err := attachLuxorArtifacts(collected, luxorsdk.CommandStatusSucceeded, []map[string]any{{"name": "result.json"}}, nil); err != nil {
		t.Fatal(err)
	}
	if artifacts, _ := collected.Metadata["artifacts"].([]map[string]any); len(artifacts) != 1 || collected.Metadata["artifacts_error"] != nil {
		t.Fatalf("collected metadata = %+v", collected.Metadata)
	}
}

// TestLuxorProvider_ProviderType_StaysDistinct ensures the Luxor
// provider does not collide on the wire with the other providers.
func TestLuxorProvider_ProviderType_StaysDistinct(t *testing.T) {
	t.Parallel()
	seen := map[ProviderType]bool{}
	for _, p := range []SandboxProvider{
		newSelfManagedProviderFromEnv(),
		newAliyunProviderFromEnv(),
		newE2BProviderFromEnv(),
		newLuxorProviderFromEnv(),
	} {
		if seen[p.ProviderType()] {
			t.Errorf("provider type %q seen twice", p.ProviderType())
		}
		seen[p.ProviderType()] = true
	}
}

func TestLuxorProvider_APIKeySelection(t *testing.T) {
	for _, tc := range []struct {
		name, current, previous, want string
	}{
		{"absent", "", "tk_fallback", "tk_fallback"},
		{"blank", "", "tk_fallback", ""},
		{"whitespace", "  ", "tk_fallback", ""},
		{"Luxor sandbox key", "lx_current", "tk_fallback", "lx_current"},
		{"trimmed sandbox key", " tk_current ", "tk_fallback", "tk_current"},
		{"unrelated product", "pool-key", "tk_fallback", "tk_fallback"},
		{"unrelated product only", "pool-key", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("LUXOR_API_KEY", tc.current)
			t.Setenv("TENKI_API_KEY", tc.previous)
			if tc.name == "absent" {
				if err := os.Unsetenv("LUXOR_API_KEY"); err != nil {
					t.Fatal(err)
				}
			}
			endpoint, _ := newLuxorTestEndpoint(t)
			t.Setenv("LUXOR_API_URL", endpoint)
			p := newLuxorProviderFromEnv()
			if p.apiKey != tc.want {
				t.Fatal("unexpected sandbox key selection")
			}
			err := p.Initialize(t.Context())
			if err == nil {
				t.Cleanup(func() { _ = p.client.Close() })
			}
			if (err == nil) != (tc.want != "") {
				t.Fatalf("unexpected initialization result: %v", err)
			}
		})
	}
}

func TestLuxorProvider_AdminKeyOverridesEnvironment(t *testing.T) {
	t.Setenv("LUXOR_API_KEY", "pool-key")
	t.Setenv("TENKI_API_KEY", "")
	endpoint, _ := newLuxorTestEndpoint(t)
	admin := newLuxorProviderFromConfig(map[string]any{"api_key": "lx_admin", "base_url": endpoint})
	if err := admin.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.client.Close() })

	t.Setenv("LUXOR_API_KEY", "lx_env")
	t.Setenv("TENKI_API_KEY", "tk_env")
	p := newLuxorProviderFromConfig(map[string]any{"api_key": "invalid-admin-key", "base_url": endpoint})
	if err := p.Initialize(t.Context()); !errors.Is(err, luxorsdk.ErrInvalidAuthToken) {
		t.Fatalf("invalid Admin key should fail without falling back: %v", err)
	}
}

func TestLuxorProvider_EnvironmentPrecedence(t *testing.T) {
	for _, field := range []struct{ key, suffix string }{
		{"base_url", "API_URL"}, {"image", "IMAGE"},
		{"timeout", "TIMEOUT"}, {"allow_outbound", "ALLOW_OUTBOUND"},
	} {
		t.Run(field.key, func(t *testing.T) {
			current, previous := "LUXOR_"+field.suffix, "TENKI_"+field.suffix
			t.Setenv(current, "")
			t.Setenv(previous, "previous")
			if err := os.Unsetenv(current); err != nil {
				t.Fatal(err)
			}
			if got := luxorConfigFromEnv()[field.key]; got != "previous" {
				t.Fatalf("fallback = %v", got)
			}
			t.Setenv(current, "current")
			if got := luxorConfigFromEnv()[field.key]; got != "current" {
				t.Fatalf("preferred value = %v", got)
			}
			t.Setenv(current, "")
			if got := luxorConfigFromEnv()[field.key]; got != "" {
				t.Fatalf("explicit empty value = %v", got)
			}
		})
	}
}

// newLuxorTestEndpoint counts the connections an initialized client opens to it.
func newLuxorTestEndpoint(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var hits atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			_ = conn.Close()
		}
	}()
	return "http://" + ln.Addr().String(), &hits
}

func TestLuxorProvider_InitializeUsesEffectiveEndpoint(t *testing.T) {
	cases := []struct {
		name           string
		luxorURL       string
		luxorSet       bool
		admin          bool
		adminURL       string
		noLegacyURL    bool
		legacyEndpoint bool
		want           string
	}{
		{name: "absent LUXOR_API_URL keeps TENKI_API_URL", want: "legacy"},
		{name: "SDK endpoint cannot override hosted default", noLegacyURL: true, admin: true, want: "hosted"},
		{name: "legacy endpoint still works", noLegacyURL: true, legacyEndpoint: true, want: "legacy"},
		{name: "explicit blank overrides legacy endpoint", noLegacyURL: true, legacyEndpoint: true, luxorSet: true, want: "hosted"},
		{name: "empty LUXOR_API_URL selects the hosted default", luxorSet: true, want: "hosted"},
		{name: "LUXOR_API_URL overrides TENKI_API_URL", luxorURL: "luxor", luxorSet: true, want: "luxor"},
		{name: "Admin endpoint overrides empty LUXOR_API_URL", luxorSet: true, admin: true, adminURL: "admin", want: "admin"},
		{name: "Admin without an endpoint follows empty LUXOR_API_URL", luxorSet: true, admin: true, want: "hosted"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			urls := map[string]string{}
			hits := map[string]*atomic.Int32{}
			for _, name := range []string{"legacy", "hosted", "luxor", "admin", "sdk"} {
				urls[name], hits[name] = newLuxorTestEndpoint(t)
			}
			previousDefault := luxorDefaultBaseURL
			luxorDefaultBaseURL = urls["hosted"]
			t.Cleanup(func() { luxorDefaultBaseURL = previousDefault })
			for _, name := range []string{"LUXOR_API_ENDPOINT", "TENKI_API_ENDPOINT", "LUXOR_AUTH_TOKEN", "TENKI_AUTH_TOKEN", "LUXOR_API_URL"} {
				t.Setenv(name, "")
				if err := os.Unsetenv(name); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("LUXOR_API_KEY", "tk_test")
			t.Setenv("LUXOR_API_ENDPOINT", urls["sdk"])
			t.Setenv("TENKI_API_URL", "")
			if !tc.noLegacyURL {
				t.Setenv("TENKI_API_URL", urls["legacy"])
			}
			if tc.legacyEndpoint {
				t.Setenv("TENKI_API_ENDPOINT", urls["legacy"])
			}
			if tc.luxorSet {
				t.Setenv("LUXOR_API_URL", urls[tc.luxorURL])
			}
			p := newLuxorProviderFromEnv()
			if tc.admin {
				p = newLuxorProviderFromConfig(map[string]any{"api_key": "tk_test", "base_url": urls[tc.adminURL]})
			}
			if err := p.Initialize(t.Context()); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if err := p.HealthCheck(ctx); err == nil {
				t.Fatal("HealthCheck against a closed connection succeeded")
			}
			for name, count := range hits {
				if got := count.Load(); (name == tc.want) != (got > 0) {
					t.Errorf("%s endpoint connections = %d, want effective endpoint %s", name, got, tc.want)
				}
			}
		})
	}
}

func TestLuxorProvider_EnvironmentProviderType(t *testing.T) {
	for _, value := range []string{"luxor", "tenki"} {
		t.Setenv("SANDBOX_PROVIDER_TYPE", value)
		provider, err := buildProvider(resolveProviderType())
		if err != nil {
			t.Fatalf("SANDBOX_PROVIDER_TYPE=%s: %v", value, err)
		}
		if _, ok := provider.(*LuxorProvider); !ok {
			t.Fatalf("SANDBOX_PROVIDER_TYPE=%s selected %T", value, provider)
		}
	}
}

func TestLuxorProvider_StoredConfigAndDisplayName(t *testing.T) {
	cfg := map[string]any{"api_key": "lx_test", "timeout": 45, "max_lifetime": 3600, "max_output_bytes": 1024, "max_artifact_bytes": 1024}
	if err := ValidateConfig("tenki", cfg); err != nil {
		t.Fatal(err)
	}
	p, err := buildProviderFromConfig(ProviderType("tenki"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	luxor, ok := p.(*LuxorProvider)
	if !ok || luxor.ProviderType() != ProviderType("tenki") || luxor.apiKey != "lx_test" || luxor.timeout != 45*time.Second {
		t.Fatalf("stored config did not select Luxor: %#v", p)
	}
	envProvider, err := buildProvider(ProviderType("tenki"))
	if err != nil {
		t.Fatal(err)
	}
	if reflect.TypeOf(envProvider) != reflect.TypeOf(p) {
		t.Fatalf("environment provider = %T", envProvider)
	}
	for _, provider := range ListProviders() {
		if provider["id"] == "tenki" {
			if provider["name"] != "Luxor" {
				t.Fatalf("display name = %v", provider["name"])
			}
			return
		}
	}
	t.Fatal("stored provider ID missing from catalog")
}
