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
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
)

// newAuthTestServer serves the ping and login endpoints the CLI touches while
// acquiring credentials.
func newAuthTestServer(t *testing.T) (string, int) {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/system/ping":
			_, _ = w.Write([]byte("pong"))
		case "/api/v1/admin/ping":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"message":"Pong"}`))
		case "/api/v1/auth/login", "/api/v1/admin/login":
			w.Header().Set("Authorization", "token-1")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"message":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	host, portText, err := net.SplitHostPort(serverURL.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	return host, port
}

// Command mode is the default CLI mode, so -u/-p without an API key has to
// reach the user login endpoint before a command runs. Construction itself
// leaves the client unauthenticated, so a single LOGIN command can still run
// when the configured password is stale.
func TestCommandModeAutoLoginsWithoutAPIKey(t *testing.T) {
	host, port := newAuthTestServer(t)
	user, password := "alice", "pw"

	config := &CommandLineConfig{
		CLIMode:      CommandMode,
		OutputFormat: OutputFormatPlain,
		APIClientConfig: &APIModeConfig{
			CurrentAPIServer: DefaultAPIServer,
			APIServerMap: map[string]*APIServerConfig{
				DefaultAPIServer: {IP: host, Port: port, UserName: &user, UserPassword: &password},
			},
		},
	}

	client, err := NewCLIWithConfig(config)
	if err != nil {
		t.Fatalf("NewCLIWithConfig: %v", err)
	}
	t.Cleanup(client.Cleanup)
	if token := client.APIServerClientMap[DefaultAPIServer].LoginToken; token != nil {
		t.Fatalf("login token = %v before any command ran, want nil", *token)
	}

	command := "ws use docs"
	if err := client.RunSingleCommand(&command); err != nil {
		t.Fatalf("RunSingleCommand: %v", err)
	}
	token := client.APIServerClientMap[DefaultAPIServer].LoginToken
	if token == nil || *token != "token-1" {
		t.Fatalf("login token = %v, want token-1", token)
	}
}

// Every mode parses LOGIN into its own command type and its handler asks for
// the target account's password, so none of them may prepare the configured
// account first.
func TestEstablishesCredentialsCoversEveryLoginCommand(t *testing.T) {
	for _, commandType := range []string{
		"single_login_user",
		"api_login_user",
		"admin_login_user",
		"ingestor_login_user",
		"syncer_login_user",
		"deepdoc_login_user",
	} {
		if !establishesCredentials(&Command{Type: commandType}) {
			t.Errorf("establishesCredentials(%q) = false, want true", commandType)
		}
	}
	for _, commandType := range []string{"single_show_current_workspace", "api_logout", "admin_logout"} {
		if establishesCredentials(&Command{Type: commandType}) {
			t.Errorf("establishesCredentials(%q) = true, want false", commandType)
		}
	}
}

// A stale password in rf.yml must not stop a single LOGIN line: the configured
// account cannot authenticate, while the account the line names can.
func TestRunSingleCommandAPILoginSkipsStaleConfiguredCredentials(t *testing.T) {
	configured, stale := "bob", "stale"
	logins := new(int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/system/ping":
			_, _ = w.Write([]byte("pong"))
		case "/api/v1/auth/login":
			var payload struct {
				Email string `json:"email"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			if payload.Email != "alice@example.com" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"code":109,"message":"wrong credentials"}`))
				return
			}
			*logins++
			w.Header().Set("Authorization", "token-alice")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"message":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	host, portText, err := net.SplitHostPort(serverURL.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}

	config := &CommandLineConfig{
		CLIMode:      CommandMode,
		OutputFormat: OutputFormatPlain,
		APIClientConfig: &APIModeConfig{
			CurrentAPIServer: DefaultAPIServer,
			APIServerMap: map[string]*APIServerConfig{
				DefaultAPIServer: {IP: host, Port: port, UserName: &configured, UserPassword: &stale},
			},
		},
	}
	client, err := NewCLIWithConfig(config)
	if err != nil {
		t.Fatalf("NewCLIWithConfig: %v", err)
	}
	t.Cleanup(client.Cleanup)
	client.PasswordPrompt = func(string) (string, error) { return "fresh", nil }

	command := "LOGIN USER 'alice@example.com'"
	if err := client.RunSingleCommand(&command); err != nil {
		t.Fatalf("RunSingleCommand: %v", err)
	}
	if *logins != 1 {
		t.Fatalf("login requests = %d, want 1 (alice only)", *logins)
	}
	token := client.APIServerClientMap[DefaultAPIServer].LoginToken
	if token == nil || *token != "token-alice" {
		t.Fatalf("login token = %v, want token-alice", token)
	}
}

// A single command used to skip the login step the interactive loop performs,
// so an admin command ran without a LoginToken and was rejected.
func TestRunSingleCommandPreparesAdminAuth(t *testing.T) {
	host, port := newAuthTestServer(t)
	adminName := "admin"

	config := &CommandLineConfig{
		CLIMode:      AdminMode,
		OutputFormat: OutputFormatPlain,
		AdminClientConfig: &AdminModeConfig{
			AdminHost: host,
			AdminPort: port,
			AdminName: &adminName,
		},
	}

	client, err := NewCLIWithConfig(config)
	if err != nil {
		t.Fatalf("NewCLIWithConfig: %v", err)
	}
	client.PasswordPrompt = func(string) (string, error) { return "secret", nil }

	command := "ping"
	if err := client.RunSingleCommand(&command); err != nil {
		t.Fatalf("RunSingleCommand: %v", err)
	}
	if client.AdminServerClient.LoginToken == nil {
		t.Fatal("admin token was not acquired before the command ran")
	}
}

// newRecordingAuthServer serves the ping and login endpoints and counts the
// login requests, so a test can tell a discarded credential from one that
// reached the server.
func newRecordingAuthServer(t *testing.T) (string, int, *int) {
	t.Helper()

	logins := new(int)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/system/ping":
			_, _ = w.Write([]byte("pong"))
		case "/api/v1/auth/login":
			*logins++
			w.Header().Set("Authorization", "token-1")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"message":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	host, portText, err := net.SplitHostPort(serverURL.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	return host, port, logins
}

// A LOGIN line prompts for the account it names, so the preparation step must
// not run first: with a configured account that has no password, preparation
// prompted for that account and the LOGIN prompt never got the credential,
// which a non-interactive run cannot answer.
func TestRunSingleCommandLoginSkipsPreparedAuth(t *testing.T) {
	host, port, logins := newRecordingAuthServer(t)
	configured := "bob"

	config := &CommandLineConfig{
		CLIMode:      CommandMode,
		OutputFormat: OutputFormatPlain,
		APIClientConfig: &APIModeConfig{
			CurrentAPIServer: DefaultAPIServer,
			APIServerMap: map[string]*APIServerConfig{
				DefaultAPIServer: {IP: host, Port: port, UserName: &configured},
			},
		},
	}

	client, err := NewCLIWithConfig(config)
	if err != nil {
		t.Fatalf("NewCLIWithConfig: %v", err)
	}
	t.Cleanup(client.Cleanup)

	prompts := 0
	client.PasswordPrompt = func(string) (string, error) {
		prompts++
		return "typed", nil
	}

	command := "LOGIN USER 'alice@example.com'"
	if err := client.RunSingleCommand(&command); err != nil {
		t.Fatalf("RunSingleCommand: %v", err)
	}
	if prompts != 1 {
		t.Fatalf("password prompts = %d, want 1 (the LOGIN prompt only)", prompts)
	}
	if *logins != 1 {
		t.Fatalf("login requests = %d, want 1", *logins)
	}
	if got := client.Config.APIClientConfig.APIServerMap[DefaultAPIServer].UserName; got == nil || *got != "alice@example.com" {
		t.Fatalf("logged-in account = %v, want alice@example.com", got)
	}
	if token := client.APIServerClientMap[DefaultAPIServer].LoginToken; token == nil || *token != "token-1" {
		t.Fatalf("login token = %v, want token-1", token)
	}
}

// A successful CommandMode LOGIN replaces the configured API key and resets
// the filesystem engine, so subsequent commands run as the new account.
func TestCommandModeLoginReplacesAPIKeyAndResetsEngine(t *testing.T) {
	host, port := newAuthTestServer(t)
	user, apiKey := "alice", "old-key"

	config := &CommandLineConfig{
		CLIMode:      CommandMode,
		OutputFormat: OutputFormatPlain,
		APIClientConfig: &APIModeConfig{
			CurrentAPIServer: DefaultAPIServer,
			APIServerMap: map[string]*APIServerConfig{
				DefaultAPIServer: {IP: host, Port: port, UserName: &user, APIKey: &apiKey},
			},
		},
	}

	client, err := NewCLIWithConfig(config)
	if err != nil {
		t.Fatalf("NewCLIWithConfig: %v", err)
	}
	t.Cleanup(client.Cleanup)
	oldEngine := client.ContextEngine
	client.PasswordPrompt = func(string) (string, error) { return "pw", nil }

	command := "LOGIN USER 'alice@example.com'"
	if err := client.RunSingleCommand(&command); err != nil {
		t.Fatalf("RunSingleCommand: %v", err)
	}
	httpClient := client.APIServerClientMap[DefaultAPIServer]
	if httpClient.LoginToken == nil || *httpClient.LoginToken != "token-1" {
		t.Fatalf("login token = %v, want token-1", httpClient.LoginToken)
	}
	if httpClient.APIKey != nil || httpClient.useAPIKey {
		t.Fatalf("API key still active after login: key=%v useAPIKey=%v", httpClient.APIKey, httpClient.useAPIKey)
	}
	if got := client.Config.APIClientConfig.APIServerMap[DefaultAPIServer].APIKey; got != nil {
		t.Fatalf("configured API key = %q after login, want nil", *got)
	}
	if client.ContextEngine == oldEngine {
		t.Fatal("filesystem engine was not reset after CommandMode login")
	}
}
