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
	"errors"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/storage"
)

// TestRecreateSkillIndexStopsOnDropFailure pins that a failed drop cannot be
// followed by creation on the stale table. The prior path only logged a
// warning, then created and reported success with the old dimension intact.
func TestRecreateSkillIndexStopsOnDropFailure(t *testing.T) {
	e := &chunkStoreCountingEngine{exists: true, dropErr: errors.New("drop failed")}
	err := recreateSkillIndex(t.Context(), &SkillIndexerService{}, "tenant-1", "space-1", "embd-1", e, 128)
	if err == nil || !strings.Contains(err.Error(), "drop failed") {
		t.Fatalf("recreate error = %v, want drop failure", err)
	}
	if e.createCalls != 0 {
		t.Fatalf("CreateChunkStore called %d times after a failed drop, want 0", e.createCalls)
	}
}

// TestRecreateSkillIndexProceedsWhenAbsent guards the normal path: no table
// means no drop, and creation still happens.
func TestRecreateSkillIndexProceedsWhenAbsent(t *testing.T) {
	e := &chunkStoreCountingEngine{exists: false}
	if err := recreateSkillIndex(t.Context(), &SkillIndexerService{}, "tenant-1", "space-1", "embd-1", e, 256); err != nil {
		t.Fatalf("recreate: %v", err)
	}
	if e.dropCalls != 0 || e.createCalls != 1 {
		t.Fatalf("drop/create = %d/%d, want 0/1", e.dropCalls, e.createCalls)
	}
	if len(e.createdDims) != 1 || e.createdDims[0] != 256 {
		t.Fatalf("created dimensions = %v, want [256]", e.createdDims)
	}
}

// TestRecreateSkillIndexDropsBeforeCreating pins the replace path: an existing
// table is dropped exactly once before the new one is created.
func TestRecreateSkillIndexDropsBeforeCreating(t *testing.T) {
	e := &chunkStoreCountingEngine{exists: true}
	if err := recreateSkillIndex(t.Context(), &SkillIndexerService{}, "tenant-1", "space-1", "embd-1", e, 512); err != nil {
		t.Fatalf("recreate: %v", err)
	}
	if e.dropCalls != 1 || e.createCalls != 1 {
		t.Fatalf("drop/create = %d/%d, want 1/1", e.dropCalls, e.createCalls)
	}
}

func TestSkillReindexReadsNestedVersionFiles(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.File{}); err != nil {
		t.Fatal(err)
	}
	pushServiceDB(t, db)
	factory := storage.GetStorageFactory()
	previous := factory.GetStorage()
	objects := storage.NewMemoryStorage()
	factory.SetStorage(objects)
	t.Cleanup(func() { factory.SetStorage(previous) })

	add := func(id, parent, name, content string) {
		t.Helper()
		file := entity.File{ID: id, Name: name, ParentID: parent, TenantID: "tenant", CreatedBy: "owner", Type: "folder"}
		if content != "" {
			file.Type = "file"
			file.Location = &name
			if err := objects.Put(t.Context(), parent, name, []byte(content)); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Create(&file).Error; err != nil {
			t.Fatal(err)
		}
	}
	add("skill", "space", "fallback", "")
	add("version", "skill", "2.0.0", "")
	add("old-version", "skill", "1.0.0", "")
	add("staging", "space", ".ragflow-install-pending", "")
	add("stage-version", "staging", "3.0.0", "")
	add("partial", "stage-version", "SKILL.md", "unfinished")
	add("scripts", "version", "scripts", "")
	add("lib", "scripts", "lib", "")
	add("examples", "version", "Examples", "")
	add("one", "scripts", "run.sh", "script")
	add("two", "examples", "run.sh", "example")
	add("deep", "lib", "utils.py", "helper")
	add("bin", "lib", "image.png", "binary")
	add("nested", "examples", "SKILL.md", "---\nname: \"demo\"\ndescription: 'wrapped'\ntags:\n  - 'a,b'\n  - tools\n---\n")
	add("old", "old-version", "run.sh", "obsolete")
	add("foreign", "scripts", "other.md", "unrelated")
	if err := db.Model(&entity.File{}).Where("id = ?", "foreign").Update("tenant_id", "other").Error; err != nil {
		t.Fatal(err)
	}
	read := func() *SkillInfo {
		t.Helper()
		skills, err := NewSkillIndexerService().getSkillsFromFileSystem(t.Context(), "tenant", "space", "space")
		if err != nil {
			t.Fatal(err)
		}
		if len(skills) != 1 || skills[0].FolderID != "skill" {
			t.Fatalf("expected only the installed skill, got %+v", skills)
		}
		return &skills[0]
	}
	info := read()
	if info.ID != "demo" || info.Name != "demo" || info.Description != "wrapped" || !slices.Equal(info.Tags, []string{"a,b", "tools"}) {
		t.Errorf("missing wrapped manifest metadata: %+v", info)
	}
	for _, want := range []string{"=== scripts/run.sh ===\nscript", "=== Examples/run.sh ===\nexample", "=== scripts/lib/utils.py ===\nhelper"} {
		if !strings.Contains(info.Content, want) {
			t.Errorf("missing %q in %q", want, info.Content)
		}
	}
	if strings.Contains(info.Content, "unrelated") || strings.Contains(info.Content, "binary") || strings.Contains(info.Content, "obsolete") {
		t.Errorf("unexpected content %q", info.Content)
	}
	add("root", "version", "SKILL.md", "---\nname: root\ndescription: main\n---\n")
	if got := read(); got.Name != "root" || got.Description != "main" {
		t.Errorf("root manifest lost precedence: %+v", got)
	}
}

func TestSkillReindexMetadataFallback(t *testing.T) {
	s := NewSkillIndexerService()
	for _, content := range []string{"no manifest", "---\nname: [\n---\n", "---\nname: ''\n---\n"} {
		if name, _, _ := s.parseSkillMetadata(content, "fallback"); name != "fallback" {
			t.Errorf("name from %q = %q, want folder name", content, name)
		}
	}
	for _, tc := range []struct {
		input string
		want  []string
	}{
		{"'one tag'", []string{"one tag"}},
		{"[one, 'two, three']", []string{"one", "two, three"}},
	} {
		if _, _, tags := s.parseSkillMetadata("---\ntags: "+tc.input+"\n---\n", "fallback"); !slices.Equal(tags, tc.want) {
			t.Errorf("tags from %q = %q, want %q", tc.input, tags, tc.want)
		}
	}
}
