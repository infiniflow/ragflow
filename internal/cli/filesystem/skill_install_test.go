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

package filesystem

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"testing"

	"ragflow/internal/cli/filesystem/skill_hub/source"
)

func TestInstallSkillRejectsUnsafeNameBeforeCreatingFiles(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "skill-install-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)
	t.Setenv("TMPDIR", tmpDir)

	command := &SkillInstallCommand{}
	bundle := &source.SkillBundle{Name: "../outside", Files: map[string][]byte{"SKILL.md": []byte("content")}}
	if err := command.installSkill(context.Background(), "default", bundle, false); err == nil {
		t.Fatal("installSkill accepted a path-traversal skill name")
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("installSkill created files before rejecting the name: %v", entries)
	}
}

func TestStageSkillBundleRejectsInvalidMetadataBeforeReturning(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	bundle := &source.SkillBundle{
		Name:     "sample-skill",
		Metadata: &source.SkillMetadata{Version: "banana"},
		Files: map[string][]byte{
			"SKILL.md": []byte("---\nname: sample-skill\ndescription: test skill\n---\ncontent\n"),
		},
	}
	if _, _, err := stageSkillBundle(bundle); err == nil {
		t.Fatal("stageSkillBundle accepted an invalid skill version")
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("invalid skill left staged files behind: %v", entries)
	}
}

func TestResolveSkillFilePathRejectsTraversal(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skill")
	for _, relPath := range []string{"../outside", "../../tmp/outside", "/tmp/outside", `..\outside`, ""} {
		t.Run(relPath, func(t *testing.T) {
			if _, err := resolveSkillFilePath(root, relPath); err == nil {
				t.Fatalf("resolveSkillFilePath(%q) succeeded", relPath)
			}
		})
	}
}

func TestResolveSkillFilePathAllowsNestedFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skill")
	got, err := resolveSkillFilePath(root, "references/guide.md")
	if err != nil {
		t.Fatalf("resolveSkillFilePath: %v", err)
	}
	if want := filepath.Join(root, "references", "guide.md"); got != want {
		t.Fatalf("resolveSkillFilePath = %q, want %q", got, want)
	}
}

func TestResolveSkillFilePathNormalizesWindowsSeparators(t *testing.T) {
	root := filepath.Join(t.TempDir(), "skill")
	got, err := resolveSkillFilePath(root, `references\guide.md`)
	if err != nil {
		t.Fatalf("resolveSkillFilePath: %v", err)
	}
	if want := filepath.Join(root, "references", "guide.md"); got != want {
		t.Fatalf("resolveSkillFilePath = %q, want %q", got, want)
	}
}

func TestStageSkillBundlePrefersRootManifest(t *testing.T) {
	bundle := &source.SkillBundle{
		Name: "demo",
		Files: map[string][]byte{
			"SKILL.md":          []byte("---\nname: demo\ndescription: root\n---\n"),
			"Examples/skill.md": []byte("---\nname: example\ndescription: nested\n---\n"),
		},
	}
	tmp, dir, err := stageSkillBundle(bundle)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmp)

	result, files, err := ValidateSkillDirectory(dir, "", bundle.Name)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Valid || result.Description != "root" || len(files) != 2 {
		t.Fatalf("expected root metadata and both files, got %+v with %d files", result, len(files))
	}
}

type skillTreeClient struct {
	folders map[string]string
	files   map[string]string
}

func (c *skillTreeClient) Request(method, endpoint, auth string, headers map[string]string, body map[string]interface{}) (*HTTPResponse, error) {
	if method != "POST" || endpoint != "/files" || body["type"] != "folder" {
		return nil, fmt.Errorf("unexpected request %s %s", method, endpoint)
	}
	parent := body["parent_id"].(string)
	name := body["name"].(string)
	id := fmt.Sprint(len(c.folders))
	c.folders[id] = path.Join(c.folders[parent], name)
	data, err := json.Marshal(map[string]any{"code": 0, "data": map[string]string{"id": id, "name": name}})
	return &HTTPResponse{StatusCode: 200, Body: data}, err
}

func (c *skillTreeClient) UploadMultipart(endpoint, contentType string, body io.Reader) error {
	req, err := http.NewRequest(http.MethodPost, endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	file, header, err := req.FormFile("file")
	if err != nil {
		return err
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil {
		return err
	}
	parent := req.FormValue("parent_id")
	c.files[path.Join(c.folders[parent], header.Filename)] = string(data)
	return nil
}

func TestSkillUploadPreservesBundlePaths(t *testing.T) {
	client := &skillTreeClient{folders: map[string]string{"version": "1.0.0"}, files: map[string]string{}}
	files := []*SkillFile{
		{Path: "SKILL.md", Content: []byte("root")},
		{Path: "scripts/run.sh", Content: []byte("script")},
		{Path: "scripts/lib/utils.sh", Content: []byte("helper")},
		{Path: "examples/run.sh", Content: []byte("example")},
	}
	if err := NewSkillUploader(client, nil).uploadFiles(context.Background(), files, "version"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"1.0.0/SKILL.md": "root", "1.0.0/scripts/run.sh": "script",
		"1.0.0/scripts/lib/utils.sh": "helper", "1.0.0/examples/run.sh": "example",
	}
	if !reflect.DeepEqual(client.files, want) || len(client.folders) != 4 {
		t.Fatalf("uploaded %v into folders %v, want %v", client.files, client.folders, want)
	}
}

func TestSkillIgnoresNestedHousekeepingFiles(t *testing.T) {
	for _, file := range []string{"logs/build.log", "examples/desktop.ini", "scripts/lib/debug.tmp"} {
		if !shouldIgnore(file, defaultIgnorePatterns) {
			t.Errorf("did not ignore %s", file)
		}
	}
}
