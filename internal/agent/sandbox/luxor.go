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

// Luxor runs code in disposable microVMs using go.luxor.ai/sandbox.

package sandbox

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path"
	"ragflow/internal/common"
	"slices"
	"strings"
	"sync"
	"time"

	luxorsdk "go.luxor.ai/sandbox"
)

const (
	luxorDefaultTimeout       = 30 * time.Second
	luxorDefaultMaxLifetime   = time.Hour
	luxorMaxArtifactDepth     = 16
	luxorDefaultMaxOutput     = 1 << 20
	luxorDefaultMaxArtifacts  = 20
	luxorDefaultArtifactBytes = 10 << 20
)

// luxorDefaultBaseURL is used when RAGFlow selects no custom endpoint.
var luxorDefaultBaseURL = "https://api.luxor.ai"

type luxorInstance struct {
	session       *luxorsdk.Session
	remoteWorkDir string
	closeExpiry   *time.Timer
}

// LuxorProvider runs Python and JavaScript in Luxor microVMs.
type LuxorProvider struct {
	client           *luxorsdk.Client
	apiKey           string
	baseURL          string
	image            string
	allowOutbound    bool
	timeout          time.Duration
	maxLifetime      time.Duration
	cpuCores         int
	memoryMB         int
	diskSizeGB       int
	maxOutputBytes   int
	maxArtifacts     int
	maxArtifactBytes int

	mu          sync.Mutex
	initialized bool
	instancesMu sync.Mutex
	instances   map[string]luxorInstance
}

// newLuxorProviderFromEnv loads the environment configuration.
func newLuxorProviderFromEnv() *LuxorProvider {
	return newLuxorProviderFromConfig(luxorConfigFromEnv())
}

// luxorConfigFromEnv maps environment settings to the admin configuration schema.
func luxorConfigFromEnv() map[string]any {
	apiKey, set := os.LookupEnv(common.EnvLuxorAPIKey)
	apiKey = strings.TrimSpace(apiKey)
	// Other Luxor products also use LUXOR_API_KEY. An explicit blank disables fallback.
	if !set || (apiKey != "" && !strings.HasPrefix(apiKey, "lx_") && !strings.HasPrefix(apiKey, "tk_")) {
		apiKey = strings.TrimSpace(common.GetEnv(common.EnvTenkiAPIKey))
	}
	cfg := map[string]any{"api_key": apiKey}
	for key, names := range map[string][2]string{
		"base_url":       {common.EnvLuxorAPIURL, common.EnvTenkiAPIURL},
		"image":          {common.EnvLuxorImage, common.EnvTenkiImage},
		"timeout":        {common.EnvLuxorTimeout, common.EnvTenkiTimeout},
		"allow_outbound": {common.EnvLuxorAllowOutbound, common.EnvTenkiAllowOutbound},
	} {
		value, set := os.LookupEnv(names[0])
		if !set {
			value = common.GetEnv(names[1])
		}
		cfg[key] = value
	}
	return cfg
}

// newLuxorProviderFromConfig loads admin or environment settings.
func newLuxorProviderFromConfig(cfg map[string]any) *LuxorProvider {
	p := &LuxorProvider{
		apiKey:  configString(cfg, "api_key"),
		baseURL: configString(cfg, "base_url"),
		image:   configString(cfg, "image"),
		// Outbound network access is opt-in.
		allowOutbound:    configString(cfg, "allow_outbound") == "true",
		timeout:          time.Duration(configInt(cfg, "timeout", int(luxorDefaultTimeout/time.Second))) * time.Second,
		maxLifetime:      time.Duration(configInt(cfg, "max_lifetime", int(luxorDefaultMaxLifetime/time.Second))) * time.Second,
		cpuCores:         configInt(cfg, "cpu_cores", 0),
		memoryMB:         configInt(cfg, "memory_mb", 0),
		diskSizeGB:       configInt(cfg, "disk_size_gb", 0),
		maxOutputBytes:   configInt(cfg, "max_output_bytes", luxorDefaultMaxOutput),
		maxArtifacts:     configInt(cfg, "max_artifacts", luxorDefaultMaxArtifacts),
		maxArtifactBytes: configInt(cfg, "max_artifact_bytes", luxorDefaultArtifactBytes),
		instances:        make(map[string]luxorInstance),
	}
	return p
}

