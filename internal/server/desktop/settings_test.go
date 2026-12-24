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

//go:build desktop

package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateDataDirCreatesAndAccepts(t *testing.T) {
	target := filepath.Join(t.TempDir(), "nested", "working dir")
	clean, err := ValidateDataDir(target)
	if err != nil {
		t.Fatalf("validate %s: %v", target, err)
	}
	if clean != target {
		t.Fatalf("clean = %q, want %q", clean, target)
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		t.Fatalf("the working directory was not created: %v", err)
	}
	// The writability probe must not leave anything behind.
	entries, err := os.ReadDir(target)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("probe left %d entries in the working directory", len(entries))
	}
}

func TestValidateDataDirExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	clean, err := ValidateDataDir("~/ragflow-data")
	if err != nil {
		t.Fatalf("validate ~ path: %v", err)
	}
	want := filepath.Join(home, "ragflow-data")
	if clean != want {
		t.Fatalf("clean = %q, want %q", clean, want)
	}
	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Fatalf("expanded directory not created: %v", err)
	}
}

func TestValidateDataDirRejects(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	file := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		path string
	}{
		{"empty", "   "},
		{"relative", "notes"},
		{"filesystem root", string(filepath.Separator)},
		{"home", home},
		{"a file", file},
	}
	if volume := filepath.VolumeName(filepath.Clean(string(filepath.Separator))); volume != "" {
		cases = append(cases, struct{ name, path string }{
			"volume root", volume + string(filepath.Separator),
		})
	} else {
		// Windows: filepath.Separator alone has no volume, so add a drive root
		// only when one can be named.
		if cwd, err := os.Getwd(); err == nil {
			if vol := filepath.VolumeName(cwd); vol != "" {
				cases = append(cases, struct{ name, path string }{
					"volume root", vol + string(filepath.Separator),
				})
			}
		}
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := ValidateDataDir(testCase.path); err == nil {
				t.Fatalf("ValidateDataDir(%q) accepted the path", testCase.path)
			}
		})
	}
}

func TestDesktopSettingsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings", "settings.json")

	missing, err := LoadDesktopSettings(path)
	if err != nil {
		t.Fatalf("missing file must not be an error: %v", err)
	}
	if missing.DataDir != "" {
		t.Fatalf("missing file produced %+v", missing)
	}

	want := filepath.Join(t.TempDir(), "data dir")
	if err := SaveDesktopSettings(path, DesktopSettings{DataDir: want}); err != nil {
		t.Fatalf("save: %v", err)
	}
	got, err := LoadDesktopSettings(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got.DataDir != want {
		t.Fatalf("data_dir = %q, want %q", got.DataDir, want)
	}

	// A malformed file is reported, not silently treated as "no setting": the
	// caller logs it, and the next save replaces it.
	if err := os.WriteFile(path, []byte("{ not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadDesktopSettings(path); err == nil || !strings.Contains(err.Error(), "parse") {
		t.Fatalf("malformed settings error = %v", err)
	}
}

func TestDesktopDataDirPrecedence(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	saved := filepath.Join(t.TempDir(), "saved")
	fromFlag := filepath.Join(t.TempDir(), "flag")
	fromEnv := filepath.Join(t.TempDir(), "env")

	settings := DesktopSettings{DataDir: saved}

	dir, source, err := desktopDataDir(&fromFlag, settings)
	if err != nil || dir != fromFlag || !strings.Contains(source, "flag") {
		t.Fatalf("flag wins: dir=%q source=%q err=%v", dir, source, err)
	}

	t.Setenv("RAGFLOW_DESKTOP_DATA_DIR", fromEnv)
	dir, source, err = desktopDataDir(nil, settings)
	if err != nil || dir != fromEnv || !strings.Contains(source, "RAGFLOW_DESKTOP_DATA_DIR") {
		t.Fatalf("env wins: dir=%q source=%q err=%v", dir, source, err)
	}

	// An empty flag value is "unspecified", not an empty directory.
	empty := ""
	dir, source, err = desktopDataDir(&empty, settings)
	if err != nil || dir != fromEnv {
		t.Fatalf("empty flag must fall through: dir=%q source=%q err=%v", dir, source, err)
	}

	t.Setenv("RAGFLOW_DESKTOP_DATA_DIR", "")
	dir, source, err = desktopDataDir(nil, settings)
	if err != nil || dir != saved || !strings.Contains(source, "settings") {
		t.Fatalf("settings wins: dir=%q source=%q err=%v", dir, source, err)
	}

	dir, source, err = desktopDataDir(nil, DesktopSettings{})
	if err != nil || dir != filepath.Join(home, ".ragflow") || !strings.Contains(source, "default") {
		t.Fatalf("default: dir=%q source=%q err=%v", dir, source, err)
	}
}
