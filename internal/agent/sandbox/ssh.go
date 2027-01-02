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

// SSH execution runs code on a configured remote host.
//
// SSHProvider runs the user's code on a remote host via
// `golang.org/x/crypto/ssh`. The provider opens a single SSH
// client per CodeExec, creates a remote work_dir under the
// configured base, uploads the wrapped code, runs the script
// via `cd <work_dir> && <bin> <script>`, collects artifacts
// from the remote artifacts/ subdir, and tears the workspace
// down on DestroyInstance.
//
// The script is written to `<remote_work_dir>/main.py` or `main.js`,
// and the execution command is `cd <work_dir> && <python_bin|node_bin>
// <script_path>`. The `__RAGFLOW_RESULT__:` marker extraction
// works identically across all providers.
//
// File ops use SSH exec (cat / find / cat | base64) rather
// than the SFTP subsystem. This avoids the
// `github.com/pkg/sftp` dependency and keeps the import surface
// at just `golang.org/x/crypto/ssh` (already a transitive dep).
// The SFTP path is the obvious next step if profiling shows exec
// overhead is meaningful.

package sandbox

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"os"
	"path"
	"path/filepath"
	"ragflow/internal/common"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

// sshDefaultTimeout / sshDefaultPort mirror the Python provider
// defaults.
const (
	sshDefaultTimeout      = 30
	sshDefaultPort         = 22
	sshDefaultMaxOutput    = 1 << 20
	sshDefaultMaxArtifacts = 20
	sshDefaultMaxArtifact  = 10 << 20
	sshMaxArtifactDepth    = 16
	sshDefaultPythonBin    = "python3"
	sshDefaultNodeBin      = "node"
	sshDefaultWorkDir      = "/tmp"
)

// SSHProvider executes code on a remote host.
type SSHProvider struct {
	host             string
	port             int
	username         string
	password         string
	privateKey       []byte
	passphrase       string
	pythonBin        string
	nodeBin          string
	workDir          string
	timeout          int
	maxOutputBytes   int
	maxArtifacts     int
	maxArtifactBytes int
	knownHosts       string
	configError      error

	mu          sync.Mutex
	instances   map[string]*sshInstance
	initialized bool
}

// sshInstance holds the per-connection state. Mirrors the Python
// provider's _instances dict.
type sshInstance struct {
	client        *ssh.Client
	remoteWorkDir string
}

// newSSHProviderFromEnv reads SSH_* env vars and returns a
// provider ready for Initialize. The provider requires host +
// username + (password OR private key) at Initialize time.
func newSSHProviderFromEnv() *SSHProvider {
	return newSSHProviderFromConfig(sshConfigFromEnv())
}

// sshConfigFromEnv builds a config map from the SSH_* env vars.
// PRIVATE_KEY is either literal key contents or a path on disk.
// KNOWN_HOSTS is the
// path to an OpenSSH-format known_hosts file used to verify the
// remote host's key, in addition to ~/.ssh/known_hosts.
func sshConfigFromEnv() map[string]any {
	privateKey := common.GetEnv(common.EnvSSHPrivateKey)
	if privateKey == "" {
		privateKey = common.GetEnv(common.EnvSSHPrivateKeyPath)
	}
	return map[string]any{
		"host":               common.GetEnv(common.EnvSSHHost),
		"port":               common.GetEnv(common.EnvSSHPort),
		"username":           common.GetEnv(common.EnvSSHUsername),
		"password":           common.GetEnv(common.EnvSSHPassword),
		"private_key":        privateKey,
		"passphrase":         common.GetEnv(common.EnvSSHPassphrase),
		"python_bin":         common.GetEnv(common.EnvSSHPythonBin),
		"node_bin":           common.GetEnv(common.EnvSSHNodeBin),
		"work_dir":           common.GetEnv(common.EnvSSHWorkDir),
		"timeout":            common.GetEnv(common.EnvSSHTimeout),
		"max_output_bytes":   common.GetEnv(common.EnvSSHMaxOutputBytes),
		"max_artifacts":      common.GetEnv(common.EnvSSHMaxArtifacts),
		"max_artifact_bytes": common.GetEnv(common.EnvSSHMaxArtifactBytes),
		"known_hosts":        common.GetEnv(common.EnvSSHKnownHosts),
	}
}

