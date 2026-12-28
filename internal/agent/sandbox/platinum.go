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

// Platinum runs each CodeExec call in a disposable Platinum sandbox, a
// Cloud Hypervisor microVM. CreateInstance creates the sandbox for the
// language and waits until it runs. ExecuteCode writes the shared RAGFlow
// wrapper with the files API, runs it with `python3` or `node` as a managed
// process whose timeout the sandbox enforces, waits for the process to
// end, and reads its stdout and stderr back with the files API.
// DestroyInstance deletes the sandbox.
//
// It speaks the Platinum REST API (https://api.platinum.dev) with the
// standard library net/http client, so it adds no module dependency. Each
// execution gets its own working directory, and artifacts are collected
// from its artifacts directory with the files API, using the same
// allowlist and result shape as the local, ssh, tenki, ucloud and kosa8
// providers.

package sandbox

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"ragflow/internal/common"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	platinumDefaultBaseURL        = "https://api.platinum.dev"
	platinumDefaultPythonTemplate = "pt-base"
	// platinumDefaultNodeImage is the image JavaScript sandboxes start
	// from when no node template is configured. Platinum builds it into a
	// cached template the first time an organization uses it.
	platinumDefaultNodeImage     = "node:22-bookworm-slim"
	platinumWorkspace            = "/workspace"
	platinumDefaultTimeout       = 30
	platinumDefaultMaxLifetime   = 3600
	platinumDefaultMaxOutput     = 1 << 20
	platinumDefaultMaxArtifacts  = 20
	platinumDefaultArtifactBytes = 10 << 20
	platinumMaxArtifactDepth     = 16
	platinumMaxRangeRead         = 50 << 20
	// platinumMaxArtifactEntries bounds the directories and files one
	// artifact collection visits, so a wide tree of empty directories
	// cannot turn into thousands of listing requests.
	platinumMaxArtifactEntries = 256
	// platinumMaxAnswer bounds a JSON answer read into memory.
	platinumMaxAnswer = 16 << 20
	// platinumCreateWait is how long one create request asks the API to
	// hold the answer until the sandbox runs; the API caps it at 60 s.
	platinumCreateWait = 60 * time.Second
	// platinumStartTimeout bounds CreateInstance, including the first
	// build of the default Node.js image.
	platinumStartTimeout = 5 * time.Minute
	platinumStartPoll    = time.Second
	platinumCallTimeout  = 30 * time.Second
	// platinumWaitGrace is how long past the process timeout, which the
	// sandbox enforces, the client waits before it kills the process.
	platinumWaitGrace = 30 * time.Second
	// platinumWaitSlice is the longest server-side wait for a process; the
	// API caps one at 55 s.
	platinumWaitSlice = 50 * time.Second
	// platinumWaitMargin ends each server-side wait this long before the
	// client's own deadline, so the answer is not cut off.
	platinumWaitMargin = time.Second
	// platinumMinWait is the shortest server-side wait sent.
	platinumMinWait = 50 * time.Millisecond
	// platinumCollectTimeout bounds reading the artifacts back.
	platinumCollectTimeout = 2 * time.Minute
	// A request that fails with a network error, 429 or 5xx is tried
	// platinumAttempts times in all when it is safe to send again.
	platinumAttempts   = 3
	platinumBackoff    = 500 * time.Millisecond
	platinumMaxBackoff = 3 * time.Second
)

// platinumOutputRedirect runs the interpreter with its stdout and stderr
// sent to files: sh -c '...' interpreter script stdout-file stderr-file.
var platinumOutputRedirect = []string{"sh", "-c", `exec "$0" "$1" >"$2" 2>"$3"`}

// platinumStartingStates are the sandbox states that can still become
// running.
var platinumStartingStates = []string{"pending", "provisioning", "starting", "resuming", "restoring", "unarchiving"}

type platinumInstance struct {
	sandboxID string
}

// PlatinumProvider executes code in disposable Platinum sandboxes.
type PlatinumProvider struct {
	client           *http.Client
	apiKey           string
	baseURL          string
	pythonTemplate   string
	nodeTemplate     string
	allowInternet    bool
	timeoutSec       int
	maxLifetimeSec   int
	maxOutputBytes   int
	maxArtifacts     int
	maxArtifactBytes int

	// startPoll is how often a sandbox that is still starting is polled.
	startPoll time.Duration
	// retryBackoff is the first wait before a failed request is sent again.
	retryBackoff time.Duration
	// waitGrace is how long past its timeout a process is waited for.
	waitGrace time.Duration
	// collectTimeout bounds the whole artifact collection.
	collectTimeout time.Duration

	mu          sync.RWMutex
	initialized bool
	instances   map[string]platinumInstance
}

// platinumAPIError is an error answered by the Platinum API. Code is the
// API's stable error code, such as "sandbox_not_found".
type platinumAPIError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *platinumAPIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("platinum: HTTP %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("platinum: HTTP %d: %s", e.Status, e.Message)
}

