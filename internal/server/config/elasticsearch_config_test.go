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

func TestParseElasticsearchConfigVerifyCerts(t *testing.T) {
	for _, tc := range []struct {
		setting string
		want    any
		wantErr bool
	}{
		{setting: "# verify_certs: true", want: false},
		{setting: "verify_certs: false", want: false},
		{setting: "verify_certs: true", want: true},
		{setting: "verify_certs: 'true'", want: true},
		// viper reads the YAML 1.1 boolean "yes" as a string.
		{setting: "verify_certs: yes", wantErr: true},
		{setting: "verify_certs: 2", wantErr: true},
	} {
		t.Run(tc.setting, func(t *testing.T) {
			v := viper.New()
			v.SetConfigType("yaml")
			if err := v.ReadConfig(strings.NewReader("es:\n  hosts: https://es:9200\n  " + tc.setting + "\n")); err != nil {
				t.Fatal(err)
			}
			c := &Config{}
			err := c.ParseDocEngineConfig(v)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "es.verify_certs") {
					t.Fatalf("ParseDocEngineConfig() error = %v, want it to name es.verify_certs", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := c.GetElasticsearchConfig().ExportConfigs()["verify_certs"]; got != tc.want {
				t.Errorf("exported verify_certs = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestElasticsearchVerifyCertsFromEnvironment(t *testing.T) {
	t.Setenv("RAGFLOW_ES_VERIFY_CERTS", "true")
	v := viper.New()
	v.SetConfigType("yaml")
	v.SetEnvPrefix("RAGFLOW")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	if err := v.ReadConfig(strings.NewReader("es:\n  hosts: https://es:9200\n  verify_certs: false\n")); err != nil {
		t.Fatal(err)
	}
	c := &Config{}
	if err := c.ParseDocEngineConfig(v); err != nil {
		t.Fatal(err)
	}
	if got := c.GetElasticsearchConfig().ExportConfigs()["verify_certs"]; got != true {
		t.Errorf("exported verify_certs = %v, want true from the environment", got)
	}
}
