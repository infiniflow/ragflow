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
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func newSSHCommandTestClient(t *testing.T, execute func(command string, stdout, stderr io.Writer) int) *ssh.Client {
	t.Helper()
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate SSH host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatalf("create SSH host signer: %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for SSH test server: %v", err)
	}
	serverConfig := &ssh.ServerConfig{
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			return nil, nil
		},
	}
	serverConfig.AddHostKey(signer)

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		server, channels, requests, err := ssh.NewServerConn(conn, serverConfig)
		if err != nil {
			return
		}
		defer server.Close()
		go ssh.DiscardRequests(requests)
		for newChannel := range channels {
			if newChannel.ChannelType() != "session" {
				_ = newChannel.Reject(ssh.UnknownChannelType, "unsupported channel")
				continue
			}
			channel, channelRequests, err := newChannel.Accept()
			if err != nil {
				continue
			}
			go func(ch ssh.Channel, reqs <-chan *ssh.Request) {
				defer ch.Close()
				for req := range reqs {
					if req.Type != "exec" {
						if req.WantReply {
							_ = req.Reply(false, nil)
						}
						continue
					}
					var payload struct{ Command string }
					if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
						if req.WantReply {
							_ = req.Reply(false, nil)
						}
						return
					}
					if req.WantReply {
						_ = req.Reply(true, nil)
					}
					status := uint32(execute(payload.Command, ch, ch.Stderr()))
					_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ ExitStatus uint32 }{status}))
					return
				}
			}(channel, channelRequests)
		}
	}()

	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		listener.Close()
		t.Fatalf("connect to SSH test server: %v", err)
	}
	clientConn, channels, requests, err := ssh.NewClientConn(conn, listener.Addr().String(), &ssh.ClientConfig{
		User:            "test",
		Auth:            []ssh.AuthMethod{ssh.Password("test")},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		conn.Close()
		listener.Close()
		t.Fatalf("SSH client handshake: %v", err)
	}
	client := ssh.NewClient(clientConn, channels, requests)
	t.Cleanup(func() {
		_ = client.Close()
		_ = listener.Close()
	})
	return client
}

// gnuFindArtifactExec emulates GNU find (-printf '%p\t%s\t%m\n' or '%p\t%s\t%y\n')
// and cat against a local directory tree so tests run identically on all OSes.
// In GNU find, %m prints only permission bits (e.g. 644, 755) without S_IFMT,
// while %y prints the file type letter (f, d, l, ...).
func gnuFindArtifactExec(command string, stdout, stderr io.Writer) int {
	switch {
	case strings.HasPrefix(command, "find "):
		rest := strings.TrimPrefix(command, "find ")
		dir, after, ok := unquoteSingle(rest)
		if !ok {
			fmt.Fprintf(stderr, "invalid find command: %s\n", command)
			return 1
		}
		info, err := os.Lstat(dir)
		if err != nil {
			fmt.Fprintf(stderr, "find: '%s': No such file or directory\n", dir)
			return 1
		}
		if !info.IsDir() {
			return 0
		}
		useType := strings.Contains(after, "%y")
		useMode := strings.Contains(after, "%m")
		pathLast := strings.Index(after, "%p") > strings.Index(after, "%s")
		entries, err := os.ReadDir(dir)
		if err != nil {
			fmt.Fprintf(stderr, "find: '%s': %v\n", dir, err)
			return 1
		}
		for _, entry := range entries {
			full := filepath.Join(dir, entry.Name())
			linfo, err := os.Lstat(full)
			if err != nil {
				fmt.Fprintf(stderr, "find: '%s': %v\n", full, err)
				return 1
			}
			var kindOrMode string
			switch {
			case useType:
				switch {
				case linfo.Mode()&os.ModeSymlink != 0:
					kindOrMode = "l"
				case linfo.IsDir():
					kindOrMode = "d"
				case linfo.Mode().IsRegular():
					kindOrMode = "f"
				default:
					kindOrMode = "?"
				}
			case useMode:
				kindOrMode = strconv.FormatUint(uint64(linfo.Mode().Perm()), 8)
			default:
				fmt.Fprintf(stderr, "unsupported find format: %s\n", after)
				return 1
			}
			if pathLast {
				fmt.Fprintf(stdout, "%d\t%s\t%s\n", linfo.Size(), kindOrMode, filepath.ToSlash(full))
			} else {
				fmt.Fprintf(stdout, "%s\t%d\t%s\n", filepath.ToSlash(full), linfo.Size(), kindOrMode)
			}
		}
		return 0

	case strings.HasPrefix(command, "cat "):
		rest := strings.TrimPrefix(command, "cat ")
		filePath, _, ok := unquoteSingle(rest)
		if !ok {
			fmt.Fprintf(stderr, "invalid cat command: %s\n", command)
			return 1
		}
		data, err := os.ReadFile(filePath)
		if err != nil {
			fmt.Fprintf(stderr, "cat: %s: %v\n", filePath, err)
			return 1
		}
		_, _ = stdout.Write(data)
		return 0

	default:
		fmt.Fprintf(stderr, "unexpected command: %s\n", command)
		return 1
	}
}

