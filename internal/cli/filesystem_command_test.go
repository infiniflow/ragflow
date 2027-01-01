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

func TestPrintFilesystemSearchTruncatesByRune(t *testing.T) {
	const fullPath = "datasets/kb"
	const fullContent = "ok"
	tests := []struct {
		name        string
		content     string
		path        string
		wantContent string
		wantPath    string
	}{
		{"CJK content over 70 bytes but under 70 runes", strings.Repeat("中", 24), fullPath, strings.Repeat("中", 24), fullPath},
		{"CJK content at the limit", strings.Repeat("中", 70), fullPath, strings.Repeat("中", 70), fullPath},
		{"CJK content over the limit", strings.Repeat("中", 71), fullPath, strings.Repeat("中", 67) + "...", fullPath},
		{"CJK path at the limit", fullContent, strings.Repeat("库", 50), fullContent, strings.Repeat("库", 50)},
		{"CJK path over the limit", fullContent, strings.Repeat("库", 51), fullContent, strings.Repeat("库", 47) + "..."},
		{"ASCII at the limits", strings.Repeat("a", 70), strings.Repeat("b", 50), strings.Repeat("a", 70), strings.Repeat("b", 50)},
		{"ASCII over the limits", strings.Repeat("a", 71), strings.Repeat("b", 51), strings.Repeat("a", 67) + "...", strings.Repeat("b", 47) + "..."},
	}
	formats := []struct {
		format OutputFormat
		row    string
	}{
		{OutputFormatPlain, "%-70s  %-50s  %-10s\n"},
		{OutputFormatTable, "| %-70s | %-50s | %-10s |\n"},
	}
	for _, tc := range tests {
		for _, f := range formats {
			t.Run(fmt.Sprintf("%s/%s", tc.name, f.format), func(t *testing.T) {
				result := &filesystem.Result{
					Nodes: []*filesystem.Node{{Name: tc.content, Path: "/" + tc.path}},
					Total: 1,
				}
				output, panicValue := capturePrintOut(t, func() {
					(&CLI{}).printFilesystemResult(result, filesystem.CommandSearch, f.format, 0)
				})
				if panicValue != nil {
					t.Fatalf("printFilesystemResult panicked: %v", panicValue)
				}
				if !utf8.ValidString(output) {
					t.Errorf("output is not valid UTF-8: %q", output)
				}
				if want := fmt.Sprintf(f.row, tc.wantContent, tc.wantPath, "-"); !strings.Contains(output, want) {
					t.Errorf("output = %q, want row %q", output, want)
				}
			})
		}
	}
}