// ProviderType returns ProviderLuxor.
func (p *LuxorProvider) ProviderType() ProviderType { return ProviderLuxor }

// Initialize validates credentials before registering the Luxor SDK client.
func (p *LuxorProvider) Initialize(ctx context.Context) error {
	apiKey := p.apiKey
	if apiKey == "" {
		apiKey = configString(luxorConfigFromEnv(), "api_key")
	}
	if apiKey == "" {
		return errors.New("luxor: API key is required (set it in Admin > Sandbox Settings or LUXOR_API_KEY)")
	}
	baseURL := strings.TrimSpace(p.baseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(configString(luxorConfigFromEnv(), "base_url"))
	}
	if _, set := os.LookupEnv(common.EnvLuxorAPIURL); baseURL == "" && !set {
		baseURL = strings.TrimSpace(common.GetEnv(luxorsdk.EnvAPIEndpoint))
	}
	// Pin the destination so SDK environment defaults cannot redirect the configured key.
	if baseURL == "" {
		baseURL = luxorDefaultBaseURL
	}
	opts := []luxorsdk.Option{luxorsdk.WithAuthToken(apiKey), luxorsdk.WithBaseURL(baseURL)}
	if p.timeout > 0 {
		opts = append(opts, luxorsdk.WithHTTPTimeout(p.timeout))
	}
	c, err := luxorsdk.New(opts...)
	if err != nil {
		return fmt.Errorf("luxor: build client: %w", err)
	}
	p.client = c
	p.mu.Lock()
	p.initialized = true
	p.mu.Unlock()
	return nil
}

// SupportedLanguages lists the runtimes in the default Luxor image.
func (p *LuxorProvider) SupportedLanguages() []string {
	return []string{"python", "javascript"}
}

// CreateInstance uses template as the language hint and image as the Luxor base image.
func (p *LuxorProvider) CreateInstance(ctx context.Context, template string) (*SandboxInstance, error) {
	if !p.isInitialized() {
		return nil, fmt.Errorf("luxor: provider not initialized")
	}
	lang := normalizeLanguage(template)
	if lang == "" {
		return nil, fmt.Errorf("luxor: unsupported language %q", template)
	}
	opts := []luxorsdk.CreateOption{
		luxorsdk.WithoutStorageDefaults(),
		luxorsdk.WithoutTailnet(),
		luxorsdk.WithAllowOutbound(p.allowOutbound),
		luxorsdk.WithMaxDuration(p.maxLifetime),
		luxorsdk.WithWaitTimeout(p.timeout),
		luxorsdk.WithMetadata(map[string]string{"source": "ragflow"}),
	}
	if p.cpuCores > 0 {
		opts = append(opts, luxorsdk.WithCPUCores(int32(p.cpuCores)))
	}
	if p.memoryMB > 0 {
		opts = append(opts, luxorsdk.WithMemoryMB(int32(p.memoryMB)))
	}
	if p.diskSizeGB > 0 {
		opts = append(opts, luxorsdk.WithDiskSizeGB(p.diskSizeGB))
	}
	if p.image != "" {
		opts = append(opts, luxorsdk.WithImage(p.image))
	}
	sess, err := p.client.Create(ctx, opts...)
	if err != nil {
		var waitErr *luxorsdk.WaitReadyFailedError
		if errors.As(err, &waitErr) && waitErr.Session != nil {
			closeLuxorSession(ctx, waitErr.Session)
		}
		return nil, fmt.Errorf("luxor: Create: %w", err)
	}
	remoteWorkDir := luxorWorkspacePath(sess.ID)
	if err := sess.Mkdir(ctx, path.Join(remoteWorkDir, "artifacts")); err != nil {
		closeLuxorSession(ctx, sess)
		return nil, fmt.Errorf("luxor: create workspace: %w", err)
	}
	instanceID := sess.ID
	p.instancesMu.Lock()
	p.instances[instanceID] = luxorInstance{session: sess, remoteWorkDir: remoteWorkDir}
	p.instancesMu.Unlock()
	return &SandboxInstance{
		InstanceID: instanceID,
		Provider:   ProviderLuxor,
		Status:     "running",
		Metadata: map[string]any{
			"language":        lang,
			"image":           p.image,
			"remote_work_dir": remoteWorkDir,
			"max_lifetime":    p.maxLifetime.String(),
			"timeout":         p.timeout.String(),
		},
	}, nil
}

