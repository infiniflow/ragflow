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

// agent37 runs each CodeExec call in its own Agent37 instance:
// CreateInstance creates it, ExecuteCode runs the shared RAGFlow wrapper
// in it with `python3` or `node`, and DestroyInstance deletes it.
//
// It speaks the Agent37 REST API (https://www.agent37.com/docs) with the
// standard library net/http client, so it adds no module dependency.
// Commands, files and output all travel through the exec endpoint. Every
// request can be sent again safely: a create carries an Idempotency-Key,
// a command carries a name, and a delete can be repeated.

package sandbox

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"path"
	"ragflow/internal/common"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

const (
	agent37ControlURL          = "https://api.agent37.com"
	agent37ExecURL             = "https://sandbox.agent37.app"
	agent37DefaultTemplate     = "agent37-base"
	agent37DefaultInstanceType = "default"
	agent37DefaultTimeout      = 30
	agent37DefaultMaxOutput    = 1 << 20
	agent37DefaultMaxArtifacts = 20
	agent37DefaultArtifactSize = 10 << 20

	// An instance whose DestroyInstance never ran sleeps after
	// agent37IdleSeconds and is deleted agent37DeleteSeconds later, the
	// shortest wait the API takes. The idle time is longer than the
	// longest run (600 s).
	agent37IdleSeconds   = 900
	agent37DeleteSeconds = 3600

	// A failed request is tried agent37Attempts times in all. No attempt
	// starts later than agent37RetryWindow after the first, so that an
	// address that does not answer fails after about 30 s.
	agent37Attempts      = 5
	agent37RetryWindow   = 30 * time.Second
	agent37RetryBackoff  = 500 * time.Millisecond
	agent37MaxBackoff    = 3 * time.Second
	agent37StartPoll     = time.Second
	agent37StartTimeout  = 5 * time.Minute
	agent37CreateTimeout = 2 * time.Minute
	// ManagerClient allows a delete 10 s, so one stalled attempt must
	// leave time for the next.
	agent37DeleteTimeout  = 4 * time.Second
	agent37CleanupTimeout = 30 * time.Second

	// A run that ignores SIGTERM gets SIGKILL agent37KillGrace seconds
	// after its timeout.
	agent37KillGrace = 5
	agent37ExecGrace = 30 * time.Second
	// A status request, a write or a read takes a second or two. One that
	// stalls is sent again, so this must be shorter than agent37RetryWindow.
	agent37CommandTimeout = 20 * time.Second

	// Linux limits one command argument to 128 KiB, and the exec endpoint
	// answers with at most 512 KB per stream. Both chunks are sizes before
	// base64, which adds a third.
	agent37WriteChunk = 64 << 10
	agent37ReadChunk  = 300 << 10
	// Results are read in chunks, this many at a time.
	agent37ParallelReads = 4
	// agent37MaxAnswer bounds an answer before it is decoded: two full
	// output streams with every byte escaped, and the JSON around them.
	agent37MaxAnswer = 8 << 20
	// agent37MaxListing is the size of the largest artifact listing, before
	// base64.
	agent37MaxListing = 200000
)

// agent37WriteScript appends to the script file: $1 is the working
// directory, $2 the file name, $3 the content in base64.
const agent37WriteScript = `mkdir -p "$1/artifacts" && printf %s "$3" | base64 -d >>"$1/$2"`

