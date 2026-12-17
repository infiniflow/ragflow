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

package config

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

func TestParseElasticsearchConfigDefaultsAndOverrides(t *testing.T) {
	v := viper.New()
	c := &Config{}
	if err := c.ParseDocEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	defaults := c.GetElasticsearchConfig()
	if defaults.Hosts != "http://localhost:1200" ||
		defaults.Username != "elastic" ||
		defaults.Password != "infini_rag_flow" ||
		defaults.APIKey != "" {
		t.Fatalf("unexpected defaults: %#v", defaults)
	}

	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
es:
  hosts: https://cloud.es.io:9243
  username: custom_user
  password: custom_password
  api_key: "  dGVzdC1pZDp0ZXN0LWtleQ==  "
`)); err != nil {
		t.Fatal(err)
	}
	c = &Config{}
	if err := c.ParseDocEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	got := c.GetElasticsearchConfig()
	if got.Hosts != "https://cloud.es.io:9243" ||
		got.Username != "custom_user" ||
		got.Password != "custom_password" ||
		got.APIKey != "dGVzdC1pZDp0ZXN0LWtleQ==" {
		t.Fatalf("unexpected overrides: %#v", got)
	}

	t.Setenv("RAGFLOW_ES_API_KEY", "cm90YXRlZDprZXk=")
	v.SetEnvPrefix("RAGFLOW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	if err := c.ParseDocEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	if c.GetElasticsearchConfig().APIKey != "cm90YXRlZDprZXk=" {
		t.Fatal("expected environment API key to override the YAML value")
	}

	t.Setenv("RAGFLOW_ES_API_KEY", " \t ")
	if err := c.ParseDocEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	if c.GetElasticsearchConfig().APIKey != "" {
		t.Fatal("expected whitespace-only environment override to clear the YAML key")
	}
}

func TestParseElasticsearchConfigEnvironmentOnly(t *testing.T) {
	t.Setenv("RAGFLOW_ES_HOSTS", "https://prod-es:9200")
	t.Setenv("RAGFLOW_ES_USERNAME", "prod_user")
	t.Setenv("RAGFLOW_ES_PASSWORD", "prod_secret")
	t.Setenv("RAGFLOW_ES_API_KEY", "cHJvZC1pZDpwcm9kLWtleQ==")

	v := viper.New()
	v.SetEnvPrefix("RAGFLOW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	c := &Config{}
	if err := c.ParseDocEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	got := c.GetElasticsearchConfig()
	if got.Hosts != "https://prod-es:9200" ||
		got.Username != "prod_user" ||
		got.Password != "prod_secret" ||
		got.APIKey != "cHJvZC1pZDpwcm9kLWtleQ==" {
		t.Fatalf("env-only overrides failed: %#v", got)
	}
}

func TestElasticsearchExportConfigs(t *testing.T) {
	withoutAPIKey := ElasticsearchConfig{
		Hosts:    "http://localhost:1200",
		Username: "elastic",
		Password: "secret",
	}.ExportConfigs()

	for _, key := range []string{"hosts", "username", "password"} {
		if _, present := withoutAPIKey[key]; !present {
			t.Fatalf("ExportConfigs missing key %q: %#v", key, withoutAPIKey)
		}
	}
	if _, present := withoutAPIKey["api_key"]; present {
		t.Fatalf("ExportConfigs should omit empty api_key: %#v", withoutAPIKey)
	}

	whitespaceAPIKey := ElasticsearchConfig{
		Hosts:    "http://localhost:1200",
		Username: "elastic",
		Password: "secret",
		APIKey:   "   \t\n ",
	}.ExportConfigs()
	if _, present := whitespaceAPIKey["api_key"]; present {
		t.Fatalf("ExportConfigs should omit whitespace-only api_key: %#v", whitespaceAPIKey)
	}

	withAPIKey := ElasticsearchConfig{
		Hosts:    "https://cloud.es.io:9243",
		Username: "elastic",
		Password: "secret",
		APIKey:   "  dGVzdC1pZDp0ZXN0LWtleQ==  ",
	}.ExportConfigs()

	if got := withAPIKey["api_key"]; got != "dGVzdC1pZDp0ZXN0LWtleQ==" {
		t.Fatalf("ExportConfigs api_key = %#v, want %q", got, "dGVzdC1pZDp0ZXN0LWtleQ==")
	}
}