// ExecuteCode runs Python or JavaScript and extracts its structured result and artifacts.
func (p *LuxorProvider) ExecuteCode(
	ctx context.Context,
	inst *SandboxInstance,
	code, language string,
	timeoutSec int,
	args map[string]any,
) (*ExecutionResult, error) {
	if !p.isInitialized() {
		return nil, fmt.Errorf("luxor: provider not initialized")
	}
	if inst == nil || inst.InstanceID == "" {
		return nil, fmt.Errorf("luxor: instance id required")
	}
	lang := normalizeLanguage(language)
	if lang == "" {
		return nil, fmt.Errorf("luxor: unsupported language %q", language)
	}
	if timeoutSec == 0 {
		timeoutSec = int(p.timeout.Seconds())
	}
	timeout, err := validateTimeout(timeoutSec)
	if err != nil {
		return nil, err
	}
	timeout = min(timeout, int(p.timeout.Seconds()))

	argsJSON, err := argsToJSON(args)
	if err != nil {
		return nil, err
	}
	var wrapped, cmd string
	var runArgs []string
	if lang == "python" {
		cmd = "python3"
		wrapped = BuildPythonWrapper(code, argsJSON)
		runArgs = []string{"-c", wrapped}
	} else {
		cmd = "node"
		wrapped = BuildJavaScriptWrapper(code, argsJSON)
		runArgs = []string{"-e", wrapped}
	}

	p.instancesMu.Lock()
	instance, ok := p.instances[inst.InstanceID]
	p.instancesMu.Unlock()
	if !ok || instance.session == nil || instance.closeExpiry != nil {
		return nil, fmt.Errorf("luxor: unknown instance %q", inst.InstanceID)
	}
	sess := instance.session

	runTimeout := time.Duration(timeout) * time.Second
	start := time.Now()
	res, err := sess.Command(append([]string{cmd}, runArgs...), luxorsdk.RunOptions{
		Dir:            instance.remoteWorkDir,
		Timeout:        &runTimeout,
		MaxOutputBytes: max(p.maxOutputBytes, 0),
	}).Exec(ctx)
	if err != nil {
		// Do not include runArgs: they contain customer code and arguments.
		return nil, fmt.Errorf("luxor: exec %s: %w", cmd, err)
	}
	if outputErr := validateLuxorOutputSize(res, p.maxOutputBytes); outputErr != nil {
		return nil, outputErr
	}
	result := buildLuxorExecutionResult(res, lang, start)
	artifacts, artifactErr := p.collectArtifacts(ctx, sess, path.Join(instance.remoteWorkDir, "artifacts"), 0)
	if err := attachLuxorArtifacts(result, res.Status, artifacts, artifactErr); err != nil {
		return nil, err
	}
	result.Metadata["remote_work_dir"] = instance.remoteWorkDir
	result.Metadata["timeout"] = timeout
	return result, nil
}

