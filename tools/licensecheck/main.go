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

// Command licensecheck verifies and optionally normalizes Go file license
// headers. Community builds enforce the canonical Apache-2.0 header on Go
// files while skipping enterprise-only Go files (*_ee.go, *_ee_test.go,
// *_ee_integration_test.go).
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const ossHeaderTemplate = "//\n" +
	"//  Copyright %s The InfiniFlow Authors. All Rights Reserved.\n" +
	"//\n" +
	"//  Licensed under the Apache License, Version 2.0 (the \"License\");\n" +
	"//  you may not use this file except in compliance with the License.\n" +
	"//  You may obtain a copy of the License at\n" +
	"//\n" +
	"//      http://www.apache.org/licenses/LICENSE-2.0\n" +
	"//\n" +
	"//  Unless required by applicable law or agreed to in writing, software\n" +
	"//  distributed under the License is distributed on an \"AS IS\" BASIS,\n" +
	"//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.\n" +
	"//  See the License for the specific language governing permissions and\n" +
	"//  limitations under the License.\n" +
	"//\n"

func renderHeader(year string) string {
	return fmt.Sprintf(ossHeaderTemplate, year)
}

var (
	canonicalRe = regexp.MustCompile(`\A` + strings.Replace(regexp.QuoteMeta(ossHeaderTemplate), "%s", `20[0-9]{2}`, 1) + `\n`)
	// Official Go generated-file marker (https://go.dev/s/generatedcode).
	generatedCommentRe = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)
	yearRe             = regexp.MustCompile(`\b(20[0-9]{2})\b`)
	ownerRe            = regexp.MustCompile(`(?i)^copyright (?:\(c\) )?(?:(20[0-9]{2}) )?(?:(?:the )?(?:infiniflow|ragflow) authors|infiniflow(?:, inc)?)(?:\.)?(?: all rights reserved\.?)?$`)
	noticeRe           = regexp.MustCompile(`(?i)^(?:copyright\b|©|spdx-|licensed under|license:|permission is hereby granted|redistribution and use|` +
		`warranties, including|the above copyright notice|the software is provided|this file is licensed|without warranties or conditions|you may not use this file)|` +
		`proprietary and confidential|commercial license agreement|\b(?:mit|bsd|gnu|mozilla|isc) (?:public )?license\b`)
	apacheLines = apacheHeaderLines()
)

var defaultTrees = []string{"cmd", "internal", "tools", "test"}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, time.Now()))
}

func run(args []string, stdout, stderr io.Writer, now time.Time) int {
	fs := flag.NewFlagSet("licensecheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fix := fs.Bool("fix", false, "rewrite non-compliant Go files in place")
	all := fs.Bool("all", false, "scan standard repository Go trees (cmd, internal, tools, test)")
	year := fs.String("year", now.UTC().Format("2006"), "fallback copyright year for headers without a year (current UTC year by default)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !yearRe.MatchString(*year) || len(*year) != 4 {
		fmt.Fprintf(stderr, "licensecheck: invalid --year %q (want 4-digit 20xx)\n", *year)
		return 2
	}

	targets := fs.Args()
	if *all {
		if len(targets) > 0 {
			fmt.Fprintln(stderr, "licensecheck: --all cannot be combined with explicit paths")
			return 2
		}
		for _, dir := range defaultTrees {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				targets = append(targets, dir)
			}
		}
	}
	if len(targets) == 0 {
		fmt.Fprintln(stderr, "usage: licensecheck [--fix] [--year YYYY] (--all | <path>...)")
		return 2
	}

	files, err := collectGoFiles(targets)
	if err != nil {
		fmt.Fprintf(stderr, "licensecheck: %v\n", err)
		return 1
	}

	var failures []string
	needsFix := false
	fixedCount := 0
	for _, path := range files {
		info, err := os.Lstat(path)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", path, err))
			continue
		}
		if !info.Mode().IsRegular() {
			failures = append(failures, path+": expected a regular file")
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: read: %v", path, err))
			continue
		}
		result, err := processFile(path, src, *year, *fix)
		if err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", path, err))
			continue
		}
		if result.skipped || result.ok {
			continue
		}
		if *fix {
			if err := replaceFile(path, result.fixed, info.Mode().Perm()); err != nil {
				failures = append(failures, fmt.Sprintf("%s: write: %v", path, err))
				continue
			}
			fixedCount++
			fmt.Fprintf(stdout, "fixed %s\n", path)
		} else {
			needsFix = true
			failures = append(failures, fmt.Sprintf("%s: %s", path, result.reason))
		}
	}

	if len(failures) > 0 {
		fmt.Fprintf(stderr, "licensecheck: %d file(s) failed license header check:\n", len(failures))
		for _, f := range failures {
			fmt.Fprintf(stderr, "  %s\n", f)
		}
		if needsFix {
			fmt.Fprintln(stderr, "Run `go run ./tools/licensecheck --fix -- <files>` to normalize headers.")
		}
		return 1
	}
	if *fix && fixedCount > 0 {
		fmt.Fprintf(stdout, "licensecheck: normalized %d file(s)\n", fixedCount)
	}
	return 0
}

