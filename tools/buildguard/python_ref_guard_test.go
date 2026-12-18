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

// stalePythonRefs match citations of the removed Python tree. A Go comment
// citing one of them points at a file that no longer exists, so the rationale
// it carries can no longer be followed. Word boundaries keep model names such
// as "PDFMinerU" from being mistaken for the removed PDF library.
var stalePythonRefs = []*regexp.Regexp{
	regexp.MustCompile(`(?i)api/apps`),
	regexp.MustCompile(`(?i)api/db`),
	regexp.MustCompile(`(?i)rag/svr`),
	regexp.MustCompile(`(?i)db_models\.py`),
	regexp.MustCompile(`(?i)bot_api\.py`),
	regexp.MustCompile(`(?i)dialog_service\.py`),
	regexp.MustCompile(`(?i)chat_api\.py`),
	regexp.MustCompile(`(?i)dataset_api_service\.py`),
	regexp.MustCompile(`(?i)provider_api_service\.py`),
	regexp.MustCompile(`(?i)chunk_api\.py`),
	regexp.MustCompile(`(?i)canvas_service\.py`),
	regexp.MustCompile(`(?i)memory/services/`),
	regexp.MustCompile(`(?i)\bpeewee\b`),
	regexp.MustCompile(`(?i)\bpdfminer\b`),
}

// TestNoStalePythonTreeReferencesInGoComments guards the cleanup contract:
// Go comments must state the behavior directly instead of pointing readers at
// paths under the deleted Python implementation. The sweep covers both
// production and test files because the stale pointers lived in both.
func TestNoStalePythonTreeReferencesInGoComments(t *testing.T) {
	offenders, err := scanStalePythonComments(repoRoot(t))
	if err != nil {
		t.Fatalf("scan comments: %v", err)
	}
	if len(offenders) > 0 {
		t.Errorf("%d Go comments still cite the removed Python tree; state the behavior contract instead:\n  %s",
			len(offenders), strings.Join(offenders, "\n  "))
	}
}

// scanStalePythonComments parses the comments of every Go file under internal
// and cmd and returns the ones that still cite the removed Python tree.
func scanStalePythonComments(root string) ([]string, error) {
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
			if !strings.HasSuffix(path, ".go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				return err
			}
			for _, group := range file.Comments {
				for _, comment := range group.List {
					for _, ref := range stalePythonRefs {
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
			return nil, err
		}
	}
	return offenders, nil
}