func unquoteSingle(s string) (string, string, bool) {
	if !strings.HasPrefix(s, "'") {
		return "", "", false
	}
	s = s[1:]
	var b strings.Builder
	for len(s) > 0 {
		if strings.HasPrefix(s, "'\\''") {
			b.WriteByte('\'')
			s = s[4:]
			continue
		}
		if s[0] == '\'' {
			return b.String(), s[1:], true
		}
		b.WriteByte(s[0])
		s = s[1:]
	}
	return "", "", false
}

func newTestSSHArtifactProvider(maxArtifacts int) *SSHProvider {
	return &SSHProvider{
		timeout:          5,
		maxOutputBytes:   sshDefaultMaxOutput,
		maxArtifacts:     maxArtifacts,
		maxArtifactBytes: sshDefaultMaxArtifact,
	}
}

func TestSSHCollectArtifacts_RegularFilesAndNestedDirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "artifacts")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "report.json"), []byte(`{"hello":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "chart.csv"), []byte("a,b\n1,2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := []struct {
		name string
		body string
	}{
		{name: "report.json", body: `{"hello":1}`},
		{name: "sub/chart.csv", body: "a,b\n1,2\n"},
	}
	if runtime.GOOS != "windows" {
		if err := os.WriteFile(filepath.Join(root, "sub", "report\tfinal.json"), []byte(`{"tab":true}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, "sub\r"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "sub\r", "cr.csv"), []byte("x\n1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		want = append(want,
			struct {
				name string
				body string
			}{name: "sub/report\tfinal.json", body: `{"tab":true}`},
			struct {
				name string
				body string
			}{name: "sub\r/cr.csv", body: "x\n1\n"},
		)
	}

	client := newSSHCommandTestClient(t, gnuFindArtifactExec)
	p := newTestSSHArtifactProvider(sshDefaultMaxArtifacts)

	artifacts, err := p.collectArtifacts(t.Context(), client, filepath.ToSlash(root))
	if err != nil {
		t.Fatalf("collectArtifacts() error = %v", err)
	}
	if len(artifacts) != len(want) {
		t.Fatalf("len(artifacts) = %d, want %d: %+v", len(artifacts), len(want), artifacts)
	}

	for i, w := range want {
		if got := artifacts[i]["name"]; got != w.name {
			t.Errorf("artifacts[%d][name] = %v, want %q", i, got, w.name)
		}
		gotB64, _ := artifacts[i]["content_b64"].(string)
		if wantB64 := base64.StdEncoding.EncodeToString([]byte(w.body)); gotB64 != wantB64 {
			t.Errorf("artifacts[%d][content_b64] = %q, want %q", i, gotB64, wantB64)
		}
		if gotSize := artifacts[i]["size"]; gotSize != int64(len(w.body)) {
			t.Errorf("artifacts[%d][size] = %v, want %d", i, gotSize, len(w.body))
		}
		if gotMime, _ := artifacts[i]["mime_type"].(string); gotMime == "" {
			t.Errorf("artifacts[%d][mime_type] is empty", i)
		}
	}
}

