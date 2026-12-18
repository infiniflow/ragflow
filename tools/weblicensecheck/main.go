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

// weblicensecheck enforces InfiniFlow Apache-2.0 (or allowlisted third-party)
// license headers on newly added web/src TypeScript files.
package main

import (
	"bytes"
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

const (
	headerReadLimit = 1500
	apacheMarker    = "Licensed under the Apache License, Version 2.0"
)

var (
	ossCopyrightRe         = regexp.MustCompile(`Copyright\s+\d{4}(?:-\d{4})?\s+The InfiniFlow Authors`)
	proprietaryCopyrightRe = regexp.MustCompile(`Copyright\s+(?:\(c\)\s+)?\d{4}(?:-\d{4})?\s+InfiniFlow\.\s+All rights reserved\.`)
	thirdPartyAllowlist    = map[string]string{
		"web/src/pages/agent/form/components/prompt-editor/theme.ts":                   "Meta Platforms, Inc.",
		"web/src/pages/agent/form/components/prompt-editor/variable-picker-plugin.tsx": "Meta Platforms, Inc.",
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

func hasValidWebLicense(head, rel string) bool {
	if marker, ok := thirdPartyAllowlist[rel]; ok && strings.Contains(head, marker) {
		return true
	}
	if ossCopyrightRe.MatchString(head) && strings.Contains(head, apacheMarker) {
		return true
	}
	return proprietaryCopyrightRe.MatchString(head)
}

func readHead(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]byte, headerReadLimit)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	return string(bytes.ToValidUTF8(buf[:n], []byte("\uFFFD"))), nil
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
		info, err := os.Stat(absPath)
		if err != nil || info.IsDir() {
			continue
		}
		rel := normalizeRepoRel(root, absPath)
		if !strings.HasPrefix(rel, "web/src/") {
			continue
		}
		head, err := readHead(absPath)
		if err != nil {
			failures = append(failures, fmt.Sprintf("unreadable TS/TSX file: %s: %v", rel, err))
			continue
		}
		if hasValidWebLicense(head, rel) {
			continue
		}
		failures = append(failures, fmt.Sprintf(
			"missing Apache-2.0 license header: %s (add the standard InfiniFlow Apache-2.0 header at the top of the file)",
			rel,
		))
	}
	return failures, nil
}
