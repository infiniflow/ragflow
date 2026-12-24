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
	"path/filepath"
	"strings"
	"testing"
)

const validOSSHeader = `/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

'use client';

export const ok = true;
`

const validMetaHeader = `/**
 * Copyright (c) Meta Platforms, Inc. and affiliates.
 *
 * This source code is licensed under the MIT license found in the
 * LICENSE file in the root directory of this source tree.
 *
 */
`

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestCheckPathsValidAndFailures(t *testing.T) {
	root := t.TempDir()

	okOSS := filepath.Join(root, "web/src/new_component.tsx")
	writeTestFile(t, okOSS, validOSSHeader)

	outside := filepath.Join(root, "web/vite.config.ts")
	writeTestFile(t, outside, "export default {};\n")

	failures, err := checkPaths(root, []string{okOSS, outside})
	if err != nil {
		t.Fatalf("checkPaths error: %v", err)
	}
	if len(failures) != 0 {
		t.Fatalf("expected 0 failures, got %v", failures)
	}

	missing := filepath.Join(root, "web/src/missing.ts")
	writeTestFile(t, missing, "export const bad = 1;\n")

	typo := filepath.Join(root, "web/src/typo.ts")
	writeTestFile(t, typo, strings.ReplaceAll(validOSSHeader, "The InfiniFlow Authors", "The InfiFlow Authors"))

	failures, err = checkPaths(root, []string{missing, typo, "web/src/absent.ts"})
	if err != nil {
		t.Fatalf("checkPaths error: %v", err)
	}
	if len(failures) != 3 {
		t.Fatalf("expected 3 failures, got %d: %v", len(failures), failures)
	}
}

func TestWebLicensePreamble(t *testing.T) {
	header, _, _ := strings.Cut(validOSSHeader, "'use client'")
	for _, tc := range []struct {
		name  string
		src   string
		valid bool
	}{
		{"markers in string", "const s = 'Copyright 2026 The InfiniFlow Authors Licensed under the Apache License, Version 2.0';", false},
		{"copyright only", "// Copyright (c) 2026 InfiniFlow. All rights reserved.\n", false},
		{"partial Apache", "/* Copyright 2026 The InfiniFlow Authors\nLicensed under the Apache License, Version 2.0 */", false},
		{"conflicting SPDX", header + "// SPDX-License-Identifier: MIT\n", false},
		{"second license", header + strings.Repeat(" ", 1600) + validMetaHeader, false},
		{"mixed block", strings.Replace(header, "*/", "* MIT License\n */", 1), false},
		{"after code", "export const x = true;\n" + header, false},
		{"prior years", strings.Replace(header, "2026", "2024-2025", 1), true},
		{"CRLF and BOM", "\uFEFF" + strings.ReplaceAll(header, "\n", "\r\n"), true},
		{"documentation", header + "/** Button props. */\nexport interface Props {}", true},
		{"jest environment pragma", "/** @jest-environment node */\n\n" + header + "export const nodeOnly = true;", true},
		{"code mentioning MIT", header + "const label = 'MIT License';", true},
		{"Meta outside allowlist", validMetaHeader, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasValidWebLicense(tc.src, "web/src/foo.ts"); got != tc.valid {
				t.Fatalf("valid = %v, want %v", got, tc.valid)
			}
		})
	}
}

func TestMetaMITAllowlistRequiresNotice(t *testing.T) {
	const dir = "web/src/pages/agent/form/components/prompt-editor/"
	for _, name := range []string{"theme.ts", "variable-picker-plugin.tsx"} {
		if !hasValidWebLicense(validMetaHeader, dir+name) {
			t.Errorf("%s: rejected complete Meta notice", name)
		}
		for _, src := range []string{"export const name = 'Meta Platforms, Inc.';", "/* Copyright (c) Meta Platforms, Inc. and affiliates. */", validOSSHeader, validMetaHeader + validOSSHeader} {
			if hasValidWebLicense(src, dir+name) {
				t.Errorf("%s: accepted missing or conflicting MIT notice: %.55s", name, src)
			}
		}
	}
}

func TestAddedWebSrcFilesIgnoresModifiedLegacyFiles(t *testing.T) {
	root := t.TempDir()
	runGit(t, root, "init")
	runGit(t, root, "config", "user.email", "test@example.com")
	runGit(t, root, "config", "user.name", "Test")

	legacy := filepath.Join(root, "web/src/legacy.ts")
	writeTestFile(t, legacy, "export const old = 1;\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "base")
	baseSHA := runGit(t, root, "rev-parse", "HEAD")

	// Modify legacy without a header, add one valid file and one missing-header file.
	writeTestFile(t, legacy, "export const old = 2;\n")
	writeTestFile(t, filepath.Join(root, "web/src/added_ok.tsx"), validOSSHeader)
	writeTestFile(t, filepath.Join(root, "web/src/added_missing.ts"), "export const bad = 1;\n")
	runGit(t, root, "add", ".")
	runGit(t, root, "commit", "-m", "pr")

	added, err := addedWebSrcFiles(root, baseSHA)
	if err != nil {
		t.Fatalf("addedWebSrcFiles: %v", err)
	}
	failures, err := checkPaths(root, added)
	if err != nil {
		t.Fatalf("checkPaths: %v", err)
	}
	if len(failures) != 1 || !strings.Contains(failures[0], "web/src/added_missing.ts") {
		t.Fatalf("expected only web/src/added_missing.ts to fail, got %v", failures)
	}
}