func newPlatinumProviderFromEnv() *PlatinumProvider {
	return newPlatinumProviderFromConfig(platinumConfigFromEnv())
}

// platinumConfigFromEnv builds a config map from the PLATINUM_* env vars,
// mirroring the admin-panel settings JSON shape.
func platinumConfigFromEnv() map[string]any {
	return map[string]any{
		"api_key":         common.GetEnv(common.EnvPlatinumAPIKey),
		"base_url":        common.GetEnv(common.EnvPlatinumAPIURL),
		"python_template": common.GetEnv(common.EnvPlatinumPythonTemplate),
		"node_template":   common.GetEnv(common.EnvPlatinumNodeTemplate),
		"timeout":         common.GetEnv(common.EnvPlatinumTimeout),
		"allow_internet":  common.GetEnv(common.EnvPlatinumAllowInternet),
	}
}

func newPlatinumProviderFromConfig(cfg map[string]any) *PlatinumProvider {
	pythonTemplate := strings.TrimSpace(configString(cfg, "python_template"))
	if pythonTemplate == "" {
		pythonTemplate = platinumDefaultPythonTemplate
	}
	return &PlatinumProvider{
		apiKey:         strings.TrimSpace(configString(cfg, "api_key")),
		baseURL:        strings.TrimRight(strings.TrimSpace(configString(cfg, "base_url")), "/"),
		pythonTemplate: pythonTemplate,
		nodeTemplate:   strings.TrimSpace(configString(cfg, "node_template")),
		// Outbound network is opt-in, as for tenki, ucloud and kosa8:
		// sandboxed code reaches nothing unless allow_internet is "true".
		allowInternet:    strings.EqualFold(configString(cfg, "allow_internet"), "true"),
		timeoutSec:       configInt(cfg, "timeout", platinumDefaultTimeout),
		maxLifetimeSec:   configInt(cfg, "max_lifetime", platinumDefaultMaxLifetime),
		maxOutputBytes:   configInt(cfg, "max_output_bytes", platinumDefaultMaxOutput),
		maxArtifacts:     configInt(cfg, "max_artifacts", platinumDefaultMaxArtifacts),
		maxArtifactBytes: configInt(cfg, "max_artifact_bytes", platinumDefaultArtifactBytes),
		startPoll:        platinumStartPoll,
		retryBackoff:     platinumBackoff,
		waitGrace:        platinumWaitGrace,
		collectTimeout:   platinumCollectTimeout,
		instances:        make(map[string]platinumInstance),
	}
}

// ProviderType returns ProviderPlatinum.
func (p *PlatinumProvider) ProviderType() ProviderType { return ProviderPlatinum }

// Initialize checks the configuration and builds the HTTP client. The
// API key comes from the admin config or PLATINUM_API_KEY.
func (p *PlatinumProvider) Initialize(context.Context) error {
	// The endpoint comes from where the key came from: PLATINUM_API_URL
	// goes with PLATINUM_API_KEY, so a key entered in Admin with a blank
	// API Endpoint goes to the default endpoint the form shows.
	if p.apiKey == "" {
		p.apiKey = strings.TrimSpace(common.GetEnv(common.EnvPlatinumAPIKey))
		if p.baseURL == "" {
			p.baseURL = strings.TrimRight(strings.TrimSpace(common.GetEnv(common.EnvPlatinumAPIURL)), "/")
		}
	}
	if p.apiKey == "" {
		return errors.New("platinum: API key is required (set it in Admin > Sandbox Settings or PLATINUM_API_KEY)")
	}
	if p.baseURL == "" {
		p.baseURL = platinumDefaultBaseURL
	}
	if err := checkPlatinumBaseURL(p.baseURL); err != nil {
		return fmt.Errorf("platinum: %w", err)
	}
	if p.timeoutSec <= 0 || p.maxLifetimeSec < 60 || p.maxOutputBytes <= 0 || p.maxArtifactBytes <= 0 || p.maxArtifacts < 0 {
		return errors.New("platinum: timeout and size limits must be positive, max_lifetime at least 60 seconds, and max_artifacts non-negative")
	}
	// Per-call deadlines come from the context; this bounds the longest
	// call, a create that waits for an image build and the boot. The
	// package's retrying HTTPClient is not used: it turns a 5xx answer
	// into a bare error, and this provider acts on the API's codes.
	p.client = &http.Client{Timeout: 15 * time.Minute, CheckRedirect: checkPlatinumRedirect}
	p.mu.Lock()
	p.initialized = true
	p.mu.Unlock()
	return nil
}

// checkPlatinumBaseURL checks the configured endpoint. Request paths are
// appended to it, so it carries no credentials, query or fragment.
func checkPlatinumBaseURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid API URL %q", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("API URL must not carry credentials, a query or a fragment")
	}
	return checkPlatinumScheme(u)
}

