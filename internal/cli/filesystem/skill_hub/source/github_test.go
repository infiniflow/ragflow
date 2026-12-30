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

package source

import (
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

type githubResponses map[string]string

func (responses githubResponses) RoundTrip(req *http.Request) (*http.Response, error) {
	body, ok := responses[req.URL.Path]
	status := http.StatusOK
	if !ok {
		status = http.StatusNotFound
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestGitHubSourcePreservesNestedSkillPaths(t *testing.T) {
	const root = "/repos/owner/repo/contents/skills/demo"
	source := NewGitHubSource(&http.Client{Transport: githubResponses{
		root: `[
            {"type":"file","name":"SKILL.md","path":"skills/demo/SKILL.md","download_url":"https://example.org/skill"},
            {"type":"dir","name":"scripts","path":"skills/demo/scripts"},
            {"type":"dir","name":"examples","path":"skills/demo/examples"}
        ]`,
		root + "/scripts": `[
            {"type":"file","name":"run.sh","path":"skills/demo/scripts/run.sh","download_url":"https://example.org/script"},
            {"type":"dir","name":"lib","path":"skills/demo/scripts/lib"}
        ]`,
		root + "/scripts/lib": `[{"type":"file","name":"utils.sh","path":"skills/demo/scripts/lib/utils.sh","download_url":"https://example.org/utils"}]`,
		root + "/examples":    `[{"type":"file","name":"run.sh","path":"skills/demo/examples/run.sh","download_url":"https://example.org/example"}]`,
		"/skill":              "demo",
		"/script":             "script",
		"/utils":              "utils",
		"/example":            "example",
	}})

	bundle, err := source.Fetch("owner/repo/skills/demo")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]byte{
		"SKILL.md":             []byte("demo"),
		"scripts/run.sh":       []byte("script"),
		"scripts/lib/utils.sh": []byte("utils"),
		"examples/run.sh":      []byte("example"),
	}
	if !reflect.DeepEqual(bundle.Files, want) {
		t.Fatalf("got files %q, want %q", bundle.Files, want)
	}
}

func TestSkillsShSourceKeepsWrappedManifest(t *testing.T) {
	const root = "/repos/owner/repo/contents/demo"
	source := NewSkillsShSource(&http.Client{Transport: githubResponses{
		root:              `[{"type":"dir","name":"wrapper","path":"demo/wrapper"}]`,
		root + "/wrapper": `[{"type":"file","name":"SKILL.md","path":"demo/wrapper/SKILL.md","download_url":"https://example.org/manifest"}]`,
		"/manifest":       "---\nname: demo\nversion: 2.0.0\ndescription: wrapped\n---\n",
	}})
	bundle, err := source.Fetch("owner/repo/demo")
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Name != "demo" || bundle.Metadata.Version != "2.0.0" || bundle.Source != "skills-sh" || !strings.Contains(string(bundle.Files["wrapper/SKILL.md"]), "wrapped") {
		t.Fatalf("unexpected bundle %+v", bundle)
	}
}

func TestSkillsShManifestSelection(t *testing.T) {
	files := map[string][]byte{"a/SKILL.md": nil, "b/SKILL.md": nil}
	if hasSkillManifest(files) {
		t.Fatal("accepted a repository of multiple skills as a single wrapped skill")
	}
	files["SKILL.md"] = nil
	if !hasSkillManifest(files) {
		t.Fatal("nested manifests hid the root skill")
	}
}

func TestGitHubSourceUsesLowercaseRootMetadata(t *testing.T) {
	const root = "/repos/owner/repo/contents/demo"
	client := &http.Client{Transport: githubResponses{
		root: `[{"type":"file","name":"skill.md","path":"demo/skill.md","download_url":"https://example.org/root"},
		        {"type":"dir","name":"examples","path":"demo/examples"}]`,
		root + "/examples": `[{"type":"file","name":"SKILL.md","path":"demo/examples/SKILL.md","download_url":"https://example.org/example"}]`,
		"/root":            "---\nname: demo\nversion: 2.0.0\n---\n",
		"/example":         "---\nname: example\nversion: 1.0.0\n---\n",
	}}
	for _, fetch := range []func(string) (*SkillBundle, error){NewGitHubSource(client).Fetch, NewSkillsShSource(client).Fetch} {
		bundle, err := fetch("owner/repo/demo")
		if err != nil {
			t.Fatal(err)
		}
		if bundle.Name != "demo" || bundle.Metadata.Name != "demo" || bundle.Metadata.Version != "2.0.0" {
			t.Errorf("%s got name %q and metadata %+v", bundle.Source, bundle.Name, bundle.Metadata)
		}
	}
}

func TestSkillsShDiscoveredManifest(t *testing.T) {
	const root = "/repos/owner/repo/contents/skills/demo"
	source := NewSkillsShSource(&http.Client{Transport: githubResponses{
		"/owner/alias/demo": "npx skills add owner/repo --skill demo",
		root: `[{"type":"dir","name":"wrapper","path":"skills/demo/wrapper"},
		        {"type":"dir","name":"__MACOSX","path":"skills/demo/__MACOSX"}]`,
		root + "/wrapper":  `[{"type":"file","name":"skill.md","path":"skills/demo/wrapper/skill.md","download_url":"https://example.org/manifest"}]`,
		root + "/__MACOSX": `[{"type":"file","name":"SKILL.md","path":"skills/demo/__MACOSX/SKILL.md","download_url":"https://example.org/junk"}]`,
		"/manifest":        "---\nname: demo\nversion: 2.0.0\n---\n",
		"/junk":            "---\nname: ignored\n---\n",
	}})
	bundle, err := source.Fetch("owner/alias/demo")
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Name != "demo" || bundle.Metadata.Version != "2.0.0" {
		t.Errorf("got name %q and metadata %+v", bundle.Name, bundle.Metadata)
	}
}

func TestSkillsShManifestIgnoresMacMetadata(t *testing.T) {
	files := map[string][]byte{"__MACOSX/SKILL.md": nil}
	if hasSkillManifest(files) {
		t.Error("accepted a manifest from Mac metadata")
	}
	files["wrapper/skill.md"] = nil
	if !hasSkillManifest(files) {
		t.Error("Mac metadata hid the wrapped manifest")
	}
	files["other/SKILL.md"] = nil
	if hasSkillManifest(files) {
		t.Error("accepted two eligible nested manifests")
	}
}
