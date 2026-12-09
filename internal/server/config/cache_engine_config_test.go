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

func TestParseKvrocksConfigTLSAndUsername(t *testing.T) {
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
kvrocks:
  host: 'my-cache.xxxxxx.use2.cache.amazonaws.com:6379'
  username: 'ragflow'
  password: 'secret'
  db: 2
  tls: true
  tls_ca_file: '/etc/ssl/kvrocks-ca.pem'
`)); err != nil {
		t.Fatal(err)
	}
	c := &Config{}
	if err := c.parseKvrocksConfig(v); err != nil {
		t.Fatal(err)
	}
	got := c.GetKvrocksConfig()
	if got.Username != "ragflow" {
		t.Errorf("username = %q, want ragflow", got.Username)
	}
	if !got.TLS {
		t.Errorf("tls = false, want true")
	}
	if got.TLSCAFile != "/etc/ssl/kvrocks-ca.pem" {
		t.Errorf("tls_ca_file = %q, want /etc/ssl/kvrocks-ca.pem", got.TLSCAFile)
	}
	if got.DB != 2 {
		t.Errorf("db = %d, want 2", got.DB)
	}
}

func TestParseKvrocksConfigTLSDefaultsOff(t *testing.T) {
	c := &Config{}
	v := viper.New()
	v.SetConfigType("yaml")
	if err := v.ReadConfig(strings.NewReader(`
kvrocks:
  host: 'kvrocks:6379'
`)); err != nil {
		t.Fatal(err)
	}
	if err := c.parseKvrocksConfig(v); err != nil {
		t.Fatal(err)
	}
	got := c.GetKvrocksConfig()
	if got.TLS {
		t.Errorf("tls = true, want false by default")
	}
	if got.TLSCAFile != "" {
		t.Errorf("tls_ca_file = %q, want empty by default", got.TLSCAFile)
	}
	if got.Username != "" {
		t.Errorf("username = %q, want empty by default", got.Username)
	}
}

func TestKvrocksConfigExportConfigsIncludesTLS(t *testing.T) {
	cfg := KvrocksConfig{
		Host:      "kvrocks",
		Port:      6379,
		Username:  "ragflow",
		Password:  "secret",
		DB:        1,
		TLS:       true,
		TLSCAFile: "/etc/ssl/ca.pem",
	}
	exported := cfg.ExportConfigs()
	if exported["tls"] != true {
		t.Errorf("exported tls = %v, want true", exported["tls"])
	}
	if exported["tls_ca_file"] != "/etc/ssl/ca.pem" {
		t.Errorf("exported tls_ca_file = %v, want /etc/ssl/ca.pem", exported["tls_ca_file"])
	}
	if exported["username"] != "ragflow" {
		t.Errorf("exported username = %v, want ragflow", exported["username"])
	}
}