// checkPlatinumScheme accepts https, or plain http to a loopback host
// only: the API key travels in every request.
func checkPlatinumScheme(u *url.URL) error {
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if h := u.Hostname(); h == "localhost" || h == "127.0.0.1" || h == "::1" {
			return nil
		}
	}
	return fmt.Errorf("API URL must use https: %s", u.Redacted())
}

// errPlatinumRedirect marks a redirect the client refused to follow.
var errPlatinumRedirect = errors.New("platinum: redirect refused")

// checkPlatinumRedirect follows a redirect only for a GET or HEAD, only on
// the endpoint's host, and only under the endpoint's scheme rule. Go turns
// a 301, 302 or 303 of a DELETE into a GET, whose 2xx would pass for the
// deletion; a 307 or 308 resends the body, which can hold the user's code;
// and Go keeps the Authorization header on a same-host redirect, also to
// plain HTTP. Setting CheckRedirect drops Go's limit of 10, so it is kept.
func checkPlatinumRedirect(req *http.Request, via []*http.Request) error {
	first := via[0]
	if len(via) >= 10 {
		return fmt.Errorf("%w: more than 10 redirects", errPlatinumRedirect)
	}
	if first.Method != http.MethodGet && first.Method != http.MethodHead {
		return fmt.Errorf("%w: %s %s answered with a redirect", errPlatinumRedirect, first.Method, first.URL.Path)
	}
	if err := checkPlatinumScheme(req.URL); err != nil {
		return fmt.Errorf("%w: %w", errPlatinumRedirect, err)
	}
	if req.URL.Host != first.URL.Host || req.URL.User != nil {
		return fmt.Errorf("%w: redirect to another host: %s", errPlatinumRedirect, req.URL.Host)
	}
	return nil
}

// SupportedLanguages returns the languages of the Python and Node.js
// sandboxes.
func (p *PlatinumProvider) SupportedLanguages() []string {
	return []string{"python", "javascript"}
}

// CreateInstance creates a Platinum sandbox for the language hint and
// waits until it runs. Python sandboxes start from the Python template;
// JavaScript sandboxes start from the Node.js template, or from
// platinumDefaultNodeImage when none is set. A sandbox that fails to
// start is deleted.
func (p *PlatinumProvider) CreateInstance(ctx context.Context, template string) (*SandboxInstance, error) {
	if !p.isInitialized() {
		return nil, errors.New("platinum: provider not initialized")
	}
	language := normalizeLanguage(template)
	if language == "" {
		return nil, fmt.Errorf("platinum: unsupported language %q", template)
	}
	body := map[string]any{
		// The server-side backstop that deletes a sandbox whose
		// DestroyInstance never ran.
		"ttl_seconds":           p.maxLifetimeSec,
		"allow_internet_access": p.allowInternet,
		"metadata":              map[string]any{"created_by": "ragflow"},
	}
	var source string
	switch {
	case language == "python":
		source = p.pythonTemplate
		body["template"] = source
	case p.nodeTemplate != "":
		source = p.nodeTemplate
		body["template"] = source
	default:
		source = platinumDefaultNodeImage
		body["image"] = map[string]any{"base_image": source}
	}

	startCtx, cancel := context.WithTimeout(ctx, platinumStartTimeout)
	defer cancel()
	info, err := p.createSandbox(startCtx, body)
	if err != nil {
		return nil, fmt.Errorf("platinum: create sandbox: %w", err)
	}
	sandboxID, _ := info["id"].(string)
	if sandboxID == "" {
		return nil, errors.New("platinum: create sandbox: answer has no sandbox id")
	}
	if err := p.waitRunning(startCtx, sandboxID, info); err != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), platinumCallTimeout)
		deleteErr := p.deleteSandbox(cleanupCtx, sandboxID)
		cleanupCancel()
		if deleteErr != nil {
			// No instance is returned, so no DestroyInstance can retry:
			// the error is the only handle left on the sandbox.
			return nil, fmt.Errorf("%w; delete sandbox %s: %v", err, sandboxID, deleteErr)
		}
		return nil, err
	}
	p.mu.Lock()
	p.instances[sandboxID] = platinumInstance{sandboxID: sandboxID}
	p.mu.Unlock()
	return &SandboxInstance{
		InstanceID: sandboxID,
		Provider:   ProviderPlatinum,
		Status:     "running",
		Metadata: map[string]any{
			"language":     language,
			"template":     source,
			"sandbox_id":   sandboxID,
			"max_lifetime": p.maxLifetimeSec,
		},
	}, nil
}