// agent37RunScript runs file $2 in directory $1 with interpreter $3 and a
// time limit of $4 seconds, and SIGKILL $5 seconds later. Output goes to
// files, so it is complete at any size, and a child process that keeps the
// output open cannot hold the call. The mkdir refuses a second run of the
// same file. It answers one line, "<exit code> <milliseconds> <stdout
// bytes> <stderr bytes>", and then at most $6 bytes of the artifact listing
// in base64: a "<type> <bytes> <path>" record for the directory itself and
// each entry, every record ending in NUL. The time comes from /proc/uptime,
// because it never jumps and because %3N of date is wrong on Ubuntu 26.04.
const agent37RunScript = `clock() { read -r up rest </proc/uptime; echo $((${up%.*} * 1000 + 1${up#*.} * 10 - 1000)); }
cd "$1" || exit 1
for tool in "$3" timeout stat find head dd base64; do
  command -v "$tool" >/dev/null 2>&1 || { echo "the template has no $tool command" >&2; exit 1; }
done
{ find artifacts -printf '' && dd if=/dev/null iflag=nofollow status=none; } 2>/dev/null ||
  { echo "the template needs GNU coreutils and findutils" >&2; exit 1; }
mkdir "$1.started" && start=$(clock) || exit 1
timeout -k "$5" "$4" "$3" "$2" </dev/null >"$1.out" 2>"$1.err"
code=$?
echo "$code $(($(clock) - start)) $(stat -c %s "$1.out") $(stat -c %s "$1.err")"
mkdir -p artifacts
find artifacts -ignore_readdir_race -printf '%y %s %P\0' >"$1.list" || { echo "cannot list the artifacts directory" >&2; exit 1; }
head -c "$6" "$1.list" | base64 -w0`

// agent37ReadScript answers $3 bytes of file $1 from offset $2 in base64.
// It answers nothing when the file itself is a symlink. Links in the
// directories above it are followed.
const agent37ReadScript = `dd if="$1" iflag=nofollow,skip_bytes,count_bytes,fullblock bs=64K skip="$2" count="$3" status=none | base64 -w0`

// Agent37Provider executes code in disposable Agent37 instances. It keeps
// no record of them: every call names its instance, and a DestroyInstance
// that failed can simply be called again.
type Agent37Provider struct {
	client           *http.Client
	controlURL       string
	execURL          string
	apiKey           string
	template         string
	instanceType     string
	allowInternet    bool
	timeoutSec       int
	maxOutputBytes   int
	maxArtifacts     int
	maxArtifactBytes int

	startPoll      time.Duration
	retryBackoff   time.Duration
	retryWindow    time.Duration
	deleteTimeout  time.Duration
	commandTimeout time.Duration
}

// agent37APIError is an error answered by the Agent37 API. Code is the
// API's stable error code, such as "insufficient_balance".
type agent37APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *agent37APIError) Error() string {
	return strings.TrimSpace(fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Message))
}

// errAgent37Answer marks a successful answer that cannot be used. The
// same request would get it again.
var errAgent37Answer = errors.New("unexpected answer")

// errAgent37Lost marks a failed request that may have taken effect: at
// least one attempt was sent, and the API did not answer it.
var errAgent37Lost = errors.New("an attempt got no answer")

func newAgent37ProviderFromEnv() *Agent37Provider {
	return newAgent37ProviderFromConfig(map[string]any{
		"api_key":        common.GetEnv(common.EnvAgent37APIKey),
		"template":       common.GetEnv(common.EnvAgent37Template),
		"instance_type":  common.GetEnv(common.EnvAgent37InstanceType),
		"timeout":        common.GetEnv(common.EnvAgent37Timeout),
		"allow_internet": common.GetEnv(common.EnvAgent37AllowInternet),
	})
}

func newAgent37ProviderFromConfig(cfg map[string]any) *Agent37Provider {
	text := func(key, fallback string) string {
		if v := strings.TrimSpace(configString(cfg, key)); v != "" {
			return v
		}
		return fallback
	}
	return &Agent37Provider{
		controlURL:   agent37ControlURL,
		execURL:      agent37ExecURL,
		apiKey:       text("api_key", ""),
		template:     text("template", agent37DefaultTemplate),
		instanceType: text("instance_type", agent37DefaultInstanceType),
		// Outbound network is opt-in, as for the other cloud providers.
		allowInternet:    strings.EqualFold(text("allow_internet", ""), "true"),
		timeoutSec:       configInt(cfg, "timeout", agent37DefaultTimeout),
		maxOutputBytes:   configInt(cfg, "max_output_bytes", agent37DefaultMaxOutput),
		maxArtifacts:     configInt(cfg, "max_artifacts", agent37DefaultMaxArtifacts),
		maxArtifactBytes: configInt(cfg, "max_artifact_bytes", agent37DefaultArtifactSize),
		startPoll:        agent37StartPoll,
		retryBackoff:     agent37RetryBackoff,
		retryWindow:      agent37RetryWindow,
		deleteTimeout:    agent37DeleteTimeout,
		commandTimeout:   agent37CommandTimeout,
	}
}