// newSSHProviderFromConfig builds the provider from a JSON config
// map. Config keys use the lowercase Python schema names.
// private_key is either literal key contents or a filesystem path.
// known_hosts adds trusted host keys to ~/.ssh/known_hosts.
func newSSHProviderFromConfig(cfg map[string]any) *SSHProvider {
	p := &SSHProvider{
		host:             configString(cfg, "host"),
		port:             configInt(cfg, "port", sshDefaultPort),
		username:         configString(cfg, "username"),
		password:         configString(cfg, "password"),
		passphrase:       configString(cfg, "passphrase"),
		pythonBin:        configString(cfg, "python_bin"),
		nodeBin:          configString(cfg, "node_bin"),
		workDir:          configString(cfg, "work_dir"),
		timeout:          configInt(cfg, "timeout", sshDefaultTimeout),
		maxOutputBytes:   configInt(cfg, "max_output_bytes", sshDefaultMaxOutput),
		maxArtifacts:     configInt(cfg, "max_artifacts", sshDefaultMaxArtifacts),
		maxArtifactBytes: configInt(cfg, "max_artifact_bytes", sshDefaultMaxArtifact),
		knownHosts:       configString(cfg, "known_hosts"),
		instances:        map[string]*sshInstance{},
	}
	if p.pythonBin == "" {
		p.pythonBin = sshDefaultPythonBin
	}
	if p.nodeBin == "" {
		p.nodeBin = sshDefaultNodeBin
	}
	if p.workDir == "" {
		p.workDir = sshDefaultWorkDir
	}
	if v := configString(cfg, "private_key"); strings.TrimSpace(v) != "" {
		if strings.Contains(v, "-----BEGIN ") {
			p.privateKey = []byte(v)
		} else if b, err := os.ReadFile(strings.TrimSpace(v)); err != nil {
			p.configError = fmt.Errorf("ssh: read private_key path %q: %w", v, err)
		} else {
			p.privateKey = b
		}
	}
	return p
}

// ProviderType returns ProviderSSH.
func (p *SSHProvider) ProviderType() ProviderType { return ProviderSSH }

// Initialize validates the config (host, username, auth) and
// flips the initialized flag. The Python side raises
// SandboxProviderConfigError on missing fields; we return a
// plain Go error wrapped with the same intent. We do NOT open
// a connection here — connectivity is verified by HealthCheck
// and by CreateInstance.
func (p *SSHProvider) Initialize(ctx context.Context) error {
	if p.configError != nil {
		return p.configError
	}
	if p.host == "" {
		return errors.New("ssh: SSH_HOST env var is required")
	}
	if p.username == "" {
		return errors.New("ssh: SSH_USERNAME env var is required")
	}
	if p.password == "" && len(p.privateKey) == 0 {
		return errors.New("ssh: SSH_PASSWORD or SSH_PRIVATE_KEY is required")
	}
	if p.port < 1 || p.port > 65535 {
		return fmt.Errorf("ssh: invalid port %d", p.port)
	}
	// A non-positive limit would silently disable the output bound:
	// newOutputBudget treats it as "unlimited", so remote output could grow
	// this process without limit. The settings path already rejects this in
	// catalog.go and LocalProvider.Initialize does the same, but the
	// env-var path reaches Initialize without passing the catalog validator.
	if p.maxOutputBytes <= 0 {
		return fmt.Errorf("ssh: max_output_bytes must be greater than 0")
	}
	// Same reasoning for the artifact budget. collectArtifacts decides
	// whether to read a file from the size the SSH peer reports, and it
	// admits an entry whose reported size equals the limit; a peer that
	// under-reports can therefore reach remoteReadFile. That read draws on
	// newOutputBudget, which treats a non-positive limit as unlimited, so a
	// zero here would turn the peer's misreport into an unbounded read.
	// catalog.go rejects the value on the settings path; the env-var path
	// reaches Initialize without that validator.
	if p.maxArtifactBytes <= 0 {
		return fmt.Errorf("ssh: max_artifact_bytes must be greater than 0")
	}
	p.mu.Lock()
	p.initialized = true
	p.mu.Unlock()
	return nil
}

