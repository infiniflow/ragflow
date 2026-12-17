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
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/cli/filesystem"
)

func captureFilesystemOutput(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() { os.Stdout = old }()
	fn()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestPrintFilesystemSearchKeepsUTF8Valid(t *testing.T) {
	cli := &CLI{}

	render := func(format OutputFormat, content, path string) string {
		result := &filesystem.Result{
			Nodes: []*filesystem.Node{{Name: content, Path: "/" + path}},
			Total: 1,
		}
		return captureFilesystemOutput(t, func() {
			cli.printFilesystemResult(result, filesystem.CommandSearch, format, 0)
		})
	}

	for _, format := range []OutputFormat{OutputFormatPlain, OutputFormatTable} {
		shortContent := strings.Repeat("中", 24)
		shortPath := strings.Repeat("文", 24)
		out := render(format, shortContent, shortPath)
		if !utf8.ValidString(out) {
			t.Errorf("%s: short CJK output is not valid UTF-8: %q", format, out)
		}
		if strings.Contains(out, "...") {
			t.Errorf("%s: fitting 24-rune content/path was truncated: %q", format, out)
		}
		if !strings.Contains(out, shortContent) || !strings.Contains(out, shortPath) {
			t.Errorf("%s: fitting multibyte content/path missing: %q", format, out)
		}

		longContent := strings.Repeat("中", 71)
		longPath := strings.Repeat("文", 51)
		out = render(format, longContent, longPath)
		if !utf8.ValidString(out) {
			t.Errorf("%s: truncated CJK output is not valid UTF-8: %q", format, out)
		}
		wantContent := strings.Repeat("中", 67) + "..."
		wantPath := strings.Repeat("文", 47) + "..."
		if !strings.Contains(out, wantContent) {
			t.Errorf("%s: content not truncated to 67 runes plus ellipsis: %q", format, out)
		}
		if !strings.Contains(out, wantPath) {
			t.Errorf("%s: path not truncated to 47 runes plus ellipsis: %q", format, out)
		}

		exactContent := strings.Repeat("a", 70)
		exactPath := strings.Repeat("b", 50)
		out = render(format, exactContent, exactPath)
		if strings.Contains(out, "...") {
			t.Errorf("%s: ASCII content/path at the boundary was truncated: %q", format, out)
		}
		if !strings.Contains(out, exactContent) || !strings.Contains(out, exactPath) {
			t.Errorf("%s: ASCII boundary content/path missing: %q", format, out)
		}

		asciiContent := strings.Repeat("a", 71)
		asciiPath := strings.Repeat("b", 51)
		out = render(format, asciiContent, asciiPath)
		if !strings.Contains(out, strings.Repeat("a", 67)+"...") {
			t.Errorf("%s: ASCII content truncation changed: %q", format, out)
		}
		if !strings.Contains(out, strings.Repeat("b", 47)+"...") {
			t.Errorf("%s: ASCII path truncation changed: %q", format, out)
		}
	}
}

type recordingFileProvider struct {
	searchOptions *filesystem.SearchOptions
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

//func TestSearchFilesPassesNumberAsLimit(t *testing.T) {
//	provider := &recordingFileProvider{}
//	engine := filesystem.NewEngine()
//	engine.RegisterProvider(provider)
//	cli := &CLI{
//		ContextEngine: engine,
//		Config: &CommandLineConfig{
//			OutputFormat: OutputFormatJSON,
//		},
//	}
//
//	if err := cli.executeFilesystemInner("search foo files -n 20"); err != nil {
//		t.Fatalf("executeFilesystemInner() error = %v", err)
//	}
//	if provider.searchOptions == nil {
//		t.Fatal("file provider Search() was not called")
//	}
//	if provider.searchOptions.Limit != 20 {
//		t.Errorf("SearchOptions.Limit = %d, want 20", provider.searchOptions.Limit)
//	}
//	if provider.searchOptions.TopK != 20 {
//		t.Errorf("SearchOptions.TopK = %d, want 20", provider.searchOptions.TopK)
//	}
//}