// validate is the one rule for a configuration. ValidateConfig applies it
// when an admin saves, Initialize when the provider is built.
func (p *Agent37Provider) validate() error {
	if p.apiKey == "" {
		return errors.New("API key is required")
	}
	if p.instanceType != "default" && p.instanceType != "vm" {
		return fmt.Errorf("instance type must be default or vm, not %q", p.instanceType)
	}
	if _, err := validateTimeout(p.timeoutSec); err != nil {
		return err
	}
	if p.maxOutputBytes <= 0 || p.maxArtifactBytes <= 0 || p.maxArtifacts < 0 {
		return errors.New("size limits must be positive, and max_artifacts non-negative")
	}
	return nil
}

// ProviderType returns ProviderAgent37.
func (p *Agent37Provider) ProviderType() ProviderType { return ProviderAgent37 }

// SupportedLanguages returns the languages of the default template.
func (p *Agent37Provider) SupportedLanguages() []string { return []string{"python", "javascript"} }

// Initialize checks the configuration and builds the HTTP client.
func (p *Agent37Provider) Initialize(context.Context) error {
	if err := p.validate(); err != nil {
		return fmt.Errorf("agent37: %w", err)
	}
	// A redirect is an error: following it would hand the API key or the
	// code to another address.
	p.client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return nil
}

func (p *Agent37Provider) ready(inst *SandboxInstance) error {
	if p.client == nil {
		return errors.New("agent37: provider not initialized")
	}
	if inst == nil || inst.InstanceID == "" {
		return errors.New("agent37: instance id required")
	}
	return nil
}

// HealthCheck probes the Agent37 API with the configured key.
func (p *Agent37Provider) HealthCheck(ctx context.Context) error {
	if p.client == nil {
		return errors.New("agent37: provider not initialized")
	}
	if err := p.control(ctx, p.commandTimeout, http.MethodGet, "/v1/templates", "", nil, nil); err != nil {
		return fmt.Errorf("agent37: health check: %w", err)
	}
	return nil
}

type agent37Instance struct {
	ID     string `json:"id"`
	Status string `json:"status"`
}

// CreateInstance creates an instance and waits until it runs. One that
// does not get there is deleted.
func (p *Agent37Provider) CreateInstance(ctx context.Context, template string) (*SandboxInstance, error) {
	if p.client == nil {
		return nil, errors.New("agent37: provider not initialized")
	}
	language := normalizeLanguage(template)
	if language == "" {
		return nil, fmt.Errorf("agent37: unsupported language %q", template)
	}
	network := "deny-all"
	if p.allowInternet {
		network = "allow-all"
	}
	key := uuid.NewString()
	body := map[string]any{
		"template":             p.template,
		"type":                 p.instanceType,
		"network":              network,
		"metadata":             map[string]string{"created-by": "ragflow"},
		"auto_sleep":           true,
		"idle_timeout_seconds": agent37IdleSeconds,
		"auto_delete_seconds":  agent37DeleteSeconds,
	}
	create := func(ctx context.Context, attemptTimeout time.Duration) (inst agent37Instance, err error) {
		err = p.control(ctx, attemptTimeout, http.MethodPost, "/v1/instances", key, body, &inst)
		if err == nil && inst.ID == "" {
			err = fmt.Errorf("%w: no instance id (%w)", errAgent37Answer, errAgent37Lost)
		}
		return inst, err
	}
	created, err := create(ctx, agent37CreateTimeout)
	if err != nil {
		if errors.Is(err, errAgent37Lost) {
			// The API may have created an instance and its answer got lost.
			// The same key brings back the id, so that it can be deleted.
			replayCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agent37CleanupTimeout)
			defer cancel()
			if lost, replayErr := create(replayCtx, agent37CleanupTimeout); replayErr == nil {
				p.discard(ctx, lost.ID)
			} else {
				common.Warn("agent37: a sandbox may be left after a failed create, and is then deleted automatically", agent37LogError(replayErr))
			}
		}
		return nil, fmt.Errorf("agent37: create instance: %w", err)
	}
	if err := p.waitRunning(ctx, created); err != nil {
		p.discard(ctx, created.ID)
		return nil, fmt.Errorf("agent37: start instance %s: %w", created.ID, err)
	}
	return &SandboxInstance{
		InstanceID: created.ID,
		Provider:   ProviderAgent37,
		Status:     "running",
		Metadata: map[string]any{
			"language":      language,
			"template":      p.template,
			"instance_type": p.instanceType,
		},
	}, nil
}