// SupportedLanguages returns the languages the SSH provider
// can run on the remote host. The Python version is the same.
func (p *SSHProvider) SupportedLanguages() []string {
	return []string{"python", "nodejs", "javascript"}
}

// CreateInstance opens a new SSH client, creates a remote
// work_dir under the configured base, and registers the
// instance for later teardown.
func (p *SSHProvider) CreateInstance(ctx context.Context, template string) (*SandboxInstance, error) {
	if !p.isInitialized() {
		return nil, fmt.Errorf("ssh: provider not initialized")
	}
	lang := normalizeLanguage(template)
	if lang == "" {
		return nil, fmt.Errorf("ssh: unsupported language %q", template)
	}
	client, err := p.dial(ctx)
	if err != nil {
		return nil, err
	}

	remoteBase := p.workDir
	remoteWorkDir := path.Join(remoteBase, "ragflow-ssh-"+uuid.NewString())
	// Create the work_dir and an artifacts/ subdir on the remote.
	if err := p.remoteMkdirAll(ctx, client, remoteWorkDir); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ssh: mkdir remote work_dir: %w", err)
	}
	if err := p.remoteMkdirAll(ctx, client, path.Join(remoteWorkDir, "artifacts")); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ssh: mkdir remote artifacts: %w", err)
	}

	instanceID := uuid.NewString()
	p.mu.Lock()
	p.instances[instanceID] = &sshInstance{
		client:        client,
		remoteWorkDir: remoteWorkDir,
	}
	p.mu.Unlock()
	return &SandboxInstance{
		InstanceID: instanceID,
		Provider:   ProviderSSH,
		Status:     "running",
		Metadata: map[string]any{
			"language":        lang,
			"remote_work_dir": remoteWorkDir,
			"host":            p.host,
			"port":            p.port,
			"username":        p.username,
		},
	}, nil
}

