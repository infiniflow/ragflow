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

// weblicensecheck enforces InfiniFlow Apache-2.0 (or allowlisted third-party)
// license headers on newly added web/src TypeScript files.
package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const apacheNotice = `Copyright YYYY The InfiniFlow Authors. All Rights Reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.`

const metaNotice = `Copyright (c) Meta Platforms, Inc. and affiliates.
This source code is licensed under the MIT license found in the
LICENSE file in the root directory of this source tree.`

var (
	apachePattern          = regexp.MustCompile(`^` + strings.Replace(regexp.QuoteMeta(noticeText(apacheNotice)), "YYYY", `[0-9]{4}(?:-[0-9]{4})?`, 1) + `$`)
	jestEnvironmentPattern = regexp.MustCompile(`\A/\*\*\s*@jest-environment\s+[A-Za-z0-9_-]+\s*\*/`)
	extraNotice            = regexp.MustCompile(`(?im)^[\s*]*(?:copyright\b|©|SPDX-License-Identifier\s*:|licensed under\b|MIT license\b|permission is hereby granted\b)|\blicensed under the MIT license\b`)
	metaFiles              = map[string]bool{
		"web/src/pages/agent/form/components/prompt-editor/theme.ts":                   true,
		"web/src/pages/agent/form/components/prompt-editor/variable-picker-plugin.tsx": true,
	}
)

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, errOut io.Writer) int {
	root, err := findRepoRoot()
	if err != nil {
		fmt.Fprintf(errOut, "weblicensecheck: %v\n", err)
		return 2
	}

	var paths []string
	switch {
	case len(args) == 0:
		paths, err = addedWebSrcFiles(root, "")
	case len(args) == 1 && args[0] == "--all":
		paths, err = collectWebSrcFiles(root)
	case len(args) == 2 && args[0] == "--base":
		paths, err = addedWebSrcFiles(root, args[1])
	default:
		paths = args
	}
	if err != nil {
		fmt.Fprintf(errOut, "weblicensecheck: %v\n", err)
		return 2
	}

	failures, err := checkPaths(root, paths)
	if err != nil {
		fmt.Fprintf(errOut, "weblicensecheck: %v\n", err)
		return 2
	}
	for _, msg := range failures {
		fmt.Fprintln(errOut, msg)
	}
	if len(failures) > 0 {
		return 1
	}
	return 0
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("could not locate repository root (go.mod)")
		}
		dir = parent
	}
}

func addedWebSrcFiles(root, baseCommit string) ([]string, error) {
	diffRange := "HEAD~1..HEAD"
	if strings.TrimSpace(baseCommit) != "" {
		diffRange = baseCommit + "...HEAD"
	}
	cmd := exec.Command("git", "-C", root, "diff", "--name-only", "-z", "--diff-filter=A", diffRange, "--", "web/src")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git diff %s: %w", diffRange, err)
	}
	var files []string
	for _, entry := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		if entry != "" && isTSFile(entry) {
			files = append(files, entry)
		}
	}
	return files, nil
}

func collectWebSrcFiles(root string) ([]string, error) {
	srcRoot := filepath.Join(root, "web", "src")
	var files []string
	err := filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if isTSFile(path) {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

func isTSFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".ts" || ext == ".tsx"
}

func normalizeRepoRel(root, path string) string {
	absRoot, err1 := filepath.Abs(root)
	absPath, err2 := filepath.Abs(path)
	if err1 == nil && err2 == nil {
		if rel, err := filepath.Rel(absRoot, absPath); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return strings.TrimPrefix(filepath.ToSlash(path), "./")
}

// Normalize the comment decoration and wrapping while retaining all notice text.
func noticeText(comment string) string {
	lines := strings.Split(comment, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimPrefix(strings.TrimSpace(line), "*")
	}
	return strings.Join(strings.Fields(strings.Join(lines, " ")), " ")
}

func hasValidWebLicense(src, rel string) bool {
	src = strings.TrimSpace(strings.TrimPrefix(src, "\uFEFF"))
	if match := jestEnvironmentPattern.FindStringIndex(src); match != nil {
		src = strings.TrimLeft(src[match[1]:], " \r\n\t")
	}
	body, ok := strings.CutPrefix(src, "/*")
	if !ok {
		return false
	}
	first, rest, closed := strings.Cut(body, "*/")
	if !closed {
		return false
	}
	notice := noticeText(first)
	if metaFiles[rel] {
		if notice != noticeText(metaNotice) {
			return false
		}
	} else if !apachePattern.MatchString(notice) {
		return false
	}

	// Check additional leading comments, leaving program strings and code alone.
	for {
		rest = strings.TrimLeft(rest, " \r\n\t")
		var comment string
		switch {
		case strings.HasPrefix(rest, "//"):
			comment, rest, _ = strings.Cut(rest[2:], "\n")
		case strings.HasPrefix(rest, "/*"):
			comment, rest, closed = strings.Cut(rest[2:], "*/")
			if !closed {
				return false
			}
		default:
			return true
		}
		if extraNotice.MatchString(comment) {
			return false
		}
	}
}

func checkPaths(root string, paths []string) ([]string, error) {
	var failures []string
	for _, rawPath := range paths {
		if !isTSFile(rawPath) {
			continue
		}
		absPath := rawPath
		if !filepath.IsAbs(absPath) {
			absPath = filepath.Join(root, rawPath)
		}
		rel := normalizeRepoRel(root, absPath)
		if !strings.HasPrefix(rel, "web/src/") {
			continue
		}
		info, err := os.Lstat(absPath)
		if err != nil || !info.Mode().IsRegular() {
			failures = append(failures, fmt.Sprintf("expected a readable regular TS/TSX file: %s", rel))
			continue
		}
		src, err := os.ReadFile(absPath)
		if err != nil {
			failures = append(failures, fmt.Sprintf("unreadable TS/TSX file: %s: %v", rel, err))
			continue
		}
		if hasValidWebLicense(string(src), rel) {
			continue
		}
		if metaFiles[rel] {
			failures = append(failures, fmt.Sprintf("missing or conflicting Meta MIT notice: %s (restore the original Meta MIT header)", rel))
		} else {
			failures = append(failures, fmt.Sprintf("missing or conflicting Apache-2.0 header: %s (use the full header from web/src/app.tsx)", rel))
		}
	}
	return failures, nil
}