// buildLuxorExecutionResult preserves partial output and maps timeouts to exit 124.
func buildLuxorExecutionResult(r *luxorsdk.Result, lang string, start time.Time) *ExecutionResult {
	stdout, structured := ExtractStructuredResult(string(r.Stdout))
	exitCode := int(r.ExitCode)
	if r.Status == luxorsdk.CommandStatusTimedOut {
		exitCode = 124
	}
	return &ExecutionResult{
		Stdout:        stdout,
		Stderr:        string(r.Stderr),
		ExitCode:      exitCode,
		ExecutionTime: time.Since(start).Seconds(),
		Metadata: map[string]any{
			"language":          lang,
			"structured_result": structured,
			"luxor_status":      string(r.Status),
			"tenki_status":      string(r.Status),
		},
	}
}

// attachLuxorArtifacts records collected artifacts; a timed-out run keeps its result when collection fails.
func attachLuxorArtifacts(result *ExecutionResult, status luxorsdk.CommandStatus, artifacts []map[string]any, err error) error {
	if err != nil {
		if !status.IsTimedOut() {
			return fmt.Errorf("luxor: collect artifacts: %w", err)
		}
		artifacts = []map[string]any{}
		result.Metadata["artifacts_error"] = "luxor: collect artifacts: " + err.Error()
	}
	result.Metadata["artifacts"] = artifacts
	return nil
}

// closeLuxorSession terminates a session the provider does not track, even after ctx is canceled.
func closeLuxorSession(ctx context.Context, sess *luxorsdk.Session) {
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = sess.Close(cleanupCtx)
}

type luxorArtifactReader interface {
	ReadFileStream(context.Context, string, ...luxorsdk.FileOption) (io.ReadCloser, error)
}

// readLuxorArtifact reads at most maxBytes+1 bytes so the caller can reject an artifact that grew after listing.
func readLuxorArtifact(ctx context.Context, sess luxorArtifactReader, remotePath string, maxBytes int) ([]byte, error) {
	readCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	r, err := sess.ReadFileStream(readCtx, remotePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return io.ReadAll(io.LimitReader(r, int64(maxBytes)+1))
}

// DestroyInstance terminates the sandbox; already-terminal sessions count as success.
func (p *LuxorProvider) DestroyInstance(ctx context.Context, inst *SandboxInstance) error {
	if !p.isInitialized() {
		return fmt.Errorf("luxor: provider not initialized")
	}
	if inst == nil || inst.InstanceID == "" {
		return fmt.Errorf("luxor: instance id required")
	}
	id := inst.InstanceID
	p.instancesMu.Lock()
	instance := p.instances[id]
	sess := instance.session
	if sess == nil {
		p.instancesMu.Unlock()
		return nil
	}
	forget := func() {
		p.instancesMu.Lock()
		if p.instances[id].session == sess {
			delete(p.instances, id)
		}
		p.instancesMu.Unlock()
	}
	// Bound retention if the caller never retries a failed close.
	if instance.closeExpiry == nil {
		instance.closeExpiry = time.AfterFunc(p.maxLifetime, forget)
		p.instances[id] = instance
	}
	p.instancesMu.Unlock()

	err := sess.Close(ctx)
	if err != nil && !errors.Is(err, luxorsdk.ErrSessionNotFound) &&
		!errors.Is(err, luxorsdk.ErrSessionTerminated) && !errors.Is(err, luxorsdk.ErrSessionExpired) {
		return fmt.Errorf("luxor: Close(%s): %w", id, err)
	}
	instance.closeExpiry.Stop()
	forget()
	return nil
}

// HealthCheck probes the Luxor control plane with WhoAmI.
func (p *LuxorProvider) HealthCheck(ctx context.Context) error {
	if !p.isInitialized() {
		return errors.New("luxor: provider not initialized")
	}
	if _, err := p.client.WhoAmI(ctx); err != nil {
		return fmt.Errorf("luxor: WhoAmI: %w", err)
	}
	return nil
}

func (p *LuxorProvider) isInitialized() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.initialized
}