// ExecuteCode uploads the wrapped code to the remote work_dir,
// runs it via `cd <work_dir> && <bin> <script>`, captures
// stdout / stderr, and collects artifacts. The wire format
// matches the Python provider's `_upload_script` +
// `_run_remote_command` + `_collect_artifacts` sequence.
func (p *SSHProvider) ExecuteCode(
	ctx context.Context,
	inst *SandboxInstance,
	code, language string,
	timeoutSec int,
	args map[string]any,
) (*ExecutionResult, error) {
	if !p.isInitialized() {
		return nil, fmt.Errorf("ssh: provider not initialized")
	}
	if inst == nil || inst.InstanceID == "" {
		return nil, fmt.Errorf("ssh: instance id required")
	}
	lang := normalizeLanguage(language)
	if lang == "" {
		return nil, fmt.Errorf("ssh: unsupported language %q", language)
	}
	timeout, err := validateTimeout(timeoutSec)
	if err != nil {
		return nil, err
	}
	if timeout == 0 {
		timeout = p.timeout
	}

	p.mu.Lock()
	instance, ok := p.instances[inst.InstanceID]
	p.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("ssh: unknown instance id %q", inst.InstanceID)
	}

	// Wrap the code and write it to the remote file through SSH stdin.
	argsJSON, err := argsToJSON(args)
	if err != nil {
		return nil, err
	}
	var (
		scriptName string
		wrapped    string
		bin        string
	)
	if lang == "python" {
		scriptName = "main.py"
		wrapped = BuildPythonWrapper(code, argsJSON)
		bin = p.pythonBin
	} else {
		scriptName = "main.js"
		wrapped = BuildJavaScriptWrapper(code, argsJSON)
		bin = p.nodeBin
	}
	remoteScriptPath := path.Join(instance.remoteWorkDir, scriptName)
	if err := p.remoteWriteFile(ctx, instance.client, remoteScriptPath, wrapped); err != nil {
		return nil, fmt.Errorf("ssh: upload script: %w", err)
	}

	// Build the command. We quote the work_dir, the binary, and
	// the script path with shlex-like quoting.
	command := fmt.Sprintf(
		"cd %s && %s %s",
		shq(instance.remoteWorkDir), shq(bin), shq(remoteScriptPath),
	)

	start := time.Now()
	stdout, stderr, exitCode, runErr := p.runRemoteCommand(ctx, instance.client, command, timeout, p.maxOutputBytes)
	if runErr != nil {
		return nil, fmt.Errorf("ssh: exec: %w", runErr)
	}
	execTime := time.Since(start).Seconds()

	// Extract the structured result from stdout.
	cleanedStdout, structured := ExtractStructuredResult(stdout)

	// Collect artifacts.
	artifacts, err := p.collectArtifacts(ctx, instance.client, path.Join(instance.remoteWorkDir, "artifacts"))
	if err != nil {
		return nil, fmt.Errorf("ssh: collect artifacts: %w", err)
	}

	return &ExecutionResult{
		Stdout:        cleanedStdout,
		Stderr:        stderr,
		ExitCode:      exitCode,
		ExecutionTime: execTime,
		Metadata: map[string]any{
			"instance_id":       inst.InstanceID,
			"language":          lang,
			"script_path":       remoteScriptPath,
			"remote_work_dir":   instance.remoteWorkDir,
			"command":           command,
			"status":            statusFromExitCode(exitCode),
			"timeout":           timeout,
			"artifacts":         artifacts,
			"structured_result": structured,
		},
	}, nil
}

// DestroyInstance removes the remote work_dir (via `rm -rf` over
// SSH) and closes the SSH client. Mirrors the Python provider's
// destroy_instance.
func (p *SSHProvider) DestroyInstance(ctx context.Context, inst *SandboxInstance) error {
	if !p.isInitialized() {
		return fmt.Errorf("ssh: provider not initialized")
	}
	if inst == nil || inst.InstanceID == "" {
		return fmt.Errorf("ssh: instance id required")
	}
	p.mu.Lock()
	instance, ok := p.instances[inst.InstanceID]
	if !ok {
		p.mu.Unlock()
		return nil // already gone — idempotent
	}
	delete(p.instances, inst.InstanceID)
	p.mu.Unlock()

	// Best-effort remote cleanup via SSH exec. The Python side
	// uses `rm -rf` for the same purpose; we mirror that.
	_, _, _, _ = p.runRemoteCommand(ctx, instance.client,
		fmt.Sprintf("rm -rf %s", shq(instance.remoteWorkDir)),
		minTimeout(p.timeout, 10),
		p.maxOutputBytes,
	)
	_ = instance.client.Close()
	return nil
}

// HealthCheck verifies SSH connectivity by opening a session
// and running `true`. The Python side's _assert_connectivity
// does the same.
func (p *SSHProvider) HealthCheck(ctx context.Context) error {
	if !p.isInitialized() {
		return errors.New("ssh: provider not initialized")
	}
	client, err := p.dial(ctx)
	if err != nil {
		return err
	}
	defer client.Close()
	if _, _, _, err := p.runRemoteCommand(ctx, client, "true", minTimeout(p.timeout, 10), p.maxOutputBytes); err != nil {
		return fmt.Errorf("ssh: run health probe: %w", err)
	}
	return nil
}

func (p *SSHProvider) isInitialized() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.initialized
}