func replaceFile(path string, data []byte, mode fs.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".licensecheck-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}

type fileResult struct {
	skipped bool
	ok      bool
	reason  string
	fixed   []byte
}

// isEnterpriseGoFile matches the repository's CI ownership contract for
// enterprise-only Go files (*_ee.go, *_ee_test.go, *_ee_integration_test.go).
// OSS stub files (*_ee_stub.go) intentionally do not match.
func isEnterpriseGoFile(path string) bool {
	base := filepath.Base(path)
	return strings.HasSuffix(base, "_ee.go") ||
		strings.HasSuffix(base, "_ee_test.go") ||
		strings.HasSuffix(base, "_ee_integration_test.go")
}

// frozenPublishedMigrations lists historical database migration files that were
// published before licensecheck enforcement. tools/migrationcheck forbids any
// modification to published migration files, so these specific files are exempt
// while all newly added migrations (v000019+) remain strictly enforced.
var frozenPublishedMigrations = map[string]bool{
	"internal/migration/v000001_remove_legacy_database_version.go":         true,
	"internal/migration/v000002_sync_log_identity.go":                      true,
	"internal/migration/v000003_dataset_metadata_field.go":                 true,
	"internal/migration/v000005_version_schema_backfill_ee_stub.go":        true,
	"internal/migration/v000007_page_source_doc_ids_ee_stub.go":            true,
	"internal/migration/v000012_zero_copy_source_columns.go":               true,
	"internal/migration/v000013_backfill_source_dir.go":                    true,
	"internal/migration/v000014_role_default_models_ee_stub.go":            true,
	"internal/migration/v000015_normalize_dataset_model_refs.go":           true,
	"internal/migration/v000016_normalize_model_config_ids.go":             true,
	"internal/migration/v000017_repair_json_model_backup_ids.go":           true,
	"internal/migration/v000018_user_tenant_owner_lookup_index_ee_stub.go": true,
}

func isFrozenPublishedMigration(path string) bool {
	cleaned := filepath.ToSlash(filepath.Clean(path))
	if frozenPublishedMigrations[cleaned] {
		return true
	}
	if idx := strings.LastIndex(cleaned, "/internal/migration/"); idx >= 0 {
		return frozenPublishedMigrations[cleaned[idx+1:]]
	}
	return false
}

func shouldSkipPath(path string) bool {
	if isFrozenPublishedMigration(path) {
		return true
	}
	cleaned := filepath.ToSlash(filepath.Clean(path))
	for _, seg := range strings.Split(cleaned, "/") {
		switch seg {
		case "", ".", "..":
			continue
		case "testdata", "vendor", "node_modules", ".git":
			return true
		}
	}
	return false
}

func collectGoFiles(targets []string) ([]string, error) {
	seen := make(map[string]struct{})
	var files []string
	add := func(p string) {
		clean := filepath.Clean(p)
		if !strings.HasSuffix(clean, ".go") || shouldSkipPath(clean) {
			return
		}
		if _, exists := seen[clean]; !exists {
			seen[clean] = struct{}{}
			files = append(files, clean)
		}
	}

	for _, target := range targets {
		info, err := os.Lstat(target)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// Deleted files can occasionally appear in path lists; skip them.
				continue
			}
			return nil, fmt.Errorf("stat %s: %w", target, err)
		}
		if !info.IsDir() {
			add(target)
			continue
		}
		err = filepath.WalkDir(target, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				name := d.Name()
				if p != target && (name == "testdata" || name == "vendor" || name == "node_modules" || name == ".git") {
					return filepath.SkipDir
				}
				return nil
			}
			add(p)
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("walk %s: %w", target, err)
		}
	}
	sort.Strings(files)
	return files, nil
}

