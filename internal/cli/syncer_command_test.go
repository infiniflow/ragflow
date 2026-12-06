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
	"reflect"
	"testing"
)

func TestSyncerListServerCommands(t *testing.T) {
	newCLI := func(t *testing.T, args ...string) *CLI {
		t.Helper()
		config, err := ParseArgs(args)
		if err != nil {
			t.Fatal(err)
		}
		c, err := NewCLIWithConfig(config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.line.Close() })
		return c
	}

	check := func(t *testing.T, c *CLI, input string, want []map[string]interface{}) {
		t.Helper()
		cmd, err := NewParser(input).Parse(c.Config.CLIMode)
		if err != nil {
			t.Fatal(err)
		}
		response, err := c.ExecuteCommand(1, cmd)
		if err != nil {
			t.Fatal(err)
		}
		result, ok := response.(*CommonResponse)
		if !ok {
			t.Fatalf("got %T response, want *CommonResponse", response)
		}
		if !reflect.DeepEqual(result.Data, want) {
			t.Errorf("%s returned unexpected list data", input)
		}
	}

	t.Run("no ingestor configured", func(t *testing.T) {
		check(t, newCLI(t, "--syncer"), "LIST INGESTORS;", []map[string]interface{}{})
	})
	t.Run("configured ingestor", func(t *testing.T) {
		c := newCLI(t, "--syncer")
		adminName := "operator"
		c.Config.IngestorClientConfig = &IngestorModeConfig{
			IngestorServerMap: map[string]*IngestorServerConfig{
				"worker": {IngestorHost: "ingestor.example", IngestorPort: 9383, AdminName: &adminName},
			},
		}
		c.IngestorServerClientMap = map[string]*HTTPClient{"worker": NewHTTPClient()}
		check(t, c, "LIST INGESTORS", []map[string]interface{}{{
			"ingestor_server":      "worker",
			"ingestor_server_host": "ingestor.example",
			"ingestor_server_port": 9383,
			"admin_name":           "operator",
			"auth":                 "no auth",
		}})
	})
	t.Run("syncer list remains separate", func(t *testing.T) {
		check(t, newCLI(t, "--syncer"), "LIST SYNCERS;", []map[string]interface{}{{
			"file_syncer_server":      "default",
			"file_syncer_server_host": "127.0.0.1",
			"file_syncer_server_port": 9384,
			"auth":                    "no auth",
		}})
	})

	t.Run("ingestor mode lists and masks an authenticated connection", func(t *testing.T) {
		c := newCLI(t, "--ingestor", "-u", "operator")
		password, token := "fake", "local-test-token"
		c.Config.IngestorClientConfig.IngestorServerMap[DefaultIngestorServer].AdminPassword = &password
		c.IngestorServerClientMap[DefaultIngestorServer].LoginToken = &token
		check(t, c, "LIST INGESTORS;", []map[string]interface{}{{
			"ingestor_server":      "default",
			"ingestor_server_host": "127.0.0.1",
			"ingestor_server_port": 9383,
			"admin_name":           "operator",
			"user_password":        "****",
			"auth":                 "login",
		}})
	})
}
