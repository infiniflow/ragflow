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

// staleReviewAndPRRefs match PR numbers, issue numbers, and code-review
// round/tool citations that do not belong in production Go comments.
var staleReviewAndPRRefs = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bPR\s*#[0-9]+`),
	regexp.MustCompile(`(?i)\bissue\s*#[0-9]+`),
	regexp.MustCompile(`(?i)infiniflow/ragflow#[0-9]+`),
	regexp.MustCompile(`(?i)\bCodeRabbit\b`),
	regexp.MustCompile(`(?i)\breview\s+(?:Major|round)\b`),
	regexp.MustCompile(`finding\s+[③④]`),
	regexp.MustCompile(`#[12][0-9]{4}\b`),
}

// isAllowedVersionWindowComment preserves historical schema-release windows
// (such as dao/migration.go naming the release window that created an index).
func isAllowedVersionWindowComment(relPath, text string) bool {
	return filepath.ToSlash(relPath) == "internal/dao/migration.go" &&
		strings.Contains(text, "#13922 and #15460")
}

// TestNoStalePRAndReviewRefsInProductionGoComments ensures production Go
// comments under internal/ and cmd/ explain invariants directly rather than
// citing PR numbers, issue numbers, or code-review rounds.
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
					if isAllowedVersionWindowComment(rel, comment.Text) {
						continue
					}
					for _, ref := range staleReviewAndPRRefs {
						if ref.MatchString(comment.Text) {
							pos := fset.Position(comment.Pos())
							offenders = append(offenders, pos.String()+": "+comment.Text)
							break
						}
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
		t.Errorf("%d production Go comments cite PRs, issues, or review rounds; state the behavior contract instead:\n  %s",
			len(offenders), strings.Join(offenders, "\n  "))
	}
}
