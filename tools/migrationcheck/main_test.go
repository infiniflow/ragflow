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

package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestVersionedMigrationFilenames(t *testing.T) {
	for name, want := range map[string]bool{
		"v000008_normalize_xiaomiocr_parser_config.go":      true,
		"v000008_normalize_xiaomiocr_parser_config_test.go": false,
		"v000009_feature_ee.go":                             true,
		"v000009_feature_ee_stub.go":                        true,
		"v000009_feature_ee_test.go":                        false,
		"model_reference_normalization_ee.go":               false,
		"model_reference_normalization_stub.go":             false,
	} {
		if got := isVersionFile(migrationDir + name); got != want {
			t.Errorf("isVersionFile(%q) = %t, want %t", name, got, want)
		}
	}
}

func TestMigrationHistory(t *testing.T) {
	const registered = "package migration\nfunc init() { register(\"Migrate\", apply) }\n"
	const helper = "package migration\nfunc helper() {}\n"
	const published = "v000003_published.go"
	const misnamedHelper = "v000099_helper.go"
	for _, tc := range []struct {
		name    string
		changes map[string]string
		want    bool
	}{
		{"rename helper and append migration", map[string]string{"v000005_new.go": registered}, true},
		{"complete latest edition pair", map[string]string{"v000004_feature_ee.go": "//go:build ee\n\n" + registered}, true},
		{"complete earlier edition pair", map[string]string{"v000001_earlier_ee.go": "//go:build ee\n\n" + registered}, true},
		{"mismatched earlier edition pair", map[string]string{"v000001_other_ee.go": "//go:build ee\n\n" + registered}, false},
		{"insert earlier edition pair", map[string]string{"v000002_new_ee.go": "//go:build ee\n\n" + registered, "v000002_new_ee_stub.go": "//go:build !ee\n\n" + registered}, false},
		{"modify published migration", map[string]string{published: registered + "// changed\n"}, false},
		{"remove published registration", map[string]string{published: helper}, false},
		{"delete published migration", map[string]string{published: ""}, false},
		{"rename published migration", map[string]string{published: "", "v000005_renamed.go": registered}, false},
		{"insert earlier migration", map[string]string{"v000002_new.go": registered}, false},
		{"duplicate migration version", map[string]string{"v000003_other.go": registered}, false},
		{"new numbered helper", map[string]string{"v000005_helper.go": helper}, false},
		{"unnumbered registration", map[string]string{"unversioned.go": registered}, false},
		{"multiple registrations", map[string]string{"v000005_new.go": registered + "func init() { register(\"Another\", apply) }\n"}, false},
		{"indirect registration", map[string]string{"v000005_new.go": "package migration\nfunc init() { apply() }\nfunc apply() { register(\"Migrate\", apply) }\n"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			runGit := func(args ...string) {
				t.Helper()
				if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, output)
				}
			}
			write := func(name, content string) {
				t.Helper()
				if err := os.WriteFile(migrationDir+name, []byte(content), 0644); err != nil {
					t.Fatal(err)
				}
			}
			runGit("init", "-q")
			if err := os.MkdirAll(migrationDir, 0755); err != nil {
				t.Fatal(err)
			}
			write(published, registered)
			write(misnamedHelper, helper)
			write("v000001_earlier_ee_stub.go", "//go:build !ee\n\n"+registered)
			write("v000004_feature_ee_stub.go", "//go:build !ee\n\n"+registered)
			runGit("add", ".")
			runGit("-c", "user.name=Migration Test", "-c", "user.email=migration@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-qm", "base")
			if err := os.Rename(migrationDir+misnamedHelper, migrationDir+"helper.go"); err != nil {
				t.Fatal(err)
			}
			for name, content := range tc.changes {
				if content == "" {
					if err := os.Remove(migrationDir + name); err != nil {
						t.Fatal(err)
					}
				} else {
					write(name, content)
				}
			}
			runGit("add", "-A")
			if got := checkMigrations("HEAD"); got != tc.want {
				t.Errorf("checkMigrations(HEAD) = %t, want %t", got, tc.want)
			}
		})
	}
}
