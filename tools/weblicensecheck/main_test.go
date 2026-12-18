// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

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

const validProprietaryHeader = `//
//  Copyright (c) 2026 InfiniFlow. All rights reserved.
//

export const enterpriseOnly = true;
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

	okProp := filepath.Join(root, "web/src/proprietary.ts")
	writeTestFile(t, okProp, validProprietaryHeader)

	outside := filepath.Join(root, "web/vite.config.ts")
	writeTestFile(t, outside, "export default {};\n")

	failures, err := checkPaths(root, []string{okOSS, okProp, outside})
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

	failures, err = checkPaths(root, []string{missing, typo})
	if err != nil {
		t.Fatalf("checkPaths error: %v", err)
	}
	if len(failures) != 2 {
		t.Fatalf("expected 2 failures, got %d: %v", len(failures), failures)
	}
}

func TestMetaMITAllowlistRequiresNotice(t *testing.T) {
	root := t.TempDir()
	theme := filepath.Join(root, "web/src/pages/agent/form/components/prompt-editor/theme.ts")
	writeTestFile(t, theme, "/* Copyright (c) Meta Platforms, Inc. and affiliates. */\n")

	failures, err := checkPaths(root, []string{theme})
	if err != nil {
		t.Fatalf("checkPaths error: %v", err)
	}
	if len(failures) != 0 {
		t.Fatalf("expected Meta MIT file to pass, got %v", failures)
	}

	writeTestFile(t, theme, "export default {};\n")
	failures, err = checkPaths(root, []string{theme})
	if err != nil {
		t.Fatalf("checkPaths error: %v", err)
	}
	if len(failures) != 1 {
		t.Fatalf("expected stripped Meta MIT file to fail, got %v", failures)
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
