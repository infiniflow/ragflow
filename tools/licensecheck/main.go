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
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const defaultCopyrightYear = "2026"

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

type headerSpec struct {
	name        string
	template    string
	canonicalRe *regexp.Regexp
	defaultYear string
}

func (s headerSpec) render(year string) string {
	if year == "" {
		year = s.defaultYear
	}
	return fmt.Sprintf(s.template, year)
}

func buildHeaderSpec(name, template, defaultYear string) headerSpec {
	parts := strings.Split(template, "%s")
	var pat strings.Builder
	pat.WriteString(`\A`)
	for i, part := range parts {
		if i > 0 {
			pat.WriteString(`20[0-9]{2}`)
		}
		pat.WriteString(regexp.QuoteMeta(part))
	}
	// Require exactly one blank line separating the license block from whatever
	// follows (build constraints, package doc comment, or package clause).
	pat.WriteString(`\n`)
	return headerSpec{
		name:        name,
		template:    template,
		canonicalRe: regexp.MustCompile(pat.String()),
		defaultYear: defaultYear,
	}
}

var (
	ossHeaderSpec = buildHeaderSpec("Apache-2.0", ossHeaderTemplate, defaultCopyrightYear)

	// Official Go generated-file marker (https://go.dev/s/generatedcode).
	generatedCommentRe = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)
	yearRe             = regexp.MustCompile(`\b(20[0-9]{2})\b`)
	// Lines that unequivocally belong to a license or copyright header block.
	licenseMarkerRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)licensed under the apache license`),
		regexp.MustCompile(`(?i)spdx-license-identifier\s*:`),
		regexp.MustCompile(`(?i)http://www\.apache\.org/licenses/license-2\.0`),
		regexp.MustCompile(`(?i)https://www\.apache\.org/licenses/license-2\.0`),
		regexp.MustCompile(`(?i)limitations under the license\.`),
		regexp.MustCompile(`(?i)without warranties or conditions of any kind`),
		regexp.MustCompile(`(?i)proprietary and confidential`),
		regexp.MustCompile(`(?i)commercial license agreement`),
		regexp.MustCompile(`(?i)unauthorized copying,\s*modification,\s*distribution`),
		regexp.MustCompile(`(?i)copyright\s+(\(c\)\s+)?(20[0-9]{2}\s+)?(the\s+)?(infiniflow|ragflow)`),
	}
	licenseLineRes = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^\s*copyright\b`),
		regexp.MustCompile(`(?i)^\s*spdx-license-identifier\s*:`),
		regexp.MustCompile(`(?i)^\s*licensed under\b`),
		regexp.MustCompile(`(?i)^\s*(you may not )?use this file except in compliance`),
		regexp.MustCompile(`(?i)^\s*(you may obtain a )?copy of the license at\b`),
		regexp.MustCompile(`(?i)^\s*https?://www\.apache\.org/licenses/license-2\.0`),
		regexp.MustCompile(`(?i)^\s*unless required by applicable law or agreed to in writing`),
		regexp.MustCompile(`(?i)^\s*distributed under the license is distributed on an`),
		regexp.MustCompile(`(?i)^\s*without warranties or conditions of any kind`),
		regexp.MustCompile(`(?i)^\s*see the license for the specific language governing`),
		regexp.MustCompile(`(?i)^\s*limitations under the license\.?\s*$`),
		// Malformed MIT/BSD boilerplate occasionally pasted into Apache headers.
		regexp.MustCompile(`(?i)^\s*including without limitation the rights`),
		regexp.MustCompile(`(?i)^\s*publish,\s*distribute,\s*sublicense`),
		regexp.MustCompile(`(?i)^\s*and to permit persons to whom the software`),
		regexp.MustCompile(`(?i)^\s*subject to the following conditions`),
		regexp.MustCompile(`(?i)^\s*the above copyright notice`),
		regexp.MustCompile(`(?i)^\s*in all copies or substantial portions`),
		regexp.MustCompile(`(?i)^\s*the software is provided`),
		regexp.MustCompile(`(?i)^\s*express or implied,\s*including`),
		regexp.MustCompile(`(?i)^\s*warranties,\s*including`),
		regexp.MustCompile(`(?i)^\s*(merchantability|fitness for a particular purpose)`),
		regexp.MustCompile(`(?i)^\s*noninfringement\.?\s+in no event`),
		regexp.MustCompile(`(?i)^\s*authors or copyright holders`),
		regexp.MustCompile(`(?i)^\s*liable for any claim`),
		regexp.MustCompile(`(?i)^\s*liability,\s*whether in an action`),
		regexp.MustCompile(`(?i)^\s*(of contract,\s*tort|from,\s*out of or in connection)`),
		regexp.MustCompile(`(?i)^\s*(with the software or the use|dealings in the software)`),
		regexp.MustCompile(`(?i)proprietary and confidential`),
		regexp.MustCompile(`(?i)commercial license agreement`),
		regexp.MustCompile(`(?i)^\s*this file is (part of|licensed under)\b`),
		regexp.MustCompile(`(?i)^\s*not sold, under\b`),
		regexp.MustCompile(`(?i)^\s*unauthorized copying,\s*modification,\s*distribution`),
		regexp.MustCompile(`(?i)^\s*file,\s*via any medium,\s*is strictly prohibited\.?\s*$`),
		regexp.MustCompile(`(?i)^\s*portions of this file may incorporate code\b`),
		regexp.MustCompile(`(?i)^\s*which is licensed under the apache license`),
		regexp.MustCompile(`(?i)^\s*for commercial licensing inquiries:`),
		regexp.MustCompile(`(?i)^\s*all rights reserved\.?\s*$`),
	}
)

