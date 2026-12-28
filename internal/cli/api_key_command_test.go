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
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
)

func newAPIKeyTestCLI(t *testing.T, handler http.Handler) *CLI {
	t.Helper()
	client := newTestHTTPClient(t, handler)
	client.useAPIKey = true
	return &CLI{
		Config: &CommandLineConfig{
			CLIMode:         APIMode,
			APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"},
		},
		APIServerClientMap: map[string]*HTTPClient{"test": client},
	}
}

func captureResponseOutput(t *testing.T, result ResponseIf) string {
	t.Helper()
	outputFile, err := os.CreateTemp(t.TempDir(), "cli-output-*")
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = outputFile
	result.PrintOut()
	os.Stdout = original
	if err := outputFile.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(outputFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestAPICreateAPIKeyCommandSurfacesFullToken(t *testing.T) {
	const token = "ragflow-created-secret-0123456789abcdef"
	const keyID = "0123456789abcdef0123456789abcdef"
	client := newTestHTTPClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/system/keys" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"code":0,"message":"success","data":{"key_id":%q,"token":%q,"tenant_id":"tenant-1","user_id":"user-1","beta":"beta-1"}}`, keyID, token)
	}))
	client.useAPIKey = true
	c := &CLI{
		Config: &CommandLineConfig{
			CLIMode:         APIMode,
			APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"},
		},
		APIServerClientMap: map[string]*HTTPClient{"test": client},
	}

	result, err := c.APICreateAPIKeyCommand(1, &Command{})
	if err != nil {
		t.Fatalf("APICreateAPIKeyCommand() error = %v", err)
	}
	output := captureResponseOutput(t, result)
	if !strings.Contains(output, token) {
		t.Fatalf("create output does not show the full token:\n%s", output)
	}
	if !strings.Contains(output, keyID) {
		t.Fatalf("create output does not show the key_id:\n%s", output)
	}
}

func TestAPIDeleteAPIKeyCommandSendsKeyIdentifier(t *testing.T) {
	var gotMethod, gotPath string
	c := newAPIKeyTestCLI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"code":0,"message":"success"}`)
	}))

	result, err := c.APIDeleteAPIKeyCommand(1, &Command{Params: map[string]interface{}{"key_id": "key-id-1"}})
	if err != nil {
		t.Fatalf("APIDeleteAPIKeyCommand() error = %v", err)
	}
	if gotMethod != http.MethodDelete || gotPath != "/api/v1/system/keys/key-id-1" {
		t.Fatalf("delete request = %s %s, want DELETE /api/v1/system/keys/key-id-1", gotMethod, gotPath)
	}
	if response, ok := result.(*SimpleResponse); !ok || response.Code != 0 {
		t.Fatalf("unexpected delete response: %#v", result)
	}
}

func TestAPIDeleteAPIKeyCommandReportsMissingKey(t *testing.T) {
	c := newAPIKeyTestCLI(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"code":404,"message":"API key not found"}`)
	}))

	if _, err := c.APIDeleteAPIKeyCommand(1, &Command{Params: map[string]interface{}{"key_id": "missing-key-id"}}); err == nil {
		t.Fatal("APIDeleteAPIKeyCommand() = nil error, want error for HTTP 404")
	}
}

func TestParseDropKeyUsesKeyIdentifier(t *testing.T) {
	cmd, err := NewParser("DROP KEY 'key-id-1';").Parse(APIMode)
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cmd.Type != "api_delete_api_key" {
		t.Fatalf("Command Type = %v, want api_delete_api_key", cmd.Type)
	}
	if got, _ := cmd.Params["key_id"].(string); got != "key-id-1" {
		t.Fatalf("Params[key_id] = %v, want key-id-1 (params=%v)", cmd.Params["key_id"], cmd.Params)
	}
}