func (p *Agent37Provider) waitRunning(ctx context.Context, inst agent37Instance) error {
	ctx, cancel := context.WithTimeout(ctx, agent37StartTimeout)
	defer cancel()
	for inst.Status != "running" {
		if inst.Status != "provisioning" && inst.Status != "starting" {
			return fmt.Errorf("its status is %q", inst.Status)
		}
		sleepCtx(ctx, p.startPoll)
		if err := p.control(ctx, p.commandTimeout, http.MethodGet, agent37InstancePath(inst.ID), "", nil, &inst); err != nil {
			return err
		}
	}
	return nil
}

// ExecuteCode runs the shared RAGFlow wrapper in a new working directory
// of the instance.
func (p *Agent37Provider) ExecuteCode(
	ctx context.Context,
	inst *SandboxInstance,
	code, language string,
	timeoutSec int,
	args map[string]any,
) (*ExecutionResult, error) {
	if err := p.ready(inst); err != nil {
		return nil, err
	}
	lang := normalizeLanguage(language)
	if lang == "" {
		return nil, fmt.Errorf("agent37: unsupported language %q", language)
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
	scriptName, script, interpreter := "main.py", BuildPythonWrapper(code, argsJSON), "python3"
	if lang == "nodejs" {
		scriptName, script, interpreter = "main.js", BuildJavaScriptWrapper(code, argsJSON), "node"
	}

	workDir := "/tmp/ragflow-codeexec-" + uuid.NewString()
	for chunk := range slices.Chunk([]byte(script), agent37WriteChunk) {
		if _, err := p.exec(ctx, inst.InstanceID, 0, agent37WriteScript, workDir, scriptName, base64.StdEncoding.EncodeToString(chunk)); err != nil {
			return nil, fmt.Errorf("agent37: write script: %w", err)
		}
	}
	answer, err := p.exec(ctx, inst.InstanceID, timeout+agent37KillGrace, agent37RunScript, workDir, scriptName, interpreter,
		strconv.Itoa(timeout), strconv.Itoa(agent37KillGrace), strconv.Itoa(agent37MaxListing))
	if err != nil {
		return nil, fmt.Errorf("agent37: execute code: %w", err)
	}
	report, listing, _ := strings.Cut(answer, "\n")
	var exitCode int
	var elapsedMS, stdoutSize, stderrSize int64
	if _, err := fmt.Sscanf(report, "%d %d %d %d", &exitCode, &elapsedMS, &stdoutSize, &stderrSize); err != nil || stdoutSize < 0 || stderrSize < 0 {
		return nil, errors.New("agent37: the run ended without a readable result")
	}
	// timeout exits 124, or 137 after SIGKILL. Code can exit with the same
	// status by itself, before its time is up.
	if (exitCode == 124 || exitCode == 137) && elapsedMS >= int64(timeout)*1000 {
		return nil, fmt.Errorf("agent37: execution timed out after %d seconds", timeout)
	}
	limit := int64(p.maxOutputBytes)
	if stdoutSize > limit || stderrSize > limit || stdoutSize+stderrSize > limit {
		return nil, fmt.Errorf("agent37: execution output exceeded %d bytes", p.maxOutputBytes)
	}
	artifactDir := path.Join(workDir, "artifacts")
	files, err := p.listArtifacts(artifactDir, listing)
	if err != nil {
		return nil, fmt.Errorf("agent37: %w", err)
	}
	files = append(files, agent37File{workDir + ".out", stdoutSize}, agent37File{workDir + ".err", stderrSize})
	contents, err := p.readFiles(ctx, inst.InstanceID, files)
	if err != nil {
		return nil, fmt.Errorf("agent37: %w", err)
	}
	count := len(files) - 2
	artifacts := make([]map[string]any, count)
	for i, f := range files[:count] {
		mimeType := mime.TypeByExtension(strings.ToLower(path.Ext(f.path)))
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		artifacts[i] = map[string]any{
			"name":        strings.TrimPrefix(f.path, artifactDir+"/"),
			"content_b64": base64.StdEncoding.EncodeToString(contents[i]),
			"mime_type":   mimeType,
			"size":        f.size,
		}
		contents[i] = nil // only the base64 is needed from here
	}
	cleaned, structured := ExtractStructuredResult(string(contents[count]))
	return &ExecutionResult{
		Stdout:        cleaned,
		Stderr:        string(contents[count+1]),
		ExitCode:      exitCode,
		ExecutionTime: float64(elapsedMS) / 1000,
		Metadata: map[string]any{
			"instance_id":       inst.InstanceID,
			"language":          lang,
			"script_path":       path.Join(workDir, scriptName),
			"remote_work_dir":   workDir,
			"timeout":           timeout,
			"structured_result": structured,
			"artifacts":         artifacts,
		},
	}, nil
}

// DestroyInstance deletes the instance. One that is already gone counts
// as deleted.
func (p *Agent37Provider) DestroyInstance(ctx context.Context, inst *SandboxInstance) error {
	if err := p.ready(inst); err != nil {
		return err
	}
	if err := p.deleteInstance(ctx, inst.InstanceID); err != nil {
		return fmt.Errorf("agent37: delete instance %s: %w", inst.InstanceID, err)
	}
	return nil
}

// deleteInstance logs a failure with the instance id, because ManagerClient
// drops the error of a delete.
func (p *Agent37Provider) deleteInstance(ctx context.Context, id string) error {
	err := p.control(ctx, p.deleteTimeout, http.MethodDelete, agent37InstancePath(id), "", nil, nil)
	var apiErr *agent37APIError
	if err == nil || errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return nil
	}
	common.Warn("agent37: could not delete an instance", zap.String("instance_id", id), agent37LogError(err))
	return err
}