func validateLuxorOutputSize(r *luxorsdk.Result, maxBytes int) error {
	if maxBytes > 0 && (r.StdoutTruncated || r.StderrTruncated || len(r.Stdout)+len(r.Stderr) > maxBytes) {
		return fmt.Errorf("luxor: output exceeds %d bytes", maxBytes)
	}
	return nil
}

// luxorWorkspacePath is relative so the guest resolves it under the image's own working directory.
func luxorWorkspacePath(sessionID string) string {
	return "ragflow-codeexec-" + sessionID
}

func (p *LuxorProvider) collectArtifacts(ctx context.Context, sess *luxorsdk.Session, currentDir string, depth int) ([]map[string]any, error) {
	return p.collectArtifactsRecursive(ctx, sess, currentDir, "", depth, nil)
}

func (p *LuxorProvider) collectArtifactsRecursive(ctx context.Context, sess *luxorsdk.Session, currentDir, relativeDir string, depth int, artifacts []map[string]any) ([]map[string]any, error) {
	if depth > luxorMaxArtifactDepth {
		return nil, fmt.Errorf("artifact directory nesting exceeds %d levels: %s", luxorMaxArtifactDepth, currentDir)
	}
	entries, err := sess.List(ctx, currentDir)
	if errors.Is(err, luxorsdk.ErrFileNotFound) {
		return artifacts, nil
	}
	if err != nil {
		return nil, err
	}
	slices.SortFunc(entries, func(a, b luxorsdk.FileInfo) int {
		return strings.Compare(a.Path, b.Path)
	})

	if artifacts == nil {
		artifacts = make([]map[string]any, 0, len(entries))
	}
	for _, entry := range entries {
		name := path.Base(entry.Path)
		if name == "." || name == ".." || entry.Path != name {
			return nil, fmt.Errorf("luxor: invalid artifact entry name: %s", entry.Path)
		}
		remotePath := path.Join(currentDir, name)
		relativePath := path.Join(relativeDir, name)
		// List does not populate IsSymlink in this SDK; Mode uses POSIX bits.
		if entry.IsSymlink || entry.Mode&0o170000 == 0o120000 {
			return nil, fmt.Errorf("artifact symlinks are not allowed: %s", relativePath)
		}
		info, statErr := sess.Stat(ctx, remotePath)
		if statErr != nil {
			return nil, statErr
		}
		if info.IsSymlink || info.Mode&0o170000 == 0o120000 {
			return nil, fmt.Errorf("artifact symlinks are not allowed: %s", relativePath)
		}
		if entry.IsDir {
			nested, nestedErr := p.collectArtifactsRecursive(ctx, sess, remotePath, relativePath, depth+1, artifacts)
			if nestedErr != nil {
				return nil, nestedErr
			}
			artifacts = nested
			continue
		}
		if len(artifacts) >= p.maxArtifacts {
			return nil, fmt.Errorf("luxor: execution produced more than %d artifacts", p.maxArtifacts)
		}
		if entry.Size > int64(p.maxArtifactBytes) {
			return nil, fmt.Errorf("luxor: artifact exceeds %d bytes: %s", p.maxArtifactBytes, relativePath)
		}
		ext := strings.ToLower(path.Ext(name))
		if _, ok := allowedArtifactExts[ext]; !ok {
			return nil, fmt.Errorf("luxor: unsupported artifact type: %s", relativePath)
		}
		content, readErr := readLuxorArtifact(ctx, sess, remotePath, p.maxArtifactBytes)
		if readErr != nil {
			return nil, readErr
		}
		if len(content) > p.maxArtifactBytes {
			return nil, fmt.Errorf("luxor: artifact exceeds %d bytes: %s", p.maxArtifactBytes, relativePath)
		}
		mimeType := mime.TypeByExtension(ext)
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		artifacts = append(artifacts, map[string]any{
			"name":        relativePath,
			"content_b64": base64.StdEncoding.EncodeToString(content),
			"mime_type":   mimeType,
			"size":        int64(len(content)),
		})
	}
	return artifacts, nil
}
