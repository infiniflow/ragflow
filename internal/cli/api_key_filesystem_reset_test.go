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
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

// newKeyChangeCLI builds a USER-mode CLI whose API client points at a stub
// server, with the filesystem engine already installed the way a login leaves it.
func newKeyChangeCLI(t *testing.T, handler http.HandlerFunc) *CLI {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	host, portText, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split listener address: %v", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}
	loginToken := "login-token"
	client := NewHTTPClient()
	client.Host = host
	client.Port = port
	client.LoginToken = &loginToken
	cli := &CLI{
		Config: &CommandLineConfig{
			CLIMode: APIMode,
			APIClientConfig: &APIModeConfig{
				CurrentAPIServer: "s1",
				APIServerMap: map[string]*APIServerConfig{
					"s1": {Name: "s1", IP: host, Port: port},
				},
			},
		},
		APIServerClientMap: map[string]*HTTPClient{"s1": client},
	}
	cli.setFilesystemClient(client)
	return cli
}

func TestSetAPIKeyResetsFilesystemEngine(t *testing.T) {
	cli := newKeyChangeCLI(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"code":0,"data":[]}`)
	})
	before := cli.ContextEngine

	if _, err := cli.APISetAPIKeyCommand(1, &Command{Params: map[string]interface{}{"api_key": "key-for-tenant-b"}}); err != nil {
		t.Fatalf("SET KEY: %v", err)
	}

	if cli.ContextEngine == before {
		t.Fatal("SET KEY kept the filesystem engine that cached the previous account's root")
	}
}

func TestFailedSetAPIKeyKeepsFilesystemEngine(t *testing.T) {
	cli := newKeyChangeCLI(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"code":401,"message":"bad key"}`)
	})
	before := cli.ContextEngine

	if _, err := cli.APISetAPIKeyCommand(1, &Command{Params: map[string]interface{}{"api_key": "rejected"}}); err == nil {
		t.Fatal("SET KEY accepted a key the server rejected")
	}

	if cli.ContextEngine != before {
		t.Fatal("a rejected key must not discard the current filesystem engine")
	}
}

func TestUnsetAPIKeyResetsFilesystemEngine(t *testing.T) {
	cli := newKeyChangeCLI(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"code":0,"data":[]}`)
	})
	apiKey := "key-for-tenant-b"
	cli.APIServerClientMap["s1"].APIKey = &apiKey
	cli.APIServerClientMap["s1"].useAPIKey = true
	before := cli.ContextEngine

	if _, err := cli.APIUnsetAPIKeyCommand(1, &Command{Params: map[string]interface{}{}}); err != nil {
		t.Fatalf("RESET KEY: %v", err)
	}

	if cli.ContextEngine == before {
		t.Fatal("RESET KEY kept the filesystem engine that cached the key account's root")
	}
}