// agent37LogError leaves the API's message text out of the log, as the
// connection probe does. The status and the code name the cause.
func agent37LogError(err error) zap.Field {
	var apiErr *agent37APIError
	if errors.As(err, &apiErr) {
		return zap.String("error", fmt.Sprintf("HTTP %d %s", apiErr.Status, common.TruncateRunes(apiErr.Code, 100)))
	}
	return zap.Error(err)
}

// discard deletes an instance the caller never gets, also after ctx ended.
func (p *Agent37Provider) discard(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), agent37CleanupTimeout)
	defer cancel()
	_ = p.deleteInstance(ctx, id)
}

// agent37File is a file in the instance and its size when the run ended.
type agent37File struct {
	path string
	size int64
}

// listArtifacts returns the files of a listing, sorted by name. The listing
// comes from the machine that ran the code, so nothing in it is trusted.
func (p *Agent37Provider) listArtifacts(dir, listing string) ([]agent37File, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(listing))
	if err != nil || len(raw) == 0 {
		return nil, errors.New("could not list the artifacts directory")
	}
	if len(raw) >= agent37MaxListing || raw[len(raw)-1] != 0 {
		return nil, errors.New("the artifacts directory has too many entries")
	}
	var files []agent37File
	for _, record := range strings.Split(string(raw[:len(raw)-1]), "\x00") {
		kind, rest, _ := strings.Cut(record, " ")
		sizeText, name, _ := strings.Cut(rest, " ")
		if kind == "d" {
			continue
		}
		if kind != "f" {
			return nil, fmt.Errorf("artifact symlinks and special files are not allowed: %s", name)
		}
		size, err := strconv.ParseInt(sizeText, 10, 64)
		if err != nil || size < 0 || !fs.ValidPath(name) {
			return nil, fmt.Errorf("invalid artifact entry: %q", name)
		}
		if size > int64(p.maxArtifactBytes) {
			return nil, fmt.Errorf("artifact exceeds %d bytes: %s", p.maxArtifactBytes, name)
		}
		if _, ok := allowedArtifactExts[strings.ToLower(path.Ext(name))]; !ok {
			return nil, fmt.Errorf("unsupported artifact type: %s", name)
		}
		files = append(files, agent37File{path.Join(dir, name), size})
	}
	if len(files) > p.maxArtifacts {
		return nil, fmt.Errorf("execution produced more than %d artifacts", p.maxArtifacts)
	}
	slices.SortFunc(files, func(a, b agent37File) int { return strings.Compare(a.path, b.path) })
	return files, nil
}