// createSandbox sends the create request. A create that finds the
// default Node.js image still building is answered 503 image_build_pending
// before any sandbox exists, and a duplicate of a create still running is
// answered 409 idempotency_in_progress; both are sent again after the pause
// the API asks for. Every attempt carries the same Idempotency-Key.
func (p *PlatinumProvider) createSandbox(ctx context.Context, body map[string]any) (map[string]any, error) {
	query := "?wait_for_state=running&wait_timeout_ms=" + strconv.Itoa(int(platinumCreateWait/time.Millisecond))
	// With an Idempotency-Key, a create whose answer was lost is sent
	// again and answered with the sandbox it made, instead of leaving that
	// sandbox to its ttl_seconds with no id to delete it by.
	key := "ragflow-" + uuid.NewString()
	for {
		var info map[string]any
		// The API holds the answer while it builds the default Node.js
		// image, then until the sandbox runs.
		err := p.callKeyed(ctx, platinumStartTimeout, http.MethodPost, "/v1/sandboxes"+query, body, &info, key)
		var apiErr *platinumAPIError
		if err == nil || !errors.As(err, &apiErr) || (apiErr.Code != "image_build_pending" && apiErr.Code != "idempotency_in_progress") {
			return info, err
		}
		// A duplicate of a create that is still running answers once that
		// create has: send the same key again shortly.
		wait := apiErr.RetryAfter
		if wait <= 0 && apiErr.Code == "image_build_pending" {
			wait = 10 * time.Second
		} else if wait <= 0 {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w (last answer: %v)", ctx.Err(), err)
		case <-time.After(wait):
		}
	}
}

// waitRunning polls a sandbox that the create answered before it ran.
func (p *PlatinumProvider) waitRunning(ctx context.Context, sandboxID string, info map[string]any) error {
	for {
		state, _ := info["state"].(string)
		if state == "running" {
			return nil
		}
		if !slices.Contains(platinumStartingStates, state) {
			return fmt.Errorf("platinum: sandbox %s did not start: it is %q", sandboxID, state)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("platinum: sandbox %s still %s: %w", sandboxID, state, ctx.Err())
		case <-time.After(p.startPoll):
		}
		info = nil
		if err := p.call(ctx, http.MethodGet, p.sandboxPath(sandboxID), nil, &info); err != nil {
			return fmt.Errorf("platinum: wait for sandbox: %w", err)
		}
	}
}

