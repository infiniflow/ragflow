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

import "testing"

func TestAPIModeClient(t *testing.T) {
	web := &HTTPClient{LoginToken: new("token")}
	api := &HTTPClient{useAPIKey: true}
	config := &CommandLineConfig{CLIMode: APIMode, APIClientConfig: &APIModeConfig{CurrentAPIServer: "test"}}
	for _, test := range []struct {
		name   string
		config *CommandLineConfig
		client *HTTPClient
		want   *HTTPClient
	}{
		{name: "missing config"},
		{name: "wrong mode", config: &CommandLineConfig{}},
		{name: "missing API config", config: &CommandLineConfig{CLIMode: APIMode}},
		{name: "missing server", config: config},
		{name: "missing authorization", config: config, client: &HTTPClient{}},
		{name: "web token", config: config, client: web, want: web},
		{name: "API key", config: config, client: api, want: api},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := &CLI{Config: test.config, APIServerClientMap: map[string]*HTTPClient{"test": test.client}}
			got, err := c.apiModeClient()
			if got != test.want || (err != nil) != (test.want == nil) {
				t.Fatalf("apiModeClient() = %p, %v; want %p", got, err, test.want)
			}
		})
	}
}