// dial opens an SSH client. The auth method is password OR
// private key (whichever is set); the Python side accepts the
// same two methods.
func (p *SSHProvider) dial(ctx context.Context) (*ssh.Client, error) {
	auth := []ssh.AuthMethod{}
	if len(p.privateKey) > 0 {
		var signer ssh.Signer
		var err error
		if p.passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(p.privateKey, []byte(p.passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(p.privateKey)
		}
		if err != nil {
			return nil, fmt.Errorf("ssh: parse private key: %w", err)
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if p.password != "" {
		auth = append(auth, ssh.Password(p.password))
	}
	if len(auth) == 0 {
		return nil, errors.New("ssh: no auth method configured")
	}
	hostKeyCallback, err := p.hostKeyCallback()
	if err != nil {
		return nil, err
	}
	cfg := &ssh.ClientConfig{
		User:            p.username,
		Auth:            auth,
		HostKeyCallback: hostKeyCallback,
		Timeout:         time.Duration(p.timeout) * time.Second,
	}
	addr := net.JoinHostPort(p.host, strconv.Itoa(p.port))
	// ssh.Dial has no context-aware variant. Establish the TCP connection
	// with DialContext, then run the SSH handshake with a deadline and close
	// the socket if the caller cancels while the handshake is in progress.
	dialer := net.Dialer{Timeout: time.Duration(p.timeout) * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("ssh: dial %s: %w", addr, err)
	}
	deadline := time.Now().Add(time.Duration(p.timeout) * time.Second)
	if p.timeout > 0 {
		_ = conn.SetDeadline(deadline)
	}
	type handshakeResult struct {
		clientConn ssh.Conn
		channels   <-chan ssh.NewChannel
		requests   <-chan *ssh.Request
		err        error
	}
	handshake := make(chan handshakeResult, 1)
	go func() {
		clientConn, channels, requests, handshakeErr := ssh.NewClientConn(conn, addr, cfg)
		handshake <- handshakeResult{clientConn: clientConn, channels: channels, requests: requests, err: handshakeErr}
	}()
	var result handshakeResult
	select {
	case <-ctx.Done():
		_ = conn.Close()
		return nil, fmt.Errorf("ssh: dial %s: %w", addr, ctx.Err())
	case result = <-handshake:
	}
	if result.err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ssh: dial %s: %w", addr, result.err)
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(result.clientConn, result.channels, result.requests), nil
}

// hostKeyCallback builds an ssh.HostKeyCallback backed by an OpenSSH
// known_hosts files. Unknown host keys are always rejected.
func (p *SSHProvider) hostKeyCallback() (ssh.HostKeyCallback, error) {
	var files []string
	if home, err := os.UserHomeDir(); err == nil {
		file := filepath.Join(home, ".ssh", "known_hosts")
		if _, err := os.Stat(file); err == nil {
			files = append(files, file)
		}
	}
	knownHosts := p.knownHosts
	if knownHosts == "" {
		knownHosts = common.GetEnv(common.EnvSSHKnownHosts)
	}
	if knownHosts != "" {
		files = append(files, knownHosts)
	}
	callback, err := knownhosts.New(files...)
	if err != nil {
		return nil, fmt.Errorf("ssh: load known_hosts %q: %w", knownHosts, err)
	}
	return callback, nil
}

// runRemoteCommand runs command over SSH and returns
// (stdout, stderr, exit_code, error). The error is non-nil for
// transport-level failures and for output that exceeds maxBytes;
// non-zero exit codes are reported via exit_code, not error.
//
// maxBytes bounds the combined stdout and stderr retained in this
// process. The remote host is not trusted — ExecuteCode runs
// caller-supplied code there — so both streams draw from one shared
// budget and stop growing at the cap instead of being buffered in full.
// The remote command still runs to completion, and because the budget
// counts every byte received, an overflow is reported rather than
// silently returning a truncated result. Callers pass the budget they
// already enforce downstream: p.maxOutputBytes for command output,
// p.maxArtifactBytes for a single artifact read.
//
// All in-package callers build the command argument via shq(),
// which single-quote escapes any value so the shell cannot be
// tricked into re-interpreting it (see remoteMkdirAll,
// remoteRemoveAll, remoteReadFile, remoteWriteFile, etc).
func (p *SSHProvider) runRemoteCommand(ctx context.Context, client *ssh.Client, command string, timeoutSec, maxBytes int) (string, string, int, error) {
	return p.runRemoteCommandWithInput(ctx, client, command, timeoutSec, maxBytes, nil)
}

func (p *SSHProvider) runRemoteCommandWithInput(ctx context.Context, client *ssh.Client, command string, timeoutSec, maxBytes int, input io.Reader) (string, string, int, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", "", -1, fmt.Errorf("ssh: open session: %w", err)
	}
	defer sess.Close()
	budget := newOutputBudget(maxBytes)
	var stdin io.WriteCloser
	if input != nil {
		stdin, err = sess.StdinPipe()
		if err != nil {
			return "", "", -1, fmt.Errorf("ssh: open stdin: %w", err)
		}
	}
	stdoutBuf, stderrBuf := &outputCapture{budget: budget}, &outputCapture{budget: budget}
	sess.Stdout = stdoutBuf
	sess.Stderr = stderrBuf
	// overflowErr reports the retained bytes against the cap. It uses
	// the shared total, not the buffer lengths, so truncation is
	// detected rather than hidden by the bound itself.
	overflowErr := func() error {
		if combined, exceeded := budget.usage(); exceeded {
			return fmt.Errorf("ssh: output exceeds %d bytes (got %d)", maxBytes, combined)
		}
		return nil
	}
	// from shq()-escaped arguments only (see callers above); user
	// input never reaches the shell unsanitized.
	// codeql[go/command-injection] False positive: command is built
	if err := sess.Start(command); err != nil {
		return stdoutBuf.buffer.String(), stderrBuf.buffer.String(), -1, err
	}
	runCtx := ctx
	cancel := func() {}
	if timeoutSec > 0 {
		runCtx, cancel = context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	}
	defer cancel()
	waitDone := make(chan error, 1)
	go func() { waitDone <- sess.Wait() }()
	var writeDone chan error
	if stdin != nil {
		writeDone = make(chan error, 1)
		go func() {
			_, writeErr := io.Copy(stdin, input)
			closeErr := stdin.Close()
			if writeErr == nil {
				writeErr = closeErr
			}
			writeDone <- writeErr
		}()
	}

	var waitErr, writeErr error
	waitComplete, writeComplete := false, stdin == nil
	for !waitComplete || !writeComplete {
		select {
		case waitErr = <-waitDone:
			waitComplete = true
			waitDone = nil
		case writeErr = <-writeDone:
			writeComplete = true
			writeDone = nil
		case <-runCtx.Done():
			// Closing the SSH session interrupts Wait and the stdin writer.
			// Wait for both goroutines before reading their output buffers.
			_ = sess.Signal(ssh.SIGKILL)
			_ = sess.Close()
			if !waitComplete {
				<-waitDone
			}
			if !writeComplete {
				<-writeDone
			}
			return stdoutBuf.buffer.String(), stderrBuf.buffer.String(), -1, runCtx.Err()
		}
	}
	if waitErr != nil {
		// ssh.ExitError carries the remote exit code; we surface
		// it as a normal non-zero exit (the caller can branch on
		// the ExitCode field).
		var exitErr *ssh.ExitError
		if errors.As(waitErr, &exitErr) {
			return stdoutBuf.buffer.String(), stderrBuf.buffer.String(), exitErr.ExitStatus(), overflowErr()
		}
		return stdoutBuf.buffer.String(), stderrBuf.buffer.String(), -1, waitErr
	}
	if writeErr != nil {
		return stdoutBuf.buffer.String(), stderrBuf.buffer.String(), -1, fmt.Errorf("ssh: write stdin: %w", writeErr)
	}
	return stdoutBuf.buffer.String(), stderrBuf.buffer.String(), 0, overflowErr()
}

// remoteMkdirAll runs `mkdir -p` on the remote. The Python
// side uses paramiko's mkdir + walk-and-mkdir loop; SSH exec
// with `mkdir -p` is simpler and equivalent.
func (p *SSHProvider) remoteMkdirAll(ctx context.Context, client *ssh.Client, remotePath string) error {
	_, stderr, exitCode, err := p.runRemoteCommand(ctx, client,
		fmt.Sprintf("mkdir -p %s", shq(remotePath)),
		minTimeout(p.timeout, 10),
		p.maxOutputBytes,
	)
	if err != nil {
		return err
	}
	if exitCode != 0 {
		return fmt.Errorf("mkdir -p %s: exit=%d stderr=%q", remotePath, exitCode, stderr)
	}
	return nil
}

// remoteWriteFile writes content to remotePath through the SSH
// session's stdin so file contents are never interpreted by the shell.
func (p *SSHProvider) remoteWriteFile(ctx context.Context, client *ssh.Client, remotePath, content string) error {
	cmd := fmt.Sprintf("cat > %s", shq(remotePath))
	_, stderr, exitCode, err := p.runRemoteCommandWithInput(ctx, client, cmd, p.timeout, p.maxOutputBytes, strings.NewReader(content))
	if err != nil {
		return err
	}
	if exitCode != 0 {
		return fmt.Errorf("write %s: exit=%d stderr=%q", remotePath, exitCode, stderr)
	}
	return nil
}

// remoteReadFile reads a remote file's content as a string.
// Used by collectArtifacts. The capture is bounded by
// p.maxArtifactBytes, the same cap collectArtifacts applies to
// each entry's reported size, so a legitimate artifact is never
// truncated while an oversized one cannot be buffered in full.
func (p *SSHProvider) remoteReadFile(ctx context.Context, client *ssh.Client, remotePath string) (string, error) {
	stdout, stderr, exitCode, err := p.runRemoteCommand(ctx, client,
		fmt.Sprintf("cat %s", shq(remotePath)),
		p.timeout,
		p.maxArtifactBytes,
	)
	if err != nil {
		return "", err
	}
	if exitCode != 0 {
		return "", fmt.Errorf("read %s: exit=%d stderr=%q", remotePath, exitCode, stderr)
	}
	return stdout, nil
}

// remoteListDir lists a remote directory's direct children sorted lexically by
// name. The format is `size<TAB>type<TAB>path` per line, where `type` is GNU
// find's `%y` file-type code (`f` regular file, `d` directory, `l` symlink,
// etc.). Putting `path` last keeps `SplitN(..., "\t", 3)` intact even when a
// filename contains literal tab characters. We use `find` rather than `ls -la`
// because its output is unambiguous across distros (no header rows).
func (p *SSHProvider) remoteListDir(ctx context.Context, client *ssh.Client, remotePath string) ([]remoteEntry, error) {
	// -mindepth 1 / -maxdepth 1: only direct children, not the dir itself.
	// %y emits the entry's POSIX file type without following symlinks (unlike
	// %m, which prints only permission bits and omits S_IFMT).
	cmd := fmt.Sprintf(
		"find %s -mindepth 1 -maxdepth 1 -printf '%%s\\t%%y\\t%%p\\n'",
		shq(remotePath),
	)
	stdout, stderr, exitCode, err := p.runRemoteCommand(ctx, client, cmd, p.timeout, p.maxOutputBytes)
	if err != nil {
		return nil, err
	}
	if exitCode != 0 {
		// `find` returns non-zero if the dir does not exist
		// (e.g. no artifacts produced). That's expected.
		if strings.Contains(stderr, "No such file or directory") {
			return nil, nil
		}
		return nil, fmt.Errorf("find %s: exit=%d stderr=%q", remotePath, exitCode, stderr)
	}
	prefix := strings.TrimRight(remotePath, "/") + "/"
	var out []remoteEntry
	for _, line := range strings.Split(strings.TrimRight(stdout, "\r\n"), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		size, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || size < 0 {
			return nil, fmt.Errorf("invalid artifact size for %q: %q", parts[2], parts[0])
		}
		name := strings.TrimPrefix(parts[2], prefix)
		if name == "" || name == "." || name == ".." || strings.Contains(name, "/") {
			return nil, fmt.Errorf("invalid artifact entry name: %q", parts[2])
		}
		out = append(out, remoteEntry{Name: name, Size: size, Type: strings.TrimSpace(parts[1])})
	}
	slices.SortFunc(out, func(a, b remoteEntry) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// remoteEntry is one row from remoteListDir.
type remoteEntry struct {
	Name string
	Size int64
	Type string
}

// collectArtifacts walks the remote artifacts/ dir and returns
// the list of files as {name, content_b64, mime_type, size}.
// Enforces the same limits the local provider does.
func (p *SSHProvider) collectArtifacts(ctx context.Context, client *ssh.Client, root string) ([]map[string]any, error) {
	var out []map[string]any
	if err := p.collectArtifactsRecursive(ctx, client, root, "", &out, 0); err != nil {
		return nil, err
	}
	return out, nil
}

func (p *SSHProvider) collectArtifactsRecursive(
	ctx context.Context,
	client *ssh.Client,
	currentDir, relativeDir string,
	out *[]map[string]any,
	depth int,
) error {
	if depth > sshMaxArtifactDepth {
		return fmt.Errorf("artifact directory nesting exceeds %d levels: %s", sshMaxArtifactDepth, relativeDir)
	}
	entries, err := p.remoteListDir(ctx, client, currentDir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		remote := path.Join(currentDir, e.Name)
		relPath := path.Join(relativeDir, e.Name)
		switch e.Type {
		case "d":
			if err := p.collectArtifactsRecursive(ctx, client, remote, relPath, out, depth+1); err != nil {
				return err
			}
			continue
		case "f":
		case "l":
			return fmt.Errorf("artifact symlinks are not allowed: %s", relPath)
		default:
			return fmt.Errorf("unsupported artifact entry: %s", relPath)
		}
		if len(*out) >= p.maxArtifacts {
			return fmt.Errorf("ssh execution produced more than %d artifacts", p.maxArtifacts)
		}
		if e.Size > int64(p.maxArtifactBytes) {
			return fmt.Errorf("artifact exceeds %d bytes: %s", p.maxArtifactBytes, relPath)
		}
		ext := strings.ToLower(path.Ext(e.Name))
		if _, ok := allowedArtifactExts[ext]; !ok {
			return fmt.Errorf("unsupported artifact type: %s", relPath)
		}
		body, err := p.remoteReadFile(ctx, client, remote)
		if err != nil {
			return err
		}
		if len(body) > p.maxArtifactBytes {
			return fmt.Errorf("artifact exceeds %d bytes: %s", p.maxArtifactBytes, relPath)
		}
		mimeType := mime.TypeByExtension(ext)
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		*out = append(*out, map[string]any{
			"name":        relPath,
			"content_b64": base64.StdEncoding.EncodeToString([]byte(body)),
			"mime_type":   mimeType,
			"size":        int64(len(body)),
		})
	}
	return nil
}

// shq single-quotes a string for POSIX shell inclusion. Embedded
// single quotes are represented by ending the quoted string,
// emitting a quoted single quote, then starting a new quoted string.
func shq(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// minTimeout returns the smaller of a and b, with a floor of 1.
func minTimeout(a, b int) int {
	if a < 1 {
		a = 1
	}
	if b < 1 {
		b = 1
	}
	if a < b {
		return a
	}
	return b
}
