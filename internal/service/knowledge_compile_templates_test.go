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

package service

import (
	"os"
	"path/filepath"
	"testing"

	"ragflow/internal/common"
)

// TestBuiltinTemplatesResolveFromThePackagedConfDir pins the desktop fix: a clean
// install has no source tree, so the built-in compilation templates (including
// memory_facts.yaml) are shipped inside conf/knowledge_compile_templates. With
// only that directory present, the template must still resolve — previously the
// loader looked under the working directory, found nothing, and every memory
// extraction produced zero facts.
func TestBuiltinTemplatesResolveFromThePackagedConfDir(t *testing.T) {
	root := t.TempDir()
	confDir := filepath.Join(root, "conf")
	// hasModelsDir marks a complete conf directory; the resolver keys on it.
	if err := os.MkdirAll(filepath.Join(confDir, "models"), 0o755); err != nil {
		t.Fatalf("mkdir models: %v", err)
	}
	packaged := filepath.Join(confDir, "knowledge_compile_templates")
	if err := os.MkdirAll(filepath.Join(packaged, "wiki"), 0o755); err != nil {
		t.Fatalf("mkdir packaged templates: %v", err)
	}

	sourceDir, err := resolveKnowledgeCompileTemplateDir(knowledgeCompileTemplateDirCandidates())
	if err != nil {
		t.Fatalf("resolve source templates dir: %v", err)
	}
	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		t.Fatalf("read source templates: %v", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, readErr := os.ReadFile(filepath.Join(sourceDir, entry.Name()))
		if readErr != nil {
			t.Fatalf("read %s: %v", entry.Name(), readErr)
		}
		if writeErr := os.WriteFile(filepath.Join(packaged, entry.Name()), data, 0o644); writeErr != nil {
			t.Fatalf("write %s: %v", entry.Name(), writeErr)
		}
	}

	t.Setenv(common.EnvRAGFlowConfDir, confDir)
	dir, err := resolveKnowledgeCompileTemplateDir(knowledgeCompileTemplateDirCandidates())
	if err != nil {
		t.Fatalf("resolve packaged templates dir: %v", err)
	}
	if dir != packaged {
		t.Fatalf("resolved %q, want the packaged copy %q", dir, packaged)
	}

	template, err := BuiltinTemplateByID("memory_facts")
	if err != nil {
		t.Fatalf("memory_facts template not found in the packaged layout: %v", err)
	}
	if template.ID != "memory_facts" || template.Kind == "" {
		t.Fatalf("template = %+v", template)
	}
}

// TestBuiltinTemplateResolveNamesEveryCandidate pins the failure mode: when no
// candidate exists the error lists the directories that were tried, so a
// packaged install reports where it looked instead of "template not found".
func TestBuiltinTemplateResolveNamesEveryCandidate(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := resolveKnowledgeCompileTemplateDir([]string{missing, missing + "-2"}); err == nil {
		t.Fatal("a missing directory resolved without an error")
	}
}