// readFiles returns the content of each file. It reads several chunks at a
// time. After the first error it allocates and reads nothing more.
func (p *Agent37Provider) readFiles(ctx context.Context, id string, files []agent37File) ([][]byte, error) {
	group, ctx := errgroup.WithContext(ctx)
	group.SetLimit(agent37ParallelReads)
	contents := make([][]byte, len(files))
	for i, f := range files {
		if ctx.Err() != nil {
			break
		}
		contents[i] = make([]byte, f.size)
		for offset := int64(0); offset < f.size && ctx.Err() == nil; offset += agent37ReadChunk {
			target := contents[i][offset:min(offset+agent37ReadChunk, f.size)]
			group.Go(func() error {
				if err := p.readChunk(ctx, id, f.path, offset, target); err != nil {
					return fmt.Errorf("read %s: %w", path.Base(f.path), err)
				}
				return nil
			})
		}
	}
	// Wait cancels ctx, so this is read before it.
	stopped := ctx.Err()
	if err := group.Wait(); err != nil {
		return nil, err
	}
	if stopped != nil {
		return nil, stopped
	}
	return contents, nil
}

// readChunk fills target from offset, and fails when the file is shorter.
func (p *Agent37Provider) readChunk(ctx context.Context, id, name string, offset int64, target []byte) error {
	answer, err := p.exec(ctx, id, 0, agent37ReadScript, name, strconv.FormatInt(offset, 10), strconv.Itoa(len(target)))
	if err != nil {
		return err
	}
	chunk, err := base64.StdEncoding.DecodeString(strings.TrimSpace(answer))
	if err != nil || len(chunk) != len(target) {
		return fmt.Errorf("got %d of %d bytes at offset %d", len(chunk), len(target), offset)
	}
	copy(target, chunk)
	return nil
}

// exec runs a shell script with positional arguments and returns its
// stdout. seconds is how long a run may take, or 0 for a short command. The
// name makes it safe to send the request again after a lost connection: the
// API answers with the first run's result instead of running it twice.
func (p *Agent37Provider) exec(ctx context.Context, id string, seconds int, script string, args ...string) (string, error) {
	r := agent37Request{
		method:  http.MethodPost,
		url:     p.execURL + agent37InstancePath(id) + "/exec",
		headers: map[string]string{"X-Agent37-Key": p.apiKey},
		body:    map[string]any{"command": agent37Command(script, args...), "name": uuid.NewString()},
		attempt: p.commandTimeout,
		window:  p.retryWindow,
	}
	if seconds > 0 {
		// A connection can get lost at any time of a long run, so the run
		// may be asked for again until its own time is over.
		r.attempt = time.Duration(seconds)*time.Second + agent37ExecGrace
		r.window = r.attempt
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.attempt)
		defer cancel()
	}
	var answer struct {
		ExitCode  *int   `json:"exit_code"`
		Stdout    string `json:"stdout"`
		Stderr    string `json:"stderr"`
		Truncated bool   `json:"truncated"`
	}
	if err := p.call(ctx, r, &answer); err != nil {
		return "", err
	}
	if answer.ExitCode == nil || answer.Truncated {
		return "", fmt.Errorf("%w: incomplete command result", errAgent37Answer)
	}
	if *answer.ExitCode != 0 {
		return "", fmt.Errorf("exit %d: %s", *answer.ExitCode, common.TruncateRunes(strings.TrimSpace(answer.Stderr), 500))
	}
	return answer.Stdout, nil
}

