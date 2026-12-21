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

// stalePipelinePythonRefs match citations of removed Python agent, ingestion,
// parser, and deepdoc modules that have been eliminated from production Go
// comments.
var stalePipelinePythonRefs = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bpdf_parser\.py\b`),
	regexp.MustCompile(`(?i)rag/flow/`),
	regexp.MustCompile(`(?i)\blayout_recognizer\.py\b`),
	regexp.MustCompile(`(?i)\btable_structure_recognizer\.py\b`),
	regexp.MustCompile(`(?i)agent/canvas\.py`),
	regexp.MustCompile(`(?i)\bexcel_parser\.py\b`),
	regexp.MustCompile(`(?i)\bdocx_parser\.py\b`),
	regexp.MustCompile(`(?i)\bppt_parser\.py\b`),
	regexp.MustCompile(`(?i)\btxt_parser\.py\b`),
	regexp.MustCompile(`(?i)\bmarkdown_parser\.py\b`),
	regexp.MustCompile(`(?i)\bocr\.py\b`),
	regexp.MustCompile(`(?i)\bfillup\.py\b`),
}

// TestNoStalePipelinePythonRefsInProductionGoComments ensures cleared Python
// pipeline/deepdoc/agent file citations do not reappear in production Go
// comments under internal/ or cmd/.
func TestNoStalePipelinePythonRefsInProductionGoComments(t *testing.T) {
	fset := token.NewFileSet()
	var offenders []string

	for _, tree := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(repoRoot(t), tree), func(path string, d os.DirEntry, err error) error {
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
			for _, group := range file.Comments {
				for _, comment := range group.List {
					for _, ref := range stalePipelinePythonRefs {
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
		t.Errorf("%d production Go comments still cite removed Python pipeline/deepdoc files; state the behavior contract instead:\n  %s",
			len(offenders), strings.Join(offenders, "\n  "))
	}
}