// A filename suffix alone does not exclude a file from community builds.
func requiresEE(expr constraint.Expr) bool {
	switch e := expr.(type) {
	case *constraint.TagExpr:
		return e.Tag == "ee"
	case *constraint.AndExpr:
		return requiresEE(e.X) || requiresEE(e.Y)
	case *constraint.OrExpr:
		return requiresEE(e.X) && requiresEE(e.Y)
	}
	return false
}

func processFile(path string, src []byte, defaultYear string, wantFix bool) (fileResult, error) {
	if isFrozenPublishedMigration(path) {
		return fileResult{skipped: true}, nil
	}

	original := src
	src = bytes.TrimPrefix(src, []byte("\uFEFF"))
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		return fileResult{}, fmt.Errorf("parse Go package clause: %w", err)
	}

	pkgOffset := fset.Position(file.Package).Offset
	if pkgOffset < 0 || pkgOffset > len(src) {
		return fileResult{}, fmt.Errorf("invalid package clause offset %d", pkgOffset)
	}

	if isGeneratedFile(file, fset, pkgOffset) {
		return fileResult{skipped: true}, nil
	}

	if isEnterpriseGoFile(path) {
		if !enterpriseLicenseCheckEnabled() || isEnterpriseToolFile(path) {
			return fileResult{skipped: true}, nil
		}
		for _, group := range file.Comments {
			if group == file.Doc {
				continue
			}
			for _, c := range group.List {
				if constraint.IsGoBuild(c.Text) {
					expr, err := constraint.Parse(c.Text)
					if err == nil && requiresEE(expr) {
						return fileResult{skipped: true}, nil
					}
				}
			}
		}
		return fileResult{}, errors.New("enterprise filename requires an ee-only //go:build constraint")
	}

	// Fast compliance check.
	ok, reason := checkCanonical(src, pkgOffset)
	if ok {
		if len(src) != len(original) {
			return fileResult{fixed: src, reason: "remove UTF-8 BOM before license header"}, nil
		}
		return fileResult{ok: true}, nil
	}
	year, err := reviewHeader(file)
	if err != nil {
		return fileResult{}, err
	}
	if !wantFix {
		return fileResult{reason: reason}, nil
	}
	if year == "" {
		year = defaultYear
	}
	fixed, err := normalizeHeader(src, fset, file, pkgOffset, year)
	if err != nil {
		return fileResult{}, err
	}

	// Self-verify the rewritten file before returning it.
	fset2 := token.NewFileSet()
	file2, err := parser.ParseFile(fset2, path, fixed, parser.PackageClauseOnly|parser.ParseComments)
	if err != nil {
		return fileResult{}, fmt.Errorf("internal error: rewritten file failed to parse: %w", err)
	}
	pkgOffset2 := fset2.Position(file2.Package).Offset
	if ok, reason := checkCanonical(fixed, pkgOffset2); !ok {
		return fileResult{}, fmt.Errorf("internal error: rewritten file still non-compliant (%s)", reason)
	}
	return fileResult{ok: false, fixed: fixed}, nil
}

func isGeneratedFile(file *ast.File, fset *token.FileSet, pkgOffset int) bool {
	for _, cg := range file.Comments {
		if fset.Position(cg.End()).Offset > pkgOffset {
			continue
		}
		for _, c := range cg.List {
			if generatedCommentRe.MatchString(c.Text) {
				return true
			}
		}
	}
	return false
}

func checkCanonical(src []byte, pkgOffset int) (bool, string) {
	pre := src[:pkgOffset]
	if bytes.Contains(pre, []byte("\r\n")) {
		return false, "file header contains CRLF line endings; expected LF"
	}
	loc := canonicalRe.FindIndex(pre)
	if loc == nil || loc[0] != 0 {
		return false, "missing or non-canonical Apache-2.0 license header at top of file"
	}
	// Reject double blank lines immediately after the canonical header.
	rest := pre[loc[1]:]
	if len(rest) > 0 && rest[0] == '\n' {
		return false, "extra blank line after license header; expected a single blank line"
	}
	// Ensure no duplicate or conflicting license block appears between the
	// canonical header and the package clause (e.g., after //go:build).
	if containsLicenseMarker(string(rest)) {
		return false, "duplicate or conflicting license comment found before package clause"
	}
	return true, ""
}

func containsLicenseMarker(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if isLicenseMarkerLine(line) {
			return true
		}
	}
	return false
}

