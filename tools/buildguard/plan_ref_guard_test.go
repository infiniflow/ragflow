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

// stalePlanRefs match citations of uncommitted or deleted planning/design
// documents and internal plan section numbers. Comments citing these point at
// files that do not exist in the repository, so readers cannot follow them;
// state the invariant or behavior directly instead.
var stalePlanRefs = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\.claude/plans/`),
	regexp.MustCompile(`(?i)\.omc/`),
	regexp.MustCompile(`(?i)\bPORT_PLAN\.md\b`),
	regexp.MustCompile(`(?i)\bPROGRESS_LOG_RESUME_PLAN\b`),
	regexp.MustCompile(`(?i)\bagent-go-port-design\.md\b`),
	regexp.MustCompile(`(?i)\bknowledge_compile_design\.md\b`),
	regexp.MustCompile(`(?i)\bport-rag-flow-pipeline-to-go\.md\b`),
	regexp.MustCompile(`(?i)\bclaim_evidence\.md\b`),
	regexp.MustCompile(`(?i)\bDEPLOY_CONTRACT\.md\b`),
	regexp.MustCompile(`(?i)\btasks/(?:202[0-9]-|agentic_search_port_plan\.md)`),
	regexp.MustCompile(`(?i)\bplans/202[0-9]`),
	regexp.MustCompile(`(?i)\bplan\s*(?:Â)?§`),
	regexp.MustCompile(`(?i)\bdesign(?:\s+doc)?\s*(?:section\s+[0-9]|§[0-9]|G[0-9]+/§)`),
	regexp.MustCompile(`(?i)\bgap[- ]analysis\s*§`),
}

// TestNoStalePlanReferencesInProductionGoComments guards the cleanup contract:
// production Go comments under internal/ and cmd/ must state behavior and
// invariants directly instead of pointing at non-existent planning documents
// or internal plan section numbers. Standard specification citations (such as
// "RFC 2046 §5.1" or "XML 1.0 §2.8") are unaffected.
func TestNoStalePlanReferencesInProductionGoComments(t *testing.T) {
	offenders, err := scanStalePlanComments(repoRoot(t))
	if err != nil {
		t.Fatalf("scan comments: %v", err)
	}
	if len(offenders) > 0 {
		t.Errorf("%d production Go comments still cite missing plan/design docs; state the invariant directly instead:\n  %s",
			len(offenders), strings.Join(offenders, "\n  "))
	}
}

func TestStalePlanRefMatcher(t *testing.T) {
	mustMatch := []string{
		"// See .claude/plans/agent-go-port.md §2.11.4",
		"// Per PORT_PLAN.md §3.3",
		"// See plan §4.2.b for details",
		"// Dataflow canvases are versioned (design section 6.2).",
		"// Version PATCH endpoint (design G2/§4.4).",
		"// See gap-analysis §11.6.4",
		"// See tasks/2026-08-07-wiki-duplicates-research.md §5.1",
		"// See plans/20261016-decision-model-judge-task.md §9",
		"// See DEPLOY_CONTRACT.md §3.4",
	}
	for _, comment := range mustMatch {
		if !matchesStalePlanRef(comment) {
			t.Errorf("expected stale plan matcher to flag %q", comment)
		}
	}

	mustAllow := []string{
		"// Default is message/rfc822 (RFC 2046 §5.1).",
		"// XML declarations appear only at the start of a document (XML 1.0 §2.8).",
		"// Per-variant fine-grained columns (conf/infinity_mapping.json §45–97).",
		"// Polling interval is fixed at 500ms.",
	}
	for _, comment := range mustAllow {
		if matchesStalePlanRef(comment) {
			t.Errorf("expected stale plan matcher to allow %q", comment)
		}
	}
}

func matchesStalePlanRef(comment string) bool {
	for _, ref := range stalePlanRefs {
		if ref.MatchString(comment) {
			return true
		}
	}
	return false
}

// scanStalePlanComments parses the comments of every production Go file under
// internal and cmd and returns the ones matching stalePlanRefs.
func scanStalePlanComments(root string) ([]string, error) {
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
			for _, group := range file.Comments {
				for _, comment := range group.List {
					if matchesStalePlanRef(comment.Text) {
						pos := fset.Position(comment.Pos())
						offenders = append(offenders, pos.String()+": "+comment.Text)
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
