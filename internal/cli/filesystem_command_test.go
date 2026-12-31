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

package cli

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/cli/filesystem"
)

type recordingFileProvider struct {
	searchOptions *filesystem.SearchOptions
}

func TestFilesystemListDatasetDocumentTotal(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want string
	}{
		{"first page", `{"total":3,"docs":[{"name":"first.txt"}]}`, "... and 2 more (use -n to show more)\nTotal: 3\n"},
		{"only page", `{"total":1,"docs":[{"name":"first.txt"}]}`, "Total: 1\n"},
		{"missing total", `{"docs":[{"name":"first.txt"}]}`, "Total: 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := newKeyChangeCLI(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/datasets":
					fmt.Fprint(w, `{"code":0,"data":[{"id":"kb1","name":"test"}]}`)
				case "/api/v1/datasets/kb1/documents":
					if r.URL.Query().Get("page_size") != "1" {
						t.Errorf("unexpected page size in %s", r.URL)
					}
					fmt.Fprintf(w, `{"code":0,"data":%s}`, tc.data)
				default:
					t.Errorf("unexpected request to %s", r.URL)
				}
			})

			cmd := &Command{Params: map[string]interface{}{"command": "ls datasets/test -n 1"}}
			response, err := cli.ExecuteFilesystemCommand(1, cmd)
			if err != nil {
				t.Fatal(err)
			}
			output := response.(*FileSystemResponse).Output
			if !strings.Contains(output, "first.txt") || !strings.HasSuffix(output, tc.want) {
				t.Fatalf("expected document listing ending in %q, got:\n%s", tc.want, output)
			}
		})
	}
}

func TestFilesystemUsesSelectedAPIServer(t *testing.T) {
	newServer := func(name string) *HTTPClient {
		return newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/datasets" {
				t.Errorf("%s received unexpected path %s", name, r.URL.Path)
			}
			_, _ = fmt.Fprintf(w, `{"code":0,"data":[{"id":"%s","name":"%s"}]}`, name, name)
		}))
	}
	first := newServer("first")
	second := newServer("second")
	config := &CommandLineConfig{
		CLIMode: APIMode,
		APIClientConfig: &APIModeConfig{
			CurrentAPIServer: "first",
			APIServerMap: map[string]*APIServerConfig{
				"first":  {IP: first.Host, Port: first.Port},
				"second": {IP: second.Host, Port: second.Port},
			},
		},
	}
	cli, err := NewCLIWithConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cli.line.Close() })
	cli.APIServerClientMap["second"] = second

	check := func(name string) {
		t.Helper()
		result, err := cli.ContextEngine.List(t.Context(), "datasets", nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Nodes) != 1 || result.Nodes[0].Name != name {
			t.Fatalf("selected %s, got datasets %+v", name, result.Nodes)
		}
	}
	check("first")
	if _, err := cli.CommonUseAPIServerCommand(0, &Command{Params: map[string]interface{}{"server_name": "second"}}); err != nil {
		t.Fatal(err)
	}
	check("second")
	if _, err := cli.CommonUseAPIServerCommand(0, &Command{Params: map[string]interface{}{"server_name": "first"}}); err != nil {
		t.Fatal(err)
	}
	check("first")
}

func (p *recordingFileProvider) Name() string        { return "files" }
func (p *recordingFileProvider) Description() string { return "test file provider" }
func (p *recordingFileProvider) Supports(path string) bool {
	return path == "files"
}
func (p *recordingFileProvider) List(context.Context, string, *filesystem.ListOptions) (*filesystem.Result, error) {
	return &filesystem.Result{}, nil
}
func (p *recordingFileProvider) Search(_ context.Context, _ string, opts *filesystem.SearchOptions) (*filesystem.Result, error) {
	p.searchOptions = opts
	return &filesystem.Result{}, nil
}
func (p *recordingFileProvider) Cat(context.Context, string) ([]byte, error) {
	return nil, nil
}

func TestSearchResultCellsCutOnRuneBoundaries(t *testing.T) {
	cjkContent := strings.Repeat("检索结果", 6) // 24 runes, 72 bytes
	cjkPath := "/知识库/" + strings.Repeat("文档", 30) + ".md"
	cases := []struct {
		name        string
		content     string
		path        string
		wantContent string
		wantPath    string
	}{
		{"short ascii is untouched", "a  b\nc", "/kb/a.md", "a b c", "/kb/a.md"},
		{"ascii at the limit is untouched", strings.Repeat("x", 70), strings.Repeat("p", 50), strings.Repeat("x", 70), strings.Repeat("p", 50)},
		{"ascii over the limit", strings.Repeat("x", 71), strings.Repeat("p", 51), strings.Repeat("x", 67) + "...", strings.Repeat("p", 47) + "..."},
		{"24 CJK runes fit even though they are 72 bytes", cjkContent, "/kb/a.md", cjkContent, "/kb/a.md"},
		{"long CJK content and path", strings.Repeat("检索结果", 20), cjkPath, strings.Repeat("检索结果", 16) + "检索结" + "...", string([]rune(cjkPath)[:47]) + "..."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotContent, gotPath := searchResultCells(tc.content, tc.path)
			if gotContent != tc.wantContent || gotPath != tc.wantPath {
				t.Fatalf("searchResultCells = (%q, %q), want (%q, %q)", gotContent, gotPath, tc.wantContent, tc.wantPath)
			}
			if !utf8.ValidString(gotContent) || !utf8.ValidString(gotPath) {
				t.Fatalf("searchResultCells produced invalid UTF-8: (%q, %q)", gotContent, gotPath)
			}
		})
	}
}
