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

func newKvrocksParseConfig() *Config {
	c := &Config{}
	c.general.CacheEngine = "kvrocks"
	return c
}

// TestParseKvrocksConfigDefaultsAndOverrides checks default Kvrocks values and
// that YAML configuration overrides them properly.
func TestParseKvrocksConfigDefaultsAndOverrides(t *testing.T) {
	v := viper.New()
	c := newKvrocksParseConfig()
	if err := c.ParseCacheEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	defaults := c.GetKvrocksConfig()
	if defaults.Host != "kvrocks" || defaults.Port != 6379 || defaults.DB != 1 ||
		defaults.Username != "" || defaults.TLS != false || defaults.CACertPath != "" {
		t.Fatalf("unexpected defaults: %#v", defaults)
	}

	v = viper.New()
	v.Set("kvrocks", map[string]interface{}{
		"host":         "my-cache.example.use2.cache.amazonaws.com:6379",
		"username":     "ragflow",
		"password":     "custom_pass",
		"db":           2,
		"tls":          true,
		"ca_cert_path": "/path/to/ca.pem",
	})
	c = newKvrocksParseConfig()
	if err := c.ParseCacheEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	got := c.GetKvrocksConfig()
	if got.Host != "my-cache.example.use2.cache.amazonaws.com" || got.Port != 6379 ||
		got.Username != "ragflow" || got.Password != "custom_pass" ||
		got.DB != 2 || got.TLS != true || got.CACertPath != "/path/to/ca.pem" {
		t.Fatalf("unexpected overrides: %#v", got)
	}
}

// TestParseKvrocksConfigEnvironmentOnly verifies that runtime environment
// variables (e.g. RAGFLOW_KVROCKS_TLS) override individual keys of the
// rendered kvrocks section, mirroring the Compose flow where the template
// writes the section and the process-level envs adjust it.
func TestParseKvrocksConfigEnvironmentOnly(t *testing.T) {
	t.Setenv("RAGFLOW_KVROCKS_USERNAME", "prod_user")
	t.Setenv("RAGFLOW_KVROCKS_TLS", "true")
	t.Setenv("RAGFLOW_KVROCKS_CA_CERT_PATH", "/etc/ssl/ca.pem")

	v := viper.New()
	v.SetEnvPrefix("RAGFLOW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	// The rendered service_conf.yaml always carries the kvrocks section; the
	// section must exist for key-level env overrides to be consulted.
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader("kvrocks:\n  host: cache-from-file:6379\n")); err != nil {
		t.Fatal(err)
	}

	c := newKvrocksParseConfig()
	if err := c.ParseCacheEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	got := c.GetKvrocksConfig()
	if got.Host != "cache-from-file" || got.Username != "prod_user" ||
		got.TLS != true || got.CACertPath != "/etc/ssl/ca.pem" {
		t.Fatalf("env-only overrides failed: %#v", got)
	}
}

// TestKvrocksExportConfigsKeys checks that ExportConfigs carries all defined
// keys, and that the optional CA path is omitted when empty (matching the
// OpenSearch section's conditional export).
func TestKvrocksExportConfigsKeys(t *testing.T) {
	exported := KvrocksConfig{
		Host:       "cache:6379",
		Port:       6379,
		Username:   "ragflow",
		Password:   "secret",
		DB:         1,
		TLS:        true,
		CACertPath: "/ca.pem",
	}.ExportConfigs()

	for _, key := range []string{"host", "port", "username", "password", "db", "tls", "ca_cert_path"} {
		if _, present := exported[key]; !present {
			t.Fatalf("ExportConfigs missing key %q: %#v", key, exported)
		}
	}

	exported = KvrocksConfig{Host: "cache", Port: 6379, DB: 1}.ExportConfigs()
	if _, present := exported["ca_cert_path"]; present {
		t.Fatalf("ExportConfigs must omit empty ca_cert_path: %#v", exported)
	}
	if got := exported["tls"].(bool); got {
		t.Fatalf("ExportConfigs tls must stay false when unset: %#v", exported)
	}
}