// agent37Command is a script with its positional arguments set.
func agent37Command(script string, args ...string) string {
	command := "set --"
	for _, arg := range args {
		command += " " + shq(arg)
	}
	return command + "\n" + script
}

// control sends a request to the API that manages instances.
func (p *Agent37Provider) control(ctx context.Context, attemptTimeout time.Duration, method, apiPath, idempotencyKey string, body, out any) error {
	headers := map[string]string{"Authorization": "Bearer " + p.apiKey}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}
	return p.call(ctx, agent37Request{method, p.controlURL + apiPath, headers, body, attemptTimeout, p.retryWindow}, out)
}

// agent37Request is a request that is safe to send more than once.
type agent37Request struct {
	method, url string
	headers     map[string]string
	body        any
	attempt     time.Duration // how long one attempt may take
	window      time.Duration // how long after the first attempt another may start
}

// call sends a request until it gets a final answer or its attempts are
// used up.
func (p *Agent37Provider) call(ctx context.Context, r agent37Request, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	var payload []byte
	if r.body != nil {
		var err error
		if payload, err = json.Marshal(r.body); err != nil {
			return err
		}
	}
	start, lost := time.Now(), false
	for attempt := 1; ; attempt++ {
		sent, err := p.send(ctx, r, payload, out)
		if err == nil {
			return nil
		}
		lost = lost || sent && agent37Unanswered(err)
		wait := backoff(p.retryBackoff, agent37MaxBackoff, attempt)
		final := attempt == agent37Attempts || !agent37Transient(err) || time.Since(start)+wait > r.window
		if !final {
			sleepCtx(ctx, wait)
		}
		if final || ctx.Err() != nil {
			if lost {
				err = fmt.Errorf("%w (%w)", err, errAgent37Lost)
			}
			return err
		}
	}
}

// agent37Unanswered reports whether a failed attempt got no answer from the
// API itself. A 5xx without an error code comes from a proxy before it.
func agent37Unanswered(err error) bool {
	var apiErr *agent37APIError
	return !errors.As(err, &apiErr) || apiErr.Code == "" && apiErr.Status >= 500
}

// agent37Transient reports whether the same request may succeed later: it
// got no answer, or the API asks for a retry.
func agent37Transient(err error) bool {
	var apiErr *agent37APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusTooManyRequests || apiErr.Status >= 500 || apiErr.Code == "try_again"
	}
	return !errors.Is(err, errAgent37Answer)
}

// send makes one attempt. sent is false when there was no connection to
// send it on.
func (p *Agent37Provider) send(ctx context.Context, r agent37Request, payload []byte, out any) (sent bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, r.attempt)
	defer cancel()
	var connected atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { connected.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, bytes.NewReader(payload))
	if err != nil {
		return false, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ragflow-agent37")
	for name, value := range r.headers {
		req.Header.Set(name, value)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return connected.Load(), err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, agent37MaxAnswer+1))
	if err != nil {
		return true, fmt.Errorf("read answer: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return true, agent37ErrorFrom(resp.StatusCode, raw)
	}
	if len(raw) > agent37MaxAnswer {
		return true, fmt.Errorf("%w: more than %d bytes", errAgent37Answer, agent37MaxAnswer)
	}
	if out == nil {
		return true, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return true, fmt.Errorf("%w: %w", errAgent37Answer, err)
	}
	return true, nil
}

// agent37ErrorFrom reads both error shapes of the API: {"error": {"code",
// "message"}}, and {"error": "code"} for a request that did not reach the
// instance.
func agent37ErrorFrom(status int, raw []byte) error {
	apiErr := &agent37APIError{Status: status, Message: http.StatusText(status)}
	var body struct {
		Error json.RawMessage `json:"error"`
	}
	if json.Unmarshal(raw, &body) != nil || json.Unmarshal(body.Error, &apiErr.Code) == nil {
		return apiErr
	}
	var detail struct{ Code, Message string }
	if json.Unmarshal(body.Error, &detail) == nil && detail.Code != "" {
		apiErr.Code, apiErr.Message = detail.Code, common.TruncateRunes(detail.Message, 500)
	}
	return apiErr
}

func agent37InstancePath(id string) string { return "/v1/instances/" + url.PathEscape(id) }