func TestSSHCollectArtifacts_RealGNUFind(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("requires Linux GNU find")
	}
	if _, err := exec.LookPath("find"); err != nil {
		t.Skip("find binary not available")
	}

	root := filepath.Join(t.TempDir(), "artifacts")
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "nested", "out.json"), []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	client := newSSHCommandTestClient(t, func(command string, stdout, stderr io.Writer) int {
		cmd := exec.Command("sh", "-c", command)
		cmd.Stdout = stdout
		cmd.Stderr = stderr
		if err := cmd.Run(); err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				return exitErr.ExitCode()
			}
			return 1
		}
		return 0
	})
	p := newTestSSHArtifactProvider(sshDefaultMaxArtifacts)

	artifacts, err := p.collectArtifacts(t.Context(), client, root)
	if err != nil {
		t.Fatalf("collectArtifacts() against real GNU find failed: %v", err)
	}
	if len(artifacts) != 1 || artifacts[0]["name"] != "nested/out.json" {
		t.Fatalf("got artifacts %+v, want single artifact nested/out.json", artifacts)
	}
}

func TestSSHCollectArtifacts_EnforcesTotalLimitAcrossSubdirectories(t *testing.T) {
	root := filepath.Join(t.TempDir(), "artifacts")
	for _, rel := range []string{"a.json", filepath.Join("sub1", "b.json"), filepath.Join("sub2", "c.json")} {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(`{"ok":true}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	client := newSSHCommandTestClient(t, gnuFindArtifactExec)
	p := newTestSSHArtifactProvider(2)

	_, err := p.collectArtifacts(t.Context(), client, filepath.ToSlash(root))
	if err == nil {
		t.Fatal("collectArtifacts() succeeded across subdirectories despite exceeding maxArtifacts=2")
	}
	if !strings.Contains(err.Error(), "more than 2 artifacts") {
		t.Fatalf("err = %v, want error mentioning more than 2 artifacts", err)
	}
}

func TestSSHCollectArtifacts_RejectsSymlinksAndDeepNesting(t *testing.T) {
	t.Run("symlink", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation requires elevated privileges on Windows")
		}
		root := filepath.Join(t.TempDir(), "artifacts")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(t.TempDir(), "secret.json")
		if err := os.WriteFile(target, []byte(`{"secret":true}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(root, "link.json")); err != nil {
			t.Fatal(err)
		}

		client := newSSHCommandTestClient(t, gnuFindArtifactExec)
		p := newTestSSHArtifactProvider(sshDefaultMaxArtifacts)

		_, err := p.collectArtifacts(t.Context(), client, filepath.ToSlash(root))
		if err == nil {
			t.Fatal("collectArtifacts() accepted symlink, want error")
		}
		if !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("err = %v, want symlink rejection", err)
		}
	})

	t.Run("deep_nesting", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "artifacts")
		dir := root
		for i := 0; i <= 16; i++ {
			dir = filepath.Join(dir, fmt.Sprintf("d%d", i))
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "leaf.json"), []byte(`{}`), 0o644); err != nil {
			t.Fatal(err)
		}

		client := newSSHCommandTestClient(t, gnuFindArtifactExec)
		p := newTestSSHArtifactProvider(sshDefaultMaxArtifacts)

		_, err := p.collectArtifacts(t.Context(), client, filepath.ToSlash(root))
		if err == nil {
			t.Fatal("collectArtifacts() accepted directory nested beyond depth cap, want error")
		}
		if !strings.Contains(err.Error(), "nesting exceeds") {
			t.Fatalf("err = %v, want nesting depth error", err)
		}
	})

	t.Run("missing_dir", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		client := newSSHCommandTestClient(t, gnuFindArtifactExec)
		p := newTestSSHArtifactProvider(sshDefaultMaxArtifacts)

		artifacts, err := p.collectArtifacts(t.Context(), client, filepath.ToSlash(missing))
		if err != nil {
			t.Fatalf("collectArtifacts(missing) error = %v, want nil", err)
		}
		if len(artifacts) != 0 {
			t.Fatalf("collectArtifacts(missing) = %+v, want empty", artifacts)
		}
	})
}
