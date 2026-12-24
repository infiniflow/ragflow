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

package buildguard

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// staleReviewAndPRRefs match PR numbers, issue numbers, code-review
// round/tool citations, and benchmark question IDs that do not belong in
// production Go comments.
var staleReviewAndPRRefs = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bPR\s*#[0-9]+`),
	regexp.MustCompile(`(?i)\bissue\s*#[0-9]+`),
	regexp.MustCompile(`(?i)\b[\w.-]+/[\w.-]+#[0-9]+\b`),
	regexp.MustCompile(`(?i)\boffice_oxide#[0-9]+\b`),
	regexp.MustCompile(`(?i)\bCodeRabbit\b`),
	regexp.MustCompile(`(?i)\bPR\s+review\b`),
	regexp.MustCompile(`(?i)\breview\s+(?:Major|Minor|Critical|Blocker|round|issue|fix|finding)\b`),
	regexp.MustCompile(`(?i)\breview\s*:`),
	regexp.MustCompile(`(?i)\bfinding\s+[0-9③④]`),
	regexp.MustCompile(`\bq[0-9]{1,4}\b`),
	regexp.MustCompile(`#[12][0-9]{4}\b`),
}

// stripAllowedVersionWindowRef removes only the preserved historical schema
// release-window reference in internal/dao/migration.go so any other stale
// citation in the same comment is still caught.
func stripAllowedVersionWindowRef(relPath, text string) string {
	if filepath.ToSlash(relPath) == "internal/dao/migration.go" {
		return strings.ReplaceAll(text, "#13922 and #15460", "")
	}
	return text
}

func matchesStaleReviewOrPRRef(relPath, text string) bool {
	cleaned := stripAllowedVersionWindowRef(relPath, text)
	for _, ref := range staleReviewAndPRRefs {
		if ref.MatchString(cleaned) {
			return true
		}
	}
	return false
}

// TestNoStalePRAndReviewRefsInProductionGoComments ensures production Go
// comments under internal/ and cmd/ explain invariants directly rather than
// citing PR numbers, issue numbers, code-review rounds, or benchmark IDs.
func TestNoStalePRAndReviewRefsInProductionGoComments(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	var offenders []string

	for _, tree := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				switch d.Name() {
				case "vendor", "node_modules", "testdata":
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			for _, group := range file.Comments {
				for _, comment := range group.List {
					if matchesStaleReviewOrPRRef(rel, comment.Text) {
						pos := fset.Position(comment.Pos())
						offenders = append(offenders, pos.String()+": "+comment.Text)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("scan comments: %v", err)
		}
	}
	if len(offenders) > 0 {
		t.Errorf("%d production Go comments cite PRs, issues, review rounds, or benchmark IDs; state the behavior contract instead:\n  %s",
			len(offenders), strings.Join(offenders, "\n  "))
	}
}

func TestMatchesStaleReviewOrPRRef(t *testing.T) {
	cases := []struct {
		name    string
		relPath string
		text    string
		want    bool
	}{
		{name: "pr number", relPath: "internal/foo.go", text: "// see PR #1234", want: true},
		{name: "issue number", relPath: "internal/foo.go", text: "// fixes issue #45", want: true},
		{name: "ragflow repo ref", relPath: "internal/foo.go", text: "// infiniflow/ragflow#99", want: true},
		{name: "external owner repo ref", relPath: "internal/foo.go", text: "// yfedoseev/office_oxide#455", want: true},
		{name: "external repo ref", relPath: "internal/foo.go", text: "// (office_oxide#455)", want: true},
		{name: "coderabbit", relPath: "internal/foo.go", text: "// CodeRabbit feedback", want: true},
		{name: "pr review blocker", relPath: "internal/foo.go", text: "// (PR review Blocker)", want: true},
		{name: "review issue", relPath: "internal/foo.go", text: "// (review issue 2)", want: true},
		{name: "review minor", relPath: "internal/foo.go", text: "// (review Minor)", want: true},
		{name: "review fix", relPath: "internal/foo.go", text: "// (review fix)", want: true},
		{name: "review colon", relPath: "internal/foo.go", text: "// (review: merge duplicates)", want: true},
		{name: "finding number", relPath: "internal/foo.go", text: "// Finding 1", want: true},
		{name: "finding circled", relPath: "internal/foo.go", text: "// finding ③", want: true},
		{name: "benchmark id", relPath: "internal/foo.go", text: "// observed on q156", want: true},
		{name: "bare five-digit pr", relPath: "internal/foo.go", text: "// added in #23825", want: true},
		{name: "version without issue allowed", relPath: "internal/foo.go", text: "// Recovers table structure (office_oxide/go v0.1.9)", want: false},
		{name: "migration release window allowed", relPath: "internal/dao/migration.go", text: "// #13922 and #15460 declared through uniqueIndex tags", want: false},
		{name: "migration window does not exempt extra pr ref", relPath: "internal/dao/migration.go", text: "// #13922 and #15460; see PR #23825", want: true},
		{name: "migration window not allowed elsewhere", relPath: "internal/foo.go", text: "// #13922 and #15460", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchesStaleReviewOrPRRef(tc.relPath, tc.text); got != tc.want {
				t.Errorf("matchesStaleReviewOrPRRef(%q, %q) = %v, want %v", tc.relPath, tc.text, got, tc.want)
			}
		})
	}
}