func isBuildDirective(text string) bool {
	return strings.HasPrefix(text, "//go:build") || strings.HasPrefix(text, "// +build")
}

func stripCommentPrefix(line string) string {
	s := strings.TrimSpace(line)
	s = strings.TrimPrefix(s, "//")
	s = strings.TrimPrefix(s, "/*")
	s = strings.TrimSuffix(s, "*/")
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "*")
	return strings.TrimSpace(s)
}

func apacheHeaderLines() map[string]bool {
	// Accept exact wording variants found in existing Apache headers.
	// Matching arbitrary prefixes here could remove adjacent documentation.
	lines := map[string]bool{
		"You may obtain a copy of copy of the License at":                                    true,
		"You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0": true,
		`You may not the License is distributed on an "AS IS" BASIS,`:                        true,
		"See the specific language governing permissions and limitations":                    true,
		"under the License.": true,
		"you may not use the file except in compliance with the License.":       true,
		"WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, or express or implied.":  true,
		"you may not use this file except under the License.":                   true,
		"See the License for the specific language of permissions and":          true,
		"Licensed under the Apache License, Version 2.0.":                       true,
		"SPDX-License-Identifier: Apache-2.0":                                   true,
		"Licensed under the Apache License, Version 2.0 (License); you may not": true,
		"use this file except in compliance with the License. You may obtain a": true,
		"copy of the License at http://www.apache.org/licenses/LICENSE-2.0":     true,
		"https://www.apache.org/licenses/LICENSE-2.0":                           true,
	}
	for _, line := range strings.Split(ossHeaderTemplate, "\n") {
		body := stripCommentPrefix(line)
		if body != "" && !strings.Contains(body, "%s") {
			lines[body] = true
		}
	}
	return lines
}

func isLicenseMarkerLine(line string) bool {
	body := stripCommentPrefix(line)
	return noticeRe.MatchString(body) || apacheLines[body]
}

func isLicenseLine(line string) bool {
	body := stripCommentPrefix(line)
	return ownerRe.MatchString(body) || apacheLines[body]
}

func isBareCommentDivider(text string) bool {
	s := strings.TrimSpace(text)
	return s == "//" || s == "*"
}

// Only recognized project notices may be rewritten. A second declaration
// or an unfamiliar license needs a human decision even in check-only mode.
func reviewHeader(file *ast.File) (string, error) {
	var year string
	seenOwner := false
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if strings.HasPrefix(comment.Text, "/*") && containsLicenseMarker(comment.Text) && !blockCommentIsPureLicense(comment.Text) {
				return "", errors.New("mixed license block requires manual review")
			}
			for _, line := range strings.Split(comment.Text, "\n") {
				body := stripCommentPrefix(line)
				if match := ownerRe.FindStringSubmatch(body); match != nil {
					if seenOwner {
						return "", errors.New("multiple copyright notices require manual review")
					}
					seenOwner = true
					year = match[1]
				} else if noticeRe.MatchString(body) && !apacheLines[body] {
					return "", errors.New("unrecognized license or third-party copyright requires manual review")
				}
			}
		}
	}
	return year, nil
}

type byteSpan struct {
	start int
	end   int
}

