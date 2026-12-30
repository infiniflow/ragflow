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
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"strings"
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

func TestSkillUploadPreservesIgnorePatternScope(t *testing.T) {
	client := &skillTreeClient{folders: map[string]string{"version": "1.0.0"}, files: map[string]string{}}
	files := []*SkillFile{
		{Path: "app.log", Content: []byte("ignored")},
		{Path: "data/app.log", Content: []byte("example")},
		{Path: "examples/desktop.ini", Content: []byte("settings")},
		{Path: "scripts/.DS_Store", Content: []byte("ignored")},
	}
	if err := NewSkillUploader(client, nil).uploadFiles(t.Context(), files, "version"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"1.0.0/data/app.log": "example", "1.0.0/examples/desktop.ini": "settings"}
	if !reflect.DeepEqual(client.files, want) {
		t.Fatalf("uploaded %v, want %v", client.files, want)
	}
}

func TestStageSkillBundleRejectsCaseCollisions(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	bundle := &source.SkillBundle{Name: "demo", Files: map[string][]byte{
		"SKILL.md":          []byte("---\nname: demo\ndescription: test\n---\n"),
		"src/Examples/a.md": []byte("one"),
		"src/examples/b.md": []byte("two"),
	}}
	dir, _, err := stageSkillBundle(bundle)
	if err == nil {
		defer os.RemoveAll(dir)
		t.Fatal("accepted case-only sibling folders")
	}
	if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
		t.Fatalf("staged files left behind: %v, %v", entries, err)
	}
}

// reinstallClient exercises the actual listing, multipart upload and folder
// operations with an existing skill. Track all changes by server-assigned ID.
type reinstallClient struct {
	*skillTreeClient
	failure    string
	indexed    string
	indexCalls int
}

func (c *reinstallClient) UploadMultipart(endpoint, contentType string, body io.Reader) error {
	if c.failure == "multipart" && len(c.files) == 1 {
		return fmt.Errorf("upload interrupted")
	}
	return c.skillTreeClient.UploadMultipart(endpoint, contentType, body)
}

func (c *reinstallClient) Request(method, endpoint, auth string, headers map[string]string, body map[string]interface{}) (*HTTPResponse, error) {
	ok := func(data any) (*HTTPResponse, error) {
		b, err := json.Marshal(map[string]any{"code": 0, "data": data})
		return &HTTPResponse{StatusCode: 200, Body: b}, err
	}
	switch {
	case endpoint == "/skills/spaces":
		return ok(map[string]any{"spaces": []map[string]string{{"id": "space", "name": "default"}}})
	case strings.HasPrefix(endpoint, "/skills/config"):
		return ok(map[string]string{"embd_id": "model"})
	case endpoint == "/skills/index" && method == "POST":
		c.indexCalls++
		if c.failure == "index" {
			return &HTTPResponse{StatusCode: 200, Body: []byte(`{"code":1,"message":"index unavailable"}`)}, nil
		}
		info := body["skills"].([]any)[0].(map[string]any)
		c.indexed = info["folder_id"].(string)
		if c.failure == "lost response" || c.failure == "unreachable" {
			return nil, io.ErrUnexpectedEOF
		}
		return ok(map[string]int{"indexed_count": 1})
	case endpoint == "/skills/search":
		if c.failure == "unreachable" {
			return nil, io.ErrUnexpectedEOF
		}
		return ok(map[string]any{"skills": []map[string]string{{"name": "demo", "folder_id": c.indexed}}})
	case method == "GET":
		if endpoint == "/files" {
			endpoint = "/files?parent_id=root"
		}
		u, err := url.Parse(endpoint)
		if err != nil {
			return nil, err
		}
		parent := c.folders[u.Query().Get("parent_id")]
		var entries []map[string]string
		for id, dir := range c.folders {
			if dir != "." && path.Dir(dir) == parent {
				entries = append(entries, map[string]string{"id": id, "name": path.Base(dir), "type": "folder"})
			}
		}
		return ok(map[string]any{"files": entries, "total": len(entries)})
	case method == "DELETE" && endpoint == "/files":
		id := body["ids"].([]string)[0]
		prefix := c.folders[id] + "/"
		for key, dir := range c.folders {
			if key == id || strings.HasPrefix(dir, prefix) {
				delete(c.folders, key)
			}
		}
		return ok(nil)
	case endpoint == "/files/move":
		id := body["src_file_ids"].([]string)[0]
		name := body["new_name"].(string)
		if (c.failure == "promotion" && name == "demo" && id != "old") || (c.failure == "backup" && id == "old") {
			return &HTTPResponse{StatusCode: 200, Body: []byte(`{"code":1}`)}, nil
		}
		c.folders[id] = path.Join(path.Dir(c.folders[id]), name)
		return ok(nil)
	case body["name"] == "scripts":
		if c.folders["old"] != "skills/default/demo" {
			return nil, fmt.Errorf("old skill removed before upload")
		}
		switch c.failure {
		case "folder":
			return nil, fmt.Errorf("cannot create folder")
		case "missing ID":
			return ok(map[string]string{})
		}
	}
	return c.skillTreeClient.Request(method, endpoint, auth, headers, body)
}

