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

//go:build !ee

package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func TestCommunityBuiltinTemplates(t *testing.T) {
	t.Chdir("../..")
	templates, err := loadBuiltinTemplates()
	if err != nil {
		t.Fatal(err)
	}
	if len(templates) == 0 {
		t.Fatal("shared builtin templates missing")
	}
	for _, template := range templates {
		if _, err := kccommon.KindToVariant(template.Kind); err != nil {
			t.Errorf("unsupported builtin %q: %v", template.Kind, err)
		}
		if template.Kind == "timeline" {
			t.Fatal("enterprise timeline exposed in community palette")
		}
	}
}

// TestCommunityBuiltinTemplateDocsMatchPalette guards the user-facing
// documentation against advertising the enterprise-only Timeline template as
// part of the community Knowledge Compilation palette. Timeline is reserved for
// the enterprise backend, so README and glossary/guide pages must not list it
// and release notes may mention it only with the Enterprise qualification.
func TestCommunityBuiltinTemplateDocsMatchPalette(t *testing.T) {
	t.Chdir("../..")

	templates, err := loadBuiltinTemplates()
	if err != nil {
		t.Fatal(err)
	}
	for _, template := range templates {
		if strings.EqualFold(template.Kind, "timeline") {
			t.Fatal("community builtin palette unexpectedly contains timeline")
		}
	}

	readmes, err := filepath.Glob("README*.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(readmes) == 0 {
		t.Fatal("no README files found")
	}
	docPaths := append(readmes, "docs/references/glossary.mdx")
	guides, err := filepath.Glob("docs/guides/knowledge_compilation/*.md")
	if err != nil {
		t.Fatal(err)
	}
	docPaths = append(docPaths, guides...)
	for _, path := range docPaths {
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			t.Fatalf("read %s: %v", path, rerr)
		}
		if strings.Contains(strings.ToLower(string(data)), "timeline") {
			t.Errorf("%s advertises Timeline although the community builtin palette excludes it", path)
		}
	}

	releaseNotesBytes, err := os.ReadFile("docs/release_notes.md")
	if err != nil {
		t.Fatal(err)
	}
	releaseNotes := string(releaseNotesBytes)
	for i, line := range strings.Split(releaseNotes, "\n") {
		if strings.Contains(line, "Timeline") && !strings.Contains(line, "Enterprise") {
			t.Errorf("docs/release_notes.md:%d mentions Timeline without the Enterprise qualification: %s", i+1, strings.TrimSpace(line))
		}
	}
	start := strings.Index(releaseNotes, "## v1.1.0")
	if start < 0 {
		t.Fatal("docs/release_notes.md is missing the v1.1.0 section")
	}
	rest := releaseNotes[start:]
	end := strings.Index(rest[len("## v1.1.0"):], "\n## ")
	if end < 0 {
		t.Fatal("docs/release_notes.md v1.1.0 section has no following release")
	}
	v110 := rest[:len("## v1.1.0")+end]
	if !strings.Contains(v110, "Timeline") || !strings.Contains(v110, "Enterprise edition") {
		t.Error("docs/release_notes.md v1.1.0 must explain that Timeline is reserved for the Enterprise edition")
	}
}
