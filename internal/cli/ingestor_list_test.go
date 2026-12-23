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

func TestListIngestors(t *testing.T) {
	for _, tt := range []struct {
		name  string
		args  []string
		setup func(*CLI)
		want  []map[string]interface{}
	}{
		{
			name: "without login",
			args: []string{"--ingestor"},
			want: []map[string]interface{}{{
				"ingestor_server":      "default",
				"ingestor_server_host": "127.0.0.1",
				"ingestor_server_port": 9383,
				"auth":                 "no auth",
			}},
		},
		{
			name: "username without password",
			args: []string{"--ingestor", "-u", "operator"},
			want: []map[string]interface{}{{
				"ingestor_server":      "default",
				"ingestor_server_host": "127.0.0.1",
				"ingestor_server_port": 9383,
				"admin_name":           "operator",
				"auth":                 "no auth",
			}},
		},
		{
			name: "logged in with masked password",
			args: []string{"--ingestor", "-u", "operator"},
			setup: func(c *CLI) {
				password, token := "fake", "test-token"
				c.Config.IngestorClientConfig.IngestorServerMap[DefaultIngestorServer].AdminPassword = &password
				c.IngestorServerClientMap[DefaultIngestorServer].LoginToken = &token
			},
			want: []map[string]interface{}{{
				"ingestor_server":      "default",
				"ingestor_server_host": "127.0.0.1",
				"ingestor_server_port": 9383,
				"admin_name":           "operator",
				"user_password":        "****",
				"auth":                 "login",
			}},
		},
		{
			name: "syncer without ingestor configuration",
			args: []string{"--syncer"},
			want: []map[string]interface{}{},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			config, err := ParseArgs(tt.args)
			if err != nil {
				t.Fatal(err)
			}
			c, err := NewCLIWithConfig(config)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { c.line.Close() })
			if tt.setup != nil {
				tt.setup(c)
			}

			cmd, err := NewParser("LIST INGESTOR CLIENTS;").Parse(c.Config.CLIMode)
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
			if result.OutputFormat != OutputFormatTable {
				t.Errorf("output format = %v, want %v", result.OutputFormat, OutputFormatTable)
			}
			if !reflect.DeepEqual(result.Data, tt.want) {
				t.Errorf("list rows = %#v, want %#v", result.Data, tt.want)
			}
		})
	}
}