func TestForcedSkillUploadStagesBeforeReplacement(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "scripts"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"SKILL.md":       "---\nname: demo\ndescription: test\n---\n",
		"scripts/run.sh": "run",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, failure := range []string{"folder", "missing ID", "multipart", "backup", "promotion", "index", "lost response", "unreachable", "success"} {
		t.Run(failure, func(t *testing.T) {
			tree := &skillTreeClient{folders: map[string]string{
				"root": ".", "skills": "skills", "space": "skills/default",
				"old": "skills/default/demo", "version": "skills/default/demo/1.0.0",
			}, files: map[string]string{}}
			client := &reinstallClient{skillTreeClient: tree, failure: failure, indexed: "old"}
			provider := NewFileProvider(client)
			provider.rootID = "root"
			uploader := NewSkillUploader(client, provider)
			skills := NewSkillProvider(client)
			uploader.SetSkillProvider(skills)
			uploader.SetForce(true)
			err := uploader.UploadSkill(t.Context(), dir, "1.0.0", "skills/default", "demo")
			if failure == "unreachable" {
				if err == nil || !strings.HasPrefix(tree.folders["old"], "skills/default/.ragflow-install-") || tree.folders[client.indexed] != "skills/default/demo" {
					t.Fatalf("expected both IDs retained after an unconfirmed write, got %v, %v", tree.folders, err)
				}
				return
			}
			if failure == "index" || failure == "success" || failure == "lost response" {
				indexed, lookupErr := skills.getSkillFolderID(t.Context(), "default", "demo")
				if client.indexCalls != 1 || lookupErr != nil || tree.folders[indexed] != "skills/default/demo" {
					t.Errorf("lookup returned %q (%v) after %d index calls, folders %v", indexed, lookupErr, client.indexCalls, tree.folders)
				}
			}
			if failure == "index" && (err == nil || !strings.Contains(err.Error(), "index unavailable")) {
				t.Fatalf("missing index error: %v", err)
			}
			if failure != "success" && failure != "lost response" {
				if err == nil || len(tree.folders) != 5 || tree.folders["old"] != "skills/default/demo" || tree.folders["version"] == "" {
					t.Fatalf("expected original installation after failure, got %v, %v", tree.folders, err)
				}
				return
			}
			newID, findErr := uploader.findFolder(t.Context(), "space", "demo")
			if err != nil || findErr != nil || newID == "" || tree.folders["old"] != "" || len(tree.files) != 2 {
				t.Fatalf("unexpected replacement: %v, %v, %v", tree.folders, tree.files, err)
			}
		})
	}
}

func TestSkillListingHidesReplacementFolders(t *testing.T) {
	client := &reinstallClient{skillTreeClient: &skillTreeClient{folders: map[string]string{
		"root": ".", "skills": "skills", "space": "skills/default",
		"live": "skills/default/demo", "temporary": "skills/default/.ragflow-install-pending",
		"backup": "skills/default/.ragflow-install-backup",
	}}}
	list, err := NewSkillProvider(client).listSkillsInSpaceFromFileSystem(t.Context(), "default", &ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Nodes) != 1 || list.Nodes[0].Name != "demo" {
		t.Fatalf("expected only demo, got %+v", list.Nodes)
	}
}