// ExecuteCode writes the shared RAGFlow wrapper into a fresh working
// directory and runs it there as a managed process.
func (p *PlatinumProvider) ExecuteCode(
	ctx context.Context,
	inst *SandboxInstance,
	code, language string,
	timeoutSec int,
	args map[string]any,
) (*ExecutionResult, error) {
	if !p.isInitialized() {
		return nil, errors.New("platinum: provider not initialized")
	}
	if inst == nil || inst.InstanceID == "" {
		return nil, errors.New("platinum: instance id required")
	}
	p.mu.RLock()
	instance, ok := p.instances[inst.InstanceID]
	p.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("platinum: unknown instance %q", inst.InstanceID)
	}
	lang := normalizeLanguage(language)
	if lang == "" {
		return nil, fmt.Errorf("platinum: unsupported language %q", language)
	}
	if timeoutSec == 0 {
		timeoutSec = p.timeoutSec
	}
	timeout, err := validateTimeout(timeoutSec)
	if err != nil {
		return nil, err
	}
	timeout = min(timeout, p.timeoutSec)
	argsJSON, err := argsToJSON(args)
	if err != nil {
		return nil, err
	}
	var scriptName, script, executable string
	if lang == "python" {
		scriptName, script, executable = "main.py", BuildPythonWrapper(code, argsJSON), "python3"
	} else {
		scriptName, script, executable = "main.js", BuildJavaScriptWrapper(code, argsJSON), "node"
	}

	sandboxPath := p.sandboxPath(instance.sandboxID)
	// Each execution gets its own directory: the script and the artifacts
	// directory live in its work subdirectory, the process's working
	// directory, and its stdout and stderr beside it.
	runDir := path.Join(platinumWorkspace, "ragflow-codeexec-"+uuid.NewString())
	workDir := path.Join(runDir, "work")
	artifactsDir := path.Join(workDir, "artifacts")
	stdoutPath, stderrPath := path.Join(runDir, "stdout"), path.Join(runDir, "stderr")
	if err := p.call(ctx, http.MethodPost, sandboxPath+"/files/mkdir?path="+url.QueryEscape(artifactsDir), nil, nil); err != nil {
		return nil, fmt.Errorf("platinum: create workspace: %w", err)
	}
	scriptPath := path.Join(workDir, scriptName)
	if err := p.do(ctx, platinumCallTimeout, http.MethodPut, sandboxPath+"/files?path="+url.QueryEscape(scriptPath), script, "application/octet-stream", nil, ""); err != nil {
		return nil, fmt.Errorf("platinum: write script: %w", err)
	}

	started := time.Now()
	// The output goes to files, not to the process's output buffer, which
	// keeps the last 256 KiB of each stream: a larger burst between two
	// reads of the buffer would be lost. Errors leave out the command: it
	// names the user's script only, but an error may echo the request.
	cmd := append(slices.Clone(platinumOutputRedirect), executable, scriptName, stdoutPath, stderrPath)
	handle, err := p.startProcess(ctx, sandboxPath, cmd, workDir, timeout)
	if err != nil {
		return nil, err
	}
	// The sandbox times the process from its start, so the deadline counts
	// from the start answer, not from the request.
	processPath := sandboxPath + "/processes/" + url.PathEscape(handle)
	exit, err := p.wait(ctx, processPath, time.Now().Add(time.Duration(timeout)*time.Second+p.waitGrace))
	if err != nil {
		// Kill the process on the way out; a process that already ended
		// answers 200 as well.
		killCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), platinumCallTimeout)
		killErr := p.call(killCtx, http.MethodDelete, processPath, nil, nil)
		cancel()
		if errors.Is(err, errPlatinumWaitDeadline) {
			err = fmt.Errorf("platinum: execution timed out after %d seconds", timeout)
		} else {
			err = fmt.Errorf("platinum: wait for process: %w", err)
		}
		if killErr != nil {
			// The process may still run until the sandbox is deleted.
			return nil, fmt.Errorf("%w; kill process %s: %v", err, handle, killErr)
		}
		return nil, err
	}
	if exit.TimedOut {
		return nil, fmt.Errorf("platinum: execution timed out after %d seconds", timeout)
	}
	elapsed := time.Since(started).Seconds()
	stdout, err := p.readFile(ctx, sandboxPath, stdoutPath, p.maxOutputBytes)
	if err != nil {
		return nil, fmt.Errorf("platinum: read stdout: %w", err)
	}
	var stderr []byte
	if len(stdout) <= p.maxOutputBytes {
		if stderr, err = p.readFile(ctx, sandboxPath, stderrPath, p.maxOutputBytes-len(stdout)); err != nil {
			return nil, fmt.Errorf("platinum: read stderr: %w", err)
		}
	}
	if len(stdout)+len(stderr) > p.maxOutputBytes {
		return nil, fmt.Errorf("platinum: execution output exceeded %d bytes", p.maxOutputBytes)
	}
	cleanStdout, structured := ExtractStructuredResult(string(stdout))
	result := &ExecutionResult{
		Stdout:        cleanStdout,
		Stderr:        string(stderr),
		ExitCode:      *exit.ExitCode,
		ExecutionTime: elapsed,
		Metadata: map[string]any{
			"instance_id":       inst.InstanceID,
			"sandbox_id":        instance.sandboxID,
			"process_handle":    handle,
			"language":          lang,
			"script_path":       scriptPath,
			"remote_work_dir":   workDir,
			"timeout":           timeout,
			"structured_result": structured,
		},
	}
	if exit.Signal != 0 {
		result.Metadata["signal"] = exit.Signal
	}
	artifacts := make([]map[string]any, 0)
	collectCtx, cancel := context.WithTimeout(ctx, p.collectTimeout)
	entries := 0
	err = p.collectArtifacts(collectCtx, sandboxPath, artifactsDir, "", &artifacts, &entries, 0)
	expired := ctx.Err() == nil && errors.Is(collectCtx.Err(), context.DeadlineExceeded)
	cancel()
	if err != nil && expired {
		return nil, fmt.Errorf("platinum: collecting the artifacts took longer than %s: %w", p.collectTimeout, err)
	}
	if err != nil {
		return nil, err
	}
	result.Metadata["artifacts"] = artifacts
	return result, nil
}

// startProcess starts the managed process with an Idempotency-Key, so a
// start whose answer was lost is sent again without a second process. A
// duplicate that arrives while the first start has no recorded answer is
// answered 409 idempotency_in_progress, and no second process is started:
// it is sent again with the same key, and if the answer is still missing,
// the process is looked up by its command, which names this execution's
// own output files.
func (p *PlatinumProvider) startProcess(ctx context.Context, sandboxPath string, cmd []string, workDir string, timeout int) (string, error) {
	body := map[string]any{"cmd": cmd, "cwd": workDir, "timeout_ms": timeout * 1000}
	key := "ragflow-" + uuid.NewString()
	for attempt := 1; ; attempt++ {
		var proc struct {
			Handle string `json:"handle"`
		}
		err := p.callKeyed(ctx, platinumCallTimeout, http.MethodPost, sandboxPath+"/processes", body, &proc, key)
		var apiErr *platinumAPIError
		if errors.As(err, &apiErr) && apiErr.Code == "idempotency_in_progress" {
			if attempt < platinumAttempts {
				sleepCtx(ctx, backoff(p.retryBackoff, platinumMaxBackoff, attempt))
				continue
			}
			if handle, found := p.findProcess(ctx, sandboxPath, cmd); found {
				return handle, nil
			}
		}
		if err != nil {
			return "", fmt.Errorf("platinum: start process: %w", err)
		}
		if proc.Handle == "" {
			return "", errors.New("platinum: start process: answer has no process handle")
		}
		return proc.Handle, nil
	}
}