var defaultTrees = []string{"cmd", "internal", "tools", "test"}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("licensecheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fix := fs.Bool("fix", false, "rewrite non-compliant Go files in place")
	all := fs.Bool("all", false, "scan standard repository Go trees (cmd, internal, tools, test)")
	year := fs.String("year", defaultCopyrightYear, "default 4-digit copyright year for newly inserted headers")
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
	fixedCount := 0
	for _, path := range files {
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
			info, statErr := os.Stat(path)
			mode := os.FileMode(0o644)
			if statErr == nil {
				mode = info.Mode().Perm()
			}
			if err := os.WriteFile(path, result.fixed, mode); err != nil {
				failures = append(failures, fmt.Sprintf("%s: write: %v", path, err))
				continue
			}
			fixedCount++
			fmt.Fprintf(stdout, "fixed %s\n", path)
		} else {
			failures = append(failures, fmt.Sprintf("%s: %s", path, result.reason))
		}
	}

	if len(failures) > 0 {
		fmt.Fprintf(stderr, "licensecheck: %d file(s) failed license header check:\n", len(failures))
		for _, f := range failures {
			fmt.Fprintf(stderr, "  %s\n", f)
		}
		fmt.Fprintln(stderr, "Run `go run ./tools/licensecheck --fix -- <files>` to normalize headers.")
		return 1
	}
	if *fix && fixedCount > 0 {
		fmt.Fprintf(stdout, "licensecheck: normalized %d file(s)\n", fixedCount)
	}
	return 0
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

