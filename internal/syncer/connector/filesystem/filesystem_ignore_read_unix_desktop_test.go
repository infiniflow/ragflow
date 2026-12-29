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

//go:build desktop && !windows

package filesystem

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestIgnoreFileSymlinkAndFIFODoNotBlockOrFollow(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.ignore")
	if err := os.WriteFile(outside, []byte("*.secret\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. .gitignore symlink to /dev/zero: must not be followed (O_NOFOLLOW).
	if err := os.Symlink("/dev/zero", filepath.Join(root, ".gitignore")); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	start := time.Now()
	m := CompileFilesystemIgnore([]string{}, true, false, root)
	m.Ignored("a.md", "a.md", false)
	if time.Since(start) > 3*time.Second {
		t.Fatal("reading symlinked .gitignore blocked")
	}

	// 2. .gitignore symlink to a valid rule file must ALSO be rejected (no follow).
	m2root := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(m2root, ".gitignore")); err != nil {
		t.Fatal(err)
	}
	m2 := CompileFilesystemIgnore([]string{}, true, false, m2root)
	if ig, _ := m2.Ignored("notes.secret", "notes.secret", false); ig {
		t.Fatal("symlinked .gitignore rule file must not be applied")
	}

	// 3. .ragflowignore FIFO (named pipe): O_NONBLOCK + non-regular rejection
	// must return promptly instead of hanging in open/read forever.
	m3root := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(m3root, ".ragflowignore"), 0o644); err != nil {
		t.Skipf("cannot create FIFO: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		m3 := CompileFilesystemIgnore([]string{}, true, false, m3root)
		m3.Ignored("a.md", "a.md", false)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal(".ragflowignore FIFO read blocked")
	}
}
