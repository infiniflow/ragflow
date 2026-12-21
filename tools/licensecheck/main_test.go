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

package main

import (
	"bytes"
	"go/parser"
	"go/printer"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func canonicalOSS(year string) string {
	return renderHeader(year) + "\n"
}

func stripCommentsAST(t *testing.T, src []byte) string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "test.go", src, 0)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var buf bytes.Buffer
	if err := printer.Fprint(&buf, fset, f); err != nil {
		t.Fatalf("print: %v", err)
	}
	return buf.String()
}

func TestProcessFileOSS(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		input       string
		wantOK      bool
		wantSkipped bool
		wantErr     string
		wantFixed   string
	}{
		{
			name:      "remove BOM before canonical header",
			path:      "internal/foo/bom.go",
			input:     "\uFEFF" + canonicalOSS("2025") + "package foo\n",
			wantFixed: canonicalOSS("2025") + "package foo\n",
		},
		{
			name:   "canonical 2026 passes",
			path:   "internal/foo/bar.go",
			input:  canonicalOSS("2026") + "package foo\n",
			wantOK: true,
		},
		{
			name:   "canonical 2025 passes",
			path:   "internal/foo/bar.go",
			input:  canonicalOSS("2025") + "//go:build cgo\n\npackage foo\n",
			wantOK: true,
		},
		{
			name:      "missing header prepends canonical 2026",
			path:      "internal/foo/bar.go",
			input:     "package foo\n\nfunc F() {}\n",
			wantFixed: canonicalOSS("2026") + "package foo\n\nfunc F() {}\n",
		},
		{
			name:      "missing header with build tag keeps build tag after header",
			path:      "internal/foo/bar.go",
			input:     "//go:build cgo\n\npackage foo\n",
			wantFixed: canonicalOSS("2026") + "//go:build cgo\n\npackage foo\n",
		},
		{
			name: "build tag before license moves license to top",
			path: "internal/capability/capability_default.go",
			input: "//go:build !desktop\n\n" +
				"// Copyright 2025 The InfiniFlow Authors. All Rights Reserved.\n" +
				"//\n" +
				"// Licensed under the Apache License, Version 2.0 (the \"License\");\n" +
				"// limitations under the License.\n\n" +
				"package capability\n",
			wantFixed: canonicalOSS("2025") + "//go:build !desktop\n\npackage capability\n",
		},
		{
			name: "spdx short header normalized to canonical",
			path: "internal/entity/models/ocr_mime.go",
			input: "// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.\n" +
				"// SPDX-License-Identifier: Apache-2.0\n\n" +
				"package models\n",
			wantFixed: canonicalOSS("2026") + "package models\n",
		},
		{
			name: "block comment license normalized to canonical",
			path: "internal/utility/path.go",
			input: "/*\nCopyright 2026 The InfiniFlow Authors\n\n" +
				"Licensed under the Apache License, Version 2.0 (the \"License\");\n" +
				"limitations under the License.\n*/\n\n" +
				"package utility\n",
			wantFixed: canonicalOSS("2026") + "package utility\n",
		},
		{
			name: "license attached to package clause without blank line is separated",
			path: "internal/ingestion/task/debug_result_dsl.go",
			input: "// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.\n" +
				"//\n" +
				"// Licensed under the Apache License, Version 2.0 (the \"License\");\n" +
				"// limitations under the License.\n" +
				"package task\n",
			wantFixed: canonicalOSS("2026") + "package task\n",
		},
		{
			name: "doc comment merged into license group is preserved",
			path: "internal/ingestion/component/chunker/manual.go",
			input: "// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.\n" +
				"//\n" +
				"// Licensed under the Apache License, Version 2.0 (the \"License\");\n" +
				"//\tlimitations under the License.\n" +
				"//\n" +
				"// ManualChunker groups adjacent records by heading.\n" +
				"package chunker\n",
			wantFixed: canonicalOSS("2026") + "// ManualChunker groups adjacent records by heading.\npackage chunker\n",
		},
		{
			name: "build tag merged directly under license group is preserved",
			path: "internal/foo/bar.go",
			input: "//\n" +
				"// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.\n" +
				"// Licensed under the Apache License, Version 2.0 (the \"License\");\n" +
				"//\n" +
				"//go:build cgo\n\n" +
				"package foo\n",
			wantFixed: canonicalOSS("2026") + "//go:build cgo\n\npackage foo\n",
		},
		{
			name: "proprietary header requires review",
			path: "internal/cli/admin_command_test.go",
			input: "//\n" +
				"//  Copyright (c) 2026 InfiniFlow. All rights reserved.\n" +
				"//\n" +
				"//  Proprietary and Confidential.\n" +
				"//\n" +
				"//  This file is licensed under a Commercial License Agreement.\n" +
				"//  Unauthorized copying, modification, distribution, or disclosure of this\n" +
				"//  file, via any medium, is strictly prohibited.\n" +
				"//\n\n" +
				"package cli\n",
			wantErr: "manual review",
		},
		{
			name: "missing copyright line normalized",
			path: "internal/server/deepdoc/stub.go",
			input: "//\n" +
				"//  Licensed under the Apache License, Version 2.0 (the \"License\");\n" +
				"//  limitations under the License.\n" +
				"//\n\n" +
				"package deepdoc\n",
			wantFixed: canonicalOSS("2026") + "package deepdoc\n",
		},
		{
			name:      "extra blank line after canonical header rejected and fixed",
			path:      "internal/foo/bar.go",
			input:     canonicalOSS("2026") + "\npackage foo\n",
			wantFixed: canonicalOSS("2026") + "package foo\n",
		},
		{
			name:        "generated file is skipped",
			path:        "internal/foo/zz_generated.go",
			input:       "// Code generated by protoc-gen-go. DO NOT EDIT.\n\npackage foo\n",
			wantSkipped: true,
		},
		{
			name:      "oss ee_stub file is checked as OSS",
			path:      "internal/migration/v000005_backfill_ee_stub.go",
			input:     "//go:build !ee\n\npackage migration\n",
			wantFixed: canonicalOSS("2026") + "//go:build !ee\n\npackage migration\n",
		},
		{
			name: "reflowed apache header normalized",
			path: "internal/tokenizer/message_fit.go",
			input: "//\n" +
				"//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.\n" +
				"//\n" +
				"//  Licensed under the Apache License, Version 2.0 (License); you may not\n" +
				"//  use this file except in compliance with the License. You may obtain a\n" +
				"//  copy of the License at http://www.apache.org/licenses/LICENSE-2.0\n" +
				"//\n\n" +
				"package tokenizer\n",
			wantFixed: canonicalOSS("2026") + "package tokenizer\n",
		},
		{
			name: "mixed MIT and Apache terms require review",
			path: "internal/parser/parser/delimiter.go",
			input: "//\n" +
				"// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.\n" +
				"//\n" +
				"// Licensed under the Apache License, Version 2.0 (the \"License\");\n" +
				"// you may not use this file except in compliance with the License.\n" +
				"// You may obtain a copy of the License at\n" +
				"//\n" +
				"//      http://www.apache.org/licenses/LICENSE-2.0\n" +
				"//\n" +
				"// Unless required by applicable law or agreed to in writing, software\n" +
				"// distributed under the License is distributed on an \"AS IS\" BASIS,\n" +
				"// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.\n" +
				"// Warranties, INCLUDING THE WARRANTIES OF MERCHANTABILITY AND\n" +
				"// FITNESS FOR A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE\n" +
				"// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER\n" +
				"// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING\n" +
				"// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER\n" +
				"// DEALINGS IN THE SOFTWARE.\n" +
				"//\n\n" +
				"package parser\n",
			wantErr: "manual review",
		},
		{
			name:    "third-party copyright refuses auto-rewrite",
			path:    "internal/foo/third_party.go",
			input:   "// Copyright 2021 The Go Authors. All rights reserved.\n// Use of this source code is governed by a BSD-style license.\n\npackage foo\n",
			wantErr: "third-party copyright",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			checkRes, err := processFile(tc.path, []byte(tc.input), "2026", false)
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("check error = %v, want %q", err, tc.wantErr)
			}
			if tc.wantErr == "" && err != nil {
				t.Fatalf("check returned unexpected error: %v", err)
			}
			if checkRes.skipped != tc.wantSkipped {
				t.Fatalf("skipped = %v, want %v", checkRes.skipped, tc.wantSkipped)
			}
			if tc.wantSkipped {
				return
			}
			if checkRes.ok != tc.wantOK {
				t.Fatalf("ok = %v (reason=%q), want %v", checkRes.ok, checkRes.reason, tc.wantOK)
			}
			if tc.wantOK {
				return
			}

			fixRes, err := processFile(tc.path, []byte(tc.input), "2026", true)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("fix err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("fix returned unexpected error: %v", err)
			}
			if string(fixRes.fixed) != tc.wantFixed {
				t.Fatalf("fixed mismatch:\n--- got ---\n%s\n--- want ---\n%s", string(fixRes.fixed), tc.wantFixed)
			}
			// Verify AST semantics are completely untouched.
			if gotAST, wantAST := stripCommentsAST(t, fixRes.fixed), stripCommentsAST(t, []byte(tc.input)); gotAST != wantAST {
				t.Fatalf("AST changed after fixing header:\n--- got ---\n%s\n--- want ---\n%s", gotAST, wantAST)
			}
		})
	}
}