// findProcess returns the handle of the sandbox's process with this
// command, if the sandbox lists one.
func (p *PlatinumProvider) findProcess(ctx context.Context, sandboxPath string, cmd []string) (string, bool) {
	var list struct {
		Procs []struct {
			Handle string   `json:"handle"`
			Cmd    []string `json:"cmd"`
		} `json:"procs"`
	}
	if err := p.call(ctx, http.MethodGet, sandboxPath+"/processes", nil, &list); err != nil {
		return "", false
	}
	for _, proc := range list.Procs {
		if proc.Handle != "" && slices.Equal(proc.Cmd, cmd) {
			return proc.Handle, true
		}
	}
	return "", false
}

// DestroyInstance deletes the sandbox. A sandbox that is already gone
// counts as deleted, so the call is idempotent. The instance is forgotten
// only once the sandbox is deleted: after a failed DELETE a later
// DestroyInstance tries again.
func (p *PlatinumProvider) DestroyInstance(ctx context.Context, inst *SandboxInstance) error {
	if !p.isInitialized() {
		return errors.New("platinum: provider not initialized")
	}
	if inst == nil || inst.InstanceID == "" {
		return errors.New("platinum: instance id required")
	}
	p.mu.RLock()
	instance, ok := p.instances[inst.InstanceID]
	p.mu.RUnlock()
	if !ok {
		return nil
	}
	if err := p.deleteSandbox(ctx, instance.sandboxID); err != nil {
		return fmt.Errorf("platinum: delete sandbox %s: %w", instance.sandboxID, err)
	}
	p.mu.Lock()
	delete(p.instances, inst.InstanceID)
	p.mu.Unlock()
	return nil
}

// HealthCheck lists at most one sandbox: a cheap read that any key able
// to run this provider (sandboxes:write) may make.
func (p *PlatinumProvider) HealthCheck(ctx context.Context) error {
	if !p.isInitialized() {
		return errors.New("platinum: provider not initialized")
	}
	if err := p.call(ctx, http.MethodGet, "/v1/sandboxes?limit=1", nil, nil); err != nil {
		return fmt.Errorf("platinum: health check: %w", err)
	}
	return nil
}

// deleteSandbox deletes a sandbox. A sandbox that is already gone (404
// or 410) counts as deleted.
func (p *PlatinumProvider) deleteSandbox(ctx context.Context, sandboxID string) error {
	err := p.call(ctx, http.MethodDelete, p.sandboxPath(sandboxID), nil, nil)
	var apiErr *platinumAPIError
	if errors.As(err, &apiErr) && (apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusGone) {
		return nil
	}
	return err
}

// platinumExit is the record of a managed process, read once it ended.
type platinumExit struct {
	Running  bool `json:"running"`
	ExitCode *int `json:"exit_code"`
	Signal   int  `json:"signal"`
	TimedOut bool `json:"timed_out"`
}

// errPlatinumWaitDeadline means the process outlived its timeout plus the
// wait grace.
var errPlatinumWaitDeadline = errors.New("platinum: process did not end after its timeout")

// wait blocks until the process ends, with server-side waits of at most
// platinumWaitSlice each.
func (p *PlatinumProvider) wait(ctx context.Context, processPath string, deadline time.Time) (*platinumExit, error) {
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil, errPlatinumWaitDeadline
		}
		slice := min(remaining-platinumWaitMargin, platinumWaitSlice)
		if slice < platinumMinWait {
			// The last stretch before the deadline: waits of half what is
			// left, never zero, until the deadline itself has passed.
			slice = max(remaining/2, platinumMinWait)
		}
		var exit platinumExit
		query := "?wait_ms=" + strconv.FormatInt(slice.Milliseconds(), 10)
		// The status call ends at the deadline at the latest, so a slow
		// answer cannot hold the kill back.
		callCtx, cancel := context.WithDeadline(ctx, deadline)
		err := p.callTimeout(callCtx, slice+platinumCallTimeout, http.MethodGet, processPath+query, nil, &exit)
		expired := ctx.Err() == nil && errors.Is(callCtx.Err(), context.DeadlineExceeded)
		cancel()
		if err != nil {
			if expired {
				return nil, errPlatinumWaitDeadline
			}
			return nil, err
		}
		if !exit.Running {
			if exit.ExitCode == nil {
				return nil, errors.New("platinum: process ended without an exit status")
			}
			return &exit, nil
		}
	}
}

type platinumFileInfo struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	IsDir bool   `json:"is_dir"`
}

