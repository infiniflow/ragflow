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

package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// typeInCLI runs one interactive session that reads the given input.
func typeInCLI(t *testing.T, input string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	stdin, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	original := os.Stdin
	os.Stdin = stdin
	defer func() { os.Stdin = original }()

	config, err := ParseArgs([]string{"--api"})
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewCLIWithConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryFileIsReadableByOwnerOnly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix file modes")
	}
	const command = "SET KEY 'my-api-key';\n"
	for _, tt := range []struct {
		name     string
		existing string
	}{
		{name: "new file"},
		{name: "existing file with mode 0644", existing: "LIST DATASETS;\nLIST AGENTS;\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Chdir(home)
			if tt.existing != "" {
				if err := os.WriteFile(HistoryFile(), []byte(tt.existing), 0o644); err != nil {
					t.Fatal(err)
				}
				// A strict umask would already make the file private.
				if err := os.Chmod(HistoryFile(), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			typeInCLI(t, command+"\\q\n")

			info, err := os.Stat(HistoryFile())
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Errorf("history file mode = %o, want 600", info.Mode().Perm())
			}
			data, err := os.ReadFile(HistoryFile())
			if err != nil {
				t.Fatal(err)
			}
			if want := tt.existing + command; string(data) != want {
				t.Errorf("history = %q, want %q", data, want)
			}
		})
	}
}

func TestHistoryFileLinkKeepsTheModeOfItsTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no Unix file modes")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Chdir(home)
	target := filepath.Join(home, "shared")
	if err := os.WriteFile(target, []byte("LIST DATASETS;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, HistoryFile()); err != nil {
		t.Fatal(err)
	}

	typeInCLI(t, "LIST AGENTS;\n\\q\n")

	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Errorf("target mode = %o, want 644", info.Mode().Perm())
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if want := "LIST DATASETS;\nLIST AGENTS;\n"; string(data) != want {
		t.Errorf("history = %q, want %q", data, want)
	}
}