func shouldSkipPath(path string) bool {
	cleaned := filepath.ToSlash(filepath.Clean(path))
	for _, seg := range strings.Split(cleaned, "/") {
		switch seg {
		case "", ".", "..":
			continue
		case "testdata", "vendor", "node_modules", ".git":
			return true
		default:
			if strings.HasPrefix(seg, ".") {
				return true
			}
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
		info, err := os.Stat(target)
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
				if p != target && (name == "testdata" || name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".")) {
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

func selectSpec(path string) (headerSpec, bool) {
	if isEnterpriseGoFile(path) {
		return enterpriseHeaderSpec()
	}
	return ossHeaderSpec, true
}

func processFile(path string, src []byte, defaultYear string, wantFix bool) (fileResult, error) {
	spec, active := selectSpec(path)
	if !active {
		return fileResult{skipped: true}, nil
	}
	if defaultYear != "" {
		spec.defaultYear = defaultYear
	}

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

	// Fast compliance check.
	if ok, reason := checkCanonical(src, pkgOffset, spec); ok {
		return fileResult{ok: true}, nil
	} else if !wantFix {
		return fileResult{ok: false, reason: reason}, nil
	}

	fixed, err := normalizeHeader(src, fset, file, pkgOffset, spec)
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
	if ok, reason := checkCanonical(fixed, pkgOffset2, spec); !ok {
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

func checkCanonical(src []byte, pkgOffset int, spec headerSpec) (bool, string) {
	pre := src[:pkgOffset]
	if bytes.Contains(pre, []byte("\r\n")) {
		return false, "file header contains CRLF line endings; expected LF"
	}
	loc := spec.canonicalRe.FindIndex(pre)
	if loc == nil || loc[0] != 0 {
		return false, fmt.Sprintf("missing or non-canonical %s license header at top of file", spec.name)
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

func isLicenseMarkerLine(line string) bool {
	if isBuildDirective(strings.TrimSpace(line)) {
		return false
	}
	body := stripCommentPrefix(line)
	if body == "" {
		return false
	}
	for _, re := range licenseMarkerRes {
		if re.MatchString(body) {
			return true
		}
	}
	return false
}

func isLicenseLine(line string) bool {
	if isBuildDirective(strings.TrimSpace(line)) {
		return false
	}
	body := stripCommentPrefix(line)
	if body == "" {
		return false
	}
	for _, re := range licenseLineRes {
		if re.MatchString(body) {
			return true
		}
	}
	return false
}

func isBareCommentDivider(text string) bool {
	s := strings.TrimSpace(text)
	return s == "//" || s == "*"
}

func hasThirdPartyCopyright(file *ast.File, fset *token.FileSet, pkgOffset int) bool {
	for _, cg := range file.Comments {
		if fset.Position(cg.End()).Offset > pkgOffset {
			continue
		}
		for _, c := range cg.List {
			for _, line := range strings.Split(c.Text, "\n") {
				body := stripCommentPrefix(line)
				low := strings.ToLower(body)
				// Match actual copyright declarations ("Copyright ...") rather than
				// boilerplate prose ("The above copyright notice...", "COPYRIGHT HOLDERS").
				if strings.HasPrefix(low, "copyright") &&
					!strings.Contains(low, "infiniflow") &&
					!strings.Contains(low, "ragflow") {
					return true
				}
			}
		}
	}
	return false
}

func extractCopyrightYear(file *ast.File, fset *token.FileSet, pkgOffset int) string {
	for _, cg := range file.Comments {
		if fset.Position(cg.End()).Offset > pkgOffset {
			continue
		}
		for _, c := range cg.List {
			for _, line := range strings.Split(c.Text, "\n") {
				body := stripCommentPrefix(line)
				low := strings.ToLower(body)
				if strings.Contains(low, "copyright") &&
					(strings.Contains(low, "infiniflow") || strings.Contains(low, "ragflow")) {
					if m := yearRe.FindStringSubmatch(body); len(m) == 2 {
						return m[1]
					}
				}
			}
		}
	}
	return ""
}

type byteSpan struct {
	start int
	end   int
}

func normalizeHeader(src []byte, fset *token.FileSet, file *ast.File, pkgOffset int, spec headerSpec) ([]byte, error) {
	if hasThirdPartyCopyright(file, fset, pkgOffset) {
		return nil, errors.New("third-party copyright header requires manual review")
	}

	year := extractCopyrightYear(file, fset, pkgOffset)
	if year == "" {
		year = spec.defaultYear
	}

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

		// Handle /* ... */ block comments.
		if len(cg.List) == 1 && strings.HasPrefix(cg.List[0].Text, "/*") {
			if !blockCommentIsPureLicense(cg.List[0].Text) {
				return nil, errors.New("block comment mixes license text with other comments; requires manual review")
			}
			start := fset.Position(cg.Pos()).Offset
			end := consumeLineBreak(pre, cgEnd)
			removals = append(removals, byteSpan{start: start, end: end})
			continue
		}

		// Handle // line comment groups line-by-line so an attached build
		// directive or doc comment in the same group is never dropped.
		n := len(cg.List)
		remove := make([]bool, n)
		firstLic, lastLic := -1, -1
		for i, c := range cg.List {
			if isLicenseLine(c.Text) {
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
	out.Grow(len(src) + len(spec.template) + 16)
	out.WriteString(spec.render(year))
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