func normalizeHeader(src []byte, fset *token.FileSet, file *ast.File, pkgOffset int, year string) ([]byte, error) {
	pre := string(src[:pkgOffset])
	hadCRLF := strings.Contains(pre, "\r\n")
	if hadCRLF {
		// Normalize CRLF in the preamble only; re-parse to keep accurate offsets.
		normalized := bytes.ReplaceAll(src[:pkgOffset], []byte("\r\n"), []byte("\n"))
		rebuilt := append(normalized, src[pkgOffset:]...)
		fset2 := token.NewFileSet()
		file2, err := parser.ParseFile(fset2, "", rebuilt, parser.PackageClauseOnly|parser.ParseComments)
		if err != nil {
			return nil, fmt.Errorf("re-parse after LF normalization: %w", err)
		}
		src = rebuilt
		fset = fset2
		file = file2
		pkgOffset = fset.Position(file.Package).Offset
		pre = string(src[:pkgOffset])
	}

	// Collect spans of existing license lines to remove from the pre-package
	// section while preserving build directives and package doc comments.
	var removals []byteSpan
	for _, cg := range file.Comments {
		cgEnd := fset.Position(cg.End()).Offset
		if cgEnd > pkgOffset {
			continue
		}
		groupHasLicense := false
		for _, c := range cg.List {
			if containsLicenseMarker(c.Text) {
				groupHasLicense = true
				break
			}
		}
		if !groupHasLicense {
			continue
		}

		n := len(cg.List)
		remove := make([]bool, n)
		firstLic, lastLic := -1, -1
		for i, c := range cg.List {
			if isLicenseLine(c.Text) || (strings.HasPrefix(c.Text, "/*") && containsLicenseMarker(c.Text)) {
				remove[i] = true
				if firstLic == -1 {
					firstLic = i
				}
				lastLic = i
			}
		}
		if firstLic == -1 {
			continue
		}
		// Include bare "//" lines inside the license span and immediately
		// framing it (above firstLic and below lastLic).
		for i := firstLic; i <= lastLic; i++ {
			if isBareCommentDivider(cg.List[i].Text) {
				remove[i] = true
			}
		}
		for i := firstLic - 1; i >= 0 && isBareCommentDivider(cg.List[i].Text); i-- {
			remove[i] = true
		}
		for i := lastLic + 1; i < n && isBareCommentDivider(cg.List[i].Text); i++ {
			remove[i] = true
		}

		for i, c := range cg.List {
			if !remove[i] {
				continue
			}
			start := fset.Position(c.Pos()).Offset
			end := consumeLineBreak(pre, fset.Position(c.End()).Offset)
			removals = append(removals, byteSpan{start: start, end: end})
		}
	}

	cleanedPre := applyRemovals(pre, removals)
	cleanedPre = tidyPreamble(cleanedPre)

	var out bytes.Buffer
	out.Grow(len(src) + len(ossHeaderTemplate) + 16)
	out.WriteString(renderHeader(year))
	out.WriteByte('\n')
	out.WriteString(cleanedPre)
	out.Write(src[pkgOffset:])
	return out.Bytes(), nil
}

func blockCommentIsPureLicense(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		body := stripCommentPrefix(line)
		if body == "" {
			continue
		}
		if !isLicenseLine(line) {
			return false
		}
	}
	return true
}

func consumeLineBreak(s string, pos int) int {
	if pos < len(s) && s[pos] == '\n' {
		return pos + 1
	}
	return pos
}

func applyRemovals(s string, removals []byteSpan) string {
	if len(removals) == 0 {
		return s
	}
	sort.Slice(removals, func(i, j int) bool {
		if removals[i].start != removals[j].start {
			return removals[i].start < removals[j].start
		}
		return removals[i].end < removals[j].end
	})
	var b strings.Builder
	cursor := 0
	for _, sp := range removals {
		if sp.start < cursor {
			continue
		}
		b.WriteString(s[cursor:sp.start])
		cursor = sp.end
	}
	b.WriteString(s[cursor:])
	return b.String()
}

// tidyPreamble cleans up blank lines left behind after stripping an old
// license block while preserving build-constraint spacing and doc comments.
func tidyPreamble(pre string) string {
	if strings.TrimSpace(pre) == "" {
		return ""
	}
	lines := strings.Split(pre, "\n")
	// Preserve whether the original preamble ended with a blank line right
	// before `package` (for instance, a detached comment or build constraint).
	// Remember Split on "...\n\n" yields ["...", "", ""].
	trailingBlank := false
	if len(lines) >= 2 && strings.TrimSpace(lines[len(lines)-1]) == "" && strings.TrimSpace(lines[len(lines)-2]) == "" {
		trailingBlank = true
	}

	var kept []string
	prevBlank := true // drop leading blank lines
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			if !prevBlank {
				kept = append(kept, "")
				prevBlank = true
			}
			continue
		}
		kept = append(kept, l)
		prevBlank = false
	}
	// Strip trailing empty entries; we re-add the exact trailing newline(s) below.
	for len(kept) > 0 && kept[len(kept)-1] == "" {
		kept = kept[:len(kept)-1]
	}
	if len(kept) == 0 {
		return ""
	}

	lastLine := strings.TrimSpace(kept[len(kept)-1])
	// Go build directives must be separated from the package clause by a blank line.
	if isBuildDirective(lastLine) {
		trailingBlank = true
	}

	var out strings.Builder
	for _, l := range kept {
		out.WriteString(l)
		out.WriteByte('\n')
	}
	if trailingBlank {
		out.WriteByte('\n')
	}
	return out.String()
}