// collectArtifacts walks the artifacts directory. entries counts the
// directories and files visited across the whole walk.
func (p *PlatinumProvider) collectArtifacts(ctx context.Context, sandboxPath, currentDir, relativeDir string, artifacts *[]map[string]any, entries *int, depth int) error {
	if depth > platinumMaxArtifactDepth {
		return fmt.Errorf("platinum: artifact directory nesting exceeds %d levels: %s", platinumMaxArtifactDepth, relativeDir)
	}
	var listing struct {
		Entries []platinumFileInfo `json:"entries"`
	}
	err := p.call(ctx, http.MethodGet, sandboxPath+"/files/list?path="+url.QueryEscape(currentDir), nil, &listing)
	// A directory the code removed has no artifacts. Any other 404, such
	// as sandbox_not_found, means the artifacts can no longer be read.
	var apiErr *platinumAPIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound && (apiErr.Code == "not_found" || apiErr.Code == "path_not_found") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("platinum: list artifacts: %w", err)
	}
	listed := listing.Entries
	slices.SortFunc(listed, func(a, b platinumFileInfo) int { return strings.Compare(a.Name, b.Name) })
	for _, entry := range listed {
		if *entries++; *entries > platinumMaxArtifactEntries {
			return fmt.Errorf("platinum: the artifacts directory holds more than %d entries", platinumMaxArtifactEntries)
		}
		name := path.Base(entry.Name)
		if name == "." || name == ".." || name != entry.Name {
			return fmt.Errorf("platinum: invalid artifact entry name: %s", entry.Name)
		}
		remotePath := path.Join(currentDir, name)
		relativePath := path.Join(relativeDir, name)
		if entry.IsDir {
			if err := p.collectArtifacts(ctx, sandboxPath, remotePath, relativePath, artifacts, entries, depth+1); err != nil {
				return err
			}
			continue
		}
		if len(*artifacts) >= p.maxArtifacts {
			return fmt.Errorf("platinum: execution produced more than %d artifacts", p.maxArtifacts)
		}
		if entry.Size > int64(p.maxArtifactBytes) {
			return fmt.Errorf("platinum: artifact exceeds %d bytes: %s", p.maxArtifactBytes, relativePath)
		}
		ext := strings.ToLower(path.Ext(name))
		if _, ok := allowedArtifactExts[ext]; !ok {
			return fmt.Errorf("platinum: unsupported artifact type: %s", relativePath)
		}
		content, err := p.readFile(ctx, sandboxPath, remotePath, p.maxArtifactBytes)
		if err != nil {
			return fmt.Errorf("platinum: read artifact %s: %w", relativePath, err)
		}
		if len(content) > p.maxArtifactBytes {
			return fmt.Errorf("platinum: artifact exceeds %d bytes: %s", p.maxArtifactBytes, relativePath)
		}
		// The listing gives a symlink's own size, and a read follows it,
		// so a size that differs from the listing is a symlink (or a file
		// that changed after the process ended). A link to a target of
		// the same size still passes; it shows only a file of this
		// disposable sandbox, which the code could copy here itself.
		if int64(len(content)) != entry.Size {
			return fmt.Errorf("platinum: artifact symlinks and special files are not allowed: %s", relativePath)
		}
		mimeType := mime.TypeByExtension(ext)
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		*artifacts = append(*artifacts, map[string]any{
			"name":        relativePath,
			"content_b64": base64.StdEncoding.EncodeToString(content),
			"mime_type":   mimeType,
			"size":        int64(len(content)),
		})
	}
	return nil
}

// readFile reads at most limit+1 bytes of a file, so a caller can tell a
// file over its limit. A missing file, or a sandbox that is gone, is an
// error: the output files exist from the moment the process starts.
func (p *PlatinumProvider) readFile(ctx context.Context, sandboxPath, filePath string, limit int) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, platinumCallTimeout)
	defer cancel()
	query := url.Values{"path": {filePath}}
	// A ranged read transfers only what is needed; the API serves at most
	// platinumMaxRangeRead bytes that way.
	if limit < platinumMaxRangeRead {
		query.Set("offset", "0")
		query.Set("limit", strconv.Itoa(limit+1))
	}
	resp, err := p.sendRetrying(callCtx, http.MethodGet, sandboxPath+"/files?"+query.Encode(), "", "", "")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, platinumErrorFrom(resp)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	// X-Total-Bytes is the file's size: an answer that ends early must not
	// pass for the whole file.
	if total, perr := strconv.ParseInt(resp.Header.Get("X-Total-Bytes"), 10, 64); perr == nil && int64(len(data)) < min(total, int64(limit)+1) {
		return nil, fmt.Errorf("platinum: read %s: got %d of %d bytes", filePath, len(data), min(total, int64(limit)+1))
	}
	return data, nil
}

// call sends body as JSON and decodes a JSON answer into out (when
// non-nil). An HTTP error becomes a *platinumAPIError.
func (p *PlatinumProvider) call(ctx context.Context, method, apiPath string, body any, out any) error {
	return p.callTimeout(ctx, platinumCallTimeout, method, apiPath, body, out)
}

func (p *PlatinumProvider) callTimeout(ctx context.Context, timeout time.Duration, method, apiPath string, body any, out any) error {
	return p.callKeyed(ctx, timeout, method, apiPath, body, out, "")
}

// callKeyed is callTimeout with an Idempotency-Key, which makes a POST
// safe to send again.
func (p *PlatinumProvider) callKeyed(ctx context.Context, timeout time.Duration, method, apiPath string, body any, out any, key string) error {
	payload := ""
	contentType := ""
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload, contentType = string(b), "application/json"
	}
	return p.do(ctx, timeout, method, apiPath, payload, contentType, out, key)
}