func TestIsEnterpriseGoFile(t *testing.T) {
	cases := map[string]bool{
		"cmd/ragflow_server_ee.go":                                       true,
		"internal/admin/foo_ee_test.go":                                  true,
		"internal/deepdoc/parser/pdf/l2_tsr_http_ee_integration_test.go": true,
		"internal/migration/v000005_version_schema_backfill_ee_stub.go":  false,
		"internal/service/chat.go":                                       false,
		"internal/service/chat_test.go":                                  false,
	}
	for path, want := range cases {
		if got := isEnterpriseGoFile(path); got != want {
			t.Errorf("isEnterpriseGoFile(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestEnterpriseFilesSkippedByOSSCheck(t *testing.T) {
	for _, p := range []string{"internal/admin/foo_ee.go", "internal/admin/foo_ee_test.go", "internal/admin/foo_ee_integration_test.go"} {
		res, err := processFile(p, []byte("//go:build ee && integration\n\npackage admin\n"), "2026", false)
		if err != nil {
			t.Fatalf("%s: unexpected err: %v", p, err)
		}
		if !res.skipped {
			t.Fatalf("%s: expected skipped=true in !ee build", p)
		}
	}
}

func TestCLICheckAndFix(t *testing.T) {
	utcPlusEight := time.FixedZone("UTC+8", 8*60*60)
	before := time.Date(2027, time.January, 1, 7, 59, 59, 0, utcPlusEight)
	after := before.Add(time.Second)

	t.Run("before UTC rollover", func(t *testing.T) {
		testCLICheckAndFix(t, before, "", "2026")
	})
	t.Run("after UTC rollover", func(t *testing.T) {
		testCLICheckAndFix(t, after, "", "2027")
	})
	t.Run("preserves existing year after rollover", func(t *testing.T) {
		testCLICheckAndFix(t, after, "// Copyright 2025 The InfiniFlow Authors. All Rights Reserved.\n\n", "2025")
	})
}

func testCLICheckAndFix(t *testing.T, now time.Time, existingHeader, wantYear string) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "sample.go")
	orig := "package sample\n\nfunc Hello() string { return \"hi\" }\n"
	if err := os.WriteFile(target, []byte(existingHeader+orig), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := run([]string{target}, &stdout, &stderr, now); code != 1 {
		t.Fatalf("check exit = %d, want 1 (stderr=%s)", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"--fix", target}, &stdout, &stderr, now); code != 0 {
		t.Fatalf("fix exit = %d, want 0 (stderr=%s)", code, stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if code := run([]string{target}, &stdout, &stderr, now); code != 0 {
		t.Fatalf("re-check exit = %d, want 0 (stderr=%s)", code, stderr.String())
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != canonicalOSS(wantYear)+orig {
		t.Fatalf("fixed file mismatch:\n%s", string(got))
	}
}

func TestUnsafeHeadersRequireReview(t *testing.T) {
	for _, header := range []string{
		"// SPDX-License-Identifier: MIT",
		"// SPDX-License-Identifier: Apache-2.0 OR MIT",
		"// Copyright 2024-2026 The InfiniFlow Authors.",
		"// Copyright 2024, 2026 The InfiniFlow Authors.",
		"// Copyright 2025 The InfiniFlow Authors.\n// Copyright 2026 The InfiniFlow Authors.",
		"/* Copyright 2025 The InfiniFlow Authors.\nPackage foo provides helpers. */\n// Extra doc.",
		canonicalOSS("2026") + "// Copyright 2020 Other Authors.",
	} {
		src := []byte(header + "\n\npackage foo\n")
		for _, fix := range []bool{false, true} {
			result, err := processFile("foo.go", src, "2026", fix)
			if err == nil || !strings.Contains(err.Error(), "manual review") || result.fixed != nil {
				t.Errorf("header %q, fix=%v: result=%v, error=%v", header, fix, result, err)
			}
		}
	}
}

func TestEnterpriseSuffixRequiresConstraint(t *testing.T) {
	if !enterpriseLicenseCheckEnabled() {
		t.Skip("enterprise suffix constraints are enforced by the ee checker")
	}
	for _, prefix := range []string{"", "//go:build !ee\n\n", "//go:build ee || linux\n\n"} {
		if _, err := processFile("foo_ee.go", []byte(prefix+"package foo\n"), "2026", true); err == nil {
			t.Errorf("accepted enterprise suffix with %q", prefix)
		}
	}
}

func TestFixPreservesDocumentationAndMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), ".hidden")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "foo.go")
	const doc = "// This file is part of a large test suite.\npackage foo\n"
	src := "\uFEFF// Copyright 2025 The InfiniFlow Authors.\r\n" + doc
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--fix", dir}, &stdout, &stderr, time.Now()); code != 0 {
		t.Fatal(stderr.String())
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != canonicalOSS("2025")+doc {
		t.Fatalf("unexpected rewrite: %s", got)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if before.Mode() != after.Mode() || os.SameFile(before, after) {
		t.Fatal("expected replacement with original permissions")
	}
}

func TestFixRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "link.go")
	target := filepath.Join(dir, "target.txt")
	const original = "package foo\n"
	if err := os.WriteFile(target, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--fix", path}, &stdout, &stderr, time.Now()); code != 1 || !strings.Contains(stderr.String(), "regular file") {
		t.Fatalf("exit=%d, stderr=%s", code, stderr.String())
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != original {
		t.Fatalf("target=%q, err=%v", got, err)
	}
}

func TestFrozenPublishedMigrationsExempt(t *testing.T) {
	res, err := processFile("internal/migration/v000001_remove_legacy_database_version.go", []byte("package migration\n"), "2026", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.skipped {
		t.Fatal("expected frozen published migration to be skipped")
	}

	// Future migrations must still be enforced.
	res2, err := processFile("internal/migration/v000019_future_migration.go", []byte("package migration\n"), "2026", false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res2.skipped || res2.ok {
		t.Fatalf("expected new migration without header to fail, got skipped=%v ok=%v", res2.skipped, res2.ok)
	}
}

func TestRepositoryGoLicenseHeaders(t *testing.T) {
	t.Chdir("../..")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--all"}, &stdout, &stderr, time.Now()); code != 0 {
		t.Fatal(stderr.String())
	}
}