func (p *PlatinumProvider) do(ctx context.Context, timeout time.Duration, method, apiPath, body, contentType string, out any, key string) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// A request that is safe to send again is sent again when its answer
	// body breaks off: for a keyed create or start, that body holds the
	// only handle on what the request made.
	resend := isIdempotent(method) || key != ""
	for attempt := 1; ; attempt++ {
		resp, err := p.sendRetrying(ctx, method, apiPath, body, contentType, key)
		if err != nil {
			return err
		}
		// Only a 2xx is a success: a 3xx that was not followed is not one.
		if resp.StatusCode >= 300 {
			err := platinumErrorFrom(resp)
			_ = resp.Body.Close()
			return err
		}
		if out == nil {
			// Only the status matters; an answer body is read only so far.
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
			return nil
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, platinumMaxAnswer+1))
		_ = resp.Body.Close()
		if err != nil {
			if resend && attempt < platinumAttempts && ctx.Err() == nil && isRetryableNetError(err) {
				sleepCtx(ctx, backoff(p.retryBackoff, platinumMaxBackoff, attempt))
				continue
			}
			return fmt.Errorf("platinum: read %s answer: %w", method, err)
		}
		if len(raw) > platinumMaxAnswer {
			return fmt.Errorf("platinum: %s answer exceeds %d bytes", method, platinumMaxAnswer)
		}
		// A complete answer that does not decode will not decode when
		// sent again.
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("platinum: decode %s answer: %w", method, err)
		}
		return nil
	}
}

// sendRetrying sends a request, and sends it again after a network error,
// 429 or 5xx when that is safe: GET, PUT and DELETE are idempotent,
// creating a directory that exists is not an error, and a POST with an
// Idempotency-Key is answered with the result of the first one. A
// Retry-After longer than the backoff is waited out; when it does not fit
// in the request's deadline, the answer is returned to the caller.
func (p *PlatinumProvider) sendRetrying(ctx context.Context, method, apiPath, body, contentType, key string) (*http.Response, error) {
	retry := isIdempotent(method) || key != "" || (method == http.MethodPost && strings.Contains(apiPath, "/files/mkdir?"))
	for attempt := 1; ; attempt++ {
		resp, err := p.send(ctx, method, apiPath, body, contentType, key)
		if !retry || attempt >= platinumAttempts || ctx.Err() != nil {
			return resp, err
		}
		delay := backoff(p.retryBackoff, platinumMaxBackoff, attempt)
		if err == nil {
			if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
				return resp, nil
			}
			delay = max(delay, platinumRetryAfter(resp))
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < delay {
				return resp, nil
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
		} else if errors.Is(err, errPlatinumRedirect) || !isRetryableNetError(err) {
			return nil, err
		}
		sleepCtx(ctx, delay)
	}
}

// platinumRetryAfter reads a Retry-After given in seconds or as an
// HTTP-date; a date in the past asks for no wait.
func platinumRetryAfter(resp *http.Response) time.Duration {
	value := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if s, err := strconv.Atoi(value); err == nil {
		// A day is longer than any request deadline, and cannot overflow.
		return time.Duration(min(max(s, 0), 86400)) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(time.Until(at), 0)
	}
	return 0
}

// send makes one authenticated request; the caller closes the body.
func (p *PlatinumProvider) send(ctx context.Context, method, apiPath, body, contentType, key string) (*http.Response, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.baseURL+apiPath, reader)
	if err != nil {
		return nil, fmt.Errorf("platinum: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+p.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ragflow-platinum")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	return p.client.Do(req)
}

func (p *PlatinumProvider) sandboxPath(sandboxID string) string {
	return "/v1/sandboxes/" + url.PathEscape(sandboxID)
}

// platinumErrorFrom reads the API's {error: message, code} answer.
func platinumErrorFrom(resp *http.Response) error {
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	apiErr := &platinumAPIError{Status: resp.StatusCode}
	apiErr.RetryAfter = platinumRetryAfter(resp)
	var body map[string]any
	if json.Unmarshal(raw, &body) == nil {
		apiErr.Code, _ = body["code"].(string)
		for _, key := range []string{"error", "message", "detail"} {
			if msg, _ := body[key].(string); msg != "" {
				apiErr.Message = msg
				break
			}
		}
	}
	if apiErr.Message == "" {
		apiErr.Message = strings.TrimSpace(string(raw))
	}
	if len(apiErr.Message) > 500 {
		apiErr.Message = apiErr.Message[:500]
	}
	// The cut can land inside a character, and a body need not be UTF-8:
	// dropping the invalid bytes ends the text on a character boundary.
	apiErr.Message = strings.ToValidUTF8(apiErr.Message, "")
	return apiErr
}

func (p *PlatinumProvider) isInitialized() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.initialized
}
